// Package textutil holds small text helpers shared by the packages that build
// prompts from and parse replies of the model layer: tolerant JSON extraction
// and UTF-8-safe stream truncation. Both were duplicated across collect, journal
// and analyze; they live here so the tolerant scanner and the truncation rule
// have a single definition.
package textutil

import (
	"strings"
	"unicode/utf8"
)

// FirstJSONObject returns the first balanced {…} span in text, honoring quoted
// strings and escapes so braces inside string values do not throw off the depth
// count. It returns false when no balanced object is present. Model replies may
// wrap the JSON object in prose or a ```json fence, so callers scan for it rather
// than decoding the whole reply.
func FirstJSONObject(text string) (string, bool) {
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return "", false
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		c := text[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return text[start : i+1], true
			}
		}
	}
	return "", false
}

// TruncateStream bounds s to max bytes so a large log does not dominate a prompt;
// the symptom of a failure lives in its leading lines. The cut is made on a UTF-8
// rune boundary: it walks back from max past any trailing continuation bytes so a
// multibyte rune is never split, keeping the result valid UTF-8 and no longer than
// max bytes. A non-positive max yields the empty string.
func TruncateStream(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	end := max
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
