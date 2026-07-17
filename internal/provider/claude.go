package provider

import (
	"context"
	"encoding/json"
)

// claudeCheapModel is the alias passed as --model for TierCheap. An empty value
// disables the flag and falls back to the vendor default.
const claudeCheapModel = "haiku"

// claudeProvider wraps the official `claude` CLI as a read-only headless
// subprocess. It satisfies Provider.
type claudeProvider struct {
	r runner
}

// newClaudeProvider builds a claudeProvider over the given runner. The runner is
// injected so the wrapper can be unit-tested without invoking the real CLI.
func newClaudeProvider(r runner) *claudeProvider {
	return &claudeProvider{r: r}
}

// Vendor reports the vendor key used in config and role assignment.
func (c *claudeProvider) Vendor() string { return "claude" }

// claudeResult mirrors the object emitted by `claude --output-format json`
// (snapshot July 2026). Parsing is tolerant: unknown fields are ignored, since
// the vendor may extend or reshape the envelope between CLI versions.
type claudeResult struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

// Invoke runs one headless `claude` call with read-only tools and parses the
// JSON envelope into a Response. The prompt is fed over stdin, never as an
// argument. Any failure to reach or read the vendor maps to a code-4 CodedError.
func (c *claudeProvider) Invoke(ctx context.Context, req Request) (Response, error) {
	// Base arguments: headless, JSON envelope, read-only tools only.
	//
	// --allowedTools alone does NOT keep the call read-only: it is an allow-list
	// added to the user's ambient settings, so a settings.json that permits Write
	// still lets the model touch the working tree.
	// --setting-sources "" loads none of the user/project/local settings, making
	// this allow-list the sole permission authority, so anything outside
	// Read,Grep,Glob (Write, Edit, Bash) is denied. It also keeps repo-local
	// agent config (CLAUDE.md / AGENTS.md) out of the sub-agent, keeping the
	// invocation isolated and reproducible (ARCHITECTURE.md §6).
	args := []string{
		"-p",
		"--output-format", "json",
		"--allowedTools", "Read,Grep,Glob",
		"--setting-sources", "",
	}
	// TierReasoning uses the vendor default model (no flag). TierCheap adds the
	// cheap alias unless it is empty, in which case it falls back to the default.
	if req.Tier == TierCheap && claudeCheapModel != "" {
		args = append(args, "--model", claudeCheapModel)
	}

	res, err := c.r.run(ctx, "claude", args, req.Prompt)
	if e := classify("claude", err, res); e != nil {
		return Response{}, e
	}

	var parsed claudeResult
	if err := json.Unmarshal(res.stdout, &parsed); err != nil {
		return Response{}, errBadResponse("claude", err.Error())
	}
	if parsed.IsError {
		if looksLikeLimit(parsed.Result) {
			return Response{}, errLimit("claude")
		}
		return Response{}, errUnavailable("claude", parsed.Result)
	}

	return Response{Text: parsed.Result}, nil
}
