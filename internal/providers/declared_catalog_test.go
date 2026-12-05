package providers

import (
	"testing"

	"routenest/internal/accounts"
	"routenest/internal/connections"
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
