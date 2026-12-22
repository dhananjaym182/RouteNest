package routing

import (
	"net/http"

	"routenest/internal/dispatch"
	"routenest/internal/domain"
)

// hasAnyFallbackLeft 判断点名模型之后是否还有候选（决定 500 是否透传）。
func hasAnyFallbackLeft(requested, current string) bool {
	return dispatch.HasFallbackAfter(ModelFallbackChain(requested), current)
}

// ZenFailoverToCline is retained as a compatibility seam for older callers.
// Cross-family failover is never implicit; an explicit combo owns that order.
func ZenFailoverToCline(_ map[string]any, _ bool) (*http.Response, *domain.Account, error, bool) {
	return nil, nil, nil, false
}

// ClineFailoverToZen is retained as a compatibility seam. A caller must use
// an explicit combo entry to select an OpenCode family after a Cline failure.
func ClineFailoverToZen(_ map[string]any, _ bool) (*http.Response, bool) {
	return nil, false
}
