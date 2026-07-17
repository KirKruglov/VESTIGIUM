package output

import (
	"io"
	"os"
)

// Minimal ANSI codes. Color carries only accent; the full meaning must read in
// monochrome, so nothing here encodes meaning by color alone.
const (
	colorReset = "\x1b[0m"
	colorRed   = "\x1b[31m"
)

// colorize wraps text in an ANSI color and a reset.
func colorize(text, code string) string {
	return code + text + colorReset
}

// colorEnabled reports whether color should be used for w. Color is on only
// when w is a real terminal (a *os.File in character-device mode) and the
// NO_COLOR environment variable is unset or empty. A pipe, redirect or
// in-memory buffer is not a TTY, so color is off.
func colorEnabled(w io.Writer) bool {
	if v := os.Getenv("NO_COLOR"); v != "" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
