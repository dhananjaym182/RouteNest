package combos

import (
	"errors"
	"testing"

	"routenest/internal/domain"
	"routenest/internal/zen"
)

func TestUpsertComboRevisionConflict(t *testing.T) {
	resetTestState := func() {
		ConfigMu.Lock()
		defer ConfigMu.Unlock()
		if Config() != nil {
			Config().Combos = nil
		}
	}
	resetTestState()
	t.Cleanup(resetTestState)

	combo := domain.ModelCombo{
		ID: "revision-test", Name: "Revision Test", Enabled: true,
		Entries: []domain.ComboEntry{{Model: zen.SeedModels[0].ID, Source: "zen"}},
	}
	saved, err := UpsertCombo(combo)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 1 {
		t.Fatalf("revision = %d, want 1", saved.Revision)
	}
	next := saved
	next.Name = "Second write"
	updated, err := UpsertCombo(next)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 {
		t.Fatalf("revision = %d, want 2", updated.Revision)
	}
	stale := saved
	stale.Name = "Stale write"
	if _, err := UpsertCombo(stale); err == nil || !errors.Is(err, ErrComboRevisionConflict) {
		t.Fatalf("stale save error = %v, want revision conflict", err)
	}
}
