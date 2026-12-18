package wire

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testParams() map[string]any {
	return map[string]any{
		"model": "test-model",
		"messages": []any{
			map[string]any{"role": "system", "content": "be brief"},
			map[string]any{"role": "user", "content": "hello"},
			map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{
				map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": `{"q":"x"}`}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "result text"},
		},
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{
			"name": "lookup", "description": "look up", "parameters": map[string]any{"type": "object", "properties": map[string]any{}},
		}}},
	}
}

func invoke(t *testing.T, protocol, responseBody string, stream bool) (map[string]any, map[string]any, *http.Request) {
	t.Helper()
	var gotReq map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotReq)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(responseBody))
	}))
	t.Cleanup(server.Close)
	resp, err := Invoke(context.Background(), server.Client(), protocol, server.URL, "secret", "", "test-model", nil, testParams(), stream)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if stream {
		return nil, nil, nil
	}
	var chat map[string]any
	if err := json.Unmarshal(body, &chat); err != nil {
		t.Fatalf("chat body: %v (%s)", err, body)
	}
	return chat, gotReq, nil
}

func TestAnthropicInvoke(t *testing.T) {
	chat, _, _ := invoke(t, ProtocolAnthropic, `{
		"content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"toolu_1","name":"lookup","input":{"q":"x"}}],
		"stop_reason":"tool_use",
		"usage":{"input_tokens":11,"output_tokens":7}
	}`, false)
	choice := chat["choices"].([]any)[0].(map[string]any)
	message := choice["message"].(map[string]any)
	if message["content"] != "hi" || choice["finish_reason"] != "tool_calls" {
		t.Fatalf("unexpected message: %v", message)
	}
	calls := message["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("tool calls = %v", calls)
	}
	usage := chat["usage"].(map[string]any)
	if usage["prompt_tokens"].(float64) != 11 || usage["completion_tokens"].(float64) != 7 {
		t.Fatalf("usage = %v", usage)
	}
}

func TestAnthropicRequestShape(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "secret" || r.Header.Get("anthropic-version") == "" {
			t.Errorf("missing anthropic auth headers: %v", r.Header)
		}
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			t.Errorf("path = %q, want /messages", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`))
	}))
	defer server.Close()
	resp, err := Invoke(context.Background(), server.Client(), "anthropic", server.URL, "secret", "", "m", nil, testParams(), false)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if payload["system"] != "be brief" {
		t.Fatalf("system = %v", payload["system"])
	}
	if payload["max_tokens"].(float64) <= 0 {
		t.Fatalf("max_tokens = %v", payload["max_tokens"])
	}
	messages := payload["messages"].([]any)
	if len(messages) < 3 {
		t.Fatalf("messages = %v", messages)
	}
	tools := payload["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["input_schema"] == nil {
		t.Fatalf("tools = %v", tools)
	}
}

func TestGeminiInvoke(t *testing.T) {
	chat, _, _ := invoke(t, ProtocolGemini, `{
		"candidates":[{"content":{"parts":[{"text":"hey"},{"functionCall":{"name":"lookup","args":{"q":"x"}}}]},"finishReason":"STOP"}],
		"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4}
	}`, false)
	message := chat["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if message["content"] != "hey" || len(message["tool_calls"].([]any)) != 1 {
		t.Fatalf("message = %v", message)
	}
	if chat["choices"].([]any)[0].(map[string]any)["finish_reason"] != "tool_calls" {
		t.Fatalf("finish = %v", chat["choices"])
	}
}

func TestGeminiRequestShape(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "secret" {
			t.Errorf("missing gemini key header")
		}
		if !strings.Contains(r.URL.Path, ":generateContent") {
			t.Errorf("path = %q", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()
	resp, err := Invoke(context.Background(), server.Client(), "gemini", server.URL+"/v1beta/openai", "secret", "", "gemini-2.5-pro", nil, testParams(), false)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if payload["systemInstruction"] == nil {
		t.Fatalf("systemInstruction missing: %v", payload)
	}
	if payload["tools"] == nil {
		t.Fatalf("tools missing: %v", payload)
	}
}

func TestResponsesInvoke(t *testing.T) {
	chat, _, _ := invoke(t, ProtocolResponses, `{
		"status":"completed",
		"output":[
			{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hey"}]},
			{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"}
		],
		"usage":{"input_tokens":5,"output_tokens":6}
	}`, false)
	choice := chat["choices"].([]any)[0].(map[string]any)
	if choice["finish_reason"] != "tool_calls" {
		t.Fatalf("finish = %v", choice["finish_reason"])
	}
	usage := chat["usage"].(map[string]any)
	if usage["total_tokens"].(float64) != 11 {
		t.Fatalf("usage = %v", usage)
	}
}

func TestResponsesRequestShape(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			t.Errorf("path = %q", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		_, _ = w.Write([]byte(`{"status":"completed","output":[]}`))
	}))
	defer server.Close()
	resp, err := Invoke(context.Background(), server.Client(), "openai-responses", server.URL, "secret", "", "m", nil, testParams(), true)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "chat.completion.chunk") {
		t.Fatalf("stream body = %s", body)
	}
	if payload["instructions"] != "be brief" {
		t.Fatalf("instructions = %v", payload["instructions"])
	}
	if payload["stream"] != false {
		t.Fatalf("apps must request a non-streamed upstream body, got %v", payload["stream"])
	}
}

func TestNormalizeProtocol(t *testing.T) {
	cases := map[string]string{
		"": ProtocolChat, "openai-chat": ProtocolChat, "responses": ProtocolResponses,
		"openai-responses": ProtocolResponses, "anthropic": ProtocolAnthropic,
		"claude": ProtocolAnthropic, "gemini": ProtocolGemini, "google": ProtocolGemini,
		"bogus": ProtocolChat,
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGeminiThinkingConfig(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"plan","thought":true},{"text":"done"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()
	params := testParams()
	params["reasoning"] = map[string]any{"effort": "medium"}
	resp, err := Invoke(context.Background(), server.Client(), "gemini", server.URL, "secret", "", "gemini-2.5-pro", nil, params, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	gen := payload["generationConfig"].(map[string]any)
	thinking := gen["thinkingConfig"].(map[string]any)
	if thinking["includeThoughts"] != true || thinking["thinkingBudget"].(float64) != 8192 {
		t.Fatalf("thinkingConfig = %v", thinking)
	}
	var chat map[string]any
	_ = json.Unmarshal(raw, &chat)
	msg := chat["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if msg["reasoning_content"] != "plan" || msg["content"] != "done" {
		t.Fatalf("message = %v", msg)
	}
}

func TestAnthropicForwardsReasoningEffort(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		_, _ = w.Write([]byte(`{"content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer server.Close()
	params := testParams()
	params["reasoning_effort"] = "low"
	resp, err := Invoke(context.Background(), server.Client(), "anthropic", server.URL, "secret", "", "claude-sonnet-4-5", nil, params, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	thinking := payload["thinking"].(map[string]any)
	if thinking["type"] != "enabled" || thinking["budget_tokens"].(float64) != 1024 {
		t.Fatalf("thinking = %v", thinking)
	}
	var chat map[string]any
	_ = json.Unmarshal(raw, &chat)
	msg := chat["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if msg["reasoning_content"] != "hmm" {
		t.Fatalf("reasoning_content = %v", msg["reasoning_content"])
	}
}

func TestResponsesForwardsReasoningAndHistory(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		_, _ = w.Write([]byte(`{"status":"completed","output":[]}`))
	}))
	defer server.Close()
	params := testParams()
	params["reasoning"] = map[string]any{"effort": "high"}
	params["messages"] = append(params["messages"].([]any), map[string]any{
		"role": "assistant", "content": "answer", "reasoning_content": "because",
	})
	resp, err := Invoke(context.Background(), server.Client(), "openai-responses", server.URL, "secret", "", "m", nil, params, false)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	reasoning := payload["reasoning"].(map[string]any)
	if reasoning["effort"] != "high" {
		t.Fatalf("reasoning = %v", reasoning)
	}
	found := false
	for _, item := range payload["input"].([]any) {
		m := item.(map[string]any)
		if m["type"] == "reasoning" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reasoning input item missing: %v", payload["input"])
	}
}
