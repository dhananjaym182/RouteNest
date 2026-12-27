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

// A legacy unpinned combo entry is a model-level alternative, not an explicit
// pin to the current bare-model default family. If that default family is
// unavailable, another enabled family offering the same model must be able to
// serve the request.
func TestComboUnpinnedEntryUsesAnyEnabledFamily(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			const raw = "shared/legacy-combo-model"
			const defaultFamily domain.ProviderFamilyID = "family_legacy_default"
			const activeFamily domain.ProviderFamilyID = "family_legacy_active"
			installPool(t, []Model{{ID: raw, Provider: "Default", Source: "provider", Status: "active"}})
			cfg := admin.DefaultProxyConfig()
			cfg.DispatchMode = mode
			installConfig(t, cfg)
			installProviders(t,
				&CustomProvider{ID: "legacy_default", Name: "Default", FamilyID: defaultFamily, BaseURL: "http://default.test/v1", APIKey: "sk", ModelIDs: []string{raw}, Enabled: false},
				&CustomProvider{ID: "legacy_active", Name: "Active", FamilyID: activeFamily, BaseURL: "http://active.test/v1", APIKey: "sk", ModelIDs: []string{raw}, Enabled: true},
			)
			if err := providers.EnsureProviderFamilies(); err != nil {
				t.Fatal(err)
			}
			if err := providers.SetDefaultProviderFamily(raw, defaultFamily); err != nil {
				t.Fatal(err)
			}
			providers.ResetCooldowns("", "")
			providers.ResetRoutingState()
			cfg = admin.SnapshotProxyConfig()
			cfg.DispatchMode = mode
			cfg.Combos = []domain.ModelCombo{{
				ID: "legacy-bridge", Name: "Legacy bridge", Enabled: true,
				Entries: []domain.ComboEntry{{Model: raw}},
			}}
			admin.SetProxyConfig(cfg)

			var hosts []string
			installTransport(t, func(req *http.Request) *http.Response {
				hosts = append(hosts, req.URL.Host)
				return stubResp(req, http.StatusOK, comboOkCompletion)
			})
			baseURL := protocolTestServer(t)
			code, body := comboPost(t, baseURL+"/v1/chat/completions",
				`{"model":"legacy-bridge","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s (hosts=%v)", code, body, hosts)
			}
			if len(hosts) != 1 || hosts[0] != "active.test" {
				t.Fatalf("hosts = %v, want [active.test]", hosts)
			}
		})
	}
}

// A family-pinned entry whose family has no route for the exact model is one
// unavailable alternative. Both dispatch modes must skip it and reach the
// next configured combo entry.
func TestComboFamilyEntryWithoutRouteFallsThrough(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			const missing = "missing/in-family-model"
			const working = "family/working-model"
			const famA domain.ProviderFamilyID = "family_bridge_a"
			const famB domain.ProviderFamilyID = "family_bridge_b"
			installPool(t, []Model{{ID: working, Provider: "Working", Source: "provider", Status: "active"}})
			cfg := admin.DefaultProxyConfig()
			cfg.DispatchMode = mode
			installConfig(t, cfg)
			installProviders(t,
				&CustomProvider{ID: "bridge_a", Name: "A", FamilyID: famA, BaseURL: "http://bridge-a.test/v1", APIKey: "sk", ModelIDs: []string{"family/other-model"}, Enabled: true},
				&CustomProvider{ID: "bridge_b", Name: "B", FamilyID: famB, BaseURL: "http://bridge-b.test/v1", APIKey: "sk", ModelIDs: []string{working}, Enabled: true},
			)
			if err := providers.EnsureProviderFamilies(); err != nil {
				t.Fatal(err)
			}
			providers.ResetCooldowns("", "")
			providers.ResetRoutingState()
			cfg = admin.SnapshotProxyConfig()
			cfg.DispatchMode = mode
			cfg.Combos = []domain.ModelCombo{{
				ID: "route-bridge", Name: "Route bridge", Enabled: true,
				Entries: []domain.ComboEntry{
					{Model: missing, ProviderFamilyID: famA},
					{Model: working, ProviderFamilyID: famB},
				},
			}}
			admin.SetProxyConfig(cfg)

			var hosts []string
			installTransport(t, func(req *http.Request) *http.Response {
				hosts = append(hosts, req.URL.Host)
				return stubResp(req, http.StatusOK, comboOkResponseFor(working))
			})
			baseURL := protocolTestServer(t)
			code, body := comboPost(t, baseURL+"/v1/chat/completions",
				`{"model":"route-bridge","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s (hosts=%v)", code, body, hosts)
			}
			if len(hosts) != 1 || hosts[0] != "bridge-b.test" {
				t.Fatalf("hosts = %v, want [bridge-b.test]", hosts)
			}
		})
	}
}

// One stale/unresolvable legacy entry (for example a deleted provider family)
// must not make enforce mode reject the whole combo before later entries can
// serve. Legacy mode already skipped it.
func TestComboStaleEntryDoesNotAbortInEnforceMode(t *testing.T) {
	const working = "working/stale-next"
	installPool(t, []Model{{ID: working, Provider: "Working", Source: "provider", Status: "active"}})
	cfg := admin.DefaultProxyConfig()
	cfg.DispatchMode = config.DispatchModeEnforce
	installConfig(t, cfg)
	installProviders(t, &CustomProvider{ID: "stale_next", Name: "Working", FamilyID: "family_stale_next", BaseURL: "http://stale-next.test/v1", APIKey: "sk", ModelIDs: []string{working}, Enabled: true})
	if err := providers.EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	cfg = admin.SnapshotProxyConfig()
	cfg.DispatchMode = config.DispatchModeEnforce
	cfg.Combos = []domain.ModelCombo{{
		ID: "stale-bridge", Name: "Stale bridge", Enabled: true,
		Entries: []domain.ComboEntry{
			{Model: "gone/model", ProviderFamilyID: "family_deleted_long_ago"},
			{Model: working, ProviderFamilyID: "family_stale_next"},
		},
	}}
	admin.SetProxyConfig(cfg)

	var hosts []string
	installTransport(t, func(req *http.Request) *http.Response {
		hosts = append(hosts, req.URL.Host)
		return stubResp(req, http.StatusOK, comboOkResponseFor(working))
	})
	baseURL := protocolTestServer(t)
	code, body := comboPost(t, baseURL+"/v1/chat/completions",
		`{"model":"stale-bridge","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s (hosts=%v)", code, body, hosts)
	}
	if len(hosts) != 1 || hosts[0] != "stale-next.test" {
		t.Fatalf("hosts = %v, want [stale-next.test]", hosts)
	}
}

// A transient "too many requests" 429 is retried on the same provider before
// the combo moves to its next entry; a quota/free-usage 429 is not.
func TestComboTransient429RetriesSameProviderBeforeNextEntry(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode)+"/transient", func(t *testing.T) {
			const raw = "retry/provider-model"
			installPool(t, []Model{{ID: raw, Provider: "A", Source: "provider", Status: "active"}})
			cfg := admin.DefaultProxyConfig()
			cfg.DispatchMode = mode
			installConfig(t, cfg)
			installProviders(t,
				&CustomProvider{ID: "retry_a", Name: "A", FamilyID: "family_retry_a", BaseURL: "http://retry-a.test/v1", APIKey: "sk", ModelIDs: []string{raw}, Enabled: true},
				&CustomProvider{ID: "retry_b", Name: "B", FamilyID: "family_retry_b", BaseURL: "http://retry-b.test/v1", APIKey: "sk", ModelIDs: []string{raw}, Enabled: true},
			)
			if err := providers.EnsureProviderFamilies(); err != nil {
				t.Fatal(err)
			}
			providers.ResetCooldowns("retry_a", "")
			providers.ResetCooldowns("retry_b", "")
			if providerstate.HasDefault() {
				for _, id := range []domain.ProviderInstanceID{"retry_a", "retry_b"} {
					_, _ = providerstate.Default().ClearMatching(id, func(domain.AvailabilityObservation) bool { return true })
				}
			}
			providers.ResetRoutingState()
			cfg = admin.SnapshotProxyConfig()
			cfg.DispatchMode = mode
			cfg.Combos = []domain.ModelCombo{{
				ID: "retry-bridge", Name: "Retry bridge", Enabled: true,
				Entries: []domain.ComboEntry{
					{Model: raw, ProviderFamilyID: "family_retry_a"},
					{Model: raw, ProviderFamilyID: "family_retry_b"},
				},
			}}
			admin.SetProxyConfig(cfg)

			var hosts []string
			aCalls := 0
			installTransport(t, func(req *http.Request) *http.Response {
				hosts = append(hosts, req.URL.Host)
				if req.URL.Host == "retry-a.test" {
					aCalls++
					if aCalls == 1 {
						return stubResp(req, http.StatusTooManyRequests, `{"error":{"message":"Too many requests. Please try again later.","type":"bad_response_status_code","code":"bad_response_status_code"}}`)
					}
					return stubResp(req, http.StatusOK, comboOkResponseFor(raw))
				}
				return stubResp(req, http.StatusInternalServerError, `{"error":"unexpected fallback"}`)
			})
			baseURL := protocolTestServer(t)
			code, body := comboPost(t, baseURL+"/v1/chat/completions",
				`{"model":"retry-bridge","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s (hosts=%v)", code, body, hosts)
			}
			if len(hosts) != 2 || hosts[0] != "retry-a.test" || hosts[1] != "retry-a.test" {
				t.Fatalf("hosts = %v, want two same-provider attempts", hosts)
			}
		})
	}
}

func TestComboQuota429SkipsProviderWithoutReplay(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			const raw = "quota/entry-model"
			installPool(t, []Model{{ID: raw, Provider: "B", Source: "provider", Status: "active"}})
			cfg := admin.DefaultProxyConfig()
			cfg.DispatchMode = mode
			installConfig(t, cfg)
			installProviders(t,
				&CustomProvider{ID: "quota_a", Name: "A", FamilyID: "family_quota_a", BaseURL: "http://quota-a.test/v1", APIKey: "sk", ModelIDs: []string{raw}, Enabled: true},
				&CustomProvider{ID: "quota_b", Name: "B", FamilyID: "family_quota_b", BaseURL: "http://quota-b.test/v1", APIKey: "sk", ModelIDs: []string{raw}, Enabled: true},
			)
			if err := providers.EnsureProviderFamilies(); err != nil {
				t.Fatal(err)
			}
			providers.ResetCooldowns("quota_a", "")
			providers.ResetCooldowns("quota_b", "")
			if providerstate.HasDefault() {
				for _, id := range []domain.ProviderInstanceID{"quota_a", "quota_b"} {
					_, _ = providerstate.Default().ClearMatching(id, func(domain.AvailabilityObservation) bool { return true })
				}
			}
			providers.ResetRoutingState()
			cfg = admin.SnapshotProxyConfig()
			cfg.DispatchMode = mode
			cfg.Combos = []domain.ModelCombo{{
				ID: "quota-bridge", Name: "Quota bridge", Enabled: true,
				Entries: []domain.ComboEntry{
					{Model: raw, ProviderFamilyID: "family_quota_a"},
					{Model: raw, ProviderFamilyID: "family_quota_b"},
				},
			}}
			admin.SetProxyConfig(cfg)

			var hosts []string
			installTransport(t, func(req *http.Request) *http.Response {
				hosts = append(hosts, req.URL.Host)
				if req.URL.Host == "quota-a.test" {
					return stubResp(req, http.StatusTooManyRequests, `{"type":"error","error":{"type":"FreeUsageLimitError","message":"Free usage limit reached"}}`)
				}
				return stubResp(req, http.StatusOK, comboOkResponseFor(raw))
			})
			baseURL := protocolTestServer(t)
			code, body := comboPost(t, baseURL+"/v1/chat/completions",
				`{"model":"quota-bridge","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s (hosts=%v)", code, body, hosts)
			}
			if len(hosts) != 2 || hosts[0] != "quota-a.test" || hosts[1] != "quota-b.test" {
				t.Fatalf("hosts = %v, want quota provider skipped then next entry", hosts)
			}
		})
	}
}

func comboOkResponseFor(model string) string {
	return `{"id":"ok","object":"chat.completion","model":"` + model + `","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
}

// Chat streaming in both modes must be able to advance through every configured
// combo entry before giving up, not stop after the single-model bootstrap
// retry budget.
func TestComboChatStreamingFallthrough(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			const modelA = "stream-a/model"
			const modelB = "stream-b/model"
			const modelC = "stream-c/model"
			installPool(t, []Model{
				{ID: modelA, Provider: "A", Source: "provider", Status: "active"},
				{ID: modelB, Provider: "B", Source: "provider", Status: "active"},
				{ID: modelC, Provider: "C", Source: "provider", Status: "active"},
			})
			cfg := admin.DefaultProxyConfig()
			cfg.DispatchMode = mode
			installConfig(t, cfg)
			installProviders(t,
				&CustomProvider{ID: "stream_prov_a", Name: "A", FamilyID: "family_stream_a", BaseURL: "http://stream-a.test/v1", APIKey: "sk", ModelIDs: []string{modelA}, Enabled: true},
				&CustomProvider{ID: "stream_prov_b", Name: "B", FamilyID: "family_stream_b", BaseURL: "http://stream-b.test/v1", APIKey: "sk", ModelIDs: []string{modelB}, Enabled: true},
				&CustomProvider{ID: "stream_prov_c", Name: "C", FamilyID: "family_stream_c", BaseURL: "http://stream-c.test/v1", APIKey: "sk", ModelIDs: []string{modelC}, Enabled: true},
			)
			if err := providers.EnsureProviderFamilies(); err != nil {
				t.Fatal(err)
			}
			providers.ResetCooldowns("", "")
			providers.ResetRoutingState()
			cfg = admin.SnapshotProxyConfig()
			cfg.DispatchMode = mode
			cfg.Combos = []domain.ModelCombo{{
				ID: "stream-bridge", Name: "Stream bridge", Enabled: true,
				Entries: []domain.ComboEntry{
					{Model: modelA, ProviderFamilyID: "family_stream_a"},
					{Model: modelB, ProviderFamilyID: "family_stream_b"},
					{Model: modelC, ProviderFamilyID: "family_stream_c"},
				},
			}}
			admin.SetProxyConfig(cfg)

			var hosts []string
			installTransport(t, func(req *http.Request) *http.Response {
				hosts = append(hosts, req.URL.Host)
				if req.URL.Host == "stream-c.test" {
					return stubSSE(req, "data: {\"choices\":[{\"delta\":{\"content\":\"stream-ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				}
				return stubSSE(req, "")
			})
			baseURL := protocolTestServer(t)
			code, body := comboPost(t, baseURL+"/v1/chat/completions",
				`{"model":"stream-bridge","stream":true,"max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
			if code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s (hosts=%v)", code, body, hosts)
			}
			if !strings.Contains(body, "stream-ok") {
				t.Fatalf("stream body missing final entry content: %s (hosts=%v)", body, hosts)
			}
			if len(hosts) != 3 || hosts[0] != "stream-a.test" || hosts[1] != "stream-b.test" || hosts[2] != "stream-c.test" {
				t.Fatalf("hosts = %v, want [stream-a.test stream-b.test stream-c.test]", hosts)
			}
		})
	}
}
