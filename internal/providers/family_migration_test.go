package providers

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"routenest/internal/config"
	"routenest/internal/domain"
	providerfamilystore "routenest/internal/store/providerfamilies"
)

func TestPreviewProviderFamilyMigrationIsReadOnlyAndLeavesAmbiguousRawDefaultsUnresolved(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "legacy_a", Name: "Same", BaseURL: "https://a.test/v1", Enabled: true, ModelIDs: []string{"shared/model", "only/a"}},
		&CustomProvider{ID: "legacy_b", Name: "Same", BaseURL: "https://b.test/v1", Enabled: true, ModelIDs: []string{"shared/model"}},
	)
	old := config.Snapshot()
	beforeState, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	beforeProviders := List()
	first, err := PreviewProviderFamilyMigration()
	if err != nil {
		t.Fatal(err)
	}
	second, err := PreviewProviderFamilyMigration()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("migration preview is nondeterministic:\nfirst=%+v\nsecond=%+v", first, second)
	}
	if !first.DryRun || len(first.ProposedFamilies) != 4 || len(first.UnresolvedDefaults) != 1 {
		t.Fatalf("unexpected migration preview: %+v", first)
	}
	afterState, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeState, afterState) || !reflect.DeepEqual(beforeProviders, List()) || !reflect.DeepEqual(old, config.Live()) {
		t.Fatal("dry-run migration changed a durable or live store")
	}
}

func TestApplyProviderFamilyMigrationRequiresChoicesAndIsIdempotent(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "legacy_a", Name: "Same", BaseURL: "https://a.test/v1", Enabled: true, ModelIDs: []string{"shared/model", "only/a"}},
		&CustomProvider{ID: "legacy_b", Name: "Same", BaseURL: "https://b.test/v1", Enabled: true, ModelIDs: []string{"shared/model"}},
	)
	preview, err := PreviewProviderFamilyMigration()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderFamilyMigration(ProviderFamilyMigrationChoices{}); err == nil {
		t.Fatal("ambiguous raw model default applied without an explicit choice")
	}
	choices := ProviderFamilyMigrationChoices{RawModelDefaults: map[string]domain.ProviderFamilyID{
		"shared/model": preview.ProposedMembership["legacy_a"],
	}, DisableFreeRoute: true}
	first, err := ApplyProviderFamilyMigration(choices)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ApplyProviderFamilyMigration(choices)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) || first.Status != "complete" {
		t.Fatalf("migration apply was not stable/idempotent: first=%+v second=%+v", first, second)
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if state.DefaultProviderByModel["shared/model"] != choices.RawModelDefaults["shared/model"] {
		t.Fatalf("default family not saved: %v", state.DefaultProviderByModel)
	}
	if got := Find("legacy_a").FamilyID; got != choices.RawModelDefaults["shared/model"] {
		t.Fatalf("selected provider family = %q, want %q", got, choices.RawModelDefaults["shared/model"])
	}
}

func TestPreviewProviderFamilyMigrationInfersOnlyUniqueRawDefault(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "one", Name: "One", BaseURL: "https://one.test/v1", Enabled: true, ModelIDs: []string{"unique"}},
		&CustomProvider{ID: "two", Name: "Two", BaseURL: "https://two.test/v1", Enabled: true, ModelIDs: []string{"ambiguous"}},
		&CustomProvider{ID: "three", Name: "Three", BaseURL: "https://three.test/v1", Enabled: true, ModelIDs: []string{"ambiguous"}},
	)
	state := domain.NewProviderFamilyState()
	state.Families["remembered"] = domain.ProviderFamily{ID: "remembered", Name: "Remembered", Prefix: "rm"}
	state.FamilyPrefixes["rm"] = "remembered"
	state.InstanceFamilies["two"] = "remembered"
	state.DefaultProviderByModel["ambiguous"] = "remembered"
	familyStateMu.Lock()
	familyFamilies, familyStateLoaded = state, true
	familyStateMu.Unlock()

	preview, err := PreviewProviderFamilyMigration()
	if err != nil {
		t.Fatal(err)
	}
	if preview.ProposedDefaults["unique"] != preview.ProposedMembership["one"] {
		t.Fatalf("unique raw model default = %v, preview=%+v", preview.ProposedDefaults, preview)
	}
	if preview.ProposedDefaults["ambiguous"] != "remembered" {
		t.Fatalf("persisted default preference was not retained: %v", preview.ProposedDefaults)
	}
	if len(preview.UnresolvedDefaults) != 0 {
		t.Fatalf("uniquely resolved defaults remain unresolved: %+v", preview.UnresolvedDefaults)
	}
}

func TestApplyProviderFamilyMigrationJoinsOnlyWhenExplicitlySelected(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "legacy_a", Name: "Same", BaseURL: "https://a.test/v1", Enabled: true, ModelIDs: []string{"shared"}},
		&CustomProvider{ID: "legacy_b", Name: "Same", BaseURL: "https://b.test/v1", Enabled: true, ModelIDs: []string{"shared"}},
	)
	preview, err := PreviewProviderFamilyMigration()
	if err != nil {
		t.Fatal(err)
	}
	if preview.ProposedMembership["legacy_a"] == preview.ProposedMembership["legacy_b"] {
		t.Fatalf("same-name custom integrations merged without a choice: %v", preview.ProposedMembership)
	}

	result, err := ApplyProviderFamilyMigration(ProviderFamilyMigrationChoices{
		FamilyJoins: map[domain.ProviderInstanceID]domain.ProviderFamilyID{
			"legacy_b": preview.ProposedMembership["legacy_a"],
		},
		DisableFreeRoute: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ProposedMembership["legacy_a"] != result.ProposedMembership["legacy_b"] {
		t.Fatalf("explicit family join was not applied: %v", result.ProposedMembership)
	}
	if Find("legacy_a").FamilyID != Find("legacy_b").FamilyID {
		t.Fatalf("provider records did not retain explicit join: a=%q b=%q", Find("legacy_a").FamilyID, Find("legacy_b").FamilyID)
	}
}

func TestProviderFamilyMigrationJournalRecoversAfterProviderCommitBeforeFinalize(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "legacy_a", Name: "A", BaseURL: "https://a.test/v1", Enabled: true, ModelIDs: []string{"shared"}},
		&CustomProvider{ID: "legacy_b", Name: "B", BaseURL: "https://b.test/v1", Enabled: true, ModelIDs: []string{"shared"}},
	)
	preview, err := PreviewProviderFamilyMigration()
	if err != nil {
		t.Fatal(err)
	}
	oldSave := saveProviderFamilyState
	saves := 0
	saveProviderFamilyState = func(path string, state domain.ProviderFamilyState) error {
		saves++
		if saves == 2 {
			return errors.New("injected migration finalize failure")
		}
		return providerfamilystore.Save(path, state)
	}
	t.Cleanup(func() { saveProviderFamilyState = oldSave })

	_, err = ApplyProviderFamilyMigration(ProviderFamilyMigrationChoices{RawModelDefaults: map[string]domain.ProviderFamilyID{
		"shared": preview.ProposedMembership["legacy_a"],
	}, DisableFreeRoute: true})
	if err == nil || saves != 2 {
		t.Fatalf("apply error/saves = %v/%d, want injected finalize failure after journal", err, saves)
	}
	if Find("legacy_a").FamilyID != preview.ProposedMembership["legacy_a"] {
		t.Fatal("provider membership was not durably committed before the injected finalize failure")
	}
	if err := EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	if state.PendingOperation != nil || state.Migration.Status != "complete" || state.DefaultProviderByModel["shared"] != preview.ProposedMembership["legacy_a"] {
		t.Fatalf("migration journal did not converge after restart repair: %+v", state)
	}
	if Find("legacy_b").FamilyID == "" {
		t.Fatalf("second provider membership was not recovered: %+v", Find("legacy_b"))
	}
}

func TestProviderFamilyMigrationRetainsReviewedRoutesAcrossRestartAndRetry(t *testing.T) {
	installProviderFamilyState(t)
	installProviders(t,
		&CustomProvider{ID: "review_a", Name: "Same", BaseURL: "https://a.test/v1", Enabled: true, ModelIDs: []string{"shared"}, AccessPolicy: domain.AccessPolicyAllFree},
		&CustomProvider{ID: "review_b", Name: "Same", BaseURL: "https://b.test/v1", Enabled: true, ModelIDs: []string{"shared"}, AccessPolicy: domain.AccessPolicyAllFree},
	)
	oldConfig := config.Snapshot()
	t.Cleanup(func() {
		config.Mu.Lock()
		*config.Held() = *oldConfig.Clone()
		config.Mu.Unlock()
	})
	cfg := config.DefaultProxy()
	cfg.ProviderModelPrefixes = map[string]string{"legacy_review": "review_a"}
	cfg.ModelAliases = []config.ModelAlias{{Alias: "keep-exact", Target: "legacy_review/shared", Force: true}}
	cfg.Combos = []domain.ModelCombo{{ID: "reviewed", Name: "Reviewed", Enabled: true, Entries: []domain.ComboEntry{
		{Model: "shared"}, {Model: "shared", Source: "provider", Provider: "review_a"},
	}}}
	if err := config.PublishChecked(cfg); err != nil {
		t.Fatal(err)
	}
	preview, err := PreviewProviderFamilyMigration()
	if err != nil {
		t.Fatal(err)
	}
	familyA, familyB := preview.ProposedMembership["review_a"], preview.ProposedMembership["review_b"]
	if familyA == familyB {
		t.Fatal("same-name endpoints merged without review")
	}
	choices := ProviderFamilyMigrationChoices{
		RawModelDefaults:   map[string]domain.ProviderFamilyID{"shared": familyA},
		ComboEntryFamilies: map[string]domain.ProviderFamilyID{"reviewed:0": familyB},
		FreeRouteEntries: []domain.ComboEntry{
			{Model: "shared", ProviderFamilyID: familyB}, {Model: "shared", ProviderFamilyID: familyA},
		},
	}
	if _, err := ApplyProviderFamilyMigration(choices); err != nil {
		t.Fatal(err)
	}
	beforeState, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	beforeConfig := config.Snapshot()
	// Drop the owner caches and load only durable data, as on a fresh start.
	Mu.Lock()
	CustomProviders, Loaded = nil, false
	Mu.Unlock()
	familyStateMu.Lock()
	familyStateLoaded = false
	familyStateMu.Unlock()
	Load()
	if err := config.PublishChecked(config.LoadLiveFromDisk()); err != nil {
		t.Fatal(err)
	}
	if err := EnsureProviderFamilies(); err != nil {
		t.Fatal(err)
	}
	afterState, err := SnapshotProviderFamilies()
	if err != nil {
		t.Fatal(err)
	}
	beforeJSON, _ := json.Marshal(beforeState)
	afterJSON, _ := json.Marshal(afterState)
	if string(beforeJSON) != string(afterJSON) {
		t.Fatalf("restart changed family identity state:\nbefore=%s\nafter=%s", beforeJSON, afterJSON)
	}
	if !reflect.DeepEqual(beforeConfig.Combos, config.Live().Combos) || !reflect.DeepEqual(beforeConfig.FreeRouteCombo, config.Live().FreeRouteCombo) {
		t.Fatal("restart changed reviewed combo or free-route order")
	}
	if !reflect.DeepEqual(config.Live().ModelAliases, cfg.ModelAliases) || config.Live().ProviderModelPrefixes["legacy_review"] != "review_a" {
		t.Fatal("migration changed an exact legacy alias or instance namespace")
	}
	entries := config.Live().Combos[0].Entries
	if entries[0].ProviderFamilyID != familyB || entries[1].Source != "provider" || entries[1].Provider != "review_a" {
		t.Fatalf("reviewed family and exact instance pins were not retained: %+v", entries)
	}
	if !reflect.DeepEqual(config.Live().FreeRouteCombo.Entries, choices.FreeRouteEntries) {
		t.Fatal("managed free route lost its explicit reviewed order")
	}
	if _, err := ApplyProviderFamilyMigration(choices); err != nil {
		t.Fatalf("retrying the same reviewed migration must be idempotent: %v", err)
	}
}
