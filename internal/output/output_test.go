package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestExitCodes(t *testing.T) {
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"success", ExitSuccess, 0},
		{"internal", ExitInternal, 1},
		{"usage", ExitUsage, 2},
		{"environment", ExitEnvironment, 3},
		{"provider", ExitProvider, 4},
		{"budget", ExitBudget, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
			}
		})
	}
}

func TestMilestone(t *testing.T) {
	cases := []struct {
		name     string
		level    Level
		wantSeen bool
	}{
		{"normal emits", LevelNormal, true},
		{"verbose emits", LevelVerbose, true},
		{"quiet suppresses", LevelQuiet, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			p := New(&out, &errb, c.level, FormatText)
			p.Milestone("cycle 1")

			if got := strings.Contains(errb.String(), "cycle 1"); got != c.wantSeen {
				t.Errorf("stderr contains milestone = %v, want %v", got, c.wantSeen)
			}
			if out.Len() != 0 {
				t.Errorf("milestone leaked to stdout: %q", out.String())
			}
		})
	}
}

func TestMilestoneNotOnStdoutInJSON(t *testing.T) {
	var out, errb bytes.Buffer
	p := New(&out, &errb, LevelNormal, FormatJSON)
	p.Milestone("phase: analyze")

	if out.Len() != 0 {
		t.Errorf("milestone must not go to stdout in JSON mode: %q", out.String())
	}
	if !strings.Contains(errb.String(), "phase: analyze") {
		t.Errorf("milestone should still go to stderr in JSON mode: %q", errb.String())
	}
}

func TestVerbose(t *testing.T) {
	cases := []struct {
		name     string
		level    Level
		wantSeen bool
	}{
		{"verbose emits", LevelVerbose, true},
		{"normal suppresses", LevelNormal, false},
		{"quiet suppresses", LevelQuiet, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			p := New(&out, &errb, c.level, FormatText)
			p.Verbose("provider call: claude")

			if got := strings.Contains(errb.String(), "provider call: claude"); got != c.wantSeen {
				t.Errorf("stderr contains verbose = %v, want %v", got, c.wantSeen)
			}
		})
	}
}

func TestResultGoesToStdout(t *testing.T) {
	var out, errb bytes.Buffer
	p := New(&out, &errb, LevelNormal, FormatText)
	p.Result("verdict: solved")

	if !strings.Contains(out.String(), "verdict: solved") {
		t.Errorf("result missing from stdout: %q", out.String())
	}
	if errb.Len() != 0 {
		t.Errorf("result leaked to stderr: %q", errb.String())
	}
}

func TestErrorText(t *testing.T) {
	var out, errb bytes.Buffer
	p := New(&out, &errb, LevelNormal, FormatText)
	p.Error(&CodedError{
		Code:    ExitEnvironment,
		Message: "working directory is not a git repository",
		Cause:   ".git directory not found",
		Hint:    "run git init",
	})

	s := errb.String()
	for _, want := range []string{
		"working directory is not a git repository",
		".git directory not found",
		"run git init",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("error text missing %q in %q", want, s)
		}
	}
	if strings.Contains(s, "\x1b[") {
		t.Errorf("ANSI codes present with color off: %q", s)
	}
	if out.Len() != 0 {
		t.Errorf("error leaked to stdout: %q", out.String())
	}
}

func TestErrorTextOmitsEmptyFields(t *testing.T) {
	var out, errb bytes.Buffer
	p := New(&out, &errb, LevelNormal, FormatText)
	p.Error(&CodedError{Code: ExitUsage, Message: "unknown flag --foo"})

	s := errb.String()
	if !strings.Contains(s, "unknown flag --foo") {
		t.Errorf("message missing: %q", s)
	}
	if strings.Contains(s, "Cause") || strings.Contains(s, "Hint") {
		t.Errorf("empty cause/hint should not render: %q", s)
	}
}

func TestErrorJSON(t *testing.T) {
	var out, errb bytes.Buffer
	p := New(&out, &errb, LevelNormal, FormatJSON)
	p.Error(&CodedError{
		Code:    ExitProvider,
		Message: "provider unavailable",
		Cause:   "vendor limit reached",
		Hint:    "retry later",
	})

	if out.Len() != 0 {
		t.Errorf("error leaked to stdout in JSON mode: %q", out.String())
	}

	var got struct {
		Error struct {
			Message string `json:"message"`
			Cause   string `json:"cause"`
			Hint    string `json:"hint"`
		} `json:"error"`
	}
	if err := json.Unmarshal(errb.Bytes(), &got); err != nil {
		t.Fatalf("stderr is not valid JSON: %v (%q)", err, errb.String())
	}
	if got.Error.Message != "provider unavailable" {
		t.Errorf("message = %q", got.Error.Message)
	}
	if got.Error.Cause != "vendor limit reached" {
		t.Errorf("cause = %q", got.Error.Cause)
	}
	if got.Error.Hint != "retry later" {
		t.Errorf("hint = %q", got.Error.Hint)
	}
}

func TestErrorJSONOmitsEmptyFields(t *testing.T) {
	var out, errb bytes.Buffer
	p := New(&out, &errb, LevelNormal, FormatJSON)
	p.Error(&CodedError{Code: ExitInternal, Message: "internal error"})

	s := errb.String()
	if strings.Contains(s, "cause") || strings.Contains(s, "hint") {
		t.Errorf("empty cause/hint must be omitted from JSON: %q", s)
	}

	// Still valid JSON with the message present.
	var got map[string]map[string]string
	if err := json.Unmarshal(errb.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON: %v (%q)", err, s)
	}
	if got["error"]["message"] != "internal error" {
		t.Errorf("message = %q", got["error"]["message"])
	}
}

func TestColorEnabled(t *testing.T) {
	var buf bytes.Buffer
	if colorEnabled(&buf) {
		t.Error("colorEnabled(*bytes.Buffer) = true, want false (not a TTY)")
	}
}

func TestColorEnabledNoColorEnv(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	// Even a real terminal file must be color-off when NO_COLOR is set; a
	// buffer is enough to confirm the env short-circuit returns false.
	var buf bytes.Buffer
	if colorEnabled(&buf) {
		t.Error("colorEnabled = true with NO_COLOR set, want false")
	}
}

func TestCodedErrorError(t *testing.T) {
	cases := []struct {
		name string
		err  *CodedError
		want string
	}{
		{
			name: "all fields",
			err:  &CodedError{Message: "m", Cause: "c", Hint: "h"},
			want: "m: c: h",
		},
		{
			name: "message only",
			err:  &CodedError{Message: "m"},
			want: "m",
		},
		{
			name: "message and hint",
			err:  &CodedError{Message: "m", Hint: "h"},
			want: "m: h",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.err.Error(); got != c.want {
				t.Errorf("Error() = %q, want %q", got, c.want)
			}
		})
	}
}
