package provider

import "context"

// fakeRunner is a test double for runner. Set fn to program a call's outcome;
// the last call's name, args and stdin are captured for assertions. Shared by
// the claude, codex and layer tests.
type fakeRunner struct {
	fn func(name string, args []string, stdin string) (runResult, error)

	name  string
	args  []string
	stdin string
	calls int
}

func (f *fakeRunner) run(_ context.Context, name string, args []string, stdin string) (runResult, error) {
	f.name, f.args, f.stdin = name, args, stdin
	f.calls++
	if f.fn != nil {
		return f.fn(name, args, stdin)
	}
	return runResult{}, nil
}

// argsContain reports whether want appears as a standalone element of args.
func argsContain(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
