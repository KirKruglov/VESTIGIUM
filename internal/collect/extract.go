package collect

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/KirKruglov/vestigium/internal/textutil"
)

// extractMaxStream caps how much of each captured stream is fed into the
// extraction prompt: the affected files and error class live in the leading
// lines, and a full log would inflate the cheap-tier cost. The exact value is
// calibrated against real runs, mirroring the journal signature cap.
const extractMaxStream = 4000

// extraction is the wire shape the cheap tier is asked to return: the files
// implicated by the failure and a short label for its kind. The keys are fixed by
// the prompt below.
type extraction struct {
	AffectedFiles []string `json:"affected_files"`
	ErrorClass    string   `json:"error_class"`
}

// extract asks the cheap tier for affected files and an error class from the
// captured output. It is language-agnostic by design: no per-language stacktrace
// parsing, no runner is hardcoded — the model does the reading.
//
// Degradation: when both streams are empty the model is not called; when the
// call fails or the response cannot be parsed, empty fields are returned and
// collection continues — extraction never fails the collect.
func extract(ctx context.Context, cheap CheapInvoker, stdout, stderr string) ([]string, string) {
	if stdout == "" && stderr == "" {
		return nil, ""
	}
	resp, err := cheap.InvokeCheap(ctx, buildExtractPrompt(stdout, stderr))
	if err != nil {
		return nil, ""
	}
	files, class, ok := parseExtraction(resp.Text)
	if !ok {
		return nil, ""
	}
	return files, class
}

// buildExtractPrompt frames the extraction task. It carries no language- or
// runner-specific branch: the same instruction handles every kind of output.
func buildExtractPrompt(stdout, stderr string) string {
	var b strings.Builder
	b.WriteString("You extract structured metadata from the output of a failing test run.\n")
	b.WriteString("Respond with a single JSON object and nothing else, in exactly this shape:\n")
	b.WriteString(`{"affected_files": ["path/as/it/appears"], "error_class": "short label"}` + "\n")
	b.WriteString("\"affected_files\": file paths implicated by the failure, copied as they appear in the output; use an empty array when none can be identified. Do not invent paths that are not present.\n")
	b.WriteString("\"error_class\": a short, language-neutral label for the kind of failure (for example an assertion failure, a timeout, a missing dependency); use an empty string when unclear.\n")
	b.WriteString("Add no commentary.\n\n")
	b.WriteString("--- captured stdout ---\n")
	b.WriteString(textutil.TruncateStream(stdout, extractMaxStream))
	b.WriteString("\n--- captured stderr ---\n")
	b.WriteString(textutil.TruncateStream(stderr, extractMaxStream))
	b.WriteString("\n")
	return b.String()
}

// parseExtraction reads the model's reply tolerantly: the model may wrap the JSON
// object in prose or a ```json fence, so the first balanced JSON object is located
// and decoded. ok is false when no object is found or it does not decode.
func parseExtraction(text string) (files []string, class string, ok bool) {
	raw, found := textutil.FirstJSONObject(text)
	if !found {
		return nil, "", false
	}
	var e extraction
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return nil, "", false
	}
	return e.AffectedFiles, e.ErrorClass, true
}
