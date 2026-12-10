package contextsaving

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"routenest/internal/config"
)

func toolMessages() []any {
	return []any{
		map[string]any{"role": "system", "content": "sys"},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": strings.Repeat("x", 4000)},
		map[string]any{"role": "assistant", "content": strings.Repeat("y", 1000)},
	}
}

func TestCompressParamsDisabledAndBypass(t *testing.T) {
	params := map[string]any{"messages": toolMessages()}
	receipt := CompressParams(context.Background(), config.ContextSaver{}, "m", params)
	if receipt.Applied || receipt.Skipped != "disabled" {
		t.Fatalf("disabled receipt = %+v", receipt)
	}

	params = map[string]any{"messages": toolMessages(), config.ContextSaverBypassParam: true}
	receipt = CompressParams(context.Background(), config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineHeadroom, URL: "http://127.0.0.1:1"}, "m", params)
	if receipt.Applied || receipt.Skipped != "bypass" {
		t.Fatalf("bypass receipt = %+v", receipt)
	}
	if _, ok := params[config.ContextSaverBypassParam]; ok {
		t.Fatal("bypass marker must be consumed")
	}
}

func TestCompressParamsTokenThreshold(t *testing.T) {
	params := map[string]any{"messages": toolMessages()}
	receipt := CompressParams(context.Background(), config.ContextSaver{
		Enabled:   true,
		Engine:    config.ContextSaverEngineNative,
		MinTokens: 100000,
	}, "m", params)
	if receipt.Applied || receipt.Skipped != "below_min_tokens" {
		t.Fatalf("threshold receipt = %+v", receipt)
	}
	if receipt.EstimatedInputTokens <= 0 || receipt.EstimatedInputTokens >= 100000 {
		t.Fatalf("estimated input tokens = %d, want a positive value below the threshold", receipt.EstimatedInputTokens)
	}
}

func TestCompressParamsHeadroomSuccess(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		var req struct {
			Messages []any  `json:"messages"`
			Model    string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		if req.Model != "gpt-test" {
			t.Errorf("model = %q", req.Model)
		}
		out := make([]any, len(req.Messages))
		for i, m := range req.Messages {
			mm := m.(map[string]any)
			cm := map[string]any{"role": mm["role"]}
			cm["content"] = strings.Repeat("z", 100)
			out[i] = cm
		}
		json.NewEncoder(w).Encode(map[string]any{"messages": out})
	}))
	defer srv.Close()

	params := map[string]any{"messages": toolMessages()}
	policy := config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineHeadroom, URL: srv.URL, TimeoutMs: 2000, MinTokens: 1}
	receipt := CompressParams(context.Background(), policy, "gpt-test", params)
	if !receipt.Applied {
		t.Fatalf("receipt = %+v", receipt)
	}
	if gotPath != "/v1/compress" {
		t.Fatalf("path = %q", gotPath)
	}
	if receipt.BytesBefore <= receipt.BytesAfter || receipt.EstimatedTokensSaved <= 0 {
		t.Fatalf("receipt = %+v", receipt)
	}
	if receipt.MessagesCompressed == 0 {
		t.Fatalf("expected compressed messages: %+v", receipt)
	}
	msgs, _ := params["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages changed: %v", msgs)
	}
}

func TestCompressParamsFailOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer srv.Close()

	original := toolMessages()
	params := map[string]any{"messages": original}
	policy := config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineHeadroom, URL: srv.URL, TimeoutMs: 1000, MinTokens: 1}
	receipt := CompressParams(context.Background(), policy, "m", params)
	if receipt.Applied {
		t.Fatalf("should fail open: %+v", receipt)
	}
	if receipt.Error == "" {
		t.Fatalf("expected error receipt: %+v", receipt)
	}
	if len(params["messages"].([]any)) != len(original) {
		t.Fatal("params mutated on failure")
	}
}

func TestCompressParamsRejectsShapeChange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"messages": []any{
			map[string]any{"role": "system", "content": "sys"},
			map[string]any{"role": "tool", "content": "short"},
		}})
	}))
	defer srv.Close()

	params := map[string]any{"messages": toolMessages()}
	policy := config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineHeadroom, URL: srv.URL, TimeoutMs: 1000, MinTokens: 1}
	receipt := CompressParams(context.Background(), policy, "m", params)
	if receipt.Applied {
		t.Fatalf("shape change must be rejected: %+v", receipt)
	}
	if !strings.Contains(receipt.Error, "message count") {
		t.Fatalf("receipt = %+v", receipt)
	}
}

func TestCompressParamsNoReduction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []any `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		json.NewEncoder(w).Encode(map[string]any{"messages": req.Messages})
	}))
	defer srv.Close()

	params := map[string]any{"messages": toolMessages()}
	policy := config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineHeadroom, URL: srv.URL, TimeoutMs: 1000, MinTokens: 1}
	receipt := CompressParams(context.Background(), policy, "m", params)
	if receipt.Applied || receipt.Skipped != "no_reduction" {
		t.Fatalf("receipt = %+v", receipt)
	}
}

func TestHeadroomEndpoint(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:8787":               "http://127.0.0.1:8787/v1/compress",
		"http://127.0.0.1:8787/":              "http://127.0.0.1:8787/v1/compress",
		"http://127.0.0.1:8787/v1/compress":   "http://127.0.0.1:8787/v1/compress",
		"http://127.0.0.1:8787/base?x=1#frag": "http://127.0.0.1:8787/base/v1/compress",
	}
	for in, want := range cases {
		got, err := HeadroomEndpoint(in)
		if err != nil || got != want {
			t.Errorf("HeadroomEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := HeadroomEndpoint("http://user:pass@127.0.0.1:8787"); err == nil {
		t.Fatal("credentials in URL must be rejected")
	}
	if _, err := HeadroomEndpoint("ftp://127.0.0.1"); err == nil {
		t.Fatal("non-http scheme must be rejected")
	}
}
