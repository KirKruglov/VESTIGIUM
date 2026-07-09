package command

import "testing"

func TestNewRootCommandUse(t *testing.T) {
	cmd := NewRootCommand()
	if cmd.Use != "vestigium" {
		t.Fatalf("root command Use = %q, want %q", cmd.Use, "vestigium")
	}
}
