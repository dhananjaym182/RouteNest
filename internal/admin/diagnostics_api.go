package admin

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"

	"routenest/internal/accounts"
	"routenest/internal/adminauth"
	"routenest/internal/budget"
	"routenest/internal/config"
	"routenest/internal/credentials"
	"routenest/internal/diagnostics"
	"routenest/internal/domain"
	"routenest/internal/httpx"
	"routenest/internal/providers"
	"routenest/internal/providerstate"
	"routenest/internal/requestlog"
	"routenest/internal/routing"
)

const (
	maxDiagnosticsModelLength = 256
	maxDiagnosticsQueryLength = 1024
)

type diagnosticsUnavailableError struct{}

func (diagnosticsUnavailableError) Error() string { return "diagnostics source unavailable" }

// GET /admin/api/diagnostics?model=<optional logical model>
//
// Read-only: it reads the same authoritative projections as the Health page and
// uses Phase A's read-only planner for model-specific checks. It never calls an
// upstream, consumes quota, advances counters, persists observations, refreshes
// credentials or changes routing state.
func handleGatewayDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.WriteAPI(w, http.StatusMethodNotAllowed, httpx.Response{Error: "method_not_allowed", Code: "method_not_allowed"})
		return
	}
	model, ok := diagnosticsModelQuery(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	now := time.Now()

	input := diagnostics.Input{
		Now:             now,
		Model:           model,
		Runtime:         providers.RuntimeStateHealth(),
		BudgetAvailable: budget.HasDefault(),
	}
	if count, err := diagnosticsClientAuth(); err != nil {
		input.ClientAuthErr = err
	} else {
		input.ClientAuthCount = count
	}
	if instances, err := providers.SnapshotInstances(); err != nil {
		input.InstancesErr = err
	} else {
		input.Instances = instances
	}
	if offerings, err := providers.SnapshotModelOfferings(); err != nil {
		input.OfferingsErr = err
	} else {
		input.Offerings = offerings
		if input.BudgetAvailable {
			for key, exhausted := range providers.SnapshotBudgetExhaustion(offerings) {
				if exhausted {
					input.BudgetExhausted = append(input.BudgetExhausted, key)
				}
			}
		}
	}
	if providerstate.HasDefault() {
		observations, err := providerstate.Default().SnapshotReadOnly(r.Context(), "")
		if err != nil {
			input.ObservationsErr = err
		} else {
			input.Observations = observations
		}
	} else {
		input.ObservationsErr = diagnosticsUnavailableError{}
	}
	if principal, ok := adminPrincipal(r); ok && principal.HasPermission(adminauth.PermissionCredentialWrite) {
		input.CredentialsIncluded = true
		if !credentials.HasDefault() {
			input.CredentialsErr = diagnosticsUnavailableError{}
		} else if snapshot, err := credentials.Default().Snapshot(); err != nil {
			input.CredentialsErr = err
		} else {
			input.Credentials = snapshot
		}
	}
	input.RequestLogs = requestLogSnapshot()
	input.ProviderPerformance = diagnosticsProviderPerformance(providers.SnapshotProviderPerformance())
	cfg := config.Live()
	input.Routing = diagnostics.RoutingPolicy{
		Strategy:        cfg.Strategy,
		DispatchMode:    string(cfg.DispatchMode),
		OnlyFree:        cfg.OnlyFree,
		SessionAffinity: cfg.SessionAffinity.Enabled,
	}
	if model != "" {
		preview, err := routing.PreviewPlan(routing.PreviewOptions{
			ModelID: model, IncludeCredentialCounts: false, Now: now,
		})
		if err != nil {
			input.PreviewErrCode = "preview_failed"
			var previewErr *routing.PreviewError
			if errors.As(err, &previewErr) {
				input.PreviewErrCode = previewErr.Code
				if previewErr.Cause != nil {
					log.Printf("gateway diagnostics preview: %s: %v", previewErr.Code, previewErr.Cause)
				}
			} else {
				log.Printf("gateway diagnostics preview: %v", err)
			}
		} else {
			input.Preview = &preview
		}
	}

	result := diagnostics.Analyze(input)
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{"diagnostics": result}})
}

func diagnosticsModelQuery(w http.ResponseWriter, r *http.Request) (string, bool) {
	if len(r.URL.RawQuery) > maxDiagnosticsQueryLength {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "diagnostics query is too large", Code: "invalid_request"})
		return "", false
	}
	query := r.URL.Query()
	for key := range query {
		if key != "model" {
			httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "unsupported diagnostics query parameter", Code: "invalid_request"})
			return "", false
		}
	}
	values, present := query["model"]
	if !present {
		return "", true
	}
	if len(values) != 1 {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "model must be supplied at most once", Code: "invalid_request"})
		return "", false
	}
	model := strings.TrimSpace(values[0])
	if len(model) > maxDiagnosticsModelLength || !diagnosticsModelValid(model) {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "model reference is invalid", Code: "invalid_request"})
		return "", false
	}
	return model, true
}

func diagnosticsModelValid(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// diagnosticsClientAuth reads the already-loaded pool under its lock. Unlike
// the request-authentication snapshot it never resolves the pool path or lazily
// initializes storage, so opening diagnostics cannot write an initialization
// marker.
func diagnosticsClientAuth() (int, error) {
	accounts.PoolMu.Lock()
	defer accounts.PoolMu.Unlock()
	if accounts.Pool == nil {
		return 0, diagnosticsUnavailableError{}
	}
	if err := accounts.PoolStorageErrorLocked(); err != nil {
		return 0, err
	}
	return len(accounts.Pool.Keys), nil
}

// requestLogSnapshot is a read-only in-memory copy. Keeping the call here makes
// it explicit that diagnostics never load, prune or persist request logs.
var requestLogSnapshot = func() []domain.RequestLog {
	return requestlog.Snapshot()
}

func diagnosticsProviderPerformance(performance []providers.ProviderPerformance) []diagnostics.ProviderPerformance {
	out := make([]diagnostics.ProviderPerformance, 0, len(performance))
	for _, item := range performance {
		entry := diagnostics.ProviderPerformance{
			ProviderID: item.ProviderID, TotalSamples: item.TotalSamples,
			SuccessSamples: item.SuccessSamples, LatencySamples: item.LatencySamples,
			P95LatencyMS: item.P95LatencyMs,
		}
		if item.LastSampleAt != "" {
			entry.LastSampleAt, _ = time.Parse(time.RFC3339, item.LastSampleAt)
		}
		if item.LastFailureAt != "" {
			entry.LastFailureAt, _ = time.Parse(time.RFC3339, item.LastFailureAt)
		}
		out = append(out, entry)
	}
	return out
}
