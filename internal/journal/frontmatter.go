package journal

import (
	"bytes"
	"fmt"
	"time"

	"github.com/KirKruglov/vestigium/internal/model"
	"gopkg.in/yaml.v3"
)

// frontmatter is the YAML head of a journal file. The field order is fixed:
// yaml.v3 Marshal emits keys in declaration order, and the on-disk layout is
// part of the record format. Keys are snake_case.
type frontmatter struct {
	ID               string         `yaml:"id"`
	CreatedAt        time.Time      `yaml:"created_at"`
	SymptomSignature string         `yaml:"symptom_signature"`
	ErrorClass       string         `yaml:"error_class"`
	AffectedFiles    []string       `yaml:"affected_files"`
	ModelRoles       modelRolesYAML `yaml:"model_roles"`
	Cycles           int            `yaml:"cycles"`
	Status           string         `yaml:"status"`
	Verdict          []string       `yaml:"verdict"`
}

// modelRolesYAML records the vendor bound to each debate role.
type modelRolesYAML struct {
	A string `yaml:"a"`
	B string `yaml:"b"`
}

// render serializes a journal entry into a complete markdown file: the YAML
// frontmatter block delimited by --- lines, followed by four body sections.
func render(entry model.JournalEntry) ([]byte, error) {
	fm := frontmatter{
		ID:               entry.ID,
		CreatedAt:        entry.Timestamp,
		SymptomSignature: entry.SymptomSignature,
		ErrorClass:       entry.ErrorClass,
		AffectedFiles:    entry.AffectedFiles,
		ModelRoles:       modelRolesYAML{A: entry.ModelRoles.A, B: entry.ModelRoles.B},
		Cycles:           entry.CycleCount,
		Status:           string(entry.Status),
		Verdict:          entry.FinalVerdict,
	}

	head, err := yaml.Marshal(fm)
	if err != nil {
		return nil, fmt.Errorf("marshal frontmatter: %w", err)
	}

	var b bytes.Buffer
	b.WriteString("---\n")
	b.Write(head)
	b.WriteString("---\n\n")
	writeSection(&b, "Failure context", entry.FailureSummary)
	writeSection(&b, "Analysis", entry.AnalysisTrace)
	writeSection(&b, "Experiments", entry.Experiments)
	writeSection(&b, "Diagnosis", entry.Diagnosis)
	return b.Bytes(), nil
}

// writeSection appends one markdown section: a level-2 heading, a blank line,
// the content, and a trailing blank line.
func writeSection(b *bytes.Buffer, title, content string) {
	b.WriteString("## ")
	b.WriteString(title)
	b.WriteString("\n\n")
	b.WriteString(content)
	b.WriteString("\n\n")
}

// entryMeta is the subset of a record's frontmatter used by search: identity,
// signature, verdict and creation time. The body is not parsed.
type entryMeta struct {
	ID               string
	SymptomSignature string
	Verdict          []string
	CreatedAt        time.Time
}

// metaYAML mirrors the frontmatter keys read back during search.
type metaYAML struct {
	ID               string    `yaml:"id"`
	SymptomSignature string    `yaml:"symptom_signature"`
	Verdict          []string  `yaml:"verdict"`
	CreatedAt        time.Time `yaml:"created_at"`
}

// parseFrontmatter extracts the YAML block delimited by the first two --- lines
// of a journal file and decodes the search metadata. The body is ignored. It
// returns an error when either delimiter is missing or the YAML does not decode.
func parseFrontmatter(data []byte) (entryMeta, error) {
	const delim = "---"

	lines := bytes.Split(data, []byte("\n"))
	if len(lines) == 0 || string(bytes.TrimRight(lines[0], "\r")) != delim {
		return entryMeta{}, fmt.Errorf("frontmatter: missing opening delimiter")
	}

	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if string(bytes.TrimRight(lines[i], "\r")) == delim {
			closeIdx = i
			break
		}
	}
	if closeIdx == -1 {
		return entryMeta{}, fmt.Errorf("frontmatter: missing closing delimiter")
	}

	block := bytes.Join(lines[1:closeIdx], []byte("\n"))

	var m metaYAML
	if err := yaml.Unmarshal(block, &m); err != nil {
		return entryMeta{}, fmt.Errorf("frontmatter: %w", err)
	}

	// metaYAML and entryMeta have identical fields; only the yaml tags differ, so a
	// direct struct conversion is safe and avoids restating each field.
	return entryMeta(m), nil
}
