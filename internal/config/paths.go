package config

import "path/filepath"

// Dir returns the .vestigium workspace directory for repoRoot.
func Dir(repoRoot string) string {
	return filepath.Join(repoRoot, ".vestigium")
}

// JournalDir returns the journal storage directory inside the workspace.
func JournalDir(repoRoot string) string {
	return filepath.Join(Dir(repoRoot), "journal")
}

// ConfigPath returns the path to the optional config file inside the workspace.
func ConfigPath(repoRoot string) string {
	return filepath.Join(Dir(repoRoot), "config.yaml")
}
