package config

import (
	"encoding/json"
	"testing"
)

func TestModelScopeNormalization(t *testing.T) {
	cfg := DefaultProxy()
	cfg.Normalize()
	if cfg.EffectiveModelScope() != ModelScopeAll || cfg.OnlyFree {
		t.Fatalf("default scope = %q onlyFree=%v, want all", cfg.EffectiveModelScope(), cfg.OnlyFree)
	}

	// A legacy file only carries onlyFree; loading must derive the scope.
	var legacy Proxy
	if err := json.Unmarshal([]byte(`{"strategy":"round_robin","onlyFree":true}`), &legacy); err != nil {
		t.Fatal(err)
	}
	legacy.Normalize()
	if legacy.EffectiveModelScope() != ModelScopeFree || !legacy.OnlyFree {
		t.Fatalf("legacy onlyFree file = %q onlyFree=%v, want free", legacy.EffectiveModelScope(), legacy.OnlyFree)
	}

	cfg.SetModelScope(ModelScopePaid)
	if cfg.EffectiveModelScope() != ModelScopePaid || cfg.OnlyFree {
		t.Fatalf("paid scope = %q onlyFree=%v, want paid", cfg.EffectiveModelScope(), cfg.OnlyFree)
	}
	cfg.SetModelScope("bogus")
	if cfg.EffectiveModelScope() != ModelScopeAll || cfg.OnlyFree {
		t.Fatalf("invalid scope should reset to all, got %q", cfg.EffectiveModelScope())
	}
}

func TestModelScopeRenameRoundTrip(t *testing.T) {
	known, ok := NormalizeModelScope("PAID")
	if !ok || known != ModelScopePaid {
		t.Fatalf("NormalizeModelScope(PAID) = %q, %v", known, ok)
	}
	if _, ok := NormalizeModelScope("all-free"); ok {
		t.Fatal("unknown scope must be rejected")
	}
}
