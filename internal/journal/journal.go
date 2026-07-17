package journal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/KirKruglov/vestigium/internal/config"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/output"
)

// gitignoreName is the ignore file kept inside .vestigium/ to toggle git-tracking
// of the journal directory.
const gitignoreName = ".gitignore"

// journalIgnoreLine is the single line SetTracking adds or removes to include or
// exclude .vestigium/journal from git. The rest of .vestigium/ stays tracked.
const journalIgnoreLine = "journal/"

// Match is the result of a journal lookup and the early-abort signal the loop
// reads: when Found is true the orchestrator stops early and shows Verdict
// (the past diagnosis) instead of running a full cycle.
type Match struct {
	Found     bool
	File      string
	Verdict   []string
	CreatedAt time.Time
}

// Write persists a completed investigation as one markdown+YAML file in
// .vestigium/journal/. It is append-only: the file name is derived from the
// entry, a new investigation is a new file, and an existing file is never
// overwritten. The workspace directory is created
// lazily on this first journal write (ARCHITECTURE.md §6). It returns the path of
// the written file.
func Write(repoRoot string, entry model.JournalEntry) (string, error) {
	if err := config.EnsureWorkspace(repoRoot); err != nil {
		return "", err
	}

	// The id is «<created_at>-<short signature hash>» and equals the file base
	// name, so frontmatter id and file name always agree.
	entry.ID = buildID(entry.Timestamp, entry.SymptomSignature)
	path := filepath.Join(config.JournalDir(repoRoot), entry.ID+".md")

	data, err := render(entry)
	if err != nil {
		return "", &output.CodedError{
			Code:    output.ExitInternal,
			Message: "cannot render the journal entry",
			Cause:   err.Error(),
		}
	}

	// O_EXCL enforces append semantics: an existing record is never rewritten.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot write the journal entry",
			Cause:   err.Error(),
		}
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return "", &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot write the journal entry",
			Cause:   err.Error(),
		}
	}
	if err := f.Close(); err != nil {
		return "", &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot write the journal entry",
			Cause:   err.Error(),
		}
	}
	return path, nil
}

// buildID composes the record identifier from the creation time and a short hash
// of the signature: the timestamp gives chronological file order, the hash keeps
// records of the same instant apart. The timestamp carries sub-second (nanosecond)
// precision so two records built in the same second with the same signature do not
// derive the same id — which O_EXCL would otherwise reject, losing a record.
func buildID(ts time.Time, signature string) string {
	sum := sha256.Sum256([]byte(signature))
	return ts.UTC().Format("20060102T150405.000000000") + "Z-" + hex.EncodeToString(sum[:])[:8]
}

// storedEntry pairs a record's search metadata with the path it was read from.
type storedEntry struct {
	meta entryMeta
	path string
}

// Search looks for a past investigation matching the current failure and, on a
// hit, returns the past diagnosis for the loop to short-circuit on. It builds the
// current signature (cheap tier), then tries an exact signature match, then one
// semantic cheap call over all past entries.
//
// It works with the existing journal directory and never creates it. Alongside
// the Match it returns the current symptom signature it built: the loop
// records that signature in the outcome even when nothing matched, so an empty
// SymptomSignature would collide record ids. The signature is therefore produced
// whenever the cheap tier is available — including for a missing or empty journal,
// where only the semantic match is skipped.
//
// A missing or empty directory yields Match{Found:false} with the built signature.
// Any cheap-tier failure — building the signature or the semantic match — degrades
// to Match{Found:false} with a nil error; when the signature build itself fails
// the returned signature is empty. An error is returned only when the journal
// directory exists but cannot be read.
func Search(ctx context.Context, repoRoot string, cheap CheapInvoker, fc model.FailureContext) (Match, string, error) {
	entries, err := loadEntries(config.JournalDir(repoRoot))
	if err != nil {
		return Match{}, "", err
	}

	// The signature is built before the empty-journal check: the loop needs it to
	// record the outcome even with nothing to match against. A failed build is the
	// cheap-model degradation path and yields an empty signature.
	current, ok := buildSignature(ctx, cheap, fc)
	if !ok {
		return Match{}, "", nil
	}
	if len(entries) == 0 {
		return Match{}, current, nil
	}

	// Fast path: an exact signature string equals a past one — no model call.
	for _, e := range entries {
		if e.meta.SymptomSignature != "" && e.meta.SymptomSignature == current {
			return hit(e), current, nil
		}
	}

	// Main path: one semantic cheap call over «id — signature» pairs.
	pairs := make([]idSig, 0, len(entries))
	for _, e := range entries {
		pairs = append(pairs, idSig{ID: e.meta.ID, Signature: e.meta.SymptomSignature})
	}
	id, ok := matchSignature(ctx, cheap, current, pairs)
	if !ok {
		return Match{}, current, nil
	}
	for _, e := range entries {
		if e.meta.ID == id {
			return hit(e), current, nil
		}
	}
	return Match{}, current, nil
}

// hit builds a positive Match from a stored entry.
func hit(e storedEntry) Match {
	return Match{
		Found:     true,
		File:      e.path,
		Verdict:   e.meta.Verdict,
		CreatedAt: e.meta.CreatedAt,
	}
}

// loadEntries reads every *.md record in dir and returns its search metadata. A
// missing directory is not an error — search simply has nothing to match. Records
// whose frontmatter does not parse are skipped: the journal is allowed to be
// noisy, one bad file must not fail the lookup. os.ReadDir returns entries
// sorted by name, so the scan order is deterministic.
func loadEntries(dir string) ([]storedEntry, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot read the journal directory",
			Cause:   err.Error(),
		}
	}

	var out []storedEntry
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, de.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, &output.CodedError{
				Code:    output.ExitEnvironment,
				Message: "cannot read a journal entry",
				Cause:   err.Error(),
			}
		}
		meta, err := parseFrontmatter(data)
		if err != nil {
			continue // noisy journal tolerated — skip an unparsable record
		}
		out = append(out, storedEntry{meta: meta, path: path})
	}
	return out, nil
}

// SetTracking honors the journal.track config key by toggling a single
// «journal/» line in .vestigium/.gitignore. With track=false the line is
// present so git ignores the journal; with track=true the line is absent so the
// journal is tracked. The rest of .vestigium/ (config.yaml
// and the .gitignore itself) stays tracked regardless. It is idempotent.
func SetTracking(repoRoot string, track bool) error {
	if err := config.EnsureWorkspace(repoRoot); err != nil {
		return err
	}
	path := filepath.Join(config.Dir(repoRoot), gitignoreName)

	lines, err := readLines(path)
	if err != nil {
		return err
	}

	has := false
	kept := lines[:0]
	for _, l := range lines {
		if strings.TrimSpace(l) == journalIgnoreLine {
			has = true
			continue // drop existing occurrences; re-added below when needed
		}
		kept = append(kept, l)
	}
	if !track {
		kept = append(kept, journalIgnoreLine)
	}

	// A write changes the file only when the journal/ line is being added
	// (track=false) or removed (it was present). With track=true and the line
	// already absent the content is identical — skip the write so the file (and
	// its mtime) stays untouched. This also covers the previously handled
	// empty-and-absent case.
	if track && !has {
		return nil
	}

	if err := writeLines(path, kept); err != nil {
		return err
	}
	return nil
}

// readLines reads path into a slice of lines, dropping a trailing empty line. A
// missing file yields an empty slice, not an error.
func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot read the .vestigium/.gitignore file",
			Cause:   err.Error(),
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	text := strings.TrimRight(string(data), "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// writeLines writes lines to path, one per line with a trailing newline. An empty
// slice writes an empty file so the .gitignore stays a tracked, present file.
func writeLines(path string, lines []string) error {
	var content string
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return &output.CodedError{
			Code:    output.ExitEnvironment,
			Message: "cannot write the .vestigium/.gitignore file",
			Cause:   err.Error(),
		}
	}
	return nil
}
