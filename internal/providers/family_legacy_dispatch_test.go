package providers

import (
	"testing"
	"time"

	"routenest/internal/domain"
)

func TestLegacyFamilyDispatchUsesAuthoritativeMembership(t *testing.T) {
	legacy := &CustomProvider{ID: "legacy-workbuddy", Name: "WorkBuddy", BaseURL: "https://legacy.test/v1", Enabled: true, DefinitionID: "workbuddy", ModelIDs: []string{"deepseek-v4.1-flash"}}
	installProviders(t, legacy)
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	familyID := state.InstanceFamilies[domain.ProviderInstanceID(legacy.ID)]
	if familyID == "" {
		t.Fatal("migration did not establish membership")
	}
	// A pre-family record restored/reloaded by a compatibility owner can lack
	// the additive familyId field while the family store still owns membership.
	Mu.Lock()
	CustomProviders[0].FamilyID = ""
	Mu.Unlock()
	instances, err := SnapshotInstances()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, instance := range instances {
		if string(instance.ID) == legacy.ID && instance.FamilyID == familyID {
			found = true
		}
	}
	if !found {
		t.Fatal("projection must still recognize authoritative family membership")
	}
	if got := ResolveForFamily("deepseek-v4.1-flash", familyID); len(got) != 1 || got[0].ID != legacy.ID {
		t.Fatalf("legacy provider is visible in family catalog but dispatch has no enabled route: %+v", got)
	}
	SetCooldown(legacy.ID, "deepseek-v4.1-flash", time.Now().Add(time.Hour))
	if got := ResolveForFamily("deepseek-v4.1-flash", familyID); len(got) != 0 {
		t.Fatal("membership repair bypassed production cooldown")
	}
	if got := ResolveForFamilyProbe("deepseek-v4.1-flash", familyID); len(got) != 1 {
		t.Fatal("independent family probe lost legacy membership")
	}
}
