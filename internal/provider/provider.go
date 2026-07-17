package provider

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/KirKruglov/vestigium/internal/output"
)

// callTimeout bounds a single headless call. It is an internal constant, not a
// config key. Exceeding it is treated as vendor unavailability.
const callTimeout = 3 * time.Minute

// Tier is the internal call tier. It is not exposed in config and does not grow
// in 0.1.0.
type Tier int

const (
	// TierReasoning drives roles A and B: the vendor's default model is used and
	// no model flag is passed.
	TierReasoning Tier = iota
	// TierCheap drives affected-file/error-class extraction and symptom
	// signature build/match: the cheap tier of role A's vendor, falling back to
	// the default model when the vendor has no distinct cheap tier.
	TierCheap
)

// Request is a single model call.
type Request struct {
	Prompt string
	Tier   Tier
}

// Response is the parsed model output. The raw transport (JSON / JSON Lines) is
// a wrapper detail and does not leak here.
type Response struct {
	Text string // final assistant text parsed from the vendor's output
}

// Provider is a single vendor wrapper over its official CLI. Adding a vendor
// means adding a wrapper that satisfies this interface; the role protocol and
// the rest of the code do not change (ARCHITECTURE.md §4).
type Provider interface {
	Invoke(ctx context.Context, req Request) (Response, error)
	Vendor() string
}

// runResult is the outcome of one subprocess run. A non-zero exitCode is carried
// with a nil error so the caller can interpret it; err is set only when the
// process could not run to a normal completion (start failure, kill, timeout).
type runResult struct {
	stdout   []byte
	stderr   []byte
	exitCode int
}

// runner abstracts subprocess execution so wrappers can be unit-tested without
// invoking real vendor CLIs (the injection mirrors the io.Writer seam in
// output.New).
type runner interface {
	run(ctx context.Context, name string, args []string, stdin string) (runResult, error)
}

// execRunner is the real runner backed by os/exec. dir is the working directory
// for the subprocess (the repository root), so a call from a subdirectory still
// sees the repo context; an empty dir inherits the process CWD.
type execRunner struct{ dir string }

// run executes name with args, feeding stdin when non-empty, and captures both
// streams. A non-zero exit is returned in runResult with a nil error; any other
// failure (binary missing, killed by context) is returned as the error. A call
// killed on the layer deadline returns ctx.Err() so the timeout is classified as
// a timeout, not a stray non-zero exit: exec.CommandContext kills the child
// with a signal, and cmd.Run() then reports an *exec.ExitError whose own error
// takes priority over ctx.Err(), so the deadline must be checked explicitly.
func (e execRunner) run(ctx context.Context, name string, args []string, stdin string) (runResult, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = e.dir
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := runResult{stdout: stdout.Bytes(), stderr: stderr.Bytes()}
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

// classify maps a subprocess outcome to a provider CodedError, or nil when the
// call succeeded. It is shared by the vendor wrappers so the limit/timeout/
// unavailability cascade lives in one place: a deadline is a timeout, a limit
// marker in the combined output is exhaustion, anything else is unavailability.
func classify(vendor string, err error, res runResult) error {
	combined := string(res.stderr) + string(res.stdout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errUnavailable(vendor, "call timed out")
		}
		if looksLikeLimit(combined) {
			return errLimit(vendor)
		}
		return errUnavailable(vendor, err.Error())
	}
	if res.exitCode != 0 {
		if looksLikeLimit(combined) {
			return errLimit(vendor)
		}
		return errUnavailable(vendor, strings.TrimSpace(string(res.stderr)))
	}
	return nil
}

// errUnavailable reports a vendor that could not be reached: missing binary,
// crash, non-zero exit, or timeout. Exit code 4 (ExitProvider).
func errUnavailable(vendor, cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitProvider,
		Message: "provider " + vendor + " is unavailable",
		Cause:   cause,
		Hint:    "ensure " + vendor + " is installed and authenticated",
	}
}

// errLimit reports a vendor whose usage limit is exhausted.
// Re-assigning roles on exhaustion is fast-follow; here it is a clear error.
// Exit code 4 (ExitProvider).
func errLimit(vendor string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitProvider,
		Message: "vendor " + vendor + " usage limit reached",
		Hint:    "wait for the quota to reset or set a different vendor for the role in config",
	}
}

// errBadResponse reports output that ran but could not be parsed into a
// Response. Exit code 4 (ExitProvider).
func errBadResponse(vendor, cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitProvider,
		Message: "provider " + vendor + " returned an unreadable response",
		Cause:   cause,
	}
}

// looksLikeLimit reports whether combined vendor output carries a surface marker
// of an exhausted usage limit (detected shallowly).
func looksLikeLimit(output string) bool {
	lower := strings.ToLower(output)
	for _, marker := range []string{"usage limit", "rate limit", "quota", "too many requests"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
