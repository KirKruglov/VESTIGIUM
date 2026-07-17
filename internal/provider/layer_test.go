package provider

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/KirKruglov/vestigium/internal/config"
	"github.com/KirKruglov/vestigium/internal/model"
)

// blockingRunner blocks until the call context is cancelled, then returns its
// error. It mirrors what the real execRunner now does on a deadline (returns
// ctx.Err() rather than folding the kill into a non-zero exit), so it
// exercises the real Layer.invoke timeout wiring (context.WithTimeout).
type blockingRunner struct{}

func (blockingRunner) run(ctx context.Context, _ string, _ []string, _ string) (runResult, error) {
	<-ctx.Done()
	return runResult{}, ctx.Err()
}

// TestExecRunnerTimeoutReturnsDeadline proves the real execRunner (not a fake)
// returns context.DeadlineExceeded when the deadline fires, rather than folding
// the kill signal into a non-zero exit code. This is the production path the
// dead context.DeadlineExceeded branch of classify depends on.
func TestExecRunnerTimeoutReturnsDeadline(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("sleep not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err := execRunner{}.run(ctx, "sleep", []string{"5"}, "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("execRunner on a fired deadline: err = %v, want context.DeadlineExceeded", err)
	}
	// And the shared classifier maps that to a code-4 timeout.
	if e := classify("claude", err, runResult{}); e == nil || !strings.Contains(e.Error(), "timed out") {
		t.Fatalf("classify(deadline) = %v, want a timeout error", e)
	}
}

// TestLayerInvokeRealTimeout checks that a call outlasting Layer.timeout is cut
// off by the layer's own context deadline and surfaces as a provider timeout.
func TestLayerInvokeRealTimeout(t *testing.T) {
	l := newLayer(config.Default().Models, blockingRunner{})
	l.timeout = 20 * time.Millisecond // override the 3-minute production timeout

	start := time.Now()
	_, err := l.InvokeCheap(context.Background(), "p")
	elapsed := time.Since(start)

	assertProviderCode(t, err)
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expected a timeout error, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("timeout did not fire promptly: took %v", elapsed)
	}
}

// okRunner returns a runner that answers with a valid response for whichever
// vendor is invoked, so role/tier routing can be asserted end to end.
func okRunner() *fakeRunner {
	return &fakeRunner{fn: func(name string, _ []string, _ string) (runResult, error) {
		if name == "codex" {
			return runResult{stdout: []byte(`{"type":"item.completed","item":{"type":"agent_message","text":"codex-reply"}}`)}, nil
		}
		return runResult{stdout: []byte(`{"type":"result","is_error":false,"result":"claude-reply"}`)}, nil
	}}
}

func TestLayerRoleRoutingDefaults(t *testing.T) {
	r := okRunner()
	l := newLayer(config.Default().Models, r) // A=claude, B=codex

	if _, err := l.InvokeRole(context.Background(), model.RoleA, "p"); err != nil {
		t.Fatalf("role A: unexpected error: %v", err)
	}
	if r.name != "claude" {
		t.Errorf("role A: ran %q, want claude", r.name)
	}
	if argsContain(r.args, "--model") {
		t.Errorf("reasoning tier must not pass a model flag, got %v", r.args)
	}

	if _, err := l.InvokeRole(context.Background(), model.RoleB, "p"); err != nil {
		t.Fatalf("role B: unexpected error: %v", err)
	}
	if r.name != "codex" {
		t.Errorf("role B: ran %q, want codex", r.name)
	}
	if argsContain(r.args, "-m") {
		t.Errorf("reasoning tier must not pass a model flag, got %v", r.args)
	}
}

func TestLayerCheapUsesRoleAVendor(t *testing.T) {
	r := okRunner()
	l := newLayer(config.Default().Models, r) // A=claude

	resp, err := l.InvokeCheap(context.Background(), "p")
	if err != nil {
		t.Fatalf("cheap: unexpected error: %v", err)
	}
	if r.name != "claude" {
		t.Errorf("cheap ran %q, want role A vendor claude", r.name)
	}
	if !argsContain(r.args, "--model") || !argsContain(r.args, "haiku") {
		t.Errorf("cheap tier must select claude cheap model, got %v", r.args)
	}
	if resp.Text != "claude-reply" {
		t.Errorf("cheap Text = %q, want claude-reply", resp.Text)
	}
}

func TestLayerVendorFor(t *testing.T) {
	l := newLayer(config.Default().Models, okRunner()) // A=claude, B=codex
	if got := l.VendorFor(model.RoleA); got != "claude" {
		t.Errorf("VendorFor(A) = %q, want claude", got)
	}
	if got := l.VendorFor(model.RoleB); got != "codex" {
		t.Errorf("VendorFor(B) = %q, want codex", got)
	}

	o := newLayer(config.Models{A: "codex", B: "claude"}, okRunner())
	if got := o.VendorFor(model.RoleA); got != "codex" {
		t.Errorf("overridden VendorFor(A) = %q, want codex", got)
	}
	if got := o.VendorFor(model.RoleB); got != "claude" {
		t.Errorf("overridden VendorFor(B) = %q, want claude", got)
	}
}

func TestLayerRoleOverride(t *testing.T) {
	r := okRunner()
	l := newLayer(config.Models{A: "codex", B: "claude"}, r)

	if _, err := l.InvokeRole(context.Background(), model.RoleA, "p"); err != nil {
		t.Fatalf("role A: unexpected error: %v", err)
	}
	if r.name != "codex" {
		t.Errorf("overridden role A: ran %q, want codex", r.name)
	}

	if _, err := l.InvokeRole(context.Background(), model.RoleB, "p"); err != nil {
		t.Fatalf("role B: unexpected error: %v", err)
	}
	if r.name != "claude" {
		t.Errorf("overridden role B: ran %q, want claude", r.name)
	}

	// Cheap now routes to codex (role A), which has no distinct cheap model.
	if _, err := l.InvokeCheap(context.Background(), "p"); err != nil {
		t.Fatalf("cheap: unexpected error: %v", err)
	}
	if r.name != "codex" {
		t.Errorf("cheap ran %q, want overridden role A vendor codex", r.name)
	}
	if argsContain(r.args, "-m") {
		t.Errorf("codex has no cheap model; must fall back to default, got %v", r.args)
	}
}
