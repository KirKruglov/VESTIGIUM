package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/KirKruglov/vestigium/internal/output"
)

func writeConfig(t *testing.T, repoRoot, content string) {
	t.Helper()
	if err := os.MkdirAll(Dir(repoRoot), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(ConfigPath(repoRoot), []byte(content), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func codedCode(t *testing.T, err error) int {
	t.Helper()
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *output.CodedError, got %T: %v", err, err)
	}
	return ce.Code
}

func TestDefault(t *testing.T) {
	got := Default()
	want := Config{
		Models:  Models{A: "claude", B: "codex"},
		Budget:  5,
		Journal: Journal{Track: true},
	}
	if got != want {
		t.Fatalf("Default() = %+v, want %+v", got, want)
	}
}

func TestLoadNoFile(t *testing.T) {
	got, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load without file: unexpected error %v", err)
	}
	if got != Default() {
		t.Fatalf("Load without file = %+v, want Default() %+v", got, Default())
	}
}

func TestLoadEmptyFile(t *testing.T) {
	// An empty or blank (spaces/newlines) config file sets no overrides and must
	// resolve to the defaults, not a code-2 "invalid config file". A tab is
	// intentionally excluded: tabs are illegal YAML indentation and stay an error.
	for _, content := range []string{"", "\n\n", "   \n   \n"} {
		repo := t.TempDir()
		writeConfig(t, repo, content)
		got, err := Load(repo)
		if err != nil {
			t.Fatalf("Load empty config %q: unexpected error %v", content, err)
		}
		if got != Default() {
			t.Fatalf("Load empty config = %+v, want Default()", got)
		}
	}
}

func TestLoadFullConfig(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "models:\n  a: codex\n  b: claude\nbudget: 12\njournal:\n  track: false\n")

	got, err := Load(repo)
	if err != nil {
		t.Fatalf("Load full config: unexpected error %v", err)
	}
	want := Config{
		Models:  Models{A: "codex", B: "claude"},
		Budget:  12,
		Journal: Journal{Track: false},
	}
	if got != want {
		t.Fatalf("Load full = %+v, want %+v", got, want)
	}
}

func TestLoadPartialConfig(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "budget: 9\n")

	got, err := Load(repo)
	if err != nil {
		t.Fatalf("Load partial config: unexpected error %v", err)
	}
	want := Default()
	want.Budget = 9
	if got != want {
		t.Fatalf("Load partial = %+v, want %+v", got, want)
	}
}

func TestLoadJournalTrackOverride(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "journal:\n  track: false\n")

	got, err := Load(repo)
	if err != nil {
		t.Fatalf("Load journal override: unexpected error %v", err)
	}
	if got.Journal.Track {
		t.Fatalf("journal.track = true, want false override")
	}
	if got.Models != Default().Models || got.Budget != Default().Budget {
		t.Fatalf("non-journal fields changed: %+v", got)
	}
}

func TestLoadBrokenYAML(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "budget: [unterminated\n")

	_, err := Load(repo)
	if code := codedCode(t, err); code != output.ExitUsage {
		t.Fatalf("broken YAML code = %d, want %d", code, output.ExitUsage)
	}
}

func TestLoadUnknownKey(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "nonsense: 1\n")

	_, err := Load(repo)
	if code := codedCode(t, err); code != output.ExitUsage {
		t.Fatalf("unknown key code = %d, want %d", code, output.ExitUsage)
	}
}

func TestLoadUnsupportedVendor(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "models:\n  a: gpt\n")

	_, err := Load(repo)
	if code := codedCode(t, err); code != output.ExitUsage {
		t.Fatalf("unsupported vendor code = %d, want %d", code, output.ExitUsage)
	}
}

func TestLoadNegativeBudget(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "budget: -1\n")

	_, err := Load(repo)
	if code := codedCode(t, err); code != output.ExitUsage {
		t.Fatalf("negative budget code = %d, want %d", code, output.ExitUsage)
	}
}

func TestLoadZeroBudget(t *testing.T) {
	repo := t.TempDir()
	writeConfig(t, repo, "budget: 0\n")

	got, err := Load(repo)
	if err != nil {
		t.Fatalf("Load zero budget: unexpected error %v", err)
	}
	if got.Budget != 0 {
		t.Fatalf("budget = %d, want 0", got.Budget)
	}
}

func TestLoadUnreadableFile(t *testing.T) {
	repo := t.TempDir()
	// Create a directory where the config file is expected so os.ReadFile fails
	// with a non-NotExist error, mapping to the environment exit code.
	if err := os.MkdirAll(ConfigPath(repo), 0o755); err != nil {
		t.Fatalf("mkdir config-as-dir: %v", err)
	}

	_, err := Load(repo)
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("unreadable file code = %d, want %d", code, output.ExitEnvironment)
	}
}

func TestInit(t *testing.T) {
	repo := t.TempDir()

	if err := Init(repo); err != nil {
		t.Fatalf("Init: unexpected error %v", err)
	}
	if fi, err := os.Stat(Dir(repo)); err != nil || !fi.IsDir() {
		t.Fatalf(".vestigium dir not created: %v", err)
	}
	if fi, err := os.Stat(JournalDir(repo)); err != nil || !fi.IsDir() {
		t.Fatalf("journal dir not created: %v", err)
	}
	data, err := os.ReadFile(ConfigPath(repo))
	if err != nil {
		t.Fatalf("config.yaml not created: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("config.yaml is empty")
	}

	// Second Init must not error and must not overwrite an existing config.
	custom := []byte("budget: 42\n")
	if err := os.WriteFile(ConfigPath(repo), custom, 0o644); err != nil {
		t.Fatalf("overwrite config for idempotency check: %v", err)
	}
	if err := Init(repo); err != nil {
		t.Fatalf("second Init: unexpected error %v", err)
	}
	got, err := os.ReadFile(ConfigPath(repo))
	if err != nil {
		t.Fatalf("read config after second Init: %v", err)
	}
	if string(got) != string(custom) {
		t.Fatalf("second Init overwrote existing config: %q", string(got))
	}
}

func TestEnsureWorkspace(t *testing.T) {
	repo := t.TempDir()

	if err := EnsureWorkspace(repo); err != nil {
		t.Fatalf("EnsureWorkspace: unexpected error %v", err)
	}
	if fi, err := os.Stat(JournalDir(repo)); err != nil || !fi.IsDir() {
		t.Fatalf("journal dir not created: %v", err)
	}
	// Idempotent: a second call succeeds and writes no config file.
	if err := EnsureWorkspace(repo); err != nil {
		t.Fatalf("second EnsureWorkspace: unexpected error %v", err)
	}
	if _, err := os.Stat(ConfigPath(repo)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("EnsureWorkspace must not create config.yaml, stat err = %v", err)
	}
}

func TestPaths(t *testing.T) {
	repo := "/repo"
	if got, want := Dir(repo), filepath.Join(repo, ".vestigium"); got != want {
		t.Fatalf("Dir = %q, want %q", got, want)
	}
	if got, want := JournalDir(repo), filepath.Join(repo, ".vestigium", "journal"); got != want {
		t.Fatalf("JournalDir = %q, want %q", got, want)
	}
	if got, want := ConfigPath(repo), filepath.Join(repo, ".vestigium", "config.yaml"); got != want {
		t.Fatalf("ConfigPath = %q, want %q", got, want)
	}
}
