package doctor

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/output"
)

// fakeProber returns a canned binResult per binary name.
type fakeProber map[string]binResult

func (f fakeProber) probe(_ context.Context, bin string) binResult {
	return f[bin]
}

// find returns the check with the given name, failing the test when absent.
func find(t *testing.T, r Report, name string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("check %q not found in report", name)
	return Check{}
}

var (
	respClaude = binResult{found: true, responded: true, version: "claude 1.2.3"}
	respCodex  = binResult{found: true, responded: true, version: "codex 4.5.6"}
)

func allGood() fakeProber {
	return fakeProber{"claude": respClaude, "codex": respCodex}
}

func TestCheck_AllPass_BothModes(t *testing.T) {
	for _, mode := range []Mode{ModeStandalone, ModeAutolaunch} {
		r := checkWith(context.Background(), mode, true, allGood())
		if !r.OK() {
			t.Errorf("mode %v: expected OK", mode)
		}
		if r.CriticalFailure() != nil {
			t.Errorf("mode %v: expected nil CriticalFailure", mode)
		}
		for _, c := range r.Checks {
			if !c.Passed() {
				t.Errorf("mode %v: check %q expected passed, got %v", mode, c.Name, c.Outcome)
			}
			if c.Instruction != "" {
				t.Errorf("mode %v: check %q passed but has instruction %q", mode, c.Name, c.Instruction)
			}
		}
	}
}

func TestCheck_ClaudeMissing(t *testing.T) {
	p := fakeProber{"claude": binResult{}, "codex": respCodex}
	r := checkWith(context.Background(), ModeStandalone, true, p)

	c := find(t, r, "claude")
	if c.Outcome != OutcomeMissing {
		t.Errorf("expected OutcomeMissing, got %v", c.Outcome)
	}
	if !c.Critical {
		t.Error("claude must be critical")
	}
	if c.Instruction == "" {
		t.Error("expected non-empty instruction for missing claude")
	}
	ce := r.CriticalFailure()
	if ce == nil {
		t.Fatal("expected non-nil CriticalFailure")
	}
	if ce.Code != output.ExitEnvironment {
		t.Errorf("expected Code %d, got %d", output.ExitEnvironment, ce.Code)
	}
}

func TestCheck_ClaudeNotResponding(t *testing.T) {
	p := fakeProber{"claude": binResult{found: true}, "codex": respCodex}
	r := checkWith(context.Background(), ModeStandalone, true, p)

	c := find(t, r, "claude")
	if c.Outcome != OutcomeNotResponding {
		t.Errorf("expected OutcomeNotResponding, got %v", c.Outcome)
	}
	if r.CriticalFailure() == nil {
		t.Error("not responding claude is critical: expected CriticalFailure")
	}
}

func TestCheck_CodexMissing(t *testing.T) {
	p := fakeProber{"claude": respClaude, "codex": binResult{}}
	r := checkWith(context.Background(), ModeAutolaunch, true, p)

	c := find(t, r, "codex")
	if c.Outcome != OutcomeMissing {
		t.Errorf("expected OutcomeMissing, got %v", c.Outcome)
	}
	if !c.Critical {
		t.Error("codex must be critical")
	}
	if r.CriticalFailure() == nil {
		t.Error("expected CriticalFailure for missing codex")
	}
}

func TestCheck_Standalone_NotRepo_Tolerated(t *testing.T) {
	r := checkWith(context.Background(), ModeStandalone, false, allGood())

	c := find(t, r, "git repository")
	if c.Outcome != OutcomeNotRepo {
		t.Errorf("expected OutcomeNotRepo, got %v", c.Outcome)
	}
	if c.Critical {
		t.Error("git must not be critical in standalone mode")
	}
	if got := statusLabel(c); got != "warning" {
		t.Errorf("expected status warning, got %q", got)
	}
	if !r.OK() {
		t.Error("standalone + not repo must stay OK (exit 0)")
	}
	if r.CriticalFailure() != nil {
		t.Error("expected nil CriticalFailure in standalone mode")
	}
}

func TestCheck_Autolaunch_NotRepo_Fails(t *testing.T) {
	r := checkWith(context.Background(), ModeAutolaunch, false, allGood())

	c := find(t, r, "git repository")
	if c.Outcome != OutcomeNotRepo {
		t.Errorf("expected OutcomeNotRepo, got %v", c.Outcome)
	}
	if !c.Critical {
		t.Error("git must be critical in autolaunch mode")
	}
	if got := statusLabel(c); got != "failed" {
		t.Errorf("expected status failed, got %q", got)
	}
	if r.OK() {
		t.Error("autolaunch + not repo must not be OK")
	}
	if r.CriticalFailure() == nil {
		t.Error("expected non-nil CriticalFailure in autolaunch mode")
	}
}

// TestCheck_InstructionExactlyWhenNotPassed checks the invariant that an
// instruction is present exactly when a check did not pass, across a spread of
// outcomes.
func TestCheck_InstructionExactlyWhenNotPassed(t *testing.T) {
	cases := []struct {
		name   string
		prober fakeProber
		mode   Mode
		repoOK bool
	}{
		{"all pass", allGood(), ModeAutolaunch, true},
		{"claude missing", fakeProber{"claude": binResult{}, "codex": respCodex}, ModeStandalone, true},
		{"codex not responding", fakeProber{"claude": respClaude, "codex": binResult{found: true}}, ModeStandalone, true},
		{"not repo autolaunch", allGood(), ModeAutolaunch, false},
		{"not repo standalone", allGood(), ModeStandalone, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := checkWith(context.Background(), tc.mode, tc.repoOK, tc.prober)
			for _, c := range r.Checks {
				hasInstr := c.Instruction != ""
				if c.Passed() && hasInstr {
					t.Errorf("check %q passed but has instruction", c.Name)
				}
				if !c.Passed() && !hasInstr {
					t.Errorf("check %q not passed but has empty instruction", c.Name)
				}
			}
		})
	}
}

func TestRenderJSON_RoundTrip(t *testing.T) {
	r := checkWith(context.Background(), ModeAutolaunch, false, fakeProber{
		"claude": respClaude,
		"codex":  binResult{},
	})

	out := Render(r, true)
	var jr jsonReport
	if err := json.Unmarshal([]byte(out), &jr); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if jr.OK != r.OK() {
		t.Errorf("json ok %v != report OK %v", jr.OK, r.OK())
	}
	if len(jr.Checks) != len(r.Checks) {
		t.Fatalf("expected %d checks, got %d", len(r.Checks), len(jr.Checks))
	}

	valid := map[string]bool{"passed": true, "missing": true, "not_responding": true, "warning": true, "failed": true}
	names := []string{"claude", "codex", "git repository"}
	for i, jc := range jr.Checks {
		if !valid[jc.Status] {
			t.Errorf("check %q has unexpected status %q", jc.Name, jc.Status)
		}
		if jc.Name != names[i] {
			t.Errorf("check order broken at %d: expected %q, got %q", i, names[i], jc.Name)
		}
	}
}

func TestRenderText(t *testing.T) {
	r := checkWith(context.Background(), ModeAutolaunch, false, fakeProber{
		"claude": respClaude,
		"codex":  binResult{},
	})
	out := Render(r, false)

	for _, want := range []string{"[ok]", "[fail]", "Fix:"} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q\n%s", want, out)
		}
	}
	// Deterministic order: claude before codex before git.
	iClaude := strings.Index(out, "claude")
	iCodex := strings.Index(out, "codex")
	iGit := strings.Index(out, "git repository")
	if iClaude >= iCodex || iCodex >= iGit {
		t.Errorf("checks not in order claude,codex,git: %d,%d,%d\n%s", iClaude, iCodex, iGit, out)
	}
	// Passing claude shows its version detail.
	if !strings.Contains(out, "claude 1.2.3") {
		t.Errorf("expected claude version detail in output\n%s", out)
	}
}

func TestRenderText_StandaloneNotRepo_Warn(t *testing.T) {
	r := checkWith(context.Background(), ModeStandalone, false, allGood())
	out := Render(r, false)
	if !strings.Contains(out, "[warn]") {
		t.Errorf("expected [warn] glyph for tolerated not-repo\n%s", out)
	}
}
