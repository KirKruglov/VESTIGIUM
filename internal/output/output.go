package output

import (
	"fmt"
	"io"
)

// Exit codes. Single source of truth. Every command draws from this table;
// features do not define their own.
const (
	ExitSuccess     = 0 // command completed; for debug — a verdict or a journal match
	ExitInternal    = 1 // internal error: a bug or an unforeseen failure
	ExitUsage       = 2 // usage error: unknown flag, malformed config
	ExitEnvironment = 3 // environment error: a critical check failed
	ExitProvider    = 4 // provider layer failed during the loop
	ExitBudget      = 5 // stopped on budget exhaustion without a verdict
)

// Level selects verbosity. The three levels are mutually exclusive.
type Level int

const (
	LevelNormal  Level = iota // result + key loop milestones on stderr
	LevelVerbose              // additionally: provider calls, hypotheses, experiments
	LevelQuiet                // result and errors only; milestones suppressed
)

// Format selects the presentation mode.
type Format int

const (
	FormatText Format = iota // human-readable, the default
	FormatJSON               // machine-readable, via --output-format json
)

// Printer holds the output streams and the resolved level, format and color
// decision. Construct it once with New and pass it down.
type Printer struct {
	stdout io.Writer
	stderr io.Writer
	level  Level
	format Format
	color  bool
}

// New builds a Printer. The color decision is made once here: color is enabled
// only when stderr is a TTY and NO_COLOR is unset.
func New(stdout, stderr io.Writer, level Level, format Format) *Printer {
	return &Printer{
		stdout: stdout,
		stderr: stderr,
		level:  level,
		format: format,
		color:  colorEnabled(stderr),
	}
}

// Result writes the primary command result to stdout. A script reads stdout
// and the exit code.
func (p *Printer) Result(text string) {
	_, _ = fmt.Fprintln(p.stdout, text)
}

// Milestone writes a key loop milestone to stderr. It is suppressed under
// LevelQuiet. Milestones never go to stdout, including in JSON mode, so
// progress does not pollute the machine-readable result.
func (p *Printer) Milestone(text string) {
	if p.level == LevelQuiet {
		return
	}
	_, _ = fmt.Fprintln(p.stderr, text)
}

// Verbose writes extra diagnostic detail to stderr, only under LevelVerbose.
func (p *Printer) Verbose(text string) {
	if p.level != LevelVerbose {
		return
	}
	_, _ = fmt.Fprintln(p.stderr, text)
}
