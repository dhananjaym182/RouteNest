package diagnostics_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"routenest/internal/diagnostics"
	"routenest/internal/domain"
	"routenest/internal/routing"
)

func healthyInput() diagnostics.Input {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	return diagnostics.Input{
		Now: now,
		Runtime: domain.RuntimeStateHealth{
			Backend: "local_file", Ready: true, SingleNodeReady: true,
			MultiReplicaSupported: false, Enforcement: "durable",
		},
		ClientAuthCount: 1,
		Instances: []domain.ProviderInstance{
			{ID: "p", Name: "Provider P", Enabled: true},
		},
		Offerings: []domain.ModelOffering{
			{ProviderID: "p", ModelID: "m", ProviderEnabled: true, Status: "active", Access: domain.AccessFree},
		},
		CredentialsIncluded: true,
		Credentials: []domain.ProviderCredential{
			{ID: "api-key:p", ProviderIDs: []domain.ProviderInstanceID{"p"}, Kind: domain.CredentialAPIKey, Status: "active", SecretConfigured: true},
		},
		BudgetAvailable: true,
		RequestLogs: []domain.RequestLog{
			{ID: "req-1", StartedAt: now.Add(-time.Minute), Model: "m", Completed: true, SemanticOutcome: domain.SemanticSuccess},
		},
		Routing: diagnostics.RoutingPolicy{Strategy: "round_robin", DispatchMode: "enforce"},
	}
}

func codes(result diagnostics.Result) map[string]diagnostics.Diagnostic {
	out := map[string]diagnostics.Diagnostic{}
	for _, diagnostic := range result.Diagnostics {
		out[diagnostic.Code] = diagnostic
	}
	return out
}

func TestHealthyConfiguredGateway(t *testing.T) {
	result := diagnostics.Analyze(healthyInput())
	if result.OverallSeverity != diagnostics.SeverityHealthy {
		t.Fatalf("overall = %q, want healthy; diagnostics = %+v", result.OverallSeverity, result.Diagnostics)
	}
	if result.Counts.Critical != 0 || result.Counts.Warning != 0 || result.Counts.Unknown != 0 {
		t.Fatalf("unexpected issue counts: %+v", result.Counts)
	}
	byCode := codes(result)
	for _, code := range []string{"gateway_runtime_ready", "client_auth_configured", "providers_ready", "offerings_ready", "credentials_healthy", "request_logs_recent_success"} {
		if _, ok := byCode[code]; !ok {
			t.Errorf("missing healthy diagnostic %s", code)
		}
	}
	if result.Coverage.Providers != "ready" || result.Coverage.RequestLogs != "sampled" {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
	if !contains(result.Limitations, "read_only") || !contains(result.Limitations, "routing_model_not_selected") {
		t.Fatalf("limitations = %v", result.Limitations)
	}
}

func TestMissingProviderAndModel(t *testing.T) {
	input := healthyInput()
	input.Instances = nil
	input.Offerings = nil
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	if byCode["providers_none_configured"].Severity != diagnostics.SeverityCritical ||
		byCode["offerings_none_configured"].Severity != diagnostics.SeverityCritical {
		t.Fatalf("missing provider/model diagnostics = %+v", result.Diagnostics)
	}

	input = healthyInput()
	input.Offerings = nil
	result = diagnostics.Analyze(input)
	if byCode := codes(result); byCode["offerings_none_configured"].Severity != diagnostics.SeverityCritical {
		t.Fatalf("missing model diagnostic = %+v", result.Diagnostics)
	}
}

func TestFreeOnlyExclusionAndNoCandidate(t *testing.T) {
	input := healthyInput()
	input.Model = "m"
	input.Routing.OnlyFree = true
	input.Preview = &routing.PreviewResult{
		RequestedModel: "m", ClientModel: "m", ResolvedModel: "m",
		Policy:     routing.PreviewPolicy{Mode: "single", OnlyFree: true},
		Candidates: []routing.PreviewCandidate{},
		Excluded: []routing.PreviewExclusion{
			{ProviderID: "p", ModelID: "m", Reason: string(routing.ExclusionNotFreeEligible)},
		},
	}
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	if byCode["routing_no_eligible_candidate"].Severity != diagnostics.SeverityCritical {
		t.Fatalf("no-candidate diagnostic = %+v", result.Diagnostics)
	}
	if byCode["routing_route_free_only_exclusion"].Severity != diagnostics.SeverityWarning ||
		byCode["routing_route_free_only_exclusion"].Evidence["reasons"] != string(routing.ExclusionNotFreeEligible) {
		t.Fatalf("free-only diagnostic = %+v", byCode["routing_route_free_only_exclusion"])
	}
	if byCode["routing_only_free_enabled"].Severity != diagnostics.SeverityInformation {
		t.Fatalf("free-only policy diagnostic = %+v", byCode["routing_only_free_enabled"])
	}
}

func TestCooldownBudgetAndStaleState(t *testing.T) {
	input := healthyInput()
	input.Runtime.Stale = true
	input.Observations = []domain.AvailabilityObservation{
		{Kind: domain.ObservationRateLimited, Scope: domain.AvailabilityScope{ProviderID: "p"}, Until: input.Now.Add(time.Hour), Source: "test", Confidence: domain.ConfidenceExplicit},
		{Kind: domain.ObservationRateLimited, Scope: domain.AvailabilityScope{ProviderID: "p", ModelID: "m"}, Until: input.Now.Add(time.Hour), Source: "test", Confidence: domain.ConfidenceExplicit},
	}
	input.BudgetExhausted = []domain.OfferingKey{{ProviderID: "p", ModelID: "m"}}
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	if byCode["gateway_runtime_stale"].EvidenceState != diagnostics.EvidenceStale {
		t.Fatalf("runtime evidence = %+v", byCode["gateway_runtime_stale"])
	}
	for _, code := range []string{"routing_provider_cooldown", "routing_model_cooldown", "routing_budget_exhausted"} {
		if byCode[code].Severity != diagnostics.SeverityWarning {
			t.Errorf("%s = %+v", code, byCode[code])
		}
	}
	if byCode["routing_provider_cooldown"].EvidenceState != diagnostics.EvidenceStale {
		t.Fatalf("cooldown evidence state = %+v", byCode["routing_provider_cooldown"])
	}
}

func TestClientAuthenticationStates(t *testing.T) {
	input := healthyInput()
	input.ClientAuthErr = errors.New("storage unavailable")
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	if byCode["client_auth_storage_unavailable"].Severity != diagnostics.SeverityCritical ||
		result.Coverage.ClientAuthentication != "unavailable" {
		t.Fatalf("storage failure = %+v coverage=%+v", result.Diagnostics, result.Coverage)
	}

	input = healthyInput()
	input.ClientAuthCount = 0
	result = diagnostics.Analyze(input)
	byCode = codes(result)
	if byCode["client_auth_open"].Severity != diagnostics.SeverityWarning ||
		result.Coverage.ClientAuthentication != "open" {
		t.Fatalf("open auth = %+v coverage=%+v", result.Diagnostics, result.Coverage)
	}
	if strings.Contains(mustJSON(t, result), "one time") {
		t.Fatal("diagnostics leaked an authentication secret")
	}
}

func TestCredentialPermissionAndRedaction(t *testing.T) {
	input := healthyInput()
	input.CredentialsIncluded = false
	input.Credentials = nil
	result := diagnostics.Analyze(input)
	if codes(result)["credentials_restricted"].EvidenceState != diagnostics.EvidenceUnknown {
		t.Fatalf("restricted credential diagnostic = %+v", result.Diagnostics)
	}

	input = healthyInput()
	input.Credentials = []domain.ProviderCredential{{
		ID: "api-key:secret-credential-id", ProviderIDs: []domain.ProviderInstanceID{"p"},
		Kind: domain.CredentialAPIKey, Subject: "secret@example.com", Status: "expired",
		SecretConfigured: false, ExpiresAt: input.Now.Add(-time.Hour), Refreshable: false,
	}}
	result = diagnostics.Analyze(input)
	byCode := codes(result)
	if byCode["credentials_missing_secret"].Severity != diagnostics.SeverityWarning ||
		byCode["credentials_expired"].Severity != diagnostics.SeverityWarning {
		t.Fatalf("credential issues = %+v", result.Diagnostics)
	}
	payload := mustJSON(t, result)
	for _, secret := range []string{"secret-credential-id", "secret@example.com"} {
		if strings.Contains(payload, secret) {
			t.Fatalf("diagnostics leaked credential identity %q: %s", secret, payload)
		}
	}
}

func TestUnavailableSourcesAreExplicit(t *testing.T) {
	input := healthyInput()
	input.InstancesErr = errors.New("provider storage")
	input.OfferingsErr = errors.New("offering storage")
	input.ObservationsErr = errors.New("availability storage")
	input.CredentialsErr = errors.New("credential storage")
	input.PreviewErrCode = routing.PreviewStateUnavailable
	input.Model = "m"
	input.RequestLogsErr = errors.New("log storage")
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	for _, code := range []string{"providers_data_unavailable", "offerings_data_unavailable", "routing_availability_unavailable", "credentials_data_unavailable", "routing_preview_state_unavailable", "request_logs_unavailable"} {
		if _, ok := byCode[code]; !ok {
			t.Errorf("missing unavailable diagnostic %s", code)
		}
	}
	if result.Coverage.Providers != "unavailable" || result.Coverage.RoutingPreview != "unavailable" {
		t.Fatalf("coverage = %+v", result.Coverage)
	}
	if strings.Contains(mustJSON(t, result), "provider storage") {
		t.Fatal("raw source error leaked into diagnostics")
	}
}

func TestRequestLogsDoNotExposeRawFailureText(t *testing.T) {
	input := healthyInput()
	input.RequestLogs = []domain.RequestLog{{
		ID: "req-secret", StartedAt: input.Now.Add(-time.Minute), Model: "m",
		Completed: false, SemanticOutcome: domain.SemanticRetryable,
		Error:    "upstream body token=super-secret",
		Attempts: []domain.AttemptLog{{Status: 429, Reason: "raw provider error"}},
	}}
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	if byCode["request_logs_recent_failure"].Severity != diagnostics.SeverityWarning {
		t.Fatalf("recent failure = %+v", result.Diagnostics)
	}
	payload := mustJSON(t, result)
	for _, secret := range []string{"super-secret", "raw provider error"} {
		if strings.Contains(payload, secret) {
			t.Fatalf("request log secret leaked: %s", payload)
		}
	}
}

func TestBoundedDiagnosticsAndEvidenceExamples(t *testing.T) {
	input := healthyInput()
	for i := 0; i < 20; i++ {
		input.BudgetExhausted = append(input.BudgetExhausted, domain.OfferingKey{
			ProviderID: domain.ProviderInstanceID("provider-" + string(rune('a'+i))),
			ModelID:    "m",
		})
	}
	result := diagnostics.Analyze(input)
	budget := codes(result)["routing_budget_exhausted"]
	if budget.Evidence["providers"] == "" || !strings.Contains(budget.Evidence["providers"], "+15") {
		t.Fatalf("evidence examples are not bounded: %+v", budget.Evidence)
	}
	if len(result.Diagnostics) > 60 {
		t.Fatalf("diagnostics are not bounded: %d", len(result.Diagnostics))
	}
}

func TestCandidateAvailableMatchesPlannerFacts(t *testing.T) {
	input := healthyInput()
	input.Model = "m"
	input.Preview = &routing.PreviewResult{
		RequestedModel: "m", ClientModel: "m", ResolvedModel: "m",
		Policy: routing.PreviewPolicy{Mode: "fallback_chain", DispatchMode: "enforce"},
		Candidates: []routing.PreviewCandidate{{
			ProviderID: "p", ProviderName: "Provider P", ModelID: "m", Access: string(domain.AccessFree),
		}},
		Evidence: routing.PreviewEvidence{},
	}
	result := diagnostics.Analyze(input)
	available := codes(result)["routing_candidate_available"]
	if available.Severity != diagnostics.SeverityHealthy ||
		available.Evidence["selectedProvider"] != "p" || available.Evidence["selectedModel"] != "m" {
		t.Fatalf("candidate evidence = %+v", available)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestProviderReliabilityDiagnostics(t *testing.T) {
	input := healthyInput()
	input.ProviderPerformance = []diagnostics.ProviderPerformance{
		{ProviderID: "p", TotalSamples: 4, SuccessSamples: 1, LatencySamples: 1, P95LatencyMS: 100, LastSampleAt: input.Now.Add(-time.Minute)},
	}
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	failure := byCode["providers_reliability_failure_rate"]
	if failure.Severity != diagnostics.SeverityWarning || failure.EvidenceState != diagnostics.EvidenceObserved {
		t.Fatalf("failure-rate diagnostic = %+v", failure)
	}
	if failure.Evidence["providers"] != "p" {
		t.Fatalf("failure-rate evidence = %+v", failure.Evidence)
	}

	input = healthyInput()
	input.Instances = append(input.Instances, domain.ProviderInstance{ID: "q", Name: "Provider Q", Enabled: true})
	input.ProviderPerformance = []diagnostics.ProviderPerformance{
		{ProviderID: "p", TotalSamples: 4, SuccessSamples: 4, LastSampleAt: input.Now.Add(-time.Minute)},
	}
	result = diagnostics.Analyze(input)
	byCode = codes(result)
	if byCode["providers_reliability_samples_insufficient"].Severity != diagnostics.SeverityInformation {
		t.Fatalf("insufficient samples = %+v", result.Diagnostics)
	}
	if byCode["providers_reliability_samples_insufficient"].Evidence["providers"] != "q" {
		t.Fatalf("insufficient evidence = %+v", byCode["providers_reliability_samples_insufficient"].Evidence)
	}

	input = healthyInput()
	input.ProviderPerformance = []diagnostics.ProviderPerformance{
		{ProviderID: "p", TotalSamples: 0, LastSampleAt: input.Now.Add(-2 * time.Hour)},
	}
	result = diagnostics.Analyze(input)
	byCode = codes(result)
	stale := byCode["providers_performance_stale"]
	if stale.Severity != diagnostics.SeverityInformation || stale.EvidenceState != diagnostics.EvidenceStale || stale.Evidence["providers"] != "p" {
		t.Fatalf("stale performance = %+v", stale)
	}
}

func TestProviderLatencyComparisonIsRelativeAndInformational(t *testing.T) {
	input := healthyInput()
	input.Instances = append(input.Instances,
		domain.ProviderInstance{ID: "q", Name: "Provider Q", Enabled: true},
		domain.ProviderInstance{ID: "r", Name: "Provider R", Enabled: true},
	)
	input.ProviderPerformance = []diagnostics.ProviderPerformance{
		{ProviderID: "p", TotalSamples: 6, SuccessSamples: 6, LatencySamples: 6, P95LatencyMS: 100, LastSampleAt: input.Now.Add(-time.Minute)},
		{ProviderID: "q", TotalSamples: 6, SuccessSamples: 6, LatencySamples: 6, P95LatencyMS: 100, LastSampleAt: input.Now.Add(-time.Minute)},
		{ProviderID: "r", TotalSamples: 6, SuccessSamples: 6, LatencySamples: 6, P95LatencyMS: 500, LastSampleAt: input.Now.Add(-time.Minute)},
	}
	result := diagnostics.Analyze(input)
	byCode := codes(result)
	latency := byCode["providers_latency_high"]
	if latency.Severity != diagnostics.SeverityInformation || latency.Evidence["providers"] != "r" {
		t.Fatalf("latency comparison = %+v", latency)
	}
	if latency.Evidence["comparison"] == "" || latency.Evidence["medianP95Ms"] != "100" || latency.Evidence["thresholdP95Ms"] != "200" {
		t.Fatalf("latency comparison evidence = %+v", latency.Evidence)
	}

	input.ProviderPerformance = input.ProviderPerformance[:2]
	result = diagnostics.Analyze(input)
	if _, ok := codes(result)["providers_latency_high"]; ok {
		t.Fatalf("two comparable providers should not produce a latency comparison: %+v", result.Diagnostics)
	}
}

func TestCapabilityEvidenceDiagnosticsRemainExplicit(t *testing.T) {
	input := healthyInput()
	input.Offerings = []domain.ModelOffering{
		{ProviderID: "p", ModelID: "m", ProviderEnabled: true, Status: "active", Access: domain.AccessFree},
	}
	result := diagnostics.Analyze(input)
	unverified := codes(result)["offerings_capability_evidence_unverified"]
	if unverified.Severity != diagnostics.SeverityInformation || unverified.Evidence["unknown"] != "1" {
		t.Fatalf("unknown capability evidence = %+v", unverified)
	}

	input.Offerings = []domain.ModelOffering{
		{ProviderID: "p", ModelID: "m", ProviderEnabled: true, Status: "active", Access: domain.AccessFreeTier, AllowanceVerified: true, TierSignal: "allowlist"},
	}
	result = diagnostics.Analyze(input)
	byCode := codes(result)
	if _, ok := byCode["offerings_capability_evidence_unverified"]; ok {
		t.Fatalf("verified-only offerings should not report unverified capability evidence: %+v", result.Diagnostics)
	}
}
