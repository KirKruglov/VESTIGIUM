// Package command builds the root vestigium command and routes subcommands.
//
// Subcommand implementations (debug, doctor, version, init) arrive in later
// phases; this package currently exposes only the root command skeleton.
package command

import "github.com/spf13/cobra"

// NewRootCommand constructs the root cobra command for the vestigium CLI.
func NewRootCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "vestigium",
		Short: "Local CLI engine that retains knowledge of a repository's behavior",
	}
}
