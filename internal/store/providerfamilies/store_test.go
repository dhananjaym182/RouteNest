package providerfamilies

import (
	"os"
	"path/filepath"
	"testing"

	"routenest/internal/domain"
)

func TestLoadMissingFileReturnsEmptyVersionedState(t *testing.T) {
	state, err := Load(filepath.Join(t.TempDir(), FileName))
	if err != nil {
		t.Fatal(err)
	}
	if state.Version != domain.ProviderFamilyStateVersion || len(state.Families) != 0 || len(state.InstanceFamilies) != 0 {
		t.Fatalf("missing state = %+v", state)
	}
}

func TestSaveAndLoadRoundTripDeeplyOwnedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	want := domain.NewProviderFamilyState()
	want.Families["family_custom_a"] = domain.ProviderFamily{ID: "family_custom_a", Name: "Custom A", Prefix: "ca"}
	want.InstanceFamilies["prov_a"] = "family_custom_a"
	want.FamilyPrefixes["ca"] = "family_custom_a"
	want.DefaultProviderByModel["m"] = "family_custom_a"
	want.Migration.Items = []domain.ProviderFamilyMigrationItem{{ID: "raw:m", Status: "needs_decision"}}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	want.Families["family_custom_a"] = domain.ProviderFamily{ID: "mutated", Name: "Mutated", Prefix: "mu"}

	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("loaded state is invalid: %v", err)
	}
	if got.Families["family_custom_a"].Name != "Custom A" || got.InstanceFamilies["prov_a"] != "family_custom_a" ||
		got.DefaultProviderByModel["m"] != "family_custom_a" || got.Migration.Items[0].Status != "needs_decision" {
		t.Fatalf("loaded state = %+v", got)
	}
}

func TestLoadRejectsInvalidDocuments(t *testing.T) {
	for _, input := range []string{"null", "[]", "{\"version\":5}"} {
		t.Run(input, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatal("invalid family document was accepted")
			}
		})
	}
}

func TestSaveRejectsInvalidStateWithoutReplacingValidDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	state := domain.NewProviderFamilyState()
	state.Families["family_a"] = domain.ProviderFamily{ID: "family_a", Name: "A", Prefix: "aa"}
	if err := Save(path, state); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	invalid := state.Clone()
	invalid.DefaultProviderByModel["m"] = "family_missing"
	if err := Save(path, invalid); err == nil {
		t.Fatal("invalid state save succeeded")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("invalid save replaced the previous state")
	}
}

func TestSaveReportsFilesystemErrors(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(parent, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, FileName)
	if err := Save(path, domain.NewProviderFamilyState()); err == nil {
		t.Fatal("save succeeded below a regular file")
	}
}
