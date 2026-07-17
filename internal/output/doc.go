// Package output is the shared CLI output layer and the single source of exit
// codes for VESTIGIUM. It renders the two-stream model (result on stdout,
// progress and errors on stderr), the three verbosity levels, pipe-aware
// coloring, and the unified error format. See docs/ARCHITECTURE.md for how this
// package fits the overall layout.
package output
