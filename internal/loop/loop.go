package loop

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/KirKruglov/vestigium/internal/analyze"
	"github.com/KirKruglov/vestigium/internal/collect"
	"github.com/KirKruglov/vestigium/internal/journal"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/worktree"
)

// defaultRunTimeout bounds a single test-command run — collection and each
// experiment. It is an internal parameter of the orchestrator, calibrated by
// dogfooding; a hung test command must not stall the loop.
const defaultRunTimeout = 5 * time.Minute

// collector gathers the failure context.
type collector interface {
	Collect(ctx context.Context, src collect.Source) (model.FailureContext, error)
}

// searcher looks up the journal and returns the current symptom signature for
// reuse in the final entry, even without a match.
type searcher interface {
	Search(ctx context.Context, fc model.FailureContext) (journal.Match, string, error)
}

// recorder applies the journal git-tracking setting and writes the outcome.
type recorder interface {
	SetTracking(track bool) error
	Write(entry model.JournalEntry) (string, error)
}

// analyzer runs one cross-vendor analysis step A→B.
type analyzer interface {
	Analyze(ctx context.Context, fc model.FailureContext, prior []model.ExperimentResult) (analyze.Result, error)
}

// experimenter runs a hypothesis's experiment in a temporary worktree.
type experimenter interface {
	Run(ctx context.Context, h model.Hypothesis, testCmd []string, deterministicConfirmed bool) (worktree.Report, error)
}

// Progress is the loop's stderr progress sink. *output.Printer satisfies it;
// Milestone is suppressed under --quiet by the printer.
type Progress interface {
	Milestone(text string)
	Verbose(text string)
}

// steps bundles the injected seams so run stays independent of the real packages.
type steps struct {
	collector    collector
	searcher     searcher
	recorder     recorder
	analyzer     analyzer
	experimenter experimenter
	progress     Progress
}

// runParams is the loop's per-invocation configuration.
type runParams struct {
	source           collect.Source
	testCmd          []string
	budget           int
	roles            model.ModelRoles
	journalTrack     bool
	timeout          time.Duration
	firstDebug       bool // .vestigium/ absent → emit the one-time budget notice
	showBudgetNotice bool // false in JSON mode
}

// Result is the terminal outcome for the command to render and map to an exit
// code. Status is machine-stable.
type Result struct {
	Status        model.Status
	Cycles        int
	Budget        int
	FinalVerdict  []string
	Leading       model.Hypothesis
	Hypotheses    []model.Hypothesis // ranked list from the final step (advisory)
	Experiments   []model.ExperimentResult
	DirtyWorkTree bool
	EnvIncomplete bool          // worktree lacks gitignored deps present in the main tree
	JournalFile   string        // written entry path; empty on a journal match
	Match         journal.Match // set only on a journal match
}

// expKey identifies an executed differentiating experiment precisely, by the
// triple (kind, params, hypothesis content key) — the orchestrator's own
// tracking, matching analyze.differentiatingDone on the same triple and keyed on
// the stable content key rather than the model-renumbered id.
type expKey struct {
	kind   model.ExperimentKind
	params string
	hypKey string
}

// run drives the investigation. It is the injection seam: all neighbours are
// reached through steps, so tests exercise the full control flow with fakes.
func run(ctx context.Context, s steps, p runParams) (Result, error) {
	if p.timeout <= 0 {
		p.timeout = defaultRunTimeout
	}

	// Environment autolaunch now lives in the debug command (before loop.Run); here
	// p.firstDebug drives only the one-time budget notice below.

	// One-time budget notice on first debug: stderr, before the first cycle;
	// suppressed under --quiet (by Milestone) and in JSON mode.
	if p.firstDebug && p.showBudgetNotice {
		s.progress.Milestone(fmt.Sprintf(
			"budget: up to %d analysis→experiment cycles; debug calls paid providers. Change with --budget or the budget config key.",
			p.budget))
	}

	// Collect the failure context, time-bounded.
	s.progress.Milestone("collecting failure context")
	cctx, cancel := context.WithTimeout(ctx, p.timeout)
	fc, err := s.collector.Collect(cctx, p.source)
	cancel()
	if err != nil {
		return Result{}, err // e.g. a non-runnable test command → exit 3
	}

	// Early success guard: a command source that exited 0 with no extracted
	// error class has no failure to debug. Stop before any paid provider call and
	// without writing a journal entry — a full cycle would only burn quota to
	// conclude "no command-level failure". The stdin source has no exit code (it is
	// left 0), so it is deliberately excluded and follows the normal path.
	if fc.InputSource == model.InputSourceCommand && fc.ExitCode == 0 && fc.ErrorClass == "" {
		s.progress.Milestone("the command exited 0; nothing to debug (no analysis run)")
		return Result{Status: model.StatusNoFailure, Budget: p.budget}, nil
	}

	// Look up the journal. The signature is returned for reuse in the final entry,
	// even when there is no match.
	s.progress.Milestone("searching the journal")
	match, signature, err := s.searcher.Search(ctx, fc)
	if err != nil {
		return Result{}, err
	}
	if match.Found {
		// Early break: show the past diagnosis, write nothing, exit 0.
		s.progress.Milestone("journal match: reusing the past diagnosis")
		return Result{Status: model.StatusJournalMatch, Budget: p.budget, Match: match}, nil
	}

	// Analysis→experiment cycles up to the budget.
	var (
		prior         []model.ExperimentResult
		experiments   []model.ExperimentResult
		best          analyze.Result
		haveBest      bool
		dirty         bool
		dirtyWarned   bool
		envIncomplete bool
		envWarned     bool
		cycles        int
	)
	executed := map[expKey]bool{}

	for cycles < p.budget {
		cycles++
		s.progress.Milestone(fmt.Sprintf("cycle %d/%d: analysis (A→B)", cycles, p.budget))
		res, err := s.analyzer.Analyze(ctx, fc, prior)
		if err != nil {
			return Result{}, err // provider failure on a reasoning call → exit 4
		}

		if res.Outcome == analyze.OutcomeInconclusive {
			if len(p.testCmd) == 0 {
				// stdin source with no hypotheses: the input will not change, so a
				// repeated identical analysis cannot help — stop with an advisory
				// outcome instead of burning the budget.
				s.progress.Verbose("stdin source: no hypotheses and no experiment possible; stopping (advisory)")
				return s.finish(fc, p, signature, advisoryOutcome(res, experiments, dirty, envIncomplete, cycles))
			}
			// No hypotheses. The cycle is unproductive but still counts against the
			// budget, so an unchanging input cannot loop forever.
			s.progress.Milestone("no hypotheses produced; the cycle counts against the budget")
			continue
		}
		best, haveBest = res, true
		s.progress.Verbose(fmt.Sprintf("analysis produced %d hypotheses; leading: %s", len(res.Hypotheses), res.Leading.Statement))

		if len(p.testCmd) == 0 {
			// stdin source: experiments cannot run, so one productive analysis is
			// terminal — return the ranked hypotheses as advisory (exit 0).
			s.progress.Verbose("stdin source: no test command; stopping after one analysis (advisory)")
			return s.finish(fc, p, signature, advisoryOutcome(res, experiments, dirty, envIncomplete, cycles))
		}

		if res.Status == model.StatusSolved {
			return s.finish(fc, p, signature, stepOutcome{
				status: model.StatusSolved, verdict: res.FinalVerdict, leading: res.Leading,
				hypotheses: res.Hypotheses, experiments: experiments, dirty: dirty, envIncomplete: envIncomplete, cycles: cycles,
			})
		}
		if r, ok := solvedResult(res.Leading, prior); ok && res.Outcome == analyze.OutcomeAgreement {
			// Defense in depth: with the roles agreeing, a confirming bisect result
			// matching the leading hypothesis's experiment range means solved even if
			// analyze's content-key match drifted between cycles (the primary in-cycle
			// rule below already catches the same result the cycle it runs, so this
			// rarely triggers). Scoped to agreement so it never overrides the diverged
			// path. The verdict is built identically to analyze's own solved path.
			return s.finish(fc, p, signature, stepOutcome{
				status: model.StatusSolved, verdict: []string{analyze.Diagnosis(res.Leading, r)},
				leading: res.Leading, hypotheses: res.Hypotheses, experiments: experiments,
				dirty: dirty, envIncomplete: envIncomplete, cycles: cycles,
			})
		}
		if res.Status == model.StatusDiverged && divergedTerminal(res.Leading, executed) {
			// Terminal only once the leading hypothesis's own differentiating
			// experiment has actually run (precise (kind, params, content key)
			// tracking), not on analyze's coarse (kind, params) match.
			return s.finish(fc, p, signature, stepOutcome{
				status: model.StatusDiverged, verdict: res.FinalVerdict, leading: res.Leading,
				hypotheses: res.Hypotheses, experiments: experiments, dirty: dirty, envIncomplete: envIncomplete, cycles: cycles,
			})
		}

		leading := res.Leading

		// Escalation run_n(N/N)→bisect: derive determinism from prior and pass
		// it to the worktree, which gates bisect on it. analyze downgrades bisect to
		// run_n until confirmed, so the two views agree.
		det := determinismConfirmed(prior)
		s.progress.Verbose(fmt.Sprintf("running %s experiment (params %q) for leading hypothesis: %s",
			leading.ExperimentKind, leading.ExperimentParams, leading.Statement))
		s.progress.Milestone(fmt.Sprintf("cycle %d/%d: experiment %s", cycles, p.budget, leading.ExperimentKind))
		ectx, cancel := context.WithTimeout(ctx, p.timeout)
		report, err := s.experimenter.Run(ectx, leading, p.testCmd, det)
		cancel()
		if err != nil {
			return Result{}, err
		}
		if report.DirtyWorkTree {
			// A failure from uncommitted code may not reproduce in the worktree. The
			// warning is emitted once per run, not once per cycle.
			dirty = true
			if !dirtyWarned {
				dirtyWarned = true
				s.progress.Milestone("warning: the working tree has uncommitted changes; a failure caused by uncommitted code may not reproduce in the experiment worktree (a run_n experiment would show 0 of N)")
			}
		}
		if report.EnvIncomplete {
			// The worktree holds only git-tracked files, so gitignored
			// dependencies are missing there — a run_n/bisect result may reflect the
			// missing dependency rather than the real defect. Warn once per run.
			envIncomplete = true
			if !envWarned {
				envWarned = true
				s.progress.Milestone("warning: the experiment worktree holds only git-tracked files; this repository has gitignored dependency directories (e.g. node_modules, .venv, target) absent from the worktree, so a reproduction or a bisect culprit may reflect missing dependencies rather than the real defect — not a confident result")
			}
		}
		s.progress.Verbose(fmt.Sprintf("experiment %s → outcome %s (%s)",
			report.Result.ExperimentKind, report.Result.Outcome, describeOutcome(report.Result)))
		experiments = append(experiments, report.Result)
		prior = append(prior, report.Result)
		executed[expKey{leading.ExperimentKind, leading.ExperimentParams, leading.Key}] = true

		// Primary in-cycle rule: with the roles agreeing, evaluate the fresh experiment
		// result in the same cycle. A confirming experiment for the leading hypothesis
		// is terminal solved — independent of the drifting content key and without
		// waiting for the next analysis. For bisect this fires in cycle 2 right after a
		// confirms, so the loop does not repeat the same bisect until the budget is
		// gone. Scoped to agreement to match the solved rule (agreement + confirmed
		// experiment) and leave the diverged path untouched.
		if res.Outcome == analyze.OutcomeAgreement && report.Result.Interpretation == model.InterpretationConfirms {
			return s.finish(fc, p, signature, stepOutcome{
				status:        model.StatusSolved,
				verdict:       []string{analyze.Diagnosis(leading, report.Result)},
				leading:       leading,
				hypotheses:    res.Hypotheses,
				experiments:   experiments,
				dirty:         dirty,
				envIncomplete: envIncomplete,
				cycles:        cycles,
			})
		}
		// With the roles agreeing, a bisect that refuted (found no culprit) after
		// a prior N/N run_n confirmed determinism means the failure is deterministic
		// but not attributable to any repository commit (cause in the test command or
		// environment) — a terminal advisory conclusion, not another paid cycle
		// repeating the bisect. Scoped to agreement so it never overrides diverged.
		if res.Outcome == analyze.OutcomeAgreement &&
			leading.ExperimentKind == model.ExperimentBisect &&
			report.Result.Interpretation == model.InterpretationRefutes &&
			determinismConfirmed(prior) {
			return s.finish(fc, p, signature, stepOutcome{
				status: model.StatusAdvisory,
				verdict: []string{"deterministic failure not attributable to any repository " +
					"commit (cause in the test command or environment); bisect found no culprit"},
				leading:       leading,
				hypotheses:    res.Hypotheses,
				experiments:   experiments,
				dirty:         dirty,
				envIncomplete: envIncomplete,
				cycles:        cycles,
			})
		}
	}

	// Budget exhausted without a verdict: best available result, status
	// budget_exhausted.
	s.progress.Milestone("budget exhausted; returning the best available result")
	var (
		verdict []string
		leading model.Hypothesis
		hyps    []model.Hypothesis
	)
	if haveBest {
		verdict, leading, hyps = best.FinalVerdict, best.Leading, best.Hypotheses
		if len(verdict) == 0 && leading.Statement != "" {
			// The best step never reached a terminal verdict, but it did produce a
			// leading hypothesis: record it as the best-available diagnosis so the
			// journal keeps the accumulated knowledge, rather than the "no hypotheses"
			// fallback which is reserved for the genuine no-hypotheses case.
			verdict = []string{leading.Statement + " (best available; not confirmed within the budget)"}
		}
	}
	if len(verdict) == 0 {
		verdict = []string{"no confirmed diagnosis within the budget (hypotheses not established)"}
	}
	return s.finish(fc, p, signature, stepOutcome{
		status: model.StatusBudgetExhausted, verdict: verdict, leading: leading,
		hypotheses: hyps, experiments: experiments, dirty: dirty, envIncomplete: envIncomplete, cycles: cycles,
	})
}

// advisoryOutcome builds the terminal state for a stdin-only investigation: the
// ranked hypotheses with the leading statement as an advisory verdict, or a note
// when none were formed. No experiment ran, so the verdict is explicitly
// unconfirmed.
func advisoryOutcome(res analyze.Result, experiments []model.ExperimentResult, dirty, envIncomplete bool, cycles int) stepOutcome {
	verdict := []string{"no hypotheses could be formed from the provided stacktrace"}
	if res.Leading.Statement != "" {
		verdict = []string{res.Leading.Statement + " (advisory: no experiment run; pass a test command after `--` to confirm)"}
	}
	return stepOutcome{
		status:        model.StatusAdvisory,
		verdict:       verdict,
		leading:       res.Leading,
		hypotheses:    res.Hypotheses,
		experiments:   experiments,
		dirty:         dirty,
		envIncomplete: envIncomplete,
		cycles:        cycles,
	}
}

// stepOutcome is the terminal state finish records and returns.
type stepOutcome struct {
	status        model.Status
	verdict       []string
	leading       model.Hypothesis
	hypotheses    []model.Hypothesis
	experiments   []model.ExperimentResult
	dirty         bool
	envIncomplete bool
	cycles        int
}

// finish applies the journal git-tracking setting and writes the full journal
// entry, reusing the signature from the search step, then returns the Result.
func (s steps) finish(fc model.FailureContext, p runParams, signature string, o stepOutcome) (Result, error) {
	// Apply config.journal.track before the first write, or track:false has no
	// effect.
	if err := s.recorder.SetTracking(p.journalTrack); err != nil {
		return Result{}, err
	}
	entry := model.JournalEntry{
		Timestamp:        time.Now().UTC(),
		SymptomSignature: signature,
		ErrorClass:       fc.ErrorClass,
		AffectedFiles:    fc.AffectedFiles,
		ModelRoles:       p.roles,
		CycleCount:       o.cycles,
		Status:           o.status,
		FinalVerdict:     o.verdict,
		FailureSummary:   summarizeFailure(fc),
		AnalysisTrace:    summarizeAnalysis(o.hypotheses),
		Experiments:      summarizeExperiments(o.experiments),
		Diagnosis:        strings.Join(o.verdict, "\n\n"),
	}
	file, err := s.recorder.Write(entry)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Status:        o.status,
		Cycles:        o.cycles,
		Budget:        p.budget,
		FinalVerdict:  o.verdict,
		Leading:       o.leading,
		Hypotheses:    o.hypotheses,
		Experiments:   o.experiments,
		DirtyWorkTree: o.dirty,
		EnvIncomplete: o.envIncomplete,
		JournalFile:   file,
	}, nil
}

// divergedTerminal reports whether the leading hypothesis's own differentiating
// experiment has already been run — the orchestrator's precise terminal-diverged
// gate.
func divergedTerminal(leading model.Hypothesis, executed map[expKey]bool) bool {
	return executed[expKey{leading.ExperimentKind, leading.ExperimentParams, leading.Key}]
}

// solvedResult reports a prior confirming bisect result whose commit range matches
// the leading hypothesis's experiment — the orchestrator's terminal-solved gate,
// keyed on (kind, params) rather than the drifting content key so a rephrased
// leader still resolves (defense in depth). It is restricted to bisect: a
// bisect range is specific to the failure, whereas run_n params (a run count) are
// generic and would risk matching an unrelated hypothesis. run_n confirmations are
// already made terminal in the same cycle they run (the primary in-cycle rule).
func solvedResult(leading model.Hypothesis, prior []model.ExperimentResult) (model.ExperimentResult, bool) {
	if leading.ExperimentKind != model.ExperimentBisect {
		return model.ExperimentResult{}, false
	}
	for _, r := range prior {
		if r.Interpretation == model.InterpretationConfirms &&
			r.ExperimentKind == leading.ExperimentKind &&
			r.Params == leading.ExperimentParams {
			return r, true
		}
	}
	return model.ExperimentResult{}, false
}

// determinismConfirmed reports whether prior holds an N-of-N run_n outcome, which
// confirms a deterministic failure and unlocks bisect. It mirrors the gate
// worktree.Run applies, so the orchestrator and the worktree agree.
func determinismConfirmed(prior []model.ExperimentResult) bool {
	for _, r := range prior {
		if r.ExperimentKind == model.ExperimentRunN && isNofN(r.Outcome) {
			return true
		}
	}
	return false
}

// isNofN parses a run_n outcome "failures/n" and reports whether every run failed
// (failures == n, n ≥ 1) — stable reproduction, i.e. determinism.
func isNofN(outcome string) bool {
	parts := strings.SplitN(outcome, "/", 2)
	if len(parts) != 2 {
		return false
	}
	failures, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	n, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil {
		return false
	}
	return n >= 1 && failures == n
}

// summarizeFailure renders the "Failure context" body section.
func summarizeFailure(fc model.FailureContext) string {
	var b strings.Builder
	if len(fc.TestCommand) > 0 {
		fmt.Fprintf(&b, "Command: %s\n", strings.Join(fc.TestCommand, " "))
	}
	fmt.Fprintf(&b, "Input source: %s\n", fc.InputSource)
	if fc.ErrorClass != "" {
		fmt.Fprintf(&b, "Error class: %s\n", fc.ErrorClass)
	}
	// The exit code exists only for the command source; the stdin path has none, so
	// printing "Exit code: 0" there would mislead.
	if fc.InputSource == model.InputSourceCommand {
		fmt.Fprintf(&b, "Exit code: %d\n", fc.ExitCode)
	}
	if len(fc.AffectedFiles) > 0 {
		fmt.Fprintf(&b, "Affected files: %s\n", strings.Join(fc.AffectedFiles, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}

// summarizeAnalysis renders the "Analysis" body section from the final ranked
// hypotheses.
func summarizeAnalysis(hyps []model.Hypothesis) string {
	if len(hyps) == 0 {
		return "No hypotheses were produced."
	}
	var b strings.Builder
	for _, h := range hyps {
		fmt.Fprintf(&b, "- [%s, rank %d] %s (experiment: %s %s)\n",
			h.Source, h.Rank, h.Statement, h.ExperimentKind, h.ExperimentParams)
	}
	return strings.TrimRight(b.String(), "\n")
}

// summarizeExperiments renders the "Experiments" body section.
func summarizeExperiments(exps []model.ExperimentResult) string {
	if len(exps) == 0 {
		return "No experiments were run."
	}
	var b strings.Builder
	for _, e := range exps {
		fmt.Fprintf(&b, "- %s %s → %s (%s)\n", e.ExperimentKind, e.Params, e.Outcome, describeOutcome(e))
	}
	return strings.TrimRight(b.String(), "\n")
}

// describeOutcome renders an experiment's interpretation in hypothesis-relative
// terms, so a run_n "refutes" is not read as refuting the diagnosis. A
// run_n experiment tests the flakiness hypothesis: an intermediate outcome confirms
// flakiness, a deterministic one (N/N or 0/N) refutes it. A bisect tests a
// regression hypothesis: a culprit confirms it, none refutes it.
func describeOutcome(e model.ExperimentResult) string {
	switch e.ExperimentKind {
	case model.ExperimentRunN:
		switch {
		case isNofN(e.Outcome):
			return "deterministic — flakiness hypothesis refuted"
		case isZeroFailures(e.Outcome):
			return "no reproduction — flakiness hypothesis refuted"
		default:
			return "flaky — flakiness hypothesis confirmed"
		}
	case model.ExperimentBisect:
		if e.Interpretation == model.InterpretationConfirms {
			return "culprit found — regression hypothesis confirmed"
		}
		return "no culprit — regression hypothesis refuted"
	default:
		return string(e.Interpretation)
	}
}

// isZeroFailures reports whether a run_n outcome "failures/n" had zero failures
// (no reproduction), the deterministic outcome distinct from N/N.
func isZeroFailures(outcome string) bool {
	parts := strings.SplitN(outcome, "/", 2)
	if len(parts) != 2 {
		return false
	}
	failures, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	return err == nil && failures == 0
}
