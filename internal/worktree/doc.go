// Package worktree runs safe experiments against a repository without touching
// the user's working tree. Each experiment executes inside a temporary git
// worktree that shares the repository object store (no full clone) and is always
// torn down, including on error (docs/ARCHITECTURE.md §6).
//
// Two runner-agnostic experiments are supported, both driven by a hypothesis
// (model.Hypothesis) and returning an experiment result (model.ExperimentResult):
//
//   - run_n: run the user's test command N times and count failures, separating a
//     flaky test (intermediate outcome) from a deterministic break (0/N or N/N).
//   - bisect: drive git bisect over a commit range with the user's test command as
//     the good/bad criterion, returning the culprit commit. Bisect is gated on a
//     determinism confirmation from a prior N-of-N run.
//
// The package never calls a model; experiments are mechanical. The consumer is
// the debug-loop orchestrator.
package worktree
