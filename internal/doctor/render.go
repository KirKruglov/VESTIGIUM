package doctor

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Render turns a Report into the stdout string in the active format. Text mode
// carries human-readable glyphs and fix hints; JSON carries the machine-stable
// status value.
func Render(r Report, jsonMode bool) string {
	if jsonMode {
		return renderJSON(r)
	}
	return renderText(r)
}

// statusLabel maps a Check to its machine-stable status string, shared by both
// renderers: passed|missing|not_responding|warning|failed.
func statusLabel(c Check) string {
	switch c.Outcome {
	case OutcomePass:
		return "passed"
	case OutcomeMissing:
		return "missing"
	case OutcomeNotResponding:
		return "not_responding"
	case OutcomeNotRepo:
		if c.Critical {
			return "failed"
		}
		return "warning"
	default:
		return "failed"
	}
}

// glyph selects the leading marker for a check by severity: [ok] for a pass,
// [fail] for a critical non-pass, [warn] for a tolerated non-pass.
func glyph(c Check) string {
	if c.Passed() {
		return "[ok]"
	}
	if c.Critical {
		return "[fail]"
	}
	return "[warn]"
}

func renderText(r Report) string {
	var b strings.Builder
	b.WriteString("Environment check:\n")
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "%s %s: %s", glyph(c), c.Name, statusLabel(c))
		if c.Passed() && c.Detail != "" {
			fmt.Fprintf(&b, " (%s)", c.Detail)
		}
		b.WriteString("\n")
		if !c.Passed() && c.Instruction != "" {
			fmt.Fprintf(&b, "  Fix: %s\n", c.Instruction)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// jsonCheck is the wire shape for one check. Empty instruction and detail are
// omitted.
type jsonCheck struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Instruction string `json:"instruction,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

// jsonReport is the wire shape for FormatJSON.
type jsonReport struct {
	Checks []jsonCheck `json:"checks"`
	OK     bool        `json:"ok"`
}

func renderJSON(r Report) string {
	jr := jsonReport{OK: r.OK()}
	for _, c := range r.Checks {
		jr.Checks = append(jr.Checks, jsonCheck{
			Name:        c.Name,
			Status:      statusLabel(c),
			Instruction: c.Instruction,
			Detail:      c.Detail,
		})
	}
	// Marshal cannot fail for these plain fields.
	b, _ := json.MarshalIndent(jr, "", "  ")
	return string(b)
}
