package collect

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/provider"
)

func TestParseExtractionPlainJSON(t *testing.T) {
	files, class, ok := parseExtraction(`{"affected_files":["a.go","b.go"],"error_class":"panic"}`)
	if !ok {
		t.Fatal("expected plain JSON to parse")
	}
	if strings.Join(files, ",") != "a.go,b.go" || class != "panic" {
		t.Fatalf("parsed %v / %q", files, class)
	}
}

func TestParseExtractionFenced(t *testing.T) {
	text := "```json\n{\"affected_files\": [\"x.py\"], \"error_class\": \"import error\"}\n```"
	files, class, ok := parseExtraction(text)
	if !ok {
		t.Fatal("expected fenced JSON to parse")
	}
	if len(files) != 1 || files[0] != "x.py" || class != "import error" {
		t.Fatalf("parsed %v / %q", files, class)
	}
}

func TestParseExtractionWrappedInProse(t *testing.T) {
	text := `Here is the result: {"affected_files": [], "error_class": "timeout"} — done.`
	files, class, ok := parseExtraction(text)
	if !ok {
		t.Fatal("expected embedded JSON to parse")
	}
	if len(files) != 0 || class != "timeout" {
		t.Fatalf("parsed %v / %q", files, class)
	}
}

func TestParseExtractionBracesInStrings(t *testing.T) {
	// A brace inside a string value must not close the object early.
	text := `{"affected_files": ["a{b}.go"], "error_class": "syntax {error}"}`
	files, class, ok := parseExtraction(text)
	if !ok {
		t.Fatal("expected JSON with braces in strings to parse")
	}
	if len(files) != 1 || files[0] != "a{b}.go" || class != "syntax {error}" {
		t.Fatalf("parsed %v / %q", files, class)
	}
}

func TestBuildExtractPromptTruncatesStreams(t *testing.T) {
	big := strings.Repeat("x", extractMaxStream+500)
	prompt := buildExtractPrompt(big, big)
	// Each stream is capped at extractMaxStream: the two payloads contribute at
	// most 2×cap 'x' bytes (a small margin covers the few 'x' in the fixed prompt
	// text). Without truncation both payloads (2×(cap+500)) would land in full.
	if got := strings.Count(prompt, "x"); got > 2*extractMaxStream+50 {
		t.Fatalf("streams not truncated: prompt carries %d 'x' bytes, want <= %d", got, 2*extractMaxStream+50)
	}
}

func TestParseExtractionNoJSON(t *testing.T) {
	if _, _, ok := parseExtraction("I could not determine the affected files."); ok {
		t.Fatal("expected no JSON to be reported as unparsable")
	}
}

func TestParseExtractionMalformed(t *testing.T) {
	// Balanced braces but invalid JSON body.
	if _, _, ok := parseExtraction(`{not valid json}`); ok {
		t.Fatal("expected malformed JSON to be reported as unparsable")
	}
}

func TestExtractSkipsModelOnEmptyOutput(t *testing.T) {
	cheap := &fakeCheap{}
	files, class := extract(context.Background(), cheap, "", "")
	if cheap.calls != 0 {
		t.Fatalf("empty output must not call the model, got %d calls", cheap.calls)
	}
	if files != nil || class != "" {
		t.Fatalf("expected empty extraction, got %v / %q", files, class)
	}
}

func TestExtractDegradesOnError(t *testing.T) {
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{}, errors.New("boom")
	}}
	files, class := extract(context.Background(), cheap, "out", "err")
	if files != nil || class != "" {
		t.Fatalf("expected degradation to empty, got %v / %q", files, class)
	}
}

func TestExtractDegradesOnUnparsable(t *testing.T) {
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: "no json here"}, nil
	}}
	files, class := extract(context.Background(), cheap, "out", "err")
	if files != nil || class != "" {
		t.Fatalf("expected degradation to empty, got %v / %q", files, class)
	}
}

func TestBuildExtractPromptIncludesBothStreams(t *testing.T) {
	p := buildExtractPrompt("STDOUT-MARK", "STDERR-MARK")
	if !strings.Contains(p, "STDOUT-MARK") || !strings.Contains(p, "STDERR-MARK") {
		t.Fatalf("prompt should carry both captured streams:\n%s", p)
	}
}
