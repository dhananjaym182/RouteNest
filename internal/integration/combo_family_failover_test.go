package integration

import (
	"net/http"
	"strings"
	"testing"

	"routenest/internal/admin"
	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/providers"
	"routenest/internal/providerstate"
)

// setupFamilyPair installs two providers in different families, each serving
// one model, and returns an enabled two-entry combo pinned per family.
func setupFamilyPair(t *testing.T, mode config.DispatchMode) (combo ModelCombo) {
	t.Helper()
	const rawA = "deepseek/deepseek-v4.1-flash-1214-free"
	const rawB = "deepseek-v4.1-flash"
	const famA domain.ProviderFamilyID = "family_aaaa"
	const famB domain.ProviderFamilyID = "family_bbbb"
	installPool(t, nil)
	cfg := admin.DefaultProxyConfig()
	cfg.DispatchMode = mode
	installConfig(t, cfg)
	installProviders(t,
		&CustomProvider{ID: "prov_a", Name: "A", FamilyID: famA, BaseURL: "http://a.test/v1", APIKey: "sk", ModelIDs: []string{rawA}, Enabled: true},
		&CustomProvider{ID: "prov_b", Name: "B", FamilyID: famB, BaseURL: "http://b.test/v1", APIKey: "sk", ModelIDs: []string{rawB}, Enabled: true},
	)
	if err := providers.EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	providers.ResetCooldowns("", "")
	providers.ResetRoutingState()
	// 401/403 record permanent auth observations in the process-global
	// providerstate store; clear them so each subtest starts from a clean plan.
	if providerstate.HasDefault() {
		for _, id := range []domain.ProviderInstanceID{"prov_a", "prov_b"} {
			_, _ = providerstate.Default().ClearMatching(id, func(domain.AvailabilityObservation) bool { return true })
		}
	}
	combo = ModelCombo{ID: "mycombo", Name: "My combo", Enabled: true,
		Entries: []ComboEntry{
			{Model: rawA, ProviderFamilyID: famA},
			{Model: rawB, ProviderFamilyID: famB},
		}}
	cfg = admin.SnapshotProxyConfig()
	cfg.DispatchMode = mode
	cfg.Combos = []domain.ModelCombo{combo}
	admin.SetProxyConfig(cfg)
	return combo
}

// A combo entry pinned to a provider family must not abort the combo when its
// provider answers with an upstream client error (400/401/403/422). The entry
// is one candidate among independently configured alternatives; the next entry
// is another family/provider and may serve the request.
func TestComboFamilyEntryFailureFallsThroughToNextEntry(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity} {
			t.Run(string(mode)+"/"+http.StatusText(status), func(t *testing.T) {
				setupFamilyPair(t, mode)
				var hosts []string
				installTransport(t, func(req *http.Request) *http.Response {
					hosts = append(hosts, req.URL.Host)
					if req.URL.Host == "a.test" {
						return stubResp(req, status, `{"error":"upstream failure from provider A"}`)
					}
					return stubResp(req, http.StatusOK, comboOkCompletion)
				})
				baseURL := protocolTestServer(t)
				code, body := comboPost(t, baseURL+"/v1/chat/completions",
					`{"model":"mycombo","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
				if code != http.StatusOK {
					t.Fatalf("status = %d, want 200: %s (hosts=%v)", code, body, hosts)
				}
				if len(hosts) != 2 || hosts[0] != "a.test" || hosts[1] != "b.test" {
					t.Fatalf("hosts = %v, want [a.test b.test]", hosts)
				}
			})
		}
	}
}

// When every combo entry fails, the client-facing error names the combo the
// client asked for. Internal entry model IDs and provider-family IDs belong in
// the attempt trace, not in the error.
func TestComboExhaustedErrorNamesComboNotInternalEntry(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			setupFamilyPair(t, mode)
			installTransport(t, func(req *http.Request) *http.Response {
				return stubResp(req, http.StatusServiceUnavailable, `{"error":"down"}`)
			})
			baseURL := protocolTestServer(t)
			code, body := comboPost(t, baseURL+"/v1/chat/completions",
				`{"model":"mycombo","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
			if code == http.StatusOK {
				t.Fatalf("expected failure, got 200: %s", body)
			}
			if !strings.Contains(body, "mycombo") {
				t.Fatalf("error should name the requested combo: %s", body)
			}
			for _, leak := range []string{"family_aaaa", "family_bbbb", "deepseek-v4.1-flash"} {
				if strings.Contains(body, leak) {
					t.Fatalf("error leaked internal entry identity %q: %s", leak, body)
				}
			}
		})
	}
}
