package dispatch

import "strings"

// IsContextLengthFailure identifies request-specific context overflows. They
// may be repaired by shortening the request, but do not make a route unhealthy.
// A zero status supports compatibility errors that only carry a message.
func IsContextLengthFailure(status int, message string) bool {
	if status != 0 && status != 400 && status != 413 && status != 422 {
		return false
	}
	message = strings.ToLower(message)
	// Quota failures may use the same token wording; shortening history does
	// not repair them and must not bypass their availability cooldown.
	if strings.Contains(message, "status 429") || strings.Contains(message, "api 429") || strings.Contains(message, "per minute") || strings.Contains(message, "rate limit") {
		return false
	}
	return strings.Contains(message, "context_length_exceeded") ||
		strings.Contains(message, "context_window_exceeded") ||
		strings.Contains(message, "prompt is too long") ||
		strings.Contains(message, "prompt too long") ||
		strings.Contains(message, "context length") ||
		strings.Contains(message, "maximum context") ||
		strings.Contains(message, "context window") ||
		strings.Contains(message, "too many tokens") ||
		strings.Contains(message, "token limit")
}
