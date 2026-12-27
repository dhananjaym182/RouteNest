package providers

import (
	"testing"

	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/models"
)

func TestRemoveModelPrunesOnlyFamilyPinnedEntriesWithoutRemainingFamilyOffering(t *testing.T) {
	alpha, beta := manualRemovalServiceFixture(t)
	alphaFamily := domain.ProviderFamilyID(alpha.FamilyID)
	betaFamily := domain.ProviderFamilyID(beta.FamilyID)
	if alphaFamily == "" || betaFamily == "" || alphaFamily == betaFamily {
		t.Fatalf("fixture provider families = alpha %q beta %q", alphaFamily, betaFamily)
	}
	cfg := config.Snapshot()
	cfg.Combos = append(cfg.Combos, domain.ModelCombo{ID: "family-combo", Name: "Family combo", Enabled: true, Entries: []domain.ComboEntry{
		{Model: manualRemovalLiteralID, ProviderFamilyID: alphaFamily},
		{Model: manualRemovalLiteralID, ProviderFamilyID: betaFamily},
	}})
	config.Publish(cfg)

	if removed, err := RemoveModel(domain.ModelRemovalRef{ID: manualRemovalLiteralID, Source: models.SourceProvider, ProviderID: alpha.ID}); err != nil || !removed {
		t.Fatalf("remove alpha offering = %v, %v", removed, err)
	}
	entries := config.Live().Combos[len(config.Live().Combos)-1].Entries
	if len(entries) != 1 || entries[0].ProviderFamilyID != betaFamily {
		t.Fatalf("family-pinned entries after alpha removal = %+v, want only beta family", entries)
	}

	if removed, err := RemoveModel(domain.ModelRemovalRef{ID: manualRemovalLiteralID, Source: models.SourceProvider, ProviderID: beta.ID}); err != nil || !removed {
		t.Fatalf("remove beta offering = %v, %v", removed, err)
	}
	combo := config.Live().Combos[len(config.Live().Combos)-1]
	if len(combo.Entries) != 0 || combo.Enabled {
		t.Fatalf("combo after last family offering removed = %+v, want disabled with no entries", combo)
	}
}

func TestRemoveModelKeepsFamilyPinnedEntryWhenSiblingStillOffersModel(t *testing.T) {
	alpha, beta := manualRemovalServiceFixture(t)
	familyID := domain.ProviderFamilyID(alpha.FamilyID)
	if err := JoinProviderFamily(domain.ProviderInstanceID(beta.ID), familyID); err != nil {
		t.Fatalf("join sibling family: %v", err)
	}
	cfg := config.Snapshot()
	cfg.Combos = append(cfg.Combos, domain.ModelCombo{ID: "shared-family-combo", Name: "Shared family combo", Enabled: true, Entries: []domain.ComboEntry{
		{Model: manualRemovalLiteralID, ProviderFamilyID: familyID},
	}})
	config.Publish(cfg)

	if removed, err := RemoveModel(domain.ModelRemovalRef{ID: manualRemovalLiteralID, Source: models.SourceProvider, ProviderID: alpha.ID}); err != nil || !removed {
		t.Fatalf("remove alpha offering = %v, %v", removed, err)
	}
	entries := config.Live().Combos[len(config.Live().Combos)-1].Entries
	if len(entries) != 1 || entries[0].ProviderFamilyID != familyID {
		t.Fatalf("family-pinned entry removed while sibling still offers model: %+v", entries)
	}
}
