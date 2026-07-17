package journal

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/provider"
)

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

func sampleContext() model.FailureContext {
	return model.FailureContext{
		ErrorClass:    "assertion failure",
		AffectedFiles: []string{"foo_test.go"},
		Stderr:        "--- FAIL: TestFoo\n    foo_test.go:12: expected 1, got 2",
	}
}

func TestBuildSignatureSuccess(t *testing.T) {
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"signature":"assertion failure in foo_test.go"}`}, nil
	}}
	sig, ok := buildSignature(context.Background(), cheap, sampleContext())
	if !ok || sig != "assertion failure in foo_test.go" {
		t.Fatalf("buildSignature = %q, %v; want the signature, true", sig, ok)
	}
	if cheap.calls != 1 {
		t.Fatalf("calls = %d, want 1", cheap.calls)
	}
}

func TestBuildSignatureTolerantParsing(t *testing.T) {
	fenced := "Sure:\n```json\n{\"signature\": \"timeout waiting on db in store.go\"}\n```\nHope that helps."
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: fenced}, nil
	}}
	sig, ok := buildSignature(context.Background(), cheap, sampleContext())
	if !ok || sig != "timeout waiting on db in store.go" {
		t.Fatalf("fenced signature not parsed: %q, %v", sig, ok)
	}
}

func TestBuildSignatureDegradesOnError(t *testing.T) {
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{}, errors.New("vendor unavailable")
	}}
	if sig, ok := buildSignature(context.Background(), cheap, sampleContext()); ok || sig != "" {
		t.Fatalf("a failing cheap call must degrade to \"\", false; got %q, %v", sig, ok)
	}
}

func TestBuildSignatureDegradesOnGarbage(t *testing.T) {
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: "no json here at all"}, nil
	}}
	if sig, ok := buildSignature(context.Background(), cheap, sampleContext()); ok || sig != "" {
		t.Fatalf("unparsable reply must degrade to \"\", false; got %q, %v", sig, ok)
	}
}

func TestBuildSignatureEmptySignature(t *testing.T) {
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"signature":""}`}, nil
	}}
	if sig, ok := buildSignature(context.Background(), cheap, sampleContext()); ok || sig != "" {
		t.Fatalf("an empty signature must degrade to \"\", false; got %q, %v", sig, ok)
	}
}

func TestBuildSignatureEmptyContextSkipsModel(t *testing.T) {
	cheap := &fakeCheap{}
	sig, ok := buildSignature(context.Background(), cheap, model.FailureContext{})
	if ok || sig != "" {
		t.Fatalf("empty context = %q, %v; want \"\", false", sig, ok)
	}
	if cheap.calls != 0 {
		t.Fatalf("empty context must not call the model, got %d calls", cheap.calls)
	}
}

func TestMatchSignatureFound(t *testing.T) {
	pairs := []idSig{
		{ID: "id-1", Signature: "timeout in store.go"},
		{ID: "id-2", Signature: "assertion failure in foo_test.go"},
	}
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"match":"id-2"}`}, nil
	}}
	id, ok := matchSignature(context.Background(), cheap, "assertion in foo", pairs)
	if !ok || id != "id-2" {
		t.Fatalf("matchSignature = %q, %v; want id-2, true", id, ok)
	}
	if cheap.calls != 1 {
		t.Fatalf("calls = %d, want 1", cheap.calls)
	}
}

func TestMatchSignatureNone(t *testing.T) {
	pairs := []idSig{{ID: "id-1", Signature: "timeout in store.go"}}
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"match":"none"}`}, nil
	}}
	if id, ok := matchSignature(context.Background(), cheap, "assertion in foo", pairs); ok || id != "" {
		t.Fatalf("\"none\" must yield \"\", false; got %q, %v", id, ok)
	}
}

func TestMatchSignatureHallucinatedID(t *testing.T) {
	pairs := []idSig{{ID: "id-1", Signature: "timeout in store.go"}}
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{Text: `{"match":"id-99"}`}, nil
	}}
	if id, ok := matchSignature(context.Background(), cheap, "assertion in foo", pairs); ok || id != "" {
		t.Fatalf("an id absent from pairs must yield \"\", false; got %q, %v", id, ok)
	}
}

func TestMatchSignatureEmptyPairsSkipsModel(t *testing.T) {
	cheap := &fakeCheap{}
	id, ok := matchSignature(context.Background(), cheap, "assertion in foo", nil)
	if ok || id != "" {
		t.Fatalf("empty pairs = %q, %v; want \"\", false", id, ok)
	}
	if cheap.calls != 0 {
		t.Fatalf("empty pairs must not call the model, got %d calls", cheap.calls)
	}
}

func TestMatchSignatureDegradesOnError(t *testing.T) {
	pairs := []idSig{{ID: "id-1", Signature: "timeout in store.go"}}
	cheap := &fakeCheap{fn: func(string) (provider.Response, error) {
		return provider.Response{}, errors.New("vendor unavailable")
	}}
	if id, ok := matchSignature(context.Background(), cheap, "assertion in foo", pairs); ok || id != "" {
		t.Fatalf("a failing cheap call must degrade to \"\", false; got %q, %v", id, ok)
	}
}

// *provider.Layer must satisfy CheapInvoker so the production wiring compiles.
var _ CheapInvoker = (*provider.Layer)(nil)

// The match prompt must list every pair's id so the model can only pick a real
// one; this is a lightweight guard on prompt construction.
func TestBuildMatchPromptListsIDs(t *testing.T) {
	pairs := []idSig{{ID: "id-1", Signature: "a"}, {ID: "id-2", Signature: "b"}}
	p := buildMatchPrompt("cur", pairs)
	if !strings.Contains(p, "id-1") || !strings.Contains(p, "id-2") || !strings.Contains(p, "cur") {
		t.Fatalf("match prompt missing ids or current signature:\n%s", p)
	}
}
