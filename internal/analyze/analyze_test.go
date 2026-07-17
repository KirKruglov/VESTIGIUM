package analyze

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
	"github.com/KirKruglov/vestigium/internal/provider"
)

// fakeRole is a test double for RoleInvoker. Set fn to program a call's outcome by
// role; the last prompt per role, the vendor map and the call count are recorded
// for assertions. An unset vendor map defaults to A=claude, B=codex.
type fakeRole struct {
	fn      func(role model.Role, prompt string) (provider.Response, error)
	vendors map[model.Role]string
	prompts map[model.Role]string
	calls   int
}

func (f *fakeRole) InvokeRole(_ context.Context, role model.Role, prompt string) (provider.Response, error) {
	if f.prompts == nil {
		f.prompts = map[model.Role]string{}
	}
	f.prompts[role] = prompt
	f.calls++
	if f.fn != nil {
		return f.fn(role, prompt)
	}
	return provider.Response{}, nil
}

func (f *fakeRole) VendorFor(role model.Role) string {
	if v, ok := f.vendors[role]; ok {
		return v
	}
	if role == model.RoleB {
		return "codex"
	}
	return "claude"
}

func codedCode(t *testing.T, err error) int {
	t.Helper()
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *output.CodedError, got %T (%v)", err, err)
	}
	return ce.Code
}

// reply routes a per-role response so a single fn can serve both steps.
func reply(a, b string) func(model.Role, string) (provider.Response, error) {
	return func(role model.Role, _ string) (provider.Response, error) {
		if role == model.RoleB {
			return provider.Response{Text: b}, nil
		}
		return provider.Response{Text: a}, nil
	}
}

const (
	aOneHyp = `{"hypotheses":[{"id":"h1","statement":"race in cache","rank":1,"experiment_kind":"run_n","experiment_params":"20","distinguishing_criterion":"fails intermittently"}]}`

	bAgrees = `{"hypotheses":[{"id":"h1","statement":"race in cache","rank":1,"source":"A","experiment_kind":"run_n","experiment_params":"20","distinguishing_criterion":"fails intermittently"}],"agree_with_leading":true,"leading_id":"h1"}`

	bDiverges = `{"hypotheses":[{"id":"h2","statement":"env var missing","rank":1,"source":"B","experiment_kind":"run_n","experiment_params":"15","distinguishing_criterion":"always fails"},{"id":"h1","statement":"race in cache","rank":2,"source":"A","experiment_kind":"run_n","experiment_params":"20","distinguishing_criterion":"fails intermittently"}],"agree_with_leading":false,"leading_id":"h2"}`
)

func fc() model.FailureContext {
	return model.FailureContext{
		TestCommand: []string{"go", "test", "./..."},
		Stderr:      "FAIL",
		ExitCode:    1,
		ErrorClass:  "assertion",
	}
}

func TestAnalyzeAgreementSolved(t *testing.T) {
	roles := &fakeRole{fn: reply(aOneHyp, bAgrees)}
	prior := []model.ExperimentResult{{
		HypothesisID: "h1", HypothesisKey: hypKey("race in cache"),
		ExperimentKind: model.ExperimentRunN, Params: "20",
		Outcome: "3/20", Interpretation: model.InterpretationConfirms,
	}}

	res, err := Analyze(context.Background(), roles, fc(), prior)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if res.Outcome != OutcomeAgreement {
		t.Fatalf("Outcome = %q, want agreement", res.Outcome)
	}
	if res.Status != model.StatusSolved {
		t.Fatalf("Status = %q, want solved", res.Status)
	}
	if len(res.FinalVerdict) != 1 {
		t.Fatalf("FinalVerdict = %v, want one diagnosis element", res.FinalVerdict)
	}
	if !strings.Contains(res.FinalVerdict[0], "race in cache") || !strings.Contains(res.FinalVerdict[0], "3/20") {
		t.Fatalf("diagnosis = %q, want the statement and the confirming outcome", res.FinalVerdict[0])
	}
	if res.Leading.ID != "h1" {
		t.Fatalf("Leading.ID = %q, want h1", res.Leading.ID)
	}
}

func TestAnalyzeAgreementNonTerminal(t *testing.T) {
	roles := &fakeRole{fn: reply(aOneHyp, bAgrees)}

	res, err := Analyze(context.Background(), roles, fc(), nil)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if res.Outcome != OutcomeAgreement {
		t.Fatalf("Outcome = %q, want agreement", res.Outcome)
	}
	if res.Status != "" {
		t.Fatalf("Status = %q, want empty (no confirming experiment yet)", res.Status)
	}
	if res.Leading.ID != "h1" || res.Leading.ExperimentKind != model.ExperimentRunN {
		t.Fatalf("Leading = %+v, want h1 with a run_n experiment to run next", res.Leading)
	}
}

func TestAnalyzeDivergenceTerminal(t *testing.T) {
	roles := &fakeRole{fn: reply(aOneHyp, bDiverges)}
	// The differentiating experiment (h2 "env var missing", run_n 15) has already run.
	prior := []model.ExperimentResult{{
		HypothesisID: "h2", HypothesisKey: hypKey("env var missing"),
		ExperimentKind: model.ExperimentRunN, Params: "15",
		Outcome: "0/15", Interpretation: model.InterpretationRefutes,
	}}

	res, err := Analyze(context.Background(), roles, fc(), prior)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if res.Outcome != OutcomeDivergence {
		t.Fatalf("Outcome = %q, want divergence", res.Outcome)
	}
	if res.Status != model.StatusDiverged {
		t.Fatalf("Status = %q, want diverged", res.Status)
	}
	if len(res.FinalVerdict) != 2 {
		t.Fatalf("FinalVerdict = %v, want two positions", res.FinalVerdict)
	}
	if res.FinalVerdict[0] != "A (claude): race in cache" {
		t.Fatalf("position A = %q, want role+vendor tagged", res.FinalVerdict[0])
	}
	if res.FinalVerdict[1] != "B (codex): env var missing" {
		t.Fatalf("position B = %q, want role+vendor tagged", res.FinalVerdict[1])
	}
}

func TestAnalyzeDivergenceNonTerminal(t *testing.T) {
	roles := &fakeRole{fn: reply(aOneHyp, bDiverges)}

	res, err := Analyze(context.Background(), roles, fc(), nil)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if res.Outcome != OutcomeDivergence {
		t.Fatalf("Outcome = %q, want divergence", res.Outcome)
	}
	if res.Status != "" {
		t.Fatalf("Status = %q, want empty (differentiating experiment not run yet)", res.Status)
	}
	if res.Leading.ID != "h2" {
		t.Fatalf("Leading.ID = %q, want B's leading h2", res.Leading.ID)
	}
}

func TestAnalyzeEmptyListInconclusive(t *testing.T) {
	roles := &fakeRole{fn: reply(`{"hypotheses":[]}`, bAgrees)}

	res, err := Analyze(context.Background(), roles, fc(), nil)
	if err != nil {
		t.Fatalf("empty list from A must not be an error: %v", err)
	}
	if res.Outcome != OutcomeInconclusive {
		t.Fatalf("Outcome = %q, want inconclusive", res.Outcome)
	}
	if roles.calls != 1 {
		t.Fatalf("role B must not be called on an empty list, got %d calls", roles.calls)
	}
}

func TestAnalyzeProviderErrorA(t *testing.T) {
	roles := &fakeRole{fn: func(role model.Role, _ string) (provider.Response, error) {
		if role == model.RoleA {
			return provider.Response{}, &output.CodedError{Code: output.ExitProvider, Message: "claude unavailable"}
		}
		return provider.Response{Text: bAgrees}, nil
	}}

	_, err := Analyze(context.Background(), roles, fc(), nil)
	if code := codedCode(t, err); code != output.ExitProvider {
		t.Fatalf("exit code = %d, want %d (ExitProvider)", code, output.ExitProvider)
	}
	if roles.calls != 1 {
		t.Fatalf("a provider failure at A must short-circuit before B, got %d calls", roles.calls)
	}
}

func TestAnalyzeProviderErrorB(t *testing.T) {
	roles := &fakeRole{fn: func(role model.Role, _ string) (provider.Response, error) {
		if role == model.RoleB {
			return provider.Response{}, &output.CodedError{Code: output.ExitProvider, Message: "codex unavailable"}
		}
		return provider.Response{Text: aOneHyp}, nil
	}}

	_, err := Analyze(context.Background(), roles, fc(), nil)
	if code := codedCode(t, err); code != output.ExitProvider {
		t.Fatalf("exit code = %d, want %d (ExitProvider)", code, output.ExitProvider)
	}
}

func TestAnalyzeUnreadableA(t *testing.T) {
	roles := &fakeRole{fn: reply("no json here at all", bAgrees)}

	_, err := Analyze(context.Background(), roles, fc(), nil)
	if code := codedCode(t, err); code != output.ExitProvider {
		t.Fatalf("exit code = %d, want %d (ExitProvider) for an unreadable analysis", code, output.ExitProvider)
	}
	if roles.calls != 1 {
		t.Fatalf("an unreadable A reply must short-circuit before B, got %d calls", roles.calls)
	}
}

func TestAnalyzeUnreadableBDegrades(t *testing.T) {
	// Role B unreadable is retried once, then degraded to "no refutation,
	// keep A's ranking" — a non-terminal step, not a fatal abort.
	bCalls := 0
	roles := &fakeRole{fn: func(role model.Role, _ string) (provider.Response, error) {
		if role == model.RoleB {
			bCalls++
			return provider.Response{Text: "not a refutation at all"}, nil
		}
		return provider.Response{Text: aOneHyp}, nil
	}}

	res, err := Analyze(context.Background(), roles, fc(), nil)
	if err != nil {
		t.Fatalf("degraded B must not error, got %v", err)
	}
	if bCalls != 2 {
		t.Errorf("role B calls = %d, want 2 (one retry before degrading)", bCalls)
	}
	if len(res.Hypotheses) != 1 || res.Hypotheses[0].Statement != "race in cache" {
		t.Errorf("degraded result must keep A's hypotheses, got %+v", res.Hypotheses)
	}
	if res.Hypotheses[0].Source != model.RoleA {
		t.Errorf("degraded hypotheses keep source A, got %q", res.Hypotheses[0].Source)
	}
	if res.Outcome != OutcomeAgreement {
		t.Errorf("outcome = %q, want agreement (no refutation → A's ranking stands)", res.Outcome)
	}
	if res.Status != "" {
		t.Errorf("degraded step must be non-terminal, got status %q", res.Status)
	}
}

func TestAnalyzeUnreadableBRetrySucceeds(t *testing.T) {
	// The first B reply is unreadable, the retry is valid → normal agreement path.
	bCalls := 0
	roles := &fakeRole{fn: func(role model.Role, _ string) (provider.Response, error) {
		if role == model.RoleB {
			bCalls++
			if bCalls == 1 {
				return provider.Response{Text: "garbage"}, nil
			}
			return provider.Response{Text: bAgrees}, nil
		}
		return provider.Response{Text: aOneHyp}, nil
	}}

	res, err := Analyze(context.Background(), roles, fc(), nil)
	if err != nil {
		t.Fatalf("retry-success must not error, got %v", err)
	}
	if bCalls != 2 {
		t.Errorf("role B calls = %d, want 2 (retry then success)", bCalls)
	}
	if res.Outcome != OutcomeAgreement {
		t.Errorf("outcome = %q, want agreement from the valid retry", res.Outcome)
	}
}

func TestAnalyzeRolesFromConfig(t *testing.T) {
	roles := &fakeRole{
		fn:      reply(aOneHyp, bDiverges),
		vendors: map[model.Role]string{model.RoleA: "codex", model.RoleB: "claude"},
	}
	prior := []model.ExperimentResult{{
		HypothesisID: "h2", HypothesisKey: hypKey("env var missing"),
		ExperimentKind: model.ExperimentRunN, Params: "15",
		Outcome: "0/15", Interpretation: model.InterpretationRefutes,
	}}

	res, err := Analyze(context.Background(), roles, fc(), prior)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if res.FinalVerdict[0] != "A (codex): race in cache" || res.FinalVerdict[1] != "B (claude): env var missing" {
		t.Fatalf("positions = %v, want vendors drawn from VendorFor, not hardcoded", res.FinalVerdict)
	}
}

// Compile-time check that *provider.Layer satisfies RoleInvoker, so the production
// wiring compiles: this package is the first real consumer of InvokeRole and of
// VendorFor, and a drift in either signature must fail here rather than at wiring.
var _ RoleInvoker = (*provider.Layer)(nil)
