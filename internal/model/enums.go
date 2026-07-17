package model

// InputSource identifies how a failure context was fed to the debug loop.
type InputSource string

const (
	InputSourceCommand InputSource = "command"
	InputSourceStdin   InputSource = "stdin"
)

// ExperimentKind is the type of experiment attached to a hypothesis.
type ExperimentKind string

const (
	ExperimentRunN   ExperimentKind = "run_n"
	ExperimentBisect ExperimentKind = "bisect"
)

// Role is a model role in a cross-vendor debug cycle.
type Role string

const (
	RoleA Role = "A"
	RoleB Role = "B"
)

// Interpretation is the verdict of an experiment against its hypothesis.
type Interpretation string

const (
	InterpretationConfirms Interpretation = "confirms"
	InterpretationRefutes  Interpretation = "refutes"
)

// Status is the machine-stable outcome of an investigation. Human-readable
// names are rendered by the output layer, not stored here.
type Status string

const (
	StatusSolved          Status = "solved"
	StatusDiverged        Status = "diverged"
	StatusBudgetExhausted Status = "budget_exhausted"
	StatusJournalMatch    Status = "journal_match"
	// StatusAdvisory is a terminal outcome carrying an unconfirmed conclusion at exit
	// 0: a stdin-only investigation (no test command, so experiments cannot run),
	// or a deterministic failure that bisect could not attribute to any repository
	// commit. The verdict text carries the specifics.
	StatusAdvisory Status = "advisory"
	// StatusNoFailure is the terminal outcome of the early success guard: the test
	// command exited 0, so there is nothing to debug. The paid loop is not entered
	// and no journal entry is written. It is a success (exit 0).
	StatusNoFailure Status = "no_failure"
)
