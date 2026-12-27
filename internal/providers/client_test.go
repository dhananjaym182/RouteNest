package providers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"routenest/internal/connections"
	"routenest/internal/domain"
	"routenest/internal/provideradapters"
	"routenest/internal/providerstate"
)

type recordingInvoker struct {
	inputs    []provideradapters.Invocation
	responses []*http.Response
	errors    []error
}

func (invoker *recordingInvoker) Invoke(_ context.Context, input provideradapters.Invocation) (*http.Response, error) {
	invoker.inputs = append(invoker.inputs, input)
	index := len(invoker.inputs) - 1
	var response *http.Response
	if index < len(invoker.responses) {
		response = invoker.responses[index]
	}
	var err error
	if index < len(invoker.errors) {
		err = invoker.errors[index]
	}
	return response, err
}

type recordingClassifier struct {
	inputs []provideradapters.FailureInput
	now    time.Time
}

func (classifier *recordingClassifier) ClassifyFailure(input provideradapters.FailureInput) []domain.AvailabilityObservation {
	classifier.inputs = append(classifier.inputs, input)
	return []domain.AvailabilityObservation{{
		Kind: domain.ObservationRateLimited, Scope: input.Scope,
		Until: classifier.now.Add(time.Minute), Source: "test", Confidence: domain.ConfidenceExplicit,
	}}
}

func publishAdapterRegistry(t *testing.T, bundles ...provideradapters.Bundle) {
	t.Helper()
	registry, err := provideradapters.NewRegistry(bundles...)
	if err != nil {
		t.Fatal(err)
	}
	if err := provideradapters.Publish(registry); err != nil {
		t.Fatal(err)
	}
}

func adapterResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCallInvokesProviderAdapterWithCompatibilityInputs(t *testing.T) {
	serverCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		serverCalls++
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	invoker := &recordingInvoker{responses: []*http.Response{adapterResponse(http.StatusOK, `{}`)}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)

	provider := &CustomProvider{
		ID: "p", Name: "Provider", BaseURL: server.URL, APIKey: "secret",
		Headers: map[string]string{"X-Custom": "value"}, TimeoutSec: 17, ProxyURL: "direct",
	}
	params := map[string]any{"model": "m", "messages": []any{}}
	response, err := Call(provider, params, true)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if serverCalls != 0 {
		t.Fatalf("legacy client made %d direct calls", serverCalls)
	}
	if len(invoker.inputs) != 1 {
		t.Fatalf("adapter invocations = %d", len(invoker.inputs))
	}
	input := invoker.inputs[0]
	if input.ProviderID != "p" || input.BaseURL != server.URL || input.APIKey != "secret" || input.Headers["X-Custom"] != "value" {
		t.Fatalf("invocation identity = %+v", input)
	}
	if input.HTTP == nil || input.HTTP.Timeout != 17*time.Second || input.ModelID != "m" || !input.Stream {
		t.Fatalf("invocation runtime = %+v", input)
	}
	if input.Params["model"] != "m" {
		t.Fatalf("params = %#v", input.Params)
	}
}

func TestCallRetriesTransient429SameProviderAndClearsCooldown(t *testing.T) {
	invoker := &recordingInvoker{responses: []*http.Response{
		adapterResponse(http.StatusTooManyRequests, `{"error":{"message":"Too many requests. Please try again later.","type":"bad_response_status_code","code":"bad_response_status_code"}}`),
		adapterResponse(http.StatusOK, `{"choices":[{"message":{"content":"ok"}}]}`),
	}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)
	providers := &CustomProvider{ID: "tokenrouter", Name: "TokenRouter", BaseURL: "https://tokenrouter.test/v1", APIKey: "secret", ModelIDs: []string{"m"}}
	installProviders(t, providers)
	SetCooldown(providers.ID, "m", time.Now().Add(time.Minute))

	resp, err := Call(providers, map[string]any{"model": "m", "messages": []any{}}, false)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(invoker.inputs) != 2 {
		t.Fatalf("invocations = %d, want same-provider retry after generic 429", len(invoker.inputs))
	}
	Mu.Lock()
	_, cooling := Cooldowns[providers.ID+":m"]
	Mu.Unlock()
	if cooling {
		t.Fatal("successful replay left the provider/model in cooldown")
	}
}

func TestCallDoesNotRetryQuota429(t *testing.T) {
	invoker := &recordingInvoker{responses: []*http.Response{
		adapterResponse(http.StatusTooManyRequests, `{"type":"error","error":{"type":"FreeUsageLimitError","message":"Free usage limit reached"}}`),
		adapterResponse(http.StatusTooManyRequests, `{"type":"error","error":{"type":"FreeUsageLimitError","message":"Free usage limit reached"}}`),
	}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)
	provider := &CustomProvider{ID: "quota-provider", Name: "Quota", BaseURL: "https://quota.test/v1", APIKey: "secret", ModelIDs: []string{"m"}}
	installProviders(t, provider)

	if _, err := Call(provider, map[string]any{"model": "m", "messages": []any{}}, false); err == nil {
		t.Fatal("quota 429 must surface as an error")
	}
	if len(invoker.inputs) != 1 {
		t.Fatalf("invocations = %d, quota 429 must not replay the same provider", len(invoker.inputs))
	}
	Mu.Lock()
	until, cooling := Cooldowns[provider.ID+":m"]
	Mu.Unlock()
	if !cooling || time.Until(until) < time.Minute {
		t.Fatalf("quota cooldown = %v/%v, want a quota window", until, cooling)
	}
}

func TestCallSelectsQoderAdapterFromProviderDefinition(t *testing.T) {
	openAI := &recordingInvoker{}
	qoder := &recordingInvoker{responses: []*http.Response{adapterResponse(http.StatusOK, `{}`)}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: openAI},
		provideradapters.Bundle{ID: "qoder", Invoker: qoder},
	)
	conn := qoderConnection(t, "uid-client-adapter")
	conn.RefreshToken = "drt-client-adapter"
	conn.ProviderSpecificData["name"] = "Qoder User"

	response, err := Call(&CustomProvider{
		ID: "q", Name: "Qoder", BaseURL: "https://api3.qoder.sh", ConnectionID: conn.ID,
	}, map[string]any{"model": "qoder/auto"}, false)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(qoder.inputs) != 1 || len(openAI.inputs) != 0 {
		t.Fatalf("qoder calls=%d openai calls=%d", len(qoder.inputs), len(openAI.inputs))
	}
	if got := qoder.inputs[0].Credential.Name; got != "Qoder User" {
		t.Fatalf("credential name = %q, want Qoder User", got)
	}
	if got := qoder.inputs[0].Credential.RefreshToken; got != "drt-client-adapter" {
		t.Fatalf("credential refresh token was not passed to the adapter")
	}
}

func TestCallClassifiesFailureIntoProviderState(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	store := providerstate.NewStore(func() time.Time { return now })
	if err := providerstate.Publish(store); err != nil {
		t.Fatal(err)
	}
	response := adapterResponse(http.StatusTooManyRequests, `{"error":"rate limit"}`)
	response.Header.Set("Retry-After", "30")
	invoker := &recordingInvoker{responses: []*http.Response{response}}
	classifier := &recordingClassifier{now: now}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker, FailureClassifier: classifier},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)

	_, err := Call(&CustomProvider{
		ID: "p", Name: "Provider", BaseURL: "https://unknown.example/v1", APIKey: "secret",
	}, map[string]any{"model": "m"}, false)
	if err == nil {
		t.Fatal("429 must surface as an error")
	}
	if len(classifier.inputs) != 1 {
		t.Fatalf("classifier calls = %d", len(classifier.inputs))
	}
	scope := domain.AvailabilityScope{ProviderID: "p", CredentialID: "api-key:p", ModelID: "m"}
	if classifier.inputs[0].Scope != scope || classifier.inputs[0].StatusCode != http.StatusTooManyRequests {
		t.Fatalf("failure input = %+v", classifier.inputs[0])
	}
	blocked := store.Blocking(scope)
	foundClassified := false
	for _, observation := range blocked {
		if observation.Kind == domain.ObservationRateLimited &&
			observation.Scope.CredentialID == "api-key:p" && observation.Confidence == domain.ConfidenceExplicit {
			foundClassified = true
		}
	}
	if !foundClassified {
		t.Fatalf("classified provider state missing: %+v", blocked)
	}
}

func TestSavedProviderProbeBypassesConfiguredBudgetAdmission(t *testing.T) {
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	installTestBudget(t, func() time.Time { return now })
	provider := &CustomProvider{
		ID: "probe_budget", Name: "Probe budget", BaseURL: "https://probe-budget.example/v1",
		APIKey: "secret", ModelIDs: []string{"m"}, Enabled: true, DailyLimit: 1,
	}
	installProviders(t, provider)
	if _, err := AdmitDispatch(context.Background(), *provider, "m", "real-dispatch", now); err != nil {
		t.Fatal(err)
	}
	if !providerBudgetExceeded(provider.ID, "m", provider.RpmLimit, provider.DailyLimit, provider.TokenLimit, provider.TokenWindow) {
		t.Fatal("fixture failed to exhaust the configured request budget")
	}

	invoker := &recordingInvoker{responses: []*http.Response{adapterResponse(http.StatusOK, `{"choices":[{"message":{"content":"ok"}}]}`)}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)
	result, err := ProbeSavedProvider(provider.ID, "m", "")
	if err != nil {
		t.Fatal(err)
	}
	if result["ok"] != true || len(invoker.inputs) != 1 {
		t.Fatalf("probe was blocked by configured budget: result=%+v invocations=%d", result, len(invoker.inputs))
	}
}

func TestSavedProviderProbeFallsBackPastUnavailableModel(t *testing.T) {
	invoker := &recordingInvoker{responses: []*http.Response{
		adapterResponse(http.StatusBadRequest, `{"error":"model [hy3] service info not found"}`),
		adapterResponse(http.StatusOK, `{"choices":[{"message":{"content":"ok"}}]}`),
	}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)
	installProviders(t, &CustomProvider{
		ID: "probe_fallback", Name: "Probe fallback", BaseURL: "https://probe-fallback.example/v1",
		APIKey: "secret", ModelIDs: []string{"hy3", "glm-5.3", "minimax-m3"}, Enabled: true,
	})

	result, err := ProbeSavedProvider("probe_fallback", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if result["ok"] != true || result["model"] != "glm-5.3" {
		t.Fatalf("fallback probe = %+v, want glm-5.3 success", result)
	}
	if len(invoker.inputs) != 2 {
		t.Fatalf("adapter invocations = %d, want 2", len(invoker.inputs))
	}
}

func TestCallAPIKeepsProviderAttribution(t *testing.T) {
	invoker := &recordingInvoker{responses: []*http.Response{adapterResponse(http.StatusOK, `{}`)}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)
	installProviders(t, &CustomProvider{
		ID: "attributed", Name: "Attributed", BaseURL: "https://unknown.example/v1",
		APIKey: "secret", ModelIDs: []string{"m"}, Enabled: true,
	})

	params := map[string]any{"model": "m", "messages": []any{}}
	response, err, attempted, name := CallAPI(params, false)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if !attempted || name != "Attributed" || params[ProviderIDParam] != "attributed" {
		t.Fatalf("attempted=%v name=%q providerID=%v", attempted, name, params[ProviderIDParam])
	}
}

func TestCallForwardsOAuthClientIdentityHeaders(t *testing.T) {
	invoker := &recordingInvoker{responses: []*http.Response{adapterResponse(http.StatusOK, `{}`)}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "kimi-coding", AccessToken: "token", Status: "active",
		ProviderSpecificData: map[string]string{"deviceId": "device-1"},
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })
	response, err := Call(&CustomProvider{
		ID: "kimi-call", Name: "Kimi", BaseURL: "https://api.kimi.com/coding/v1", ConnectionID: conn.ID,
	}, map[string]any{"model": "k3", "messages": []any{}}, true)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(invoker.inputs) != 1 {
		t.Fatalf("invocations = %d", len(invoker.inputs))
	}
	if got := invoker.inputs[0].Credential.Headers["X-Msh-Device-Id"]; got != "device-1" {
		t.Fatalf("device header = %q, headers=%v", got, invoker.inputs[0].Credential.Headers)
	}
}
