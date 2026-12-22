package providers

import (
	"testing"

	"routenest/internal/domain"
	"routenest/internal/models"
)

func TestProviderFamilyOfferingKeepsSameModelAndInstanceEvidenceSeparate(t *testing.T) {
	installProviderFamilyState(t)
	first := &CustomProvider{ID: "same_a", Name: "Same A", BaseURL: "https://a.test/v1", Enabled: true, FamilyID: "family_a", ModelIDs: []string{"shared/model"}}
	second := &CustomProvider{ID: "same_b", Name: "Same B", BaseURL: "https://b.test/v1", Enabled: false, FamilyID: "family_a", ModelIDs: []string{"shared/model"}}
	other := &CustomProvider{ID: "other", Name: "Other", BaseURL: "https://other.test/v1", Enabled: true, FamilyID: "family_b", ModelIDs: []string{"shared/model"}}
	installOfferingStateTest(t, []domain.Model{{ID: "shared/model", Source: models.SourceProvider, Status: "active"}}, first, second, other)
	state := domain.NewProviderFamilyState()
	state.Families["family_a"] = domain.ProviderFamily{ID: "family_a", Name: "Family A", Prefix: "fa"}
	state.Families["family_b"] = domain.ProviderFamily{ID: "family_b", Name: "Family B", Prefix: "fb"}
	state.InstanceFamilies["same_a"] = "family_a"
	state.InstanceFamilies["same_b"] = "family_a"
	state.InstanceFamilies["other"] = "family_b"
	familyStateMu.Lock()
	familyFamilies = state
	familyStateLoaded = true
	familyStateMu.Unlock()

	free := domain.AccessFree
	paid := domain.AccessPaidAPI
	freeCost := "free"
	passCost := "pass"
	firstUpstream := "mapped/a"
	secondUpstream := "mapped/b"
	firstContext, secondContext := 64000, 128000
	provRecheckMu.Lock()
	providerRecheckStat["same_a"] = &providerRecheckState{Offerings: map[string]domain.ModelOfferingState{
		"shared/model": {UpstreamModelID: firstUpstream, Access: free, Cost: freeCost, Context: &firstContext},
	}}
	providerRecheckStat["same_b"] = &providerRecheckState{Offerings: map[string]domain.ModelOfferingState{
		"shared/model": {UpstreamModelID: secondUpstream, Access: paid, Cost: passCost, Context: &secondContext},
	}}
	providerRecheckStat["other"] = &providerRecheckState{Offerings: map[string]domain.ModelOfferingState{
		"shared/model": {UpstreamModelID: "other/upstream", Access: paid, Cost: passCost},
	}}
	provRecheckMu.Unlock()

	got, err := SnapshotFamilyOfferings()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("family offering rows = %+v, want one row per family for a shared raw ID", got)
	}
	a := findFamilyOffering(t, got, "family_a")
	b := findFamilyOffering(t, got, "family_b")
	if a.QualifiedID != "fa/shared/model" || a.InstanceCount != 2 || a.EligibleCount != 1 || a.Availability != "partial" {
		t.Fatalf("family A summary = %+v", a)
	}
	if len(a.Instances) != 2 || a.Instances[0].ProviderID != "same_a" || a.Instances[1].ProviderID != "same_b" {
		t.Fatalf("family A child rows = %+v", a.Instances)
	}
	if a.Instances[0].UpstreamModelID != firstUpstream || a.Instances[0].Cost != freeCost || a.Instances[0].Context != firstContext ||
		a.Instances[1].UpstreamModelID != secondUpstream || a.Instances[1].Cost != passCost || a.Instances[1].Context != secondContext {
		t.Fatalf("family A instance facts were merged or lost: %+v", a.Instances)
	}
	if a.AccessSummary != "varies" || a.CostSummary != "varies" {
		t.Fatalf("family A disagreement was not summarized truthfully: %+v", a)
	}
	if b.QualifiedID != "fb/shared/model" || b.InstanceCount != 1 || b.Instances[0].ProviderID != "other" || b.Instances[0].UpstreamModelID != "other/upstream" {
		t.Fatalf("family B offering borrowed family A state: %+v", b)
	}
}

func findFamilyOffering(t *testing.T, offerings []domain.ProviderFamilyOffering, familyID domain.ProviderFamilyID) domain.ProviderFamilyOffering {
	t.Helper()
	for _, offering := range offerings {
		if offering.FamilyID == familyID {
			return offering
		}
	}
	t.Fatalf("family offering %q not found in %+v", familyID, offerings)
	return domain.ProviderFamilyOffering{}
}

// A legacy family record can carry an empty name. Pickers must then show a
// readable name (the member instance), never the raw family_<hex> ID.
func TestFamilyOfferingNameFallsBackToInstanceNameWhenFamilyNameIsEmpty(t *testing.T) {
	installProviderFamilyState(t)
	provider := &CustomProvider{ID: "legacy_a", Name: "Legacy Provider A", BaseURL: "https://legacy.test/v1", Enabled: true, FamilyID: "family_legacy", ModelIDs: []string{"shared/model"}}
	installOfferingStateTest(t, []domain.Model{{ID: "shared/model", Source: models.SourceProvider, Status: "active"}}, provider)
	state := domain.NewProviderFamilyState()
	// Empty Name reproduces the legacy record shape that produced the
	// "family_2c320aa7... (family_2c320aa7...)" picker headers.
	state.Families["family_legacy"] = domain.ProviderFamily{ID: "family_legacy", Name: "", Prefix: "lg"}
	state.InstanceFamilies["legacy_a"] = "family_legacy"
	familyStateMu.Lock()
	familyFamilies = state
	familyStateLoaded = true
	familyStateMu.Unlock()

	got, err := SnapshotFamilyOfferings()
	if err != nil {
		t.Fatal(err)
	}
	row := findFamilyOffering(t, got, "family_legacy")
	if row.FamilyName != "Legacy Provider A" {
		t.Fatalf("family name = %q, want the member instance name %q", row.FamilyName, "Legacy Provider A")
	}
}

func TestFamilyDisplayNameResolutionOrder(t *testing.T) {
	if name := familyDisplayName(domain.ProviderFamily{ID: "family_x", Name: "Named"}, "Instance"); name != "Named" {
		t.Fatalf("named family resolved to %q", name)
	}
	if name := familyDisplayName(domain.ProviderFamily{ID: "family_x"}, "Instance"); name != "Instance" {
		t.Fatalf("unnamed family resolved to %q, want the instance name", name)
	}
	if name := familyDisplayName(domain.ProviderFamily{ID: "family_x"}, ""); name != "family_x" {
		t.Fatalf("nameless family resolved to %q, want the ID as last resort", name)
	}
}
