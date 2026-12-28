package config

import (
	"reflect"
	"strings"
	"time"

	"routenest/internal/catalogversion"
	"routenest/internal/domain"
	"routenest/internal/platform"
)

var saveModelReferences = SaveProxy

func markComboPruned(combo *domain.ModelCombo) {
	combo.UpdatedAt = time.Now()
	combo.Revision++
	enabled := false
	for _, entry := range combo.Entries {
		enabled = enabled || !entry.Disabled
	}
	if !enabled {
		combo.Enabled = false
	}
}

// PruneModelReferences removes stale route configuration using a private copy.
// Global references survive when another offering still serves this logical ID.
// A same-name provider pin survives when another live provider has that name.
func PruneModelReferences(ref domain.ModelRemovalRef, removeGlobal, removeSource, removeName bool) error {
	Mu.Lock()
	defer Mu.Unlock()
	before := heldLocked()
	next := before.Clone()
	providerID := ref.ProviderID
	if ref.Source == "remote" {
		providerID = "cline"
	}
	if ref.Source == "zen" {
		providerID = "opencode"
	}
	pinMatches := func(pin string) bool {
		pin = strings.TrimSpace(pin)
		return pin != "" && removeSource && (pin == providerID || removeName && ref.Provider != "" && strings.EqualFold(pin, ref.Provider))
	}
	modelMatches := func(model, pin string) bool {
		model = strings.TrimSpace(model)
		pin = strings.TrimSpace(pin)
		matchesExact := func(id, provider string) bool {
			return id == ref.ID && (provider == "" && removeGlobal || pinMatches(provider))
		}
		if model == ref.ID {
			return matchesExact(model, pin)
		}
		upstreamID, namespaceProvider, qualified := before.SplitProviderModel(model)
		if qualified {
			pin = namespaceProvider
		}
		if upstreamID == ref.ID {
			return matchesExact(upstreamID, pin)
		}
		// Treat @ as legacy pin syntax only when the suffix identifies this
		// removal's provider. An unknown suffix remains part of the upstream ID.
		if index := strings.LastIndex(upstreamID, "@"); index > 0 {
			legacyPin := upstreamID[index+1:]
			if pinMatches(legacyPin) && (pin == "" || pinMatches(pin)) {
				return upstreamID[:index] == ref.ID
			}
		}
		return false
	}
	chain := make([]string, 0, len(next.ModelChain))
	for _, model := range next.ModelChain {
		if !modelMatches(model, "") {
			chain = append(chain, model)
		}
	}
	if len(chain) != len(next.ModelChain) {
		next.ModelChain = chain
	}
	aliases := make([]ModelAlias, 0, len(next.ModelAliases))
	for _, alias := range next.ModelAliases {
		if !modelMatches(alias.Target, alias.Provider) {
			aliases = append(aliases, alias)
		}
	}
	if len(aliases) != len(next.ModelAliases) {
		next.ModelAliases = aliases
	}
	for index := range next.Combos {
		combo := &next.Combos[index]
		entries := make([]domain.ComboEntry, 0, len(combo.Entries))
		for _, entry := range combo.Entries {
			if entry.ProviderFamilyID != "" && ref.ProviderFamilyID != "" {
				if entry.ProviderFamilyID == ref.ProviderFamilyID && ref.FamilyModelRemoved && strings.TrimSpace(entry.Model) == ref.ID {
					continue
				}
				entries = append(entries, entry)
				continue
			}
			pin := entry.Provider
			switch strings.TrimSpace(entry.Source) {
			case "cline", "remote":
				pin = "cline"
			case "zen":
				pin = "opencode"
			}
			if !modelMatches(entry.Model, pin) {
				entries = append(entries, entry)
			}
		}
		if len(entries) != len(combo.Entries) {
			combo.Entries = entries
			markComboPruned(combo)
		}
	}
	if free := next.FreeRouteCombo; free != nil {
		entries := make([]domain.ComboEntry, 0, len(free.Entries))
		for _, entry := range free.Entries {
			if entry.ProviderFamilyID != "" && ref.ProviderFamilyID != "" && entry.ProviderFamilyID == ref.ProviderFamilyID && ref.FamilyModelRemoved && strings.TrimSpace(entry.Model) == ref.ID {
				continue
			}
			entries = append(entries, entry)
		}
		if len(entries) != len(free.Entries) {
			free.Entries = entries
			markComboPruned(free)
		}
	}
	if reflect.DeepEqual(before, next) {
		return nil
	}
	if err := saveModelReferences(platform.ResolveDataPath(ProxyPath, nil), next); err != nil {
		return err
	}
	live.Store(next)
	catalogversion.Bump()
	return nil
}

// PruneProviderFamilyReferences removes combo entries explicitly pinned to a
// family that has been tombstoned. Other combo entries and family pins remain
// intact. DefaultProviderByModel cleanup is owned by the provider family state.
func PruneProviderFamilyReferences(familyID domain.ProviderFamilyID) error {
	if familyID == "" {
		return nil
	}
	Mu.Lock()
	defer Mu.Unlock()
	before := heldLocked()
	next := before.Clone()
	changed := false
	for index := range next.Combos {
		combo := &next.Combos[index]
		entries := make([]domain.ComboEntry, 0, len(combo.Entries))
		for _, entry := range combo.Entries {
			if entry.ProviderFamilyID == familyID {
				changed = true
				continue
			}
			entries = append(entries, entry)
		}
		if len(entries) != len(combo.Entries) {
			combo.Entries = entries
			markComboPruned(combo)
		}
	}
	if free := next.FreeRouteCombo; free != nil {
		entries := make([]domain.ComboEntry, 0, len(free.Entries))
		for _, entry := range free.Entries {
			if entry.ProviderFamilyID == familyID {
				changed = true
				continue
			}
			entries = append(entries, entry)
		}
		if len(entries) != len(free.Entries) {
			free.Entries = entries
			markComboPruned(free)
		}
	}
	if !changed {
		return nil
	}
	if err := saveModelReferences(platform.ResolveDataPath(ProxyPath, nil), next); err != nil {
		return err
	}
	live.Store(next)
	catalogversion.Bump()
	return nil
}

// PruneProviderInstanceReferences removes combo entries pinned to a provider
// instance after crash recovery left provider config already deleted.
func PruneProviderInstanceReferences(providerID string) error {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return nil
	}
	Mu.Lock()
	defer Mu.Unlock()
	before := heldLocked()
	next := before.Clone()
	changed := false
	prune := func(combo *domain.ModelCombo) {
		entries := make([]domain.ComboEntry, 0, len(combo.Entries))
		for _, entry := range combo.Entries {
			matched := entry.ProviderFamilyID == "" && strings.TrimSpace(entry.Source) == "provider" && strings.TrimSpace(entry.Provider) == providerID
			if !matched && entry.ProviderFamilyID == "" {
				_, namespacedProvider, qualified := next.SplitProviderModel(entry.Model)
				matched = qualified && namespacedProvider == providerID
			}
			if matched {
				changed = true
				continue
			}
			entries = append(entries, entry)
		}
		if len(entries) != len(combo.Entries) {
			combo.Entries = entries
			markComboPruned(combo)
		}
	}
	for index := range next.Combos {
		prune(&next.Combos[index])
	}
	if next.FreeRouteCombo != nil {
		prune(next.FreeRouteCombo)
	}
	if !changed {
		return nil
	}
	if err := saveModelReferences(platform.ResolveDataPath(ProxyPath, nil), next); err != nil {
		return err
	}
	live.Store(next)
	catalogversion.Bump()
	return nil
}
