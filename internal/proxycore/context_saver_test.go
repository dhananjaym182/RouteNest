package proxycore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"routenest/internal/config"
	"routenest/internal/domain"
)

func TestStartUnifiedDispatchAppliesContextSaver(t *testing.T) {
	calls := 0
	headroom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req struct {
			Messages []any `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		out := make([]any, len(req.Messages))
		for i, m := range req.Messages {
			mm, _ := m.(map[string]any)
			out[i] = map[string]any{"role": mm["role"], "content": "compressed"}
		}
		json.NewEncoder(w).Encode(map[string]any{"messages": out})
	}))
	defer headroom.Close()

	cfg := defaultProxyConfig()
	cfg.ContextSaver = config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineHeadroom, URL: headroom.URL, TimeoutMs: 2000, MinTokens: 1}
	setProxyConfig(cfg)
	t.Cleanup(func() { setProxyConfig(defaultProxyConfig()) })

	params := map[string]any{"model": "free", "messages": []any{
		map[string]any{"role": "system", "content": "sys"},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": strings.Repeat("x", 2000)},
	}}
	reqLog := &domain.RequestLog{}
	// The dispatch itself is expected to fail without an account pool; the
	// compression receipt and rewritten params are what this test asserts.
	_, _ = startUnifiedDispatch(context.Background(), params, false, "chat", "", reqLog)

	if calls == 0 {
		t.Fatal("Headroom was never called")
	}
	if reqLog.ContextSaver == nil {
		t.Fatal("context saver receipt was not recorded")
	}
	if reqLog.ContextSaver.EstimatedTokensSaved <= 0 || reqLog.ContextSaver.BytesAfter >= reqLog.ContextSaver.BytesBefore {
		t.Fatalf("receipt = %+v", reqLog.ContextSaver)
	}
	msgs, _ := params["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", msgs)
	}
	if content, _ := msgs[1].(map[string]any)["content"].(string); content != "compressed" {
		t.Fatalf("compressed message not applied: %v", msgs[1])
	}

	// Per-request opt-out must skip the compressor entirely.
	before := calls
	params = map[string]any{"model": "free", "messages": []any{
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": strings.Repeat("x", 2000)},
	}}
	params[config.ContextSaverBypassParam] = true
	reqLog = &domain.RequestLog{}
	_, _ = startUnifiedDispatch(context.Background(), params, false, "chat", "", reqLog)
	if calls != before {
		t.Fatalf("bypass still called Headroom: %d -> %d", before, calls)
	}
	if reqLog.ContextSaver != nil {
		t.Fatalf("bypass recorded a receipt: %+v", reqLog.ContextSaver)
	}
}
