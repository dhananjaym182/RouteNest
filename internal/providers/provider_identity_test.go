package providers

import (
	"strings"
	"testing"

	"routenest/internal/connections"
	"routenest/internal/domain"
	"routenest/internal/providerreg"
)

func TestEffectiveAuthTypeExplicitAndLegacy(t *testing.T) {
	workbuddy := "https://www.workbuddy.ai/v2"
	for _, tc := range []struct {
		name string
		p    CustomProvider
		want string
	}{
		{"explicit oauth beats key", CustomProvider{AuthType: "oauth", APIKey: "k"}, domain.ProviderAuthTypeOAuth},
		{"explicit api key beats connections", CustomProvider{AuthType: "api_key", ConnectionIDs: []string{"c1"}}, domain.ProviderAuthTypeAPIKey},
		{"legacy connections imply oauth", CustomProvider{APIKey: "k", ConnectionID: "c1"}, domain.ProviderAuthTypeOAuth},
		{"legacy key only", CustomProvider{APIKey: "k"}, domain.ProviderAuthTypeAPIKey},
		{"login definition without credentials", CustomProvider{BaseURL: workbuddy}, domain.ProviderAuthTypeOAuth},
		{"unknown definition without credentials", CustomProvider{BaseURL: "https://example.com/v1"}, domain.ProviderAuthTypeAPIKey},
	} {
		if got := EffectiveAuthType(&tc.p); got != tc.want {
			t.Errorf("%s: EffectiveAuthType = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDefinitionForPrefersStoredIDOverDriftedURL(t *testing.T) {
	p := CustomProvider{DefinitionID: "workbuddy", BaseURL: "https://mirror.example/v2"}
	definition, ok := DefinitionFor(providerreg.Builtin(), &p)
	if !ok || definition.ID != "workbuddy" || definition.AdapterID != "codebuddy" {
		t.Fatalf("DefinitionFor = %+v ok=%v", definition, ok)
	}
	if got := Protocol(&p); got != "" {
		t.Errorf("workbuddy protocol = %q, want plain OpenAI chat", got)
	}
	qoder := CustomProvider{DefinitionID: "qoder", BaseURL: "https://mirror.example"}
	if got := Protocol(&qoder); got != "qoder" {
		t.Errorf("qoder protocol = %q, want qoder despite drifted URL", got)
	}
}

func TestApplyLegacyProviderIdentityFillsFields(t *testing.T) {
	p := &CustomProvider{BaseURL: "https://www.workbuddy.ai/v2", ConnectionID: "c1"}
	applyLegacyProviderIdentity([]*CustomProvider{p})
	if p.DefinitionID != "workbuddy" {
		t.Errorf("DefinitionID = %q, want workbuddy", p.DefinitionID)
	}
	if p.AuthType != domain.ProviderAuthTypeOAuth {
		t.Errorf("AuthType = %q, want oauth", p.AuthType)
	}
	if p.ConnectionID != "" || len(p.ConnectionIDs) != 1 || p.ConnectionIDs[0] != "c1" {
		t.Errorf("legacy singular connection was not normalized: %+v", p)
	}
}

func TestSaveCustomProviderRejectsMixedAuthModes(t *testing.T) {
	isolateProviderFiles(t)
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "workbuddy", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })

	_, err := SaveCustomProvider(CustomProvider{
		Name: "WorkBuddy Mixed", BaseURL: "https://www.workbuddy.ai/v2",
		APIKey: "key", ConnectionIDs: []string{conn.ID}, AuthType: domain.ProviderAuthTypeOAuth,
	})
	if err == nil || !strings.Contains(err.Error(), "both an API key and bound connections") {
		t.Fatalf("mixed credentials error = %v", err)
	}

	// An OAuth provider with no account stays saved but credential-ineligible;
	// this keeps a provider editable after its last account is deleted.
	unbound, err := SaveCustomProvider(CustomProvider{
		Name: "WorkBuddy Unbound", BaseURL: "https://www.workbuddy.ai/v2",
		DefinitionID: "workbuddy", AuthType: domain.ProviderAuthTypeOAuth,
	})
	if err != nil {
		t.Fatalf("unbound OAuth provider must stay savable: %v", err)
	}
	if unbound.AuthType != domain.ProviderAuthTypeOAuth || len(connections.ProviderConnIDs(&unbound)) != 0 {
		t.Fatalf("unbound provider = %+v", unbound)
	}
}

func TestSaveCustomProviderRejectsMismatchedConnection(t *testing.T) {
	isolateProviderFiles(t)
	github := connections.UpsertConnection(&connections.Connection{
		Provider: "github", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(github.ID) })

	_, err := SaveCustomProvider(CustomProvider{
		Name: "WorkBuddy Wrong Account", BaseURL: "https://www.workbuddy.ai/v2",
		DefinitionID: "workbuddy", AuthType: domain.ProviderAuthTypeOAuth,
		ConnectionIDs: []string{github.ID},
	})
	if err == nil || !strings.Contains(err.Error(), `authenticates "github"`) {
		t.Fatalf("mismatched connection error = %v", err)
	}

	// An API-key definition has no OAuth login flow: binding an account to it
	// must be rejected instead of sending that account's token to its endpoint.
	_, err = SaveCustomProvider(CustomProvider{
		Name: "OpenRouter OAuth", BaseURL: "https://openrouter.ai/api/v1",
		DefinitionID: "openrouter", AuthType: domain.ProviderAuthTypeOAuth,
		ConnectionIDs: []string{github.ID},
	})
	if err == nil || !strings.Contains(err.Error(), "has no OAuth login flow") {
		t.Fatalf("API-key definition OAuth error = %v", err)
	}
}

func TestSaveCustomProviderCanonicalisesOAuthEndpoint(t *testing.T) {
	isolateProviderFiles(t)
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "workbuddy", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })

	saved, err := SaveCustomProvider(CustomProvider{
		Name: "WorkBuddy Canonical", BaseURL: "https://mirror.example/v2",
		DefinitionID: "workbuddy", AuthType: domain.ProviderAuthTypeOAuth,
		ConnectionIDs: []string{conn.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.BaseURL != "https://www.workbuddy.ai/v2" {
		t.Errorf("OAuth baseURL = %q, want preset endpoint", saved.BaseURL)
	}
	if saved.DefinitionID != "workbuddy" || saved.AuthType != domain.ProviderAuthTypeOAuth {
		t.Errorf("saved identity = %+v", saved)
	}

	// API-key mode may point at a compatible endpoint and keeps the typed URL.
	keySaved, err := SaveCustomProvider(CustomProvider{
		Name: "WorkBuddy Key Mode", BaseURL: "https://mirror.example/v2",
		DefinitionID: "workbuddy", AuthType: domain.ProviderAuthTypeAPIKey, APIKey: "key",
	})
	if err != nil {
		t.Fatal(err)
	}
	if keySaved.BaseURL != "https://mirror.example/v2" {
		t.Errorf("API-key baseURL = %q, must keep the typed endpoint", keySaved.BaseURL)
	}
}
