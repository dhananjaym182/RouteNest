package providerstate

import (
	"net/http"
	"testing"
	"time"

	"routenest/internal/domain"
)

func testScope() domain.AvailabilityScope {
	return domain.AvailabilityScope{ProviderID: "provider", CredentialID: "credential", ModelID: "model"}
}

func TestParseRetryAfterAt(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	if got := ParseRetryAfterAt("90", now); got != 90*time.Second {
		t.Fatalf("seconds = %s", got)
	}
	if got := ParseRetryAfterAt(now.Add(45*time.Second).Format(http.TimeFormat), now); got != 45*time.Second {
		t.Fatalf("HTTP date = %s", got)
	}
	for _, value := range []string{"", "0", "garbage", now.Add(-time.Minute).Format(http.TimeFormat)} {
		if got := ParseRetryAfterAt(value, now); got != 0 {
			t.Errorf("ParseRetryAfterAt(%q) = %s, want 0", value, got)
		}
	}
}

func TestDetectStandardFailureAt(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	reset := now.Add(10 * time.Minute)
	tests := []struct {
		name       string
		failure    HTTPFailure
		wantKind   domain.ObservationKind
		wantUntil  time.Time
		wantReset  time.Time
		wantSource string
	}{
		{
			name: "generic rate limit retry after is capped",
			failure: HTTPFailure{Scope: testScope(), StatusCode: http.StatusTooManyRequests,
				Header: http.Header{"Retry-After": []string{"90"}}, Body: "too many requests, try again later"},
			wantKind: domain.ObservationRateLimited, wantUntil: now.Add(30 * time.Second), wantSource: "retry-after",
		},
		{
			name: "generic rate limit defaults short",
			failure: HTTPFailure{Scope: testScope(), StatusCode: http.StatusTooManyRequests,
				Header: http.Header{}, Body: `{"message":"Too many requests. Please try again later."}`},
			wantKind: domain.ObservationRateLimited, wantUntil: now.Add(5 * time.Second), wantSource: "fallback",
		},
		{
			name: "quota retry after keeps quota window",
			failure: HTTPFailure{Scope: testScope(), StatusCode: http.StatusTooManyRequests,
				Header: http.Header{"Retry-After": []string{"90"}}, Body: "quota exceeded"},
			wantKind: domain.ObservationQuotaExhausted, wantUntil: now.Add(90 * time.Second), wantReset: now.Add(90 * time.Second), wantSource: "retry-after",
		},
		{
			name: "quota with explicit reset header",
			failure: HTTPFailure{Scope: testScope(), StatusCode: http.StatusTooManyRequests,
				Header: http.Header{"X-Ratelimit-Reset": []string{"1793794200"}}, Body: "quota exceeded"},
			wantKind: domain.ObservationQuotaExhausted, wantUntil: reset, wantReset: reset, wantSource: "reset-header",
		},
		{
			name: "model gone",
			failure: HTTPFailure{Scope: testScope(), StatusCode: http.StatusNotFound,
				Header: http.Header{}, Body: "no such model"},
			wantKind: domain.ObservationModelGone, wantSource: "body",
		},
		{
			name: "credential expired",
			failure: HTTPFailure{Scope: testScope(), StatusCode: http.StatusUnauthorized,
				Header: http.Header{}, Body: "invalid token"},
			wantKind: domain.ObservationAuthExpired, wantSource: "status",
		},
		{
			name: "transient server failure",
			failure: HTTPFailure{Scope: testScope(), StatusCode: http.StatusServiceUnavailable,
				Header: http.Header{}, Body: "unavailable"},
			wantKind: domain.ObservationTransientFailure, wantUntil: now.Add(30 * time.Second), wantSource: "status",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DetectStandardFailureAt(tt.failure, now)
			if len(got) != 1 {
				t.Fatalf("observations = %+v, want one", got)
			}
			obs := got[0]
			if obs.Kind != tt.wantKind || !obs.Until.Equal(tt.wantUntil) || !obs.ResetAt.Equal(tt.wantReset) || obs.Source != tt.wantSource {
				t.Fatalf("observation = %+v, want kind=%s until=%s reset=%s source=%s", obs, tt.wantKind, tt.wantUntil, tt.wantReset, tt.wantSource)
			}
			if !obs.Valid() {
				t.Fatalf("detector produced invalid observation: %+v", obs)
			}
		})
	}
}

func TestDetectStandardFailureIgnoresUnclassified421(t *testing.T) {
	got := DetectStandardFailureAt(HTTPFailure{Scope: testScope(), StatusCode: http.StatusMisdirectedRequest, Body: "wrong edge"}, time.Now())
	if len(got) != 0 {
		t.Fatalf("observations = %+v, want none", got)
	}
}

func TestDetectClineFailureAt(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		status     int
		body       string
		wantUntil  time.Time
		wantReset  time.Time
		confidence domain.EvidenceConfidence
	}{
		{name: "body reset", status: 429, body: `{"message":"Try again in 1h 1m"}`, wantUntil: now.Add(MaxQuotaCooldown), wantReset: now.Add(MaxQuotaCooldown), confidence: domain.ConfidenceExplicit},
		{name: "unknown reset fallback", status: 429, body: `{"error":"quota"}`, wantUntil: now.Add(MaxQuotaCooldown), confidence: domain.ConfidenceFallback},
		{name: "insufficient credits", status: 402, body: `insufficient credits`, wantUntil: now.Add(30 * time.Minute), confidence: domain.ConfidenceFallback},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DetectClineFailureAt(HTTPFailure{Scope: testScope(), StatusCode: tt.status, Body: tt.body}, now)
			if len(got) != 1 {
				t.Fatalf("observations = %+v, want one", got)
			}
			obs := got[0]
			if obs.Kind != domain.ObservationQuotaExhausted || !obs.Until.Equal(tt.wantUntil) || !obs.ResetAt.Equal(tt.wantReset) || obs.Confidence != tt.confidence {
				t.Fatalf("observation = %+v", obs)
			}
		})
	}
}

func TestQuotaClassificationDoesNotTreatRateLimitExceededAsQuota(t *testing.T) {
	if QuotaBody(`{"error":"Rate limit exceeded"}`) {
		t.Fatal("rate limit exceeded must be a transient throughput limit, not quota")
	}
	if !QuotaBody("free usage limit reached") {
		t.Fatal("free usage limit must be quota")
	}
}

func TestQuotaResetHeaderIsCapped(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	farReset := now.Add(24 * time.Hour).Unix()
	got := DetectStandardFailureAt(HTTPFailure{
		Scope: testScope(), StatusCode: http.StatusTooManyRequests,
		Header: http.Header{"X-Ratelimit-Reset": []string{time.Unix(farReset, 0).UTC().Format(time.RFC3339)}},
		Body:   "quota exceeded",
	}, now)
	if len(got) != 1 {
		t.Fatalf("observations = %+v, want one", got)
	}
	max := now.Add(MaxQuotaCooldown)
	if got[0].Until.After(max) {
		t.Fatalf("quota reset until = %s, want <= %s", got[0].Until, max)
	}
	if got[0].ResetAt.After(max) {
		t.Fatalf("quota reset ResetAt = %s, want <= %s", got[0].ResetAt, max)
	}
	clock := now
	store := NewStore(func() time.Time { return clock })
	if err := store.Apply(got[0]); err != nil {
		t.Fatal(err)
	}
	clock = max.Add(time.Second)
	if active := store.Blocking(testScope()); len(active) != 0 {
		t.Fatalf("quota observation still active after cap: %+v", active)
	}
}

func TestRateLimitBodiesWithGenericLimitExceededRemainRateLimited(t *testing.T) {
	if QuotaBody("limit exceeded") {
		t.Fatal("generic limit exceeded must not be quota")
	}
	if !RateLimitBody("limit exceeded") {
		t.Fatal("generic limit exceeded must still be rate-limit evidence")
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	got := DetectStandardFailureAt(HTTPFailure{Scope: testScope(), StatusCode: http.StatusForbidden, Body: "limit exceeded"}, now)
	if len(got) != 1 || got[0].Kind != domain.ObservationRateLimited {
		t.Fatalf("403 limit exceeded observations = %+v, want rate_limited", got)
	}
}
