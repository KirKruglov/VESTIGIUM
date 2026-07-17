package provider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/output"
)

// providerCode extracts the exit code of a *output.CodedError, failing the test
// when err is not one.
func providerCode(t *testing.T, err error) int {
	t.Helper()
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *output.CodedError, got %T: %v", err, err)
	}
	return ce.Code
}

func TestClaudeReasoningArgs(t *testing.T) {
	var captured []string
	fr := &fakeRunner{fn: func(_ string, args []string, _ string) (runResult, error) {
		captured = args
		return runResult{stdout: []byte(`{"is_error":false,"result":"ok"}`)}, nil
	}}
	c := newClaudeProvider(fr)

	if _, err := c.Invoke(context.Background(), Request{Prompt: "why flaky?", Tier: TierReasoning}); err != nil {
		t.Fatalf("Invoke: unexpected error %v", err)
	}

	if !argsContain(captured, "-p") {
		t.Errorf("args missing -p: %v", captured)
	}
	if !argsContain(captured, "--output-format") || !argsContain(captured, "json") {
		t.Errorf("args missing --output-format json: %v", captured)
	}
	if !argsContain(captured, "--allowedTools") || !argsContain(captured, "Read,Grep,Glob") {
		t.Errorf("args missing --allowedTools Read,Grep,Glob: %v", captured)
	}
	// Read-only enforcement: ambient user/project settings are neutralized
	// via --setting-sources "" so the allow-list is the sole permission authority;
	// otherwise a permissive settings.json lets the model write to the tree.
	if !argsAdjacent(captured, "--setting-sources", "") {
		t.Errorf("args must isolate ambient settings via --setting-sources \"\": %v", captured)
	}
	if argsContain(captured, "--model") {
		t.Errorf("reasoning tier must not pass --model: %v", captured)
	}

	// Prompt travels via stdin, never as a positional argument.
	if fr.stdin != "why flaky?" {
		t.Errorf("stdin = %q, want prompt", fr.stdin)
	}
	if argsContain(captured, "why flaky?") {
		t.Errorf("prompt leaked into args: %v", captured)
	}

	// Read-only guarantee: no mutating tool may appear in allowedTools.
	joined := strings.Join(captured, " ")
	for _, banned := range []string{"Edit", "Write", "Bash"} {
		if strings.Contains(joined, banned) {
			t.Errorf("allowedTools must stay read-only, found %q in %v", banned, captured)
		}
	}
}

func TestClaudeCheapArgs(t *testing.T) {
	var captured []string
	fr := &fakeRunner{fn: func(_ string, args []string, _ string) (runResult, error) {
		captured = args
		return runResult{stdout: []byte(`{"is_error":false,"result":"ok"}`)}, nil
	}}
	c := newClaudeProvider(fr)

	if _, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierCheap}); err != nil {
		t.Fatalf("Invoke: unexpected error %v", err)
	}

	if !argsContain(captured, "--model") {
		t.Errorf("cheap tier must pass --model: %v", captured)
	}
	if !argsContain(captured, claudeCheapModel) {
		t.Errorf("cheap tier must pass %q model: %v", claudeCheapModel, captured)
	}
}

func TestClaudeInvokeSuccess(t *testing.T) {
	fr := &fakeRunner{fn: func(_ string, _ []string, _ string) (runResult, error) {
		return runResult{stdout: []byte(`{"type":"result","subtype":"success","is_error":false,"result":"hello"}`)}, nil
	}}
	c := newClaudeProvider(fr)

	resp, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierReasoning})
	if err != nil {
		t.Fatalf("Invoke: unexpected error %v", err)
	}
	if resp.Text != "hello" {
		t.Errorf("Text = %q, want %q", resp.Text, "hello")
	}
}

func TestClaudeIsErrorLimit(t *testing.T) {
	fr := &fakeRunner{fn: func(_ string, _ []string, _ string) (runResult, error) {
		return runResult{stdout: []byte(`{"is_error":true,"result":"usage limit reached, try later"}`)}, nil
	}}
	c := newClaudeProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p"})
	if code := providerCode(t, err); code != output.ExitProvider {
		t.Fatalf("is_error limit code = %d, want %d", code, output.ExitProvider)
	}
	if !strings.Contains(err.Error(), "usage limit") {
		t.Errorf("expected limit message, got %q", err.Error())
	}
}

func TestClaudeIsErrorUnavailable(t *testing.T) {
	fr := &fakeRunner{fn: func(_ string, _ []string, _ string) (runResult, error) {
		return runResult{stdout: []byte(`{"is_error":true,"result":"model refused the request"}`)}, nil
	}}
	c := newClaudeProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p"})
	if code := providerCode(t, err); code != output.ExitProvider {
		t.Fatalf("is_error unavailable code = %d, want %d", code, output.ExitProvider)
	}
	if strings.Contains(err.Error(), "usage limit reached") {
		t.Errorf("plain error must not be classified as a limit: %q", err.Error())
	}
}

func TestClaudeNonZeroExit(t *testing.T) {
	fr := &fakeRunner{fn: func(_ string, _ []string, _ string) (runResult, error) {
		return runResult{stderr: []byte("some crash"), exitCode: 1}, nil
	}}
	c := newClaudeProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p"})
	if code := providerCode(t, err); code != output.ExitProvider {
		t.Fatalf("non-zero exit code = %d, want %d", code, output.ExitProvider)
	}
}

func TestClaudeNonZeroExitLimit(t *testing.T) {
	fr := &fakeRunner{fn: func(_ string, _ []string, _ string) (runResult, error) {
		return runResult{stderr: []byte("Error: usage limit exceeded"), exitCode: 1}, nil
	}}
	c := newClaudeProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p"})
	if code := providerCode(t, err); code != output.ExitProvider {
		t.Fatalf("non-zero exit limit code = %d, want %d", code, output.ExitProvider)
	}
	if !strings.Contains(err.Error(), "usage limit") {
		t.Errorf("expected limit message, got %q", err.Error())
	}
}

func TestClaudeDeadlineExceeded(t *testing.T) {
	fr := &fakeRunner{fn: func(_ string, _ []string, _ string) (runResult, error) {
		return runResult{}, context.DeadlineExceeded
	}}
	c := newClaudeProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p"})
	if code := providerCode(t, err); code != output.ExitProvider {
		t.Fatalf("timeout code = %d, want %d", code, output.ExitProvider)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expected timeout cause, got %q", err.Error())
	}
}

func TestClaudeBadJSON(t *testing.T) {
	fr := &fakeRunner{fn: func(_ string, _ []string, _ string) (runResult, error) {
		return runResult{stdout: []byte("not json at all")}, nil
	}}
	c := newClaudeProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p"})
	if code := providerCode(t, err); code != output.ExitProvider {
		t.Fatalf("bad JSON code = %d, want %d", code, output.ExitProvider)
	}
}

// claudeProvider must satisfy Provider.
var _ Provider = (*claudeProvider)(nil)
