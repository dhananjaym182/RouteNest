package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"routenest/internal/accounts"
	"routenest/internal/adminauth"
	"routenest/internal/config"
	"routenest/internal/diagnostics"
	"routenest/internal/models"
	"routenest/internal/providers"
	"routenest/internal/providerstate"
	"routenest/internal/requestlog"
)

type diagnosticsEnvelope struct {
	Success bool                    `json:"success"`
	Code    string                  `json:"code"`
	Data    diagnosticsEnvelopeData `json:"data"`
}

type diagnosticsEnvelopeData struct {
	Diagnostics diagnostics.Result `json:"diagnostics"`
}

func callGatewayDiagnostics(t *testing.T, h *adminRouteTestHarness, query string) (int, diagnosticsEnvelope, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, h.request(http.MethodGet, "/admin/api/diagnostics"+query, ""))
	var envelope diagnosticsEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode diagnostics response: %v (%s)", err, rec.Body.String())
	}
	return rec.Code, envelope, rec.Body.String()
}

func diagnosticByCode(result diagnostics.Result, code string) (diagnostics.Diagnostic, bool) {
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == code {
			return diagnostic, true
		}
	}
	return diagnostics.Diagnostic{}, false
}

func TestGatewayDiagnosticsMatchesHealthAndRuntimePreview(t *testing.T) {
	model := "diag-consistent-model"
	cfg := previewTestConfig()
	cfg.ModelChain = []string{model}
	installPool(t, []Model{{ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active"}})
	installConfig(t, cfg)
	installProviders(t, &CustomProvider{
		ID: "diag_consistent", Name: "Diagnostics Consistent", BaseURL: "http://diag-consistent.test/v1",
		Enabled: true, Free: true, ModelIDs: []string{model},
	})
	h := newAdminRouteTestHarness(t)

	status, previewEnvelope := callRoutingPreview(t, h, `{"model":"`+model+`"}`)
	if status != http.StatusOK || !previewEnvelope.Success || previewEnvelope.Data.Preview.Selected == nil {
		t.Fatalf("preview status=%d error=%s", status, previewEnvelope.Error)
	}
	selected := previewEnvelope.Data.Preview.Selected

	status, envelope, _ := callGatewayDiagnostics(t, h, "?model="+model)
	if status != http.StatusOK || !envelope.Success {
		t.Fatalf("diagnostics status=%d code=%s", status, envelope.Code)
	}
	result := envelope.Data.Diagnostics
	if result.Model != model || result.Coverage.RoutingPreview != "ready" || result.Coverage.Providers != "ready" {
		t.Fatalf("diagnostics coverage = %+v", result.Coverage)
	}
	candidate, ok := diagnosticByCode(result, "routing_candidate_available")
	if !ok {
		t.Fatalf("missing candidate diagnostic: %+v", result.Diagnostics)
	}
	if candidate.Evidence["selectedProvider"] != selected.ProviderID || candidate.Evidence["selectedModel"] != selected.ModelID {
		t.Fatalf("diagnostics candidate %+v does not match preview %+v", candidate.Evidence, selected)
	}
	if candidate.Evidence["candidates"] == "" {
		t.Fatalf("candidate evidence missing count: %+v", candidate.Evidence)
	}

	stateRec := httptest.NewRecorder()
	h.mux.ServeHTTP(stateRec, h.request(http.MethodGet, "/admin/api/provider-state", ""))
	if stateRec.Code != http.StatusOK {
		t.Fatalf("provider-state status=%d", stateRec.Code)
	}
	var state struct {
		Data struct {
			RuntimeState struct {
				Ready bool `json:"ready"`
			} `json:"runtimeState"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stateRec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	gateway, ok := diagnosticByCode(result, "gateway_runtime_ready")
	if state.Data.RuntimeState.Ready && (!ok || gateway.Severity != diagnostics.SeverityHealthy) {
		t.Fatalf("health runtime ready but diagnostics = %+v", result.Diagnostics)
	}
}

func TestGatewayDiagnosticsAuthenticationAndPermissionRedaction(t *testing.T) {
	model := "diag-redaction-model"
	account := comboTestAccount("diag_secret_account")
	cfg := previewTestConfig()
	cfg.ModelChain = []string{model}
	installPool(t, []Model{{ID: model, Source: models.SourceRemote, Cost: models.CostFree, Status: "active"}}, account)
	installConfig(t, cfg)
	installProviders(t, &CustomProvider{
		ID: "diag_redaction", Name: "Diagnostics Redaction", BaseURL: "http://diag-redaction.test/v1",
		Enabled: true, Free: true, ModelIDs: []string{model},
	})
	h := newAdminRouteTestHarness(t)

	status, envelope, payload := callGatewayDiagnostics(t, h, "?model="+model)
	if status != http.StatusOK || !envelope.Success {
		t.Fatalf("break-glass status=%d code=%s", status, envelope.Code)
	}
	if strings.Contains(payload, account.Email) || strings.Contains(payload, account.AccountID) {
		t.Fatalf("credential identity leaked: %s", payload)
	}
	if _, ok := diagnosticByCode(envelope.Data.Diagnostics, "credentials_healthy"); !ok {
		t.Fatalf("break-glass should see credential evidence: %+v", envelope.Data.Diagnostics)
	}

	viewerCookie, _ := h.loginRole(t, "diagnostics-viewer", adminauth.RoleViewer)
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, h.requestAs(http.MethodGet, "/admin/api/diagnostics?model="+model, "", viewerCookie, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer status=%d body=%s", rec.Code, rec.Body.String())
	}
	var viewer diagnosticsEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &viewer); err != nil {
		t.Fatal(err)
	}
	if _, ok := diagnosticByCode(viewer.Data.Diagnostics, "credentials_restricted"); !ok {
		t.Fatalf("viewer did not receive explicit credential restriction: %+v", viewer.Data.Diagnostics)
	}
	if _, ok := diagnosticByCode(viewer.Data.Diagnostics, "credentials_healthy"); ok {
		t.Fatal("viewer received credential status without credential.write")
	}
	if strings.Contains(rec.Body.String(), account.Email) || strings.Contains(rec.Body.String(), account.AccountID) {
		t.Fatalf("viewer response leaked credential identity: %s", rec.Body.String())
	}

	anonymous := httptest.NewRecorder()
	h.mux.ServeHTTP(anonymous, h.requestAs(http.MethodGet, "/admin/api/diagnostics", "", nil, ""))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
}

func TestGatewayDiagnosticsQueryValidation(t *testing.T) {
	installPool(t, nil)
	installConfig(t, previewTestConfig())
	installProviders(t)
	h := newAdminRouteTestHarness(t)
	for _, query := range []string{"?unknown=1", "?model=one&model=two", "?model=" + strings.Repeat("a", 257), "?model=bad%00value"} {
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, h.request(http.MethodGet, "/admin/api/diagnostics"+query, ""))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s status=%d body=%s", query, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, h.request(http.MethodPost, "/admin/api/diagnostics", ""))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d", rec.Code)
	}
}

func TestGatewayDiagnosticsRepeatedRunsAreReadOnly(t *testing.T) {
	model := "diag-readonly-model"
	cfg := previewTestConfig()
	cfg.Strategy = "weighted_round_robin"
	cfg.ModelChain = []string{model}
	installPool(t, nil)
	installConfig(t, cfg)
	installProviders(t,
		&CustomProvider{ID: "diag_readonly_a", Name: "Diagnostics Readonly A", BaseURL: "http://a.test/v1", Enabled: true, Free: true, ModelIDs: []string{model}, Weight: 1},
		&CustomProvider{ID: "diag_readonly_b", Name: "Diagnostics Readonly B", BaseURL: "http://b.test/v1", Enabled: true, Free: true, ModelIDs: []string{model}, Weight: 1},
	)
	h := newAdminRouteTestHarness(t)

	observationsBefore, err := providerstate.Default().SnapshotReadOnly(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	cooldownsBefore := providers.LegacyCooldowns(time.Now())
	logsBefore := len(requestlog.Snapshot())
	keysBefore, err := accounts.ClientAuthSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	offerings, err := providers.SnapshotModelOfferings()
	if err != nil {
		t.Fatal(err)
	}
	budgetBefore := providers.SnapshotBudgetExhaustion(offerings)

	status, first, _ := callGatewayDiagnostics(t, h, "?model="+model)
	if status != http.StatusOK || !first.Success {
		t.Fatalf("first status=%d code=%s", status, first.Code)
	}
	status, second, _ := callGatewayDiagnostics(t, h, "?model="+model)
	if status != http.StatusOK || !second.Success {
		t.Fatalf("second status=%d code=%s", status, second.Code)
	}
	firstCandidate, _ := diagnosticByCode(first.Data.Diagnostics, "routing_candidate_available")
	secondCandidate, _ := diagnosticByCode(second.Data.Diagnostics, "routing_candidate_available")
	if !reflect.DeepEqual(firstCandidate.Evidence, secondCandidate.Evidence) {
		t.Fatalf("repeated diagnostics changed the planned candidate: %v then %v", firstCandidate.Evidence, secondCandidate.Evidence)
	}

	observationsAfter, err := providerstate.Default().SnapshotReadOnly(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(observationsBefore, observationsAfter) {
		t.Fatalf("diagnostics changed availability observations: %+v then %+v", observationsBefore, observationsAfter)
	}
	if cooldownsAfter := providers.LegacyCooldowns(time.Now()); !reflect.DeepEqual(cooldownsBefore, cooldownsAfter) {
		t.Fatalf("diagnostics changed cooldowns: %+v then %+v", cooldownsBefore, cooldownsAfter)
	}
	if logsAfter := len(requestlog.Snapshot()); logsAfter != logsBefore {
		t.Fatalf("diagnostics changed request logs: %d then %d", logsBefore, logsAfter)
	}
	keysAfter, err := accounts.ClientAuthSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(keysBefore, keysAfter) {
		t.Fatalf("diagnostics changed client keys")
	}
	budgetAfter := providers.SnapshotBudgetExhaustion(offerings)
	if !reflect.DeepEqual(budgetBefore, budgetAfter) {
		t.Fatalf("diagnostics changed budget exhaustion snapshot")
	}
}

func TestGatewayDiagnosticsUsesConfiguredDispatchMode(t *testing.T) {
	cfg := previewTestConfig()
	cfg.DispatchMode = config.DispatchModeShadow
	installPool(t, nil)
	installConfig(t, cfg)
	installProviders(t)
	h := newAdminRouteTestHarness(t)
	status, envelope, _ := callGatewayDiagnostics(t, h, "")
	if status != http.StatusOK || !envelope.Success {
		t.Fatalf("status=%d code=%s", status, envelope.Code)
	}
	if _, ok := diagnosticByCode(envelope.Data.Diagnostics, "routing_dispatch_shadow"); !ok {
		t.Fatalf("missing shadow diagnostic: %+v", envelope.Data.Diagnostics)
	}
}
