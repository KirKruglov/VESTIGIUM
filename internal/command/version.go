package command

import "github.com/spf13/cobra"

// newVersionCommand prints the build version to stdout and exits 0.
func (a *app) newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the build version",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			a.printer.Result(a.version)
			return nil
		},
	}
}
