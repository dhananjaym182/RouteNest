package proxycore

// Client request body cap: ProxyConfig.
// MaxRequestBodyBytes bounds how much a client may upload. Default 10MB.
// MaxBytesReader makes oversized reads fail; we catch it and return 413.

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"routenest/internal/httpx"
)

// withBodyLimit returns a middleware that enforces the given body size limit.
// If limit <= 0, the global MaxRequestBodyBytes is used.
func withBodyLimit(limit int64) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			lim := limit
			if lim <= 0 {
				lim = liveConfig().MaxRequestBodyBytes
			}
			if lim <= 0 || r.Body == nil {
				next(w, r)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, lim)

			// Read the body now so we can detect MaxBytesError before the handler runs.
			body, err := io.ReadAll(r.Body)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					httpx.WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
						"error": map[string]string{
							"message": "request body too large",
							"type":    "request_too_large",
						},
					})
					return
				}
				// Other read errors (e.g., connection reset) surface as 400.
				httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{
					"error": map[string]string{
						"message": err.Error(),
						"type":    "parse_error",
					},
				})
				return
			}
			// Replace body with a reader over the buffered bytes.
			r.Body = io.NopCloser(io.Reader(strings.NewReader(string(body))))
			next(w, r)
		}
	}
}
