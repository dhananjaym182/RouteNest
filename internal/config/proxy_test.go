package config

import (
	"os"
	"path/filepath"
	"testing"

	"routenest/internal/domain"
)

func TestDefaultProxy(t *testing.T) {
	cfg := DefaultProxy()
	if cfg.Strategy != "round_robin" {
		t.Errorf("strategy = %q", cfg.Strategy)
	}
	if cfg.DispatchMode != DispatchModeShadow {
		t.Errorf("dispatchMode = %q, want shadow", cfg.DispatchMode)
	}
	if cfg.Headers["User-Agent"] != "Cline/3.0.47" {
		t.Errorf("User-Agent = %q", cfg.Headers["User-Agent"])
	}
	if cfg.OnlyFree || len(cfg.Combos) != 0 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadProxyMissingFileKeepsDefaults(t *testing.T) {
	cfg, err := LoadProxy(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Strategy != "round_robin" || cfg.DispatchMode != DispatchModeShadow || cfg.Headers["X-Title"] != "Cline" {
		t.Errorf("defaults not applied: %+v", cfg)
	}
}

func TestLoadProxyMergesPartialFileOverDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cline-config.json")
	if err := os.WriteFile(path, []byte(`{"strategy":"fill","modelChain":["a/b"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadProxy(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Strategy != "fill" {
		t.Errorf("strategy = %q, want fill", cfg.Strategy)
	}
	if len(cfg.ModelChain) != 1 || cfg.ModelChain[0] != "a/b" {
		t.Errorf("modelChain = %v", cfg.ModelChain)
	}
	if cfg.Headers["User-Agent"] != "Cline/3.0.47" {
		t.Error("headers should keep built-in defaults when the file omits them")
	}
}

func TestLoadProxyInvalidStrategyFallsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cline-config.json")
	if err := os.WriteFile(path, []byte(`{"strategy":"nonsense"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadProxy(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Strategy != "round_robin" {
		t.Errorf("strategy = %q, want round_robin", cfg.Strategy)
	}
}

func TestLoadProxyInvalidDispatchModeFallsBackToShadow(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cline-config.json")
	if err := os.WriteFile(path, []byte(`{"dispatchMode":"future"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadProxy(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DispatchMode != DispatchModeShadow {
		t.Errorf("dispatchMode = %q, want shadow", cfg.DispatchMode)
	}
}

func TestLoadProxyCorruptFileReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cline-config.json")
	if err := os.WriteFile(path, []byte("{oops"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProxy(path); err == nil {
		t.Fatal("expected decode error")
	}
}

func TestSaveProxyRoundTripIncludingCombos(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".cline-config.json")
	cfg := DefaultProxy()
	cfg.Strategy = "quality"
	cfg.DispatchMode = DispatchModeEnforce
	cfg.OnlyFree = true
	cfg.Combos = []domain.ModelCombo{{
		ID:      "combo-a",
		Name:    "Combo A",
		Enabled: true,
		Entries: []domain.ComboEntry{{Model: "m1"}, {Model: "m2", Source: "provider", Provider: "p"}},
	}}
	cfg.FreeRouteCombo = &domain.ModelCombo{
		ID: "free", Name: "Reviewed Free Route", Managed: true, Enabled: true,
		Entries: []domain.ComboEntry{{Model: "model-a", ProviderFamilyID: "family_a"}, {Model: "model-b", ProviderFamilyID: "family_b"}},
	}
	if err := SaveProxy(path, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := LoadProxy(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Strategy != "quality" || loaded.DispatchMode != DispatchModeEnforce || !loaded.OnlyFree {
		t.Errorf("settings lost: %+v", loaded)
	}
	if len(loaded.Combos) != 1 || loaded.Combos[0].ID != "combo-a" || len(loaded.Combos[0].Entries) != 2 {
		t.Errorf("combos lost: %+v", loaded.Combos)
	}
	if loaded.Combos[0].Entries[1].Provider != "p" {
		t.Errorf("entry provider lost: %+v", loaded.Combos[0].Entries[1])
	}
	if loaded.FreeRouteCombo == nil || !loaded.FreeRouteCombo.Managed || loaded.FreeRouteCombo.ID != "free" || len(loaded.FreeRouteCombo.Entries) != 2 || loaded.FreeRouteCombo.Entries[1].ProviderFamilyID != "family_b" {
		t.Errorf("managed free route lost: %+v", loaded.FreeRouteCombo)
	}
}

func TestContextSaverNormalizeUsesTokenThreshold(t *testing.T) {
	legacy := ContextSaver{MinBytes: 500000}
	legacy.Normalize()
	if legacy.MinTokens != 125000 || legacy.MinBytes != 0 {
		t.Fatalf("legacy byte gate migrated to %+v, want 125000 tokens", legacy)
	}

	explicit := ContextSaver{MinTokens: 200000}
	explicit.Normalize()
	if explicit.MinTokens != 200000 || explicit.MinBytes != 0 {
		t.Fatalf("explicit token gate = %+v", explicit)
	}

	clamped := ContextSaver{MinTokens: maxContextSaverMinTokens + 1}
	clamped.Normalize()
	if clamped.MinTokens != maxContextSaverMinTokens {
		t.Fatalf("clamped token gate = %d, want %d", clamped.MinTokens, maxContextSaverMinTokens)
	}

	empty := ContextSaver{}
	empty.Normalize()
	if empty.MinTokens != defaultContextSaverMinTokens {
		t.Fatalf("default token gate = %d, want %d", empty.MinTokens, defaultContextSaverMinTokens)
	}
}
