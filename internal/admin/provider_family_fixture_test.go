package admin_test

import (
	"testing"

	"routenest/internal/domain"
	"routenest/internal/providers"
)

func TestAdminProviderFixtureInitializesUnambiguousFamilyDefault(t *testing.T) {
	model := "fixture-family-model"
	installPool(t, []Model{{ID: model, Status: "active"}})
	installConfig(t, previewTestConfig())
	installProviders(t, &CustomProvider{ID: "fixture_family_provider", Name: "Fixture Family", BaseURL: "http://fixture-family.test/v1", ModelIDs: []string{model}, Enabled: true})
	state, err := providers.SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	provider := providers.Find("fixture_family_provider")
	offerings, offerErr := providers.SnapshotFamilyOfferings()
	if provider == nil || state.DefaultProviderByModel[model] != provider.FamilyID {
		t.Fatalf("family fixture default missing: provider=%+v state=%+v offerings=%+v offerErr=%v", provider, state, offerings, offerErr)
	}
	if state.DefaultProviderByModel[model] == domain.ProviderFamilyID("") {
		t.Fatal("family default is empty")
	}
}
