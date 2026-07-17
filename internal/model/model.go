// Package model defines the internal data contracts shared across packages
// (failure context, hypothesis, experiment result, journal entry).
//
// This package declares the types only. Serialization, validation and
// behaviour live in the consumer packages. Field composition is governed by
// docs/data-contracts.md.
package model

import "time"

// FailureContext is the input to an investigation. It is collected before the
// first model call.
type FailureContext struct {
	TestCommand   []string
	Stdout        string
	Stderr        string
	ExitCode      int
	RecentCommits string
	Diff          string
	Blame         string
	AffectedFiles []string
	ErrorClass    string
	InputSource   InputSource
}

// Hypothesis is a candidate cause of the failure with an attached experiment.
// It is ranked within a list.
type Hypothesis struct {
	ID                      string
	Statement               string
	Rank                    int
	ExperimentKind          ExperimentKind
	ExperimentParams        string
	DistinguishingCriterion string
	Source                  Role
	// Key is a stable content signature derived in Go from the normalized
	// Statement (never trusted from the model). The orchestrator keys terminality
	// tracking on it instead of the model-supplied ID, which models renumber every
	// cycle and would false-match across cycles.
	Key string
}

// ExperimentResult is the structured outcome of running an experiment in a
// temporary worktree.
type ExperimentResult struct {
	HypothesisID   string
	HypothesisKey  string // stable content key of the hypothesis; carried from Hypothesis.Key
	ExperimentKind ExperimentKind
	Params         string
	Outcome        string
	Interpretation Interpretation
}

// ModelRoles records which vendors held roles A and B in an investigation.
type ModelRoles struct {
	A string
	B string
}

// JournalEntry is the result of an investigation: one markdown file with YAML
// frontmatter. Field composition is governed by docs/data-contracts.md.
type JournalEntry struct {
	// Frontmatter.
	ID               string // <created_at>-<short signature hash>, filename base
	Timestamp        time.Time
	SymptomSignature string // normalized signature built by the cheap model
	ErrorClass       string
	AffectedFiles    []string
	ModelRoles       ModelRoles
	CycleCount       int
	Status           Status
	// FinalVerdict holds the terminal outcome: solved → one element (the
	// diagnosis); diverged → two elements (position A, then position B);
	// budget_exhausted → the last recorded state (at least one element).
	FinalVerdict []string

	// Body sections.
	FailureSummary string
	AnalysisTrace  string
	Experiments    string
	Diagnosis      string
}
