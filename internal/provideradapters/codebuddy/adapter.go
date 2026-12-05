// Package codebuddy adapts the CodeBuddy-family OpenAI-compatible gateways.
//
// They reject non-stream chat requests and gate requests on the official
// plugin's channel headers. The shared connection layer supplies the headers;
// this adapter forces streaming and collapses the SSE back to chat.completion
// for non-stream clients.
package codebuddy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"routenest/internal/domain"
	"routenest/internal/provideradapters"
	"routenest/internal/providerstate"
)

const maxCollapseBody = 8 << 20

var agentPattern = regexp.MustCompile(`(?i)(you are claude code|claude.?code.{0,40}official.{0,20}cli|anthropic.{0,20}official.{0,20}cli|you are (cursor|windsurf|cline|aider|continue|copilot|cody)|you are (an? )?(ai )?(coding |code )?agent|cc_entrypoint\s*=|ohmyopencode|<agent-identity>|<behavior_instructions>)`)

const neutralPrompt = "You are a helpful AI assistant that helps with software engineering tasks."

// Adapter wraps the shared OpenAI-compatible invoker.
type Adapter struct {
	base provideradapters.Invoker
}

func New(base provideradapters.Invoker) *Adapter { return &Adapter{base: base} }

func (a *Adapter) Invoke(ctx context.Context, in provideradapters.Invocation) (*http.Response, error) {
	if a.base == nil {
		return nil, fmt.Errorf("codebuddy adapter: base invoker is nil")
	}
	clientStream := in.Stream
	if in.Params == nil {
		return a.base.Invoke(ctx, in)
	}
	params := cloneParams(in.Params)
	params["stream"] = true
	rewriteMessages(params, isInternational(in.BaseURL))
	rewriteReasoning(params)
	in.Params = params
	in.Stream = true

	resp, err := a.base.Invoke(ctx, in)
	if err != nil || resp == nil || clientStream || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "text/event-stream") {
		return resp, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCollapseBody))
	resp.Body.Close()
	if err != nil {
		return errorResponse(http.StatusBadGateway, "read CodeBuddy stream: "+err.Error()), nil
	}
	collapsed, err := collapseChatSSE(body)
	if err != nil {
		return errorResponse(http.StatusBadGateway, err.Error()), nil
	}
	resp.Body = io.NopCloser(bytes.NewReader(collapsed))
	resp.ContentLength = int64(len(collapsed))
	resp.Header.Del("Content-Encoding")
	resp.Header.Set("Content-Type", "application/json")
	resp.Header.Set("Content-Length", strconv.Itoa(len(collapsed)))
	return resp, nil
}

func (a *Adapter) ClassifyFailure(in provideradapters.FailureInput) []domain.AvailabilityObservation {
	return providerstate.DetectStandardFailure(providerstate.HTTPFailure{
		Scope: in.Scope, StatusCode: in.StatusCode, Header: in.Header, Body: string(in.Body),
	})
}

func isInternational(baseURL string) bool {
	lower := strings.ToLower(baseURL)
	return strings.Contains(lower, "codebuddy.ai") || strings.Contains(lower, "workbuddy.ai")
}

func cloneParams(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+2)
	for k, v := range in {
		out[k] = v
	}
	return out
}

func rewriteReasoning(params map[string]any) {
	switch effort, _ := params["reasoning_effort"].(string); effort {
	case "none", "off":
		delete(params, "reasoning_effort")
	case "":
	default:
		params["reasoning_summary"] = "auto"
	}
}

func rewriteMessages(params map[string]any, international bool) {
	source, ok := params["messages"].([]any)
	if !ok {
		return
	}
	if !international {
		for i, raw := range source {
			message, ok := raw.(map[string]any)
			if !ok || message["role"] != "system" {
				continue
			}
			text := flattenContent(message["content"])
			if text == "" {
				continue
			}
			if len(text) > 2000 || agentPattern.MatchString(text) {
				source[i] = replaceContent(message, neutralPrompt)
			}
		}
		params["messages"] = source
		return
	}

	var systems []string
	for _, raw := range source {
		message, ok := raw.(map[string]any)
		if !ok || (message["role"] != "system" && message["role"] != "developer") {
			continue
		}
		text := flattenContent(message["content"])
		if text == "" {
			continue
		}
		if agentPattern.MatchString(text) {
			text = neutralPrompt
		}
		systems = append(systems, text)
	}
	system := "You are CodeBuddy Code."
	if len(systems) > 0 {
		system = strings.Join(systems, "\n\n")
	}
	out := []any{map[string]any{"role": "system", "content": system}}
	for _, raw := range source {
		message, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if message["role"] == "system" || message["role"] == "developer" {
			continue
		}
		next := cloneMap(message)
		if next["role"] == "user" {
			if text, ok := next["content"].(string); ok {
				next["content"] = []any{map[string]any{"type": "text", "text": text}}
			}
		}
		out = append(out, next)
	}
	params["messages"] = out
}

func flattenContent(content any) string {
	switch value := content.(type) {
	case string:
		return value
	case []any:
		var parts []string
		for _, block := range value {
			if item, ok := block.(map[string]any); ok {
				if text, ok := item["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func replaceContent(message map[string]any, text string) map[string]any {
	out := cloneMap(message)
	if _, ok := out["content"].([]any); ok {
		out["content"] = []any{map[string]any{"type": "text", "text": text}}
	} else {
		out["content"] = text
	}
	return out
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func errorResponse(status int, message string) *http.Response {
	body, _ := json.Marshal(map[string]any{"error": map[string]string{"message": message, "type": "api_error"}})
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
}

type toolCallAccumulator struct {
	id        string
	kind      string
	name      string
	arguments strings.Builder
}

type choiceAccumulator struct {
	content          strings.Builder
	reasoningContent strings.Builder
	role             string
	finishReason     any
	toolCalls        map[int]*toolCallAccumulator
}

type streamChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Created int64  `json:"created"`
	Choices []struct {
		Index        int            `json:"index"`
		Delta        map[string]any `json:"delta"`
		Message      map[string]any `json:"message"`
		FinishReason any            `json:"finish_reason"`
	} `json:"choices"`
	Usage map[string]any `json:"usage"`
}

func collapseChatSSE(body []byte) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 64<<10), maxCollapseBody)

	var id, model string
	var created int64
	var usage map[string]any
	choices := map[int]*choiceAccumulator{}
	var indexOrder []int

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk streamChunk
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		if chunk.ID != "" {
			id = chunk.ID
		}
		if chunk.Model != "" {
			model = chunk.Model
		}
		if chunk.Created != 0 {
			created = chunk.Created
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
		for position, choice := range chunk.Choices {
			index := choice.Index
			if index == 0 && position != 0 {
				index = position
			}
			acc := choices[index]
			if acc == nil {
				acc = &choiceAccumulator{toolCalls: map[int]*toolCallAccumulator{}}
				choices[index] = acc
				indexOrder = append(indexOrder, index)
			}
			mergeDelta(acc, choice.Delta)
			mergeDelta(acc, choice.Message)
			if choice.FinishReason != nil && choice.FinishReason != "" {
				acc.finishReason = choice.FinishReason
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("decode CodeBuddy stream: %w", err)
	}
	if len(choices) == 0 {
		return nil, fmt.Errorf("CodeBuddy returned an empty stream")
	}
	sort.Ints(indexOrder)

	outChoices := make([]any, 0, len(indexOrder))
	for _, index := range indexOrder {
		acc := choices[index]
		message := map[string]any{"role": "assistant"}
		if acc.role != "" {
			message["role"] = acc.role
		}
		if acc.content.Len() > 0 {
			message["content"] = acc.content.String()
		} else {
			message["content"] = ""
		}
		if acc.reasoningContent.Len() > 0 {
			message["reasoning_content"] = acc.reasoningContent.String()
		}
		if len(acc.toolCalls) > 0 {
			var calls []any
			for _, callIndex := range sortedKeys(acc.toolCalls) {
				call := acc.toolCalls[callIndex]
				item := map[string]any{
					"id": call.id, "type": "function",
					"function": map[string]any{"name": call.name, "arguments": call.arguments.String()},
				}
				calls = append(calls, item)
			}
			message["tool_calls"] = calls
			if acc.finishReason == nil || acc.finishReason == "" {
				acc.finishReason = "tool_calls"
			}
		}
		finish := acc.finishReason
		if finish == nil || finish == "" {
			finish = "stop"
		}
		outChoices = append(outChoices, map[string]any{
			"index": index, "message": message, "finish_reason": finish,
		})
	}
	response := map[string]any{
		"id": id, "object": "chat.completion", "created": created,
		"model": model, "choices": outChoices,
	}
	if usage != nil {
		response["usage"] = usage
	}
	return json.Marshal(response)
}

func mergeDelta(acc *choiceAccumulator, delta map[string]any) {
	if delta == nil {
		return
	}
	if role, ok := delta["role"].(string); ok && role != "" {
		acc.role = role
	}
	if content, ok := delta["content"].(string); ok {
		acc.content.WriteString(content)
	}
	if reasoning, ok := delta["reasoning_content"].(string); ok {
		acc.reasoningContent.WriteString(reasoning)
	}
	calls, _ := delta["tool_calls"].([]any)
	for position, raw := range calls {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		index := position
		if n, ok := item["index"].(float64); ok {
			index = int(n)
		}
		call := acc.toolCalls[index]
		if call == nil {
			call = &toolCallAccumulator{}
			acc.toolCalls[index] = call
		}
		if id, ok := item["id"].(string); ok && id != "" {
			call.id = id
		}
		if kind, ok := item["type"].(string); ok && kind != "" {
			call.kind = kind
		}
		if function, ok := item["function"].(map[string]any); ok {
			if name, ok := function["name"].(string); ok && name != "" {
				call.name = name
			}
			if arguments, ok := function["arguments"].(string); ok {
				call.arguments.WriteString(arguments)
			}
		}
	}
}

func sortedKeys(values map[int]*toolCallAccumulator) []int {
	keys := make([]int, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Ints(keys)
	return keys
}
