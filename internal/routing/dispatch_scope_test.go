package routing

import (
	"strings"
	"testing"

	"routenest/internal/accounts"
	"routenest/internal/config"
)

func dispatchScopeFixture(t *testing.T, scope config.ModelScope, chain []string) {
	t.Helper()
	oldPool := accounts.Pool
	oldConfig := getProxyConfig()
	t.Cleanup(func() {
		accounts.Pool = oldPool
		setProxyConfig(oldConfig)
	})
	accounts.Pool = &AccountPool{Models: []Model{
		{ID: "vendor/free-a", Cost: "free", Status: "active", Source: "remote"},
		{ID: "vendor/paid-a", Cost: "pass", Status: "active", Source: "remote"},
		{ID: "vendor/disabled", Cost: "free", Status: "active", Source: "remote", Disabled: true},
		{ID: "gpt-6.1-sol", Provider: "opencode", Cost: "pass", Status: "active", Source: "zen"},
	}}
	cfg := config.DefaultProxy()
	cfg.SetModelScope(scope)
	cfg.ModelChain = chain
	setProxyConfig(cfg)
}

func TestDispatchTargetFallsBackOutOfScopeModel(t *testing.T) {
	dispatchScopeFixture(t, config.ModelScopeFree, []string{"vendor/paid-a", "vendor/free-a"})

	model, reason, replaced, err := DispatchTarget("vendor/paid-a")
	if err != nil {
		t.Fatalf("paid model under free scope should fall back, got error %v", err)
	}
	if !replaced || model != "vendor/free-a" {
		t.Fatalf("want fallback vendor/free-a, got model=%q replaced=%v reason=%q", model, replaced, reason)
	}
	if reason != "scope" {
		t.Fatalf("want scope reason, got %q", reason)
	}
}

func TestDispatchTargetFallsBackDisabledModel(t *testing.T) {
	dispatchScopeFixture(t, config.ModelScopeAll, []string{"vendor/disabled", "vendor/free-a"})

	model, reason, replaced, err := DispatchTarget("vendor/disabled")
	if err != nil {
		t.Fatalf("disabled model should fall back, got error %v", err)
	}
	if !replaced || model != "vendor/free-a" || reason != "disabled" {
		t.Fatalf("want disabled→vendor/free-a, got model=%q replaced=%v reason=%q", model, replaced, reason)
	}
}

func TestDispatchTargetFallsBackPaidOpenCodeModel(t *testing.T) {
	dispatchScopeFixture(t, config.ModelScopeAll, []string{"gpt-6.1-sol", "vendor/free-a"})

	model, reason, replaced, err := DispatchTarget("gpt-6.1-sol")
	if err != nil {
		t.Fatalf("paid opencode model should fall back, got error %v", err)
	}
	if !replaced || model != "vendor/free-a" || reason != "zen-paid" {
		t.Fatalf("want zen-paid→vendor/free-a, got model=%q replaced=%v reason=%q", model, replaced, reason)
	}
}

func TestDispatchTargetPaidScopeSkipsFreeModel(t *testing.T) {
	dispatchScopeFixture(t, config.ModelScopePaid, []string{"vendor/paid-a", "vendor/free-a"})

	model, reason, replaced, err := DispatchTarget("vendor/free-a")
	if err != nil {
		t.Fatalf("free model under paid scope should fall back, got error %v", err)
	}
	if !replaced || model != "vendor/paid-a" || reason != "scope" {
		t.Fatalf("want scope→vendor/paid-a, got model=%q replaced=%v reason=%q", model, replaced, reason)
	}
}

func TestDispatchTargetLeavesEligibleModelAlone(t *testing.T) {
	dispatchScopeFixture(t, config.ModelScopeFree, []string{"vendor/free-a"})

	model, _, replaced, err := DispatchTarget("vendor/free-a")
	if err != nil || replaced || model != "vendor/free-a" {
		t.Fatalf("eligible model must pass through, got model=%q replaced=%v err=%v", model, replaced, err)
	}
}

func TestDispatchTargetErrorsWhenNoFallbackExists(t *testing.T) {
	dispatchScopeFixture(t, config.ModelScopeFree, []string{"vendor/paid-a"})

	model, _, replaced, err := DispatchTarget("vendor/paid-a")
	if err == nil || replaced || model != "vendor/paid-a" {
		t.Fatalf("no eligible fallback must error, got model=%q replaced=%v err=%v", model, replaced, err)
	}
	if !strings.Contains(err.Error(), "not eligible while onlyFree") {
		t.Fatalf("error should explain the scope, got %q", err.Error())
	}
}

func TestDispatchTargetNeverRewritesPinnedReference(t *testing.T) {
	dispatchScopeFixture(t, config.ModelScopeFree, []string{"vendor/free-a"})
	cfg := getProxyConfig()
	cfg.ProviderModelPrefixes = map[string]string{"vp": "prov_test_dispatch_scope"}
	setProxyConfig(cfg)

	model, _, replaced, err := DispatchTarget("vp/vendor/paid-a")
	if err != nil || replaced || model != "vp/vendor/paid-a" {
		t.Fatalf("pinned reference must pass through, got model=%q replaced=%v err=%v", model, replaced, err)
	}
}
