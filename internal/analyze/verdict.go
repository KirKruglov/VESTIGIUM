package analyze

import (
	"fmt"

	"github.com/KirKruglov/vestigium/internal/model"
)

// computeOutcome classifies one A→B step. Agreement needs both a positive stance
// flag from B and B's leading id to equal A's leading — the double check is
// steadier than a single flag. An empty list is inconclusive.
func computeOutcome(ref refutation, leadingA model.Hypothesis) Outcome {
	if len(ref.Hypotheses) == 0 {
		return OutcomeInconclusive
	}
	if leadingA.ID != "" && ref.AgreeWithLeading && ref.LeadingID == leadingA.ID {
		return OutcomeAgreement
	}
	return OutcomeDivergence
}

// computeVerdict applies the exit rule to one step:
//   - solved: the roles agree AND the agreed hypothesis is confirmed by a prior
//     experiment result. Agreement without a confirming result is non-terminal —
//     the orchestrator runs the confirming experiment first.
//   - diverged: the roles disagree AND the differentiating experiment has already
//     run (a prior result matches the leading experiment) AND B proposes nothing
//     new. Otherwise non-terminal — the orchestrator runs the differentiating
//     experiment and takes another step.
//
// budget_exhausted is the orchestrator's outcome, not formed here. A
// non-terminal step returns ("", nil).
func computeVerdict(outcome Outcome, leadingA, leadingB model.Hypothesis, prior []model.ExperimentResult, roles RoleInvoker) (model.Status, []string) {
	switch outcome {
	case OutcomeAgreement:
		if r, ok := confirmingResult(prior, leadingB.Key); ok {
			return model.StatusSolved, []string{Diagnosis(leadingB, r)}
		}
	case OutcomeDivergence:
		if differentiatingDone(prior, leadingB) {
			return model.StatusDiverged, []string{
				formatPosition(model.RoleA, roles, leadingA),
				formatPosition(model.RoleB, roles, leadingB),
			}
		}
	}
	return "", nil
}

// confirmingResult finds a prior experiment result that confirms the hypothesis.
// It matches on the stable content key, not the model-supplied id: a model that
// renumbers ids between cycles must not let a confirming result attach to an
// unrelated hypothesis that happens to reuse the id.
func confirmingResult(prior []model.ExperimentResult, hypKey string) (model.ExperimentResult, bool) {
	for _, r := range prior {
		if r.HypothesisKey == hypKey && r.Interpretation == model.InterpretationConfirms {
			return r, true
		}
	}
	return model.ExperimentResult{}, false
}

// differentiatingDone reports whether the differentiating experiment the leading
// hypothesis carries has already been run. The match is keyed on the hypothesis
// content key (as confirmingResult is) together with the experiment kind and
// params, so a prior result belonging to a different hypothesis that happens to
// share the same experiment shape no longer false-matches, a renumbered id cannot
// make a fresh hypothesis look already-run, and a newly proposed differentiating
// experiment — a different kind or params for this hypothesis — is correctly seen
// as not-yet-run (B proposed something new).
func differentiatingDone(prior []model.ExperimentResult, leading model.Hypothesis) bool {
	for _, r := range prior {
		if r.HypothesisKey == leading.Key &&
			r.ExperimentKind == leading.ExperimentKind &&
			r.Params == leading.ExperimentParams {
			return true
		}
	}
	return false
}

// Diagnosis renders the solved verdict: the confirmed hypothesis plus the
// experiment that confirmed it — a solved verdict always has a confirming
// experiment. Exported so the orchestrator can build the same verdict when it
// declares solved on a fresh confirming result in the same cycle, keeping the
// wording identical to analyze's own solved path.
func Diagnosis(h model.Hypothesis, r model.ExperimentResult) string {
	return fmt.Sprintf("%s (confirmed by %s experiment: %s)", h.Statement, h.ExperimentKind, r.Outcome)
}

// formatPosition renders one side of a divergence, tagged with its role and
// vendor. The vendor comes from the layer's role→vendor binding, not a hardcoded
// name.
func formatPosition(role model.Role, roles RoleInvoker, h model.Hypothesis) string {
	return fmt.Sprintf("%s (%s): %s", role, roles.VendorFor(role), h.Statement)
}
