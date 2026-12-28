package admin

// Per-model usage aggregate for the dashboard's Model Usage table.
//
// There is no single store that records every model a provider served, so the
// endpoint merges the three places usage actually lands:
//
//   - Cline account pool: Account.ModelStats (free models, all-time, persisted)
//   - Login connections: Connection.ModelStats (every model the connection
//     served, all-time, persisted)
//   - Provider API-key requests: nothing is persisted per model, so those rows
//     are aggregated from the persisted request log (bounded by log retention)
//
// Rows carry the source so the UI can say where a number came from instead of
// silently mixing three different accounting windows.

import (
	"net/http"
	"sort"
	"time"

	"routenest/internal/accounts"
	"routenest/internal/connections"
	"routenest/internal/httpx"
	"routenest/internal/requestlog"
	"routenest/internal/routing"
)

const (
	modelUsageSourceCline      = "cline"
	modelUsageSourceConnection = "connection"
	modelUsageSourceRequestLog = "request-log"
)

type modelUsageRow struct {
	Model            string `json:"model"`
	Provider         string `json:"provider"`
	Source           string `json:"source"`
	Cost             string `json:"cost,omitempty"`
	Requests         int64  `json:"requests"`
	PromptTokens     int64  `json:"promptTokens"`
	CompletionTokens int64  `json:"completionTokens"`
	TotalTokens      int64  `json:"totalTokens"`
	CachedTokens     int64  `json:"cachedTokens"`
	CoolingAccounts  int    `json:"coolingAccounts,omitempty"`
}

type modelUsageKey struct {
	source   string
	provider string
	model    string
}

// collectModelUsage merges pool, connection and request-log attribution into
// one (provider, model) row list. Request-log rows only cover requests with no
// account or connection attribution, so nothing is double counted.
func collectModelUsage() []modelUsageRow {
	agg := map[modelUsageKey]*modelUsageRow{}
	cooling := map[string]int{}

	add := func(key modelUsageKey, requests, prompt, completion, total, cached int64) *modelUsageRow {
		row := agg[key]
		if row == nil {
			cost := "paid"
			if routing.IsFreeModelID(key.model) {
				cost = "free"
			}
			row = &modelUsageRow{
				Model:    key.model,
				Provider: key.provider,
				Source:   key.source,
				Cost:     cost,
			}
			agg[key] = row
		}
		row.Requests += requests
		row.PromptTokens += prompt
		row.CompletionTokens += completion
		row.TotalTokens += total
		row.CachedTokens += cached
		return row
	}

	for _, acc := range accounts.ListAccounts() {
		for modelID, st := range acc.ModelStats {
			if st == nil {
				continue
			}
			add(modelUsageKey{modelUsageSourceCline, "cline", modelID},
				st.UsageCount, st.PromptTokens, st.CompletionTokens, st.TotalTokens, st.CachedTokens)
		}
		for modelID, until := range acc.ModelCooldowns {
			if until.After(time.Now()) {
				cooling[modelID]++
			}
		}
	}

	for _, conn := range connections.ListConnections() {
		provider := conn.Provider
		if provider == "" {
			provider = "connection"
		}
		for modelID, st := range conn.ModelStats {
			if st == nil {
				continue
			}
			add(modelUsageKey{modelUsageSourceConnection, provider, modelID},
				st.UsageCount, st.PromptTokens, st.CompletionTokens, st.TotalTokens, st.CachedTokens)
		}
	}

	requestlog.Mu.Lock()
	for _, e := range requestlog.Logs {
		// Account- and connection-served requests are already counted all-time
		// from their own persisted stats; only provider API-key traffic needs
		// the request log as its per-model source.
		if e.AccountEmail != "" || e.ConnectionID != "" || e.ConnectionEmail != "" {
			continue
		}
		model := e.Model
		if model == "" {
			continue
		}
		provider := e.ProviderName
		if provider == "" {
			provider = e.ProviderID
		}
		if provider == "" {
			provider = e.Upstream
		}
		if provider == "" {
			provider = "provider"
		}
		add(modelUsageKey{modelUsageSourceRequestLog, provider, model},
			1, e.InputTokens, e.OutputTokens, e.TotalTokens, e.CachedTokens)
	}
	requestlog.Mu.Unlock()

	rows := make([]modelUsageRow, 0, len(agg))
	for key, row := range agg {
		row.CoolingAccounts = cooling[key.model]
		rows = append(rows, *row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].TotalTokens != rows[j].TotalTokens {
			return rows[i].TotalTokens > rows[j].TotalTokens
		}
		if rows[i].Provider != rows[j].Provider {
			return rows[i].Provider < rows[j].Provider
		}
		return rows[i].Model < rows[j].Model
	})
	return rows
}

// GET /admin/api/model-usage
func handleModelUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.WriteAPI(w, http.StatusMethodNotAllowed, httpx.Response{Error: "method_not_allowed"})
		return
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{
		"items": collectModelUsage(),
	}})
}
