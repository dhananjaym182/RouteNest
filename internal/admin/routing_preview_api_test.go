package admin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"routenest/internal/admin"
	"routenest/internal/adminauth"
	"routenest/internal/budget"
	"routenest/internal/combos"
	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/models"
	"routenest/internal/providerstate"
	"routenest/internal/routing"
)

const maxPreviewTestBody = 17 << 10

type previewEnvelope struct {
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Code    string `json:"code"`
	Data    struct {
		Preview routing.PreviewResult `json:"preview"`
	} `json:"data"`
}

func previewTestConfig() *admin.ProxyConfig {
	cfg := admin.DefaultProxyConfig()
	cfg.Strategy = "round_robin"
	cfg.DispatchMode = config.DispatchModeEnforce
	cfg.OnlyFree = false
	return cfg
}

func callRoutingPreview(t *testing.T, h *adminRouteTestHarness, body string) (int, previewEnvelope) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, h.request(http.MethodPost, "/admin/api/routing/preview", body))
	var envelope previewEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode preview response: %v (%s)", err, rec.Body.String())
	}
	return rec.Code, envelope
}

func planForPreviewClient(t *testing.T, cfg *admin.ProxyConfig, clientModel string, onlyFree bool) routing.CandidatePlan {
	t.Helper()
	options := routing.SnapshotOptions{ModelID: clientModel, OnlyFree: onlyFree, Strategy: cfg.Strategy}
	if combo, ok := combos.FindCombo(clientModel); ok {
		plan, _, err := routing.SnapshotAndPlanCombo(options, combo)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	_, pin, err := routing.ResolveModelReference(clientModel)
	if err != nil {
		t.Fatal(err)
	}
	var plan routing.CandidatePlan
	if (pin.ProviderID != "" || pin.FamilyID != "" || pin.ProviderName != "") && !pin.Defaulted {
		plan, _, err = routing.SnapshotAndPlan(options, nil)
	} else {
		plan, _, err = routing.SnapshotAndPlan(options, routing.ModelFallbackChain(clientModel))
	}
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func previewCandidateKeys(preview routing.PreviewResult) []string {
	out := make([]string, 0, len(preview.Candidates))
	for _, candidate := range preview.Candidates {
		out = append(out, fmt.Sprintf("%s:%s:%s:g%d", candidate.ProviderID, candidate.ModelID, candidate.UpstreamModelID, candidate.Group))
	}
	return out
}

func planCandidateKeys(plan routing.CandidatePlan) []string {
	out := make([]string, 0, len(plan.Candidates))
	for _, candidate := range plan.Candidates {
		out = append(out, fmt.Sprintf("%s:%s:%s:g%d", candidate.ProviderID, candidate.ModelID, candidate.UpstreamModelID, candidate.Group))
	}
	return out
}

func previewExclusionKeys(preview routing.PreviewResult) []string {
	out := make([]string, 0, len(preview.Excluded))
	for _, exclusion := range preview.Excluded {
		out = append(out, fmt.Sprintf("%s:%s:%s", exclusion.ProviderID, exclusion.ModelID, exclusion.Reason))
	}
	return out
}

func planExclusionKeys(plan routing.CandidatePlan) []string {
	out := make([]string, 0, len(plan.Excluded))
	for _, exclusion := range plan.Excluded {
		out = append(out, fmt.Sprintf("%s:%s:%s", exclusion.ProviderID, exclusion.ModelID, exclusion.Reason))
	}
	return out
}

func assertPreviewMatchesPlan(t *testing.T, preview routing.PreviewResult, plan routing.CandidatePlan) {
	t.Helper()
	if got, want := previewCandidateKeys(preview), planCandidateKeys(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("candidate order mismatch: preview=%v production=%v", got, want)
	}
	if got, want := previewExclusionKeys(preview), planExclusionKeys(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("exclusion mismatch: preview=%v production=%v", got, want)
	}
}

func TestRoutingPreviewMatchesUnifiedPlanner(t *testing.T) {
	custom := func(id, name, model string, free, enabled bool) *CustomProvider {
		return &CustomProvider{
			ID: id, Name: name, BaseURL: "http://" + id + ".preview.test/v1",
			Enabled: enabled, Free: free, ModelIDs: []string{model},
		}
	}

	t.Run("one eligible provider", func(t *testing.T) {
		model := "rp-preview-one-free"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_a", "Preview A", model, false, true))
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if len(preview.Candidates) != 1 || preview.Candidates[0].ProviderID != "rp_preview_a" {
			t.Fatalf("candidates = %+v", preview.Candidates)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("bare default stays within configured family", func(t *testing.T) {
		model := "rp-preview-multi"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		installPool(t, []Model{{ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active"}})
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_paid", "Preview Paid", model, false, true))
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if len(preview.Candidates) != 1 || preview.Candidates[0].ProviderID != "rp_preview_paid" {
			t.Fatalf("bare model escaped its configured provider family: %+v", preview.Candidates)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("free only restriction", func(t *testing.T) {
		model := "rp-preview-restricted"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		installPool(t, []Model{{ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active"}})
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_paid_only", "Preview Paid Only", model, false, true))
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`","onlyFree":true}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if preview.Policy.OnlyFreeSource != "preview_override" || !preview.Policy.OnlyFree {
			t.Fatalf("policy = %+v", preview.Policy)
		}
		if got := previewExclusionKeys(preview); !containsKey(got, "rp_preview_paid_only:"+model+":not_free_eligible") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, true))
	})

	t.Run("free only from configuration", func(t *testing.T) {
		model := "rp-preview-configured-restriction"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		cfg.OnlyFree = true
		installPool(t, []Model{{ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active"}})
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_config_paid", "Preview Config Paid", model, false, true))
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if preview.Policy.OnlyFreeSource != "configuration" || !preview.Policy.OnlyFree {
			t.Fatalf("policy = %+v", preview.Policy)
		}
		if got := previewExclusionKeys(preview); !containsKey(got, "rp_preview_config_paid:"+model+":not_free_eligible") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, true))
	})

	t.Run("disabled provider", func(t *testing.T) {
		model := "rp-preview-disabled-provider"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t,
			custom("rp_preview_off", "Preview Off", model, true, false),
			custom("rp_preview_on", "Preview On", model, true, true),
		)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if len(preview.Candidates) != 1 || preview.Candidates[0].ProviderID != "rp_preview_on" {
			t.Fatalf("candidates = %+v", preview.Candidates)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("inactive offering", func(t *testing.T) {
		model := "rp-preview-inactive-offering"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		installPool(t, []Model{{
			ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "inactive",
		}})
		installConfig(t, cfg)
		installProviders(t)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if got := previewExclusionKeys(preview); !containsKey(got, "cline:"+model+":offering_inactive") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("delisted offering", func(t *testing.T) {
		model := "rp-preview-delisted-offering"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		installPool(t, []Model{{
			ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active", Delisted: true,
		}})
		installConfig(t, cfg)
		installProviders(t)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if got := previewExclusionKeys(preview); !containsKey(got, "cline:"+model+":offering_delisted") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("provider cooldown", func(t *testing.T) {
		model := "rp-preview-provider-cooldown"
		cfg := previewTestConfig()
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_cool", "Preview Cooling", model, true, true))
		scope := domain.AvailabilityScope{ProviderID: "rp_preview_cool"}
		applyPreviewObservation(t, scope, "")
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if got := previewExclusionKeys(preview); !containsKey(got, "rp_preview_cool:"+model+":provider_cooldown") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("model cooldown", func(t *testing.T) {
		model := "rp-preview-model-cooldown"
		cfg := previewTestConfig()
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_mcool", "Preview Model Cooling", model, true, true))
		scope := domain.AvailabilityScope{ProviderID: "rp_preview_mcool", ModelID: model}
		applyPreviewObservation(t, scope, "")
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if got := previewExclusionKeys(preview); !containsKey(got, "rp_preview_mcool:"+model+":model_cooldown") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("credential cooldown", func(t *testing.T) {
		model := "rp-preview-credential-cooldown"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		account := comboTestAccount("preview_credential")
		account.ModelCooldowns = map[string]time.Time{model: time.Now().Add(time.Hour)}
		installPool(t, []Model{{ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active"}}, account)
		installConfig(t, cfg)
		installProviders(t)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		// The existing planner reports an unavailable/cooling credential as
		// credential_missing; preview must mirror that exact exclusion.
		if got := previewExclusionKeys(preview); !containsKey(got, "cline:"+model+":credential_missing") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("budget exhaustion", func(t *testing.T) {
		model := "rp-preview-budget"
		providerID := fmt.Sprintf("rp_preview_budget_%d", time.Now().UnixNano())
		cfg := previewTestConfig()
		installPool(t, nil)
		installConfig(t, cfg)
		provider := custom(providerID, "Preview Budget", model, true, true)
		provider.DailyLimit = 1
		installProviders(t, provider)
		_, err := budget.Default().CheckAndRecordWithPolicy(context.Background(), budget.AdmissionCommand{
			ProviderID: provider.ID, ModelID: model, AttemptID: fmt.Sprintf("preview-budget-event-%d", time.Now().UnixNano()), At: time.Now(),
			Policy: budget.Policy{DailyLimit: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if got := previewExclusionKeys(preview); !containsKey(got, providerID+":"+model+":budget_exhausted") {
			t.Fatalf("exclusions = %v", got)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("provider pin", func(t *testing.T) {
		model := "rp-preview-pin"
		cfg := previewTestConfig()
		cfg.ProviderModelPrefixes = map[string]string{"pinpa": "rp_preview_pin_a", "pinpb": "rp_preview_pin_b"}
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t,
			custom("rp_preview_pin_a", "Preview Pin A", model, true, true),
			custom("rp_preview_pin_b", "Preview Pin B", model, true, true),
		)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`","provider":"Preview Pin A"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if preview.ClientModel != "pinpa/"+model || len(preview.Candidates) != 1 || preview.Candidates[0].ProviderID != "rp_preview_pin_a" {
			t.Fatalf("pinned preview = %+v", preview)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("provider pin without compact namespace", func(t *testing.T) {
		model := "rp-preview-legacy-pin"
		cfg := previewTestConfig()
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t,
			custom("rp_preview_legacy_pin_a", "Preview Legacy Pin A", model, true, true),
			custom("rp_preview_legacy_pin_b", "Preview Legacy Pin B", model, true, true),
		)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`","provider":"Preview Legacy Pin A"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if preview.ClientModel != model+"@rp_preview_legacy_pin_a" || len(preview.Candidates) != 1 || preview.Candidates[0].ProviderID != "rp_preview_legacy_pin_a" {
			t.Fatalf("legacy pinned preview = %+v", preview)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("alias", func(t *testing.T) {
		model := "rp-preview-alias-target"
		cfg := previewTestConfig()
		cfg.ModelAliases = []config.ModelAlias{{Alias: "rp-preview-alias", Target: model, Force: true}}
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_alias", "Preview Alias", model, true, true))
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"rp-preview-alias"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if !preview.AliasApplied || preview.ClientModel != model || preview.ResolvedModel != model {
			t.Fatalf("alias resolution = %+v", preview)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("combo", func(t *testing.T) {
		first, second := "rp-preview-combo-a", "rp-preview-combo-b"
		cfg := previewTestConfig()
		cfg.Combos = []domain.ModelCombo{{
			ID: "rp-preview-combo", Name: "Preview Combo", Enabled: true,
			Entries: []domain.ComboEntry{
				{Model: first, Source: "provider", Provider: "rp_preview_combo_a"},
				{Model: second, Source: "provider", Provider: "rp_preview_combo_b"},
			},
		}}
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t,
			custom("rp_preview_combo_a", "Preview Combo A", first, true, true),
			custom("rp_preview_combo_b", "Preview Combo B", second, true, true),
		)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"rp-preview-combo"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if preview.Policy.Mode != "combo" || preview.Combo == nil || preview.Combo.ID != "rp-preview-combo" {
			t.Fatalf("combo preview = %+v", preview)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("fallback chain", func(t *testing.T) {
		primary, fallback := "rp-preview-chain-primary", "rp-preview-chain-fallback"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{fallback}
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t,
			custom("rp_preview_chain_a", "Preview Chain A", primary, true, true),
			custom("rp_preview_chain_b", "Preview Chain B", fallback, true, true),
		)
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+primary+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if preview.Policy.Mode != "fallback_chain" || len(preview.Candidates) != 1 || preview.Candidates[0].ProviderID != "rp_preview_chain_a" {
			t.Fatalf("fallback preview = %+v", preview)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})

	t.Run("no eligible candidates", func(t *testing.T) {
		model := "rp-preview-none"
		cfg := previewTestConfig()
		cfg.ModelChain = []string{model}
		installPool(t, nil)
		installConfig(t, cfg)
		installProviders(t, custom("rp_preview_none", "Preview None", model, true, false))
		h := newAdminRouteTestHarness(t)
		status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
		if status != http.StatusOK || !envelope.Success {
			t.Fatalf("status=%d error=%s", status, envelope.Error)
		}
		preview := envelope.Data.Preview
		if len(preview.Candidates) != 0 || preview.Selected != nil {
			t.Fatalf("preview should have no candidates: %+v", preview)
		}
		assertPreviewMatchesPlan(t, preview, planForPreviewClient(t, cfg, preview.ClientModel, preview.Policy.OnlyFree))
	})
}

func applyPreviewObservation(t *testing.T, scope domain.AvailabilityScope, credential domain.CredentialID) {
	t.Helper()
	scope.CredentialID = credential
	observation := domain.AvailabilityObservation{
		Kind: domain.ObservationRateLimited, Scope: scope, Until: time.Now().Add(time.Hour),
		Source: "routing-preview-test", Confidence: domain.ConfidenceExplicit,
	}
	if err := providerstate.Default().Apply(observation); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = providerstate.Default().Recover(scope) })
}

func containsKey(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestRoutingPreviewTypedErrors(t *testing.T) {
	model := "rp-preview-error-model"
	cfg := previewTestConfig()
	cfg.ModelChain = []string{model}
	installPool(t, nil)
	installConfig(t, cfg)
	installProviders(t,
		&CustomProvider{ID: "rp_preview_shared_a", Name: "Shared Preview", BaseURL: "http://a.test/v1", Enabled: true, Free: true, ModelIDs: []string{model}},
		&CustomProvider{ID: "rp_preview_shared_b", Name: "Shared Preview", BaseURL: "http://b.test/v1", Enabled: true, Free: true, ModelIDs: []string{model}},
	)
	h := newAdminRouteTestHarness(t)

	tests := []struct {
		name string
		body string
		code string
	}{
		{name: "missing model", body: `{}`, code: routing.PreviewInvalidModel},
		{name: "ambiguous provider name", body: `{"model":"` + model + `","provider":"Shared Preview"}`, code: routing.PreviewProviderPinAmbig},
		{name: "unknown provider", body: `{"model":"` + model + `","provider":"missing"}`, code: routing.PreviewProviderPinInvalid},
		{name: "unknown field", body: `{"model":"` + model + `","extra":true}`, code: "invalid_request"},
		{name: "malformed json", body: `{"model":`, code: "invalid_request"},
		{name: "trailing json", body: `{"model":"` + model + `"} {}`, code: "invalid_request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, envelope := callRoutingPreview(t, h, tc.body)
			if status != http.StatusBadRequest || envelope.Code != tc.code {
				t.Fatalf("status=%d code=%q error=%q, want 400 %q", status, envelope.Code, envelope.Error, tc.code)
			}
		})
	}
	t.Run("body too large", func(t *testing.T) {
		status, envelope := callRoutingPreview(t, h, `{"model":"`+strings.Repeat("a", maxPreviewTestBody)+`"}`)
		if status != http.StatusRequestEntityTooLarge || envelope.Code != "body_too_large" {
			t.Fatalf("status=%d code=%q", status, envelope.Code)
		}
	})

	disabled := "rp-preview-disabled-model"
	installPool(t, []Model{{ID: disabled, Source: models.SourceRemote, Cost: models.CostFree, Status: "active", Disabled: true}})
	status, envelope := callRoutingPreview(t, h, `{"model":"`+disabled+`"}`)
	if status != http.StatusBadRequest || envelope.Code != routing.PreviewModelDisabled {
		t.Fatalf("disabled model status=%d code=%q", status, envelope.Code)
	}

	cfg.Combos = []domain.ModelCombo{{ID: "rp-preview-disabled-combo", Enabled: false}}
	installConfig(t, cfg)
	status, envelope = callRoutingPreview(t, h, `{"model":"rp-preview-disabled-combo"}`)
	if status != http.StatusBadRequest || envelope.Code != routing.PreviewComboDisabled {
		t.Fatalf("disabled combo status=%d code=%q", status, envelope.Code)
	}
}

func TestRoutingPreviewExplicitProviderOverridesBareModelDefaultFamily(t *testing.T) {
	model := "rp-preview-explicit-provider"
	cfg := previewTestConfig()
	cfg.ProviderModelPrefixes = map[string]string{
		"previewa": "rp_preview_default_a",
		"previewb": "rp_preview_explicit_b",
	}
	installPool(t, nil)
	installConfig(t, cfg)
	installProviders(t,
		&CustomProvider{ID: "rp_preview_default_a", Name: "Preview Default A", BaseURL: "http://rp_preview_default_a.preview.test/v1", ModelIDs: []string{model}, Enabled: true},
		&CustomProvider{ID: "rp_preview_explicit_b", Name: "Preview Explicit B", BaseURL: "http://rp_preview_explicit_b.preview.test/v1", ModelIDs: []string{model}, Enabled: true},
	)
	h := newAdminRouteTestHarness(t)
	status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`","provider":"Preview Explicit B"}`)
	if status != http.StatusOK || !envelope.Success {
		t.Fatalf("status=%d code=%q error=%q", status, envelope.Code, envelope.Error)
	}
	preview := envelope.Data.Preview
	if preview.ClientModel != "previewb/"+model || len(preview.Candidates) != 1 || preview.Candidates[0].ProviderID != "rp_preview_explicit_b" {
		t.Fatalf("explicit provider did not override the bare-model default: %+v", preview)
	}
}

func TestRoutingPreviewUnavailableState(t *testing.T) {
	cfg := previewTestConfig()
	installPool(t, nil)
	installConfig(t, cfg)
	installProviders(t, &CustomProvider{
		ID: "cline", Name: "Collision", BaseURL: "http://collision.test/v1", Enabled: true,
		ModelIDs: []string{"rp-preview-collision"},
	})
	h := newAdminRouteTestHarness(t)
	status, envelope := callRoutingPreview(t, h, `{"model":"rp-preview-collision"}`)
	if status != http.StatusServiceUnavailable || envelope.Code != routing.PreviewStateUnavailable {
		t.Fatalf("status=%d code=%q error=%q", status, envelope.Code, envelope.Error)
	}
}

func TestRoutingPreviewPermissionRedaction(t *testing.T) {
	model := "rp-preview-redaction"
	cfg := previewTestConfig()
	account := comboTestAccount("preview_redaction")
	installPool(t, []Model{{ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active"}}, account)
	installConfig(t, cfg)
	installProviders(t, &CustomProvider{
		ID: "rp_preview_public", Name: "Preview Public", BaseURL: "http://public.test/v1",
		Enabled: true, Free: true, ModelIDs: []string{model},
	})
	credential := domain.ClineCredentialID(account.AccountID, account.Email)
	applyPreviewObservation(t, domain.AvailabilityScope{ProviderID: "cline", ModelID: model}, credential)

	h := newAdminRouteTestHarness(t)
	status, envelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
	if status != http.StatusOK || !envelope.Success {
		t.Fatalf("break-glass status=%d error=%s", status, envelope.Error)
	}
	preview := envelope.Data.Preview
	if !preview.Policy.CredentialCountsVisible {
		t.Fatal("break-glass should see credential counts")
	}
	if len(preview.Evidence.Observations) != 1 || preview.Evidence.Observations[0].Scope.CredentialID != credential {
		t.Fatalf("break-glass observation = %+v", preview.Evidence.Observations)
	}

	viewerCookie, viewerCSRF := h.loginRole(t, "routing-preview-viewer", adminauth.RoleViewer)
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, h.requestAs(http.MethodPost, "/admin/api/routing/preview", `{"model":"`+model+`"}`, viewerCookie, viewerCSRF))
	var viewer previewEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &viewer); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || !viewer.Success {
		t.Fatalf("viewer status=%d error=%s", rec.Code, viewer.Error)
	}
	if viewer.Data.Preview.Policy.CredentialCountsVisible {
		t.Fatal("viewer must not see credential counts")
	}
	if len(viewer.Data.Preview.Candidates) == 0 || viewer.Data.Preview.Candidates[0].CredentialCount != nil {
		t.Fatalf("viewer candidates = %+v", viewer.Data.Preview.Candidates)
	}
	if len(viewer.Data.Preview.Evidence.Observations) != 1 || viewer.Data.Preview.Evidence.Observations[0].Scope.CredentialID != "" {
		t.Fatalf("viewer observation was not redacted: %+v", viewer.Data.Preview.Evidence.Observations)
	}

	anonymous := httptest.NewRecorder()
	h.mux.ServeHTTP(anonymous, h.requestAs(http.MethodPost, "/admin/api/routing/preview", `{"model":"`+model+`"}`, nil, ""))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
	missingCSRF := httptest.NewRecorder()
	h.mux.ServeHTTP(missingCSRF, h.requestAs(http.MethodPost, "/admin/api/routing/preview", `{"model":"`+model+`"}`, viewerCookie, ""))
	if missingCSRF.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d", missingCSRF.Code)
	}
}

func TestRoutingPreviewRepeatedCallsKeepPlanStable(t *testing.T) {
	model := "rp-preview-repeat"
	cfg := previewTestConfig()
	cfg.Strategy = "weighted_round_robin"
	installPool(t, nil)
	installConfig(t, cfg)
	installProviders(t,
		&CustomProvider{ID: "rp_preview_repeat_a", Name: "Repeat A", BaseURL: "http://a.test/v1", Enabled: true, Free: true, ModelIDs: []string{model}, Weight: 1},
		&CustomProvider{ID: "rp_preview_repeat_b", Name: "Repeat B", BaseURL: "http://b.test/v1", Enabled: true, Free: true, ModelIDs: []string{model}, Weight: 1},
	)
	h := newAdminRouteTestHarness(t)
	status, first := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
	if status != http.StatusOK || !first.Success {
		t.Fatalf("first status=%d error=%s", status, first.Error)
	}
	status, second := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
	if status != http.StatusOK || !second.Success {
		t.Fatalf("second status=%d error=%s", status, second.Error)
	}
	if got, want := previewCandidateKeys(second.Data.Preview), previewCandidateKeys(first.Data.Preview); !reflect.DeepEqual(got, want) {
		t.Fatalf("repeated preview changed order: %v then %v", want, got)
	}
	if strings.TrimSpace(first.Data.Preview.Policy.Strategy) != "weighted_round_robin" {
		t.Fatalf("strategy = %q", first.Data.Preview.Policy.Strategy)
	}
}
