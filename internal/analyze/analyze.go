package analyze

import (
	"context"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
	"github.com/KirKruglov/vestigium/internal/provider"
)

// RoleInvoker is the reasoning-tier slice of provider.Layer the analysis needs:
// invoke a role and label a role with its vendor. *provider.Layer satisfies it
// directly; VendorFor supplies the vendor label for a divergence position, so
// each side of a disagreement is reported with the vendor that argued it.
type RoleInvoker interface {
	InvokeRole(ctx context.Context, role model.Role, prompt string) (provider.Response, error)
	VendorFor(role model.Role) string
}

// Outcome is the signal of one A→B step for the orchestrator. It is separate
// from model.Status: Status is the terminal verdict written to the journal, while
// Outcome tells the orchestrator whether to run the leading experiment or to keep
// looping.
type Outcome string

const (
	OutcomeAgreement    Outcome = "agreement"    // roles converge on the leading hypothesis
	OutcomeDivergence   Outcome = "divergence"   // roles disagree on the leading hypothesis
	OutcomeInconclusive Outcome = "inconclusive" // role A returned no hypotheses / no leading
)

// Result is the outcome of one A→B analysis step.
type Result struct {
	// Hypotheses is the ranked list after step B (A's carried over plus B's own),
	// each tagged with its Source.
	Hypotheses []model.Hypothesis
	// Leading is the top-ranked hypothesis with its attached experiment: the
	// orchestrator runs it in a worktree. Zero value when Outcome is
	// inconclusive.
	Leading model.Hypothesis
	Outcome Outcome
	// Status is non-empty ONLY when the step is terminal (solved / diverged); the
	// orchestrator then writes the verdict and stops. Empty means keep looping.
	Status model.Status
	// FinalVerdict is non-empty together with Status, for the journal: solved
	// → one element (the diagnosis); diverged → two elements (position A, then
	// position B), each tagged with its role and vendor.
	FinalVerdict []string
}

// Analyze runs one cross-vendor analysis step. Role A proposes ranked hypotheses;
// role B refutes and re-ranks. prior carries the results of experiments already
// run in earlier cycles; from them and the A/B replies the exit rule is evaluated
// so the step can become terminal. Looping analysis→experiment is the
// orchestrator's job, not this function's.
//
// A provider failure at either step is returned as-is (the layer already yields a
// code-4 *output.CodedError). An empty hypothesis list from A is not an error: the
// step is inconclusive and role B is not called. An
// unreadable reply from a role is fatal — the hypothesis artifact is the only point
// of a reasoning call, so a corrupt one is a provider-output failure (code 4).
func Analyze(ctx context.Context, roles RoleInvoker, fc model.FailureContext, prior []model.ExperimentResult) (Result, error) {
	// Step A — hypotheses.
	respA, err := roles.InvokeRole(ctx, model.RoleA, buildHypothesisPrompt(fc, prior))
	if err != nil {
		return Result{}, err
	}
	hypsA, ok := parseHypotheses(respA.Text)
	if !ok {
		return Result{}, errUnreadableAnalysis(model.RoleA, "response was not a readable hypothesis list")
	}
	if len(hypsA) == 0 {
		// No hypotheses: no verdict this cycle, the orchestrator decides by budget.
		// Role B is not called — nothing to refute (saves a costly reasoning call).
		return Result{Outcome: OutcomeInconclusive}, nil
	}
	leadingA := hypsA[0]

	// Step B — refutation.
	respB, err := roles.InvokeRole(ctx, model.RoleB, buildRefutationPrompt(fc, hypsA, prior))
	if err != nil {
		return Result{}, err
	}
	ref, ok := parseRefutation(respB.Text, idSet(hypsA))
	if !ok {
		// Role B unreadable: retry once, then degrade rather than abort.
		// Unlike role A — whose hypothesis artifact is the whole point of the call, so
		// a corrupt reply stays fatal — role B is refutation. Its absence degrades to
		// "no refutation, keep A's ranking": a synthetic agreement with A's leading
		// hypothesis lets the existing exit rule run unchanged and the loop continue,
		// mirroring the cheap-tier degradation in collect/journal.
		respB, err = roles.InvokeRole(ctx, model.RoleB, buildRefutationPrompt(fc, hypsA, prior))
		if err != nil {
			return Result{}, err
		}
		ref, ok = parseRefutation(respB.Text, idSet(hypsA))
		if !ok {
			ref = refutation{Hypotheses: hypsA, AgreeWithLeading: true, LeadingID: leadingA.ID}
		}
	}
	// The Go guard keeps the bisect precondition even if the model ignores the prompt.
	ref.Hypotheses = enforceExperimentRule(ref.Hypotheses, prior)
	// Drop hypotheses whose experiment parameters are malformed, so one garbled
	// parameter costs a hypothesis rather than aborting the loop at run time.
	ref.Hypotheses = dropInvalidParams(ref.Hypotheses)

	outcome := computeOutcome(ref, leadingA)
	if outcome == OutcomeInconclusive {
		return Result{Hypotheses: ref.Hypotheses, Outcome: OutcomeInconclusive}, nil
	}

	leadingB := leadingHypothesis(ref.Hypotheses, ref.LeadingID)
	status, verdict := computeVerdict(outcome, leadingA, leadingB, prior, roles)

	return Result{
		Hypotheses:   ref.Hypotheses,
		Leading:      leadingB,
		Outcome:      outcome,
		Status:       status,
		FinalVerdict: verdict,
	}, nil
}

// idSet collects hypothesis ids so step B can tell a hypothesis carried over from
// A (kept as source A) from one B introduces (source B).
func idSet(hyps []model.Hypothesis) map[string]bool {
	m := make(map[string]bool, len(hyps))
	for _, h := range hyps {
		m[h.ID] = true
	}
	return m
}

// leadingHypothesis returns the hypothesis B named as leading, or the top-ranked
// one when the id is absent. hyps is guaranteed non-empty by the caller.
func leadingHypothesis(hyps []model.Hypothesis, leadingID string) model.Hypothesis {
	if leadingID != "" {
		for _, h := range hyps {
			if h.ID == leadingID {
				return h
			}
		}
	}
	return hyps[0]
}

// errUnreadableAnalysis reports a role reply that ran but could not be parsed into
// the hypothesis artifact. Unlike the cheap-tier degradation in collect/journal,
// a corrupt reasoning reply is fatal: the artifact is the whole point of the
// call. Exit code 4 (ExitProvider), mirroring provider.errBadResponse — the
// problem is the vendor's output, not an engine bug.
func errUnreadableAnalysis(role model.Role, cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitProvider,
		Message: "role " + string(role) + " returned an unreadable analysis",
		Cause:   cause,
	}
}
