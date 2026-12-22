package combos

import (
	"testing"

	"routenest/internal/config"
	"routenest/internal/domain"
)

func TestManagedFreeRouteIsVisibleAndUnconfiguredRouteIsDisabled(t *testing.T) {
	previous := Config
	t.Cleanup(func() { Config = previous })

	cfg := &config.Proxy{}
	Config = func() *config.Proxy { return cfg }

	free, ok := FindCombo("free")
	if !ok {
		t.Fatal("managed free route is missing from the combo catalog")
	}
	if free.ID != "free" || free.Enabled || len(free.Entries) != 0 {
		t.Fatalf("unconfigured free route = %+v, want visible, disabled and empty", free)
	}
	if _, ok := FindEnabledCombo("free"); ok {
		t.Fatal("unconfigured free route must not be executable")
	}

	cfg.FreeRouteCombo = &domain.ModelCombo{
		ID: "free", Name: "Managed free route", Enabled: true,
		Entries: []domain.ComboEntry{{Model: "fa/one"}, {Model: "fb/two"}},
	}
	free, ok = FindCombo("free")
	if !ok || !free.Enabled || len(free.Entries) != 2 || free.Entries[0].Model != "fa/one" || free.Entries[1].Model != "fb/two" {
		t.Fatalf("configured free route did not preserve its explicit order: %+v, found=%v", free, ok)
	}
	listed := ListCombos()
	if len(listed) != 1 || listed[0].ID != "free" {
		t.Fatalf("managed free route should appear exactly once in combo UI list: %+v", listed)
	}
}
