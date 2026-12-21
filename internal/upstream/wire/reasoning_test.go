package wire

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestNativeThinkingLevels(t *testing.T) {
	for _, tc := range []struct{ model, effort, want string }{
		{"claude-opus-4-7", "ultra", "max"}, {"claude-sonnet-4-6", "xhigh", "max"},
		{"claude-opus-4-7", "xhigh", "xhigh"}, {"claude-opus-4-7", "normal", "medium"},
	} {
		req, err := anthropicRequest(context.Background(), "https://test/v1", "", nil, tc.model, map[string]any{"reasoning_effort": tc.effort})
		body := decodeThinkingRequest(t, req, err)
		thinking, _ := body["thinking"].(map[string]any)
		config, _ := body["output_config"].(map[string]any)
		if thinking["type"] != "adaptive" || config["effort"] != tc.want {
			t.Errorf("%s/%s: %v", tc.model, tc.effort, body)
		}
	}
	for _, tc := range []struct{ model, effort, want string }{
		{"gemini-3-flash-preview", "ultra", "HIGH"}, {"gemini-3-flash-preview", "normal", "MEDIUM"},
		{"gemini-3-pro-preview", "medium", "HIGH"}, {"gemini-4-neon", "xhigh", "XHIGH"},
	} {
		req, err := geminiRequest(context.Background(), "https://test/v1", "", nil, tc.model, map[string]any{"reasoning_effort": tc.effort})
		body := decodeThinkingRequest(t, req, err)
		gen, _ := body["generationConfig"].(map[string]any)
		cfg, _ := gen["thinkingConfig"].(map[string]any)
		if cfg["thinkingLevel"] != tc.want || cfg["thinkingBudget"] != nil {
			t.Errorf("%s/%s: %v", tc.model, tc.effort, body)
		}
	}
}

func decodeThinkingRequest(t *testing.T, req *http.Request, err error) map[string]any {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer req.Body.Close()
	var body map[string]any
	if err = json.NewDecoder(req.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestThinkingBudgetAndDisabledControls(t *testing.T) {
	for _, tc := range []struct {
		params map[string]any
		want   float64
	}{
		{map[string]any{"reasoning_effort": "xhigh", "max_tokens": 20000}, 16384},
		{map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": 2048}}, 2048},
		{map[string]any{"reasoning_effort": "high", "max_tokens": 3000}, 2999},
	} {
		req, err := anthropicRequest(context.Background(), "https://test/v1", "", nil, "claude-sonnet-4-5", tc.params)
		body := decodeThinkingRequest(t, req, err)
		cfg, _ := body["thinking"].(map[string]any)
		if cfg["budget_tokens"] != tc.want {
			t.Errorf("%v: got %v", tc.params, body)
		}
	}
	req, err := responsesRequest(context.Background(), "https://test/v1", "", nil, "gpt-5.4", map[string]any{"reasoning_effort": "off"})
	body := decodeThinkingRequest(t, req, err)
	if body["reasoning"].(map[string]any)["effort"] != "none" || body["include"] != nil {
		t.Errorf("off = %v", body)
	}
}
