package provider

import (
	"context"
	"encoding/json"
	"strings"
)

// codexCheapModel is the model passed for TierCheap. Codex exposes no distinct
// cheap alias, so the value is empty and the tier falls back to the vendor
// default (no model flag is sent).
const codexCheapModel = ""

// codexProvider wraps the official `codex` CLI as a read-only headless call.
type codexProvider struct {
	r runner
}

// newCodexProvider builds a codex wrapper over the given runner.
func newCodexProvider(r runner) *codexProvider {
	return &codexProvider{r: r}
}

// Vendor returns the vendor identifier.
func (c *codexProvider) Vendor() string { return "codex" }

// Invoke runs a single headless codex call and returns the final assistant
// message. The prompt is fed over stdin, never as an argument: `codex exec` reads
// its instructions from stdin, so a prompt beginning with '-' or '--' (a stack
// trace or file contents) is never mistaken for a flag. The subprocess runs
// sandboxed read-only with machine-readable JSON Lines output (flags verified
// against `codex exec --help`).
func (c *codexProvider) Invoke(ctx context.Context, req Request) (Response, error) {
	args := []string{"exec", "--json", "--sandbox", "read-only", "--color", "never"}

	// Tier maps to model selection: reasoning uses the vendor default (no flag);
	// cheap falls back to the default too, since codex has no cheap alias.
	if req.Tier == TierCheap && codexCheapModel != "" {
		args = append(args, "-m", codexCheapModel)
	}

	res, err := c.r.run(ctx, "codex", args, req.Prompt)
	if e := classify("codex", err, res); e != nil {
		return Response{}, e
	}

	text := parseCodexOutput(res.stdout)
	if text == "" {
		return Response{}, errBadResponse("codex", "no agent message in output")
	}
	return Response{Text: text}, nil
}

// codexEvent is a tolerant view over a single JSON Lines event emitted by
// `codex exec --json`. The exact event schema is not pinned: CLI versions change
// the shape, so the wrapper matches several documented forms and ignores
// everything else.
type codexEvent struct {
	Type string `json:"type"`

	// Form 1: {"type":"item.completed","item":{"type":"agent_message","text":...}}
	Item *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`

	// Form 2: {"msg":{"type":"agent_message","message":...}}
	Msg *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"msg"`

	// Form 3: {"type":"message","role":"assistant","content":[{"type":"text",...}]}
	Role    string `json:"role"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// parseCodexOutput walks the JSON Lines stream and returns the last non-empty
// assistant text found across the supported event forms. Blank or unparsable
// lines are skipped. An empty return means no agent message was present.
func parseCodexOutput(stdout []byte) string {
	var last string
	for _, line := range strings.Split(string(stdout), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		var ev codexEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}

		if text := codexEventText(ev); text != "" {
			last = text
		}
	}
	return last
}

// codexEventText extracts the assistant text carried by one event, trying each
// supported form in turn and returning the first non-empty match.
func codexEventText(ev codexEvent) string {
	// Form 1: item.completed carrying an agent_message item.
	if ev.Item != nil && ev.Item.Type == "agent_message" && ev.Item.Text != "" {
		return ev.Item.Text
	}
	// Form 2: msg wrapper with an agent_message.
	if ev.Msg != nil && ev.Msg.Type == "agent_message" && ev.Msg.Message != "" {
		return ev.Msg.Message
	}
	// Form 3: an assistant message with text content blocks.
	if ev.Type == "message" && ev.Role == "assistant" {
		var b strings.Builder
		for _, block := range ev.Content {
			if block.Type == "text" {
				b.WriteString(block.Text)
			}
		}
		if b.Len() > 0 {
			return b.String()
		}
	}
	return ""
}

// codexProvider satisfies Provider.
var _ Provider = (*codexProvider)(nil)
