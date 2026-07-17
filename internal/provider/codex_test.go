package provider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/output"
)

// assertProviderCode fails unless err unwraps to a *output.CodedError with the
// provider exit code (4).
func assertProviderCode(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("error is not *output.CodedError: %v", err)
	}
	if ce.Code != output.ExitProvider {
		t.Errorf("code = %d, want %d (ExitProvider)", ce.Code, output.ExitProvider)
	}
}

func TestCodexInvokeArgs(t *testing.T) {
	fr := &fakeRunner{
		fn: func(name string, args []string, stdin string) (runResult, error) {
			return runResult{
				stdout: []byte(`{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}`),
			}, nil
		},
	}
	c := newCodexProvider(fr)

	if _, err := c.Invoke(context.Background(), Request{Prompt: "why did the test fail?", Tier: TierReasoning}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	if fr.name != "codex" {
		t.Errorf("binary = %q, want codex", fr.name)
	}
	// The prompt is fed over stdin, never as an argument.
	if fr.stdin != "why did the test fail?" {
		t.Errorf("stdin = %q, want the prompt", fr.stdin)
	}
	for _, want := range []string{"exec", "--json", "--sandbox", "read-only", "--color", "never"} {
		if !argsContain(fr.args, want) {
			t.Errorf("args missing %q: %v", want, fr.args)
		}
	}
	// --sandbox is followed by read-only; --color by never.
	if !argsAdjacent(fr.args, "--sandbox", "read-only") {
		t.Errorf("--sandbox not followed by read-only: %v", fr.args)
	}
	if !argsAdjacent(fr.args, "--color", "never") {
		t.Errorf("--color not followed by never: %v", fr.args)
	}
	// Reasoning tier passes no model flag.
	if argsContain(fr.args, "-m") {
		t.Errorf("reasoning tier must not pass -m: %v", fr.args)
	}
	// The prompt never appears as a positional argument.
	if argsContain(fr.args, "why did the test fail?") {
		t.Errorf("prompt must not be passed as an argument: %v", fr.args)
	}
}

// TestCodexInvokeDashLeadingPrompt checks that a prompt beginning with '-' (a
// stack trace or file contents) is never parsed as a codex flag. Feeding it
// over stdin keeps it out of args entirely.
func TestCodexInvokeDashLeadingPrompt(t *testing.T) {
	const prompt = "--sandbox danger: this is the failure output, not a flag"
	fr := &fakeRunner{
		fn: func(name string, args []string, stdin string) (runResult, error) {
			return runResult{
				stdout: []byte(`{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}`),
			}, nil
		},
	}
	c := newCodexProvider(fr)

	if _, err := c.Invoke(context.Background(), Request{Prompt: prompt, Tier: TierReasoning}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if fr.stdin != prompt {
		t.Errorf("stdin = %q, want the dash-leading prompt", fr.stdin)
	}
	if argsContain(fr.args, prompt) {
		t.Errorf("dash-leading prompt must not reach args: %v", fr.args)
	}
}

func TestCodexInvokeCheapTierNoModel(t *testing.T) {
	fr := &fakeRunner{
		fn: func(name string, args []string, stdin string) (runResult, error) {
			return runResult{
				stdout: []byte(`{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}`),
			}, nil
		},
	}
	c := newCodexProvider(fr)

	if _, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierCheap}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	// codex has no cheap alias (codexCheapModel == ""), so no -m is sent.
	if argsContain(fr.args, "-m") {
		t.Errorf("cheap tier must fall back to default (no -m): %v", fr.args)
	}
}

func TestCodexInvokeParse(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
		want   string
	}{
		{
			name: "form 1 item.completed agent_message",
			stdout: `{"type":"thread.started","thread_id":"t1"}
{"type":"item.started","item":{"type":"reasoning"}}
{"type":"item.completed","item":{"type":"agent_message","text":"final answer"}}`,
			want: "final answer",
		},
		{
			name: "form 2 msg agent_message",
			stdout: `{"msg":{"type":"task_started"}}
{"msg":{"type":"agent_message","message":"answer via msg"}}`,
			want: "answer via msg",
		},
		{
			name: "form 3 message assistant content blocks",
			stdout: `{"type":"message","role":"user","content":[{"type":"text","text":"ignored"}]}
{"type":"message","role":"assistant","content":[{"type":"text","text":"hello "},{"type":"text","text":"world"}]}`,
			want: "hello world",
		},
		{
			name: "last non-empty wins",
			stdout: `{"type":"item.completed","item":{"type":"agent_message","text":"first"}}
{"type":"item.completed","item":{"type":"agent_message","text":"second"}}
{"type":"item.completed","item":{"type":"agent_message","text":"third"}}`,
			want: "third",
		},
		{
			name: "blank and broken lines skipped",
			stdout: `
not json at all
{"type":"item.completed","item":{"type":"agent_message","text":"survivor"}}
{broken
`,
			want: "survivor",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fr := &fakeRunner{
				fn: func(name string, args []string, stdin string) (runResult, error) {
					return runResult{stdout: []byte(tc.stdout)}, nil
				},
			}
			c := newCodexProvider(fr)

			resp, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierReasoning})
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if resp.Text != tc.want {
				t.Errorf("Text = %q, want %q", resp.Text, tc.want)
			}
		})
	}
}

func TestCodexInvokeNoMessage(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
	}{
		{"empty stdout", ""},
		{"only noise", "not json\n{broken}\n{\"type\":\"item.started\"}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fr := &fakeRunner{
				fn: func(name string, args []string, stdin string) (runResult, error) {
					return runResult{stdout: []byte(tc.stdout)}, nil
				},
			}
			c := newCodexProvider(fr)

			_, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierReasoning})
			assertProviderCode(t, err)
			var ce *output.CodedError
			errors.As(err, &ce)
			if ce.Cause != "no agent message in output" {
				t.Errorf("cause = %q, want %q", ce.Cause, "no agent message in output")
			}
		})
	}
}

func TestCodexInvokeNonZeroExit(t *testing.T) {
	fr := &fakeRunner{
		fn: func(name string, args []string, stdin string) (runResult, error) {
			return runResult{stderr: []byte("codex: boom\n"), exitCode: 1}, nil
		},
	}
	c := newCodexProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierReasoning})
	assertProviderCode(t, err)
	var ce *output.CodedError
	errors.As(err, &ce)
	if ce.Cause != "codex: boom" {
		t.Errorf("cause = %q, want trimmed stderr", ce.Cause)
	}
}

func TestCodexInvokeNonZeroExitLimit(t *testing.T) {
	fr := &fakeRunner{
		fn: func(name string, args []string, stdin string) (runResult, error) {
			return runResult{stderr: []byte("error: rate limit exceeded"), exitCode: 1}, nil
		},
	}
	c := newCodexProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierReasoning})
	assertProviderCode(t, err)
	if got := strings.ToLower(err.Error()); !strings.Contains(got, "usage limit") {
		t.Errorf("expected usage-limit error, got %q", err.Error())
	}
}

func TestCodexInvokeRunError(t *testing.T) {
	fr := &fakeRunner{
		fn: func(name string, args []string, stdin string) (runResult, error) {
			return runResult{}, errors.New(`exec: "codex": executable file not found in $PATH`)
		},
	}
	c := newCodexProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierReasoning})
	assertProviderCode(t, err)
}

func TestCodexInvokeTimeout(t *testing.T) {
	fr := &fakeRunner{
		fn: func(name string, args []string, stdin string) (runResult, error) {
			return runResult{}, context.DeadlineExceeded
		},
	}
	c := newCodexProvider(fr)

	_, err := c.Invoke(context.Background(), Request{Prompt: "p", Tier: TierReasoning})
	assertProviderCode(t, err)
	if got := err.Error(); !strings.Contains(got, "timed out") {
		t.Errorf("expected timeout cause, got %q", got)
	}
}

// argsAdjacent reports whether flag appears immediately followed by value.
func argsAdjacent(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}
