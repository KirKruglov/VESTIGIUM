package command

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/KirKruglov/vestigium/internal/collect"
	"github.com/KirKruglov/vestigium/internal/config"
	"github.com/KirKruglov/vestigium/internal/doctor"
	"github.com/KirKruglov/vestigium/internal/git"
	"github.com/KirKruglov/vestigium/internal/loop"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
	"github.com/KirKruglov/vestigium/internal/provider"
)

// newDebugCommand wires the investigation loop. It takes the test command after
// `--` or a stacktrace on stdin, runs the loop, prints the verdict through the
// shared printer, and maps the loop outcome to an exit code.
func (a *app) newDebugCommand() *cobra.Command {
	var budgetFlag int
	cmd := &cobra.Command{
		Use:   "debug [flags] -- <test-command>",
		Short: "Run the cross-vendor investigation loop over a failing test",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runDebug(cmd, args, budgetFlag)
		},
	}
	cmd.Flags().IntVar(&budgetFlag, "budget", -1, "max analysis→experiment cycles (default: config budget)")
	return cmd
}

func (a *app) runDebug(cmd *cobra.Command, args []string, budgetFlag int) error {
	// Source discrimination: a command after `--` wins; else a piped stdin is a
	// stacktrace; an interactive terminal with neither is a usage error.
	src, testCmd, err := resolveSource(cmd, args)
	if err != nil {
		return err
	}
	if dash := cmd.ArgsLenAtDash(); dash > 0 {
		// Arguments before `--` are not part of the test command and are ignored;
		// say so rather than silently dropping them.
		a.printer.Milestone(fmt.Sprintf("note: %d argument(s) before `--` were ignored; only the command after `--` is run", dash))
	}

	cwd, err := os.Getwd()
	if err != nil {
		return &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot determine the working directory",
			Cause:   err.Error(),
		}
	}

	// Probe the repository, but do not fail on its absence yet: the autolaunch
	// doctor below reports a missing repo as a critical check with a `git init`
	// instruction, which is more helpful than a bare "not a git repository".
	repo, gitErr := git.Open(cmd.Context(), cwd)
	repoOK := gitErr == nil

	// Doctor autolaunch: on the first debug every environment check is critical.
	// Outside a git repository there is no workspace, so it is by definition a first
	// debug; inside, an absent .vestigium/ is the signal. A critical failure prints
	// the full report and blocks the loop (exit 3).
	if !repoOK || firstDebug(repo.Root()) {
		report := doctor.Run(cmd.Context(), doctor.ModeAutolaunch, repoOK)
		if fail := report.CriticalFailure(); fail != nil {
			a.printer.Result(doctor.Render(report, a.format == "json"))
			return fail
		}
	}
	// Past autolaunch a repository is guaranteed — a missing one is a critical
	// autolaunch failure returned above — but guard defensively.
	if !repoOK {
		return gitErr
	}
	root := repo.Root()

	cfg, err := config.Load(root)
	if err != nil {
		return err
	}

	budget := cfg.Budget
	if cmd.Flags().Changed("budget") {
		if budgetFlag < 0 {
			return &output.CodedError{
				Code:    output.ExitUsage,
				Message: "budget must be zero or positive",
				Cause:   strconv.Itoa(budgetFlag),
				Hint:    "set --budget to 0 or a positive integer",
			}
		}
		budget = budgetFlag
	}

	// Provider CLIs run in the repository root, not the caller's working directory.
	layer := provider.New(cfg.Models, root)

	res, err := loop.Run(cmd.Context(), loop.Input{
		Repo:     repo,
		Root:     root,
		Layer:    layer,
		Config:   cfg,
		Source:   src,
		TestCmd:  testCmd,
		Budget:   budget,
		Progress: a.printer,
		JSONMode: a.format == "json",
	})
	if err != nil {
		return err // CodedError from collect (3), provider (4), etc.
	}

	a.printer.Result(loop.Render(res, a.format == "json"))
	if res.Status == model.StatusBudgetExhausted {
		// Best result already on stdout; signal the budget stop without a verdict (5).
		return &output.CodedError{
			Code:    output.ExitBudget,
			Message: "budget exhausted without a verdict",
			Hint:    "raise --budget or the budget config key to allow more cycles",
		}
	}
	return nil
}

// resolveSource decides the failure source. It returns the collect.Source and the
// test command (empty for the stdin path) or a usage/environment error.
func resolveSource(cmd *cobra.Command, args []string) (collect.Source, []string, error) {
	if dash := cmd.ArgsLenAtDash(); dash >= 0 && dash < len(args) {
		testCmd := args[dash:]
		return collect.Source{Command: testCmd}, testCmd, nil
	}
	if stdinIsPipe() {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return collect.Source{}, nil, &output.CodedError{
				Code:    output.ExitEnvironment,
				Message: "cannot read the stacktrace from stdin",
				Cause:   err.Error(),
			}
		}
		if strings.TrimSpace(string(data)) == "" {
			// An empty pipe is not a stacktrace; refuse it rather than launch a paid
			// loop on an empty context.
			return collect.Source{}, nil, &output.CodedError{
				Code:    output.ExitUsage,
				Message: "the piped stdin is empty",
				Hint:    "pipe a non-empty stacktrace, or run `vestigium debug -- <test-command>`",
			}
		}
		return collect.Source{Stdin: string(data)}, nil, nil
	}
	// Neither a `--` command nor a pipe. Bare arguments almost always mean a
	// forgotten `--` separator, so point at it.
	hint := "run `vestigium debug -- <test-command>` or pipe a stacktrace into stdin"
	if len(args) > 0 {
		hint = "put the test command after `--`, e.g. `vestigium debug -- " + strings.Join(args, " ") + "`"
	}
	return collect.Source{}, nil, &output.CodedError{
		Code:    output.ExitUsage,
		Message: "no failure source given",
		Hint:    hint,
	}
}

// firstDebug reports whether .vestigium/ is absent at root — the criterion for
// the environment autolaunch. Mirrors loop.workspaceExists.
func firstDebug(root string) bool {
	_, err := os.Stat(config.Dir(root))
	return err != nil
}

// stdinIsPipe reports whether stdin is a pipe or redirect (data available) rather
// than an interactive terminal, mirroring the char-device check in output/color.go.
func stdinIsPipe() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice == 0
}
