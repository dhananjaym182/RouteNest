// Package dispatch holds routing policy helpers: retry classification, cooldown
// durations, and fallback decisions. It performs no HTTP writes and owns no
// account storage.
package dispatch

import (
	"net/http"
	"strings"
	"time"

	"routenest/internal/providerstate"
)

// RateLimitedByBody reports explicit quota/rate-limit keywords. It distinguishes
// a rerouteable 421 from a real quota problem.
func RateLimitedByBody(body string) bool {
	return providerstate.RateLimitBody(body)
}

// IsTransientRateLimit reports a throughput limit that can be retried shortly
// on the same provider. Explicit quota/free-usage limits are excluded.
func IsTransientRateLimit(status int, body string) bool {
	if status != http.StatusTooManyRequests || providerstate.QuotaBody(body) {
		return false
	}
	return true
}

// DefaultTransientRateLimitRetries is the number of same-provider replays after
// the first transient rate-limit response (three total attempts).
const DefaultTransientRateLimitRetries = 2

// MaxInlineRateLimitWait bounds how long one request will sleep before replaying
// the same provider. Longer Retry-After values skip to the next combo entry
// instead of hanging the request.
const MaxInlineRateLimitWait = 10 * time.Second

// TransientRateLimitRetryDelay returns the bounded backoff for replaying the
// same provider attempt after a transient throughput-limit response. Quota
// responses and failures beyond the retry budget return false.
func TransientRateLimitRetryDelay(status int, header http.Header, body string, failureIndex int) (time.Duration, bool) {
	if failureIndex >= DefaultTransientRateLimitRetries || !IsTransientRateLimit(status, body) {
		return 0, false
	}
	if retryAfter := providerstate.ParseRetryAfterAt(header.Get("Retry-After"), time.Now()); retryAfter > 0 {
		if retryAfter > MaxInlineRateLimitWait {
			return 0, false
		}
		return retryAfter, true
	}
	delay := time.Second << failureIndex
	if delay > MaxInlineRateLimitWait {
		delay = MaxInlineRateLimitWait
	}
	return delay, true
}

// IsRateLimited classifies upstream responses that should trigger retry/backoff
// rather than an immediate user-visible failure.
func IsRateLimited(status int, body string) bool {
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		return true
	}
	if status == http.StatusBadGateway || status == http.StatusForbidden {
		low := strings.ToLower(body)
		for _, kw := range []string{"resourceexhausted", "limit reached", "rate limit", "too many", "overloaded", "busy"} {
			if strings.Contains(low, kw) {
				return true
			}
		}
	}
	return false
}

// ParseRetryAfter parses a Retry-After header (seconds or HTTP date). It is
// relative to time.Now; use ParseRetryAfterAt for deterministic callers.
func ParseRetryAfter(h string) time.Duration {
	return ParseRetryAfterAt(h, time.Now())
}

// ParseRetryAfterAt parses Retry-After relative to now. Invalid values return 0.
func ParseRetryAfterAt(h string, now time.Time) time.Duration {
	return providerstate.ParseRetryAfterAt(h, now)
}

// ProviderCooldownUntil decides how long a provider:model pair should cool down
// after an upstream error. A zero time means no cooldown.
//
// Configuration errors (400/401/403) get a long cooldown because retrying cannot
// heal them. Request-specific context overflows do not cool the provider.
// 421 without quota keywords is not cooled: another provider/proxy
// node can usually serve it immediately. 429 honors Retry-After (capped at 30m)
// and defaults to 2m. 5xx errors get a short cooldown.
func ProviderCooldownUntil(status int, retryAfterHeader, body string) time.Time {
	return ProviderCooldownUntilAt(status, retryAfterHeader, body, time.Now())
}

// ProviderCooldownUntilAt is ProviderCooldownUntil with an injected clock.
func ProviderCooldownUntilAt(status int, retryAfterHeader, body string, now time.Time) time.Time {
	if IsContextLengthFailure(status, body) {
		return time.Time{}
	}
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized:
		return now.Add(30 * time.Minute)
	case http.StatusForbidden:
		if providerstate.RateLimitBody(body) {
			return rateLimitCooldownUntil(status, retryAfterHeader, body, now)
		}
		return now.Add(30 * time.Minute)
	case http.StatusMisdirectedRequest: // 421
		if RateLimitedByBody(body) {
			return now.Add(30 * time.Second)
		}
		return time.Time{}
	case http.StatusTooManyRequests:
		return rateLimitCooldownUntil(status, retryAfterHeader, body, now)
	}
	if status >= 500 && status < 600 {
		return now.Add(30 * time.Second)
	}
	return time.Time{}
}

func rateLimitCooldownUntil(status int, retryAfterHeader, body string, now time.Time) time.Time {
	quota := providerstate.QuotaBody(body)
	if ra := ParseRetryAfterAt(retryAfterHeader, now); ra > 0 {
		ra = providerstate.CapRateLimitWait(quota, ra)
		return now.Add(ra)
	}
	return now.Add(providerstate.RateLimitCooldown(status, body))
}
