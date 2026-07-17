package textutil

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFirstJSONObject(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{"plain object", `{"a":1}`, `{"a":1}`, true},
		{"wrapped in prose", "sure:\n```json\n{\"a\":1}\n```", `{"a":1}`, true},
		{"nested braces", `{"a":{"b":2}}x`, `{"a":{"b":2}}`, true},
		{"brace inside string", `{"a":"}{"}`, `{"a":"}{"}`, true},
		{"escaped quote inside string", `{"a":"\"}"}`, `{"a":"\"}"}`, true},
		{"no object", "no json here", "", false},
		{"unbalanced", `{"a":1`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FirstJSONObject(tc.in)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("FirstJSONObject(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestTruncateStream(t *testing.T) {
	if got := TruncateStream("short", 100); got != "short" {
		t.Fatalf("under cap = %q, want unchanged", got)
	}
	if got := TruncateStream("abcdef", 3); got != "abc" {
		t.Fatalf("ascii cut = %q, want abc", got)
	}
	if got := TruncateStream("x", 0); got != "" {
		t.Fatalf("zero cap = %q, want empty", got)
	}
	if got := TruncateStream("x", -1); got != "" {
		t.Fatalf("negative cap = %q, want empty", got)
	}
}

// TestTruncateStreamRuneBoundary cuts in the middle of a multibyte rune and
// asserts the result is valid UTF-8 and no longer than the cap.
func TestTruncateStreamRuneBoundary(t *testing.T) {
	// "ы" is 2 bytes in UTF-8; a string of them lets the cap land mid-rune.
	s := strings.Repeat("ы", 10) // 20 bytes
	for max := 1; max <= 20; max++ {
		got := TruncateStream(s, max)
		if len(got) > max {
			t.Fatalf("max=%d: len=%d exceeds cap", max, len(got))
		}
		if !utf8.ValidString(got) {
			t.Fatalf("max=%d: result %q is not valid UTF-8", max, got)
		}
	}
}
