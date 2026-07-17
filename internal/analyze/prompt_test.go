package analyze

import (
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/model"
)

func TestWriteContextTruncatesFields(t *testing.T) {
	big := strings.Repeat("y", promptMaxField+500)
	fc := model.FailureContext{
		Stdout:        big,
		Stderr:        big,
		RecentCommits: big,
		Diff:          big,
		Blame:         big,
	}
	var b strings.Builder
	writeContext(&b, fc)
	// Five fields each capped at promptMaxField: the prompt cannot carry the full
	// 5×(cap+500) payload of 'y' bytes.
	if got := strings.Count(b.String(), "y"); got > 5*promptMaxField {
		t.Fatalf("context fields not truncated: prompt carries %d 'y' bytes, want <= %d", got, 5*promptMaxField)
	}
}

func TestParseHypothesesFenced(t *testing.T) {
	text := "Here you go:\n```json\n{\"hypotheses\":[" +
		`{"id":"h1","statement":"first","rank":9,"experiment_kind":"run_n","experiment_params":"5","distinguishing_criterion":"c1"},` +
		`{"id":"h2","statement":"second","rank":8,"experiment_kind":"run_n","experiment_params":"7","distinguishing_criterion":"c2"}` +
		"]}\n```\nDone."

	hyps, ok := parseHypotheses(text)
	if !ok {
		t.Fatal("parseHypotheses should read a fenced JSON object")
	}
	if len(hyps) != 2 {
		t.Fatalf("got %d hypotheses, want 2", len(hyps))
	}
	// Rank comes from list order, overriding the model's numbers; Source is forced A.
	if hyps[0].Rank != 1 || hyps[1].Rank != 2 {
		t.Fatalf("ranks = %d,%d, want 1,2 from list order", hyps[0].Rank, hyps[1].Rank)
	}
	if hyps[0].Source != model.RoleA || hyps[1].Source != model.RoleA {
		t.Fatalf("sources = %q,%q, want both A", hyps[0].Source, hyps[1].Source)
	}
}

func TestParseHypothesesEmptyIsOK(t *testing.T) {
	hyps, ok := parseHypotheses(`{"hypotheses":[]}`)
	if !ok {
		t.Fatal("an empty but valid list must parse ok")
	}
	if len(hyps) != 0 {
		t.Fatalf("got %d hypotheses, want 0", len(hyps))
	}
}

func TestParseHypothesesGarbage(t *testing.T) {
	if _, ok := parseHypotheses("no json at all"); ok {
		t.Fatal("garbage must not parse")
	}
}

func TestParseRefutationSources(t *testing.T) {
	fromA := map[string]bool{"h1": true}
	text := `{"hypotheses":[` +
		`{"id":"h1","statement":"carried","experiment_kind":"run_n","experiment_params":"5","distinguishing_criterion":"c"},` +
		`{"id":"hNew","statement":"added by B","experiment_kind":"run_n","experiment_params":"9","distinguishing_criterion":"c"}` +
		`],"agree_with_leading":false,"leading_id":"hNew"}`

	ref, ok := parseRefutation(text, fromA)
	if !ok {
		t.Fatal("parseRefutation should decode the object")
	}
	if ref.Hypotheses[0].Source != model.RoleA {
		t.Fatalf("carried-over hypothesis source = %q, want A", ref.Hypotheses[0].Source)
	}
	if ref.Hypotheses[1].Source != model.RoleB {
		t.Fatalf("new hypothesis source = %q, want B", ref.Hypotheses[1].Source)
	}
	if ref.AgreeWithLeading || ref.LeadingID != "hNew" {
		t.Fatalf("stance = %v/%q, want false/hNew", ref.AgreeWithLeading, ref.LeadingID)
	}
}

func TestEnforceExperimentRuleDowngradesBisect(t *testing.T) {
	hyps := []model.Hypothesis{{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "abc..def"}}

	// No prior determinism: bisect is downgraded to a safe run_n.
	got := enforceExperimentRule(hyps, nil)
	if got[0].ExperimentKind != model.ExperimentRunN || got[0].ExperimentParams != defaultRunN {
		t.Fatalf("downgrade = %q/%q, want run_n/%s", got[0].ExperimentKind, got[0].ExperimentParams, defaultRunN)
	}
}

func TestEnforceExperimentRuleKeepsBisectWhenDeterministic(t *testing.T) {
	hyps := []model.Hypothesis{{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "abc..def"}}
	// Determinism is read from the raw N-of-N outcome, not the interpretation.
	prior := []model.ExperimentResult{{
		ExperimentKind: model.ExperimentRunN, Outcome: "3/3", Interpretation: model.InterpretationRefutes,
	}}

	got := enforceExperimentRule(hyps, prior)
	if got[0].ExperimentKind != model.ExperimentBisect || got[0].ExperimentParams != "abc..def" {
		t.Fatalf("bisect must survive a confirmed-deterministic prior, got %q/%q", got[0].ExperimentKind, got[0].ExperimentParams)
	}
}

func TestEnforceExperimentRuleZeroOfNStaysDowngraded(t *testing.T) {
	hyps := []model.Hypothesis{{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "abc..def"}}
	// 0/N (no repro) refutes flakiness too, but it is not determinism for bisect:
	// there is no bad commit to find, so bisect must still be downgraded.
	prior := []model.ExperimentResult{{
		ExperimentKind: model.ExperimentRunN, Outcome: "0/15", Interpretation: model.InterpretationRefutes,
	}}

	got := enforceExperimentRule(hyps, prior)
	if got[0].ExperimentKind != model.ExperimentRunN || got[0].ExperimentParams != defaultRunN {
		t.Fatalf("0/N must not admit bisect, got %q/%q", got[0].ExperimentKind, got[0].ExperimentParams)
	}
}

func TestEnforceExperimentRuleMalformedOutcomeStaysDowngraded(t *testing.T) {
	hyps := []model.Hypothesis{{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "abc..def"}}
	// A run_n result with a malformed outcome is not determinism for bisect.
	prior := []model.ExperimentResult{{ExperimentKind: model.ExperimentRunN, Outcome: "n/a"}}

	got := enforceExperimentRule(hyps, prior)
	if got[0].ExperimentKind != model.ExperimentRunN {
		t.Fatalf("malformed outcome must not admit bisect, got %q", got[0].ExperimentKind)
	}
}

func TestParseHypothesesRejectsInvalidFields(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"empty id", `{"hypotheses":[{"id":"","statement":"s","experiment_kind":"run_n","experiment_params":"5"}]}`},
		{"empty statement", `{"hypotheses":[{"id":"h1","statement":"","experiment_kind":"run_n","experiment_params":"5"}]}`},
		{"unknown kind", `{"hypotheses":[{"id":"h1","statement":"s","experiment_kind":"fuzz","experiment_params":"5"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := parseHypotheses(tc.text); ok {
				t.Fatalf("invalid hypothesis (%s) must not parse", tc.name)
			}
		})
	}
}

func TestHypKeyStableAndContentBased(t *testing.T) {
	// The key ignores case and whitespace, so the same claim gets the same key even
	// if a model reworks spacing between cycles.
	if hypKey("Race in the cache") != hypKey("race  in\tthe cache") {
		t.Error("hypKey must be stable across case and whitespace")
	}
	// Distinct claims get distinct keys.
	if hypKey("race in the cache") == hypKey("missing env var") {
		t.Error("distinct statements must get distinct keys")
	}
}

func TestDropInvalidParams(t *testing.T) {
	hyps := []model.Hypothesis{
		{ID: "h1", Statement: "ok run_n", ExperimentKind: model.ExperimentRunN, ExperimentParams: "10"},
		{ID: "h2", Statement: "bad run_n", ExperimentKind: model.ExperimentRunN, ExperimentParams: "n=10"},
		{ID: "h3", Statement: "ok bisect", ExperimentKind: model.ExperimentBisect, ExperimentParams: "v1..HEAD"},
		{ID: "h4", Statement: "bad bisect", ExperimentKind: model.ExperimentBisect, ExperimentParams: "v1 HEAD"},
	}
	got := dropInvalidParams(hyps)
	if len(got) != 2 {
		t.Fatalf("kept %d hypotheses, want 2 (the well-formed ones)", len(got))
	}
	if got[0].ID != "h1" || got[1].ID != "h3" {
		t.Fatalf("survivors = %q,%q, want h1,h3", got[0].ID, got[1].ID)
	}
	// Ranks are recomputed from the survivor order.
	if got[0].Rank != 1 || got[1].Rank != 2 {
		t.Fatalf("ranks = %d,%d, want 1,2", got[0].Rank, got[1].Rank)
	}
}

func TestBuildHypothesisPromptCarriesContext(t *testing.T) {
	p := buildHypothesisPrompt(fc(), nil)
	for _, want := range []string{"go test ./...", "assertion", "run_n", "bisect", "(none yet)"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt A missing %q", want)
		}
	}
}

func TestBuildRefutationPromptCarriesHypothesesAndPrior(t *testing.T) {
	hypsA := []model.Hypothesis{{ID: "h1", Statement: "race in cache", Rank: 1, ExperimentKind: model.ExperimentRunN, ExperimentParams: "20"}}
	prior := []model.ExperimentResult{{HypothesisID: "h1", ExperimentKind: model.ExperimentRunN, Params: "20", Outcome: "3/20", Interpretation: model.InterpretationConfirms}}

	p := buildRefutationPrompt(fc(), hypsA, prior)
	for _, want := range []string{"race in cache", "[h1]", "agree_with_leading", "3/20"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt B missing %q", want)
		}
	}
}
