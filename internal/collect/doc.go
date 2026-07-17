// Package collect gathers failure context: it runs the user's test
// command (or takes a stacktrace from stdin), captures output and exit code,
// assembles git context, and extracts affected files and an error class with the
// provider's cheap tier. The output is a fully populated model.FailureContext for
// the debug loop orchestrator.
//
// The subprocess seam mirrors internal/provider and internal/git so Collect can
// be unit-tested without invoking a real test command; the git dependency is a
// narrow interface so callers can drive collection without a real repository.
package collect
