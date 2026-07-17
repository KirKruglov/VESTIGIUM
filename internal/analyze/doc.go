// Package analyze runs one step of the cross-vendor analysis: role A proposes a
// ranked list of hypotheses, each with a distinguishing experiment; role B, a
// different vendor, refutes them, re-ranks and adds its own. The step yields the
// ranked hypotheses, the leading hypothesis with its attached experiment, and —
// when prior experiment results already close the exit rule — a terminal verdict
// (solved / diverged) for the journal.
//
// It is a single A→B step. Looping analysis→experiment until a verdict is the
// orchestrator's job, not this package's. Models are reached through the
// provider layer's reasoning tier; the package holds a narrow interface over it
// so it can be unit-tested without invoking real vendor CLIs.
package analyze
