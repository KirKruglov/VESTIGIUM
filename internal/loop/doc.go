// Package loop is the debug orchestrator. It drives one investigation over the
// loop packages — collect failure context, look up the journal, cross-vendor
// analysis A→B, and safe experiments in a temporary worktree — cycling
// analysis→experiment until a verdict or the budget runs out, then records the
// outcome in the journal.
//
// The orchestrator depends on its neighbours through consumer-side interfaces
// (the seams below), so unit tests drive the whole loop with fakes. Run wires the
// real adapters over provider.Layer, git.Repo, the repo root and config.
package loop
