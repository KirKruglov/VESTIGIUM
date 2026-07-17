package worktree

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
)

// runResult is the outcome of one git run. A non-zero exitCode is carried with a
// nil error so the caller can interpret it; err is set only when git could not
// run to completion (binary missing, killed). The seam mirrors internal/git.
type runResult struct {
	stdout   string
	stderr   string
	exitCode int
}

// gitRunner abstracts git subprocess execution so the package can be unit-tested
// without a real git binary. Unlike internal/git, git operations here run in an
// explicit directory (repository root or the temporary worktree).
type gitRunner interface {
	run(ctx context.Context, dir string, args ...string) (runResult, error)
}

// execGitRunner is the real runner backed by os/exec.
type execGitRunner struct{}

func (execGitRunner) run(ctx context.Context, dir string, args ...string) (runResult, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := runResult{stdout: stdout.String(), stderr: stderr.String()}
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.exitCode = exitErr.ExitCode()
			return res, nil
		}
		return res, err
	}
	return res, nil
}

// testRunner abstracts running the user's test command inside a directory so the
// run_n experiment can be unit-tested without spawning real processes. A non-zero
// exit is a test failure returned with a nil error; err is set only when the
// command could not run.
type testRunner interface {
	run(ctx context.Context, dir string, argv []string) (exitCode int, err error)
}

// execTestRunner is the real runner backed by os/exec. It runs argv without a
// shell with cmd.Dir set to the worktree; output is discarded (only the exit code
// matters for run_n).
type execTestRunner struct{}

func (execTestRunner) run(ctx context.Context, dir string, argv []string) (int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	err := cmd.Run()
	if err != nil {
		// A run killed on the deadline must not read as a test failure: the
		// deadline takes priority over the *exec.ExitError the kill produces, so runN
		// can tell "timed out" from "test failed".
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return 0, err
	}
	return 0, nil
}

// Report is the outcome of an experiment plus signals outside the contract
// composition of model.ExperimentResult.
type Report struct {
	Result model.ExperimentResult
	// DirtyWorkTree reports that the user's working tree had uncommitted changes
	// when the experiment started: a failure caused by uncommitted code may not
	// reproduce in the worktree (run_n would show 0/N). The orchestrator surfaces
	// this as a warning through the output layer.
	DirtyWorkTree bool
	// EnvIncomplete reports that the main tree holds gitignored dependency
	// directories (node_modules, .venv, target, …) that a git-tracked worktree lacks,
	// so an experiment there may reflect missing dependencies rather than the real
	// defect — a false N/N reproduction or a bisect culprit that is only where the
	// dependency became required. Detection only; the orchestrator
	// surfaces it as a warning and provisioning stays a fast-follow.
	EnvIncomplete bool
}

// knownDepDirs are dependency directories an install/build step creates and a
// project typically gitignores; a git-tracked worktree lacks them. Matched
// only when present in the main tree AND confirmed ignored, so a project that
// tracks one of these names is not flagged.
var knownDepDirs = []string{
	"node_modules", ".venv", "venv", "vendor", "target", "dist", "build", ".gradle",
}

// Run executes the experiment described by h in a fresh temporary worktree and
// returns its structured result. testCmd is the user's runner-agnostic test
// command (argv, no shell). deterministicConfirmed is set by the orchestrator
// after a prior N-of-N run_n and gates the bisect experiment. The working tree is
// never modified; the worktree is always removed, including on error.
func Run(ctx context.Context, root string, h model.Hypothesis, testCmd []string, deterministicConfirmed bool) (Report, error) {
	return runWith(ctx, root, h, testCmd, deterministicConfirmed, execGitRunner{}, execTestRunner{})
}

// runWith is the injection seam: it runs the experiment over arbitrary git and
// test runners so tests drive the package without real subprocesses.
func runWith(ctx context.Context, root string, h model.Hypothesis, testCmd []string, deterministicConfirmed bool, g gitRunner, t testRunner) (Report, error) {
	// Validate the kind and preconditions before any side effect (no worktree).
	switch h.ExperimentKind {
	case model.ExperimentRunN, model.ExperimentBisect:
	default:
		return Report{}, errUnknownKind(string(h.ExperimentKind))
	}
	if h.ExperimentKind == model.ExperimentBisect && !deterministicConfirmed {
		return Report{}, errBisectPrecondition()
	}
	if len(testCmd) == 0 {
		return Report{}, errEmptyTestCmd()
	}

	// The dirty-tree check reads the main working tree only; the experiment runs
	// against the committed state inside the worktree regardless.
	dirty, err := workTreeDirty(ctx, g, root)
	if err != nil {
		return Report{}, err
	}
	// Detect gitignored dependencies present here but absent from the worktree.
	envIncomplete := depsIncomplete(ctx, g, root)

	var result model.ExperimentResult
	switch h.ExperimentKind {
	case model.ExperimentRunN:
		result, err = runN(ctx, root, h, testCmd, g, t)
	case model.ExperimentBisect:
		result, err = bisect(ctx, root, h, testCmd, g, t)
	}
	if err != nil {
		return Report{}, err
	}
	return Report{Result: result, DirtyWorkTree: dirty, EnvIncomplete: envIncomplete}, nil
}

// depsIncomplete reports whether the main tree holds a gitignored dependency
// directory that the git-tracked worktree will lack. A directory counts only
// when it both exists on disk here and is confirmed ignored by `git check-ignore`
// (exit 0 = ignored), so a project that tracks a directory of the same name is not
// flagged. Errors and non-ignored matches are skipped rather than surfaced — this
// is an advisory signal, not a precondition.
func depsIncomplete(ctx context.Context, g gitRunner, root string) bool {
	for _, dir := range knownDepDirs {
		if info, err := os.Stat(filepath.Join(root, dir)); err != nil || !info.IsDir() {
			continue
		}
		res, err := g.run(ctx, root, "check-ignore", dir)
		if err != nil {
			continue
		}
		if res.exitCode == 0 {
			return true
		}
	}
	return false
}

// workTreeDirty reports whether the main working tree has uncommitted changes.
// It is the first git command run, so it is also where "not a git repository"
// surfaces; that case gets a domain hint rather than a bare git message.
func workTreeDirty(ctx context.Context, g gitRunner, root string) (bool, error) {
	res, err := g.run(ctx, root, "status", "--porcelain")
	if err != nil {
		return false, errGit("git status", err.Error())
	}
	if res.exitCode != 0 {
		stderr := strings.TrimSpace(res.stderr)
		if strings.Contains(stderr, "not a git repository") {
			return false, errNotRepo(stderr)
		}
		return false, errGit("git status", stderr)
	}
	return strings.TrimSpace(res.stdout) != "", nil
}

// addWorktree creates a detached temporary worktree at commit and returns its
// path together with a cleanup function. The cleanup tears the worktree down and
// removes the temporary directory; it uses a background context so teardown is
// not skipped when the caller's context is already cancelled. On failure the
// temporary directory is removed and no cleanup is returned.
func addWorktree(ctx context.Context, g gitRunner, root, commit string) (string, func(), error) {
	parent, err := os.MkdirTemp("", "vestigium-wt-")
	if err != nil {
		return "", nil, errGit("create temp worktree dir", err.Error())
	}
	wt := filepath.Join(parent, "wt")

	res, err := g.run(ctx, root, "worktree", "add", "--detach", wt, commit)
	if err != nil {
		removeWorktreeDir(g, root, parent)
		return "", nil, errGit("git worktree add", err.Error())
	}
	if res.exitCode != 0 {
		removeWorktreeDir(g, root, parent)
		return "", nil, errWorktreeAdd(strings.TrimSpace(res.stderr))
	}

	cleanup := func() {
		bg := context.Background()
		_, _ = g.run(bg, root, "worktree", "remove", "--force", wt)
		_, _ = g.run(bg, root, "worktree", "prune")
		_ = os.RemoveAll(parent)
	}
	return wt, cleanup, nil
}

// removeWorktreeDir tears down a partially created worktree on an add-error path:
// it removes the temp directory and prunes any stale registration `git worktree
// add` may have written under .git/worktrees before failing. It runs on a
// background context so teardown is not skipped when the caller's context is
// already cancelled.
func removeWorktreeDir(g gitRunner, root, parent string) {
	_ = os.RemoveAll(parent)
	_, _ = g.run(context.Background(), root, "worktree", "prune")
}

// errGit reports a git operation that could not run to completion (binary
// missing, killed, non-zero status on a query). Exit code 3 (ExitEnvironment).
func errGit(what, cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: what + " failed",
		Cause:   cause,
	}
}

// errNotRepo reports that the command ran outside a git repository, which the
// worktree experiments require. Exit code 3 (ExitEnvironment), with a hint
// distinct from the bare git status message.
func errNotRepo(cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: "git status failed",
		Cause:   cause,
		Hint:    "run inside a git repository",
	}
}

// errEmptyTestCmd reports that no test command was provided to the experiment.
// Exit code 1 (ExitInternal): testCmd comes from the internal pipeline, not
// a direct user flag; this guard is defense in depth against an empty argv.
func errEmptyTestCmd() *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitInternal,
		Message: "no test command to run the experiment",
	}
}

// errWorktreeAdd reports that a temporary worktree could not be created, i.e. the
// repository state is incompatible with worktree isolation. Exit code 3
// (ExitEnvironment).
func errWorktreeAdd(cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: "git worktree add failed",
		Cause:   cause,
		Hint:    "the repository state may be incompatible with worktree isolation",
	}
}

// errBisectPrecondition reports that bisect was requested without a determinism
// confirmation from a prior N-of-N run: a non-deterministic criterion breaks the
// binary search. Exit code 1 (ExitInternal): this is a
// caller (orchestrator) contract violation, not an environment failure.
func errBisectPrecondition() *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitInternal,
		Message: "git bisect requires a confirmed deterministic failure",
		Cause:   "run the N-times experiment first and reach an N-of-N outcome before bisecting",
	}
}

// errUnknownKind reports an experiment kind outside the contract enum. Exit code
// 1 (ExitInternal): the hypothesis is produced by the model layer.
func errUnknownKind(kind string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitInternal,
		Message: "unknown experiment kind " + strconv.Quote(kind),
	}
}
