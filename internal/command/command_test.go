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

	"github.com/spf13/cobra"

	"github.com/KirKruglov/vestigium/internal/output"
)

func newTestRoot(version string, out, errw io.Writer, args ...string) *cobra.Command {
	root := NewRootCommand(version)
	root.SetOut(out)
	root.SetErr(errw)
	root.SetArgs(args)
	return root
}

// initGitRepo initialises a real git repository in dir and returns its root with
// symlinks resolved, matching what `git rev-parse --show-toplevel` reports (on
// macOS t.TempDir() lives under a symlinked /var). The test is skipped when no
// git binary is available.
func initGitRepo(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, out)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolving repo root: %v", err)
	}
	return root
}

func TestVersionCommand(t *testing.T) {
	var out, errb bytes.Buffer
	root := newTestRoot("1.2.3", &out, &errb, "version")
	if err := root.Execute(); err != nil {
		t.Fatalf("version returned error: %v", err)
	}
	if !strings.Contains(out.String(), "1.2.3") {
		t.Fatalf("stdout = %q, want it to contain version", out.String())
	}
}

func TestVersionFlagMatchesSubcommand(t *testing.T) {
	var subOut, subErr bytes.Buffer
	if err := newTestRoot("1.2.3", &subOut, &subErr, "version").Execute(); err != nil {
		t.Fatalf("version subcommand returned error: %v", err)
	}

	var flagOut, flagErr bytes.Buffer
	if err := newTestRoot("1.2.3", &flagOut, &flagErr, "--version").Execute(); err != nil {
		t.Fatalf("--version returned error: %v", err)
	}

	if flagOut.String() != subOut.String() {
		t.Fatalf("--version = %q, want parity with `version` = %q",
			flagOut.String(), subOut.String())
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	var out, errb bytes.Buffer
	root := newTestRoot("t", &out, &errb, "nonsense")
	err := root.Execute()
	if err == nil {
		t.Fatal("unknown command should return an error")
	}
	// A parse-layer error is not a CodedError; Execute maps it to ExitUsage.
	var coded *output.CodedError
	if errors.As(err, &coded) {
		t.Fatalf("unknown command should not surface as CodedError, got %v", err)
	}
}

func TestVerboseQuietConflictIsUsageError(t *testing.T) {
	var out, errb bytes.Buffer
	root := newTestRoot("t", &out, &errb, "--verbose", "--quiet", "version")
	err := root.Execute()
	var coded *output.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("expected CodedError, got %v", err)
	}
	if coded.Code != output.ExitUsage {
		t.Fatalf("code = %d, want %d", coded.Code, output.ExitUsage)
	}
}

func TestInvalidOutputFormatIsUsageError(t *testing.T) {
	var out, errb bytes.Buffer
	root := newTestRoot("t", &out, &errb, "--output-format", "xml", "version")
	err := root.Execute()
	var coded *output.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("expected CodedError, got %v", err)
	}
	if coded.Code != output.ExitUsage {
		t.Fatalf("code = %d, want %d", coded.Code, output.ExitUsage)
	}
}

func TestResolvePrinterHonorsJSONFormat(t *testing.T) {
	a := &app{format: "json"}
	var out, errb bytes.Buffer
	p := a.resolvePrinter(&out, &errb)
	p.Error(&output.CodedError{Code: output.ExitUsage, Message: "boom"})
	if !strings.Contains(errb.String(), `"error"`) || !strings.Contains(errb.String(), `"boom"`) {
		t.Fatalf("expected JSON error on stderr, got %q", errb.String())
	}
}

// TestDoctorRegisteredAndParsesJSONFlag: the `doctor` subcommand is wired and
// accepts --output-format json without a parse-layer error. The exit code
// depends on whether claude/codex are installed, so this asserts only that any
// error is an environment failure (exit 3), never a usage error — keeping the
// test independent of the host environment (doctor behavior is covered in its
// own package).
func TestDoctorRegisteredAndParsesJSONFlag(t *testing.T) {
	var out, errb bytes.Buffer
	root := newTestRoot("t", &out, &errb, "--output-format", "json", "doctor")
	err := root.Execute()
	if err == nil {
		return // environment is clean → exit 0
	}
	var coded *output.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("doctor returned a non-coded error: %v", err)
	}
	if coded.Code != output.ExitEnvironment {
		t.Fatalf("doctor exit code = %d, want %d (environment)", coded.Code, output.ExitEnvironment)
	}
}

func TestInitCreatesWorkspace(t *testing.T) {
	root := initGitRepo(t, t.TempDir())
	t.Chdir(root)

	var out, errb bytes.Buffer
	cmd := newTestRoot("t", &out, &errb, "init")
	if err := cmd.Execute(); err != nil {
		t.Fatalf("init returned error: %v", err)
	}

	for _, p := range []string{
		filepath.Join(root, ".vestigium"),
		filepath.Join(root, ".vestigium", "journal"),
		filepath.Join(root, ".vestigium", "config.yaml"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s to exist: %v", p, err)
		}
	}
}

// TestInitFromSubdirUsesRepoRoot: running init from a subdirectory must place
// .vestigium/ at the repository root, not in the cwd.
func TestInitFromSubdirUsesRepoRoot(t *testing.T) {
	root := initGitRepo(t, t.TempDir())
	subdir := filepath.Join(root, "pkg", "inner")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatalf("creating subdir: %v", err)
	}
	t.Chdir(subdir)

	var out, errb bytes.Buffer
	cmd := newTestRoot("t", &out, &errb, "init")
	if err := cmd.Execute(); err != nil {
		t.Fatalf("init returned error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(root, ".vestigium", "config.yaml")); err != nil {
		t.Fatalf("expected .vestigium/ at repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(subdir, ".vestigium")); !os.IsNotExist(err) {
		t.Fatalf(".vestigium should not exist in the subdir, stat err = %v", err)
	}
}

func TestInitOutsideGitRepoIsEnvironmentError(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
	t.Chdir(t.TempDir())

	var out, errb bytes.Buffer
	cmd := newTestRoot("t", &out, &errb, "init")
	err := cmd.Execute()
	var coded *output.CodedError
	if !errors.As(err, &coded) {
		t.Fatalf("expected CodedError, got %v", err)
	}
	if coded.Code != output.ExitEnvironment {
		t.Fatalf("code = %d, want %d", coded.Code, output.ExitEnvironment)
	}
}

func TestVersionDoesNotCreateWorkspace(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	var out, errb bytes.Buffer
	root := newTestRoot("t", &out, &errb, "version")
	if err := root.Execute(); err != nil {
		t.Fatalf("version returned error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".vestigium")); !os.IsNotExist(err) {
		t.Fatalf(".vestigium should not exist after version, stat err = %v", err)
	}
}
