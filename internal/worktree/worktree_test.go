package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
)

// fakeGit is a test double for gitRunner. Set fn to program each call's outcome
// keyed by args; the calls and directories are recorded for assertions.
type fakeGit struct {
	fn    func(dir string, args []string) (runResult, error)
	calls [][]string
	dirs  []string
}

func (f *fakeGit) run(_ context.Context, dir string, args ...string) (runResult, error) {
	f.calls = append(f.calls, args)
	f.dirs = append(f.dirs, dir)
	if f.fn != nil {
		return f.fn(dir, args)
	}
	return runResult{}, nil
}

// fakeTest is a test double for testRunner. codes gives the exit code per call in
// order; err (when set) fails the run as an un-launchable command from call index
// errAfter onward (0 = every call), so a bisect test can pass the good-boundary
// run and only then fail inside the loop.
type fakeTest struct {
	codes    []int
	err      error
	errAfter int
	calls    int
	dirs     []string
}

func (f *fakeTest) run(_ context.Context, dir string, _ []string) (int, error) {
	idx := f.calls
	f.calls++
	f.dirs = append(f.dirs, dir)
	if f.err != nil && idx >= f.errAfter {
		return 0, f.err
	}
	if idx < len(f.codes) {
		return f.codes[idx], nil
	}
	return 0, nil
}

func codedCode(t *testing.T, err error) int {
	t.Helper()
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *output.CodedError, got %T (%v)", err, err)
	}
	return ce.Code
}

// hasCall reports whether any recorded git call starts with the given args.
func hasCall(calls [][]string, want ...string) bool {
	for _, c := range calls {
		if len(c) < len(want) {
			continue
		}
		match := true
		for i := range want {
			if c[i] != want[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// worktreePath returns the path passed to "git worktree add --detach <path>".
func worktreePath(t *testing.T, calls [][]string) string {
	t.Helper()
	for _, c := range calls {
		if len(c) >= 5 && c[0] == "worktree" && c[1] == "add" {
			return c[3]
		}
	}
	t.Fatal("no worktree add call recorded")
	return ""
}

func runNHypothesis(params string) model.Hypothesis {
	return model.Hypothesis{ID: "h1", ExperimentKind: model.ExperimentRunN, ExperimentParams: params}
}

func TestRunNCountsFailures(t *testing.T) {
	g := &fakeGit{}
	tr := &fakeTest{codes: []int{1, 0, 1, 0, 1}} // 3 of 5 fail
	rep, err := runWith(context.Background(), "/repo", runNHypothesis("5"), []string{"go", "test"}, false, g, tr)
	if err != nil {
		t.Fatalf("runWith: %v", err)
	}
	if rep.Result.Outcome != "3/5" {
		t.Fatalf("Outcome = %q, want 3/5", rep.Result.Outcome)
	}
	if rep.Result.Interpretation != model.InterpretationConfirms {
		t.Fatalf("Interpretation = %q, want confirms (flaky)", rep.Result.Interpretation)
	}
	if rep.Result.HypothesisID != "h1" || rep.Result.ExperimentKind != model.ExperimentRunN || rep.Result.Params != "5" {
		t.Fatalf("result metadata mismatch: %+v", rep.Result)
	}
	if rep.DirtyWorkTree {
		t.Fatal("DirtyWorkTree = true on a clean status")
	}
	if tr.calls != 5 {
		t.Fatalf("test command ran %d times, want 5", tr.calls)
	}
	wt := worktreePath(t, g.calls)
	for _, d := range tr.dirs {
		if d != wt {
			t.Fatalf("test ran in %q, want worktree %q", d, wt)
		}
	}
	if !hasCall(g.calls, "worktree", "add") || !hasCall(g.calls, "worktree", "remove") {
		t.Fatalf("worktree add/remove not both called: %v", g.calls)
	}
}

func TestRunNDeterministicRefutes(t *testing.T) {
	cases := []struct {
		name    string
		codes   []int
		outcome string
	}{
		{"no repro", []int{0, 0, 0}, "0/3"},
		{"always fails", []int{1, 1, 1}, "3/3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &fakeGit{}
			tr := &fakeTest{codes: tc.codes}
			rep, err := runWith(context.Background(), "/repo", runNHypothesis("3"), []string{"cmd"}, false, g, tr)
			if err != nil {
				t.Fatalf("runWith: %v", err)
			}
			if rep.Result.Outcome != tc.outcome {
				t.Fatalf("Outcome = %q, want %q", rep.Result.Outcome, tc.outcome)
			}
			if rep.Result.Interpretation != model.InterpretationRefutes {
				t.Fatalf("Interpretation = %q, want refutes (deterministic)", rep.Result.Interpretation)
			}
		})
	}
}

func TestRunNCleansUpOnTestError(t *testing.T) {
	g := &fakeGit{}
	tr := &fakeTest{err: errors.New(`exec: "cmd": not found`)}
	_, err := runWith(context.Background(), "/repo", runNHypothesis("3"), []string{"cmd"}, false, g, tr)
	if err == nil {
		t.Fatal("expected an error when the test command cannot run")
	}
	// A test command that cannot be launched is an environment condition (code 3),
	// aligned with collect.errRunCommand — not an internal vestigium bug.
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d", code, output.ExitEnvironment)
	}
	if !hasCall(g.calls, "worktree", "remove") {
		t.Fatalf("worktree not removed after error: %v", g.calls)
	}
}

func TestRunNDirtyTree(t *testing.T) {
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) >= 1 && args[0] == "status" {
			return runResult{stdout: " M app.go\n"}, nil
		}
		return runResult{}, nil
	}}
	tr := &fakeTest{codes: []int{1}}
	rep, err := runWith(context.Background(), "/repo", runNHypothesis("1"), []string{"cmd"}, false, g, tr)
	if err != nil {
		t.Fatalf("runWith: %v", err)
	}
	if !rep.DirtyWorkTree {
		t.Fatal("DirtyWorkTree = false on a dirty status")
	}
}

func TestDepsIncompleteFlagsIgnoredDepDir(t *testing.T) {
	// A gitignored dependency directory present in the main tree but absent from
	// the worktree is flagged.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) == 2 && args[0] == "check-ignore" && args[1] == "node_modules" {
			return runResult{exitCode: 0}, nil // ignored
		}
		return runResult{exitCode: 1}, nil
	}}
	if !depsIncomplete(context.Background(), g, root) {
		t.Errorf("depsIncomplete = false, want true for a present, gitignored node_modules")
	}
}

func TestDepsIncompleteSkipsTrackedDir(t *testing.T) {
	// A directory present but not ignored (tracked) is in the worktree too — no flag.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := &fakeGit{fn: func(_ string, _ []string) (runResult, error) {
		return runResult{exitCode: 1}, nil // not ignored
	}}
	if depsIncomplete(context.Background(), g, root) {
		t.Errorf("depsIncomplete = true, want false when the dep dir is tracked, not ignored")
	}
}

func TestRunNReportsEnvIncomplete(t *testing.T) {
	// The signal surfaces on the Report alongside the experiment result.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".venv"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) >= 1 && args[0] == "check-ignore" {
			return runResult{exitCode: 0}, nil // ignored
		}
		return runResult{}, nil // status clean, worktree add ok
	}}
	tr := &fakeTest{codes: []int{1}}
	rep, err := runWith(context.Background(), root, runNHypothesis("1"), []string{"cmd"}, false, g, tr)
	if err != nil {
		t.Fatalf("runWith: %v", err)
	}
	if !rep.EnvIncomplete {
		t.Error("EnvIncomplete = false, want true when a gitignored dep dir is present")
	}
}

func TestUnknownKindFailsFast(t *testing.T) {
	g := &fakeGit{}
	tr := &fakeTest{}
	h := model.Hypothesis{ID: "h1", ExperimentKind: "bogus", ExperimentParams: "5"}
	_, err := runWith(context.Background(), "/repo", h, []string{"cmd"}, false, g, tr)
	if err == nil {
		t.Fatal("expected an error for an unknown experiment kind")
	}
	if code := codedCode(t, err); code != output.ExitInternal {
		t.Fatalf("exit code = %d, want %d", code, output.ExitInternal)
	}
	if hasCall(g.calls, "worktree", "add") {
		t.Fatal("worktree created for an unknown kind; should fail before any side effect")
	}
}

func TestBisectGateWithoutDeterminism(t *testing.T) {
	g := &fakeGit{}
	tr := &fakeTest{}
	h := model.Hypothesis{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "a..b"}
	_, err := runWith(context.Background(), "/repo", h, []string{"cmd"}, false, g, tr)
	if err == nil {
		t.Fatal("expected an error: bisect without a confirmed deterministic failure")
	}
	if code := codedCode(t, err); code != output.ExitInternal {
		t.Fatalf("exit code = %d, want %d", code, output.ExitInternal)
	}
	if hasCall(g.calls, "worktree", "add") {
		t.Fatal("worktree created despite a failed bisect precondition")
	}
}

func TestBadParamsFailFast(t *testing.T) {
	cases := []struct {
		name         string
		h            model.Hypothesis
		confirmedDet bool
	}{
		{"run_n not a number", runNHypothesis("abc"), false},
		{"run_n zero", runNHypothesis("0"), false},
		{"bisect not a range", model.Hypothesis{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "nope"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &fakeGit{}
			tr := &fakeTest{}
			_, err := runWith(context.Background(), "/repo", tc.h, []string{"cmd"}, tc.confirmedDet, g, tr)
			if err == nil {
				t.Fatal("expected an error for malformed parameters")
			}
			if code := codedCode(t, err); code != output.ExitInternal {
				t.Fatalf("exit code = %d, want %d", code, output.ExitInternal)
			}
			if hasCall(g.calls, "worktree", "add") {
				t.Fatal("worktree created despite malformed parameters")
			}
		})
	}
}

func TestBisectFindsCulprit(t *testing.T) {
	// The manual loop marks the good/bad boundaries (three-arg calls), then for each
	// step cleans the worktree, runs the test, and marks the result (two-arg call).
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) == 3 && args[0] == "bisect" && args[1] == "good" { // good boundary → git checks out first candidate
			return runResult{stdout: "Bisecting: 1 revision left to test after this (roughly 1 step)\n"}, nil
		}
		if len(args) == 2 && args[0] == "bisect" && args[1] == "bad" { // step verdict → git names the culprit
			return runResult{stdout: "abc123 is the first bad commit\nAuthor: x\n"}, nil
		}
		return runResult{}, nil
	}}
	// codes[0] is the good-boundary run (green); codes[1] is the candidate (bad).
	tr := &fakeTest{codes: []int{0, 1}}
	h := model.Hypothesis{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "goodsha..badsha"}
	rep, err := runWith(context.Background(), "/repo", h, []string{"go", "test"}, true, g, tr)
	if err != nil {
		t.Fatalf("runWith: %v", err)
	}
	if rep.Result.Outcome != "abc123" {
		t.Fatalf("Outcome = %q, want abc123", rep.Result.Outcome)
	}
	if rep.Result.Interpretation != model.InterpretationConfirms {
		t.Fatalf("Interpretation = %q, want confirms", rep.Result.Interpretation)
	}
	for _, sub := range [][]string{{"bisect", "start"}, {"bisect", "bad"}, {"bisect", "good"}, {"clean"}, {"bisect", "reset"}, {"worktree", "remove"}} {
		if !hasCall(g.calls, sub...) {
			t.Fatalf("missing git call %v in %v", sub, g.calls)
		}
	}
	wt := worktreePath(t, g.calls)
	for i, c := range g.calls {
		if len(c) >= 1 && (c[0] == "bisect" || c[0] == "clean") && g.dirs[i] != wt {
			t.Fatalf("%v ran in %q, want worktree %q", c, g.dirs[i], wt)
		}
	}
}

func TestBisectInconclusiveRefutes(t *testing.T) {
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) == 3 && args[0] == "bisect" && args[1] == "good" { // good boundary → continue
			return runResult{stdout: "Bisecting: 1 revision left to test after this\n"}, nil
		}
		if len(args) == 2 && args[0] == "bisect" { // step verdict → git finds no boundary
			return runResult{stdout: "no bad commit found\n"}, nil
		}
		return runResult{}, nil
	}}
	h := model.Hypothesis{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "a..b"}
	rep, err := runWith(context.Background(), "/repo", h, []string{"cmd"}, true, g, &fakeTest{})
	if err != nil {
		t.Fatalf("runWith: %v", err)
	}
	if rep.Result.Outcome != "" {
		t.Fatalf("Outcome = %q, want empty", rep.Result.Outcome)
	}
	if rep.Result.Interpretation != model.InterpretationRefutes {
		t.Fatalf("Interpretation = %q, want refutes", rep.Result.Interpretation)
	}
}

func TestNotAGitRepoFailsWithHint(t *testing.T) {
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) >= 1 && args[0] == "status" {
			return runResult{exitCode: 128, stderr: "fatal: not a git repository (or any of the parent directories): .git"}, nil
		}
		return runResult{}, nil
	}}
	_, err := runWith(context.Background(), "/not-a-repo", runNHypothesis("3"), []string{"cmd"}, false, g, &fakeTest{})
	if err == nil {
		t.Fatal("expected an error outside a git repository")
	}
	var ce *output.CodedError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *output.CodedError, got %T", err)
	}
	if ce.Code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d", ce.Code, output.ExitEnvironment)
	}
	if !strings.Contains(ce.Hint, "git repository") {
		t.Fatalf("hint = %q, want a git-repository hint", ce.Hint)
	}
	if hasCall(g.calls, "worktree", "add") {
		t.Fatal("worktree created outside a git repository")
	}
}

func TestEmptyTestCmdFailsFast(t *testing.T) {
	g := &fakeGit{}
	_, err := runWith(context.Background(), "/repo", runNHypothesis("3"), []string{}, false, g, &fakeTest{})
	if err == nil {
		t.Fatal("expected an error for an empty test command")
	}
	if code := codedCode(t, err); code != output.ExitInternal {
		t.Fatalf("exit code = %d, want %d", code, output.ExitInternal)
	}
	if hasCall(g.calls, "worktree", "add") {
		t.Fatal("worktree created for an empty test command; should fail before any side effect")
	}
}

func TestBisectRunEnvironmentErrorNotRefute(t *testing.T) {
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) == 3 && args[0] == "bisect" && args[1] == "good" { // good boundary → first candidate ready
			return runResult{stdout: "Bisecting: 1 revision left to test after this\n"}, nil
		}
		return runResult{}, nil
	}}
	// The good-boundary run (index 0) passes green; the first loop test (index 1)
	// cannot be launched — an environment condition, not a refuted hypothesis.
	tr := &fakeTest{codes: []int{0}, err: errors.New(`exec: "cmd": not found`), errAfter: 1}
	h := model.Hypothesis{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "a..b"}
	_, err := runWith(context.Background(), "/repo", h, []string{"cmd"}, true, g, tr)
	if err == nil {
		t.Fatal("a test command that cannot run during bisect must surface an error, not a refuted hypothesis")
	}
	if code := codedCode(t, err); code != output.ExitEnvironment {
		t.Fatalf("exit code = %d, want %d", code, output.ExitEnvironment)
	}
	// bisect state is still reset before teardown even on a run failure.
	if !hasCall(g.calls, "bisect", "reset") || !hasCall(g.calls, "worktree", "remove") {
		t.Fatalf("bisect reset / worktree remove not both called after error: %v", g.calls)
	}
}

// --- Integration test against a real git binary ---

func TestRunIntegration(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()

	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}

	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	runGit("config", "commit.gpgsign", "false")

	// Four commits; the third flips app.txt from "good" to "bad" (the culprit).
	// Each commit also carries its message on a second line so consecutive
	// same-marker commits still differ and are not empty.
	commit := func(marker, msg string) string {
		content := marker + "\n" + msg + "\n"
		if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte(content), 0o644); err != nil {
			t.Fatalf("write app.txt: %v", err)
		}
		runGit("add", "app.txt")
		runGit("commit", "-q", "-m", msg)
		return runGit("rev-parse", "HEAD")
	}
	good0 := commit("good", "c0")
	_ = commit("good", "c1")
	culprit := commit("bad", "c2 break")
	bad3 := commit("bad", "c3")

	testCmd := []string{"grep", "-q", "good", "app.txt"} // exit 0 = good, non-zero = bad

	// bisect finds the culprit commit.
	bisectH := model.Hypothesis{
		ID:               "h-bisect",
		ExperimentKind:   model.ExperimentBisect,
		ExperimentParams: good0 + ".." + bad3,
	}
	rep, err := Run(context.Background(), repo, bisectH, testCmd, true)
	if err != nil {
		t.Fatalf("bisect Run: %v", err)
	}
	if rep.Result.Outcome != culprit {
		t.Fatalf("bisect culprit = %q, want %q", rep.Result.Outcome, culprit)
	}
	if rep.Result.Interpretation != model.InterpretationConfirms {
		t.Fatalf("bisect interpretation = %q, want confirms", rep.Result.Interpretation)
	}

	// run_n at HEAD (broken) fails deterministically: 3 of 3.
	runNH := model.Hypothesis{ID: "h-runn", ExperimentKind: model.ExperimentRunN, ExperimentParams: "3"}
	rep, err = Run(context.Background(), repo, runNH, testCmd, false)
	if err != nil {
		t.Fatalf("run_n Run: %v", err)
	}
	if rep.Result.Outcome != "3/3" {
		t.Fatalf("run_n outcome = %q, want 3/3", rep.Result.Outcome)
	}
	if rep.Result.Interpretation != model.InterpretationRefutes {
		t.Fatalf("run_n interpretation = %q, want refutes", rep.Result.Interpretation)
	}

	// Worktree teardown: only the main worktree remains.
	list := runGit("worktree", "list")
	if strings.Count(list, "\n") != 0 {
		t.Fatalf("temporary worktrees left behind:\n%s", list)
	}
	if strings.Contains(list, "vestigium-wt-") {
		t.Fatalf("temporary worktree not pruned:\n%s", list)
	}

	// Working tree untouched: app.txt still the committed HEAD content, clean status.
	data, err := os.ReadFile(filepath.Join(repo, "app.txt"))
	if err != nil {
		t.Fatalf("read app.txt: %v", err)
	}
	if marker, _, _ := strings.Cut(string(data), "\n"); marker != "bad" {
		t.Fatalf("app.txt marker = %q, want bad (HEAD content unchanged)", marker)
	}
	if status := runGit("status", "--porcelain"); status != "" {
		t.Fatalf("working tree dirty after experiments: %q", status)
	}
}

// TestBisectRejectsFalseCulpritOnRedGood covers the good-boundary check: git
// bisect trusts the good/bad labels without re-checking them, so a "good"
// boundary that itself fails the test lets bisect name an innocent commit and the
// loop report a false "solved". When the good boundary is not actually green,
// bisect must attribute no culprit (refutes), not blame a commit — the
// deterministic failure has no regression boundary and belongs on the advisory
// path.
func TestBisectRejectsFalseCulpritOnRedGood(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()

	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}

	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	runGit("config", "commit.gpgsign", "false")

	// Every commit is broken from the start: the test fails on all of them, so
	// there is no true regression boundary. app.txt never contains "good".
	commit := func(msg string) string {
		if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("bad\n"+msg+"\n"), 0o644); err != nil {
			t.Fatalf("write app.txt: %v", err)
		}
		runGit("add", "app.txt")
		runGit("commit", "-q", "-m", msg)
		return runGit("rev-parse", "HEAD")
	}
	first := commit("c0")
	_ = commit("c1")
	head := commit("c2")

	testCmd := []string{"grep", "-q", "good", "app.txt"} // exit 0 = good; always non-zero here

	// The model wrongly assumes a regression and hands a good boundary (first)
	// that is itself red.
	h := model.Hypothesis{
		ID:               "h-falseculprit",
		ExperimentKind:   model.ExperimentBisect,
		ExperimentParams: first + ".." + head,
	}
	rep, err := Run(context.Background(), repo, h, testCmd, true)
	if err != nil {
		t.Fatalf("bisect Run: %v", err)
	}
	if rep.Result.Outcome != "" {
		t.Fatalf("bisect named culprit %q on an all-red range; want no culprit (this is the false-solved defect)", rep.Result.Outcome)
	}
	if rep.Result.Interpretation != model.InterpretationRefutes {
		t.Fatalf("Interpretation = %q, want refutes when the good boundary is not green", rep.Result.Interpretation)
	}

	// Working tree untouched.
	if status := runGit("status", "--porcelain"); status != "" {
		t.Fatalf("working tree dirty after experiment: %q", status)
	}
}

// TestBisectCleansWorktreeEachStep covers cleaning at the unit level: the manual
// bisect loop must clean the worktree before every test run so no artifact from a
// prior step leaks into the next checkout. Here the search takes two steps, so
// exactly two cleans must precede the two test runs, each inside the worktree.
func TestBisectCleansWorktreeEachStep(t *testing.T) {
	g := &fakeGit{fn: func(_ string, args []string) (runResult, error) {
		if len(args) == 3 && args[0] == "bisect" && args[1] == "good" { // good boundary → first candidate
			return runResult{stdout: "Bisecting: 2 revisions left to test after this\n"}, nil
		}
		if len(args) == 2 && args[0] == "bisect" && args[1] == "good" { // step 1 verdict → git narrows
			return runResult{stdout: "Bisecting: 1 revision left to test after this\n"}, nil
		}
		if len(args) == 2 && args[0] == "bisect" && args[1] == "bad" { // step 2 verdict → culprit
			return runResult{stdout: "def456 is the first bad commit\n"}, nil
		}
		return runResult{}, nil
	}}
	// codes[0] good-boundary run; codes[1] first candidate (good); codes[2] second (bad).
	tr := &fakeTest{codes: []int{0, 0, 1}}
	h := model.Hypothesis{ID: "h1", ExperimentKind: model.ExperimentBisect, ExperimentParams: "goodsha..badsha"}
	rep, err := runWith(context.Background(), "/repo", h, []string{"go", "test"}, true, g, tr)
	if err != nil {
		t.Fatalf("runWith: %v", err)
	}
	if rep.Result.Outcome != "def456" {
		t.Fatalf("Outcome = %q, want def456", rep.Result.Outcome)
	}
	wt := worktreePath(t, g.calls)
	cleanCalls := 0
	for i, c := range g.calls {
		if len(c) >= 1 && c[0] == "clean" {
			cleanCalls++
			if g.dirs[i] != wt {
				t.Fatalf("git clean ran in %q, want worktree %q", g.dirs[i], wt)
			}
		}
	}
	// Two candidate test runs (codes[1], codes[2]); the good-boundary run needs no
	// clean because addWorktree gives a fresh tree.
	if cleanCalls != 2 {
		t.Fatalf("git clean ran %d times, want 2 (one before each bisect test run): %v", cleanCalls, g.calls)
	}
}

// TestBisectIgnoresStaleWorktreeArtifacts covers cleaning against a real git
// binary: an untracked artifact one bisect step writes must not corrupt the next
// checkout. The test command writes an untracked ".poison" marker on its first run
// and fails whenever the marker is already present — the same shape as a stale
// __pycache__/*.pyc shadowing a rebuilt source. Without cleaning between steps the
// marker (created at the good-boundary check) makes every commit look bad and git
// names an innocent commit; with cleaning, git names the true regression commit.
func TestBisectIgnoresStaleWorktreeArtifacts(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	repo := t.TempDir()

	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}

	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	runGit("config", "commit.gpgsign", "false")

	// run.sh fails if the untracked marker exists; otherwise it creates the marker
	// and passes/fails by the tracked value. A clean checkout removes the marker, so
	// each commit is judged by its own value; a dirty one carries the marker forward.
	script := "#!/bin/sh\n" +
		"if [ -f .poison ]; then exit 1; fi\n" +
		": > .poison\n" +
		"if grep -q bad value; then exit 1; fi\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(repo, "run.sh"), []byte(script), 0o755); err != nil {
		t.Fatalf("write run.sh: %v", err)
	}

	// value's first line drives the verdict ("good"/"bad"); the second line keeps
	// consecutive same-verdict commits distinct. Messages avoid the word "bad".
	commit := func(verdict, msg string) string {
		content := verdict + "\n" + msg + "\n"
		if err := os.WriteFile(filepath.Join(repo, "value"), []byte(content), 0o644); err != nil {
			t.Fatalf("write value: %v", err)
		}
		runGit("add", "-A")
		runGit("commit", "-q", "-m", msg)
		return runGit("rev-parse", "HEAD")
	}
	good0 := commit("good", "c0")
	_ = commit("good", "c1")
	culprit := commit("bad", "c2")
	bad3 := commit("bad", "c3")

	testCmd := []string{"sh", "run.sh"} // exit 0 = good, non-zero = bad

	h := model.Hypothesis{
		ID:               "h-stale",
		ExperimentKind:   model.ExperimentBisect,
		ExperimentParams: good0 + ".." + bad3,
	}
	rep, err := Run(context.Background(), repo, h, testCmd, true)
	if err != nil {
		t.Fatalf("bisect Run: %v", err)
	}
	if rep.Result.Outcome != culprit {
		t.Fatalf("bisect culprit = %q, want %q (a stale worktree artifact named an innocent commit)", rep.Result.Outcome, culprit)
	}
	if rep.Result.Interpretation != model.InterpretationConfirms {
		t.Fatalf("bisect interpretation = %q, want confirms", rep.Result.Interpretation)
	}

	// Working tree untouched: no .poison leaked into the main repo, status clean.
	if status := runGit("status", "--porcelain"); status != "" {
		t.Fatalf("working tree dirty after experiment: %q", status)
	}
}
