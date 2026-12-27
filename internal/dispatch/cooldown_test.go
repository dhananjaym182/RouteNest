package dispatch

import (
	"net/http"
	"testing"
	"time"
)

func TestRateLimitedByBody(t *testing.T) {
	for _, body := range []string{"Quota exceeded", "RATE LIMIT", "insufficient funds", "billing issue", "payment required", "ResourceExhausted"} {
		if !RateLimitedByBody(body) {
			t.Fatalf("expected limited: %q", body)
		}
	}
	if RateLimitedByBody("model not found") {
		t.Fatal("unexpected limit")
	}
}

func TestIsRateLimited(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   bool
	}{
		{http.StatusTooManyRequests, "", true},
		{http.StatusServiceUnavailable, "", true},
		{http.StatusBadGateway, "overloaded", true},
		{http.StatusForbidden, "busy", true},
		{http.StatusBadGateway, "bad gateway", false},
		{http.StatusForbidden, "forbidden", false},
		{http.StatusOK, "rate limit", false},
	}
	for _, tc := range cases {
		if got := IsRateLimited(tc.status, tc.body); got != tc.want {
			t.Fatalf("status=%d body=%q got=%v want=%v", tc.status, tc.body, got, tc.want)
		}
	}
}

func TestParseRetryAfterAt(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if got := ParseRetryAfterAt(" 30 ", now); got != 30*time.Second {
		t.Fatalf("seconds = %s", got)
	}
	date := now.Add(45 * time.Second).Format(http.TimeFormat)
	if got := ParseRetryAfterAt(date, now); got != 45*time.Second {
		t.Fatalf("date = %s", got)
	}
	if got := ParseRetryAfterAt("", now); got != 0 {
		t.Fatalf("empty = %s", got)
	}
	if got := ParseRetryAfterAt("0", now); got != 0 {
		t.Fatalf("zero = %s", got)
	}
	if got := ParseRetryAfterAt("garbage", now); got != 0 {
		t.Fatalf("garbage = %s", got)
	}
	past := now.Add(-time.Minute).Format(http.TimeFormat)
	if got := ParseRetryAfterAt(past, now); got != 0 {
		t.Fatalf("past = %s", got)
	}
}

func TestTransientRateLimitRetryDelay(t *testing.T) {
	tokenRouterBody := `{"error":{"message":"Too many requests. Please try again later.","type":"bad_response_status_code","code":"bad_response_status_code"}}`
	if delay, ok := TransientRateLimitRetryDelay(http.StatusTooManyRequests, http.Header{}, tokenRouterBody, 0); !ok || delay != time.Second {
		t.Fatalf("first generic 429 retry = %v/%v, want 1s/true", delay, ok)
	}
	if delay, ok := TransientRateLimitRetryDelay(http.StatusTooManyRequests, http.Header{}, tokenRouterBody, 1); !ok || delay != 2*time.Second {
		t.Fatalf("second generic 429 retry = %v/%v, want 2s/true", delay, ok)
	}
	if _, ok := TransientRateLimitRetryDelay(http.StatusTooManyRequests, http.Header{}, tokenRouterBody, 2); ok {
		t.Fatal("generic 429 retried beyond the bounded budget")
	}
	if _, ok := TransientRateLimitRetryDelay(http.StatusTooManyRequests, http.Header{}, "Free usage limit reached", 0); ok {
		t.Fatal("quota/free-usage 429 must not replay the same provider")
	}
	if delay, ok := TransientRateLimitRetryDelay(http.StatusTooManyRequests, http.Header{"Retry-After": []string{"5"}}, tokenRouterBody, 0); !ok || delay != 5*time.Second {
		t.Fatalf("short Retry-After delay = %v/%v, want 5s/true", delay, ok)
	}
	if _, ok := TransientRateLimitRetryDelay(http.StatusTooManyRequests, http.Header{"Retry-After": []string{"120"}}, tokenRouterBody, 0); ok {
		t.Fatal("long Retry-After must skip inline replay")
	}
	if _, ok := TransientRateLimitRetryDelay(http.StatusServiceUnavailable, http.Header{}, "busy", 0); ok {
		t.Fatal("non-429 status must use normal provider failover")
	}
}

func TestProviderCooldownUntilAt(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		status     int
		retryAfter string
		body       string
		want       time.Duration
	}{
		{"bad request", http.StatusBadRequest, "", "", 30 * time.Minute},
		{"context error code", http.StatusBadRequest, "", `{"error":{"message":"Too much input","code":"context_length_exceeded"}}`, 0},
		{"context window", http.StatusBadRequest, "", "prompt exceeds the context window", 0},
		{"context length", http.StatusBadRequest, "", "maximum context length is 8192 tokens", 0},
		{"prompt too long", http.StatusBadRequest, "", "prompt is too long", 0},
		{"invalid model", http.StatusBadRequest, "", "invalid model name", 30 * time.Minute},
		{"unauthorized", http.StatusUnauthorized, "", "", 30 * time.Minute},
		{"forbidden", http.StatusForbidden, "", "", 30 * time.Minute},
		{"421 reroute", http.StatusMisdirectedRequest, "", "wrong edge", 0},
		{"421 quota", http.StatusMisdirectedRequest, "", "quota exceeded", 30 * time.Second},
		{"429 generic default", http.StatusTooManyRequests, "", "", 5 * time.Second},
		{"429 too many requests", http.StatusTooManyRequests, "", `{"error":{"message":"Too many requests. Please try again later.","code":"bad_response_status_code"}}`, 5 * time.Second},
		{"429 quota default", http.StatusTooManyRequests, "", "free usage limit reached", 2 * time.Minute},
		{"429 retry-after generic capped", http.StatusTooManyRequests, "90", "too many requests", 30 * time.Second},
		{"429 retry-after quota", http.StatusTooManyRequests, "90", "quota exceeded", 90 * time.Second},
		{"429 quota capped", http.StatusTooManyRequests, "7200", "quota exceeded", 30 * time.Minute},
		{"403 rate limit generic", http.StatusForbidden, "", "Too many requests. Please try again later.", 5 * time.Second},
		{"403 auth", http.StatusForbidden, "", "", 30 * time.Minute},
		{"5xx", http.StatusInternalServerError, "", "", 30 * time.Second},
		{"ok", http.StatusOK, "", "", 0},
	}
	for _, tc := range cases {
		got := ProviderCooldownUntilAt(tc.status, tc.retryAfter, tc.body, now)
		if tc.want == 0 {
			if !got.IsZero() {
				t.Fatalf("%s: got %s want zero", tc.name, got)
			}
			continue
		}
		if want := now.Add(tc.want); !got.Equal(want) {
			t.Fatalf("%s: got %s want %s", tc.name, got, want)
		}
	}
}
