package journal

import (
	"strings"
	"testing"
	"time"

	"github.com/KirKruglov/vestigium/internal/model"
)

func sampleEntry() model.JournalEntry {
	return model.JournalEntry{
		ID:               "20260711T120000Z-abc123",
		Timestamp:        time.Date(2026, 7, 11, 12, 0, 0, 0, time.UTC),
		SymptomSignature: "assertion failure in parser",
		ErrorClass:       "assertion",
		AffectedFiles:    []string{"parser/parse.go", "parser/lex.go"},
		ModelRoles:       model.ModelRoles{A: "claude", B: "codex"},
		CycleCount:       3,
		Status:           model.StatusSolved,
		FinalVerdict:     []string{"diagnosis"},
		FailureSummary:   "the parser panicked on empty input",
		AnalysisTrace:    "role A proposed a nil guard",
		Experiments:      "ran the guard patch in a worktree",
		Diagnosis:        "missing nil check before dereference",
	}
}

func TestRenderParseRoundTrip(t *testing.T) {
	entry := sampleEntry()

	data, err := render(entry)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	meta, err := parseFrontmatter(data)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}

	if meta.ID != entry.ID {
		t.Errorf("ID: got %q, want %q", meta.ID, entry.ID)
	}
	if meta.SymptomSignature != entry.SymptomSignature {
		t.Errorf("SymptomSignature: got %q, want %q", meta.SymptomSignature, entry.SymptomSignature)
	}
	if !meta.CreatedAt.Equal(entry.Timestamp) {
		t.Errorf("CreatedAt: got %v, want %v", meta.CreatedAt, entry.Timestamp)
	}
	if len(meta.Verdict) != 1 || meta.Verdict[0] != "diagnosis" {
		t.Errorf("Verdict: got %v, want [diagnosis]", meta.Verdict)
	}
}

func TestRenderParseDivergedVerdict(t *testing.T) {
	entry := sampleEntry()
	entry.Status = model.StatusDiverged
	entry.FinalVerdict = []string{"position A", "position B"}

	data, err := render(entry)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	meta, err := parseFrontmatter(data)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}

	want := []string{"position A", "position B"}
	if len(meta.Verdict) != len(want) {
		t.Fatalf("Verdict length: got %d, want %d", len(meta.Verdict), len(want))
	}
	for i := range want {
		if meta.Verdict[i] != want[i] {
			t.Errorf("Verdict[%d]: got %q, want %q", i, meta.Verdict[i], want[i])
		}
	}
}

func TestRenderKeyOrder(t *testing.T) {
	data, err := render(sampleEntry())
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	s := string(data)
	second := strings.Index(s[len("---\n"):], "---")
	if second < 0 {
		t.Fatal("no closing frontmatter delimiter")
	}
	head := s[:len("---\n")+second]

	keys := []string{"id", "created_at", "symptom_signature", "error_class", "affected_files", "model_roles", "cycles", "status", "verdict"}
	prev := -1
	for _, k := range keys {
		idx := strings.Index(head, "\n"+k+":")
		if idx < 0 {
			t.Fatalf("key %q not found in frontmatter", k)
		}
		if idx <= prev {
			t.Errorf("key %q out of order (index %d, previous %d)", k, idx, prev)
		}
		prev = idx
	}
}

func TestRenderBodyHeadings(t *testing.T) {
	data, err := render(sampleEntry())
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	s := string(data)
	for _, h := range []string{"## Failure context", "## Analysis", "## Experiments", "## Diagnosis"} {
		if !strings.Contains(s, h) {
			t.Errorf("body missing heading %q", h)
		}
	}
}

func TestParseFrontmatterMissingClosingDelimiter(t *testing.T) {
	data := []byte("---\nid: abc\nsymptom_signature: sig\n\nno closing delimiter here\n")
	if _, err := parseFrontmatter(data); err == nil {
		t.Fatal("expected error for missing closing delimiter, got nil")
	}
}
