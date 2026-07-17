package analyze

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/textutil"
)

// defaultRunN is the run count a bisect falls back to when it is proposed before
// determinism is confirmed (enforceExperimentRule). A positive integer, the shape
// worktree.parseRunN expects.
const defaultRunN = "10"

// promptMaxField caps how much of each captured stream and git-context field is
// written into a reasoning prompt. The reasoning tier gets more room than the
// cheap extraction/signature caps, but an unbounded diff, blame or log would still
// blow up cost and context — each field is fed twice per step (roles A and B). The
// exact value is calibrated against real runs.
const promptMaxField = 8000

// hypothesisWire is the wire shape for one ranked hypothesis a role returns. The
// keys are fixed by the prompts below. Source is never read from the model — it is
// assigned in Go from which role produced the hypothesis.
type hypothesisWire struct {
	ID                      string `json:"id"`
	Statement               string `json:"statement"`
	Rank                    int    `json:"rank"`
	ExperimentKind          string `json:"experiment_kind"`
	ExperimentParams        string `json:"experiment_params"`
	DistinguishingCriterion string `json:"distinguishing_criterion"`
	Source                  string `json:"source"`
}

// hypothesesReply is role A's wire shape: a ranked list of hypotheses.
type hypothesesReply struct {
	Hypotheses []hypothesisWire `json:"hypotheses"`
}

// refutationWire is role B's wire shape: the re-ranked list plus B's stance on the
// leading hypothesis. agree_with_leading and leading_id together signal whether the
// roles converge — the exit rule reads both.
type refutationWire struct {
	Hypotheses       []hypothesisWire `json:"hypotheses"`
	AgreeWithLeading bool             `json:"agree_with_leading"`
	LeadingID        string           `json:"leading_id"`
}

// refutation is the parsed result of step B.
type refutation struct {
	Hypotheses       []model.Hypothesis
	AgreeWithLeading bool
	LeadingID        string
}

// parseHypotheses reads role A's reply tolerantly (prose or a ```json fence): the
// first balanced JSON object is decoded. Rank comes from list order (1-based) and
// Source is forced to A — the model is not trusted for either. ok is false only
// when no object is found or it does not decode; an empty list decodes with ok=true
// and inconclusiveness is decided by the caller.
func parseHypotheses(text string) ([]model.Hypothesis, bool) {
	raw, found := textutil.FirstJSONObject(text)
	if !found {
		return nil, false
	}
	var r hypothesesReply
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, false
	}
	return toHypotheses(r.Hypotheses, model.RoleA, nil)
}

// parseRefutation reads role B's reply. Source is assigned in Go: a hypothesis
// whose id was in A's list (fromA) stays A, a new one is B. ok is false when no
// object is found or it does not decode.
func parseRefutation(text string, fromA map[string]bool) (refutation, bool) {
	raw, found := textutil.FirstJSONObject(text)
	if !found {
		return refutation{}, false
	}
	var r refutationWire
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return refutation{}, false
	}
	hyps, ok := toHypotheses(r.Hypotheses, model.RoleB, fromA)
	if !ok {
		return refutation{}, false
	}
	return refutation{
		Hypotheses:       hyps,
		AgreeWithLeading: r.AgreeWithLeading,
		LeadingID:        r.LeadingID,
	}, true
}

// toHypotheses converts wire hypotheses to model hypotheses. Rank is assigned from
// list order (1-based). Source is assigned in Go, never trusted from the model: for
// role A every hypothesis is A; for role B a hypothesis carried over from A (id in
// fromA) stays A, a new one is B. Each hypothesis is validated: a non-empty id and
// statement and an experiment_kind in {run_n, bisect}; otherwise ok is false so the
// caller reports an unreadable analysis rather than passing garbage to the
// orchestrator (an empty id could also false-match prior results). An empty list is
// valid (ok=true) — inconclusiveness is decided by the caller.
func toHypotheses(wire []hypothesisWire, role model.Role, fromA map[string]bool) ([]model.Hypothesis, bool) {
	out := make([]model.Hypothesis, 0, len(wire))
	for i, w := range wire {
		if strings.TrimSpace(w.ID) == "" || strings.TrimSpace(w.Statement) == "" {
			return nil, false
		}
		kind := model.ExperimentKind(w.ExperimentKind)
		if kind != model.ExperimentRunN && kind != model.ExperimentBisect {
			return nil, false
		}
		src := role
		if role == model.RoleB && fromA[w.ID] {
			src = model.RoleA
		}
		out = append(out, model.Hypothesis{
			ID:                      w.ID,
			Statement:               w.Statement,
			Rank:                    i + 1,
			ExperimentKind:          kind,
			ExperimentParams:        w.ExperimentParams,
			DistinguishingCriterion: w.DistinguishingCriterion,
			Source:                  src,
			Key:                     hypKey(w.Statement),
		})
	}
	return out, true
}

// hypKey derives a stable content signature from a hypothesis statement: the
// statement lower-cased with whitespace collapsed, hashed to a short hex string.
// Terminality tracking keys on it rather than the model-supplied id, which models
// renumber every cycle. It is assigned in Go, never read from the model.
func hypKey(statement string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(statement), " "))
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:8])
}

// validParams reports whether params are well-formed for kind, mirroring the
// worktree parsers (parseRunN, parseBisectRange). It lets the analysis drop a
// hypothesis whose experiment could not run rather than let a malformed parameter
// abort the whole loop at experiment time.
func validParams(kind model.ExperimentKind, params string) bool {
	switch kind {
	case model.ExperimentRunN:
		n, err := strconv.Atoi(strings.TrimSpace(params))
		return err == nil && n >= 1
	case model.ExperimentBisect:
		good, bad, ok := strings.Cut(strings.TrimSpace(params), "..")
		return ok && strings.TrimSpace(good) != "" && strings.TrimSpace(bad) != ""
	default:
		return false
	}
}

// dropInvalidParams removes hypotheses whose experiment parameters are malformed
// for their (post-enforcement) kind, re-ranking the survivors from 1. A single
// garbled parameter from the model then costs one hypothesis, not the whole
// investigation.
func dropInvalidParams(hyps []model.Hypothesis) []model.Hypothesis {
	out := make([]model.Hypothesis, 0, len(hyps))
	for _, h := range hyps {
		if !validParams(h.ExperimentKind, h.ExperimentParams) {
			continue
		}
		h.Rank = len(out) + 1
		out = append(out, h)
	}
	return out
}

// enforceExperimentRule keeps the bisect precondition in Go, not only in the
// prompt: bisect is valid only for a failure whose determinism a prior run_n has
// confirmed. A bisect proposed without that confirmation is
// downgraded to a safe run_n so a model cannot break the binary search; run_n
// passes through untouched. Precise N-of-N gating stays with the orchestrator
// (worktree.Run's deterministicConfirmed) — this is defense in depth.
func enforceExperimentRule(hyps []model.Hypothesis, prior []model.ExperimentResult) []model.Hypothesis {
	confirmed := determinismConfirmed(prior)
	for i := range hyps {
		if hyps[i].ExperimentKind == model.ExperimentBisect && !confirmed {
			hyps[i].ExperimentKind = model.ExperimentRunN
			hyps[i].ExperimentParams = defaultRunN
		}
	}
	return hyps
}

// determinismConfirmed reports whether a prior run_n reproduced the failure on
// every run (N-of-N) — the determinism bisect needs before it may be proposed.
// It reads the raw outcome, not the interpretation: interpretRunN refutes flaki-
// ness for both 0/N (no repro) and N/N (always fails), so the interpretation
// alone cannot tell them apart, and a 0/N run must not admit bisect (no bad
// commit to find).
func determinismConfirmed(prior []model.ExperimentResult) bool {
	for _, r := range prior {
		if r.ExperimentKind == model.ExperimentRunN && isNofN(r.Outcome) {
			return true
		}
	}
	return false
}

// isNofN reports whether a run_n outcome "failures/n" is N-of-N with n ≥ 1: every
// run failed. A malformed outcome or 0/N returns false.
func isNofN(outcome string) bool {
	f, n, ok := strings.Cut(outcome, "/")
	if !ok {
		return false
	}
	failures, err1 := strconv.Atoi(strings.TrimSpace(f))
	total, err2 := strconv.Atoi(strings.TrimSpace(n))
	if err1 != nil || err2 != nil {
		return false
	}
	return total >= 1 && failures == total
}

// buildHypothesisPrompt frames step A: propose a ranked list of hypotheses, each
// with a distinguishing experiment. It is language-agnostic: the error class and
// affected files come from the context, no stacktrace is parsed here.
func buildHypothesisPrompt(fc model.FailureContext, prior []model.ExperimentResult) string {
	var b strings.Builder
	b.WriteString("You are the first of two debugging models analyzing a failing test run.\n")
	b.WriteString("Propose a ranked list of hypotheses for the root cause, most likely first.\n")
	b.WriteString("Respond with a single JSON object and nothing else, in exactly this shape:\n")
	b.WriteString(`{"hypotheses": [{"id": "h1", "statement": "...", "rank": 1, "experiment_kind": "run_n", "experiment_params": "...", "distinguishing_criterion": "..."}]}` + "\n")
	writeExperimentRules(&b)
	b.WriteString("\"distinguishing_criterion\": what result would confirm or refute the hypothesis.\n")
	b.WriteString("Give each hypothesis a distinct id. When a hypothesis already appears in the prior experiment results below, reuse the same id and the same statement wording for it; give any genuinely new hypothesis an id not seen before.\n")
	b.WriteString("Add no commentary.\n\n")
	writeContext(&b, fc)
	writePriorResults(&b, prior)
	return b.String()
}

// buildRefutationPrompt frames step B: attack A's hypotheses, re-rank them, and add
// your own. B must state which hypothesis it considers leading and whether it
// agrees with A's leading one — the exit rule reads both.
func buildRefutationPrompt(fc model.FailureContext, hypsA []model.Hypothesis, prior []model.ExperimentResult) string {
	var b strings.Builder
	b.WriteString("You are the second of two debugging models, from a different vendor than the first.\n")
	b.WriteString("Attack the first model's hypotheses, re-rank the list, and add your own where warranted.\n")
	b.WriteString("Respond with a single JSON object and nothing else, in exactly this shape:\n")
	b.WriteString(`{"hypotheses": [{"id": "h1", "statement": "...", "rank": 1, "source": "A", "experiment_kind": "run_n", "experiment_params": "...", "distinguishing_criterion": "..."}], "agree_with_leading": true, "leading_id": "h1"}` + "\n")
	b.WriteString("\"hypotheses\": the full ranked list after your review — keep the first model's ids for hypotheses you carry over, use new ids for your own.\n")
	b.WriteString("\"source\": \"A\" for a hypothesis from the first model, \"B\" for one you add.\n")
	b.WriteString("\"agree_with_leading\": true when you agree with the first model's top-ranked hypothesis, false otherwise.\n")
	b.WriteString("\"leading_id\": the id of the hypothesis you rank first.\n")
	writeExperimentRules(&b)
	b.WriteString("Add no commentary.\n\n")
	writeContext(&b, fc)
	b.WriteString("--- first model's ranked hypotheses ---\n")
	writeHypotheses(&b, hypsA)
	writePriorResults(&b, prior)
	return b.String()
}

// writeExperimentRules states the shared experiment contract for both roles.
func writeExperimentRules(b *strings.Builder) {
	b.WriteString("\"experiment_kind\": exactly \"run_n\" or \"bisect\".\n")
	b.WriteString("\"experiment_params\": for run_n a positive integer run count; for bisect a git commit range good..bad.\n")
	b.WriteString("Assign \"bisect\" only to a failure already confirmed deterministic by a prior run_n experiment; otherwise use \"run_n\" — a non-deterministic (flaky) failure breaks the binary search.\n")
}

// writeContext writes the failure-context sections shared by both prompts.
func writeContext(b *strings.Builder, fc model.FailureContext) {
	b.WriteString("--- test command ---\n")
	b.WriteString(strings.Join(fc.TestCommand, " "))
	b.WriteString("\n--- exit code ---\n")
	b.WriteString(strconv.Itoa(fc.ExitCode))
	b.WriteString("\n--- error class ---\n")
	b.WriteString(fc.ErrorClass)
	b.WriteString("\n--- affected files ---\n")
	b.WriteString(strings.Join(fc.AffectedFiles, ", "))
	b.WriteString("\n--- captured stdout ---\n")
	b.WriteString(textutil.TruncateStream(fc.Stdout, promptMaxField))
	b.WriteString("\n--- captured stderr ---\n")
	b.WriteString(textutil.TruncateStream(fc.Stderr, promptMaxField))
	b.WriteString("\n--- recent commits ---\n")
	b.WriteString(textutil.TruncateStream(fc.RecentCommits, promptMaxField))
	b.WriteString("\n--- diff ---\n")
	b.WriteString(textutil.TruncateStream(fc.Diff, promptMaxField))
	b.WriteString("\n--- blame ---\n")
	b.WriteString(textutil.TruncateStream(fc.Blame, promptMaxField))
	b.WriteString("\n")
}

// writeHypotheses renders a ranked hypothesis list into a prompt section.
func writeHypotheses(b *strings.Builder, hyps []model.Hypothesis) {
	for _, h := range hyps {
		b.WriteString(strconv.Itoa(h.Rank))
		b.WriteString(". [")
		b.WriteString(h.ID)
		b.WriteString("] ")
		b.WriteString(h.Statement)
		b.WriteString(" (experiment: ")
		b.WriteString(string(h.ExperimentKind))
		b.WriteString(" ")
		b.WriteString(h.ExperimentParams)
		b.WriteString("; criterion: ")
		b.WriteString(h.DistinguishingCriterion)
		b.WriteString(")\n")
	}
}

// writePriorResults renders the results of experiments already run, so both roles
// reason with what has been tested. An empty slice writes an explicit marker.
func writePriorResults(b *strings.Builder, prior []model.ExperimentResult) {
	b.WriteString("--- prior experiment results ---\n")
	if len(prior) == 0 {
		b.WriteString("(none yet)\n")
		return
	}
	for _, r := range prior {
		b.WriteString("[")
		b.WriteString(r.HypothesisID)
		b.WriteString("] ")
		b.WriteString(string(r.ExperimentKind))
		b.WriteString(" ")
		b.WriteString(r.Params)
		b.WriteString(" → outcome ")
		b.WriteString(r.Outcome)
		b.WriteString(", ")
		b.WriteString(string(r.Interpretation))
		b.WriteString("\n")
	}
	// The interpretation above is relative to the experiment's own hypothesis, not to
	// the diagnosis: a run_n "refutes" means the flakiness hypothesis was refuted
	// (the failure is deterministic when N/N, or did not reproduce when 0/N) — it does
	// not refute the leading root-cause hypothesis. Treat an N/N run_n as confirmed
	// determinism that unlocks bisect, not as evidence against the diagnosis.
	b.WriteString("(a run_n \"refutes\" refutes only the flakiness hypothesis, not the diagnosis; N/N means deterministic — proceed to bisect)\n")
}
