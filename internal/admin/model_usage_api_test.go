package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"routenest/internal/accounts"
	"routenest/internal/domain"
	"routenest/internal/requestlog"
)

// TestCollectModelUsageCoversEverySource pins that the dashboard Model Usage
// table merges the Cline pool and provider API-key traffic, and that traffic
// attributed to an account or a connection is not counted twice from logs.
func TestCollectModelUsageCoversEverySource(t *testing.T) {
	oldPool := accounts.Pool
	oldLogs := requestlog.Logs
	t.Cleanup(func() {
		accounts.PoolMu.Lock()
		accounts.Pool = oldPool
		accounts.PoolMu.Unlock()
		requestlog.Mu.Lock()
		requestlog.Logs = oldLogs
		requestlog.Mu.Unlock()
	})

	accounts.PoolMu.Lock()
	accounts.Pool = &domain.AccountPool{Accounts: []*domain.Account{{
		AccountID: "a1",
		Email:     "a@example.com",
		Status:    "active",
		ModelStats: map[string]*domain.ModelStat{
			"model-q:free": {ModelID: "model-q:free", UsageCount: 2, PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, CachedTokens: 3},
		},
		ModelCooldowns: map[string]time.Time{"model-q:free": time.Now().Add(time.Hour)},
	}}}
	accounts.PoolMu.Unlock()

	requestlog.Mu.Lock()
	requestlog.Logs = []RequestLog{
		// Provider API-key traffic: no account or connection attribution.
		{ID: "1", StartedAt: time.Now(), Upstream: "provider", ProviderID: "openrouter", Model: "gpt-x", InputTokens: 7, OutputTokens: 4, TotalTokens: 11},
		// Same model through a provider connection: already in connection stats.
		{ID: "2", StartedAt: time.Now(), Upstream: "provider", ProviderName: "openrouter", ConnectionID: "c1", Model: "gpt-x", TotalTokens: 99},
		// Cline pool traffic: already counted from Account.ModelStats.
		{ID: "3", StartedAt: time.Now(), Upstream: "cline", AccountEmail: "a@example.com", Model: "model-q:free", TotalTokens: 99},
	}
	requestlog.Mu.Unlock()

	rows := collectModelUsage()
	byKey := map[string]modelUsageRow{}
	for _, r := range rows {
		byKey[r.Source+"|"+r.Provider+"|"+r.Model] = r
	}
	if len(byKey) != 2 {
		t.Fatalf("rows = %+v, want exactly the pool row and the provider-log row", rows)
	}
	poolRow, ok := byKey["cline|cline|model-q:free"]
	if !ok {
		t.Fatalf("missing cline pool row: %+v", rows)
	}
	if poolRow.Requests != 2 || poolRow.TotalTokens != 15 || poolRow.CoolingAccounts != 1 || poolRow.Cost != "free" {
		t.Fatalf("cline row = %+v", poolRow)
	}
	apiRow, ok := byKey["request-log|openrouter|gpt-x"]
	if !ok {
		t.Fatalf("missing provider API-key row: %+v", rows)
	}
	if apiRow.Requests != 1 || apiRow.TotalTokens != 11 || apiRow.PromptTokens != 7 || apiRow.CompletionTokens != 4 {
		t.Fatalf("provider row = %+v", apiRow)
	}
}

func TestHandleModelUsageReturnsItemsEnvelope(t *testing.T) {
	oldLogs := requestlog.Logs
	t.Cleanup(func() {
		requestlog.Mu.Lock()
		requestlog.Logs = oldLogs
		requestlog.Mu.Unlock()
	})
	requestlog.Mu.Lock()
	requestlog.Logs = nil
	requestlog.Mu.Unlock()

	rec := httptest.NewRecorder()
	handleModelUsage(rec, httptest.NewRequest(http.MethodGet, "/admin/api/model-usage", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Items []modelUsageRow `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v body=%s", err, rec.Body.String())
	}
	if !body.Success || body.Data.Items == nil {
		t.Fatalf("envelope = %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handleModelUsage(rec, httptest.NewRequest(http.MethodPost, "/admin/api/model-usage", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
}
