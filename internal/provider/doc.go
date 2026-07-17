// Package provider wraps the claude and codex CLIs as headless subprocesses and
// assigns the A/B model roles behind a single interface (ARCHITECTURE.md §4).
// Model choice per call tier (reasoning / cheap) is hidden inside the vendor
// wrapper and never exposed to config.
package provider
