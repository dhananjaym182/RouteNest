// Package tokenestimate provides the conservative request-size estimate shared
// by context compaction and context savings. It intentionally does not call a
// provider tokenizer: the gateway needs a fast, dependency-free gate that errs
// high when deciding whether to compact or compress.
package tokenestimate

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Weight returns a pessimistic character weight: non-whitespace ASCII counts 1
// while every non-ASCII rune counts 3 (one CJK char ≈ 1 token).
func Weight(s string) int {
	weight := 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if r < utf8.RuneSelf {
			weight++
		} else {
			weight += 3
		}
	}
	return weight
}

// Text estimates the token count of plain text (~3 ASCII chars/token).
func Text(s string) int { return Weight(s) / 3 }

// JSON estimates the token count of a serialized value.
func JSON(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b) / 4
}

// Request estimates input tokens for an OpenAI-style chat request, counting
// message text, reasoning text, tool-call arguments, tool schemas and a
// top-level system prompt. It falls back to JSON for unknown shapes.
func Request(params map[string]any) int {
	weight := 0
	counted := false
	if msgs, ok := params["messages"].([]any); ok {
		for _, raw := range msgs {
			mm, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			counted = true
			weight += Weight(messageText(mm))
			weight += Weight(stringField(mm, "reasoning_content"))
			if tcs, ok := mm["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					tcm, _ := tc.(map[string]any)
					fn, _ := tcm["function"].(map[string]any)
					if fn == nil {
						continue
					}
					weight += Weight(stringField(fn, "name"))
					weight += Weight(stringField(fn, "arguments"))
				}
			}
		}
	}
	if system := stringField(params, "system"); system != "" {
		counted = true
		weight += Weight(system)
	}
	for _, key := range []string{"tools", "functions"} {
		v, ok := params[key]
		if !ok {
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			continue
		}
		weight += Weight(string(b))
	}
	if !counted {
		return JSON(params)
	}
	return weight / 3
}

func stringField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func messageText(m map[string]any) string {
	switch c := m["content"].(type) {
	case string:
		return c
	case []any:
		parts := make([]string, 0, len(c))
		for _, block := range c {
			b, ok := block.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := b["text"].(string); ok {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}
