package integration

// Explicit routing behaviour tests observe upstream traffic and pin one rule:
// family defaults, exact pins, managed free-combo order, policy, and attribution.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"routenest/internal/admin"
	"routenest/internal/domain"
	"routenest/internal/providers"
	"routenest/internal/routing"
	"routenest/internal/zen"
)

const routingOKBody = `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":1}}`

// A bare ID offered by both Cline and a custom provider follows only the
// explicitly selected default family.
func TestRoutingBareModelUsesSelectedProviderFamilyOnly(t *testing.T) {
	var providerHits, clineHits int32
	srv := newRoutingServer(t, nil, http.StatusOK, routingOKBody)
	installPool(t, []Model{
		{ID: "shared/first", Provider: "cline", Cost: "pass", Status: "active", Source: "remote"},
	})
	installProviders(t, &CustomProvider{ID: "pf", Name: "Front", BaseURL: srv.URL, APIKey: "k", Enabled: true, ModelIDs: []string{"shared/first"}})
	if err := providers.EnsureProviderFamilies(); err != nil {
		t.Fatalf("ensure provider families: %v", err)
	}
	provider := providers.Find("pf")
	if provider == nil {
		t.Fatal("custom provider was not saved")
	}
	if err := providers.SetDefaultProviderFamily("shared/first", provider.FamilyID); err != nil {
		t.Fatalf("set explicit custom-family default: %v", err)
	}
	installSplitTransport(t, srv.URL, &providerHits, &clineHits, http.StatusOK, routingOKBody)

	resp, acc, err := routing.CallClineAPI(map[string]any{"model": "shared/first", "messages": []any{}}, false)
	if err != nil {
		t.Fatalf("CallClineAPI: %v", err)
	}
	defer resp.Body.Close()
	if acc != nil {
		t.Error("provider-served request must not bind a Cline account")
	}
	if atomic.LoadInt32(&providerHits) != 1 || atomic.LoadInt32(&clineHits) != 0 {
		t.Errorf("provider hits = %d, cline hits = %d; want 1 and 0", providerHits, clineHits)
	}
}

// Named pin: a pinned request reaches only the named provider. When that provider
// fails, the request does not fall back to the Cline pool.
func TestRoutingNamedPinFailsWithoutFallback(t *testing.T) {
	var providerHits, clineHits int32
	srv := newRoutingServer(t, nil, http.StatusInternalServerError, `{"error":"down"}`)
	installPool(t, []Model{
		{ID: "pin/model", Provider: "cline", Cost: "pass", Status: "active", Source: "remote"},
	})
	installProviders(t, &CustomProvider{ID: "pp", Name: "Pinned", BaseURL: srv.URL, APIKey: "k", Enabled: true, ModelIDs: []string{"pin/model"}})
	installSplitTransport(t, srv.URL, &providerHits, &clineHits, http.StatusInternalServerError, `{"error":"down"}`)

	resp, _, err := routing.CallClineAPI(map[string]any{"model": "pin/model@Pinned"}, false)
	if err == nil && (resp == nil || resp.StatusCode < 500) {
		t.Fatalf("a pinned request whose provider fails must not succeed: resp=%v err=%v", resp, err)
	}
	if resp != nil {
		resp.Body.Close()
	}
	if atomic.LoadInt32(&clineHits) != 0 {
		t.Errorf("pinned failure fell back to Cline %d time(s)", clineHits)
	}
	if atomic.LoadInt32(&providerHits) == 0 {
		t.Error("the pinned provider was never contacted")
	}
}

// Request-map mutation: dispatch removes the internal attribution keys from the
// caller's map before routing, and records the attribution on success.
func TestRoutingRequestMapMutation(t *testing.T) {
	installPool(t, []Model{
		{ID: "map/model", Provider: "cline", Cost: "pass", Status: "active", Source: "remote"},
	})
	installTransport(t, func(req *http.Request) *http.Response {
		return stubRoutingResponse(req, http.StatusOK, routingOKBody)
	})
	if err := providers.EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	if err := providers.SetDefaultProviderFamily("map/model", "cline"); err != nil {
		t.Fatalf("set explicit Cline default: %v", err)
	}

	params := map[string]any{
		"model":                   "map/model",
		"messages":                []any{},
		routing.ServedByParam:     "stale-served",
		routing.ProviderNameParam: "stale-provider",
	}
	resp, _, err := routing.CallClineAPI(params, false)
	if err != nil {
		t.Fatalf("CallClineAPI: %v", err)
	}
	resp.Body.Close()
	if _, ok := params[routing.ProviderNameParam]; ok {
		t.Errorf("stale provider attribution survived the Cline path: %v", params[routing.ProviderNameParam])
	}
	if got, _ := params["model"].(string); got != "map/model" {
		t.Errorf("model = %q, want the bare id", got)
	}
}

// The compatibility alias executes only the explicit managed family-pinned combo.
func TestRoutingFreeAliasUsesManagedFreeCombo(t *testing.T) {
	installPool(t, []Model{
		{ID: "remote/free-live", Provider: "cline", Cost: "free", Status: "active", Source: "remote"},
	})
	installManagedFreeRoute(t, ComboEntry{Model: "remote/free-live", ProviderFamilyID: "cline"})
	seen := installTransportRecordingModels(t)
	resp, _, err := routing.CallClineAPI(map[string]any{"model": "free", "messages": []any{}}, false)
	if err != nil {
		t.Fatalf("CallClineAPI(free): %v", err)
	}
	resp.Body.Close()
	if len(*seen) == 0 {
		t.Fatal("no upstream request was made")
	}
	first := (*seen)[0]
	if first != "remote/free-live" {
		t.Errorf("first upstream model = %q, want first explicit managed entry", first)
	}
}

// Cross-family fallback is allowed only through the explicit ordered combo.
func TestRoutingManagedFreeComboCanCrossFamiliesExplicitly(t *testing.T) {
	installPool(t, nil)
	var zenHits int32
	installZenStub(t, &zenHits, routingOKBody)
	installZenFailover(t, true, true)
	installManagedFreeRoute(t,
		ComboEntry{Model: "absent-on-cline", ProviderFamilyID: "cline"},
		ComboEntry{Model: "deepseek-v4-flash-free", ProviderFamilyID: "opencode"},
	)

	resp, _, err := routing.CallClineAPI(map[string]any{"model": "free", "messages": []any{}}, false)
	if err != nil {
		t.Fatalf("expected the explicit OpenCode entry to serve the request, got %v", err)
	}
	resp.Body.Close()
	if atomic.LoadInt32(&zenHits) == 0 {
		t.Error("the explicit OpenCode entry was not contacted after Cline failed")
	}
}

// The legacy Zen-to-Cline compatibility seam never attempts a hidden family switch.
func TestRoutingZenFailoverCompatibilitySeamDoesNotCrossFamilies(t *testing.T) {
	installPool(t, nil)
	var clineHits int32
	installTransport(t, func(req *http.Request) *http.Response {
		atomic.AddInt32(&clineHits, 1)
		return stubRoutingResponse(req, http.StatusOK, routingOKBody)
	})
	installZenFailover(t, true, true)

	resp, _, err, attempted := routing.ZenFailoverToCline(map[string]any{"model": "zen/x", "messages": []any{}}, false)
	if attempted || err != nil || resp != nil {
		t.Fatalf("attempted=%v response=%v err=%v, want no implicit fallback", attempted, resp, err)
	}
	if atomic.LoadInt32(&clineHits) != 0 {
		t.Errorf("Cline was contacted by the legacy failover seam %d time(s)", clineHits)
	}

	installZenFailover(t, false, true)
	if _, _, _, attempted := routing.ZenFailoverToCline(map[string]any{"model": "zen/x"}, false); attempted {
		t.Error("failover disabled must not attempt Cline")
	}
}

func installManagedFreeRoute(t *testing.T, entries ...domain.ComboEntry) {
	t.Helper()
	oldConfig := admin.GetProxyConfig()
	cfg := admin.SnapshotProxyConfig()
	if cfg == nil {
		cfg = admin.DefaultProxyConfig()
	}
	cfg.FreeRouteCombo = &domain.ModelCombo{ID: "free", Name: "Managed free route", Managed: true, Enabled: true, Entries: entries}
	admin.SetProxyConfig(cfg)
	t.Cleanup(func() { admin.SetProxyConfig(oldConfig) })
	if err := providers.EnsureProviderFamilies(); err != nil {
		t.Fatalf("ensure provider families: %v", err)
	}
}

// This test fixture deliberately exposes the historical Cline order as an
// explicit managed combo: GLM, DeepSeek, then LongCat. It is never an implicit
// production fallback chain.
func installClineManagedFreeRoute(t *testing.T) {
	t.Helper()
	pool := getTestPool()
	if pool == nil {
		pool = &AccountPool{}
		setTestPool(pool)
	}
	ordered := []string{routing.FreeModelPrimary, routing.FreeModelFallback, "cline-free/longcat-2.0"}
	for _, id := range ordered {
		found := false
		for _, model := range pool.Models {
			if model.ID == id {
				found = true
				break
			}
		}
		if !found {
			pool.Models = append(pool.Models, Model{ID: id, Cost: "free", Status: "active", Source: "remote"})
		}
	}
	entries := make([]domain.ComboEntry, 0, len(ordered))
	for _, id := range ordered {
		entries = append(entries, domain.ComboEntry{Model: id, ProviderFamilyID: "cline"})
	}
	installManagedFreeRoute(t, entries...)
}

func setClineModelDefault(t *testing.T, modelID string) {
	t.Helper()
	pool := getTestPool()
	if pool == nil {
		pool = &AccountPool{}
		setTestPool(pool)
	}
	found := false
	for _, model := range pool.Models {
		if model.ID == modelID && model.Source != "zen" && model.Source != "provider" {
			found = true
			break
		}
	}
	if !found {
		pool.Models = append(pool.Models, Model{ID: modelID, Cost: "free", Status: "active", Source: "remote"})
	}
	if err := providers.EnsureProviderFamilies(); err != nil {
		t.Fatalf("ensure provider families: %v", err)
	}
	if err := providers.SetDefaultProviderFamily(modelID, "cline"); err != nil {
		t.Fatalf("set explicit Cline family default for %q: %v", modelID, err)
	}
}

func setProviderModelDefault(t *testing.T, modelID, providerID string) {
	t.Helper()
	if err := providers.EnsureProviderFamilies(); err != nil {
		t.Fatalf("ensure provider families: %v", err)
	}
	provider := providers.Find(providerID)
	if provider == nil {
		t.Fatalf("provider %q is missing", providerID)
	}
	if err := providers.SetDefaultProviderFamily(modelID, provider.FamilyID); err != nil {
		t.Fatalf("set explicit provider-family default: %v", err)
	}
}

// Free-only policy: with onlyFree set, a paid pinned model is refused before any
// upstream call, and a free model is still served.
func TestRoutingFreeOnlyRefusesPaidPin(t *testing.T) {
	cfg := admin.DefaultProxyConfig()
	cfg.OnlyFree = true
	installConfig(t, cfg)
	installPool(t, []Model{
		{ID: "paid/m", Provider: "cline", Cost: "pass", Status: "active", Source: "remote"},
	})
	var hits int32
	installTransport(t, func(req *http.Request) *http.Response {
		atomic.AddInt32(&hits, 1)
		return stubRoutingResponse(req, http.StatusOK, routingOKBody)
	})

	if _, _, err := routing.CallClineAPI(map[string]any{"model": "paid/m@SomeProvider"}, false); err == nil || !strings.Contains(err.Error(), "onlyFree") {
		t.Fatalf("paid pin under onlyFree: err = %v, want an onlyFree refusal", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Errorf("refused request reached upstream %d time(s)", hits)
	}
}

// Disabled model: a disabled model is excluded from the live set, so the default
// model cannot point at it (characterization of the policy inputs).
func TestRoutingDisabledModelExcludedFromDefault(t *testing.T) {
	installPool(t, []Model{
		{ID: "off/one", Provider: "cline", Cost: "free", Status: "active", Source: "remote", Disabled: true},
		{ID: "on/one", Provider: "cline", Cost: "free", Status: "active", Source: "remote"},
	})
	if got := routing.DefaultModel(); got == "off/one" {
		t.Errorf("default model = %q, a disabled model must never be the default", got)
	}
}

// --- helpers ---------------------------------------------------------------

// newRoutingServer serves a chat-completions endpoint with a fixed status and body,
// and counts its hits when hits is non-nil.
func newRoutingServer(t *testing.T, hits *int32, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func stubRoutingResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

// installSplitTransport routes outbound requests by host: requests to the
// provider's test server count as provider hits and answer with the provider
// status and body; every other host is the Cline pool.
func installSplitTransport(t *testing.T, providerURL string, providerHits, clineHits *int32, providerStatus int, providerBody string) {
	t.Helper()
	providerHost := strings.TrimPrefix(providerURL, "http://")
	installTransport(t, func(req *http.Request) *http.Response {
		if req.URL.Host == providerHost {
			atomic.AddInt32(providerHits, 1)
			return stubRoutingResponse(req, providerStatus, providerBody)
		}
		atomic.AddInt32(clineHits, 1)
		return stubRoutingResponse(req, http.StatusOK, routingOKBody)
	})
}

// installTransportRecordingModels installs a Cline transport that records the
// model named by each upstream request.
func installTransportRecordingModels(t *testing.T) *[]string {
	t.Helper()
	seen := &[]string{}
	installTransport(t, func(req *http.Request) *http.Response {
		*seen = append(*seen, readReqModel(req))
		return stubRoutingResponse(req, http.StatusOK, routingOKBody)
	})
	return seen
}

// installZenStub routes the zen client to a fixed body and counts requests.
func installZenStub(t *testing.T, hits *int32, body string) {
	t.Helper()
	old := zen.HTTPClient
	zen.HTTPClient = &http.Client{Transport: freeModelRoundTripper(func(req *http.Request) (*http.Response, error) {
		atomic.AddInt32(hits, 1)
		return stubRoutingResponse(req, http.StatusOK, body), nil
	})}
	t.Cleanup(func() { zen.HTTPClient = old })
}

// installZenFailover sets the zen config for failover tests.
func installZenFailover(t *testing.T, failover, enabled bool) {
	t.Helper()
	zen.ResetFailover()
	zen.ConfigMu.Lock()
	old := zen.Config
	zen.Config = &zen.ConfigData{BaseURL: zen.APIBase, Key: "public", Enabled: enabled, Failover: failover}
	zen.ConfigMu.Unlock()
	t.Cleanup(func() {
		zen.ConfigMu.Lock()
		zen.Config = old
		zen.ConfigMu.Unlock()
		zen.ResetFailover()
	})
}
