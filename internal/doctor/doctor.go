// Package doctor implements the environment check behind `vestigium doctor`.
// It verifies three things: the claude CLI is on PATH and responds, the codex
// CLI is on PATH and responds, and the working directory is a git repository.
// The git verdict is supplied by the caller as a bool so this
// package stays free of the git and loop packages; it depends only on
// internal/output for the shared exit-code table and error shape.
//
// The subprocess seam (prober) mirrors internal/git and internal/provider so
// callers can unit-test without real claude/codex binaries.
package doctor

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/KirKruglov/vestigium/internal/output"
)

// Outcome is the machine-stable result of a single check.
type Outcome int

const (
	OutcomePass          Outcome = iota // check passed
	OutcomeMissing                      // binary not found on PATH
	OutcomeNotResponding                // binary present but --version failed
	OutcomeNotRepo                      // working directory is not a git repository
)

// Mode selects which checks are critical to the exit code. In autolaunch the
// working directory must be a git repository; standalone tolerates its absence.
type Mode int

const (
	ModeStandalone Mode = iota // `vestigium doctor` run on its own
	ModeAutolaunch             // run implicitly before a debug loop
)

// Check is one environment check with its outcome and, when it did not pass, a
// fix instruction.
type Check struct {
	Name        string  // "claude", "codex", "git repository" — machine-stable
	Outcome     Outcome // result of the check
	Critical    bool    // whether a non-pass drives the exit code
	Instruction string  // how to fix a non-pass; empty on pass
	Detail      string  // version on pass / reason on failure (optional)
}

// Passed reports whether the check succeeded.
func (c Check) Passed() bool { return c.Outcome == OutcomePass }

// Report is the full result of an environment check run.
type Report struct {
	Checks []Check
	Mode   Mode
}

// OK reports whether no critical check failed.
func (r Report) OK() bool {
	for _, c := range r.Checks {
		if c.Critical && !c.Passed() {
			return false
		}
	}
	return true
}

// CriticalFailure returns a CodedError (exit code 3, ExitEnvironment) when a
// critical check failed, or nil when the environment is OK.
func (r Report) CriticalFailure() *output.CodedError {
	if r.OK() {
		return nil
	}
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: "environment check failed",
		Hint:    "resolve the failed checks reported above",
	}
}

// versionProbeTimeout bounds a single `<bin> --version` invocation.
const versionProbeTimeout = 5 * time.Second

// binResult is the outcome of probing one binary. found reports presence on
// PATH; responded reports that --version succeeded; version is its trimmed
// output.
type binResult struct {
	found     bool
	responded bool
	version   string
}

// prober abstracts binary probing so the package can be unit-tested without real
// claude/codex binaries (the seam mirrors internal/git and internal/provider).
type prober interface {
	probe(ctx context.Context, bin string) binResult
}

// execProber is the real prober backed by os/exec.
type execProber struct{}

func (execProber) probe(ctx context.Context, bin string) binResult {
	if _, err := exec.LookPath(bin); err != nil {
		return binResult{} // missing from PATH
	}
	pctx, cancel := context.WithTimeout(ctx, versionProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(pctx, bin, "--version").Output()
	if err != nil {
		return binResult{found: true} // present but not responding
	}
	return binResult{found: true, responded: true, version: strings.TrimSpace(string(out))}
}

// Run runs the three environment checks. repoOK is the caller-resolved git
// verdict (true when the working directory is a git repository).
//
// Named Run rather than Check because the package already exports a Check type
// (the per-check result); Go forbids a type and a function sharing a name.
func Run(ctx context.Context, mode Mode, repoOK bool) Report {
	return checkWith(ctx, mode, repoOK, execProber{})
}

// checkWith is the injection seam: it runs the checks over an arbitrary prober
// so tests drive the package without real binaries. Checks are built in the
// stable order claude, codex, git.
func checkWith(ctx context.Context, mode Mode, repoOK bool, p prober) Report {
	checks := []Check{
		binaryCheck(ctx, p, "claude"),
		binaryCheck(ctx, p, "codex"),
		gitCheck(mode, repoOK),
	}
	return Report{Checks: checks, Mode: mode}
}

// binaryCheck probes one CLI binary and maps its result to a Check. claude and
// codex are always critical.
func binaryCheck(ctx context.Context, p prober, bin string) Check {
	res := p.probe(ctx, bin)
	c := Check{Name: bin, Critical: true}
	switch {
	case !res.found:
		c.Outcome = OutcomeMissing
		c.Instruction = "install the " + bin + " CLI and put it on your PATH"
	case !res.responded:
		c.Outcome = OutcomeNotResponding
		c.Instruction = "run `" + bin + "` once to authenticate, or reinstall it"
	default:
		c.Outcome = OutcomePass
		c.Detail = res.version
	}
	return c
}

// gitCheck maps the caller's git verdict to a Check. It is critical only in
// autolaunch mode.
func gitCheck(mode Mode, repoOK bool) Check {
	c := Check{Name: "git repository", Critical: mode == ModeAutolaunch}
	if repoOK {
		c.Outcome = OutcomePass
		return c
	}
	c.Outcome = OutcomeNotRepo
	c.Instruction = "run `git init`, or run vestigium inside a git repository"
	return c
}
