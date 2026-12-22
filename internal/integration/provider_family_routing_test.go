package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"routenest/internal/admin"
	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/providers"
	"routenest/internal/requestlog"
	"routenest/internal/routing"
)

// Exercise every supported ingress against independent families sharing the
// same raw ID. Gemini is an upstream wire protocol, not a registered ingress.
func TestProviderFamilyIsolationAcrossIngresses(t *testing.T) {
	for _, mode := range []config.DispatchMode{config.DispatchModeLegacy, config.DispatchModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			const raw = "vendor/shared@revision"
			const ambiguous = "vendor/ambiguous"
			const familyA domain.ProviderFamilyID = "matrix_family_a"
			const familyB domain.ProviderFamilyID = "matrix_family_b"
			installPool(t, []Model{{ID: raw, Source: "provider", Provider: "A one", Status: "active"}})
			cfg := admin.DefaultProxyConfig()
			cfg.DispatchMode = mode
			installConfig(t, cfg)
			installProviders(t,
				&CustomProvider{ID: "matrix_a1", Name: "A one", FamilyID: familyA, BaseURL: "http://matrix-a1.test/v1", APIKey: "fixture-a1", ModelIDs: []string{raw, ambiguous}, ModelMap: map[string]string{raw: "upstream/a-one"}, Enabled: true, Priority: 1},
				&CustomProvider{ID: "matrix_a2", Name: "A two", FamilyID: familyA, BaseURL: "http://matrix-a2.test/v1", APIKey: "fixture-a2", ModelIDs: []string{raw}, ModelMap: map[string]string{raw: "upstream/a-two"}, Enabled: true, Priority: 2},
				&CustomProvider{ID: "matrix_b", Name: "B", FamilyID: familyB, BaseURL: "http://matrix-b.test/v1", APIKey: "fixture-b", ModelIDs: []string{raw, ambiguous}, ModelMap: map[string]string{raw: "upstream/b"}, Enabled: true},
			)
			if err := providers.EnsureProviderFamilies(); err != nil {
				t.Fatal(err)
			}
			if err := providers.SetDefaultProviderFamily(raw, familyA); err != nil {
				t.Fatal(err)
			}
			for id, cost := range map[string]string{"matrix_a1": "pass", "matrix_a2": "pass", "matrix_b": "free"} {
				if err := providers.SetModelCost(id, raw, cost); err != nil {
					t.Fatal(err)
				}
			}
			state, err := providers.SnapshotProviderFamilies()
			if err != nil {
				t.Fatal(err)
			}
			qualifiedA := state.Families[familyA].Prefix + "/" + raw
			qualifiedB := state.Families[familyB].Prefix + "/" + raw
			cfg = admin.SnapshotProxyConfig()
			cfg.Combos = []domain.ModelCombo{{ID: "matrix-combo", Name: "Explicit A then B", Enabled: true, Entries: []domain.ComboEntry{
				{Model: raw, ProviderFamilyID: familyA}, {Model: raw, ProviderFamilyID: familyB},
			}}}
			// An explicitly pinned sibling in a global chain is still not a combo.
			cfg.ModelChain = []string{qualifiedB, raw + "@matrix_b"}
			admin.SetProxyConfig(cfg)

			var mu sync.Mutex
			var seen []string
			failA := false
			installTransport(t, func(req *http.Request) *http.Response {
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				mu.Lock()
				seen = append(seen, req.URL.Host)
				shouldFail := failA && strings.HasPrefix(req.URL.Host, "matrix-a")
				mu.Unlock()
				wantModel := map[string]string{"matrix-a1.test": "upstream/a-one", "matrix-a2.test": "upstream/a-two", "matrix-b.test": "upstream/b"}[req.URL.Host]
				wantToken := map[string]string{"matrix-a1.test": "Bearer fixture-a1", "matrix-a2.test": "Bearer fixture-a2", "matrix-b.test": "Bearer fixture-b"}[req.URL.Host]
				if body["model"] != wantModel || req.Header.Get("Authorization") != wantToken {
					t.Errorf("wrong instance model/credential: host=%s model=%v authMatched=%v", req.URL.Host, body["model"], req.Header.Get("Authorization") == wantToken)
				}
				if shouldFail {
					return stubResp(req, http.StatusServiceUnavailable, `{"error":"fixture unavailable"}`)
				}
				if body["stream"] == true {
					return stubSSE(req, "data: {\"id\":\"matrix\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"family-ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				}
				return stubResp(req, http.StatusOK, `{"id":"matrix","choices":[{"index":0,"message":{"role":"assistant","content":"family-ok"},"finish_reason":"stop"}]}`)
			})
			baseURL := protocolTestServer(t)

			for _, protocol := range []struct{ name, path string }{
				{"chat", "/v1/chat/completions"}, {"responses", "/v1/responses"}, {"anthropic", "/v1/messages"},
			} {
				for _, stream := range []bool{false, true} {
					for _, tc := range []struct {
						name, model string
						fail        bool
						wantHosts   []string
						wantSuccess bool
					}{
						{"qualified A", qualifiedA, false, []string{"matrix-a1.test"}, true},
						{"qualified B", qualifiedB, false, []string{"matrix-b.test"}, true},
						{"bare default A", raw, false, []string{"matrix-a1.test"}, true},
						{"exact instance", raw + "@matrix_a2", false, []string{"matrix-a2.test"}, true},
						{"family failure", qualifiedA, true, []string{"matrix-a1.test", "matrix-a2.test"}, false},
						{"default failure", raw, true, []string{"matrix-a1.test", "matrix-a2.test"}, false},
						{"explicit combo", "matrix-combo", true, []string{"matrix-a1.test", "matrix-a2.test", "matrix-b.test"}, true},
						{"missing default", ambiguous, false, nil, false},
					} {
						t.Run(fmt.Sprintf("%s/stream=%v/%s", protocol.name, stream, tc.name), func(t *testing.T) {
							for _, id := range []string{"matrix_a1", "matrix_a2", "matrix_b"} {
								providers.ResetCooldowns(id, "")
							}
							providers.ResetRoutingState()
							mu.Lock()
							seen, failA = nil, tc.fail
							mu.Unlock()
							payload := map[string]any{"model": tc.model, "stream": stream, "max_tokens": 64}
							if protocol.name == "responses" {
								payload["input"] = "hi"
							} else {
								payload["messages"] = []any{map[string]any{"role": "user", "content": "hi"}}
							}
							body, _ := json.Marshal(payload)
							status, result := comboPost(t, baseURL+protocol.path, string(body))
							if (status == http.StatusOK) != tc.wantSuccess || tc.wantSuccess && !strings.Contains(result, "family-ok") {
								t.Errorf("status=%d success=%v body=%.300s", status, tc.wantSuccess, result)
							}
							mu.Lock()
							gotHosts := append([]string(nil), seen...)
							mu.Unlock()
							if !reflect.DeepEqual(gotHosts, tc.wantHosts) {
								t.Errorf("upstream order=%v want=%v", gotHosts, tc.wantHosts)
							}
							if tc.wantSuccess {
								page, err := requestlog.List(1, "")
								if err != nil || len(page.Items) != 1 {
									t.Fatalf("request log missing: %v", err)
								}
								entry := page.Items[0]
								wantProvider := map[string]string{"matrix-a1.test": "matrix_a1", "matrix-a2.test": "matrix_a2", "matrix-b.test": "matrix_b"}[tc.wantHosts[len(tc.wantHosts)-1]]
								if entry.ProviderID != wantProvider || entry.Model != raw {
									t.Errorf("wrong serving attribution: provider=%q model=%q want=%q/%q", entry.ProviderID, entry.Model, wantProvider, raw)
								}
								if tc.model != raw && entry.RequestedModel != tc.model {
									t.Errorf("requested reference lost: %q want %q", entry.RequestedModel, tc.model)
								}
							}
						})
					}
				}
			}
			for _, id := range []string{"matrix_a1", "matrix_a2", "matrix_b"} {
				providers.ResetCooldowns(id, "")
			}
			preview, err := routing.PreviewPlan(routing.PreviewOptions{ModelID: qualifiedA, IncludeCredentialCounts: true})
			if err != nil || len(preview.Candidates) != 2 {
				t.Fatalf("family preview=%+v err=%v", preview, err)
			}
			for _, candidate := range preview.Candidates {
				if candidate.ProviderID != "matrix_a1" && candidate.ProviderID != "matrix_a2" {
					t.Errorf("sibling entered family preview: %+v", candidate)
				}
			}
		})
	}
}
