package command

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/output"
)

// TestResolveSourceCommand: a command after `--` is the source; stdin is ignored,
// even a pipe — the command takes priority.
func TestResolveSourceCommand(t *testing.T) {
	cmd := (&app{}).newDebugCommand()
	if err := cmd.Flags().Parse([]string{"--", "pytest", "-q"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	src, testCmd, err := resolveSource(cmd, cmd.Flags().Args())
	if err != nil {
		t.Fatalf("resolveSource: %v", err)
	}
	if len(src.Command) != 2 || src.Command[0] != "pytest" || src.Command[1] != "-q" {
		t.Errorf("src.Command = %v, want [pytest -q]", src.Command)
	}
	if src.Stdin != "" {
		t.Errorf("src.Stdin = %q, want empty (command wins)", src.Stdin)
	}
	if len(testCmd) != 2 {
		t.Errorf("testCmd = %v, want the command argv", testCmd)
	}
}

// TestResolveSourceEmptyStdinRejected: an empty pipe is not a stacktrace, so it is
// refused with a usage error rather than launching a paid loop.
func TestResolveSourceEmptyStdinRejected(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close() // no data → empty stdin
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old }()

	cmd := (&app{}).newDebugCommand()
	if err := cmd.Flags().Parse(nil); err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, _, err = resolveSource(cmd, cmd.Flags().Args())
	var coded *output.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("err = %v, want a CodedError for empty stdin", err)
	}
	if coded.Code != output.ExitUsage {
		t.Errorf("exit code = %d, want %d (usage)", coded.Code, output.ExitUsage)
	}
}

// TestDebugNegativeBudgetIsUsageError: a negative --budget is a usage error (exit
// 2) and never reaches the provider layer.
func TestDebugNegativeBudgetIsUsageError(t *testing.T) {
	dir := t.TempDir()
	gitInit(t, dir)
	// Create .vestigium/ so the doctor autolaunch is skipped (firstDebug=false); the
	// test targets the budget usage error, not the environment probe.
	if err := os.MkdirAll(filepath.Join(dir, ".vestigium"), 0o755); err != nil {
		t.Fatal(err)
	}

	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(old) }()

	a := &app{version: "test"}
	root := a.newRootCommand()
	root.SetArgs([]string{"debug", "--budget", "-2", "--", "echo", "hi"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	err = root.Execute()
	var coded *output.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("err = %v, want a CodedError", err)
	}
	if coded.Code != output.ExitUsage {
		t.Fatalf("exit code = %d, want %d (usage)", coded.Code, output.ExitUsage)
	}
}

// TestDebugOutsideGitRendersDoctorReport: outside a git repository the first-debug
// autolaunch runs the full doctor report (with the `git init` instruction) and
// exits 3, instead of a bare "not a git repository" from git.Open.
func TestDebugOutsideGitRendersDoctorReport(t *testing.T) {
	dir := t.TempDir() // deliberately not a git repository

	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(old) }()

	a := &app{version: "test"}
	root := a.newRootCommand()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs([]string{"debug", "--", "echo", "hi"})

	err = root.Execute()
	var coded *output.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("err = %v, want a CodedError", err)
	}
	if coded.Code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d (environment)", coded.Code, output.ExitEnvironment)
	}
	if !strings.Contains(out.String(), "git init") {
		t.Errorf("doctor report not rendered outside git; stdout = %q", out.String())
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
}
