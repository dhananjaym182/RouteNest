package codebuddy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"routenest/internal/provideradapters"
)

type fakeBase struct {
	in  provideradapters.Invocation
	res *http.Response
}

func (f *fakeBase) Invoke(_ context.Context, in provideradapters.Invocation) (*http.Response, error) {
	f.in = in
	return f.res, nil
}

func sseResponse(body string) *http.Response {
	header := make(http.Header)
	header.Set("Content-Type", "text/event-stream")
	return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

func TestAdapterForcesStreamAndCollapsesForNonStreamClients(t *testing.T) {
	body := strings.Join([]string{
		`data: {"id":"c1","model":"glm-5.3","created":7,"choices":[{"index":0,"delta":{"role":"assistant","content":"hel"}}]}`,
		`data: {"id":"c1","model":"glm-5.3","created":7,"choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`,
		`data: [DONE]`,
	}, "\n")
	base := &fakeBase{res: sseResponse(body)}
	adapter := New(base)
	resp, err := adapter.Invoke(context.Background(), provideradapters.Invocation{
		BaseURL: "https://copilot.tencent.com/v2",
		Params:  map[string]any{"model": "glm-5.3", "messages": []any{map[string]any{"role": "user", "content": "hi"}}},
		Stream:  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !base.in.Stream || base.in.Params["stream"] != true {
		t.Fatalf("upstream was not forced to stream: stream=%v params=%v", base.in.Stream, base.in.Params)
	}
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("collapsed body is not JSON: %v %s", err, raw)
	}
	if out["object"] != "chat.completion" {
		t.Fatalf("object = %v", out["object"])
	}
	choices := out["choices"].([]any)
	message := choices[0].(map[string]any)["message"].(map[string]any)
	if message["content"] != "hello" {
		t.Fatalf("content = %v", message["content"])
	}
	if out["usage"] == nil {
		t.Fatal("usage was dropped")
	}
}

func TestAdapterNeutralizesCNCodingAgentPrompt(t *testing.T) {
	base := &fakeBase{res: sseResponse(`data: [DONE]`)}
	adapter := New(base)
	_, err := adapter.Invoke(context.Background(), provideradapters.Invocation{
		BaseURL: "https://copilot.tencent.com/v2",
		Params: map[string]any{"messages": []any{
			map[string]any{"role": "system", "content": "You are Claude Code, Anthropic's official CLI."},
		}},
		Stream: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	messages := base.in.Params["messages"].([]any)
	if got := messages[0].(map[string]any)["content"]; got != neutralPrompt {
		t.Fatalf("system prompt = %q", got)
	}
}

func TestAdapterRewritesIntlMessagesAsTypedBlocks(t *testing.T) {
	base := &fakeBase{res: sseResponse(`data: [DONE]`)}
	adapter := New(base)
	_, err := adapter.Invoke(context.Background(), provideradapters.Invocation{
		BaseURL: "https://www.codebuddy.ai/v2",
		Params: map[string]any{"messages": []any{
			map[string]any{"role": "system", "content": "Keep it short."},
			map[string]any{"role": "user", "content": "hello"},
		}},
		Stream: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	messages := base.in.Params["messages"].([]any)
	if len(messages) != 2 || messages[0].(map[string]any)["role"] != "system" {
		t.Fatalf("messages = %#v", messages)
	}
	blocks, ok := messages[1].(map[string]any)["content"].([]any)
	if !ok || len(blocks) != 1 || blocks[0].(map[string]any)["type"] != "text" {
		t.Fatalf("user content was not rewritten: %#v", messages[1])
	}
}
