package command

import (
	"errors"
	"io"
	"testing"

	"github.com/spf13/cobra"

	"github.com/KirKruglov/vestigium/internal/output"
)

func TestNewRootCommandUse(t *testing.T) {
	cmd := NewRootCommand("test")
	if cmd.Use != "vestigium" {
		t.Fatalf("root command Use = %q, want %q", cmd.Use, "vestigium")
	}
}

// runExit builds an app, wires a subcommand whose RunE returns runErr, runs the
// tree with the given args (silencing output), and returns the mapped exit code.
// A nil runErr registers no such subcommand, so parse-layer failures (unknown
// command or flag) can be exercised too.
func runExit(t *testing.T, args []string, runErr error) int {
	t.Helper()

	a := &app{version: "test"}
	root := a.newRootCommand()
	if runErr != nil {
		root.AddCommand(&cobra.Command{
			Use:  "boom",
			RunE: func(*cobra.Command, []string) error { return runErr },
		})
	}
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	return a.exit(root.Execute())
}

func TestExitUnknownCommand(t *testing.T) {
	if got := runExit(t, []string{"no-such-command"}, nil); got != output.ExitUsage {
		t.Fatalf("unknown command exit = %d, want %d", got, output.ExitUsage)
	}
}

func TestExitUnknownFlag(t *testing.T) {
	if got := runExit(t, []string{"--no-such-flag"}, nil); got != output.ExitUsage {
		t.Fatalf("unknown flag exit = %d, want %d", got, output.ExitUsage)
	}
}

func TestExitRunEInternalError(t *testing.T) {
	got := runExit(t, []string{"boom"}, errors.New("unexpected failure"))
	if got != output.ExitInternal {
		t.Fatalf("RunE plain-error exit = %d, want %d", got, output.ExitInternal)
	}
}

func TestExitRunECodedError(t *testing.T) {
	coded := &output.CodedError{Code: output.ExitUsage, Message: "bad input"}
	if got := runExit(t, []string{"boom"}, coded); got != output.ExitUsage {
		t.Fatalf("RunE coded-error exit = %d, want %d", got, output.ExitUsage)
	}
}

func TestExitSuccess(t *testing.T) {
	a := &app{version: "test"}
	if got := a.exit(nil); got != output.ExitSuccess {
		t.Fatalf("nil-error exit = %d, want %d", got, output.ExitSuccess)
	}
}
