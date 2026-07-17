package config

import (
	"errors"
	"io/fs"
	"os"

	"github.com/KirKruglov/vestigium/internal/output"
)

// exampleConfig is the starter config written by Init. Its values mirror the
// built-in defaults returned by Default().
const exampleConfig = `models:
  a: claude        # role A — hypotheses
  b: codex         # role B — refutation
budget: 5          # limit of analyze->experiment cycles
journal:
  track: true      # git-track .vestigium/journal
`

// EnsureWorkspace creates .vestigium/ and .vestigium/journal/ if absent. It is
// idempotent and used by the lazy first-journal-write path. A creation
// failure is reported as an environment error (code 3).
func EnsureWorkspace(repoRoot string) error {
	if err := os.MkdirAll(JournalDir(repoRoot), 0o755); err != nil {
		return &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot create the .vestigium directory",
			Cause:   err.Error(),
		}
	}
	return nil
}

// Init explicitly provisions the workspace for `vestigium init`: it creates the
// directory structure and writes an example config.yaml when none exists. An
// existing user config is never overwritten. IO failures are reported as
// environment errors (code 3).
func Init(repoRoot string) error {
	if err := EnsureWorkspace(repoRoot); err != nil {
		return err
	}

	path := ConfigPath(repoRoot)
	if _, err := os.Stat(path); err == nil {
		return nil // config already present — leave it untouched
	} else if !errors.Is(err, fs.ErrNotExist) {
		return &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot check the config file",
			Cause:   err.Error(),
		}
	}

	if err := os.WriteFile(path, []byte(exampleConfig), 0o644); err != nil {
		return &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot write the example config",
			Cause:   err.Error(),
		}
	}
	return nil
}
