package providers

import (
	"errors"
	"strings"
	"testing"

	"routenest/internal/accounts"
	"routenest/internal/connections"
	"routenest/internal/domain"
)

func TestDeclaredPreviewIsLabeledAndRequiresApproval(t *testing.T) {
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "qwen", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })
	installProviders(t, &CustomProvider{
		ID: "qwen-declared", Name: "Qwen Declared", BaseURL: "https://portal.qwen.ai/v1",
		Enabled: true, ConnectionIDs: []string{conn.ID},
	})
	oldPool := accounts.Pool
	t.Cleanup(func() { accounts.Pool = oldPool })
	accounts.PoolMu.Lock()
	accounts.Pool = &AccountPool{}
	accounts.PoolMu.Unlock()

	batch, err := PreviewImport(ImportSource{ID: "qwen-declared"})
	if err != nil {
		t.Fatal(err)
	}
	if !batch.Declared || len(batch.Items) == 0 {
		t.Fatalf("batch = %+v", batch)
	}
	for _, item := range batch.Items {
		if item.Signal != tierSignalDeclared || item.Action != "add" {
			t.Fatalf("declared item = %+v", item)
		}
	}
	if provider := Find("qwen-declared"); provider == nil || len(provider.ModelIDs) != 0 {
		t.Fatalf("preview must not write models before approval: %+v", provider)
	}
	if _, err := ApplyImport(batch.ID, []string{batch.Items[0].ModelID}); err != nil {
		t.Fatal(err)
	}
	provider := Find("qwen-declared")
	if provider == nil || len(provider.ModelIDs) != 1 || provider.ModelIDs[0] != batch.Items[0].ModelID {
		t.Fatalf("approved declared model missing: %+v", provider)
	}
	state := providerOfferingStates(*provider, nil)[batch.Items[0].ModelID]
	if state.TierSignal != tierSignalDeclared {
		t.Fatalf("declared signal was not persisted: %+v", state)
	}
}

func TestRecheckDeclaredProviderKeepsDeclaredState(t *testing.T) {
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "qwen", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })
	installProviders(t, &CustomProvider{
		ID: "qwen-recheck", Name: "Qwen Recheck", BaseURL: "https://portal.qwen.ai/v1",
		Enabled: true, ConnectionIDs: []string{conn.ID}, ModelIDs: []string{"qwen3-coder-plus"},
	})
	oldPool := accounts.Pool
	t.Cleanup(func() { accounts.Pool = oldPool })
	accounts.PoolMu.Lock()
	accounts.Pool = &AccountPool{}
	accounts.PoolMu.Unlock()

	state, err := RecheckOne("qwen-recheck")
	if err != nil {
		t.Fatal(err)
	}
	if !state.DeclaredCatalog || state.LastError != "" {
		t.Fatalf("state = %+v", state)
	}
}

// A preview for a saved provider must honor the definition and account chosen
// in the editor even when the stored URL drifted.
func TestPreviewImportUsesDefinitionOverridesForSavedProvider(t *testing.T) {
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "workbuddy", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })
	installProviders(t, &CustomProvider{
		ID: "wb-preview", Name: "WorkBuddy Preview", BaseURL: "https://mirror.example/v2", Enabled: true,
	})

	batch, err := PreviewImport(ImportSource{
		ID: "wb-preview", DefinitionID: "workbuddy", AuthType: domain.ProviderAuthTypeOAuth,
		ConnectionIDs: []string{conn.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !batch.Declared || len(batch.Items) == 0 {
		t.Fatalf("batch = %+v", batch)
	}
	if provider := Find("wb-preview"); provider == nil || len(provider.ModelIDs) != 0 {
		t.Fatalf("preview must not write models before approval: %+v", provider)
	}
}

// A preview must not send one service's token to another service's endpoint.
func TestPreviewImportRejectsMismatchedConnection(t *testing.T) {
	github := connections.UpsertConnection(&connections.Connection{
		Provider: "github", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(github.ID) })
	installProviders(t, &CustomProvider{
		ID: "wb-preview-mismatch", Name: "WorkBuddy Mismatch", BaseURL: "https://mirror.example/v2", Enabled: true,
	})

	_, err := PreviewImport(ImportSource{
		ID: "wb-preview-mismatch", DefinitionID: "workbuddy", AuthType: domain.ProviderAuthTypeOAuth,
		ConnectionIDs: []string{github.ID},
	})
	var discovery *DiscoveryError
	if !errors.As(err, &discovery) || !strings.Contains(discovery.Message, "authenticates") {
		t.Fatalf("mismatched preview error = %v", err)
	}
}

// A declared catalogue is not authoritative upstream evidence: repeated checks
// must never delist models the administrator approved.
func TestDeclaredRecheckNeverDelistsApprovedModels(t *testing.T) {
	isolateProviderRecheck(t)
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "workbuddy", AccessToken: "token", Status: "active",
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })
	installProviders(t, &CustomProvider{
		ID: "wb-declared", Name: "WorkBuddy Declared", BaseURL: "https://www.workbuddy.ai/v2",
		Enabled: true, ConnectionIDs: []string{conn.ID}, AuthType: domain.ProviderAuthTypeOAuth,
		ModelIDs: []string{"hy3", "approved-extra"},
	})
	oldPool := accounts.Pool
	t.Cleanup(func() { accounts.Pool = oldPool })
	accounts.PoolMu.Lock()
	accounts.Pool = &AccountPool{}
	accounts.PoolMu.Unlock()

	// Pre-mark an approved model delisted: a declared recheck must restore it.
	applyProviderOfferingDelisting(*Find("wb-declared"), []string{"approved-extra"}, nil)

	for i := 0; i < 3; i++ {
		state := recheckProviderModels(*Find("wb-declared"))
		if state.LastError != "" {
			t.Fatalf("recheck %d error: %s", i, state.LastError)
		}
		if state.DelistedMarked != 0 {
			t.Fatalf("recheck %d marked delistings: %+v", i, state)
		}
	}
	provider := Find("wb-declared")
	if provider == nil {
		t.Fatal("provider missing")
	}
	offerings := providerOfferingStates(*provider, nil)
	for _, id := range []string{"hy3", "approved-extra"} {
		if state, ok := offerings[id]; ok && state.Delisted != nil && *state.Delisted {
			t.Errorf("%s was delisted despite a declared catalogue", id)
		}
	}
	if len(provRecheckMiss["wb-declared"]) != 0 {
		t.Errorf("declared recheck kept miss counters: %v", provRecheckMiss["wb-declared"])
	}
}

func TestSaveNewDeclaredProviderSeedsDeclaredModels(t *testing.T) {
	isolateProviderFiles(t)
	saved, err := SaveCustomProvider(CustomProvider{
		Name: "WorkBuddy New", BaseURL: "https://www.workbuddy.ai/v2",
		DefinitionID: "workbuddy", AuthType: domain.ProviderAuthTypeOAuth, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.ModelIDs) < 10 {
		t.Fatalf("new declared provider seeded %d models, want the declared catalogue", len(saved.ModelIDs))
	}
	hasGLM := false
	for _, id := range saved.ModelIDs {
		if id == "glm-5.3" {
			hasGLM = true
		}
	}
	if !hasGLM {
		t.Fatalf("seeded models = %v, want glm-5.3", saved.ModelIDs)
	}

	saved.ModelIDs = nil
	edited, err := SaveCustomProvider(saved)
	if err != nil {
		t.Fatal(err)
	}
	if len(edited.ModelIDs) != 0 {
		t.Fatalf("editing must not re-seed models, got %v", edited.ModelIDs)
	}
}
