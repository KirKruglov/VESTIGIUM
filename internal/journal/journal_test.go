package journal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KirKruglov/vestigium/internal/config"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/provider"
)

// makeEntry builds a solved investigation with the given signature and verdict.
func makeEntry(sig string, verdict []string) model.JournalEntry {
	return model.JournalEntry{
		Timestamp:        time.Date(2026, 7, 11, 12, 0, 0, 0, time.UTC),
		SymptomSignature: sig,
		ErrorClass:       "assertion failure",
		AffectedFiles:    []string{"foo_test.go"},
		ModelRoles:       model.ModelRoles{A: "claude", B: "codex"},
		CycleCount:       3,
		Status:           model.StatusSolved,
		FinalVerdict:     verdict,
		FailureSummary:   "summary",
		AnalysisTrace:    "analysis",
		Experiments:      "experiments",
		Diagnosis:        "diagnosis",
	}
}

// signaturePromptMarker and matchPromptMarker distinguish the two cheap prompts so
// a fake can answer each one differently within a single Search.
const (
	signaturePromptMarker = "You build a normalized symptom signature"
	matchPromptMarker     = "You match the symptom"
)

func TestWriteCreatesRecord(t *testing.T) {
	root := t.TempDir()
	entry := makeEntry("assertion failure in foo_test.go", []string{"nil pointer"})

	path, err := Write(root, entry)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	// The file lives in the journal dir and its base name matches frontmatter id.
	if dir := filepath.Dir(path); dir != config.JournalDir(root) {
		t.Fatalf("record written to %s, want dir %s", path, config.JournalDir(root))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	meta, err := parseFrontmatter(data)
	if err != nil {
		t.Fatalf("parse back: %v", err)
	}
	base := strings.TrimSuffix(filepath.Base(path), ".md")
	if meta.ID != base {
		t.Fatalf("frontmatter id %q != file base %q", meta.ID, base)
	}
	if meta.SymptomSignature != entry.SymptomSignature {
		t.Fatalf("signature round-trip: got %q", meta.SymptomSignature)
	}
	if len(meta.Verdict) != 1 || meta.Verdict[0] != "nil pointer" {
		t.Fatalf("verdict round-trip: got %v", meta.Verdict)
	}
}

func TestWriteDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	entry := makeEntry("same signature", []string{"diag"})

	if _, err := Write(root, entry); err != nil {
		t.Fatalf("first Write: %v", err)
	}
	// The same timestamp and signature derive the same id, so the second write
	// targets an existing file and must fail rather than overwrite (append-only).
	if _, err := Write(root, entry); err == nil {
		t.Fatal("second Write to the same id must fail, append-only")
	}
}

// TestBuildIDSubSecondPrecision checks that two records built in the same second
// with the same signature derive different ids, while identical inputs stay
// deterministic (append-only O_EXCL relies on that).
func TestBuildIDSubSecondPrecision(t *testing.T) {
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	id1 := buildID(base.Add(100*time.Millisecond), "same sig")
	id2 := buildID(base.Add(900*time.Millisecond), "same sig")
	if id1 == id2 {
		t.Fatalf("same-second records with the same signature collided: %q", id1)
	}
	det1 := buildID(base, "s")
	det2 := buildID(base, "s")
	if det1 != det2 {
		t.Fatal("buildID must be deterministic for identical inputs")
	}
}

func TestSearchExactMatchSkipsModelMatch(t *testing.T) {
	root := t.TempDir()
	sig := "assertion failure in foo_test.go"
	if _, err := Write(root, makeEntry(sig, []string{"the diagnosis"})); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cheap := &fakeCheap{fn: func(prompt string) (provider.Response, error) {
		if strings.Contains(prompt, matchPromptMarker) {
			t.Fatal("exact match must not call the semantic match")
		}
		return provider.Response{Text: `{"signature":"` + sig + `"}`}, nil
	}}

	m, current, err := Search(context.Background(), root, cheap, sampleContext())
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !m.Found {
		t.Fatal("exact signature must match")
	}
	if current != sig {
		t.Fatalf("returned signature = %q, want %q", current, sig)
	}
	if len(m.Verdict) != 1 || m.Verdict[0] != "the diagnosis" {
		t.Fatalf("verdict = %v, want the past diagnosis", m.Verdict)
	}
	if m.File == "" || m.CreatedAt.IsZero() {
		t.Fatalf("match must carry file and time: %+v", m)
	}
	if cheap.calls != 1 {
		t.Fatalf("exact path calls = %d, want 1 (signature only)", cheap.calls)
	}
}

func TestSearchSemanticMatch(t *testing.T) {
	root := t.TempDir()
	path, err := Write(root, makeEntry("stored signature", []string{"past diagnosis"}))
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	storedID := strings.TrimSuffix(filepath.Base(path), ".md")

	cheap := &fakeCheap{fn: func(prompt string) (provider.Response, error) {
		if strings.Contains(prompt, signaturePromptMarker) {
			return provider.Response{Text: `{"signature":"current, differently phrased"}`}, nil
		}
		return provider.Response{Text: `{"match":"` + storedID + `"}`}, nil
	}}

	m, current, err := Search(context.Background(), root, cheap, sampleContext())
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !m.Found || !strings.Contains(m.File, storedID) {
		t.Fatalf("semantic match = %+v, want file for id %s", m, storedID)
	}
	if current != "current, differently phrased" {
		t.Fatalf("returned signature = %q, want the built one", current)
	}
	if len(m.Verdict) != 1 || m.Verdict[0] != "past diagnosis" {
		t.Fatalf("verdict = %v", m.Verdict)
	}
	if cheap.calls != 2 {
		t.Fatalf("semantic path calls = %d, want 2 (signature + match)", cheap.calls)
	}
}

func TestSearchNoMatch(t *testing.T) {
	root := t.TempDir()
	if _, err := Write(root, makeEntry("stored signature", []string{"diag"})); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cheap := &fakeCheap{fn: func(prompt string) (provider.Response, error) {
		if strings.Contains(prompt, signaturePromptMarker) {
			return provider.Response{Text: `{"signature":"unrelated failure"}`}, nil
		}
		return provider.Response{Text: `{"match":""}`}, nil
	}}

	m, current, err := Search(context.Background(), root, cheap, sampleContext())
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if m.Found {
		t.Fatalf("no match expected, got %+v", m)
	}
	if current != "unrelated failure" {
		t.Fatalf("signature must be returned even without a match, got %q", current)
	}
}

func TestSearchDegradesWhenSignatureFails(t *testing.T) {
	root := t.TempDir()
	if _, err := Write(root, makeEntry("stored signature", []string{"diag"})); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cheap := &fakeCheap{fn: func(prompt string) (provider.Response, error) {
		return provider.Response{Text: "no json"}, nil // signature build cannot parse
	}}

	m, current, err := Search(context.Background(), root, cheap, sampleContext())
	if err != nil {
		t.Fatalf("degradation must not error: %v", err)
	}
	if m.Found {
		t.Fatal("a failed signature build must degrade to no match")
	}
	if current != "" {
		t.Fatalf("a failed signature build must return an empty signature, got %q", current)
	}
	if cheap.calls != 1 {
		t.Fatalf("must stop after the failed signature build, calls = %d", cheap.calls)
	}
}

func TestSearchEmptyJournalBuildsSignature(t *testing.T) {
	root := t.TempDir() // no .vestigium at all
	cheap := &fakeCheap{fn: func(prompt string) (provider.Response, error) {
		if strings.Contains(prompt, matchPromptMarker) {
			t.Fatal("empty journal must not run the semantic match")
		}
		return provider.Response{Text: `{"signature":"fresh signature"}`}, nil
	}}

	m, current, err := Search(context.Background(), root, cheap, sampleContext())
	if err != nil {
		t.Fatalf("missing journal must not error: %v", err)
	}
	if m.Found {
		t.Fatal("empty journal must not match")
	}
	// The loop needs the signature to record the outcome, so it is built
	// even when the journal is empty — only the semantic match is skipped.
	if current != "fresh signature" {
		t.Fatalf("empty journal must still return the built signature, got %q", current)
	}
	if cheap.calls != 1 {
		t.Fatalf("empty journal must build the signature only, calls = %d", cheap.calls)
	}
}

func TestSetTracking(t *testing.T) {
	root := t.TempDir()
	ignorePath := filepath.Join(config.Dir(root), ".gitignore")

	// track=false → journal/ is ignored.
	if err := SetTracking(root, false); err != nil {
		t.Fatalf("SetTracking(false): %v", err)
	}
	if got := readIgnore(t, ignorePath); !containsLine(got, "journal/") {
		t.Fatalf(".gitignore = %q, want it to contain journal/", got)
	}

	// Idempotent: a second false does not duplicate the line.
	if err := SetTracking(root, false); err != nil {
		t.Fatalf("SetTracking(false) again: %v", err)
	}
	if n := countLine(readIgnore(t, ignorePath), "journal/"); n != 1 {
		t.Fatalf("journal/ appears %d times, want 1", n)
	}

	// track=true → the line is removed.
	if err := SetTracking(root, true); err != nil {
		t.Fatalf("SetTracking(true): %v", err)
	}
	if got := readIgnore(t, ignorePath); containsLine(got, "journal/") {
		t.Fatalf(".gitignore = %q, want journal/ removed", got)
	}
}

// TestSetTrackingSkipsNoOpWrite checks that with track=true and the journal/ line
// already absent, SetTracking does not rewrite the file. The .gitignore is made
// read-only, so a genuine write would fail — a nil return proves none was
// attempted, and the content stays untouched.
func TestSetTrackingSkipsNoOpWrite(t *testing.T) {
	root := t.TempDir()
	if err := config.EnsureWorkspace(root); err != nil {
		t.Fatalf("EnsureWorkspace: %v", err)
	}
	ignorePath := filepath.Join(config.Dir(root), ".gitignore")
	if err := os.WriteFile(ignorePath, []byte("some-other-line\n"), 0o644); err != nil {
		t.Fatalf("seed .gitignore: %v", err)
	}
	if err := os.Chmod(ignorePath, 0o444); err != nil {
		t.Fatalf("chmod read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(ignorePath, 0o644) })

	if err := SetTracking(root, true); err != nil {
		t.Fatalf("SetTracking(true) on an unchanged file must not write: %v", err)
	}
	if got := readIgnore(t, ignorePath); !containsLine(got, "some-other-line") || containsLine(got, "journal/") {
		t.Fatalf(".gitignore = %q, want it unchanged and without journal/", got)
	}
}

func readIgnore(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read .gitignore: %v", err)
	}
	return string(data)
}

func containsLine(content, line string) bool {
	return countLine(content, line) > 0
}

func countLine(content, line string) int {
	n := 0
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == line {
			n++
		}
	}
	return n
}
