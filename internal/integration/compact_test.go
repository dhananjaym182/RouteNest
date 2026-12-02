package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"routenest/internal/admin"
	"routenest/internal/compaction"
	"routenest/internal/domain"
	"routenest/internal/egress"
	"routenest/internal/platform"
	"routenest/internal/providerstate"
	"routenest/internal/routing"
	"routenest/internal/zen"
	"strings"
	"testing"
	"time"
)

// TestMaybeCompactFallsBackToClineSummary is the regression for "auto compact
// never works": zen returns 429, and the summary must still be produced through
// the Cline free chain instead of silently degrading to truncation.
func TestMaybeCompactFallsBackToClineSummary(t *testing.T) {
	t.Setenv(platform.DataDirEnv, t.TempDir())
	resetZenTestState(t)

	oldPool := getTestPool()
	oldConfig := admin.GetProxyConfig()
	oldTransport := egress.Client.Transport
	oldZenClient := zen.HTTPClient
	t.Cleanup(func() {
		setTestPool(oldPool)
		admin.SetProxyConfig(oldConfig)
		egress.Client.Transport = oldTransport
		zen.TransportMu.Lock()
		zen.HTTPClient = oldZenClient
		zen.TransportMu.Unlock()
	})

	cfg := admin.DefaultProxyConfig()
	cfg.ModelChain = []string{"summary-free"}
	cfg.OnlyFree = false
	admin.SetProxyConfig(cfg)

	setTestPool(&AccountPool{Accounts: []*Account{{
		AccountID:   "summary-account",
		Email:       "summary@example.com",
		AccessToken: "summary-token",
		ExpiresAt:   time.Now().Add(time.Hour).UnixMilli(),
		Status:      "active",
	}}})

	zenCfg := zen.DefaultConfig()
	zenCfg.Failover = true
	zenCfg.Compaction = zen.CompactConfig{Auto: true, Buffer: 100, KeepTokens: 200, MaxSummary: 64}
	autoHarvest := false
	zenCfg.SessionAutoHarvest = &autoHarvest
	zen.ConfigMu.Lock()
	zen.Config = zenCfg
	zen.ConfigMu.Unlock()
	zenScope := domain.AvailabilityScope{
		ProviderID: "opencode", CredentialID: "opencode:public", ModelID: "deepseek-v4-flash-free",
	}
	t.Cleanup(func() {
		if err := providerstate.Default().Recover(zenScope); err != nil {
			t.Errorf("clear Zen availability observation: %v", err)
		}
	})

	// Zen is healthy (not in its failover window) but rate-limited: the first
	// summary candidate must fail fast and hand over to the Cline free chain.
	zen.TransportMu.Lock()
	zen.HTTPClient = &http.Client{Transport: freeModelRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": []string{"3600"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Free usage limit reached"}}`)),
			Request:    req,
		}, nil
	})}
	zen.TransportMu.Unlock()

	var clineCalls int
	egress.Client.Transport = freeModelRoundTripper(func(req *http.Request) (*http.Response, error) {
		clineCalls++
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"SUMMARY-OK"}}]}`)),
			Request:    req,
		}, nil
	})

	msgs := make([]any, 0, 30)
	for i := 0; i < 30; i++ {
		msgs = append(msgs, map[string]any{"role": "user", "content": strings.Repeat("x", 120)})
	}
	params := map[string]any{"model": "deepseek-v4-flash-free", "messages": msgs}
	zm := Model{ID: "deepseek-v4-flash-free", Context: 1000, Output: 100}

	out := compaction.MaybeCompact(params, zm, "")
	if !out.Changed {
		t.Fatal("MaybeCompact did not compact an over-budget request")
	}
	if !strings.Contains(out.Note, "compacted via summary") {
		t.Fatalf("compaction degraded instead of summarising: %q", out.Note)
	}
	if clineCalls == 0 {
		t.Fatal("Cline free chain was never asked for a summary")
	}
	compacted, _ := params["messages"].([]any)
	found := false
	for _, raw := range compacted {
		mm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if c, _ := mm["content"].(string); strings.HasPrefix(c, "[Conversation Summary]") && strings.Contains(c, "SUMMARY-OK") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("compacted messages do not carry the summary: %+v", compacted)
	}
	keys := compaction.CompactStateKeys()
	if len(keys) == 0 {
		t.Fatal("compaction state was not persisted for the derived conversation key")
	}
	for _, key := range keys {
		if !strings.HasPrefix(key, "fp_") {
			t.Fatalf("expected a fingerprint session key, got %q", key)
		}
	}
}

// TestAutoCompactionProducesValidUpstreamBody verifies the full contract of a
// successful auto-compaction: MaybeCompact rewrites the conversation, and the
// body built for the upstream (routing.BuildUpstreamBody, used by every Cline
// and provider call) is a valid, smaller OpenAI request carrying the summary.
func TestAutoCompactionProducesValidUpstreamBody(t *testing.T) {
	t.Setenv(platform.DataDirEnv, t.TempDir())
	resetZenTestState(t)

	oldPool := getTestPool()
	oldConfig := admin.GetProxyConfig()
	oldTransport := egress.Client.Transport
	oldZenClient := zen.HTTPClient
	t.Cleanup(func() {
		setTestPool(oldPool)
		admin.SetProxyConfig(oldConfig)
		egress.Client.Transport = oldTransport
		zen.TransportMu.Lock()
		zen.HTTPClient = oldZenClient
		zen.TransportMu.Unlock()
	})

	cfg := admin.DefaultProxyConfig()
	cfg.ModelChain = []string{"summary-free"}
	cfg.OnlyFree = false
	admin.SetProxyConfig(cfg)
	setTestPool(&AccountPool{Accounts: []*Account{{
		AccountID:   "summary-account",
		Email:       "summary@example.com",
		AccessToken: "summary-token",
		ExpiresAt:   time.Now().Add(time.Hour).UnixMilli(),
		Status:      "active",
	}}})
	zenCfg := zen.DefaultConfig()
	zenCfg.Compaction = zen.CompactConfig{Auto: true, Buffer: 100, KeepTokens: 200, MaxSummary: 64}
	autoHarvest := false
	zenCfg.SessionAutoHarvest = &autoHarvest
	zen.ConfigMu.Lock()
	zen.Config = zenCfg
	zen.ConfigMu.Unlock()

	egress.Client.Transport = freeModelRoundTripper(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"SUMMARY-OK"}}]}`)),
			Request:    req,
		}, nil
	})

	// A tool-heavy history: each assistant tool_call is followed by its result,
	// interleaved with user turns, so the retained tail can land on a tool
	// message if the split is not tool-block aware.
	msgs := []any{map[string]any{"role": "system", "content": "sys"}}
	for i := 0; i < 12; i++ {
		id := "call_" + string(rune('a'+i))
		msgs = append(msgs,
			map[string]any{"role": "user", "content": strings.Repeat("u", 200)},
			map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{
				"id": id, "type": "function",
				"function": map[string]any{"name": "read_file", "arguments": `{"path":"a.go"}`},
			}}},
			map[string]any{"role": "tool", "tool_call_id": id, "content": strings.Repeat("x", 400)},
		)
	}
	params := map[string]any{"model": "summary-test-model", "messages": msgs}
	zm := domain.Model{ID: "summary-test-model", Context: 1000, Output: 100}

	out := compaction.MaybeCompact(params, zm, "")
	if !out.Changed || !strings.Contains(out.Note, "compacted via summary") {
		t.Fatalf("auto compaction did not summarise: %+v", out)
	}

	body := routing.BuildUpstreamBody(params, false)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	wire := string(raw)
	if !strings.Contains(wire, "[Conversation Summary]") || !strings.Contains(wire, "SUMMARY-OK") {
		t.Fatalf("upstream body lost the summary: %s", wire)
	}
	if strings.Contains(wire, `"type":"compaction"`) || strings.Contains(wire, `"type": "compaction"`) {
		t.Fatalf("upstream body contains an Anthropic-only compaction block: %s", wire)
	}
	wireMsgs, _ := body["messages"].([]any)
	if len(wireMsgs) >= len(msgs) {
		t.Fatalf("compaction did not shrink the history (%d -> %d)", len(msgs), len(wireMsgs))
	}
	seenCalls := map[string]bool{}
	bodyStarted := false
	for _, rawMsg := range wireMsgs {
		mm, ok := rawMsg.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		if role == "system" {
			continue
		}
		if !bodyStarted {
			if role == "tool" {
				t.Fatalf("compacted upstream body starts with an orphan tool result: %s", wire)
			}
			bodyStarted = true
		}
		switch role {
		case "assistant":
			if tcs, ok := mm["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					if tcm, ok := tc.(map[string]any); ok {
						if id, _ := tcm["id"].(string); id != "" {
							seenCalls[id] = true
						}
					}
				}
			}
		case "tool":
			id, _ := mm["tool_call_id"].(string)
			if !seenCalls[id] {
				t.Fatalf("compacted upstream body has a tool result without its call (id=%q): %s", id, wire)
			}
		}
	}
}
