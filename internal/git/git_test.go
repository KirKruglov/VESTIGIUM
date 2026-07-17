package git

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/output"
)

// fakeRunner is a test double for runner. Set fn to program each call's outcome
// keyed by args; the calls are recorded for assertions.
type fakeRunner struct {
	fn    func(dir string, args []string) (runResult, error)
	calls [][]string
	dirs  []string
}

func (f *fakeRunner) run(_ context.Context, dir string, args ...string) (runResult, error) {
	f.calls = append(f.calls, args)
	f.dirs = append(f.dirs, dir)
	if f.fn != nil {
		return f.fn(dir, args)
	}
	return runResult{}, nil
}

func codedCode(t *testing.T, err error) int {
	t.Helper()
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *output.CodedError, got %T (%v)", err, err)
	}
	return ce.Code
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func TestOpenDetectsRoot(t *testing.T) {
	r := &fakeRunner{fn: func(_ string, _ []string) (runResult, error) {
		return runResult{stdout: "/home/user/project\n"}, nil
	}}
	repo, err := openWith(context.Background(), "/home/user/project/sub", r)
	if err != nil {
		t.Fatalf("openWith: %v", err)
	}
	if repo.Root() != "/home/user/project" {
		t.Fatalf("Root() = %q, want /home/user/project", repo.Root())
	}
	if got := firstArg(r.calls[0]); got != "rev-parse" {
		t.Fatalf("first git call = %q, want rev-parse", got)
	}
	if r.dirs[0] != "/home/user/project/sub" {
		t.Fatalf("root detection ran in %q, want the input dir", r.dirs[0])
	}
}

func TestOpenOutsideRepo(t *testing.T) {
	r := &fakeRunner{fn: func(_ string, _ []string) (runResult, error) {
		return runResult{stderr: "fatal: not a git repository", exitCode: 128}, nil
	}}
	_, err := openWith(context.Background(), "/tmp/plain", r)
	if err == nil {
		t.Fatal("expected an error outside a git repository")
	}
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d", code, output.ExitEnvironment)
	}
}

func TestOpenGitMissing(t *testing.T) {
	r := &fakeRunner{fn: func(_ string, _ []string) (runResult, error) {
		return runResult{}, errors.New("exec: \"git\": executable file not found in $PATH")
	}}
	_, err := openWith(context.Background(), "/tmp/x", r)
	if err == nil {
		t.Fatal("expected an error when git is missing")
	}
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d", code, output.ExitEnvironment)
	}
}

// repoWith builds a Repo whose queries all run against a programmed runner.
func repoWith(fn func(dir string, args []string) (runResult, error)) (*Repo, *fakeRunner) {
	r := &fakeRunner{fn: fn}
	return &Repo{root: "/repo", r: r}, r
}

func TestRecentCommits(t *testing.T) {
	repo, r := repoWith(func(_ string, _ []string) (runResult, error) {
		return runResult{stdout: "commit abc\n"}, nil
	})
	out, err := repo.RecentCommits(context.Background(), 5)
	if err != nil {
		t.Fatalf("RecentCommits: %v", err)
	}
	if !strings.Contains(out, "commit abc") {
		t.Fatalf("RecentCommits output = %q", out)
	}
	args := r.calls[0]
	if firstArg(args) != "log" || !contains(args, "5") {
		t.Fatalf("git log args = %v, want log -n 5", args)
	}
	if r.dirs[0] != "/repo" {
		t.Fatalf("log ran in %q, want /repo", r.dirs[0])
	}
}

func TestRecentCommitsEmptyRepo(t *testing.T) {
	repo, _ := repoWith(func(_ string, _ []string) (runResult, error) {
		return runResult{stderr: "fatal: your current branch does not have any commits yet", exitCode: 128}, nil
	})
	out, err := repo.RecentCommits(context.Background(), 5)
	if err != nil {
		t.Fatalf("RecentCommits on empty repo should not error: %v", err)
	}
	if out != "" {
		t.Fatalf("RecentCommits on empty repo = %q, want empty", out)
	}
}

func TestRecentCommitsRealFailureSurfaces(t *testing.T) {
	repo, _ := repoWith(func(_ string, _ []string) (runResult, error) {
		return runResult{stderr: "fatal: bad object HEAD", exitCode: 128}, nil
	})
	_, err := repo.RecentCommits(context.Background(), 5)
	if err == nil {
		t.Fatal("a real git failure must surface, not read as empty history")
	}
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d", code, output.ExitEnvironment)
	}
}

func TestDiffFreshRepoNoHead(t *testing.T) {
	repo, _ := repoWith(func(_ string, _ []string) (runResult, error) {
		return runResult{stderr: "fatal: ambiguous argument 'HEAD': unknown revision", exitCode: 128}, nil
	})
	out, err := repo.Diff(context.Background())
	if err != nil {
		t.Fatalf("Diff on a fresh repo without HEAD should not error: %v", err)
	}
	if out != "" {
		t.Fatalf("Diff without HEAD = %q, want empty", out)
	}
}

func TestDiffRealFailureSurfaces(t *testing.T) {
	repo, _ := repoWith(func(_ string, _ []string) (runResult, error) {
		return runResult{stderr: "fatal: unable to read tree object", exitCode: 128}, nil
	})
	_, err := repo.Diff(context.Background())
	if err == nil {
		t.Fatal("a real git diff failure must surface, not read as empty")
	}
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d", code, output.ExitEnvironment)
	}
}

func TestDiff(t *testing.T) {
	repo, r := repoWith(func(_ string, args []string) (runResult, error) {
		if firstArg(args) == "diff" && contains(args, "HEAD") {
			return runResult{stdout: "diff --git a b\n"}, nil
		}
		return runResult{}, nil // ls-files: no untracked files
	})
	out, err := repo.Diff(context.Background())
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(out, "diff --git") {
		t.Fatalf("Diff output = %q", out)
	}
	args := r.calls[0]
	if firstArg(args) != "diff" || !contains(args, "HEAD") {
		t.Fatalf("git diff args = %v, want diff HEAD", args)
	}
}

func TestDiffIncludesUntracked(t *testing.T) {
	repo, _ := repoWith(func(_ string, args []string) (runResult, error) {
		switch {
		case firstArg(args) == "diff" && contains(args, "HEAD"):
			return runResult{stdout: "tracked-change\n"}, nil
		case firstArg(args) == "ls-files":
			return runResult{stdout: "new.go\x00"}, nil
		case firstArg(args) == "diff" && contains(args, "--no-index"):
			// Real git exits non-zero here with the diff on stdout.
			return runResult{stdout: "+content of " + args[len(args)-1] + "\n", exitCode: 1}, nil
		}
		return runResult{}, nil
	})
	out, err := repo.Diff(context.Background())
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(out, "tracked-change") {
		t.Fatalf("Diff dropped the tracked change: %q", out)
	}
	if !strings.Contains(out, "new.go") {
		t.Fatalf("Diff must include the untracked file, got %q", out)
	}
}

func TestBlameSkipsUnblameableFiles(t *testing.T) {
	repo, r := repoWith(func(_ string, args []string) (runResult, error) {
		file := args[len(args)-1]
		if file == "good.go" {
			return runResult{stdout: "abc123 (author) line\n"}, nil
		}
		return runResult{stderr: "fatal: no such path", exitCode: 128}, nil
	})
	out, err := repo.Blame(context.Background(), []string{"good.go", "missing.go"})
	if err != nil {
		t.Fatalf("Blame: %v", err)
	}
	if !strings.Contains(out, "# good.go") || !strings.Contains(out, "author") {
		t.Fatalf("Blame should include good.go, got %q", out)
	}
	if strings.Contains(out, "missing.go") {
		t.Fatalf("Blame should skip missing.go, got %q", out)
	}
	if len(r.calls) != 2 {
		t.Fatalf("expected 2 blame calls, got %d", len(r.calls))
	}
}

func TestBlameNormalizesPathLocator(t *testing.T) {
	var blamed string
	repo, _ := repoWith(func(_ string, args []string) (runResult, error) {
		blamed = args[len(args)-1]
		return runResult{stdout: "abc123 (author) line\n"}, nil
	})
	out, err := repo.Blame(context.Background(), []string{"pkg/foo.go:42:10"})
	if err != nil {
		t.Fatalf("Blame: %v", err)
	}
	if blamed != "pkg/foo.go" {
		t.Fatalf("git blame ran on %q, want the locator stripped to pkg/foo.go", blamed)
	}
	if !strings.Contains(out, "# pkg/foo.go") {
		t.Fatalf("Blame header = %q, want normalized path", out)
	}
}

func TestBlamePath(t *testing.T) {
	cases := map[string]string{
		"foo.go":         "foo.go",
		"foo.go:42":      "foo.go",
		"foo.go:42:10":   "foo.go",
		"a/b/c.go:1":     "a/b/c.go",
		"C:foo":          "C:foo", // non-numeric suffix left intact
		"foo.go:notline": "foo.go:notline",
	}
	for in, want := range cases {
		if got := blamePath(in); got != want {
			t.Errorf("blamePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBlameEmptyList(t *testing.T) {
	repo, r := repoWith(func(_ string, _ []string) (runResult, error) {
		return runResult{}, nil
	})
	out, err := repo.Blame(context.Background(), nil)
	if err != nil {
		t.Fatalf("Blame: %v", err)
	}
	if out != "" {
		t.Fatalf("Blame of empty list = %q, want empty", out)
	}
	if len(r.calls) != 0 {
		t.Fatalf("Blame of empty list should not call git, got %d calls", len(r.calls))
	}
}

func contains(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
