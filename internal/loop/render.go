package loop

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/KirKruglov/vestigium/internal/model"
)

// Render turns a terminal Result into the stdout string in the active format.
// Human-readable status names appear only in text mode; JSON carries the
// machine-stable status value.
func Render(r Result, jsonMode bool) string {
	if jsonMode {
		return renderJSON(r)
	}
	return renderText(r)
}

func renderText(r Result) string {
	var b strings.Builder
	switch r.Status {
	case model.StatusSolved:
		b.WriteString("Status: solved\n")
		if len(r.FinalVerdict) > 0 {
			fmt.Fprintf(&b, "Root cause: %s\n", r.FinalVerdict[0])
		}
		if exp, ok := lastConfirming(r.Experiments); ok {
			fmt.Fprintf(&b, "Confirming experiment: %s %s → %s\n", exp.ExperimentKind, exp.Params, exp.Outcome)
		}
	case model.StatusDiverged:
		b.WriteString("Status: diverged\n")
		if len(r.FinalVerdict) > 0 {
			fmt.Fprintf(&b, "Position A: %s\n", r.FinalVerdict[0])
		}
		if len(r.FinalVerdict) > 1 {
			fmt.Fprintf(&b, "Position B: %s\n", r.FinalVerdict[1])
		}
		if r.Leading.ExperimentKind != "" {
			fmt.Fprintf(&b, "Differentiating experiment: %s %s\n", r.Leading.ExperimentKind, r.Leading.ExperimentParams)
		}
		// Why the roles were not reconciled: the differentiating experiment ran but
		// the models still disagree, so both positions are handed to the human.
		b.WriteString("Note: the differentiating experiment ran but the models did not converge; both positions are reported for you to judge.\n")
	case model.StatusAdvisory:
		b.WriteString("Status: advisory (unconfirmed conclusion)\n")
		if len(r.FinalVerdict) > 0 {
			fmt.Fprintf(&b, "Conclusion: %s\n", r.FinalVerdict[0])
		}
		if len(r.Hypotheses) > 0 {
			b.WriteString("Hypotheses:\n")
			for _, h := range r.Hypotheses {
				fmt.Fprintf(&b, "  - [rank %d] %s\n", h.Rank, h.Statement)
			}
		}
	case model.StatusBudgetExhausted:
		b.WriteString("Status: budget exhausted\n")
		fmt.Fprintf(&b, "Cycles: %d / %d\n", r.Cycles, r.Budget)
		switch {
		case r.Leading.Statement != "":
			fmt.Fprintf(&b, "Best hypothesis: %s\n", r.Leading.Statement)
		case len(r.FinalVerdict) > 0:
			fmt.Fprintf(&b, "Best available: %s\n", r.FinalVerdict[0])
		}
		if len(r.Experiments) > 0 {
			b.WriteString("Experiments:\n")
			for _, e := range r.Experiments {
				fmt.Fprintf(&b, "  - %s %s → %s (%s)\n", e.ExperimentKind, e.Params, e.Outcome, e.Interpretation)
			}
		}
	case model.StatusNoFailure:
		b.WriteString("Status: no failure (the command exited 0; nothing to debug)\n")
		b.WriteString("If the failure happened earlier, pass the stacktrace via stdin: vestigium debug < trace.txt\n")
	case model.StatusJournalMatch:
		b.WriteString("Status: journal match (diagnosis from journal; full cycle not run)\n")
		if len(r.Match.Verdict) > 0 {
			fmt.Fprintf(&b, "Past verdict: %s\n", strings.Join(r.Match.Verdict, " | "))
		}
		fmt.Fprintf(&b, "Entry: %s (%s)\n", r.Match.File, r.Match.CreatedAt.Format(time.RFC3339))
	default:
		fmt.Fprintf(&b, "Status: %s\n", r.Status)
	}
	// The dirty-tree warning belongs in the final result, not only in a mid-run
	// stderr milestone, so it survives in the captured output.
	if r.DirtyWorkTree {
		b.WriteString("Warning: the working tree had uncommitted changes; the experiment ran against HEAD, so a failure from uncommitted code may not reproduce.\n")
	}
	if r.EnvIncomplete {
		b.WriteString("Warning: the experiment worktree lacked gitignored dependencies present in your tree (e.g. node_modules, .venv, target); a reproduction or bisect culprit may reflect missing dependencies rather than the real defect.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// lastConfirming returns the last confirming experiment, or the last experiment
// run when none confirmed.
func lastConfirming(exps []model.ExperimentResult) (model.ExperimentResult, bool) {
	for i := len(exps) - 1; i >= 0; i-- {
		if exps[i].Interpretation == model.InterpretationConfirms {
			return exps[i], true
		}
	}
	if len(exps) > 0 {
		return exps[len(exps)-1], true
	}
	return model.ExperimentResult{}, false
}

// jsonResult is the wire shape for FormatJSON. The status field is
// machine-stable; empty fields are omitted.
type jsonResult struct {
	Status        string           `json:"status"`
	Cycles        int              `json:"cycles"`
	Budget        int              `json:"budget"`
	Verdict       []string         `json:"verdict,omitempty"`
	Leading       string           `json:"leading_hypothesis,omitempty"`
	Hypotheses    []string         `json:"hypotheses,omitempty"`
	Experiments   []jsonExperiment `json:"experiments,omitempty"`
	DirtyWorkTree bool             `json:"dirty_work_tree,omitempty"`
	EnvIncomplete bool             `json:"env_incomplete,omitempty"`
	JournalFile   string           `json:"journal_file,omitempty"`
	Match         *jsonMatch       `json:"journal_match,omitempty"`
}

type jsonExperiment struct {
	Kind           string `json:"kind"`
	Params         string `json:"params"`
	Outcome        string `json:"outcome"`
	Interpretation string `json:"interpretation"`
}

type jsonMatch struct {
	Verdict   []string `json:"verdict,omitempty"`
	File      string   `json:"file"`
	CreatedAt string   `json:"created_at"`
}

func renderJSON(r Result) string {
	jr := jsonResult{
		Status:        string(r.Status),
		Cycles:        r.Cycles,
		Budget:        r.Budget,
		Verdict:       r.FinalVerdict,
		DirtyWorkTree: r.DirtyWorkTree,
		EnvIncomplete: r.EnvIncomplete,
		JournalFile:   r.JournalFile,
	}
	if r.Leading.Statement != "" {
		jr.Leading = r.Leading.Statement
	}
	for _, h := range r.Hypotheses {
		jr.Hypotheses = append(jr.Hypotheses, h.Statement)
	}
	for _, e := range r.Experiments {
		jr.Experiments = append(jr.Experiments, jsonExperiment{
			Kind:           string(e.ExperimentKind),
			Params:         e.Params,
			Outcome:        e.Outcome,
			Interpretation: string(e.Interpretation),
		})
	}
	if r.Status == model.StatusJournalMatch {
		jr.Match = &jsonMatch{
			Verdict:   r.Match.Verdict,
			File:      r.Match.File,
			CreatedAt: r.Match.CreatedAt.Format(time.RFC3339),
		}
	}
	// Marshal cannot fail for these plain fields.
	b, _ := json.MarshalIndent(jr, "", "  ")
	return string(b)
}
