package journal

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/provider"
	"github.com/KirKruglov/vestigium/internal/textutil"
)

// CheapInvoker is the cheap-tier model call the journal needs for building and
// matching symptom signatures. *provider.Layer satisfies it directly.
type CheapInvoker interface {
	InvokeCheap(ctx context.Context, prompt string) (provider.Response, error)
}

// sigMaxStream caps how much of each captured stream is fed into a signature
// prompt: the symptom lives in the first lines, and the cheap tier does not need
// the full log to label it.
const sigMaxStream = 4000

// signatureReply is the wire shape the cheap tier returns when asked to build a
// symptom signature. The key is fixed by buildSignaturePrompt.
type signatureReply struct {
	Signature string `json:"signature"`
}

// matchReply is the wire shape the cheap tier returns when asked to match the
// current signature against past entries: the id of the matched entry, or an
// empty string / "none" when nothing matches. The key is fixed by buildMatchPrompt.
type matchReply struct {
	Match string `json:"match"`
}

// idSig pairs a journal entry id with its stored symptom signature. It is the
// unit the semantic match is run over.
type idSig struct {
	ID        string
	Signature string
}

// buildSignature asks the cheap tier for one normalized symptom signature from
// the failure context: error class, affected files and the key output lines. It
// is language-agnostic by design — no per-runner parsing, the model
// does the reading.
//
// Degradation when the cheap tier is unavailable: when there is nothing to
// signature the model is not called; when the call fails, the response cannot be
// parsed, or the parsed signature is empty, ("", false) is returned and journal
// search is simply skipped — building a signature never fails the loop.
func buildSignature(ctx context.Context, cheap CheapInvoker, fc model.FailureContext) (string, bool) {
	if fc.ErrorClass == "" && len(fc.AffectedFiles) == 0 && fc.Stdout == "" && fc.Stderr == "" {
		return "", false
	}
	resp, err := cheap.InvokeCheap(ctx, buildSignaturePrompt(fc))
	if err != nil {
		return "", false
	}
	return parseSignature(resp.Text)
}

// buildSignaturePrompt frames the signature task. It carries no language- or
// runner-specific branch: the same instruction handles every kind of failure.
func buildSignaturePrompt(fc model.FailureContext) string {
	var b strings.Builder
	b.WriteString("You build a normalized symptom signature for a failing test run.\n")
	b.WriteString("Respond with a single JSON object and nothing else, in exactly this shape:\n")
	b.WriteString(`{"signature": "short normalized signature"}` + "\n")
	b.WriteString("\"signature\": one short, normalized line capturing the essence of the failure — the error class, the affected files and the key symptom — phrased so the same failure yields a comparable signature across runs. Do not copy raw log lines verbatim; summarize.\n")
	b.WriteString("Add no commentary.\n\n")
	b.WriteString("--- error class ---\n")
	b.WriteString(fc.ErrorClass)
	b.WriteString("\n--- affected files ---\n")
	b.WriteString(strings.Join(fc.AffectedFiles, ", "))
	b.WriteString("\n--- captured stdout ---\n")
	b.WriteString(textutil.TruncateStream(fc.Stdout, sigMaxStream))
	b.WriteString("\n--- captured stderr ---\n")
	b.WriteString(textutil.TruncateStream(fc.Stderr, sigMaxStream))
	b.WriteString("\n")
	return b.String()
}

// parseSignature reads the model's reply tolerantly: the model may wrap the JSON
// object in prose or a ```json fence, so the first balanced JSON object is
// located and decoded. ok is false when no object is found, it does not decode,
// or the signature is empty.
func parseSignature(text string) (string, bool) {
	raw, found := textutil.FirstJSONObject(text)
	if !found {
		return "", false
	}
	var r signatureReply
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return "", false
	}
	if r.Signature == "" {
		return "", false
	}
	return r.Signature, true
}

// matchSignature asks the cheap tier to find, among past entries, the one whose
// symptom matches the current signature. The match criterion is the same error
// class and the same symptom (essence and affected files), not verbatim string
// equality — the signature is not stable between runs.
//
// It returns (id, true) only when the model names a non-empty id that is not
// "none" and is actually present in pairs (a guard against a hallucinated id);
// otherwise ("", false). An empty pairs slice skips the call, and any InvokeCheap
// error degrades to ("", false) — journal search is simply skipped.
func matchSignature(ctx context.Context, cheap CheapInvoker, current string, pairs []idSig) (string, bool) {
	if len(pairs) == 0 {
		return "", false
	}
	resp, err := cheap.InvokeCheap(ctx, buildMatchPrompt(current, pairs))
	if err != nil {
		return "", false
	}
	raw, found := textutil.FirstJSONObject(resp.Text)
	if !found {
		return "", false
	}
	var r matchReply
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return "", false
	}
	if r.Match == "" || r.Match == "none" {
		return "", false
	}
	for _, p := range pairs {
		if p.ID == r.Match {
			return r.Match, true
		}
	}
	return "", false
}

// buildMatchPrompt frames the semantic match task: the current signature and the
// full list of past «id — signature» pairs. Like the other prompts it is
// language-agnostic.
func buildMatchPrompt(current string, pairs []idSig) string {
	var b strings.Builder
	b.WriteString("You match the symptom of a failing test run against a journal of past investigations.\n")
	b.WriteString("Respond with a single JSON object and nothing else, in exactly this shape:\n")
	b.WriteString(`{"match": "<id of the matching entry, or empty string if none>"}` + "\n")
	b.WriteString("A match means the same error class and the same symptom — the essence of the failure and the affected files — not a verbatim equal string; the signature is not stable between runs.\n")
	b.WriteString("Use exactly one of the ids listed below, or an empty string when none matches. Do not invent an id.\n")
	b.WriteString("Add no commentary.\n\n")
	b.WriteString("--- current signature ---\n")
	b.WriteString(current)
	b.WriteString("\n--- past entries (id — symptom_signature) ---\n")
	for _, p := range pairs {
		b.WriteString(p.ID)
		b.WriteString(" — ")
		b.WriteString(p.Signature)
		b.WriteString("\n")
	}
	return b.String()
}
