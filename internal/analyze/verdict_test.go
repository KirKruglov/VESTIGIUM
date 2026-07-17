package analyze

import (
	"testing"

	"github.com/KirKruglov/vestigium/internal/model"
)

func TestComputeOutcome(t *testing.T) {
	leadingA := model.Hypothesis{ID: "h1"}
	cases := []struct {
		name string
		ref  refutation
		want Outcome
	}{
		{"empty", refutation{}, OutcomeInconclusive},
		{
			"agreement",
			refutation{Hypotheses: []model.Hypothesis{{ID: "h1"}}, AgreeWithLeading: true, LeadingID: "h1"},
			OutcomeAgreement,
		},
		{
			"disagree flag",
			refutation{Hypotheses: []model.Hypothesis{{ID: "h1"}}, AgreeWithLeading: false, LeadingID: "h1"},
			OutcomeDivergence,
		},
		{
			"agree flag but different leading",
			refutation{Hypotheses: []model.Hypothesis{{ID: "h2"}}, AgreeWithLeading: true, LeadingID: "h2"},
			OutcomeDivergence,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := computeOutcome(tc.ref, leadingA); got != tc.want {
				t.Fatalf("computeOutcome = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestComputeVerdictSolved(t *testing.T) {
	leading := model.Hypothesis{ID: "h1", Key: "k-race", Statement: "race", ExperimentKind: model.ExperimentRunN}
	prior := []model.ExperimentResult{{HypothesisID: "h1", HypothesisKey: "k-race", Outcome: "3/20", Interpretation: model.InterpretationConfirms}}

	status, verdict := computeVerdict(OutcomeAgreement, leading, leading, prior, &fakeRole{})
	if status != model.StatusSolved {
		t.Fatalf("status = %q, want solved", status)
	}
	if len(verdict) != 1 {
		t.Fatalf("verdict = %v, want one diagnosis", verdict)
	}
}

func TestComputeVerdictAgreementNonTerminal(t *testing.T) {
	leading := model.Hypothesis{ID: "h1", Statement: "race"}

	status, verdict := computeVerdict(OutcomeAgreement, leading, leading, nil, &fakeRole{})
	if status != "" || verdict != nil {
		t.Fatalf("agreement without a confirming result must be non-terminal, got %q/%v", status, verdict)
	}
}

func TestComputeVerdictDiverged(t *testing.T) {
	leadingA := model.Hypothesis{ID: "h1", Key: "k-race", Statement: "race"}
	leadingB := model.Hypothesis{ID: "h2", Key: "k-env", Statement: "env", ExperimentKind: model.ExperimentRunN, ExperimentParams: "15"}
	prior := []model.ExperimentResult{{HypothesisID: "h2", HypothesisKey: "k-env", ExperimentKind: model.ExperimentRunN, Params: "15", Interpretation: model.InterpretationRefutes}}

	status, verdict := computeVerdict(OutcomeDivergence, leadingA, leadingB, prior, &fakeRole{})
	if status != model.StatusDiverged {
		t.Fatalf("status = %q, want diverged", status)
	}
	if verdict[0] != "A (claude): race" || verdict[1] != "B (codex): env" {
		t.Fatalf("verdict = %v, want ordered role+vendor positions", verdict)
	}
}

// TestComputeVerdictDivergenceOtherHypothesisExperiment: a prior
// result with the same experiment kind and params but belonging to a different
// hypothesis (a different content key, even if a model reused the id) must not be
// read as this hypothesis's differentiating experiment, so the step stays
// non-terminal instead of a premature diverged.
func TestComputeVerdictDivergenceOtherHypothesisExperiment(t *testing.T) {
	leadingA := model.Hypothesis{ID: "h1", Key: "k-race", Statement: "race"}
	leadingB := model.Hypothesis{ID: "h2", Key: "k-env", Statement: "env", ExperimentKind: model.ExperimentRunN, ExperimentParams: "15"}
	// The experiment shape matches, but it was run for a different hypothesis
	// (content key k-other) — even though a model reused id "h2" here.
	prior := []model.ExperimentResult{{HypothesisID: "h2", HypothesisKey: "k-other", ExperimentKind: model.ExperimentRunN, Params: "15", Interpretation: model.InterpretationRefutes}}

	status, verdict := computeVerdict(OutcomeDivergence, leadingA, leadingB, prior, &fakeRole{})
	if status != "" || verdict != nil {
		t.Fatalf("another hypothesis's experiment must not make h2 terminal, got %q/%v", status, verdict)
	}
}

// TestComputeVerdictReusedIdNoFalseSolve: a new hypothesis that reuses
// a prior id but is a different claim (different content key) must not inherit the
// prior's confirming result and produce a false solved.
func TestComputeVerdictReusedIdNoFalseSolve(t *testing.T) {
	// A prior confirming result for the old hypothesis (content key k-old).
	prior := []model.ExperimentResult{{HypothesisID: "h1", HypothesisKey: "k-old", Outcome: "5/5", Interpretation: model.InterpretationConfirms}}
	// The current leading hypothesis reuses id "h1" but is a different claim.
	leading := model.Hypothesis{ID: "h1", Key: "k-new", Statement: "different cause", ExperimentKind: model.ExperimentRunN}

	status, verdict := computeVerdict(OutcomeAgreement, leading, leading, prior, &fakeRole{})
	if status != "" || verdict != nil {
		t.Fatalf("a reused id with a different claim must not solve on the prior confirm, got %q/%v", status, verdict)
	}
}

func TestComputeVerdictDivergenceNonTerminal(t *testing.T) {
	leadingA := model.Hypothesis{ID: "h1", Key: "k-race", Statement: "race"}
	leadingB := model.Hypothesis{ID: "h2", Key: "k-env", Statement: "env", ExperimentKind: model.ExperimentRunN, ExperimentParams: "15"}

	// No prior result matches the differentiating experiment → not terminal.
	status, verdict := computeVerdict(OutcomeDivergence, leadingA, leadingB, nil, &fakeRole{})
	if status != "" || verdict != nil {
		t.Fatalf("divergence with an unrun differentiating experiment must be non-terminal, got %q/%v", status, verdict)
	}
}
