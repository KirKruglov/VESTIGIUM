package command

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/KirKruglov/vestigium/internal/config"
	"github.com/KirKruglov/vestigium/internal/git"
	"github.com/KirKruglov/vestigium/internal/output"
)

// newInitCommand explicitly creates .vestigium/ with an example config, the
// eager alternative to the lazy path. The workspace is placed at
// the git repository root, not the working directory, so running init from a
// subdirectory still provisions a single repo-level .vestigium/ (ARCHITECTURE.md
// §6).
func (a *app) newInitCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Create .vestigium/ with an example config",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return &output.CodedError{
					Code:    output.ExitEnvironment,
					Message: "cannot determine the working directory",
					Cause:   err.Error(),
				}
			}
			repo, err := git.Open(cmd.Context(), cwd)
			if err != nil {
				return err
			}
			root := repo.Root()
			if err := config.Init(root); err != nil {
				return err
			}
			a.printer.Result(fmt.Sprintf("Initialized %s", config.Dir(root)))
			return nil
		},
	}
}
