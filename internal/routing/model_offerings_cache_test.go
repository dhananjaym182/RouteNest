package routing

import (
	"testing"

	"routenest/internal/accounts"
	"routenest/internal/catalogversion"
	"routenest/internal/domain"
)

func TestModelOfferingsCacheCloneIsolationAndInvalidation(t *testing.T) {
	accounts.PoolMu.Lock()
	oldPool := accounts.Pool
	accounts.Pool = &domain.AccountPool{Models: []domain.Model{{ID: "cache-model-a", Provider: "opencode", Source: "seed", Cost: "free", Status: "active"}}}
	accounts.PoolMu.Unlock()
	t.Cleanup(func() {
		accounts.PoolMu.Lock()
		accounts.Pool = oldPool
		accounts.PoolMu.Unlock()
		catalogversion.Bump()
	})
	catalogversion.Bump()

	out, err := ModelOfferings()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, offering := range out {
		if offering.ModelID == "cache-model-a" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("fixture offering missing from %d offerings", len(out))
	}
	// Mutating a returned projection must not poison the cached copy.
	for i := range out {
		if out[i].ModelID == "cache-model-a" {
			out[i].ModelID = "mutated"
		}
	}
	again, err := ModelOfferings()
	if err != nil {
		t.Fatal(err)
	}
	if !hasOffering(again, "cache-model-a") {
		t.Fatal("cache leaked caller mutation")
	}

	// A catalog mutation with a bumped version must rebuild the cache.
	accounts.PoolMu.Lock()
	accounts.Pool.Models = []domain.Model{{ID: "cache-model-b", Provider: "opencode", Source: "seed", Cost: "free", Status: "active"}}
	accounts.PoolMu.Unlock()
	catalogversion.Bump()
	refreshed, err := ModelOfferings()
	if err != nil {
		t.Fatal(err)
	}
	if hasOffering(refreshed, "cache-model-a") || !hasOffering(refreshed, "cache-model-b") {
		t.Fatalf("cache did not invalidate: %+v", refreshed)
	}
}

func hasOffering(rows []domain.ModelOffering, modelID string) bool {
	for _, row := range rows {
		if row.ModelID == modelID {
			return true
		}
	}
	return false
}
