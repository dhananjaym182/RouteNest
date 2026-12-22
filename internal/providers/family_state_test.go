package providers

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"routenest/internal/accounts"
	"routenest/internal/domain"
	"routenest/internal/provideradapters"
	providerfamilystore "routenest/internal/store/providerfamilies"
)

func TestCallFamilyAPITriesOnlySelectedFamilyAndUsesEachInstanceModelMap(t *testing.T) {
	invoker := &recordingInvoker{responses: []*http.Response{
		adapterResponse(http.StatusServiceUnavailable, `{"error":"first instance down"}`),
		adapterResponse(http.StatusOK, `{"id":"ok"}`),
	}}
	publishAdapterRegistry(t,
		provideradapters.Bundle{ID: "openaicompat", Invoker: invoker},
		provideradapters.Bundle{ID: "qoder", Invoker: &recordingInvoker{}},
	)
	installProviders(t,
		&CustomProvider{ID: "family_first", Name: "First", BaseURL: "https://first.test/v1", Enabled: true, FamilyID: "family_shared", ModelIDs: []string{"raw-model"}, ModelMap: map[string]string{"raw-model": "vendor/first"}},
		&CustomProvider{ID: "family_second", Name: "Second", BaseURL: "https://second.test/v1", Enabled: true, FamilyID: "family_shared", ModelIDs: []string{"raw-model"}, ModelMap: map[string]string{"raw-model": "vendor/second"}},
		&CustomProvider{ID: "family_sibling", Name: "Sibling", BaseURL: "https://sibling.test/v1", Enabled: true, FamilyID: "family_other", ModelIDs: []string{"raw-model"}},
	)
	params := map[string]any{"model": "raw-model", "messages": []any{}}
	resp, err, attempted, name := CallFamilyAPI(params, false, "family_shared")
	if err != nil || !attempted || resp == nil || name != "Second" || params[ProviderIDParam] != "family_second" {
		t.Fatalf("family call result response=%v err=%v attempted=%v name=%q params=%v", resp, err, attempted, name, params)
	}
	if len(invoker.inputs) != 2 || invoker.inputs[0].ModelID != "vendor/first" || invoker.inputs[1].ModelID != "vendor/second" {
		t.Fatalf("family upstream model mapping = %+v", invoker.inputs)
	}
}

func installProviderFamilyState(t *testing.T) {
	t.Helper()
	accounts.PoolMu.Lock()
	oldPool := accounts.Pool
	accounts.Pool = &domain.AccountPool{}
	accounts.PoolMu.Unlock()
	t.Cleanup(func() {
		accounts.PoolMu.Lock()
		accounts.Pool = oldPool
		accounts.PoolMu.Unlock()
	})
	path := t.TempDir() + "/" + ".routenest-provider-families.json"
	familyStateMu.Lock()
	oldPath, oldLoaded, oldState := familyStatePath, familyStateLoaded, familyFamilies
	familyStatePath = path
	familyStateLoaded = false
	familyFamilies = domain.NewProviderFamilyState()
	familyStateMu.Unlock()
	t.Cleanup(func() {
		familyStateMu.Lock()
		familyStatePath, familyStateLoaded, familyFamilies = oldPath, oldLoaded, oldState
		familyStateMu.Unlock()
	})
}

func TestEnsureProviderFamiliesKeepsBuiltinsAndCustomFamiliesSeparate(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "prov_a", Name: "Same Name", BaseURL: "https://same.test/v1", Enabled: true},
		&CustomProvider{ID: "prov_b", Name: "Same Name", BaseURL: "https://same.test/v1", Enabled: true},
	)

	if err := EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if state.InstanceFamilies["cline"] != "cline" || state.InstanceFamilies["opencode"] != "opencode" {
		t.Fatalf("built-in family memberships = %v", state.InstanceFamilies)
	}
	if state.Families["cline"].Prefix != "cl" || state.Families["opencode"].Prefix != "op" {
		t.Fatalf("built-in family prefixes = %+v %+v", state.Families["cline"], state.Families["opencode"])
	}
	if state.InstanceFamilies["prov_a"] == "" || state.InstanceFamilies["prov_b"] == "" ||
		state.InstanceFamilies["prov_a"] == state.InstanceFamilies["prov_b"] {
		t.Fatalf("same-name custom providers were implicitly grouped: %v", state.InstanceFamilies)
	}
	first := state.Clone()
	if err := EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	second, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	for id, familyID := range first.InstanceFamilies {
		if second.InstanceFamilies[id] != familyID {
			t.Fatalf("membership changed on repeat ensure for %q: %q => %q", id, familyID, second.InstanceFamilies[id])
		}
	}
}

func TestEnsureProviderFamiliesSeedsBareDefaultOnlyForSingleFamilyOffering(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "single", Name: "Single", BaseURL: "https://single.test/v1", Enabled: true, ModelIDs: []string{"single-model"}},
		&CustomProvider{ID: "a", Name: "A", BaseURL: "https://a.test/v1", Enabled: true, ModelIDs: []string{"shared-model"}},
		&CustomProvider{ID: "b", Name: "B", BaseURL: "https://b.test/v1", Enabled: true, ModelIDs: []string{"shared-model"}},
	)
	if err := EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if got := state.DefaultProviderByModel["single-model"]; got != state.InstanceFamilies["single"] {
		t.Fatalf("single-family default = %q, want %q; defaults=%v", got, state.InstanceFamilies["single"], state.DefaultProviderByModel)
	}
	if got := state.DefaultProviderByModel["shared-model"]; got != "" {
		t.Fatalf("ambiguous model got implicit default %q", got)
	}
}

func TestSaveCustomProviderCreatesIndependentFamiliesAndAllowsExplicitJoin(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t)
	provider, err := SaveCustomProvider(CustomProvider{
		Name: "Same Name", BaseURL: "https://same.test/v1", APIKey: "secret", Enabled: true, ModelIDs: []string{"m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := SaveCustomProvider(CustomProvider{
		Name: "Same Name", BaseURL: "https://same.test/v1", APIKey: "secret", Enabled: true, ModelIDs: []string{"m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	joined, err := SaveCustomProvider(CustomProvider{
		Name: "Joined", BaseURL: "https://other.test/v1", APIKey: "secret", Enabled: true,
		ModelIDs: []string{"m"}, FamilyID: provider.FamilyID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if provider.FamilyID == "" || peer.FamilyID == "" || provider.FamilyID == peer.FamilyID {
		t.Fatalf("new custom integrations did not get independent family IDs: %q %q", provider.FamilyID, peer.FamilyID)
	}
	if joined.FamilyID != provider.FamilyID {
		t.Fatalf("explicit family join = %q, want %q", joined.FamilyID, provider.FamilyID)
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if state.InstanceFamilies[domain.ProviderInstanceID(provider.ID)] != provider.FamilyID || state.InstanceFamilies[domain.ProviderInstanceID(peer.ID)] != peer.FamilyID || state.InstanceFamilies[domain.ProviderInstanceID(joined.ID)] != provider.FamilyID {
		t.Fatalf("saved family memberships = %v", state.InstanceFamilies)
	}
}

func TestProviderFamilyIdentityAndPrefixAreImmutableAndDeletionTombstones(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t)
	provider, err := SaveCustomProvider(CustomProvider{
		Name: "Before", BaseURL: "https://before.test/v1", APIKey: "secret", Enabled: true, ModelIDs: []string{"m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	family := state.Families[provider.FamilyID]

	provider.Name = "After"
	provider.BaseURL = "https://after.test/v1"
	provider, err = SaveCustomProvider(provider)
	if err != nil {
		t.Fatal(err)
	}
	if provider.FamilyID != family.ID {
		t.Fatalf("rename changed family ID: %q => %q", family.ID, provider.FamilyID)
	}
	if err := DeleteCustomProvider(provider.ID); err != nil {
		t.Fatal(err)
	}
	state, err = SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Families[family.ID]; !got.Tombstoned || got.Prefix != family.Prefix {
		t.Fatalf("deleted family did not retain its tombstoned prefix: %+v", got)
	}
}

func TestSaveCustomProviderRejectsFamilyReassignment(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t)
	one, err := SaveCustomProvider(CustomProvider{
		Name: "One", BaseURL: "https://one.test/v1", APIKey: "secret", Enabled: true, ModelIDs: []string{"m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	two, err := SaveCustomProvider(CustomProvider{
		Name: "Two", BaseURL: "https://two.test/v1", APIKey: "secret", Enabled: true, ModelIDs: []string{"m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	one.FamilyID = two.FamilyID
	if _, err := SaveCustomProvider(one); err == nil {
		t.Fatal("provider family reassignment was accepted")
	}
}

func TestProviderFamilySaveJournalRecoversAfterProviderSaveBeforeFinalization(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t)
	if err := EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}

	oldFamilySave := saveProviderFamilyState
	familySaveCalls := 0
	saveProviderFamilyState = func(path string, state domain.ProviderFamilyState) error {
		familySaveCalls++
		if familySaveCalls == 2 {
			return errors.New("injected finalize failure")
		}
		return providerfamilystore.Save(path, state)
	}
	t.Cleanup(func() { saveProviderFamilyState = oldFamilySave })

	provider, err := SaveCustomProvider(CustomProvider{
		Name: "Recoverable", BaseURL: "https://recoverable.test/v1", APIKey: "must-not-enter-family-journal", Enabled: true, ModelIDs: []string{"m"},
	})
	if err == nil {
		t.Fatal("expected injected family-state finalize error")
	}
	if familySaveCalls != 2 {
		t.Fatalf("family save calls = %d, want journal write and failed finalize", familySaveCalls)
	}
	if provider.ID != "" {
		t.Fatalf("failed save returned provider %+v", provider)
	}
	var saved CustomProvider
	for _, candidate := range List() {
		if candidate.Name == "Recoverable" {
			saved = candidate
			break
		}
	}
	if saved.ID == "" {
		t.Fatal("provider save did not reach the durable provider store before family finalization")
	}

	familyStateMu.Lock()
	familyStateLoaded = false
	familyStateMu.Unlock()
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if state.PendingOperation == nil {
		t.Fatal("journal was not durable after finalize failure")
	}
	if strings.Contains(state.PendingOperation.Payload, "must-not-enter-family-journal") {
		t.Fatal("family journal contains provider credential material")
	}
	if err := EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	state, err = SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	current := Find(saved.ID)
	if current == nil || state.PendingOperation != nil || state.InstanceFamilies[domain.ProviderInstanceID(saved.ID)] != current.FamilyID {
		t.Fatalf("journal did not recover complete provider family membership: %+v", state)
	}
}
