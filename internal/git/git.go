// Package git is a thin wrapper over the git CLI: repository-root detection and
// the read-only context queries (recent commits, working-tree diff, blame) that
// failure collection needs. Root detection is also used to place
// .vestigium/ at the repository root (ARCHITECTURE.md §6).
//
// A git repository is required; commands run with the repository root as their
// working directory. The subprocess seam mirrors internal/provider so callers
// can unit-test without a real git binary.
package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/KirKruglov/vestigium/internal/output"
)

// runResult is the outcome of one git run. A non-zero exitCode is carried with a
// nil error so the caller can interpret it (e.g. blame of an untracked file);
// err is set only when git could not run to completion (binary missing, killed).
type runResult struct {
	stdout   string
	stderr   string
	exitCode int
}

// runner abstracts git subprocess execution so the package can be unit-tested
// without a real git binary (the seam mirrors internal/provider).
type runner interface {
	run(ctx context.Context, dir string, args ...string) (runResult, error)
}

// execRunner is the real runner backed by os/exec, invoking the git binary in
// the given directory.
type execRunner struct{}

func (execRunner) run(ctx context.Context, dir string, args ...string) (runResult, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := runResult{stdout: stdout.String(), stderr: stderr.String()}
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.exitCode = exitErr.ExitCode()
			return res, nil
		}
		return res, err
	}
	return res, nil
}

// Repo is a handle to a git repository rooted at Root(). All queries run with the
// root as their working directory.
type Repo struct {
	root string
	r    runner
}

// Open detects the git repository containing dir and returns a handle to it. It
// fails with an environment error (exit code 3) when dir is not inside a git
// repository or git is unavailable.
func Open(ctx context.Context, dir string) (*Repo, error) {
	return openWith(ctx, dir, execRunner{})
}

// openWith is the injection seam: it detects the root over an arbitrary runner so
// tests drive the package without a real git binary.
func openWith(ctx context.Context, dir string, r runner) (*Repo, error) {
	res, err := r.run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errNotRepo(err.Error())
	}
	if res.exitCode != 0 {
		return nil, errNotRepo(strings.TrimSpace(res.stderr))
	}
	root := strings.TrimSpace(res.stdout)
	if root == "" {
		return nil, errNotRepo("git reported an empty repository root")
	}
	return &Repo{root: root, r: r}, nil
}

// Root returns the absolute path of the repository root.
func (repo *Repo) Root() string {
	return repo.root
}

// RecentCommits returns the last n commits in git's default log format. n is
// clamped to at least 1.
func (repo *Repo) RecentCommits(ctx context.Context, n int) (string, error) {
	if n < 1 {
		n = 1
	}
	res, err := repo.r.run(ctx, repo.root, "log", "-n", strconv.Itoa(n))
	if err != nil {
		return "", errQuery("git log", err.Error())
	}
	if res.exitCode != 0 {
		// A repository with no commits yet is not a collection failure: no history
		// is a valid empty context. Any other non-zero exit is a real git failure
		// (corrupt repository, bad object) and must surface rather than masquerade
		// as empty history.
		if isNoHistory(res.stderr) {
			return "", nil
		}
		return "", errQuery("git log", strings.TrimSpace(res.stderr))
	}
	return res.stdout, nil
}

// Diff returns the uncommitted working-tree changes against HEAD plus any
// untracked, non-ignored files (green-run baselines are out of scope in 0.1.0).
// git diff HEAD omits untracked files, so they are appended separately: a
// freshly added file is a common cause of a failure and would otherwise be a blind
// spot.
func (repo *Repo) Diff(ctx context.Context) (string, error) {
	res, err := repo.r.run(ctx, repo.root, "diff", "HEAD")
	if err != nil {
		return "", errQuery("git diff", err.Error())
	}
	tracked := res.stdout
	if res.exitCode != 0 {
		// No HEAD yet (fresh repository): no tracked diff, but untracked files
		// still matter. Any other non-zero exit is a real git failure and must
		// surface, not read as an empty working tree.
		if !isNoHistory(res.stderr) {
			return "", errQuery("git diff", strings.TrimSpace(res.stderr))
		}
		tracked = ""
	}

	untracked, err := repo.untrackedDiff(ctx)
	if err != nil {
		return "", err
	}
	return tracked + untracked, nil
}

// untrackedDiff returns a diff of every untracked, non-ignored file so the
// working-tree context is not blind to a freshly added one. Files are
// listed read-only with ls-files, then each is diffed against /dev/null so its
// content appears as an addition without touching the index. It is best-effort: a
// per-file failure is skipped, and an ls-files failure yields no untracked context
// rather than failing the whole diff.
func (repo *Repo) untrackedDiff(ctx context.Context) (string, error) {
	res, err := repo.r.run(ctx, repo.root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", errQuery("git ls-files", err.Error())
	}
	if res.exitCode != 0 {
		return "", nil
	}
	var out strings.Builder
	for _, file := range splitZero(res.stdout) {
		// git diff --no-index exits non-zero when the files differ — always here,
		// since /dev/null is empty — and carries the diff on stdout. Only a genuine
		// run failure (err) is worth skipping.
		r, err := repo.r.run(ctx, repo.root, "diff", "--no-index", "--", os.DevNull, file)
		if err != nil {
			continue
		}
		out.WriteString(r.stdout)
	}
	return out.String(), nil
}

// splitZero splits NUL-separated git output (-z) into non-empty fields.
func splitZero(s string) []string {
	s = strings.TrimRight(s, "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

// Blame returns concatenated git blame output for the given files, each preceded
// by a path header. Files that cannot be blamed (untracked, missing) are skipped
// rather than failing the whole query; an empty list yields an empty string.
func (repo *Repo) Blame(ctx context.Context, files []string) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	var out strings.Builder
	for _, file := range files {
		// Models copy paths as they appear in stack traces, often with a trailing
		// :line or :line:col locator; strip it so git blame sees a real path.
		path := blamePath(file)
		res, err := repo.r.run(ctx, repo.root, "blame", "--", path)
		if err != nil {
			return "", errQuery("git blame", err.Error())
		}
		if res.exitCode != 0 {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		out.WriteString("# " + path + "\n")
		out.WriteString(res.stdout)
	}
	return out.String(), nil
}

// blamePath strips a trailing :line or :line:col locator that models copy from
// stack traces, so `git blame -- <file>` sees a real path. Up to two trailing
// :<digits> groups are removed; a path with no numeric locator is returned
// unchanged (a non-numeric suffix, e.g. a Windows drive "C:foo", is left intact).
func blamePath(file string) string {
	for range 2 {
		idx := strings.LastIndexByte(file, ':')
		if idx < 0 {
			break
		}
		suffix := file[idx+1:]
		if !isAllDigits(suffix) {
			break
		}
		file = file[:idx]
	}
	return file
}

// isAllDigits reports whether s is non-empty and every byte is an ASCII digit.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isNoHistory reports whether a git stderr signals the benign "repository has no
// commits yet / no HEAD" condition, as opposed to a genuine failure (corrupt
// repository, bad object) that must surface. It matches the phrasings git uses for
// an empty repository or a missing HEAD revision.
func isNoHistory(stderr string) bool {
	s := strings.ToLower(stderr)
	for _, marker := range []string{
		"does not have any commits yet",
		"unknown revision",
		"bad revision",
		"bad default revision",
		"ambiguous argument 'head'",
	} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// errNotRepo reports that collection cannot proceed without a git repository
// (ARCHITECTURE.md §6). Exit code 3 (ExitEnvironment).
func errNotRepo(cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: "not a git repository",
		Cause:   cause,
		Hint:    "run vestigium inside a git repository",
	}
}

// errQuery reports that a git query failed to run (binary missing, killed).
// Exit code 3 (ExitEnvironment).
func errQuery(what, cause string) *output.CodedError {
	return &output.CodedError{
		Code:    output.ExitEnvironment,
		Message: what + " failed",
		Cause:   cause,
	}
}
