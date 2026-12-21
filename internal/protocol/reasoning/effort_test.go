package reasoning

import (
	"maps"
	"testing"
)

func TestFallbackResolvesFromOriginalSetting(t *testing.T) {
	params := map[string]any{"reasoning": map[string]any{"effort": "ULTRA", "summary": "auto"}}
	if got := Track(params); got.Effort != "ultra" {
		t.Fatalf("request = %+v", got)
	}
	for _, tc := range []struct {
		levels []string
		want   string
	}{
		{[]string{"low", "medium"}, ""},
		{[]string{"low", "high"}, "high"},
		{[]string{"xhigh", "high"}, "xhigh"},
		{[]string{"xhigh", "max"}, "max"},
		{[]string{"xhigh", "max", "ultra"}, "ultra"},
	} {
		attempt := maps.Clone(params)
		Apply(attempt, tc.levels)
		body := map[string]any{}
		Responses(body, attempt)
		Record(attempt, body)
		if Read(params) != "ultra" || Read(body) != tc.want || Sent(params).Effort != tc.want {
			t.Fatalf("levels %v: request=%v body=%v sent=%v", tc.levels, params, body, Sent(params))
		}
	}
}

func TestPrivateTextIsNeverUsedAsLogLabel(t *testing.T) {
	p := map[string]any{"reasoning_effort": "arbitrary user text", "reasoning_content": "private"}
	got := Track(p)
	Record(p, p)
	if got.Effort != "other" || Sent(p).Effort != "other" {
		t.Fatal("untrusted value retained")
	}
}

func TestExplicitDisableAndBudget(t *testing.T) {
	p := map[string]any{"thinking": map[string]any{"type": "disabled"}, "reasoning_effort": "high"}
	Apply(p, []string{"none", "high"})
	Chat(p)
	if p["reasoning_effort"] != "none" || p["thinking"] != nil {
		t.Fatalf("off: %v", p)
	}
	for _, tc := range []struct {
		budget int
		effort string
	}{{1024, "low"}, {2048, "medium"}, {8000, "high"}, {16000, "xhigh"}, {32768, "max"}} {
		input := map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": tc.budget}}
		s := Track(input)
		Record(input, input)
		if s.Effort != tc.effort || s.Budget != tc.budget || Sent(input) != (Setting{Effort: "enabled", Budget: tc.budget}) {
			t.Errorf("budget %d: %+v %+v", tc.budget, s, Sent(input))
		}
	}
}

func TestProtocolSpecificLevelSelection(t *testing.T) {
	for _, tc := range []struct{ model, protocol, requested, want string }{
		{"gpt-6.3-astra", "openai-responses", "ultra", "max"},
		{"gpt-6.3-astra", "openai-chat", "max", "xhigh"},
		{"gemini-3-pro-preview", "gemini", "normal", "high"},
		{"gpt-5.4-2026-03-05", "openai-chat", "ultra", "xhigh"},
	} {
		if got := Resolve(tc.requested, LevelsForProtocol(tc.model, tc.protocol)); got != tc.want {
			t.Errorf("%v => %q", tc, got)
		}
	}
}
