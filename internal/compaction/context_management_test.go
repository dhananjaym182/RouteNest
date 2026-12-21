package compaction

import (
	"context"
	"encoding/json"
	"testing"

	"routenest/internal/zen"
)

func TestContextManagementParse(t *testing.T) {
	raw := []byte(`{"edits":[{"type":"compact_20260112","trigger":{"type":"input_tokens","value":10},"pause_after_compaction":true},{"type":"clear_tool_uses_20250919","trigger":{"type":"input_tokens","value":1},"keep":{"type":"tool_uses","value":1}},{"type":"clear_thinking_20251015"}]}`)
	cfg, err := parseCMConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || len(cfg.Edits) != 3 {
		t.Fatalf("expected 3 edits, got %v", cfg)
	}
	if cfg.Edits[0].Type != "compact_20260112" || !cfg.Edits[0].PauseAfterCompact {
		t.Fatalf("compact edit parsed wrong: %+v", cfg.Edits[0])
	}
	if cfg.Edits[1].Type != "clear_tool_uses_20250919" {
		t.Fatalf("clear_tool_uses edit parsed wrong: %+v", cfg.Edits[1])
	}
	if cfg.Edits[2].Type != "clear_thinking_20251015" {
		t.Fatalf("clear_thinking edit parsed wrong: %+v", cfg.Edits[2])
	}
}

func TestApplyContextManagementHonorsAutoToggle(t *testing.T) {
	resetZenState(t)
	off := zen.DefaultConfig()
	off.Compaction.Auto = false
	zen.ConfigMu.Lock()
	zen.Config = off
	zen.ConfigMu.Unlock()

	raw := json.RawMessage(`{"edits":[{"type":"clear_tool_uses_20250919","trigger":{"type":"input_tokens","value":1},"keep":{"type":"tool_uses","value":1}},{"type":"compact_20260112","trigger":{"type":"input_tokens","value":1}}]}`)
	makeParams := func() map[string]any {
		return map[string]any{
			"model": "m",
			"messages": []any{
				map[string]any{"role": "user", "content": "hi"},
				map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{
					"id": "t1", "type": "function", "function": map[string]any{"name": "foo", "arguments": "{}"},
				}}},
				map[string]any{"role": "tool", "tool_call_id": "t1", "content": "big result 1"},
				map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{
					"id": "t2", "type": "function", "function": map[string]any{"name": "foo", "arguments": "{}"},
				}}},
				map[string]any{"role": "tool", "tool_call_id": "t2", "content": "big result 2"},
			},
		}
	}
	params := makeParams()
	before, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ApplyContextManagement(context.Background(), "m", raw, params)
	if err != nil {
		t.Fatal(err)
	}
	if res == nil {
		t.Fatal("expected a CM result")
	}
	if res.Compacted || res.CompactionStatus != "skipped" {
		t.Fatalf("compaction ran while auto is off: %+v", res)
	}
	if len(res.AppliedEdits) == 0 || res.AppliedEdits[0].Status != "disabled" || res.AppliedEdits[0].ClearedToolUses != 0 {
		t.Fatalf("clear tool uses ran while auto is off: %+v", res.AppliedEdits)
	}
	after, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("context management mutated request while auto compaction was off")
	}

	on := zen.DefaultConfig()
	on.Compaction.Auto = true
	zen.ConfigMu.Lock()
	zen.Config = on
	zen.ConfigMu.Unlock()
	clearOnly := json.RawMessage(`{"edits":[{"type":"clear_tool_uses_20250919","trigger":{"type":"input_tokens","value":1},"keep":{"type":"tool_uses","value":1}}]}`)
	params = makeParams()
	res, err = ApplyContextManagement(context.Background(), "m", clearOnly, params)
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || len(res.AppliedEdits) == 0 || res.AppliedEdits[0].Status != "applied" || res.AppliedEdits[0].ClearedToolUses == 0 {
		t.Fatalf("clear tool uses did not run while auto is on: %+v", res)
	}
}
