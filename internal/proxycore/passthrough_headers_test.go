package proxycore

// Tests for the passthrough-header filter and the client request body cap
// (task #67). Both are opt-in via ProxyConfig and must be no-ops by default.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"routenest/internal/config"
)

func installPassthroughConfig(t *testing.T, enabled bool) {
	t.Helper()
	old := ConfigProvider
	cfg := config.DefaultProxy()
	cfg.PassthroughHeaders = enabled
	cfg.Normalize()
	ConfigProvider = func() *config.Proxy { return cfg }
	t.Cleanup(func() { ConfigProvider = old })
}

func TestCopyPassthroughHeadersDisabledByDefault(t *testing.T) {
	installPassthroughConfig(t, false)
	rec := httptest.NewRecorder()
	up := http.Header{}
	up.Set("X-Ratelimit-Requests", "42")
	copyPassthroughHeaders(rec, up)
	if rec.Header().Get("X-Ratelimit-Requests") != "" {
		t.Fatal("must not copy headers when disabled")
	}
}

func TestCopyPassthroughHeadersCopiesSafeBlocksUnsafe(t *testing.T) {
	installPassthroughConfig(t, true)
	rec := httptest.NewRecorder()
	up := http.Header{}
	up.Set("X-Ratelimit-Requests", "42")
	up.Set("X-Request-Id", "req-1")
	up.Set("Retry-After", "30")
	up.Set("Content-Type", "application/json")
	up.Set("Content-Length", "123")
	up.Set("Transfer-Encoding", "chunked")
	up.Set("Set-Cookie", "session=abc")
	up.Set("Authorization", "Bearer x")
	up.Add("X-Multi", "a")
	up.Add("X-Multi", "b")
	up.Set("X-Huge", strings.Repeat("z", 600))
	up.Set("X-Api-Key", "secret")
	up.Set("Access-Control-Allow-Origin", "*")
	copyPassthroughHeaders(rec, up)

	h := rec.Header()
	for want, val := range map[string]string{
		"X-Ratelimit-Requests": "42",
		"X-Request-Id":         "req-1",
		"Retry-After":          "30",
	} {
		if h.Get(want) != val {
			t.Fatalf("%s = %q, want %q", want, h.Get(want), val)
		}
	}
	if len(h.Values("X-Multi")) != 2 {
		t.Fatalf("multi-value header must be fully copied, got %v", h.Values("X-Multi"))
	}
	for _, blocked := range []string{
		"Content-Type", "Content-Length", "Transfer-Encoding",
		"Set-Cookie", "Authorization", "X-Huge", "X-Api-Key",
		"Access-Control-Allow-Origin",
	} {
		if h.Get(blocked) != "" {
			t.Fatalf("unsafe header %s must not be copied", blocked)
		}
	}
}

func TestCopyPassthroughHeadersNilUpstream(t *testing.T) {
	installPassthroughConfig(t, true)
	rec := httptest.NewRecorder()
	copyPassthroughHeaders(rec, nil) // must not panic
}

func TestWithBodyLimitRejectsOversizedBody(t *testing.T) {
	old := ConfigProvider
	cfg := config.DefaultProxy()
	cfg.MaxRequestBodyBytes = 16
	cfg.Normalize()
	ConfigProvider = func() *config.Proxy { return cfg }
	t.Cleanup(func() { ConfigProvider = old })

	var readErr error
	handler := withBodyLimit(16)(func(w http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
		if readErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(readErr.Error()))
		}
	})

	srv := httptest.NewServer(handler)
	defer srv.Close()

	// Oversized body: middleware returns 413 before handler runs.
	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(strings.Repeat("a", 64)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body must return 413: status=%d body=%q", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "request_too_large") {
		t.Fatalf("error type must be request_too_large: body=%q", body)
	}

	// Within limit: reads fine, handler runs.
	resp2, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || readErr != nil {
		t.Fatalf("small body must pass: status=%d err=%v", resp2.StatusCode, readErr)
	}
}

func TestWithBodyLimitDisabledPassesEverything(t *testing.T) {
	installPassthroughConfig(t, false) // MaxRequestBodyBytes zero
	big := strings.Repeat("b", 1<<20)
	var got string
	handler := withBodyLimit(0)(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if len(got) != len(big) {
		t.Fatalf("disabled limit must pass full body, got %d bytes", len(got))
	}
}
