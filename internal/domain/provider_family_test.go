package domain

import (
	"reflect"
	"testing"
)

func TestProviderFamilyStateValidatesIdentityAndDefaults(t *testing.T) {
	state := NewProviderFamilyState()
	state.Families["openrouter"] = ProviderFamily{
		ID: "openrouter", DefinitionID: "openrouter", Name: "OpenRouter", Prefix: "or",
	}
	state.Families["family_custom_a"] = ProviderFamily{
		ID: "family_custom_a", Name: "Custom A", Prefix: "ca",
	}
	state.InstanceFamilies["prov_a"] = "family_custom_a"
	state.DefaultProviderByModel["deepseek-v4.1-flash"] = "openrouter"
	if err := state.Validate(); err != nil {
		t.Fatalf("valid family state: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*ProviderFamilyState)
	}{
		{"invalid family ID", func(s *ProviderFamilyState) {
			s.Families["bad family"] = ProviderFamily{ID: "bad family", Name: "Bad", Prefix: "bad"}
		}},
		{"family map key mismatch", func(s *ProviderFamilyState) {
			s.Families["other"] = ProviderFamily{ID: "family_custom_a", Name: "Other", Prefix: "ot"}
		}},
		{"missing family membership", func(s *ProviderFamilyState) {
			s.InstanceFamilies["prov_missing"] = "family_missing"
		}},
		{"duplicate prefix", func(s *ProviderFamilyState) {
			s.Families["family_custom_b"] = ProviderFamily{ID: "family_custom_b", Name: "B", Prefix: "ca"}
		}},
		{"invalid prefix", func(s *ProviderFamilyState) {
			f := s.Families["family_custom_a"]
			f.Prefix = "bad/prefix"
			s.Families[f.ID] = f
		}},
		{"default without offering family", func(s *ProviderFamilyState) {
			s.DefaultProviderByModel["x"] = "family_missing"
		}},
		{"blank default model", func(s *ProviderFamilyState) {
			s.DefaultProviderByModel[" "] = "openrouter"
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := state.Clone()
			test.mutate(&candidate)
			if err := candidate.Validate(); err == nil {
				t.Fatal("invalid family state was accepted")
			}
		})
	}
}

func TestProviderFamilyStateCloneOwnsAllMaps(t *testing.T) {
	state := NewProviderFamilyState()
	state.Families["openrouter"] = ProviderFamily{ID: "openrouter", Name: "OpenRouter", Prefix: "or"}
	state.InstanceFamilies["prov_a"] = "openrouter"
	state.FamilyPrefixes["or"] = "openrouter"
	state.DefaultProviderByModel["m"] = "openrouter"
	state.Migration.Items = []ProviderFamilyMigrationItem{{ID: "raw:m", Status: "needs_decision"}}
	state.Migration.Pending = true

	clone := state.Clone()
	clone.Families["openrouter"] = ProviderFamily{ID: "changed", Name: "Changed", Prefix: "ch"}
	clone.InstanceFamilies["prov_a"] = "changed"
	clone.FamilyPrefixes["or"] = "changed"
	clone.DefaultProviderByModel["m"] = "changed"
	clone.Migration.Items[0].Status = "applied"
	clone.Migration.Pending = false

	if state.Families["openrouter"].Name != "OpenRouter" || state.InstanceFamilies["prov_a"] != "openrouter" ||
		state.FamilyPrefixes["or"] != "openrouter" || state.DefaultProviderByModel["m"] != "openrouter" ||
		state.Migration.Items[0].Status != "needs_decision" || !state.Migration.Pending {
		t.Fatalf("clone mutation changed original state: %+v", state)
	}
	if !reflect.DeepEqual(clone, clone.Clone()) {
		t.Fatal("cloning a family state changed its values")
	}
}
