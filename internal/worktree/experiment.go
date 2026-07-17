package worktree

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
)

// runN runs testCmd n times inside a fresh worktree at HEAD and reports the
// number of failures out of n. n comes from the hypothesis parameters, not a
// user flag.
func runN(ctx context.Context, root string, h model.Hypothesis, testCmd []string, g gitRunner, t testRunner) (model.ExperimentResult, error) {
	n, err := parseRunN(h.ExperimentParams)
	if err != nil {
		return model.ExperimentResult{}, err
	}

	wt, cleanup, err := addWorktree(ctx, g, root, "HEAD")
	if err != nil {
		return model.ExperimentResult{}, err
	}
	defer cleanup()

	failures := 0
	for i := 0; i < n; i++ {
		code, err := t.run(ctx, wt, testCmd)
		if err != nil {
			// A run killed on the deadline is a hung test command, not a failure and
			// not a missing binary: surfacing it as a timeout keeps a hang from being
			// counted as a reproduction (a false N/N that would then admit bisect).
			if ctx.Err() != nil {
				return model.ExperimentResult{}, errExperimentTimeout(testCmd[0])
			}
			return model.ExperimentResult{}, errRunTest(testCmd[0], err.Error())
		}
		if code != 0 {
			failures++
		}
	}

	return model.ExperimentResult{
		HypothesisID:   h.ID,
		HypothesisKey:  h.Key,
		ExperimentKind: model.ExperimentRunN,
		Params:         h.ExperimentParams,
		Outcome:        fmt.Sprintf("%d/%d", failures, n),
		Interpretation: interpretRunN(failures, n),
	}, nil
}

// interpretRunN maps a run_n outcome to the verdict against the flaky hypothesis
// the experiment tests: an intermediate outcome (0 < failures < n) confirms
// flakiness; a deterministic outcome (0/N no-repro, or N/N reproduction) refutes
// it. The polarity (flaky-for-run_n) follows how the model layer assigns the
// experiment; this is the accepted MVP rule.
func interpretRunN(failures, n int) model.Interpretation {
	if failures > 0 && failures < n {
		return model.InterpretationConfirms
	}
	return model.InterpretationRefutes
}

// bisect drives git bisect over the hypothesis commit range inside a worktree,
// using the user's test command as the good/bad criterion, and reports the
// culprit commit. Determinism is enforced by the caller (runWith gate).
func bisect(ctx context.Context, root string, h model.Hypothesis, testCmd []string, g gitRunner, t testRunner) (model.ExperimentResult, error) {
	good, bad, err := parseBisectRange(h.ExperimentParams)
	if err != nil {
		return model.ExperimentResult{}, err
	}

	wt, cleanup, err := addWorktree(ctx, g, root, bad)
	if err != nil {
		return model.ExperimentResult{}, err
	}
	defer cleanup()

	// git bisect trusts the good/bad labels without re-checking them, so a good
	// boundary that itself fails the test makes git name an innocent commit as the
	// culprit — a false "solved" for a failure that has no regression boundary.
	// Verify the good boundary is actually green first; if it is not, attribute no
	// culprit (refutes), which routes a deterministic non-regression failure to the
	// advisory terminal instead of blaming a commit.
	goodGreen, err := boundaryGreen(ctx, g, t, wt, good, bad, testCmd)
	if err != nil {
		return model.ExperimentResult{}, err
	}
	if !goodGreen {
		return model.ExperimentResult{
			HypothesisID:   h.ID,
			HypothesisKey:  h.Key,
			ExperimentKind: model.ExperimentBisect,
			Params:         h.ExperimentParams,
			Outcome:        "",
			Interpretation: model.InterpretationRefutes,
		}, nil
	}

	firstOut, err := bisectStart(ctx, g, wt, good, bad)
	if err != nil {
		return model.ExperimentResult{}, err
	}
	culprit, runErr := bisectRun(ctx, g, t, wt, testCmd, firstOut)
	// Always reset bisect state before the worktree is torn down.
	_, _ = g.run(context.Background(), wt, "bisect", "reset")
	if runErr != nil {
		return model.ExperimentResult{}, runErr
	}

	return model.ExperimentResult{
		HypothesisID:   h.ID,
		HypothesisKey:  h.Key,
		ExperimentKind: model.ExperimentBisect,
		Params:         h.ExperimentParams,
		Outcome:        culprit,
		Interpretation: interpretBisect(culprit),
	}, nil
}

// bisectStart marks the range: git bisect start, then bad and good boundaries.
// It returns the output of the last marking command: once both boundaries are
// known git checks out the first commit to test and, when the boundaries are
// adjacent, names the culprit immediately — the manual loop inspects this before
// running any test.
func bisectStart(ctx context.Context, g gitRunner, wt, good, bad string) (string, error) {
	steps := [][]string{
		{"bisect", "start"},
		{"bisect", "bad", bad},
		{"bisect", "good", good},
	}
	var last string
	for _, args := range steps {
		res, err := g.run(ctx, wt, args...)
		if err != nil {
			return "", errGit("git "+strings.Join(args, " "), err.Error())
		}
		if res.exitCode != 0 {
			return "", errGit("git "+strings.Join(args, " "), strings.TrimSpace(res.stderr))
		}
		last = res.stdout + res.stderr
	}
	return last, nil
}

// boundaryGreen checks out the good boundary in the worktree, runs the test there,
// then restores the worktree to bad for the bisect that follows. It reports whether
// the good boundary passes the test (exit 0). A command that cannot be launched, or
// a run killed on the deadline, is surfaced as an error rather than read as a
// failing boundary — the same environment conditions runN distinguishes.
func boundaryGreen(ctx context.Context, g gitRunner, t testRunner, wt, good, bad string, testCmd []string) (bool, error) {
	if err := checkout(ctx, g, wt, good); err != nil {
		return false, err
	}
	code, runErr := t.run(ctx, wt, testCmd)
	// Restore the worktree to bad before bisect regardless of the run result.
	if err := checkout(ctx, g, wt, bad); err != nil {
		return false, err
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return false, errExperimentTimeout(testCmd[0])
		}
		return false, errRunTest(testCmd[0], runErr.Error())
	}
	return code == 0, nil
}

// checkout moves the detached worktree HEAD to commit.
func checkout(ctx context.Context, g gitRunner, wt, commit string) error {
	res, err := g.run(ctx, wt, "checkout", "--detach", commit)
	if err != nil {
		return errGit("git checkout "+commit, err.Error())
	}
	if res.exitCode != 0 {
		return errGit("git checkout "+commit, strings.TrimSpace(res.stderr))
	}
	return nil
}

// maxBisectSteps bounds the manual bisect loop. git bisect converges in about
// log2(range) steps, so this ceiling is unreachable for any real history; it is a
// guard against a non-terminating loop, not a real limit.
const maxBisectSteps = 100

// bisectRun drives git bisect one step at a time instead of delegating to `git
// bisect run`, so the worktree can be cleaned before each test. git checkout does
// not remove untracked or ignored files, so `git bisect run` lets an artifact one
// commit's test wrote (compiled bytecode like __pycache__/*.pyc, build output)
// survive into the next checkout; when a later commit's source has the same size
// and second-resolution mtime, a stale artifact shadows it and flips a green
// commit red, making git name an innocent commit as the culprit. Cleaning
// between steps judges each commit against its own checked-out source alone.
//
// out is the marking command's output (git may already name the culprit there
// when the boundaries are adjacent). exit 0 = good, non-zero = bad. A run that
// names no culprit yields an empty string (refutes); an un-launchable or
// timed-out test surfaces as an error, as in runN.
func bisectRun(ctx context.Context, g gitRunner, t testRunner, wt string, testCmd []string, out string) (string, error) {
	for step := 0; step < maxBisectSteps; step++ {
		if culprit := parseFirstBadCommit(out); culprit != "" {
			return culprit, nil
		}
		if strings.Contains(out, "no bad commit found") {
			// The range holds no regression boundary: no culprit (refutes), not an error.
			return "", nil
		}

		if err := cleanWorktree(ctx, g, wt); err != nil {
			return "", err
		}
		code, runErr := t.run(ctx, wt, testCmd)
		if runErr != nil {
			if ctx.Err() != nil {
				return "", errExperimentTimeout(testCmd[0])
			}
			return "", errRunTest(testCmd[0], runErr.Error())
		}

		verdict := "good"
		if code != 0 {
			verdict = "bad"
		}
		res, err := g.run(ctx, wt, "bisect", verdict)
		if err != nil {
			return "", errGit("git bisect "+verdict, err.Error())
		}
		if res.exitCode != 0 {
			return "", errGit("git bisect "+verdict, strings.TrimSpace(res.stderr))
		}
		out = res.stdout + res.stderr
	}
	return "", errGit("git bisect", "bisect did not converge within the step bound")
}

// cleanWorktree removes untracked and ignored files left in the worktree so a
// bisect step is judged against the checked-out commit alone. The worktree
// holds only git-tracked files plus whatever the test itself produced — a
// gitignored dependency directory is absent, which is exactly what env_incomplete
// warns about — so -x is safe here and removes only test artifacts.
func cleanWorktree(ctx context.Context, g gitRunner, wt string) error {
	res, err := g.run(ctx, wt, "clean", "-d", "-f", "-x")
	if err != nil {
		return errGit("git clean", err.Error())
	}
	if res.exitCode != 0 {
		return errGit("git clean", strings.TrimSpace(res.stderr))
	}
	return nil
}

// interpretBisect maps a bisect outcome to the verdict: a culprit found confirms
// the regression hypothesis; no culprit refutes it.
func interpretBisect(culprit string) model.Interpretation {
	if culprit != "" {
		return model.InterpretationConfirms
	}
	return model.InterpretationRefutes
}

// parseRunN reads the run count from the hypothesis parameters.
func parseRunN(params string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(params))
	if err != nil || n < 1 {
		return 0, errParams("run_n", params, "expected a positive integer run count")
	}
	return n, nil
}

// parseBisectRange reads a good..bad commit range from the hypothesis parameters.
func parseBisectRange(params string) (good, bad string, err error) {
	parts := strings.SplitN(strings.TrimSpace(params), "..", 2)
	if len(parts) != 2 {
		return "", "", errParams("bisect", params, "expected a git commit range good..bad")
	}
	good = strings.TrimSpace(parts[0])
	bad = strings.TrimSpace(parts[1])
	if good == "" || bad == "" {
		return "", "", errParams("bisect", params, "expected a git commit range good..bad")
	}
	return good, bad, nil
}

// parseFirstBadCommit extracts the commit sha from git bisect's terminal line
// "<sha> is the first bad commit". It returns an empty string when absent.
func parseFirstBadCommit(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "is the first bad commit") {
			if fields := strings.Fields(line); len(fields) > 0 {
				return fields[0]
			}
		}
	}
	return ""
}

// errRunTest reports that the test command could not be launched inside the
// worktree (binary missing, start failure) — not a test failure. A failing test
// is a non-zero exit code, not an error. This is the same environment condition
// collect maps to code 3 (the command is not runnable, not a vestigium bug); a
// common cause is an uncommitted test script that exists in the working tree but
// not in the HEAD worktree the experiment runs against. Exit code 3
// (ExitEnvironment), aligned with collect.errRunCommand.
func errRunTest(name, cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: "could not run test command " + name,
		Cause:   cause,
		Hint:    "check that the command exists and is executable, and is committed so the worktree at HEAD can run it",
	}
}

// errExperimentTimeout reports that a test run inside the worktree was killed on
// the orchestrator's per-experiment deadline: the command did not terminate. Exit
// code 3 (ExitEnvironment) — a hung command is an environment condition, not a
// vestigium bug.
func errExperimentTimeout(name string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: "test command " + name + " timed out inside the experiment worktree",
		Hint:    "the command did not terminate; ensure it exits, or raise the run budget",
	}
}

// errParams reports a malformed experiment parameter from the hypothesis. Exit
// code 1 (ExitInternal): the parameter is produced by the model layer.
func errParams(kind, params, want string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitInternal,
		Message: "invalid " + kind + " experiment parameters " + strconv.Quote(params),
		Cause:   want,
	}
}
