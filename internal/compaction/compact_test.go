package compaction

import (
	"bytes"
	"encoding/json"
	"routenest/internal/domain"
	"routenest/internal/zen"
	"strings"
	"testing"
	"time"
)

// resetZenState restores Zen-owned mutable state and clears compaction state
// between tests.
func resetZenState(t *testing.T) {
	t.Helper()
	zen.RemoteEnabledMu.Lock()
	oldZenEnabled := zen.RemoteEnabled
	zen.RemoteEnabled = false
	zen.RemoteEnabledMu.Unlock()

	zen.ConfigMu.Lock()
	oldCfg := zen.Config
	zen.Config = nil
	zen.ConfigMu.Unlock()

	zen.StateMu.Lock()
	oldCount, oldUntil := zen.FailCount, zen.FailUntil
	zen.FailCount, zen.FailUntil = 0, time.Time{}
	zen.StateMu.Unlock()

	compactStatesMu.Lock()
	oldStates := compactStates
	compactStates = make(map[string]*compactState)
	compactStatesMu.Unlock()

	t.Cleanup(func() {
		zen.RemoteEnabledMu.Lock()
		zen.RemoteEnabled = oldZenEnabled
		zen.RemoteEnabledMu.Unlock()
		zen.ConfigMu.Lock()
		zen.Config = oldCfg
		zen.ConfigMu.Unlock()
		zen.StateMu.Lock()
		zen.FailCount, zen.FailUntil = oldCount, oldUntil
		zen.StateMu.Unlock()
		compactStatesMu.Lock()
		compactStates = oldStates
		compactStatesMu.Unlock()
	})
}

// TestEstimateRequestTokensIsConservative locks down the estimator switch:
// tool schemas and non-ASCII text must count, and ASCII must be estimated at
// ~3 chars/token instead of the old JSON-bytes/4 (~4 chars/token).
func TestEstimateRequestTokensIsConservative(t *testing.T) {
	base := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": strings.Repeat("a", 300)}},
	}
	if got := estimateRequestTokens(base); got < 100 {
		t.Fatalf("300 ASCII chars estimated at %d tokens, want >= 100", got)
	}
	toolSchema := map[string]any{
		"name":        "edit_file",
		"description": "edit a file on disk",
		"parameters":  map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
	}
	withTools := map[string]any{
		"messages": base["messages"],
		"tools":    []any{map[string]any{"type": "function", "function": toolSchema}},
	}
	if estimateRequestTokens(withTools) <= estimateRequestTokens(base) {
		t.Fatal("tool schemas must contribute to the input token estimate")
	}
	cjk := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": strings.Repeat("中", 300)}},
	}
	if got := estimateRequestTokens(cjk); got < 250 {
		t.Fatalf("300 CJK chars estimated at %d tokens, want >= 250", got)
	}
}

// TestSummaryCandidatesSkipZenWhenDegraded ensures a rate-limited zen window
// does not make every compaction wait through zen retries before falling back.
func TestSummaryCandidatesSkipZenWhenDegraded(t *testing.T) {
	resetZenState(t)
	cfg := zen.DefaultConfig()
	cfg.Failover = true
	cfg.FailoverCount = 1
	zen.ConfigMu.Lock()
	zen.Config = cfg
	zen.ConfigMu.Unlock()
	zen.MarkFail()

	for _, m := range summaryModelCandidates("deepseek-v4-flash-free") {
		if _, ok := zen.ResolveInfo(m); ok {
			t.Fatalf("summary candidates include zen model %q while zen is degraded: %v", m, summaryModelCandidates("deepseek-v4-flash-free"))
		}
	}
}

func TestSummaryCandidatesKeepExplicitClineModelWhenZenIsDegraded(t *testing.T) {
	resetZenState(t)
	cfg := zen.DefaultConfig()
	cfg.Failover = true
	cfg.FailoverCount = 1
	zen.ConfigMu.Lock()
	zen.Config = cfg
	zen.ConfigMu.Unlock()
	zen.MarkFail()

	got := summaryModelCandidates("cl/summary-model")
	if len(got) != 1 || got[0] != "cl/summary-model" {
		t.Fatalf("summary candidates = %v, want explicit non-Zen family route", got)
	}
}

func TestSummaryCandidatesDoNotEscapeToFreeOrSiblingZenModels(t *testing.T) {
	resetZenState(t)
	got := summaryModelCandidates("qualified/family-model")
	if len(got) != 1 || got[0] != "qualified/family-model" {
		t.Fatalf("summary candidates = %v, want only the request's explicit model", got)
	}
}

// TestEstimateJSONStaysByteBased keeps the legacy helper semantics used by
// callers that only need a coarse payload size.
func TestEstimateJSONStaysByteBased(t *testing.T) {
	v := map[string]any{"k": strings.Repeat("x", 40)}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if got := estimateJSON(v); got != len(b)/4 {
		t.Fatalf("estimateJSON = %d, want %d", got, len(b)/4)
	}
}

// ============ 压缩核心逻辑测试 ============

func TestSelectRecentBudgetSplit(t *testing.T) {
	msgs := []string{
		strings.Repeat("a", 800), // ~200 tokens
		strings.Repeat("b", 800), // ~200 tokens
		strings.Repeat("c", 80),  // ~20 tokens
	}
	// estimateText is conservative (~3 ASCII chars/token), so 500 tokens keeps
	// the last two messages (266+26) and overflows the first (266 -> split 1).
	sel := selectRecent(msgs, 500)
	if sel == nil {
		t.Fatal("expected selection")
	}
	if sel.split != 1 {
		t.Errorf("split=%d want 1 (last two messages fit)", sel.split)
	}
	recentText := strings.Join(sel.recent, "\n")
	if !strings.Contains(recentText, strings.Repeat("b", 10)) || !strings.Contains(recentText, "cccc") {
		t.Error("recent should contain tail messages/suffix")
	}
	if len(sel.head) == 0 || !strings.HasPrefix(sel.head[0], "aaaa") {
		t.Error("head should contain overflowed prefix")
	}
}

func TestSerializeMsgRoles(t *testing.T) {
	user := map[string]any{"role": "user", "content": "hello"}
	if s := serializeMsg(user); !strings.HasPrefix(s, "[User]: hello") {
		t.Errorf("user serialize: %q", s)
	}
	tool := map[string]any{"role": "tool", "content": strings.Repeat("x", 3000)}
	s := serializeMsg(tool)
	if len(s) > toolOutputMaxChars+50 {
		t.Errorf("tool output not truncated: %d", len(s))
	}
	asst := map[string]any{
		"role":    "assistant",
		"content": "doing it",
		"tool_calls": []any{map[string]any{
			"id": "c1", "type": "function",
			"function": map[string]any{"name": "edit_file", "arguments": `{"path":"a.go"}`},
		}},
	}
	s = serializeMsg(asst)
	if !strings.Contains(s, `[Assistant]: doing it`) || !strings.Contains(s, "[Assistant tool call]: edit_file") {
		t.Errorf("assistant serialize: %q", s)
	}
}

// TestSelectRecentMessagesKeepsToolBlockIntact ensures a budget boundary that
// lands inside a tool-use block widens the retained tail instead of leaving a
// `tool` result whose assistant tool_calls message was summarized away.
func TestSelectRecentMessagesKeepsToolBlockIntact(t *testing.T) {
	messages := []any{
		map[string]any{"role": "system", "content": "sys"},
		map[string]any{"role": "user", "content": "start"},
		map[string]any{
			"role":    "assistant",
			"content": "",
			"tool_calls": []any{map[string]any{
				"id": "c1", "type": "function",
				"function": map[string]any{"name": "read_file", "arguments": `{"path":"a.go"}`},
			}},
		},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": strings.Repeat("x", 1000)},
	}

	sel := selectRecentMessages(messages, 100)
	if sel == nil {
		t.Fatal("expected a selection")
	}
	if sel.split != 2 {
		t.Fatalf("split=%d want 2 (retain assistant tool_calls + tool result)", sel.split)
	}
	if messageRole(messages[sel.split]) != "assistant" {
		t.Fatalf("retained tail starts with %q, want assistant", messageRole(messages[sel.split]))
	}
	if !strings.Contains(sel.recent[0], "[Assistant tool call]: read_file") {
		t.Fatalf("retained tail lost the tool call: %q", sel.recent[0])
	}
}

// TestFallbackTruncateDropsOrphanToolResults ensures backward truncation never
// keeps a `tool` message without its preceding assistant tool_calls.
func TestFallbackTruncateDropsOrphanToolResults(t *testing.T) {
	resetZenState(t)
	cfg := zen.DefaultConfig()
	cfg.Compaction.Auto = true
	zen.ConfigMu.Lock()
	zen.Config = cfg
	zen.ConfigMu.Unlock()
	params := map[string]any{"messages": []any{
		map[string]any{"role": "system", "content": "sys"},
		map[string]any{
			"role":    "assistant",
			"content": "",
			"tool_calls": []any{map[string]any{
				"id": "c1", "type": "function",
				"function": map[string]any{"name": "read_file", "arguments": strings.Repeat("a", 2000)},
			}},
		},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": strings.Repeat("x", 300)},
		map[string]any{"role": "user", "content": "continue"},
	}}
	out := FallbackTruncate(params, domain.Model{ID: "test", Context: 1000, Output: 100})
	if !out.Changed {
		t.Fatal("expected truncation")
	}
	msgs, _ := params["messages"].([]any)
	bodyStarted := false
	for _, raw := range msgs {
		role := messageRole(raw)
		if role == "system" {
			continue
		}
		if !bodyStarted {
			if role == "tool" {
				t.Fatalf("truncated history starts with an orphan tool result: %v", msgs)
			}
			bodyStarted = true
		}
	}
}

func TestClampCompactTriggerUsesModelWindow(t *testing.T) {
	// Claude Code's trigger assumes a 200k window; the model only has 128k and
	// 20k must stay reserved, so compaction must fire by 108k.
	if got := clampCompactTrigger(200000, 20000, 128000); got != 108000 {
		t.Fatalf("clamped trigger=%d want 108000", got)
	}
	if got := clampCompactTrigger(90000, 20000, 128000); got != 90000 {
		t.Fatalf("lower client trigger should win, got %d", got)
	}
	if got := clampCompactTrigger(200000, 20000, 0); got != 200000 {
		t.Fatalf("unknown context should leave trigger unchanged, got %d", got)
	}
}

func TestEffectiveCompactContextHonorsModelWindow(t *testing.T) {
	cases := []struct {
		name  string
		model domain.Model
		want  int
	}{
		{"locked 1M", domain.Model{Context: 1048576, MetaLocked: true}, 1048576},
		{"unlocked 1M", domain.Model{Context: 1048576}, 1048576},
		{"remote synthetic 1M", domain.Model{ID: "remote/unknown", Source: "remote", Context: 1048576}, DefaultCompactContext},
		{"remote known 1M", domain.Model{ID: "google/gemini-3.8-flash", Source: "remote", Context: 1048576}, 1048576},
		{"remote locked synthetic-looking 1M", domain.Model{ID: "remote/unknown", Source: "remote", Context: 1048576, MetaLocked: true}, 1048576},
		{"catalog window", domain.Model{Context: 32000}, 32000},
		{"unknown", domain.Model{}, DefaultCompactContext},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EffectiveCompactContext(tc.model); got != tc.want {
				t.Fatalf("EffectiveCompactContext(%+v) = %d, want %d", tc.model, got, tc.want)
			}
		})
	}
}

// A 1M-window model with ~160K tokens in the request must not be compacted;
// the retired 128K ceiling used to fire well before the real window.
func TestMaybeCompactHonorsLargeModelWindow(t *testing.T) {
	resetZenState(t)
	cfg := zen.DefaultConfig()
	cfg.Compaction.Auto = true
	zen.ConfigMu.Lock()
	zen.Config = cfg
	zen.ConfigMu.Unlock()

	params := map[string]any{
		"model": "wide-model",
		"messages": []any{
			map[string]any{"role": "user", "content": strings.Repeat("x", 500000)},
		},
	}
	before, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	zm := domain.Model{ID: "wide-model", Context: 1048576, Output: 32768}
	if out := MaybeCompact(params, zm, ""); out.Changed {
		t.Fatalf("compaction fired below the model window: %+v", out)
	}
	after, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("messages changed below the model window")
	}
}

func TestFallbackTruncateHonorsAutoToggle(t *testing.T) {
	resetZenState(t)
	cfg := zen.DefaultConfig()
	cfg.Compaction.Auto = false
	zen.ConfigMu.Lock()
	zen.Config = cfg
	zen.ConfigMu.Unlock()
	params := map[string]any{"messages": []any{
		map[string]any{"role": "user", "content": strings.Repeat("x", 4000)},
	}}
	before, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if out := FallbackTruncate(params, domain.Model{ID: "m", Context: 1000, Output: 100}); out.Changed {
		t.Fatalf("fallback truncation ran while compaction was disabled: %+v", out)
	}
	after, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("fallback truncation mutated messages while disabled")
	}
}

func TestRetryTruncateHonorsAutoToggle(t *testing.T) {
	resetZenState(t)
	makeParams := func() map[string]any {
		msgs := make([]any, 0, 30)
		for i := 0; i < 30; i++ {
			msgs = append(msgs, map[string]any{"role": "user", "content": strings.Repeat("x", 400)})
		}
		return map[string]any{"model": "m", "messages": msgs}
	}
	cfg := zen.DefaultConfig()
	cfg.Compaction.Auto = false
	zen.ConfigMu.Lock()
	zen.Config = cfg
	zen.ConfigMu.Unlock()

	off := makeParams()
	before, err := json.Marshal(off)
	if err != nil {
		t.Fatal(err)
	}
	if _, changed := RetryTruncate(off, domain.Model{ID: "m", Context: 1000, Output: 100}); changed {
		t.Fatal("retry truncation ran while compaction was disabled")
	}
	after, err := json.Marshal(off)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("messages changed while compaction was disabled")
	}

	on := zen.DefaultConfig()
	on.Compaction.Auto = true
	zen.ConfigMu.Lock()
	zen.Config = on
	zen.ConfigMu.Unlock()
	params := makeParams()
	if out, changed := RetryTruncate(params, domain.Model{ID: "m", Context: 1000, Output: 100}); !changed {
		t.Fatalf("retry truncation did not run while compaction was enabled: %+v", out)
	}
}

func TestMaybeCompactRespectsAutoToggle(t *testing.T) {
	resetZenState(t)
	cfg := zen.DefaultConfig()
	cfg.Compaction = zen.CompactConfig{Auto: false, Buffer: 100, KeepTokens: 200, MaxSummary: 64}
	zen.ConfigMu.Lock()
	zen.Config = cfg
	zen.ConfigMu.Unlock()

	if AutoEnabled() {
		t.Fatal("AutoEnabled must follow the saved compaction switch")
	}
	msgs := make([]any, 0, 30)
	for i := 0; i < 30; i++ {
		msgs = append(msgs, map[string]any{"role": "user", "content": strings.Repeat("x", 400)})
	}
	params := map[string]any{"model": "m", "messages": msgs}
	before, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	out := MaybeCompact(params, domain.Model{ID: "m", Context: 1000, Output: 100}, "")
	if out.Changed {
		t.Fatalf("compaction ran while disabled: %+v", out)
	}
	after, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("messages changed while compaction was disabled")
	}
}

func TestEstimateJSONAndCompactDisabled(t *testing.T) {
	cfg := zen.GetConfig()
	if cfg.Compaction.Buffer <= 0 {
		t.Error("default compaction buffer should be positive")
	}
	params := map[string]any{
		"model":    "m",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}
	bts, _ := json.Marshal(params)
	if estimateJSON(params) != len(bts)/4 {
		t.Error("estimateJSON should be len/4")
	}
}
