package admin

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"routenest/internal/adminauth"
	"routenest/internal/httpx"
	"routenest/internal/routing"
)

const maxRoutingPreviewBody = 16 << 10

type routingPreviewRequest struct {
	Model    string `json:"model"`
	Provider string `json:"provider,omitempty"`
	OnlyFree *bool  `json:"onlyFree,omitempty"`
}

// POST /admin/api/routing/preview
//
// Read-only: the handler builds the same immutable planner snapshot used by
// unified dispatch and never calls upstreams, consumes quota, advances routing
// counters, writes availability state or refreshes credentials.
func handleRoutingPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.WriteAPI(w, http.StatusMethodNotAllowed, httpx.Response{Error: "method_not_allowed", Code: "method_not_allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRoutingPreviewBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request routingPreviewRequest
	if err := decoder.Decode(&request); err != nil {
		status := http.StatusBadRequest
		code := "invalid_request"
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status, code = http.StatusRequestEntityTooLarge, "body_too_large"
		}
		httpx.WriteAPI(w, status, httpx.Response{Error: "invalid routing preview request", Code: code})
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "invalid routing preview request", Code: "invalid_request"})
		return
	}

	includeCredentialCounts := false
	if principal, ok := adminPrincipal(r); ok {
		includeCredentialCounts = principal.HasPermission(adminauth.PermissionCredentialWrite)
	}
	result, err := routing.PreviewPlan(routing.PreviewOptions{
		ModelID: request.Model, ProviderPin: request.Provider, OnlyFree: request.OnlyFree,
		IncludeCredentialCounts: includeCredentialCounts,
	})
	if err != nil {
		writeRoutingPreviewError(w, err)
		return
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{"preview": result}})
}

func writeRoutingPreviewError(w http.ResponseWriter, err error) {
	var previewErr *routing.PreviewError
	if errors.As(err, &previewErr) {
		if previewErr.Cause != nil {
			log.Printf("routing preview: %s: %v", previewErr.Code, previewErr.Cause)
		}
		status := http.StatusBadRequest
		if previewErr.Code == routing.PreviewStateUnavailable {
			status = http.StatusServiceUnavailable
		}
		httpx.WriteAPI(w, status, httpx.Response{Error: previewErr.Message, Code: previewErr.Code})
		return
	}
	log.Printf("routing preview: %v", err)
	httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: "routing preview failed", Code: "preview_failed"})
}
