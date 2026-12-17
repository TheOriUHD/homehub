package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// AnthropicProvider speaks the Anthropic Messages API.
type AnthropicProvider struct {
	APIKey  string
	BaseURL string // default https://api.anthropic.com; overridable for tests
	Client  *http.Client
	// Web offers Anthropic's server-side web search and web fetch tools, so
	// the assistant can look things up for the person (news about what they
	// care about, opening hours, a link they sent). Anthropic runs them; their
	// results arrive in the same response.
	Web bool
}

// The server tools, current variants (dynamic filtering). max_uses keeps one
// answer from turning into an open-ended crawl.
var anthropicWebTools = []json.RawMessage{
	json.RawMessage(`{"type":"web_search_20260318","name":"web_search","max_uses":5}`),
	json.RawMessage(`{"type":"web_fetch_20260318","name":"web_fetch","max_uses":5}`),
}

// maxPauseRounds bounds how often a long server-tool turn is resumed.
const maxPauseRounds = 4

const anthropicVersion = "2023-06-01"

// cacheControl marks a content block as a prompt-cache breakpoint. Everything
// rendered before it (tools, then system, then messages, in that order) is
// stored and reused byte-for-byte on the next request that shares the prefix.
type cacheControl struct {
	Type string `json:"type"` // always "ephemeral"
}

func ephemeral() *cacheControl { return &cacheControl{Type: "ephemeral"} }

type anthropicContent struct {
	Type string `json:"type"`
	// text
	Text string `json:"text,omitempty"`
	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// tool_result
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`

	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

// anthropicSystem is a system block. The system field takes an array so a
// breakpoint can sit on the stable half of the instructions.
type anthropicSystem struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	System    []anthropicSystem  `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
	Tools     []json.RawMessage  `json:"tools,omitempty"`
}

// anthropicCitation is the part of a text block's citation the reply keeps:
// where the sentence came from.
type anthropicCitation struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

type anthropicResponse struct {
	Content    []json.RawMessage `json:"content"`
	StopReason string            `json:"stop_reason"`
	Usage      struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
		// input_tokens is the UNCACHED remainder; the two cache fields carry
		// the rest of the prompt, each billed at its own rate.
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func (p *AnthropicProvider) Chat(ctx context.Context, model string, system System, turns []Turn, tools []ToolDef) (Reply, error) {
	msgs := make([]anthropicMessage, 0, len(turns))
	for _, turn := range turns {
		if turn.Role == "assistant" && len(turn.Raw) > 0 {
			// The assistant's own blocks, verbatim: search results and their
			// encrypted content must reach the next round unchanged.
			msgs = append(msgs, anthropicMessage{Role: turn.Role, Content: turn.Raw})
			continue
		}
		var blocks []anthropicContent
		for _, res := range turn.Results {
			blocks = append(blocks, anthropicContent{
				Type: "tool_result", ToolUseID: res.ID, Content: res.Content, IsError: res.IsError,
			})
		}
		if turn.Text != "" {
			blocks = append(blocks, anthropicContent{Type: "text", Text: turn.Text})
		}
		for _, call := range turn.Calls {
			blocks = append(blocks, anthropicContent{
				Type: "tool_use", ID: call.ID, Name: call.Name, Input: call.Input,
			})
		}
		if len(blocks) == 0 {
			continue
		}
		// Breakpoint 2 — the conversation so far. Each round of the tool loop
		// resends everything before it, so marking the newest block lets the
		// next round read the whole prefix instead of reprocessing it.
		raw, err := json.Marshal(blocks)
		if err != nil {
			return Reply{}, err
		}
		msgs = append(msgs, anthropicMessage{Role: turn.Role, Content: raw})
	}
	if n := len(msgs); n > 0 && msgs[n-1].Role == "user" {
		msgs[n-1].Content = markLastBlock(msgs[n-1].Content)
	}

	// Breakpoint 1 — the stable prefix. Tools render before system, so a
	// marker on the last stable system block caches the tool definitions and
	// the instructions together. The per-user line follows it uncached; it is
	// one sentence, and keeping it out of the cached bytes is what lets every
	// user share the same entry.
	req := anthropicRequest{Model: model, MaxTokens: 8192, Messages: msgs}
	if system.Base != "" {
		req.System = append(req.System, anthropicSystem{
			Type: "text", Text: system.Base, CacheControl: ephemeral(),
		})
	}
	if system.Context != "" {
		req.System = append(req.System, anthropicSystem{Type: "text", Text: system.Context})
	}
	for _, tool := range tools {
		raw, err := json.Marshal(anthropicTool{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema})
		if err != nil {
			return Reply{}, err
		}
		req.Tools = append(req.Tools, raw)
	}
	if p.Web {
		req.Tools = append(req.Tools, anthropicWebTools...)
	}

	var out Reply
	var assistant []json.RawMessage // this turn's blocks, across pause rounds
	sources := map[string]string{}
	var sourceOrder []string
	prevType := ""
	for round := 0; ; round++ {
		parsed, err := p.post(ctx, req)
		if err != nil {
			return Reply{}, err
		}
		out.Usage.Add(Usage{
			InputTokens:      parsed.Usage.InputTokens,
			OutputTokens:     parsed.Usage.OutputTokens,
			CacheReadTokens:  parsed.Usage.CacheReadInputTokens,
			CacheWriteTokens: parsed.Usage.CacheCreationInputTokens,
		})
		assistant = append(assistant, parsed.Content...)
		for _, raw := range parsed.Content {
			var block struct {
				Type      string              `json:"type"`
				Text      string              `json:"text"`
				ID        string              `json:"id"`
				Name      string              `json:"name"`
				Input     json.RawMessage     `json:"input"`
				Citations []anthropicCitation `json:"citations"`
			}
			if json.Unmarshal(raw, &block) != nil {
				continue
			}
			prev := prevType
			prevType = block.Type
			switch block.Type {
			case "text":
				// Citations split one paragraph into several text blocks,
				// which join as they are; text resumed after a search
				// starts a new paragraph.
				if out.Text != "" && prev != "text" {
					out.Text += "\n\n"
				}
				out.Text += block.Text
				for _, c := range block.Citations {
					if c.URL == "" {
						continue
					}
					if _, seen := sources[c.URL]; !seen {
						sourceOrder = append(sourceOrder, c.URL)
					}
					if sources[c.URL] == "" {
						sources[c.URL] = c.Title
					}
				}
			case "tool_use":
				out.Calls = append(out.Calls, ToolCall{ID: block.ID, Name: block.Name, Input: block.Input})
			}
		}
		// A long server-tool turn pauses; sending the assistant content
		// back as it stands lets the model carry on where it stopped.
		if parsed.StopReason != "pause_turn" || round >= maxPauseRounds {
			break
		}
		content, err := json.Marshal(assistant)
		if err != nil {
			return Reply{}, err
		}
		req.Messages = append(msgs, anthropicMessage{Role: "assistant", Content: content})
	}
	out.Text = strings.TrimSpace(out.Text)
	if len(sourceOrder) > 0 && len(out.Calls) == 0 {
		out.Text += "\n\n" + formatSources(sourceOrder, sources)
	}
	if p.Web {
		if raw, err := json.Marshal(stripCacheMarks(assistant)); err == nil {
			out.Raw = raw
		}
	}
	return out, nil
}

// post sends one Messages request.
func (p *AnthropicProvider) post(ctx context.Context, req anthropicRequest) (*anthropicResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	base := p.BaseURL
	if base == "" {
		base = "https://api.anthropic.com"
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", p.APIKey)
	httpReq.Header.Set("anthropic-version", anthropicVersion)

	client := p.Client
	if client == nil {
		// A turn that searches the web can take a while.
		client = &http.Client{Timeout: 180 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("the AI provider could not be reached: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var parsed anthropicResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("the AI provider sent an unreadable response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		if parsed.Error != nil {
			// Surface the provider's own words — "invalid x-api-key" beats
			// a generic failure.
			return nil, fmt.Errorf("the AI provider refused the request: %s", parsed.Error.Message)
		}
		return nil, fmt.Errorf("the AI provider returned HTTP %d", resp.StatusCode)
	}
	return &parsed, nil
}

// markLastBlock puts a cache breakpoint on the last block of a message.
func markLastBlock(content json.RawMessage) json.RawMessage {
	var blocks []map[string]any
	if json.Unmarshal(content, &blocks) != nil || len(blocks) == 0 {
		return content
	}
	blocks[len(blocks)-1]["cache_control"] = ephemeral()
	out, err := json.Marshal(blocks)
	if err != nil {
		return content
	}
	return out
}

// stripCacheMarks drops cache_control from blocks about to be stored, so a
// later request never carries more than its own breakpoints.
func stripCacheMarks(blocks []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(blocks))
	for _, b := range blocks {
		var m map[string]json.RawMessage
		if json.Unmarshal(b, &m) == nil {
			if _, ok := m["cache_control"]; ok {
				delete(m, "cache_control")
				if nb, err := json.Marshal(m); err == nil {
					b = nb
				}
			}
		}
		out = append(out, b)
	}
	return out
}

// formatSources lists the pages an answer cited, as markdown links (the
// web and app render them; Telegram shows them as plain text links).
func formatSources(order []string, titles map[string]string) string {
	if len(order) > 4 {
		order = order[:4]
	}
	var b strings.Builder
	for i, u := range order {
		title := strings.TrimSpace(titles[u])
		if title == "" {
			title = u
		}
		title = strings.NewReplacer("[", "(", "]", ")").Replace(title)
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "[%s](%s)", title, u)
	}
	return b.String()
}
