package output

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CodedError is a user-facing failure carrying an exit code and the three
// fields of the unified error format: what failed, why (when known), and a hint
// (when applicable). It carries no stack traces or internals.
type CodedError struct {
	Code    int    // exit code from the table above
	Message string // what failed (required)
	Cause   string // why, when known (optional)
	Hint    string // how to fix it (optional)
}

// Error combines the non-empty fields into a single line so a CodedError reads
// sensibly when handled as a plain error.
func (e *CodedError) Error() string {
	parts := make([]string, 0, 3)
	if e.Message != "" {
		parts = append(parts, e.Message)
	}
	if e.Cause != "" {
		parts = append(parts, e.Cause)
	}
	if e.Hint != "" {
		parts = append(parts, e.Hint)
	}
	return strings.Join(parts, ": ")
}

// jsonError is the wire shape for FormatJSON errors. Empty cause and hint are
// omitted.
type jsonError struct {
	Message string `json:"message"`
	Cause   string `json:"cause,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// Error writes a CodedError to stderr in the active format. In text
// mode the fields render on separate lines with a colored label when color is
// on; in JSON mode they serialize under an "error" object with empty fields
// omitted.
func (p *Printer) Error(e *CodedError) {
	if p.format == FormatJSON {
		payload := struct {
			Error jsonError `json:"error"`
		}{Error: jsonError{Message: e.Message, Cause: e.Cause, Hint: e.Hint}}
		// Marshal cannot fail for these plain string fields.
		b, _ := json.Marshal(payload)
		_, _ = fmt.Fprintln(p.stderr, string(b))
		return
	}

	label := "Error:"
	if p.color {
		label = colorize(label, colorRed)
	}
	_, _ = fmt.Fprintf(p.stderr, "%s %s\n", label, e.Message)
	if e.Cause != "" {
		_, _ = fmt.Fprintf(p.stderr, "  Cause: %s\n", e.Cause)
	}
	if e.Hint != "" {
		_, _ = fmt.Fprintf(p.stderr, "  Hint: %s\n", e.Hint)
	}
}
