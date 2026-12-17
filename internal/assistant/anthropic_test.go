package assistant

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnthropicRequestShapeAndParse(t *testing.T) {
	var got anthropicRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") == "" {
			t.Errorf("auth headers missing: %v", r.Header)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("request not JSON: %v", err)
		}
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"checking"},{"type":"tool_use","id":"t1","name":"list_systems","input":{}}],"stop_reason":"tool_use"}`))
	}))
	defer srv.Close()

	p := &AnthropicProvider{APIKey: "k", BaseURL: srv.URL}
	turns := []Turn{
		{Role: "user", Text: "status?"},
		{Role: "assistant", Text: "looking", Calls: []ToolCall{{ID: "a", Name: "x", Input: json.RawMessage(`{}`)}}},
		{Role: "user", Results: []ToolResult{{ID: "a", Content: "[]"}}},
	}
	reply, err := p.Chat(context.Background(), "model-x", System{Base: "sys"}, turns, []ToolDef{{Name: "list_systems", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "model-x" || len(got.System) == 0 || got.System[0].Text != "sys" ||
		len(got.Messages) != 3 || len(got.Tools) != 1 {
		t.Fatalf("request shape wrong: %+v", got)
	}
	// tool_result must precede any text in its user message per API contract
	if b := blocksOf(t, got.Messages[2]); b[0].Type != "tool_result" || b[0].ToolUseID != "a" {
		t.Fatalf("tool_result block wrong: %+v", got.Messages[2])
	}
	if reply.Text != "checking" || len(reply.Calls) != 1 || reply.Calls[0].Name != "list_systems" {
		t.Fatalf("parse wrong: %+v", reply)
	}
}

func TestAnthropicErrorSurfacesProviderMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`))
	}))
	defer srv.Close()
	p := &AnthropicProvider{APIKey: "bad", BaseURL: srv.URL}
	_, err := p.Chat(context.Background(), "m", System{Base: ""}, []Turn{{Role: "user", Text: "hi"}}, nil)
	if err == nil || !contains(err.Error(), "invalid x-api-key") {
		t.Fatalf("provider error not surfaced: %v", err)
	}
}

// blocksOf decodes a request message's content blocks.
func blocksOf(t *testing.T, m anthropicMessage) []anthropicContent {
	t.Helper()
	var out []anthropicContent
	if err := json.Unmarshal(m.Content, &out); err != nil {
		t.Fatalf("message content not blocks: %v", err)
	}
	return out
}

// With web tools on, the server tools are offered, a paused turn is resumed
// with the assistant content so far, citations become source links, and the
// raw assistant blocks come back for the next round of the tool loop.
func TestAnthropicWebToolsPauseAndCitations(t *testing.T) {
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		reqs = append(reqs, body)
		if len(reqs) == 1 {
			_, _ = w.Write([]byte(`{"content":[{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"swift student challenge 2027"}},{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://developer.apple.com/swift-student-challenge/","title":"Swift Student Challenge","encrypted_content":"x"}]}],"stop_reason":"pause_turn","usage":{"input_tokens":10,"output_tokens":5}}`))
			return
		}
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"Submissions open in February.","citations":[{"type":"web_search_result_location","url":"https://developer.apple.com/swift-student-challenge/","title":"Swift Student Challenge","cited_text":"..."}]}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":7}}`))
	}))
	defer srv.Close()

	p := &AnthropicProvider{APIKey: "k", BaseURL: srv.URL, Web: true}
	reply, err := p.Chat(context.Background(), "m", System{Base: "b"}, []Turn{{Role: "user", Text: "news?"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 {
		t.Fatalf("a paused turn must be resumed once, got %d requests", len(reqs))
	}
	tools, _ := reqs[0]["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["type"] != "web_search_20260318" {
		t.Fatalf("server tools not offered: %v", tools)
	}
	msgs, _ := reqs[1]["messages"].([]any)
	if len(msgs) != 2 || msgs[1].(map[string]any)["role"] != "assistant" {
		t.Fatalf("resume must send the paused assistant content back: %v", msgs)
	}
	if !contains(reply.Text, "Submissions open in February.") ||
		!contains(reply.Text, "[Swift Student Challenge](https://developer.apple.com/swift-student-challenge/)") {
		t.Fatalf("source link missing: %q", reply.Text)
	}
	if reply.Usage.InputTokens != 30 || reply.Usage.OutputTokens != 12 {
		t.Fatalf("usage not summed over the pause: %+v", reply.Usage)
	}
	var raw []map[string]any
	if json.Unmarshal(reply.Raw, &raw) != nil || len(raw) != 3 {
		t.Fatalf("raw assistant blocks not kept: %s", reply.Raw)
	}

	// The next round replays them verbatim.
	reqs = nil
	_, err = p.Chat(context.Background(), "m", System{Base: "b"}, []Turn{
		{Role: "user", Text: "news?"},
		{Role: "assistant", Text: "x", Raw: reply.Raw},
		{Role: "user", Text: "thanks"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	msgs, _ = reqs[0]["messages"].([]any)
	content, _ := msgs[1].(map[string]any)["content"].([]any)
	if len(content) != 3 || content[1].(map[string]any)["type"] != "web_search_tool_result" {
		t.Fatalf("raw blocks not replayed: %v", content)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
