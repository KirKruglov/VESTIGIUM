package command

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/KirKruglov/vestigium/internal/doctor"
	"github.com/KirKruglov/vestigium/internal/git"
	"github.com/KirKruglov/vestigium/internal/output"
)

// newDoctorCommand wires the standalone environment check: it probes the claude
// and codex CLIs and reports whether the working directory is a git repository,
// then maps a critical failure to exit code 3.
func (a *app) newDoctorCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the environment: claude, codex, and the git repository",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.runDoctor(cmd) },
	}
}

func (a *app) runDoctor(cmd *cobra.Command) error {
	cwd, err := os.Getwd()
	if err != nil {
		return &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot determine the working directory",
			Cause:   err.Error(),
		}
	}
	_, gerr := git.Open(cmd.Context(), cwd) // error is NOT fatal: outside a repo the git check is a warning
	repoOK := gerr == nil
	report := doctor.Run(cmd.Context(), doctor.ModeStandalone, repoOK)
	a.printer.Result(doctor.Render(report, a.format == "json"))
	if fail := report.CriticalFailure(); fail != nil {
		return fail // claude/codex failed → exit 3; a git-only warning → exit 0
	}
	return nil
}
