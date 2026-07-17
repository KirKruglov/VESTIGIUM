// Package journal stores and searches investigations under .vestigium/journal
// (one markdown+YAML file per investigation, append-only). It builds a symptom
// signature with the cheap model tier, searches past records for a match, and
// returns the early-abort signal the debug loop reads. Field composition of a
// record follows docs/data-contracts.md §4.
package journal
