// Package wire speaks upstream chat protocols other than OpenAI chat
// completions: OpenAI Responses, Anthropic Messages and Google Gemini
// generateContent. It adapts requests from the gateway's neutral chat params
// and renders the upstream answer back as an OpenAI chat completion (or a chat
// SSE stream), so routing, retries and client protocols stay unchanged.
package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"routenest/internal/protocol/reasoning"
)

const (
	ProtocolChat       = "openai-chat"
	ProtocolResponses  = "openai-responses"
	ProtocolAnthropic  = "anthropic"
	ProtocolGemini     = "gemini"
	anthropicVersion   = "2023-06-01"
	anthropicMaxTokens = 4096
)

// Normalize maps stored values to the canonical protocol names. Anything
// unknown falls back to plain OpenAI chat.
func Normalize(protocol string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case ProtocolResponses, "responses", "openai_responses":
		return ProtocolResponses
	case ProtocolAnthropic, "anthropic-messages", "claude":
		return ProtocolAnthropic
	case ProtocolGemini, "google-gemini", "google":
		return ProtocolGemini
	default:
		return ProtocolChat
	}
}

// Supported reports whether a value names a non-chat protocol this package can
// speak.
func Supported(protocol string) bool {
	return Normalize(protocol) != ProtocolChat
}

// Invoke sends one request using the selected upstream protocol and returns a
// response shaped like an OpenAI chat completion. Upstream errors pass through
// untouched so the caller's status handling still applies. When the client
// asked for a stream, a single-shot chat SSE body is synthesised from the
// (non-streamed) upstream answer.
func Invoke(ctx context.Context, client *http.Client, protocol, baseURL, apiKey, token, model string, headers map[string]string, params map[string]any, stream bool) (*http.Response, error) {
	protocol = Normalize(protocol)
	if protocol == ProtocolChat {
		return nil, fmt.Errorf("wire: chat protocol is handled by the OpenAI-compatible adapter")
	}
	if client == nil {
		return nil, fmt.Errorf("wire: HTTP client is nil")
	}
	if token == "" {
		token = apiKey
	}
	var (
		req *http.Request
		err error
	)
	switch protocol {
	case ProtocolResponses:
		req, err = responsesRequest(ctx, baseURL, token, headers, model, params)
	case ProtocolAnthropic:
		req, err = anthropicRequest(ctx, baseURL, token, headers, model, params)
	case ProtocolGemini:
		req, err = geminiRequest(ctx, baseURL, token, headers, model, params)
	default:
		err = fmt.Errorf("wire: unsupported protocol %q", protocol)
	}
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("wire: read upstream body: %w", err)
	}
	chat, err := toChatCompletion(protocol, raw, model)
	if err != nil {
		return nil, err
	}
	if stream {
		return syntheticResponse(req, chatStreamBody(chat), "text/event-stream"), nil
	}
	payload, err := json.Marshal(chat)
	if err != nil {
		return nil, err
	}
	return syntheticResponse(req, payload, "application/json"), nil
}

func syntheticResponse(req *http.Request, body []byte, contentType string) *http.Response {
	header := http.Header{}
	header.Set("Content-Type", contentType)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     header,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    req,
	}
}

func newRequest(ctx context.Context, endpoint string, headers map[string]string, body map[string]any) (*http.Request, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for key, value := range headers {
		if value == "" {
			continue
		}
		req.Header.Set(key, value)
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// ---------------------------------------------------------------------------
// Shared chat-params helpers
// ---------------------------------------------------------------------------

func chatMessages(params map[string]any) []map[string]any {
	raw, _ := params["messages"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func textOf(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			if s, _ := m["text"].(string); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func intOf(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func chatToolCalls(message map[string]any) []map[string]any {
	raw, _ := message["tool_calls"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func toolFunction(call map[string]any) (name, arguments, id string) {
	id, _ = call["id"].(string)
	fn, _ := call["function"].(map[string]any)
	name, _ = fn["name"].(string)
	arguments, _ = fn["arguments"].(string)
	return name, arguments, id
}

func finishReason(v string) string {
	switch v {
	case "length", "max_tokens", "MAX_TOKENS":
		return "length"
	case "tool_use", "tool_calls":
		return "tool_calls"
	case "content_filter", "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT":
		return "content_filter"
	}
	return "stop"
}

func chatCompletion(model, text string, toolCalls []any, reasoning string, finish string, promptTokens, completionTokens int) map[string]any {
	message := map[string]any{"role": "assistant", "content": text}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
		if text == "" {
			message["content"] = nil
		}
	}
	if reasoning != "" {
		message["reasoning_content"] = reasoning
	}
	if finish == "" {
		if len(toolCalls) > 0 {
			finish = "tool_calls"
		} else {
			finish = "stop"
		}
	}
	return map[string]any{
		"id":      "chatcmpl-" + randomID(),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []any{map[string]any{
			"index": 0, "message": message, "finish_reason": finish,
		}},
		"usage": map[string]any{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      promptTokens + completionTokens,
		},
	}
}

// chatStreamBody renders one chat completion as a minimal SSE stream. The
// upstream call is intentionally non-streamed; clients still receive a valid
// stream they can parse.
func chatStreamBody(chat map[string]any) []byte {
	choices, _ := chat["choices"].([]any)
	var message map[string]any
	var finish any
	if len(choices) > 0 {
		choice, _ := choices[0].(map[string]any)
		message, _ = choice["message"].(map[string]any)
		finish = choice["finish_reason"]
	}
	id, _ := chat["id"].(string)
	model, _ := chat["model"].(string)
	created := chat["created"]
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": created, "model": model,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
		}
	}
	var b bytes.Buffer
	write := func(v any) {
		data, _ := json.Marshal(v)
		b.WriteString("data: ")
		b.Write(data)
		b.WriteString("\n\n")
	}
	write(chunk(map[string]any{"role": "assistant"}, nil))
	if reasoning, _ := message["reasoning_content"].(string); reasoning != "" {
		write(chunk(map[string]any{"reasoning_content": reasoning}, nil))
	}
	text, _ := message["content"].(string)
	if text != "" {
		write(chunk(map[string]any{"content": text}, nil))
	}
	if calls, ok := message["tool_calls"].([]any); ok && len(calls) > 0 {
		deltas := make([]any, 0, len(calls))
		for i, item := range calls {
			call, _ := item.(map[string]any)
			fn, _ := call["function"].(map[string]any)
			deltas = append(deltas, map[string]any{
				"index": i, "id": call["id"], "type": "function", "function": fn,
			})
		}
		write(chunk(map[string]any{"tool_calls": deltas}, nil))
	}
	write(chunk(map[string]any{}, finish))
	b.WriteString("data: [DONE]\n\n")
	return b.Bytes()
}

func randomID() string {
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func upstreamModel(params map[string]any, fallback string) string {
	if m, _ := params["model"].(string); strings.TrimSpace(m) != "" {
		return strings.TrimSpace(m)
	}
	return fallback
}

// ---------------------------------------------------------------------------
// OpenAI Responses
// ---------------------------------------------------------------------------

func responsesRequest(ctx context.Context, baseURL, token string, headers map[string]string, model string, params map[string]any) (*http.Request, error) {
	model = upstreamModel(params, model)
	body := map[string]any{"model": model, "stream": false}
	var instructions []string
	var input []any
	toolNames := map[string]string{}
	for _, message := range chatMessages(params) {
		role, _ := message["role"].(string)
		switch role {
		case "system", "developer":
			if text := textOf(message["content"]); text != "" {
				instructions = append(instructions, text)
			}
		case "tool":
			callID, _ := message["tool_call_id"].(string)
			input = append(input, map[string]any{
				"type": "function_call_output", "call_id": callID, "output": textOf(message["content"]),
			})
		default:
			if rc, _ := message["reasoning_content"].(string); rc != "" {
				input = append(input, map[string]any{
					"type":    "reasoning",
					"summary": []any{map[string]any{"type": "summary_text", "text": rc}},
				})
			}
			if text := textOf(message["content"]); text != "" {
				input = append(input, map[string]any{"role": role, "content": text})
			}
			for _, call := range chatToolCalls(message) {
				name, arguments, id := toolFunction(call)
				toolNames[id] = name
				input = append(input, map[string]any{
					"type": "function_call", "call_id": id, "name": name, "arguments": arguments,
				})
			}
		}
	}
	if len(instructions) > 0 {
		body["instructions"] = strings.Join(instructions, "\n\n")
	}
	if len(input) > 0 {
		body["input"] = input
	} else {
		body["input"] = ""
	}
	if v, ok := params["max_completion_tokens"]; ok {
		body["max_output_tokens"] = v
	} else if v, ok := params["max_tokens"]; ok {
		body["max_output_tokens"] = v
	}
	for _, key := range []string{"temperature", "top_p"} {
		if v, ok := params[key]; ok {
			body[key] = v
		}
	}
	reasoning.Responses(body, params)
	reasoning.Record(params, body)
	if tools := responsesTools(params["tools"]); len(tools) > 0 {
		body["tools"] = tools
		if choice := responsesToolChoice(params["tool_choice"]); choice != nil {
			body["tool_choice"] = choice
		}
	}
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasSuffix(endpoint, "/responses") {
		endpoint += "/responses"
	}
	req, err := newRequest(ctx, endpoint, headers, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return req, nil
}

func responsesTools(raw any) []any {
	list, _ := raw.([]any)
	out := make([]any, 0, len(list))
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil {
			if m["type"] == "function" {
				out = append(out, m)
			}
			continue
		}
		entry := map[string]any{"type": "function", "name": fn["name"]}
		if v, ok := fn["description"]; ok {
			entry["description"] = v
		}
		if v, ok := fn["parameters"]; ok {
			entry["parameters"] = v
		}
		out = append(out, entry)
	}
	return out
}

func responsesToolChoice(raw any) any {
	switch v := raw.(type) {
	case string:
		return v
	case map[string]any:
		fn, _ := v["function"].(map[string]any)
		if name, _ := fn["name"].(string); name != "" {
			return map[string]any{"type": "function", "name": name}
		}
	}
	return nil
}

func responsesToChat(raw []byte, model string) (map[string]any, error) {
	var payload struct {
		ID     string `json:"id"`
		Output []struct {
			Type      string `json:"type"`
			Role      string `json:"role"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Status    string `json:"status"`
			Summary   []struct {
				Text string `json:"text"`
			} `json:"summary"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Status string `json:"status"`
		Usage  struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("wire: decode responses body: %w", err)
	}
	var text, reasoning strings.Builder
	var calls []any
	index := 0
	for _, item := range payload.Output {
		switch item.Type {
		case "function_call":
			calls = append(calls, map[string]any{
				"id": item.CallID, "type": "function",
				"function": map[string]any{"name": item.Name, "arguments": item.Arguments},
			})
		case "message":
			for _, part := range item.Content {
				switch part.Type {
				case "output_text", "text", "input_text":
					text.WriteString(part.Text)
				case "reasoning_text":
					reasoning.WriteString(part.Text)
				}
			}
		case "reasoning":
			for _, part := range item.Summary {
				reasoning.WriteString(part.Text)
			}
			for _, part := range item.Content {
				reasoning.WriteString(part.Text)
			}
		}
		index++
	}
	finish := "stop"
	if len(calls) > 0 {
		finish = "tool_calls"
	}
	if payload.Status == "incomplete" {
		finish = "length"
	}
	chat := chatCompletion(model, text.String(), calls, reasoning.String(), finish, payload.Usage.InputTokens, payload.Usage.OutputTokens)
	if strings.HasPrefix(payload.ID, "resp_") {
		chat["id"] = payload.ID
	}
	return chat, nil
}

// ---------------------------------------------------------------------------
// Anthropic Messages
// ---------------------------------------------------------------------------

func anthropicRequest(ctx context.Context, baseURL, token string, headers map[string]string, model string, params map[string]any) (*http.Request, error) {
	model = upstreamModel(params, model)
	body := map[string]any{"model": model, "stream": false}
	maxTokens := anthropicMaxTokens
	for _, key := range []string{"max_completion_tokens", "max_tokens"} {
		if n, ok := intOf(params[key]); ok && n > 0 {
			maxTokens = n
			break
		}
	}
	body["max_tokens"] = maxTokens
	var system []string
	var messages []map[string]any
	toolNames := map[string]string{}
	appendMessage := func(role string, blocks []any) {
		if len(blocks) == 0 {
			return
		}
		if len(messages) > 0 && messages[len(messages)-1]["role"] == role {
			prev, _ := messages[len(messages)-1]["content"].([]any)
			messages[len(messages)-1]["content"] = append(prev, blocks...)
			return
		}
		messages = append(messages, map[string]any{"role": role, "content": blocks})
	}
	for _, message := range chatMessages(params) {
		role, _ := message["role"].(string)
		switch role {
		case "system", "developer":
			if text := textOf(message["content"]); text != "" {
				system = append(system, text)
			}
		case "tool":
			callID, _ := message["tool_call_id"].(string)
			appendMessage("user", []any{map[string]any{
				"type": "tool_result", "tool_use_id": callID, "content": textOf(message["content"]),
			}})
		case "assistant":
			var blocks []any
			if text := textOf(message["content"]); text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": text})
			}
			for _, call := range chatToolCalls(message) {
				name, arguments, id := toolFunction(call)
				toolNames[id] = name
				var input any = map[string]any{}
				if strings.TrimSpace(arguments) != "" {
					_ = json.Unmarshal([]byte(arguments), &input)
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": id, "name": name, "input": input})
			}
			appendMessage("assistant", blocks)
		default:
			appendMessage("user", anthropicContent(message["content"]))
		}
	}
	if len(system) > 0 {
		body["system"] = strings.Join(system, "\n\n")
	}
	body["messages"] = messages
	if tools := anthropicTools(params["tools"]); len(tools) > 0 {
		body["tools"] = tools
		if choice := anthropicToolChoice(params["tool_choice"]); choice != nil {
			body["tool_choice"] = choice
		}
	}
	for _, key := range []string{"temperature", "top_p"} {
		if v, ok := params[key]; ok {
			body[key] = v
		}
	}
	setAnthropicThinking(body, params, model, maxTokens)
	reasoning.Record(params, body)
	switch stop := params["stop"].(type) {
	case string:
		if stop != "" {
			body["stop_sequences"] = []string{stop}
		}
	case []any:
		body["stop_sequences"] = stop
	}
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasSuffix(endpoint, "/messages") {
		endpoint += "/messages"
	}
	req, err := newRequest(ctx, endpoint, headers, body)
	if err != nil {
		return nil, err
	}
	req.Header.Del("Authorization")
	req.Header.Set("x-api-key", token)
	req.Header.Set("anthropic-version", anthropicVersion)
	return req, nil
}

// Newer Claude models use adaptive thinking and output_config.effort. Older
// models require a token budget of at least 1024, strictly below max_tokens.
func setAnthropicThinking(body, params map[string]any, model string, maxTokens int) {
	e := reasoning.Resolve(reasoning.Read(params), nil)
	if e == "" {
		return
	}
	if e == "none" {
		body["thinking"] = map[string]any{"type": "disabled"}
		return
	}
	native, _ := params["thinking"].(map[string]any)
	id := reasoning.BaseID(model)
	if reasoning.AdaptiveClaude(id) || native["type"] == "adaptive" && !strings.HasPrefix(id, "claude-") {
		if e == "minimal" {
			e = "low"
		}
		if e == "xhigh" && strings.Contains(id, "-4-6") {
			e = "max"
		}
		switch e {
		case "low", "medium", "high", "xhigh", "max":
			body["output_config"] = map[string]any{"effort": e}
			body["thinking"] = map[string]any{"type": "adaptive"}
		}
	} else {
		budget, _ := intOf(native["budget_tokens"])
		if budget <= 0 {
			budget = map[string]int{"minimal": 1024, "low": 1024, "medium": 4096, "high": 8192, "xhigh": 16384, "max": 32768}[e]
		}
		if budget == 0 {
			return
		}
		if params["max_tokens"] == nil && params["max_completion_tokens"] == nil && budget >= maxTokens && budget <= 32768 {
			maxTokens = budget + anthropicMaxTokens
			body["max_tokens"] = maxTokens
		}
		if maxTokens <= 1024 {
			return
		}
		budget = min(max(budget, 1024), maxTokens-1)
		body["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
	}
	if thinking, ok := body["thinking"].(map[string]any); ok {
		if display := native["display"]; display == "summarized" || display == "omitted" {
			thinking["display"] = display
		}
		delete(body, "temperature")
		delete(body, "top_p")
	}
}

func anthropicContent(content any) []any {
	switch v := content.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []any{map[string]any{"type": "text", "text": v}}
	case []any:
		var blocks []any
		for _, item := range v {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			switch m["type"] {
			case "text":
				if text, _ := m["text"].(string); text != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": text})
				}
			case "image_url":
				if image := anthropicImage(m["image_url"]); image != nil {
					blocks = append(blocks, image)
				}
			}
		}
		return blocks
	}
	return nil
}

func anthropicImage(raw any) map[string]any {
	m, _ := raw.(map[string]any)
	if m == nil {
		return nil
	}
	u, _ := m["url"].(string)
	if u == "" {
		return nil
	}
	if strings.HasPrefix(u, "data:") {
		header, data, ok := strings.Cut(strings.TrimPrefix(u, "data:"), ",")
		if !ok {
			return nil
		}
		mediaType := strings.TrimSuffix(header, ";base64")
		return map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": mediaType, "data": data,
		}}
	}
	return map[string]any{"type": "image", "source": map[string]any{"type": "url", "url": u}}
}

func anthropicTools(raw any) []any {
	list, _ := raw.([]any)
	out := make([]any, 0, len(list))
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil || m["type"] != "function" {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil {
			continue
		}
		entry := map[string]any{"name": fn["name"]}
		if v, ok := fn["description"]; ok {
			entry["description"] = v
		}
		if v, ok := fn["parameters"]; ok {
			entry["input_schema"] = v
		} else {
			entry["input_schema"] = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, entry)
	}
	return out
}

func anthropicToolChoice(raw any) any {
	switch v := raw.(type) {
	case string:
		switch v {
		case "auto":
			return map[string]any{"type": "auto"}
		case "required", "any":
			return map[string]any{"type": "any"}
		case "none":
			return map[string]any{"type": "none"}
		}
	case map[string]any:
		fn, _ := v["function"].(map[string]any)
		if name, _ := fn["name"].(string); name != "" {
			return map[string]any{"type": "tool", "name": name}
		}
	}
	return nil
}

func anthropicToChat(raw []byte, model string) (map[string]any, error) {
	var payload struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
			ID       string `json:"id"`
			Name     string `json:"name"`
			Input    any    `json:"input"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("wire: decode anthropic body: %w", err)
	}
	var text, reasoning strings.Builder
	var calls []any
	for _, block := range payload.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "thinking":
			reasoning.WriteString(block.Thinking)
		case "tool_use":
			args, _ := json.Marshal(block.Input)
			calls = append(calls, map[string]any{
				"id": block.ID, "type": "function",
				"function": map[string]any{"name": block.Name, "arguments": string(args)},
			})
		}
	}
	chat := chatCompletion(model, text.String(), calls, reasoning.String(), finishReason(payload.StopReason), payload.Usage.InputTokens, payload.Usage.OutputTokens)
	return chat, nil
}

// ---------------------------------------------------------------------------
// Google Gemini generateContent
// ---------------------------------------------------------------------------

func geminiRequest(ctx context.Context, baseURL, token string, headers map[string]string, model string, params map[string]any) (*http.Request, error) {
	model = upstreamModel(params, model)
	model = strings.TrimPrefix(model, "models/")
	body := map[string]any{}
	var system []string
	var contents []map[string]any
	toolNames := map[string]string{}
	appendContent := func(role string, parts []any) {
		if len(parts) == 0 {
			return
		}
		if len(contents) > 0 && contents[len(contents)-1]["role"] == role {
			prev, _ := contents[len(contents)-1]["parts"].([]any)
			contents[len(contents)-1]["parts"] = append(prev, parts...)
			return
		}
		contents = append(contents, map[string]any{"role": role, "parts": parts})
	}
	for _, message := range chatMessages(params) {
		role, _ := message["role"].(string)
		switch role {
		case "system", "developer":
			if text := textOf(message["content"]); text != "" {
				system = append(system, text)
			}
		case "tool":
			callID, _ := message["tool_call_id"].(string)
			name := toolNames[callID]
			if name == "" {
				name = "tool"
			}
			appendContent("user", []any{map[string]any{
				"functionResponse": map[string]any{"name": name, "response": map[string]any{"result": textOf(message["content"])}},
			}})
		case "assistant":
			var parts []any
			if text := textOf(message["content"]); text != "" {
				parts = append(parts, map[string]any{"text": text})
			}
			for _, call := range chatToolCalls(message) {
				name, arguments, id := toolFunction(call)
				toolNames[id] = name
				var args any = map[string]any{}
				if strings.TrimSpace(arguments) != "" {
					_ = json.Unmarshal([]byte(arguments), &args)
				}
				parts = append(parts, map[string]any{"functionCall": map[string]any{"name": name, "args": args}})
			}
			appendContent("model", parts)
		default:
			appendContent("user", geminiParts(message["content"]))
		}
	}
	if len(system) > 0 {
		body["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": strings.Join(system, "\n\n")}}}
	}
	if len(contents) > 0 {
		body["contents"] = contents
	}
	generation := map[string]any{}
	for _, key := range []string{"max_completion_tokens", "max_tokens"} {
		if n, ok := intOf(params[key]); ok && n > 0 {
			generation["maxOutputTokens"] = n
			break
		}
	}
	for _, pair := range [][2]string{{"temperature", "temperature"}, {"top_p", "topP"}} {
		if v, ok := params[pair[0]]; ok {
			generation[pair[1]] = v
		}
	}
	switch stop := params["stop"].(type) {
	case string:
		if stop != "" {
			generation["stopSequences"] = []string{stop}
		}
	case []any:
		generation["stopSequences"] = stop
	}
	if thinking := geminiThinkingConfig(model, reasoning.Read(params)); thinking != nil {
		generation["thinkingConfig"] = thinking
	}
	if len(generation) > 0 {
		body["generationConfig"] = generation
	}
	reasoning.Record(params, body)
	if tools := geminiTools(params["tools"]); len(tools) > 0 {
		body["tools"] = tools
		if config := geminiToolConfig(params["tool_choice"]); config != nil {
			body["toolConfig"] = config
		}
	}
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	endpoint = strings.TrimSuffix(endpoint, "/openai")
	if !strings.Contains(endpoint, ":generateContent") {
		endpoint += "/models/" + url.PathEscape(model) + ":generateContent"
	}
	req, err := newRequest(ctx, endpoint, headers, body)
	if err != nil {
		return nil, err
	}
	req.Header.Del("Authorization")
	req.Header.Set("x-goog-api-key", token)
	return req, nil
}

// geminiThinkingConfig maps an OpenAI-style effort onto Gemini's
// thinkingConfig. includeThoughts makes Gemini return thought summaries as
// separate parts so they reach the client as reasoning content.
func geminiThinkingConfig(model, effort string) map[string]any {
	id := reasoning.BaseID(model)
	if strings.HasPrefix(id, "gemini-3") || strings.HasPrefix(id, "gemini-4") || id == "gemini-helium" {
		if effort == "medium" && strings.HasPrefix(id, "gemini-3-pro") {
			effort = "high"
		}
		level := reasoning.Resolve(effort, reasoning.Levels(id))
		switch level {
		case "minimal", "low", "medium", "high", "xhigh":
			return map[string]any{"thinkingLevel": strings.ToUpper(level), "includeThoughts": true}
		}
		return nil
	}
	switch reasoning.Resolve(effort, nil) {
	case "none", "disabled", "off":
		if strings.HasPrefix(id, "gemini-2.5-pro") {
			return nil
		}
		return map[string]any{"thinkingBudget": 0, "includeThoughts": false}
	case "minimal", "low":
		return map[string]any{"thinkingBudget": 1024, "includeThoughts": true}
	case "medium":
		return map[string]any{"thinkingBudget": 8192, "includeThoughts": true}
	case "high", "xhigh", "max":
		return map[string]any{"thinkingBudget": 24576, "includeThoughts": true}
	}
	return nil
}

func geminiParts(content any) []any {
	switch v := content.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []any{map[string]any{"text": v}}
	case []any:
		var parts []any
		for _, item := range v {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			switch m["type"] {
			case "text":
				if text, _ := m["text"].(string); text != "" {
					parts = append(parts, map[string]any{"text": text})
				}
			case "image_url":
				if part := geminiImage(m["image_url"]); part != nil {
					parts = append(parts, part)
				}
			}
		}
		return parts
	}
	return nil
}

func geminiImage(raw any) map[string]any {
	m, _ := raw.(map[string]any)
	if m == nil {
		return nil
	}
	u, _ := m["url"].(string)
	if u == "" {
		return nil
	}
	if strings.HasPrefix(u, "data:") {
		header, data, ok := strings.Cut(strings.TrimPrefix(u, "data:"), ",")
		if !ok {
			return nil
		}
		return map[string]any{"inlineData": map[string]any{
			"mimeType": strings.TrimSuffix(header, ";base64"), "data": data,
		}}
	}
	return map[string]any{"fileData": map[string]any{"fileUri": u}}
}

func geminiTools(raw any) []any {
	list, _ := raw.([]any)
	var declarations []any
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil || m["type"] != "function" {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil {
			continue
		}
		entry := map[string]any{"name": fn["name"]}
		if v, ok := fn["description"]; ok {
			entry["description"] = v
		}
		if v, ok := fn["parameters"]; ok {
			entry["parameters"] = v
		}
		declarations = append(declarations, entry)
	}
	if len(declarations) == 0 {
		return nil
	}
	return []any{map[string]any{"functionDeclarations": declarations}}
}

func geminiToolConfig(raw any) any {
	switch v := raw.(type) {
	case string:
		mode := map[string]string{"auto": "AUTO", "required": "ANY", "any": "ANY", "none": "NONE"}[v]
		if mode == "" {
			return nil
		}
		return map[string]any{"functionCallingConfig": map[string]any{"mode": mode}}
	case map[string]any:
		fn, _ := v["function"].(map[string]any)
		if name, _ := fn["name"].(string); name != "" {
			return map[string]any{"functionCallingConfig": map[string]any{"mode": "ANY", "allowedFunctionNames": []string{name}}}
		}
	}
	return nil
}

func geminiToChat(raw []byte, model string) (map[string]any, error) {
	var payload struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text         string `json:"text"`
					Thought      bool   `json:"thought"`
					FunctionCall *struct {
						Name string `json:"name"`
						Args any    `json:"args"`
					} `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("wire: decode gemini body: %w", err)
	}
	var text, reasoning strings.Builder
	var calls []any
	finish := "stop"
	if len(payload.Candidates) > 0 {
		candidate := payload.Candidates[0]
		for _, part := range candidate.Content.Parts {
			if part.Text != "" {
				if part.Thought {
					reasoning.WriteString(part.Text)
				} else {
					text.WriteString(part.Text)
				}
			}
			if part.FunctionCall != nil {
				args, _ := json.Marshal(part.FunctionCall.Args)
				calls = append(calls, map[string]any{
					"id": "call_" + randomID(), "type": "function",
					"function": map[string]any{"name": part.FunctionCall.Name, "arguments": string(args)},
				})
			}
		}
		finish = finishReason(candidate.FinishReason)
	} else if payload.PromptFeedback.BlockReason != "" {
		finish = "content_filter"
	}
	if len(calls) > 0 {
		finish = "tool_calls"
	}
	chat := chatCompletion(model, text.String(), calls, reasoning.String(), finish, payload.UsageMetadata.PromptTokenCount, payload.UsageMetadata.CandidatesTokenCount)
	return chat, nil
}

func toChatCompletion(protocol string, raw []byte, model string) (map[string]any, error) {
	switch protocol {
	case ProtocolResponses:
		return responsesToChat(raw, model)
	case ProtocolAnthropic:
		return anthropicToChat(raw, model)
	case ProtocolGemini:
		return geminiToChat(raw, model)
	}
	var chat map[string]any
	if err := json.Unmarshal(raw, &chat); err != nil {
		return nil, err
	}
	return chat, nil
}
