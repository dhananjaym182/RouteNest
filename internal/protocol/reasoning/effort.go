// Package reasoning translates client controls without inspecting message or reasoning content.
package reasoning

import (
	"maps"
	"slices"
	"strings"
	"time"
)

func text(v any) string {
	s, _ := v.(string)
	return strings.ToLower(strings.TrimSpace(s))
}

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func integer(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

// Read accepts Chat, Responses, Messages, and common SDK spellings. Explicit
// disable takes precedence over an effort left behind by a client's defaults.
func Read(p map[string]any) string {
	r, t := object(p["reasoning"]), object(p["thinking"])
	if text(t["type"]) == "disabled" || r["enabled"] == false || p["thinking"] == false || p["reasoning"] == false {
		return "none"
	}
	for _, raw := range []any{p["reasoning_effort"], p["reasoningEffort"], p["ReasoningEffort"], r["effort"], object(p["output_config"])["effort"], t["effort"], t["level"], p["thinking_level"], p["thinkingLevel"], p["thinking"], p["reasoning"]} {
		if e := text(raw); e != "" {
			return e
		}
	}
	if n := integer(t["budget_tokens"]); n > 0 {
		switch {
		case n <= 1024:
			return "low"
		case n <= 4096:
			return "medium"
		case n <= 8192:
			return "high"
		case n <= 16384:
			return "xhigh"
		default:
			return "max"
		}
	}
	if text(t["type"]) == "adaptive" || text(t["type"]) == "enabled" || r["enabled"] == true || p["thinking"] == true || p["reasoning"] == true {
		return "high"
	}
	return ""
}

func EffectiveLevels(model string, declared []string) []string {
	if len(declared) > 0 {
		return declared
	}
	return Levels(model)
}

// Levels is used only when neither the administrator nor discovery supplied
// levels. Match the upstream ID, never a marketing name or a substring.
func Levels(model string) []string {
	return LevelsForProtocol(model, "")
}

// Some models expose a larger effort range on Responses than Chat.
func LevelsForProtocol(model, protocol string) []string {
	id := BaseID(model)
	if protocol == "openai-responses" && id == "gpt-6.3-astra" {
		return []string{"low", "medium", "high", "xhigh", "max"}
	}
	switch {
	case id == "gpt-6.3-astra", id == "gpt-6.2-astra", id == "gpt-6.2-sol", id == "gpt-6.1-sol":
		return []string{"low", "medium", "high", "xhigh"}
	case strings.HasPrefix(id, "gpt-5.1-codex-max"), strings.HasPrefix(id, "gpt-5.2-codex"), strings.HasPrefix(id, "gpt-5.3-codex"):
		return []string{"low", "medium", "high", "xhigh"}
	case id == "gpt-5.1", id == "gpt-5.1-chat-latest":
		return []string{"none", "low", "medium", "high"}
	case id == "gpt-5.2", id == "gpt-5.4", id == "gpt-5.4-mini", id == "gpt-5.4-nano", id == "gpt-5.5":
		return []string{"none", "low", "medium", "high", "xhigh"}
	case id == "gpt-5", id == "gpt-5-mini", id == "gpt-5-nano":
		return []string{"minimal", "low", "medium", "high"}
	case id == "o1", id == "o3", id == "o3-mini", id == "o4-mini":
		return []string{"low", "medium", "high"}
	case AdaptiveClaude(id):
		if strings.Contains(id, "-4-6") {
			return []string{"none", "low", "medium", "high", "max"}
		}
		return []string{"none", "low", "medium", "high", "xhigh", "max"}
	case strings.HasPrefix(id, "claude-sonnet-4"), strings.HasPrefix(id, "claude-opus-4"), strings.HasPrefix(id, "claude-haiku-4-5"), strings.HasPrefix(id, "claude-3-7-sonnet"):
		return []string{"none", "low", "medium", "high"}
	case strings.HasPrefix(id, "gemini-3-pro"):
		return []string{"low", "high"}
	case strings.HasPrefix(id, "gemini-3.1-pro"), strings.HasPrefix(id, "gemini-3.8-flash"), strings.HasPrefix(id, "gemini-4-carbon"), strings.HasPrefix(id, "gemini-2.5-pro"):
		return []string{"low", "medium", "high"}
	case strings.HasPrefix(id, "gemini-3-flash"), strings.HasPrefix(id, "gemini-3.1-flash"), strings.HasPrefix(id, "gemini-3.6-flash"):
		return []string{"minimal", "low", "medium", "high"}
	case id == "gemini-4-neon", id == "gemini-4-hydrogen":
		return []string{"low", "medium", "high", "xhigh"}
	case id == "gemini-helium":
		return []string{"minimal", "low", "medium", "high", "xhigh"}
	case strings.HasPrefix(id, "gemini-2.5-flash"):
		return []string{"none", "low", "medium", "high"}
	}
	return nil
}

func BaseID(model string) string {
	id := text(model)
	id = id[strings.LastIndexByte(id, '/')+1:]
	// Dated OpenAI snapshots keep the base model's effort set.
	if n := len(id); strings.HasPrefix(id, "gpt-") && n > 11 && id[n-11] == '-' && id[n-6] == '-' && id[n-3] == '-' {
		if _, err := time.Parse("2006-01-02", id[n-10:]); err == nil {
			id = id[:n-11]
		}
	}
	if strings.HasPrefix(id, "claude-") {
		id = strings.ReplaceAll(id, ".", "-")
	}
	return id
}

func AdaptiveClaude(id string) bool {
	for _, family := range []string{"claude-opus-", "claude-sonnet-", "claude-haiku-"} {
		if version, ok := strings.CutPrefix(id, family); ok {
			return strings.HasPrefix(version, "5-") || strings.HasPrefix(version, "4-6") || strings.HasPrefix(version, "4-7") || strings.HasPrefix(version, "4-8") || strings.HasPrefix(version, "4-9")
		}
	}
	return false
}

// Resolve respects exact provider-specific names first. Only translate aliases
// and high-end equivalents; don't silently turn an unsupported low setting up.
func Resolve(e string, levels []string) string {
	e = text(e)
	if e == "" {
		return ""
	}
	for _, level := range levels {
		if text(level) == e {
			return e
		}
	}
	if len(levels) == 2 && levels[0] == "low" && levels[1] == "high" && (e == "normal" || e == "medium") {
		return "high"
	}
	var equivalents []string
	switch e {
	case "disabled", "off", "none":
		equivalents = []string{"none", "off", "disabled"}
	case "normal", "standard", "medium":
		equivalents = []string{"medium", "normal"}
	case "ultra", "max":
		equivalents = []string{"max", "xhigh", "high"}
	case "xhigh", "extra-high", "extra_high", "x-high":
		equivalents = []string{"xhigh", "max", "high"}
	case "enabled", "on", "adaptive":
		equivalents = []string{"high"}
	}
	if len(levels) == 0 {
		if len(equivalents) > 0 {
			return equivalents[0]
		}
		return e
	}
	for _, value := range equivalents {
		if slices.ContainsFunc(levels, func(s string) bool { return text(s) == value }) {
			return value
		}
	}
	return ""
}

// Apply normalizes an attempt-local parameter map. Never mutate nested maps
// shared with the original request: a later fallback can have different levels.
func Apply(p map[string]any, levels []string) {
	raw := Read(p)
	if raw == "" {
		return
	}
	e := Resolve(raw, levels)
	for _, key := range []string{"reasoningEffort", "ReasoningEffort", "thinkingLevel", "thinking_level"} {
		delete(p, key)
	}
	if e == "" {
		delete(p, "reasoning_effort")
		delete(p, "thinking")
	} else {
		p["reasoning_effort"] = e
	}
	for _, key := range []string{"reasoning", "output_config"} {
		if p[key] == nil {
			continue
		}
		r := maps.Clone(object(p[key]))
		if e == "" {
			delete(r, "effort")
			delete(r, "enabled")
		} else if r["effort"] != nil {
			r["effort"] = e
		}
		if len(r) == 0 {
			delete(p, key)
		} else {
			p[key] = r
		}
	}
}

// Chat emits one effort spelling. Responses summary preferences and native
// Messages controls must not leak into a strict Chat Completions request.
func Chat(body map[string]any) {
	if effort := Read(body); effort != "" {
		body["reasoning_effort"] = effort
		delete(body, "thinking")
	}
	if r := object(body["reasoning"]); r != nil {
		r = maps.Clone(r)
		delete(r, "effort")
		delete(r, "summary")
		delete(r, "generate_summary")
		delete(r, "enabled")
		if len(r) == 0 {
			delete(body, "reasoning")
		} else {
			body["reasoning"] = r
		}
	}
}

// Responses copies continuation fields and merges the encrypted-content include
// without overwriting the client's other includes or summary preference.
func Responses(body, p map[string]any) {
	if id, _ := p["previous_response_id"].(string); id != "" {
		body["previous_response_id"] = id
	}
	r := maps.Clone(object(p["reasoning"]))
	include, _ := p["include"].([]any)
	if e := Read(p); e != "" {
		if r == nil {
			r = map[string]any{}
		}
		if e == "off" || e == "disabled" {
			e = "none"
		}
		r["effort"] = e
		delete(r, "enabled")
		if e != "none" && !slices.Contains(include, any("reasoning.encrypted_content")) {
			include = append(slices.Clone(include), "reasoning.encrypted_content")
		}
	}
	if len(include) > 0 {
		body["include"] = include
	}
	if len(r) > 0 {
		body["reasoning"] = r
	}
}
