package routing

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"routenest/internal/config"
	"routenest/internal/domain"
)

func familyRoutingFixture() CandidatePlanInput {
	return CandidatePlanInput{
		ModelID: "shared/model",
		Scope:   config.ModelScopeAll,
		Now:     nowForFamilyRoutingTest(),
		Instances: []domain.ProviderInstance{
			{ID: "a1", FamilyID: "family_a", Name: "A one", Enabled: true},
			{ID: "a2", FamilyID: "family_a", Name: "A two", Enabled: false},
			{ID: "b1", FamilyID: "family_b", Name: "B one", Enabled: true},
		},
		Offerings: []domain.ModelOffering{
			{ProviderID: "a1", ModelID: "shared/model", UpstreamModelID: "upstream/a", ProviderEnabled: true, Status: "active"},
			{ProviderID: "a2", ModelID: "shared/model", UpstreamModelID: "upstream/a2", ProviderEnabled: false, Status: "active"},
			{ProviderID: "b1", ModelID: "shared/model", UpstreamModelID: "upstream/b", ProviderEnabled: true, Status: "active"},
		},
		CredentialRequired:    map[domain.ProviderInstanceID]bool{},
		ProviderModelPrefixes: map[string]string{"fa": "legacy-a"},
		InstanceFamilies: map[domain.ProviderInstanceID]domain.ProviderFamilyID{
			"a1": "family_a", "a2": "family_a", "b1": "family_b",
		},
		DefaultProviderByModel: map[string]domain.ProviderFamilyID{"shared/model": "family_a"},
	}
}

func nowForFamilyRoutingTest() (now time.Time) { return time.Unix(100, 0) }

func TestPlanCandidatesFamilyPinExcludesSiblingFamilies(t *testing.T) {
	input := familyRoutingFixture()
	input.Pin = CandidatePin{FamilyID: "family_a"}
	plan := PlanCandidates(input)
	if len(plan.Candidates) != 1 || plan.Candidates[0].ProviderID != "a1" || plan.Candidates[0].FamilyID != "family_a" || plan.Candidates[0].UpstreamModelID != "upstream/a" {
		t.Fatalf("family A candidates = %+v", plan)
	}
	for _, candidate := range plan.Candidates {
		if candidate.ProviderID == "b1" {
			t.Fatal("sibling family entered family-pinned candidate plan")
		}
	}
}

func TestResolveModelReferenceUsesStrictFamilyPrefixesAndDefaults(t *testing.T) {
	input := familyRoutingFixture()
	state := domain.NewProviderFamilyState()
	state.Families["family_a"] = domain.ProviderFamily{ID: "family_a", Name: "A", Prefix: "fa"}
	state.Families["family_b"] = domain.ProviderFamily{ID: "family_b", Name: "B", Prefix: "fb"}
	state.FamilyPrefixes["fa"] = "family_a"
	state.FamilyPrefixes["fb"] = "family_b"
	state.InstanceFamilies = map[domain.ProviderInstanceID]domain.ProviderFamilyID{
		"a1": "family_a", "a2": "family_a", "b1": "family_b",
	}
	state.DefaultProviderByModel["shared/model"] = "family_a"

	model, pin, err := resolveModelReference("fb/shared/model", &config.Proxy{}, input.Instances, input.Offerings, state)
	if err != nil || model != "shared/model" || pin.FamilyID != "family_b" {
		t.Fatalf("qualified family reference = %q, %+v, %v", model, pin, err)
	}
	model, pin, err = resolveModelReference("shared/model", &config.Proxy{}, input.Instances, input.Offerings, state)
	if err != nil || model != "shared/model" || pin.FamilyID != "family_a" {
		t.Fatalf("raw default reference = %q, %+v, %v", model, pin, err)
	}
	delete(state.DefaultProviderByModel, "shared/model")
	if _, _, err := resolveModelReference("shared/model", &config.Proxy{}, input.Instances, input.Offerings, state); err == nil {
		t.Fatal("raw model without configured default did not fail closed")
	}
}

func TestPlanFallbackChainDoesNotCrossFamiliesWithoutExplicitFamilyEntry(t *testing.T) {
	input := familyRoutingFixture()
	input.ProviderModelPrefixes = map[string]string{}
	input.DefaultProviderByModel = map[string]domain.ProviderFamilyID{"shared/model": "family_a"}
	plan := PlanFallbackChain(input, []string{"shared/model"})
	if len(plan.Candidates) != 1 || plan.Candidates[0].FamilyID != "family_a" {
		t.Fatalf("default-family fallback candidates = %+v", plan)
	}
}

func TestPlanFallbackChainCannotEscapeThroughLegacyInstancePin(t *testing.T) {
	input := familyRoutingFixture()
	input.ProviderModelPrefixes = map[string]string{"legacyb": "b1", "legacya": "a1"}
	plan := PlanFallbackChain(input, []string{"shared/model", "legacyb/shared/model", "legacya/shared/model"})
	if len(plan.Candidates) == 0 {
		t.Fatal("same-family candidates were removed")
	}
	for _, candidate := range plan.Candidates {
		if candidate.FamilyID != "family_a" {
			t.Fatalf("legacy instance pin escaped the selected family: %+v", candidate)
		}
	}
}

func TestFallbackCandidateAllowedKeepsAccountHealthFamilyLocal(t *testing.T) {
	origin := CandidatePin{FamilyID: "family_a"}
	if !fallbackCandidateAllowed(origin, CandidatePin{FamilyID: "family_a"}) {
		t.Fatal("same-family fallback should remain eligible")
	}
	if fallbackCandidateAllowed(origin, CandidatePin{FamilyID: "family_b"}) {
		t.Fatal("sibling family must not count as an account fallback")
	}
}

func TestModelFallbackChainDoesNotImplicitlyExpandFreeRoute(t *testing.T) {
	cfg := defaultProxyConfig()
	setProxyConfig(cfg)
	defer setProxyConfig(defaultProxyConfig())
	chain := ModelFallbackChain("ordinary-model")
	if len(chain) != 1 || chain[0] != "ordinary-model" {
		t.Fatalf("ordinary route without configured fallback = %v, want only requested model", chain)
	}
}

func TestFreeCompatibilityAliasDelegatesOnlyToManagedRouteRunner(t *testing.T) {
	called := false
	SetManagedFreeRouteRunner(func(params map[string]any, stream bool) (*http.Response, *domain.Account, error) {
		called = true
		if stream {
			t.Fatal("stream flag was changed")
		}
		params["model"] = "cl/approved-free-model"
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}, nil, nil
	})
	t.Cleanup(func() { SetManagedFreeRouteRunner(nil) })

	params := map[string]any{"model": "free"}
	response, _, err := CallClineAPI(params, false)
	if err != nil || response == nil || !called || params["model"] != "cl/approved-free-model" {
		t.Fatalf("managed compatibility route: response=%v called=%v model=%v err=%v", response, called, params["model"], err)
	}
	response.Body.Close()
}

func TestResolveModelReferenceRepairsStaleDefaultToUniqueFamily(t *testing.T) {
	state := domain.NewProviderFamilyState()
	state.Families["old"] = domain.ProviderFamily{ID: "old", Name: "Old", Prefix: "old"}
	state.Families["new"] = domain.ProviderFamily{ID: "new", Name: "New", Prefix: "new"}
	state.InstanceFamilies["p_new"] = "new"
	state.DefaultProviderByModel["shared/model"] = "old"
	offerings := []domain.ModelOffering{{ProviderID: "p_new", ModelID: "shared/model"}}

	modelID, pin, err := resolveModelReference("shared/model", &config.Proxy{}, nil, offerings, state)
	if err != nil {
		t.Fatalf("stale default should repair: %v", err)
	}
	if modelID != "shared/model" || pin.FamilyID != "new" || !pin.Defaulted {
		t.Fatalf("resolved = %q pin=%+v, want new-defaulted", modelID, pin)
	}
}
