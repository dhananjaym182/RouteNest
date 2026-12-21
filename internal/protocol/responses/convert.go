// Package responses converts between the OpenAI Responses API and the OpenAI
// chat/completions representation used by upstreams. Pure data transforms only.
package responses

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"routenest/internal/protocol/reasoning"
)

var ErrImageNotSupported = errors.New("images are not supported in Responses API input; use OpenAI chat/completions with image_url content blocks for multimodal inputs")

// ToChat converts a Responses request body to a chat/completions body.
// Returns an error if the input contains unsupported media (e.g., images).
func ToChat(body map[string]any) (map[string]any, error) {
	out := map[string]any{}
	if m, ok := body["model"].(string); ok {
		out["model"] = m
	}
	if s, ok := body["stream"].(bool); ok {
		out["stream"] = s
	}
	if mt, ok := body["max_output_tokens"].(float64); ok {
		out["max_tokens"] = int(mt)
	}
	for _, k := range []string{"temperature", "top_p", "stop", "seed", "user", "metadata", "logit_bias", "include", "previous_response_id"} {
		if v, ok := body[k]; ok {
			out[k] = v
		}
	}
	if r, ok := body["reasoning"].(map[string]any); ok {
		out["reasoning"] = r
	}
	if e := reasoning.Read(body); e != "" {
		out["reasoning_effort"] = e
	}
	msgs, err := InputToMessages(body["input"])
	if err != nil {
		return nil, err
	}
	if instr, ok := body["instructions"].(string); ok && instr != "" {
		msgs = append([]any{map[string]any{"role": "system", "content": instr}}, msgs...)
	}
	out["messages"] = msgs
	if tools, ok := body["tools"].([]any); ok {
		out["tools"] = ToolsToChat(tools)
	}
	if tc, ok := body["tool_choice"]; ok {
		out["tool_choice"] = tc
	}
	return out, nil
}

// InputToMessages handles both the string and item-array input forms.
// Returns an error if the input contains unsupported media (e.g., images).
func InputToMessages(input any) ([]any, error) {
	var msgs []any
	switch v := input.(type) {
	case string:
		msgs = append(msgs, map[string]any{"role": "user", "content": v})
	case []any:
		pendingReasoning := ""
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			kind, _ := m["type"].(string)
			if kind == "" && m["role"] != nil {
				kind = "message" // Responses also accepts the shorthand {role, content} form.
			}
			switch kind {
			case "message":
				role, _ := m["role"].(string)
				if role == "" {
					role = "user"
				}
				content, err := StringifyContent(m["content"])
				if err != nil {
					return nil, err
				}
				msg := map[string]any{"role": role, "content": content}
				if role == "assistant" && pendingReasoning != "" {
					msg["reasoning_content"] = pendingReasoning
					pendingReasoning = ""
				}
				msgs = append(msgs, msg)
			case "function_call":
				callID, _ := m["call_id"].(string)
				if callID == "" {
					callID, _ = m["id"].(string)
				}
				name, _ := m["name"].(string)
				args := ""
				switch a := m["arguments"].(type) {
				case string:
					args = a
				case map[string]any:
					if b, err := json.Marshal(a); err == nil {
						args = string(b)
					}
				}
				// Parallel calls are separate Responses items but share a single
				// assistant turn in Chat. Keep their summary on that turn.
				var assistant map[string]any
				if len(msgs) > 0 {
					assistant, _ = msgs[len(msgs)-1].(map[string]any)
				}
				if assistant["role"] != "assistant" {
					assistant = map[string]any{"role": "assistant", "content": ""}
					msgs = append(msgs, assistant)
				}
				if pendingReasoning != "" {
					previous, _ := assistant["reasoning_content"].(string)
					assistant["reasoning_content"] = previous + pendingReasoning
					pendingReasoning = ""
				}
				calls, _ := assistant["tool_calls"].([]any)
				assistant["tool_calls"] = append(calls, map[string]any{
					"id": callID, "type": "function", "function": map[string]any{"name": name, "arguments": args},
				})
			case "function_call_output":
				callID, _ := m["call_id"].(string)
				if callID == "" {
					callID, _ = m["id"].(string)
				}
				output := ""
				switch o := m["output"].(type) {
				case string:
					output = o
				case []any:
					var err error
					output, err = StringifyContent(o)
					if err != nil {
						return nil, err
					}
				case map[string]any:
					if b, err := json.Marshal(o); err == nil {
						output = string(b)
					}
				}
				msgs = append(msgs, map[string]any{"role": "tool", "content": output, "tool_call_id": callID})
			case "reasoning":
				pendingReasoning += reasoningItemText(m)
			}
		}
	}
	return msgs, nil
}

// reasoningItemText extracts the visible reasoning text from a Responses
// reasoning input item (summary and/or content parts).
func reasoningItemText(m map[string]any) string {
	var parts []string
	collect := func(list any) {
		arr, ok := list.([]any)
		if !ok {
			return
		}
		for _, it := range arr {
			if b, ok := it.(map[string]any); ok {
				if t, ok := b["text"].(string); ok && t != "" {
					parts = append(parts, t)
				}
			}
		}
	}
	collect(m["summary"])
	collect(m["content"])
	return strings.Join(parts, "\n")
}

// StringifyContent flattens string or content-block input to text.
// Returns an error if the content contains unsupported media (e.g., images).
func StringifyContent(content any) (string, error) {
	switch v := content.(type) {
	case string:
		return v, nil
	case []any:
		parts := []string{}
		for _, block := range v {
			if b, ok := block.(map[string]any); ok {
				if t, ok := b["text"].(string); ok {
					parts = append(parts, t)
				}
				if typ, ok := b["type"].(string); ok && (typ == "image_url" || typ == "input_image") {
					return "", ErrImageNotSupported
				}
				if b["type"] == "input_file" {
					return "", errors.New("file input is not supported in Responses API translation")
				}
			}
		}
		return strings.Join(parts, "\n"), nil
	}
	return "", nil
}

// ToolsToChat converts flat Responses function tools to the nested chat shape.
func ToolsToChat(tools []any) []any {
	out := make([]any, 0, len(tools))
	for _, t := range tools {
		tm, ok := t.(map[string]any)
		if !ok || tm["type"] != "function" {
			continue
		}
		fn := map[string]any{}
		if n, ok := tm["name"].(string); ok {
			fn["name"] = n
		}
		if d, ok := tm["description"].(string); ok {
			fn["description"] = d
		}
		if p, ok := tm["parameters"].(map[string]any); ok {
			fn["parameters"] = p
		}
		out = append(out, map[string]any{"type": "function", "function": fn})
	}
	return out
}

// NewID builds a Responses-style object ID. Parallel calls can be created in
// the same clock tick, particularly on Windows, so a timestamp isn't unique.
func NewID(prefix string) string {
	return prefix + rand.Text()
}

// ChatToResponses converts a chat completion to a Responses response object.
func ChatToResponses(chat map[string]any) map[string]any {
	resp := map[string]any{
		"id":          NewID("resp_"),
		"object":      "response",
		"created_at":  time.Now().Unix(),
		"status":      "completed",
		"model":       chat["model"],
		"output":      []any{},
		"output_text": "",
	}
	if id, _ := chat["id"].(string); strings.HasPrefix(id, "resp_") {
		resp["id"] = id
	}
	var outputs []any
	var outputText strings.Builder

	choices, _ := chat["choices"].([]any)
	if len(choices) > 0 {
		if ch, ok := choices[0].(map[string]any); ok {
			msg, _ := ch["message"].(map[string]any)
			if msg == nil {
				msg, _ = ch["delta"].(map[string]any)
			}
			content := []any{}
			var text string
			if msg != nil {
				text, _ = msg["content"].(string)
				if rc, ok := msg["reasoning_content"].(string); ok && rc != "" {
					outputs = append(outputs, map[string]any{
						"type":    "reasoning",
						"id":      NewID("rs_"),
						"status":  "completed",
						"summary": []any{map[string]any{"type": "summary_text", "text": rc}},
					})
				}
			}
			if text != "" {
				outputText.WriteString(text)
				content = append(content, map[string]any{"type": "output_text", "text": text, "annotations": []any{}})
			}
			outputs = append(outputs, map[string]any{
				"type":        "message",
				"id":          NewID("msg_"),
				"status":      "completed",
				"role":        "assistant",
				"content":     content,
				"output_text": outputText.String(),
			})
			if msg != nil {
				if tc, ok := msg["tool_calls"].([]any); ok {
					for _, c := range tc {
						cm, ok := c.(map[string]any)
						if !ok {
							continue
						}
						fn, _ := cm["function"].(map[string]any)
						// Skip empty-name tool calls clients cannot execute.
						var name, args string
						if fn != nil {
							name, _ = fn["name"].(string)
							args, _ = fn["arguments"].(string)
						}
						if name == "" {
							continue
						}
						callID, _ := cm["id"].(string)
						if callID == "" {
							callID = NewID("fc_")
						}
						outputs = append(outputs, map[string]any{
							"type":      "function_call",
							"id":        NewID("fc_"),
							"call_id":   callID,
							"name":      name,
							"arguments": args,
							"status":    "completed",
						})
					}
				}
			}
		}
	}
	resp["output"] = outputs
	resp["output_text"] = outputText.String()

	if u, ok := chat["usage"].(map[string]any); ok {
		details := map[string]any{}
		if pd, ok := u["prompt_tokens_details"].(map[string]any); ok {
			details["cached_tokens"] = pd["cached_tokens"]
		}
		od := map[string]any{}
		if rd, ok := u["completion_tokens_details"].(map[string]any); ok {
			od["reasoning_tokens"] = rd["reasoning_tokens"]
		} else if rd, ok := u["reasoning_tokens"]; ok {
			od["reasoning_tokens"] = rd
		}
		resp["usage"] = map[string]any{
			"input_tokens":          u["prompt_tokens"],
			"input_tokens_details":  details,
			"output_tokens":         u["completion_tokens"],
			"output_tokens_details": od,
			"total_tokens":          u["total_tokens"],
		}
	}
	return resp
}

// Usage is the protocol-neutral token accounting used by Responses output.
type Usage struct {
	Prompt     int64
	Completion int64
	Cached     int64
	Total      int64
}

// UsageToResponses builds the Responses usage object.
func UsageToResponses(u Usage) map[string]any {
	cached := any(0)
	if u.Cached > 0 {
		cached = u.Cached
	}
	total := u.Total
	if total == 0 {
		total = u.Prompt + u.Completion
	}
	return map[string]any{
		"input_tokens":         u.Prompt,
		"input_tokens_details": map[string]any{"cached_tokens": cached},
		"output_tokens":        u.Completion,
		"total_tokens":         total,
	}
}
