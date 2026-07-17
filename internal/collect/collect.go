package collect

import (
	"context"
	"errors"
	"os/exec"

	"github.com/KirKruglov/vestigium/internal/git"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
	"github.com/KirKruglov/vestigium/internal/provider"
)

// recentCommitsN is the number of commits pulled into the failure context. It is
// an internal constant, not a config key.
const recentCommitsN = 10

// Source is the discriminated input to collection. The caller decides which
// branch to take: a non-empty Command runs that command; otherwise Stdin carries a
// stacktrace fed without running anything.
type Source struct {
	Command []string // non-empty → run the command
	Stdin   string   // used when Command is empty → stacktrace via stdin
}

// CheapInvoker is the cheap-tier model call collection needs for extraction.
// *provider.Layer satisfies it directly.
type CheapInvoker interface {
	InvokeCheap(ctx context.Context, prompt string) (provider.Response, error)
}

// repoContext is the narrow read-only git surface collection consumes. *git.Repo
// satisfies it; the interface lets unit tests drive collection without a real
// repository while Collect keeps the concrete *git.Repo in its signature.
type repoContext interface {
	RecentCommits(ctx context.Context, n int) (string, error)
	Diff(ctx context.Context) (string, error)
	Blame(ctx context.Context, files []string) (string, error)
}

// cmdResult is the outcome of one test-command run. A non-zero exitCode is a test
// failure carried with a nil error; err is set only when the command could not
// run to completion (binary missing, start failure) — that is a collection error,
// not a test failure.
type cmdResult struct {
	stdout   string
	stderr   string
	exitCode int
}

// commandRunner abstracts running the user's test command so collection can be
// unit-tested without spawning real processes (the seam mirrors provider.runner).
// It is distinct from the git runner: git context runs through *git.Repo.
type commandRunner interface {
	run(ctx context.Context, argv []string) (cmdResult, error)
}

// execCommandRunner is the real runner backed by os/exec. It runs argv without a
// shell in the process's current working directory (cmd.Dir is left unset).
type execCommandRunner struct{}

// run executes argv[0] with argv[1:] and captures both streams. A non-zero exit is
// returned in cmdResult with a nil error; any other failure (binary missing) is
// returned as the error. A run killed on the deadline returns ctx.Err() so a hang
// is not misread as a non-zero test exit. Each stream is captured through a
// bounded buffer so a runaway command cannot exhaust memory.
func (execCommandRunner) run(ctx context.Context, argv []string) (cmdResult, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var stdout, stderr boundedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := cmdResult{stdout: stdout.String(), stderr: stderr.String()}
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

// captureMax bounds how many bytes of each captured stream collection keeps in
// memory: a runaway test command can print unbounded output, but only a bounded
// head and tail are needed for extraction and the prompt. The exact value
// is calibrated against real runs.
const captureMax = 64 * 1024

// boundedBuffer is an io.Writer that retains at most captureMax bytes, keeping the
// head and the tail (a failure signature usually sits at one end) and dropping the
// middle. It reports the full byte count so truncation can be marked.
type boundedBuffer struct {
	head []byte
	tail []byte
	seen int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	b.seen += n
	half := captureMax / 2
	if len(b.head) < half {
		take := min(half-len(b.head), len(p))
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	if len(p) > 0 {
		b.tail = append(b.tail, p...)
		if len(b.tail) > half {
			b.tail = b.tail[len(b.tail)-half:]
		}
	}
	return n, nil
}

// String returns the retained output, inserting a truncation marker when the
// middle was dropped.
func (b *boundedBuffer) String() string {
	if b.seen <= len(b.head)+len(b.tail) {
		return string(b.head) + string(b.tail)
	}
	return string(b.head) + "\n...[output truncated]...\n" + string(b.tail)
}

// Collect gathers the failure context for src using the real subprocess runner.
// The git context comes from repo; extraction uses cheap. Git is required and its
// errors are fatal (ARCHITECTURE.md §6); a failing cheap call is degraded, not
// fatal.
func Collect(ctx context.Context, repo *git.Repo, src Source, cheap CheapInvoker) (model.FailureContext, error) {
	return collectWith(ctx, repo, src, cheap, execCommandRunner{})
}

// collectWith is the injection seam: it collects over an arbitrary command runner
// and a repoContext so tests drive collection without a real command or repository.
func collectWith(ctx context.Context, repo repoContext, src Source, cheap CheapInvoker, cr commandRunner) (model.FailureContext, error) {
	var fc model.FailureContext

	// Input branch: run the command, or take the stacktrace from stdin. The int
	// ExitCode cannot express "unset", so the stdin branch leaves it 0 and relies
	// on InputSource to discriminate.
	if len(src.Command) > 0 {
		res, err := cr.run(ctx, src.Command)
		if err != nil {
			return model.FailureContext{}, errRunCommand(src.Command[0], err.Error())
		}
		fc.TestCommand = src.Command
		fc.Stdout = res.stdout
		fc.Stderr = res.stderr
		fc.ExitCode = res.exitCode
		fc.InputSource = model.InputSourceCommand
	} else {
		fc.Stderr = src.Stdin
		fc.InputSource = model.InputSourceStdin
	}

	// Deterministic git context. Git is mandatory, so its errors are fatal.
	commits, err := repo.RecentCommits(ctx, recentCommitsN)
	if err != nil {
		return model.FailureContext{}, err
	}
	fc.RecentCommits = commits

	diff, err := repo.Diff(ctx)
	if err != nil {
		return model.FailureContext{}, err
	}
	fc.Diff = diff

	// Model extraction. A failing or unparsable cheap call degrades to empty
	// fields; the deterministic context above is already collected.
	fc.AffectedFiles, fc.ErrorClass = extract(ctx, cheap, fc.Stdout, fc.Stderr)

	// Blame follows the extracted files; an empty list yields an empty blame.
	blame, err := repo.Blame(ctx, fc.AffectedFiles)
	if err != nil {
		return model.FailureContext{}, err
	}
	fc.Blame = blame

	return fc, nil
}

// errRunCommand reports that the test command could not be launched (binary
// missing, start failure). This is an environment error, not a test failure — a
// failing test is a non-zero exit code, not an error. The command not being
// runnable is a problem with the environment, not an internal vestigium bug,
// so it maps to exit code 3 (ExitEnvironment).
func errRunCommand(name, cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: "could not run test command " + name,
		Cause:   cause,
		Hint:    "check that the command exists and is executable",
	}
}
