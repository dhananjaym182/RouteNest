package proxycore

import (
	"net/http"
	"strings"

	"routenest/internal/config"
)

// applyContextSaverBypass records the per-request opt-out header. The sentinel
// is consumed by the context saver and is never sent upstream.
func applyContextSaverBypass(r *http.Request, params map[string]any) {
	if r == nil || params == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-RouteNest-Context-Saver"))) {
	case "off", "false", "0", "no":
		params[config.ContextSaverBypassParam] = true
	}
}
