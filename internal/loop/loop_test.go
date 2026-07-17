package loop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/KirKruglov/vestigium/internal/analyze"
	"github.com/KirKruglov/vestigium/internal/collect"
	"github.com/KirKruglov/vestigium/internal/journal"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
	"github.com/KirKruglov/vestigium/internal/worktree"
)

// --- fakes for every seam ---

type fakeCollector struct {
	fc          model.FailureContext
	err         error
	calls       int
	gotDeadline bool
}

func (f *fakeCollector) Collect(ctx context.Context, _ collect.Source) (model.FailureContext, error) {
	f.calls++
	_, f.gotDeadline = ctx.Deadline()
	return f.fc, f.err
}

type fakeSearcher struct {
	match journal.Match
	sig   string
	err   error
	calls int
}

func (f *fakeSearcher) Search(context.Context, model.FailureContext) (journal.Match, string, error) {
	f.calls++
	return f.match, f.sig, f.err
}

type fakeRecorder struct {
	trackCalls []bool
	writes     []model.JournalEntry
	order      []string
	file       string
	setErr     error
	writeErr   error
}

func (f *fakeRecorder) SetTracking(track bool) error {
	f.trackCalls = append(f.trackCalls, track)
	f.order = append(f.order, "settracking")
	return f.setErr
}

func (f *fakeRecorder) Write(entry model.JournalEntry) (string, error) {
	f.writes = append(f.writes, entry)
	f.order = append(f.order, "write")
	if f.writeErr != nil {
		return "", f.writeErr
	}
	if f.file == "" {
		return "journal/entry.md", nil
	}
	return f.file, nil
}

type fakeAnalyzer struct {
	results  []analyze.Result
	errs     []error
	calls    int
	gotPrior [][]model.ExperimentResult
}

func (f *fakeAnalyzer) Analyze(_ context.Context, _ model.FailureContext, prior []model.ExperimentResult) (analyze.Result, error) {
	i := f.calls
	f.calls++
	f.gotPrior = append(f.gotPrior, append([]model.ExperimentResult(nil), prior...))
	if i < len(f.errs) && f.errs[i] != nil {
		return analyze.Result{}, f.errs[i]
	}
	if i < len(f.results) {
		return f.results[i], nil
	}
	return f.results[len(f.results)-1], nil
}

type fakeExperimenter struct {
	reports     []worktree.Report
	err         error
	calls       int
	gotDet      []bool
	gotDeadline []bool
}

func (f *fakeExperimenter) Run(ctx context.Context, _ model.Hypothesis, _ []string, det bool) (worktree.Report, error) {
	i := f.calls
	f.calls++
	f.gotDet = append(f.gotDet, det)
	_, dl := ctx.Deadline()
	f.gotDeadline = append(f.gotDeadline, dl)
	if f.err != nil {
		return worktree.Report{}, f.err
	}
	if i < len(f.reports) {
		return f.reports[i], nil
	}
	return f.reports[len(f.reports)-1], nil
}

type fakeProgress struct{ msgs []string }

func (f *fakeProgress) Milestone(s string) { f.msgs = append(f.msgs, s) }
func (f *fakeProgress) Verbose(s string)   { f.msgs = append(f.msgs, s) }

func (f *fakeProgress) contains(sub string) bool {
	for _, m := range f.msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

// --- helpers ---

func hypRunN(id string) model.Hypothesis {
	return model.Hypothesis{ID: id, Statement: "flaky " + id, Rank: 1, ExperimentKind: model.ExperimentRunN, ExperimentParams: "n=5", Source: model.RoleA}
}

func reportRunN(id, outcome string, interp model.Interpretation) worktree.Report {
	return worktree.Report{Result: model.ExperimentResult{
		HypothesisID: id, ExperimentKind: model.ExperimentRunN, Params: "n=5", Outcome: outcome, Interpretation: interp,
	}}
}

func baseParams() runParams {
	return runParams{
		testCmd:      []string{"pytest"},
		budget:       3,
		roles:        model.ModelRoles{A: "claude", B: "codex"},
		journalTrack: true,
	}
}

func newSteps(c *fakeCollector, se *fakeSearcher, r *fakeRecorder, a *fakeAnalyzer, e *fakeExperimenter, p *fakeProgress) steps {
	return steps{collector: c, searcher: se, recorder: r, analyzer: a, experimenter: e, progress: p}
}

// --- tests ---

func TestJournalMatchEarlyBreak(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{match: journal.Match{Found: true, File: "journal/past.md", Verdict: []string{"known bug"}}, sig: "sig"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{}
	e := &fakeExperimenter{}
	p := &fakeProgress{}

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), baseParams())
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusJournalMatch {
		t.Fatalf("status = %q, want journal_match", res.Status)
	}
	if a.calls != 0 {
		t.Errorf("analyzer called %d times, want 0 on early break", a.calls)
	}
	if len(r.writes) != 0 {
		t.Errorf("journal written on early break, want no write")
	}
}

func TestCommandExitZeroEarlyGuard(t *testing.T) {
	// A command source that exited 0 has no failure to debug — stop before any
	// provider call and without a journal write.
	c := &fakeCollector{fc: model.FailureContext{InputSource: model.InputSourceCommand, ExitCode: 0}}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{}
	e := &fakeExperimenter{}
	p := &fakeProgress{}

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), baseParams())
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusNoFailure {
		t.Fatalf("status = %q, want no_failure", res.Status)
	}
	if se.calls != 0 {
		t.Errorf("searcher called %d times, want 0 (guard precedes the journal search)", se.calls)
	}
	if a.calls != 0 || e.calls != 0 {
		t.Errorf("analyzer=%d experimenter=%d, want 0/0 (no paid calls)", a.calls, e.calls)
	}
	if len(r.writes) != 0 {
		t.Errorf("journal writes = %d, want 0 (guard does not record 'no defect')", len(r.writes))
	}
}

func TestCommandExitNonZeroSkipsGuard(t *testing.T) {
	// A failing command (exit != 0) must proceed into the normal loop.
	c := &fakeCollector{fc: model.FailureContext{InputSource: model.InputSourceCommand, ExitCode: 1}}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeInconclusive}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), baseParams())
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status == model.StatusNoFailure {
		t.Fatalf("status = no_failure, want the normal loop for a failing command")
	}
	if a.calls == 0 {
		t.Errorf("analyzer not called; guard must not fire on exit != 0")
	}
}

func TestStdinSourceExitZeroSkipsGuard(t *testing.T) {
	// The stdin source leaves ExitCode 0 by contract; the guard must not fire for it.
	c := &fakeCollector{fc: model.FailureContext{InputSource: model.InputSourceStdin, ExitCode: 0}}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeAgreement, Leading: hypRunN("h1"), Hypotheses: []model.Hypothesis{hypRunN("h1")}}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}
	pr := baseParams()
	pr.testCmd = nil

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status == model.StatusNoFailure {
		t.Fatalf("status = no_failure, want advisory for a stdin source")
	}
}

func TestSolvedWritesJournalReusingSignature(t *testing.T) {
	c := &fakeCollector{fc: model.FailureContext{ErrorClass: "assert", AffectedFiles: []string{"a.py"}}}
	se := &fakeSearcher{sig: "sig-abc"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{
		Outcome: analyze.OutcomeAgreement, Status: model.StatusSolved,
		Leading: hypRunN("h1"), Hypotheses: []model.Hypothesis{hypRunN("h1")},
		FinalVerdict: []string{"off-by-one in loop bound"},
	}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), baseParams())
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusSolved {
		t.Fatalf("status = %q, want solved", res.Status)
	}
	if len(r.writes) != 1 {
		t.Fatalf("journal writes = %d, want 1", len(r.writes))
	}
	if got := r.writes[0].SymptomSignature; got != "sig-abc" {
		t.Errorf("entry signature = %q, want the signature reused from the search step", got)
	}
	if r.writes[0].ModelRoles != (model.ModelRoles{A: "claude", B: "codex"}) {
		t.Errorf("entry roles = %+v", r.writes[0].ModelRoles)
	}
	if res.Cycles != 1 {
		t.Errorf("cycles = %d, want 1", res.Cycles)
	}
}

func TestSetTrackingBeforeWrite(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeAgreement, Status: model.StatusSolved, FinalVerdict: []string{"x"}}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}
	pr := baseParams()
	pr.journalTrack = false

	if _, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr); err != nil {
		t.Fatalf("run error: %v", err)
	}
	if len(r.order) < 2 || r.order[0] != "settracking" || r.order[1] != "write" {
		t.Fatalf("order = %v, want settracking before write", r.order)
	}
	if len(r.trackCalls) != 1 || r.trackCalls[0] != false {
		t.Errorf("track calls = %v, want [false]", r.trackCalls)
	}
}

func TestInconclusiveCountsBudget(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeInconclusive}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), baseParams())
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusBudgetExhausted {
		t.Fatalf("status = %q, want budget_exhausted", res.Status)
	}
	if a.calls != 3 {
		t.Errorf("analyzer calls = %d, want 3 (each inconclusive step spends budget)", a.calls)
	}
	if e.calls != 0 {
		t.Errorf("experimenter calls = %d, want 0 on inconclusive", e.calls)
	}
	if res.Cycles != 3 {
		t.Errorf("cycles = %d, want 3", res.Cycles)
	}
	if len(res.FinalVerdict) == 0 || !strings.Contains(res.FinalVerdict[0], "hypotheses not established") {
		t.Errorf("verdict = %v, want 'hypotheses not established'", res.FinalVerdict)
	}
	if len(r.writes) != 1 {
		t.Errorf("journal writes = %d, want 1 (budget stop records)", len(r.writes))
	}
}

func TestBudgetZeroNoCycle(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Status: model.StatusSolved}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 0

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusBudgetExhausted {
		t.Fatalf("status = %q, want budget_exhausted", res.Status)
	}
	if a.calls != 0 {
		t.Errorf("analyzer calls = %d, want 0 for budget=0", a.calls)
	}
	if res.Cycles != 0 {
		t.Errorf("cycles = %d, want 0", res.Cycles)
	}
}

func TestBudgetExhaustedKeepsBest(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	// Non-terminal each cycle: agreement without solved, leading experiment refuted.
	a := &fakeAnalyzer{results: []analyze.Result{{
		Outcome: analyze.OutcomeAgreement, Leading: hypRunN("h1"),
		Hypotheses: []model.Hypothesis{hypRunN("h1")},
	}}}
	e := &fakeExperimenter{reports: []worktree.Report{reportRunN("h1", "0/5", model.InterpretationRefutes)}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 2

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusBudgetExhausted {
		t.Fatalf("status = %q, want budget_exhausted", res.Status)
	}
	if res.Cycles != 2 || e.calls != 2 {
		t.Errorf("cycles=%d experiments=%d, want 2/2", res.Cycles, e.calls)
	}
	if len(res.Experiments) != 2 {
		t.Errorf("experiments recorded = %d, want 2", len(res.Experiments))
	}
	// With a leading hypothesis in hand, the budget verdict names it, not the
	// "hypotheses not established" fallback reserved for the no-hypotheses case.
	if len(res.FinalVerdict) == 0 || !strings.Contains(res.FinalVerdict[0], "flaky h1") {
		t.Errorf("verdict = %v, want the best leading hypothesis", res.FinalVerdict)
	}
	if strings.Contains(strings.Join(res.FinalVerdict, " "), "hypotheses not established") {
		t.Errorf("verdict must not use the no-hypotheses fallback when a best hypothesis exists: %v", res.FinalVerdict)
	}
	if got := r.writes[0].Diagnosis; !strings.Contains(got, "flaky h1") {
		t.Errorf("journal diagnosis = %q, want the best hypothesis (not the fallback)", got)
	}
}

func TestEscalationRunNtoBisect(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	bisect := model.Hypothesis{ID: "h1", Statement: "regression", ExperimentKind: model.ExperimentBisect, ExperimentParams: "good=v1 bad=HEAD", Source: model.RoleA}
	a := &fakeAnalyzer{results: []analyze.Result{
		{Outcome: analyze.OutcomeAgreement, Leading: hypRunN("h1"), Hypotheses: []model.Hypothesis{hypRunN("h1")}},
		{Outcome: analyze.OutcomeAgreement, Leading: bisect, Hypotheses: []model.Hypothesis{bisect}},
	}}
	e := &fakeExperimenter{reports: []worktree.Report{
		reportRunN("h1", "5/5", model.InterpretationRefutes), // N/N → flakiness refuted, determinism confirmed (read from the raw 5/5, not the interpretation)
		{Result: model.ExperimentResult{HypothesisID: "h1", ExperimentKind: model.ExperimentBisect, Params: "good=v1 bad=HEAD", Outcome: "abc123", Interpretation: model.InterpretationConfirms}},
	}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 2

	if _, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr); err != nil {
		t.Fatalf("run error: %v", err)
	}
	if len(e.gotDet) != 2 {
		t.Fatalf("experiment calls = %d, want 2", len(e.gotDet))
	}
	if e.gotDet[0] != false {
		t.Errorf("cycle 1 deterministicConfirmed = true, want false (no prior N/N)")
	}
	if e.gotDet[1] != true {
		t.Errorf("cycle 2 deterministicConfirmed = false, want true after N/N run_n")
	}
}

func TestFreshConfirmsSolvesInSameCycle(t *testing.T) {
	// A confirming bisect in cycle 2 is terminal solved immediately, without a
	// third cycle and without relying on the analyzer's drifting content key.
	c := &fakeCollector{fc: model.FailureContext{InputSource: model.InputSourceCommand, ExitCode: 1}}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	// Each cycle rephrases the leading statement (different Key), so analyze never
	// reports Status==solved on its content-key match — the loop's fresh-result rule
	// must carry terminality.
	c1lead := model.Hypothesis{ID: "h1", Statement: "flaky one", ExperimentKind: model.ExperimentRunN, ExperimentParams: "5", Key: "k1", Source: model.RoleA}
	c2lead := model.Hypothesis{ID: "h1", Statement: "regression two (rephrased)", ExperimentKind: model.ExperimentBisect, ExperimentParams: "v1..HEAD", Key: "k2", Source: model.RoleA}
	a := &fakeAnalyzer{results: []analyze.Result{
		{Outcome: analyze.OutcomeAgreement, Leading: c1lead, Hypotheses: []model.Hypothesis{c1lead}},
		{Outcome: analyze.OutcomeAgreement, Leading: c2lead, Hypotheses: []model.Hypothesis{c2lead}},
	}}
	e := &fakeExperimenter{reports: []worktree.Report{
		{Result: model.ExperimentResult{HypothesisID: "h1", ExperimentKind: model.ExperimentRunN, Params: "5", Outcome: "5/5", Interpretation: model.InterpretationRefutes}},
		{Result: model.ExperimentResult{HypothesisID: "h1", ExperimentKind: model.ExperimentBisect, Params: "v1..HEAD", Outcome: "abc123", Interpretation: model.InterpretationConfirms}},
	}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 5

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusSolved {
		t.Fatalf("status = %q, want solved", res.Status)
	}
	if res.Cycles != 2 || e.calls != 2 {
		t.Errorf("cycles=%d experiments=%d, want 2/2 (no cycles 3+)", res.Cycles, e.calls)
	}
	if len(res.FinalVerdict) == 0 || !strings.Contains(res.FinalVerdict[0], "abc123") {
		t.Errorf("verdict = %v, want the confirmed culprit abc123", res.FinalVerdict)
	}
	if len(r.writes) != 1 {
		t.Errorf("journal writes = %d, want 1", len(r.writes))
	}
}

func TestDeterministicNotBisectableAdvisory(t *testing.T) {
	// N/N run_n confirms determinism, then bisect finds no culprit → terminal
	// advisory "not attributable to a repository commit", not another paid cycle.
	c := &fakeCollector{fc: model.FailureContext{InputSource: model.InputSourceCommand, ExitCode: 1}}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	runNLead := model.Hypothesis{ID: "h1", Statement: "test itself raises", ExperimentKind: model.ExperimentRunN, ExperimentParams: "3", Key: "k1", Source: model.RoleA}
	bisectLead := model.Hypothesis{ID: "h1", Statement: "regression somewhere", ExperimentKind: model.ExperimentBisect, ExperimentParams: "v1..HEAD", Key: "k2", Source: model.RoleA}
	a := &fakeAnalyzer{results: []analyze.Result{
		{Outcome: analyze.OutcomeAgreement, Leading: runNLead, Hypotheses: []model.Hypothesis{runNLead}},
		{Outcome: analyze.OutcomeAgreement, Leading: bisectLead, Hypotheses: []model.Hypothesis{bisectLead}},
	}}
	e := &fakeExperimenter{reports: []worktree.Report{
		{Result: model.ExperimentResult{HypothesisID: "h1", ExperimentKind: model.ExperimentRunN, Params: "3", Outcome: "3/3", Interpretation: model.InterpretationRefutes}},
		{Result: model.ExperimentResult{HypothesisID: "h1", ExperimentKind: model.ExperimentBisect, Params: "v1..HEAD", Outcome: "", Interpretation: model.InterpretationRefutes}},
	}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 5

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusAdvisory {
		t.Fatalf("status = %q, want advisory", res.Status)
	}
	if res.Cycles != 2 || e.calls != 2 {
		t.Errorf("cycles=%d experiments=%d, want 2/2 (no extra cycles)", res.Cycles, e.calls)
	}
	if len(res.FinalVerdict) == 0 || !strings.Contains(res.FinalVerdict[0], "not attributable") {
		t.Errorf("verdict = %v, want the not-attributable conclusion", res.FinalVerdict)
	}
	if len(r.writes) != 1 {
		t.Errorf("journal writes = %d, want 1 (advisory records the conclusion)", len(r.writes))
	}
}

func TestDivergedTerminalNeedsOwnExperiment(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	lead := hypRunN("h1")
	// Diverged reported both cycles, but only terminal once h1's own experiment ran.
	a := &fakeAnalyzer{results: []analyze.Result{
		{Outcome: analyze.OutcomeDivergence, Status: model.StatusDiverged, Leading: lead, Hypotheses: []model.Hypothesis{lead}, FinalVerdict: []string{"A: x", "B: y"}},
		{Outcome: analyze.OutcomeDivergence, Status: model.StatusDiverged, Leading: lead, Hypotheses: []model.Hypothesis{lead}, FinalVerdict: []string{"A: x", "B: y"}},
	}}
	e := &fakeExperimenter{reports: []worktree.Report{reportRunN("h1", "2/5", model.InterpretationRefutes)}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 5

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if res.Status != model.StatusDiverged {
		t.Fatalf("status = %q, want diverged", res.Status)
	}
	if res.Cycles != 2 {
		t.Errorf("cycles = %d, want 2 (cycle 1 runs the experiment, cycle 2 is terminal)", res.Cycles)
	}
	if e.calls != 1 {
		t.Errorf("experiments = %d, want 1", e.calls)
	}
}

func TestDirtyWorkTreeWarning(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeAgreement, Leading: hypRunN("h1"), Hypotheses: []model.Hypothesis{hypRunN("h1")}}}}
	e := &fakeExperimenter{reports: []worktree.Report{{Result: model.ExperimentResult{HypothesisID: "h1", ExperimentKind: model.ExperimentRunN, Params: "n=5", Outcome: "0/5", Interpretation: model.InterpretationRefutes}, DirtyWorkTree: true}}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 1

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if !res.DirtyWorkTree {
		t.Errorf("Result.DirtyWorkTree = false, want true")
	}
	if !p.contains("uncommitted changes") {
		t.Errorf("no dirty-tree warning emitted; msgs=%v", p.msgs)
	}
}

func TestEnvIncompleteWarning(t *testing.T) {
	// The worktree-missing-dependencies signal surfaces as a one-time warning
	// and on the terminal Result.
	c := &fakeCollector{fc: model.FailureContext{InputSource: model.InputSourceCommand, ExitCode: 1}}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeAgreement, Leading: hypRunN("h1"), Hypotheses: []model.Hypothesis{hypRunN("h1")}}}}
	e := &fakeExperimenter{reports: []worktree.Report{{Result: model.ExperimentResult{HypothesisID: "h1", ExperimentKind: model.ExperimentRunN, Params: "n=5", Outcome: "0/5", Interpretation: model.InterpretationRefutes}, EnvIncomplete: true}}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 1

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if !res.EnvIncomplete {
		t.Errorf("Result.EnvIncomplete = false, want true")
	}
	if !p.contains("gitignored dependency") {
		t.Errorf("no env-incomplete warning emitted; msgs=%v", p.msgs)
	}
}

func TestTimeoutContextOnRuns(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeAgreement, Leading: hypRunN("h1"), Hypotheses: []model.Hypothesis{hypRunN("h1")}}}}
	e := &fakeExperimenter{reports: []worktree.Report{reportRunN("h1", "0/5", model.InterpretationRefutes)}}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 1
	pr.timeout = time.Minute

	if _, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr); err != nil {
		t.Fatalf("run error: %v", err)
	}
	if !c.gotDeadline {
		t.Errorf("collect ctx had no deadline, want bounded")
	}
	if len(e.gotDeadline) != 1 || !e.gotDeadline[0] {
		t.Errorf("experiment ctx had no deadline, want bounded")
	}
}

func TestStdinSourceStopsEarlyAdvisory(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeAgreement, Leading: hypRunN("h1"), Hypotheses: []model.Hypothesis{hypRunN("h1")}}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 5
	pr.testCmd = nil // stdin source: no test command

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if e.calls != 0 {
		t.Errorf("experiments = %d, want 0 without a test command", e.calls)
	}
	// The loop must not burn the whole budget on identical stdin analyses: a single
	// analysis, then an advisory terminal outcome (exit 0).
	if a.calls != 1 {
		t.Errorf("analyzer calls = %d, want 1 (stop after one analysis)", a.calls)
	}
	if res.Status != model.StatusAdvisory {
		t.Errorf("status = %q, want advisory", res.Status)
	}
	if res.Cycles != 1 {
		t.Errorf("cycles = %d, want 1", res.Cycles)
	}
	if len(res.Hypotheses) != 1 {
		t.Errorf("advisory result carries %d hypotheses, want 1", len(res.Hypotheses))
	}
	if len(r.writes) != 1 {
		t.Errorf("journal writes = %d, want 1 (advisory records)", len(r.writes))
	}
}

func TestStdinSourceInconclusiveAdvisory(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{results: []analyze.Result{{Outcome: analyze.OutcomeInconclusive}}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}
	pr := baseParams()
	pr.budget = 5
	pr.testCmd = nil

	res, err := run(context.Background(), newSteps(c, se, r, a, e, p), pr)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	// Even with no hypotheses, an unchanging stdin input must not loop the budget.
	if a.calls != 1 {
		t.Errorf("analyzer calls = %d, want 1", a.calls)
	}
	if res.Status != model.StatusAdvisory {
		t.Errorf("status = %q, want advisory", res.Status)
	}
}

func TestProviderErrorPropagates(t *testing.T) {
	c := &fakeCollector{}
	se := &fakeSearcher{sig: "s"}
	r := &fakeRecorder{}
	provErr := &output.CodedError{Code: output.ExitProvider, Message: "vendor down"}
	a := &fakeAnalyzer{errs: []error{provErr}}
	e := &fakeExperimenter{}
	p := &fakeProgress{}

	_, err := run(context.Background(), newSteps(c, se, r, a, e, p), baseParams())
	if err != provErr {
		t.Fatalf("err = %v, want the provider error propagated (exit 4)", err)
	}
	if len(r.writes) != 0 {
		t.Errorf("journal written on provider failure, want none")
	}
}

func TestCollectErrorPropagates(t *testing.T) {
	envErr := &output.CodedError{Code: output.ExitEnvironment, Message: "cannot run test command"}
	c := &fakeCollector{err: envErr}
	se := &fakeSearcher{}
	r := &fakeRecorder{}
	a := &fakeAnalyzer{}
	e := &fakeExperimenter{}
	p := &fakeProgress{}

	_, err := run(context.Background(), newSteps(c, se, r, a, e, p), baseParams())
	if err != envErr {
		t.Fatalf("err = %v, want the collect error propagated (exit 3)", err)
	}
	if se.calls != 0 || a.calls != 0 {
		t.Errorf("search/analyze ran after a collect failure")
	}
}

func TestRenderJSONCarriesStatus(t *testing.T) {
	out := Render(Result{Status: model.StatusSolved, Cycles: 2, Budget: 5, FinalVerdict: []string{"root cause"}}, true)
	if !strings.Contains(out, `"status": "solved"`) {
		t.Errorf("json output missing machine status; got:\n%s", out)
	}
}

func TestRenderTextSolved(t *testing.T) {
	out := Render(Result{Status: model.StatusSolved, FinalVerdict: []string{"off-by-one"}, Experiments: []model.ExperimentResult{{ExperimentKind: model.ExperimentBisect, Params: "p", Outcome: "sha", Interpretation: model.InterpretationConfirms}}}, false)
	if !strings.Contains(out, "Status: solved") || !strings.Contains(out, "off-by-one") {
		t.Errorf("text output unexpected:\n%s", out)
	}
}
