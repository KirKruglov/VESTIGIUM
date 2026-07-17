package collect

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/git"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
	"github.com/KirKruglov/vestigium/internal/provider"
)

// fakeCommandRunner is a test double for commandRunner. Set fn to program the
// outcome; the last argv and the call count are recorded for assertions.
type fakeCommandRunner struct {
	fn    func(argv []string) (cmdResult, error)
	argv  []string
	calls int
}

func (f *fakeCommandRunner) run(_ context.Context, argv []string) (cmdResult, error) {
	f.argv = argv
	f.calls++
	if f.fn != nil {
		return f.fn(argv)
	}
	return cmdResult{}, nil
}

// fakeCheap is a test double for CheapInvoker. It records the prompt and the call
// count and returns a programmed response or error.
type fakeCheap struct {
	fn     func(prompt string) (provider.Response, error)
	prompt string
	calls  int
}

func (f *fakeCheap) InvokeCheap(_ context.Context, prompt string) (provider.Response, error) {
	f.prompt = prompt
	f.calls++
	if f.fn != nil {
		return f.fn(prompt)
	}
	return provider.Response{}, nil
}

// fakeRepo is a test double for repoContext returning fixed git context.
type fakeRepo struct {
	commits    string
	diff       string
	blame      string
	blameFiles []string
}

func (r *fakeRepo) RecentCommits(_ context.Context, _ int) (string, error) { return r.commits, nil }
func (r *fakeRepo) Diff(_ context.Context) (string, error)                 { return r.diff, nil }
func (r *fakeRepo) Blame(_ context.Context, files []string) (string, error) {
	r.blameFiles = files
	return r.blame, nil
}

func codedCode(t *testing.T, err error) int {
	t.Helper()
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *output.CodedError, got %T (%v)", err, err)
	}
	return ce.Code
}

func TestCollectCommandBranch(t *testing.T) {
	cr := &fakeCommandRunner{fn: func(_ []string) (cmdResult, error) {
		return cmdResult{stdout: "ok output", stderr: "boom", exitCode: 2}, nil
	}}
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"affected_files":["a.go"],"error_class":"assertion"}`}, nil
	}}
	repo := &fakeRepo{commits: "commit abc", diff: "diff x", blame: "blame a.go"}

	fc, err := collectWith(context.Background(), repo, Source{Command: []string{"go", "test"}}, cheap, cr)
	if err != nil {
		t.Fatalf("collectWith: %v", err)
	}
	if fc.InputSource != model.InputSourceCommand {
		t.Fatalf("InputSource = %q, want command", fc.InputSource)
	}
	if fc.Stdout != "ok output" || fc.Stderr != "boom" || fc.ExitCode != 2 {
		t.Fatalf("captured = %+v, want stdout/stderr/exit populated", fc)
	}
	if len(fc.TestCommand) != 2 || fc.TestCommand[0] != "go" {
		t.Fatalf("TestCommand = %v, want [go test]", fc.TestCommand)
	}
	if fc.RecentCommits != "commit abc" || fc.Diff != "diff x" || fc.Blame != "blame a.go" {
		t.Fatalf("git context not wired: %+v", fc)
	}
	if len(fc.AffectedFiles) != 1 || fc.AffectedFiles[0] != "a.go" || fc.ErrorClass != "assertion" {
		t.Fatalf("extraction = %v / %q, want [a.go] / assertion", fc.AffectedFiles, fc.ErrorClass)
	}
	if len(repo.blameFiles) != 1 || repo.blameFiles[0] != "a.go" {
		t.Fatalf("blame called with %v, want the extracted files", repo.blameFiles)
	}
}

func TestCollectStdinBranch(t *testing.T) {
	cr := &fakeCommandRunner{}
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"affected_files":[],"error_class":"panic"}`}, nil
	}}
	repo := &fakeRepo{commits: "c", diff: "d"}

	fc, err := collectWith(context.Background(), repo, Source{Stdin: "traceback here"}, cheap, cr)
	if err != nil {
		t.Fatalf("collectWith: %v", err)
	}
	if fc.InputSource != model.InputSourceStdin {
		t.Fatalf("InputSource = %q, want stdin", fc.InputSource)
	}
	if fc.Stderr != "traceback here" {
		t.Fatalf("Stderr = %q, want the stdin content", fc.Stderr)
	}
	if fc.Stdout != "" || fc.ExitCode != 0 || fc.TestCommand != nil {
		t.Fatalf("stdin branch should leave stdout/exit/command unset: %+v", fc)
	}
	if cr.calls != 0 {
		t.Fatalf("stdin branch should not run a command, got %d calls", cr.calls)
	}
}

func TestCollectExtractionFencedJSON(t *testing.T) {
	cr := &fakeCommandRunner{fn: func(_ []string) (cmdResult, error) {
		return cmdResult{stderr: "FAIL", exitCode: 1}, nil
	}}
	fenced := "Sure, here it is:\n```json\n{\"affected_files\": [\"pkg/x.go\"], \"error_class\": \"timeout\"}\n```\nHope that helps."
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: fenced}, nil
	}}
	repo := &fakeRepo{}

	fc, err := collectWith(context.Background(), repo, Source{Command: []string{"x"}}, cheap, cr)
	if err != nil {
		t.Fatalf("collectWith: %v", err)
	}
	if len(fc.AffectedFiles) != 1 || fc.AffectedFiles[0] != "pkg/x.go" || fc.ErrorClass != "timeout" {
		t.Fatalf("fenced JSON not parsed: %v / %q", fc.AffectedFiles, fc.ErrorClass)
	}
}

func TestCollectDegradesOnCheapError(t *testing.T) {
	cr := &fakeCommandRunner{fn: func(_ []string) (cmdResult, error) {
		return cmdResult{stderr: "some failure", exitCode: 1}, nil
	}}
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{}, errors.New("vendor unavailable")
	}}
	repo := &fakeRepo{commits: "c", diff: "d"}

	fc, err := collectWith(context.Background(), repo, Source{Command: []string{"x"}}, cheap, cr)
	if err != nil {
		t.Fatalf("a failing cheap call must not fail collection: %v", err)
	}
	if fc.AffectedFiles != nil || fc.ErrorClass != "" {
		t.Fatalf("degradation should leave extraction empty, got %v / %q", fc.AffectedFiles, fc.ErrorClass)
	}
	// Deterministic context is still collected.
	if fc.ExitCode != 1 || fc.RecentCommits == "" || fc.Diff == "" {
		t.Fatalf("deterministic context should survive degradation: %+v", fc)
	}
}

func TestCollectEmptyOutputSkipsModel(t *testing.T) {
	cr := &fakeCommandRunner{fn: func(_ []string) (cmdResult, error) {
		return cmdResult{stdout: "", stderr: "", exitCode: 1}, nil
	}}
	cheap := &fakeCheap{}
	repo := &fakeRepo{commits: "c"}

	fc, err := collectWith(context.Background(), repo, Source{Command: []string{"x"}}, cheap, cr)
	if err != nil {
		t.Fatalf("collectWith: %v", err)
	}
	if cheap.calls != 0 {
		t.Fatalf("empty output must not call the model, got %d calls", cheap.calls)
	}
	if fc.AffectedFiles != nil || fc.ErrorClass != "" {
		t.Fatalf("empty output should leave extraction empty, got %v / %q", fc.AffectedFiles, fc.ErrorClass)
	}
}

func TestCollectCommandStartFailure(t *testing.T) {
	cr := &fakeCommandRunner{fn: func(_ []string) (cmdResult, error) {
		return cmdResult{}, errors.New(`exec: "nope": executable file not found in $PATH`)
	}}
	cheap := &fakeCheap{}
	repo := &fakeRepo{}

	_, err := collectWith(context.Background(), repo, Source{Command: []string{"nope"}}, cheap, cr)
	if err == nil {
		t.Fatal("expected an error when the command cannot start")
	}
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d (ExitEnvironment)", code, output.ExitEnvironment)
	}
	if cheap.calls != 0 {
		t.Fatalf("a start failure should short-circuit before extraction, got %d calls", cheap.calls)
	}
}

// TestCollectLanguageAgnostic feeds two very different outputs — one shaped like
// go test, one like pytest — through the same extraction path. Both are handled by
// one prompt with no language branch.
func TestCollectLanguageAgnostic(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		reply  string
		files  []string
		class  string
	}{
		{
			name:   "go-test-like",
			stderr: "--- FAIL: TestFoo (0.00s)\n    foo_test.go:12: expected 1, got 2\nFAIL\texample/pkg\t0.1s",
			reply:  `{"affected_files":["foo_test.go"],"error_class":"assertion failure"}`,
			files:  []string{"foo_test.go"},
			class:  "assertion failure",
		},
		{
			name:   "pytest-like",
			stderr: "E   AssertionError: assert 1 == 2\ntests/test_bar.py:8: AssertionError\n1 failed in 0.03s",
			reply:  `{"affected_files":["tests/test_bar.py"],"error_class":"assertion failure"}`,
			files:  []string{"tests/test_bar.py"},
			class:  "assertion failure",
		},
	}
	var prompts []string
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cr := &fakeCommandRunner{fn: func(_ []string) (cmdResult, error) {
				return cmdResult{stderr: tc.stderr, exitCode: 1}, nil
			}}
			cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
				return provider.Response{Text: tc.reply}, nil
			}}
			fc, err := collectWith(context.Background(), &fakeRepo{}, Source{Command: []string{"x"}}, cheap, cr)
			if err != nil {
				t.Fatalf("collectWith: %v", err)
			}
			if strings.Join(fc.AffectedFiles, ",") != strings.Join(tc.files, ",") || fc.ErrorClass != tc.class {
				t.Fatalf("extraction = %v / %q, want %v / %q", fc.AffectedFiles, fc.ErrorClass, tc.files, tc.class)
			}
			prompts = append(prompts, cheap.prompt)
		})
	}
	// The prompt structure is identical apart from the captured output: the two
	// prompts share the instruction prefix and differ only after it.
	if len(prompts) == 2 {
		pre0 := prompts[0][:strings.Index(prompts[0], "--- captured stdout ---")]
		pre1 := prompts[1][:strings.Index(prompts[1], "--- captured stdout ---")]
		if pre0 != pre1 {
			t.Fatalf("extraction prompt differs by language; it must be language-agnostic")
		}
	}
}

// TestCollectIntegration exercises Collect against a real git repository and a
// really failing command. It is skipped when git is unavailable.
func TestCollectIntegration(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
	ctx := context.Background()
	dir := t.TempDir()

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	tracked := filepath.Join(dir, "tracked.txt")
	if err := os.WriteFile(tracked, []byte("original\n"), 0o644); err != nil {
		t.Fatalf("write tracked file: %v", err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "initial")
	// Uncommitted change so the working-tree diff is non-empty.
	if err := os.WriteFile(tracked, []byte("original\nchanged\n"), 0o644); err != nil {
		t.Fatalf("modify tracked file: %v", err)
	}

	// A really failing command: a shell script printing to stderr and exiting 1.
	script := filepath.Join(dir, "fail.sh")
	if err := os.WriteFile(script, []byte("echo boom 1>&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	repo, err := git.Open(ctx, dir)
	if err != nil {
		t.Fatalf("git.Open: %v", err)
	}

	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"affected_files":["tracked.txt"],"error_class":"script failure"}`}, nil
	}}

	fc, err := Collect(ctx, repo, Source{Command: []string{"sh", script}}, cheap)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if fc.ExitCode == 0 {
		t.Fatalf("expected a non-zero exit code, got %d", fc.ExitCode)
	}
	if !strings.Contains(fc.Stderr, "boom") {
		t.Fatalf("Stderr = %q, want it to contain boom", fc.Stderr)
	}
	if fc.RecentCommits == "" {
		t.Fatalf("RecentCommits should be non-empty after a commit")
	}
	if fc.Diff == "" {
		t.Fatalf("Diff should be non-empty with an uncommitted change")
	}
	if len(fc.AffectedFiles) != 1 || fc.AffectedFiles[0] != "tracked.txt" || fc.ErrorClass != "script failure" {
		t.Fatalf("extraction = %v / %q", fc.AffectedFiles, fc.ErrorClass)
	}
	if fc.Blame == "" {
		t.Fatalf("Blame should be non-empty for a tracked, affected file")
	}
}

// *provider.Layer must satisfy CheapInvoker so the production wiring compiles.
// This assertion fails the build if the two ever drift apart.
var _ CheapInvoker = (*provider.Layer)(nil)
