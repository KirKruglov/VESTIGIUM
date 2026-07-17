package provider

import (
	"context"
	"time"

	"github.com/KirKruglov/vestigium/internal/config"
	"github.com/KirKruglov/vestigium/internal/model"
)

// Layer binds the A/B roles to vendor wrappers and routes calls by tier. Role A
// serves hypotheses, role B refutation; the cheap tier always runs
// on role A's vendor. It is the single entry point the loop uses to reach models.
type Layer struct {
	a       Provider
	b       Provider
	timeout time.Duration
}

// New builds a Layer from the resolved model roles, using real subprocesses run
// in the repository root so a call from a subdirectory still sees the repo
// context. The vendor names are already validated by config.Load (claude or
// codex).
func New(models config.Models, root string) *Layer {
	return newLayer(models, execRunner{dir: root})
}

// newLayer is the injection seam: it builds the Layer over an arbitrary runner so
// tests can drive both wrappers without invoking real vendor CLIs.
func newLayer(models config.Models, r runner) *Layer {
	return &Layer{
		a:       buildProvider(models.A, r),
		b:       buildProvider(models.B, r),
		timeout: callTimeout,
	}
}

// buildProvider maps a vendor name to its wrapper. config.Load guarantees the
// value is claude or codex, so claude is the default arm.
func buildProvider(vendor string, r runner) Provider {
	switch vendor {
	case "codex":
		return newCodexProvider(r)
	default:
		return newClaudeProvider(r)
	}
}

// InvokeRole runs a reasoning-tier call on the given role's vendor.
func (l *Layer) InvokeRole(ctx context.Context, role model.Role, prompt string) (Response, error) {
	p := l.a
	if role == model.RoleB {
		p = l.b
	}
	return l.invoke(ctx, p, Request{Prompt: prompt, Tier: TierReasoning})
}

// InvokeCheap runs a cheap-tier call on role A's vendor, used for extraction and
// symptom signature build/match.
func (l *Layer) InvokeCheap(ctx context.Context, prompt string) (Response, error) {
	return l.invoke(ctx, l.a, Request{Prompt: prompt, Tier: TierCheap})
}

// VendorFor reports the vendor bound to a role, so the analysis can label a
// divergence position with the role's vendor. The Layer is the single place that
// knows the role→vendor binding.
func (l *Layer) VendorFor(role model.Role) string {
	if role == model.RoleB {
		return l.b.Vendor()
	}
	return l.a.Vendor()
}

// invoke bounds a single call with the layer timeout; a deadline is treated by
// the wrapper as vendor unavailability.
func (l *Layer) invoke(ctx context.Context, p Provider, req Request) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()
	return p.Invoke(ctx, req)
}
