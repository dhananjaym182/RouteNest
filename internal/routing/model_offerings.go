package routing

import (
	"slices"
	"sort"
	"sync"
	"time"

	"routenest/internal/catalogversion"
	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/modelcatalog"
	"routenest/internal/models"
	"routenest/internal/protocol/reasoning"
	"routenest/internal/providers"
	"routenest/internal/zen"
)

var (
	offeringsCacheMu      sync.Mutex
	offeringsCacheVersion uint64
	offeringsCache        []domain.ModelOffering
	offeringsCacheValid   bool
)

func cloneModelOfferings(in []domain.ModelOffering) []domain.ModelOffering {
	if in == nil {
		return nil
	}
	out := make([]domain.ModelOffering, len(in))
	for i, offering := range in {
		out[i] = offering
		out[i].ThinkingLevels = append([]string(nil), offering.ThinkingLevels...)
		out[i].InputModalities = append([]string(nil), offering.InputModalities...)
		out[i].OutputModalities = append([]string(nil), offering.OutputModalities...)
	}
	return out
}

// ModelOfferings includes the same offline built-ins as AllModels, without
// writing seed models into the persisted catalog or merging provider identities.
// The projection is cached per catalog generation and cloned on return.
func ModelOfferings() ([]domain.ModelOffering, error) {
	version := catalogversion.Current()
	offeringsCacheMu.Lock()
	if offeringsCacheValid && offeringsCacheVersion == version {
		out := cloneModelOfferings(offeringsCache)
		offeringsCacheMu.Unlock()
		return out, nil
	}
	offeringsCacheMu.Unlock()

	out, err := buildModelOfferings()
	if err != nil {
		return nil, err
	}
	offeringsCacheMu.Lock()
	offeringsCache = cloneModelOfferings(out)
	offeringsCacheVersion = version
	offeringsCacheValid = true
	offeringsCacheMu.Unlock()
	return out, nil
}

func buildModelOfferings() ([]domain.ModelOffering, error) {
	offerings, err := providers.SnapshotModelOfferings()
	if err != nil {
		return nil, err
	}
	instances, err := providers.SnapshotInstances()
	if err != nil {
		return nil, err
	}
	byProvider := make(map[domain.ProviderInstanceID]domain.ProviderInstance, len(instances))
	for _, instance := range instances {
		byProvider[instance.ID] = instance
	}
	byKey := make(map[domain.OfferingKey]domain.ModelOffering, len(offerings))
	for _, offering := range offerings {
		byKey[offering.Key()] = offering
	}
	for _, model := range ModelsProvider() {
		if model.Source == models.SourceProvider {
			continue
		}
		providerID := domain.ProviderInstanceID("cline")
		if zen.IsSource(model) {
			providerID = "opencode"
			model.Source = models.SourceZen
		} else {
			model.Source = models.SourceRemote
		}
		key := domain.OfferingKey{ProviderID: providerID, ModelID: model.ID}
		if _, exists := byKey[key]; exists {
			continue
		}
		projected := models.ProjectOfferings([]domain.Model{model}, []models.OfferingSource{{Instance: byProvider[providerID]}})
		if len(projected) > 0 {
			projected[0].ThinkingLevels = reasoning.EffectiveLevels(model.ID, model.ThinkingLevels)
			byKey[key] = projected[0]
		}
	}
	out := make([]domain.ModelOffering, 0, len(byKey))
	removed := models.OfferingRemovalReservations()
	for _, offering := range byKey {
		if !removed[offering.Key()] {
			out = append(out, offering)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ProviderID != out[j].ProviderID {
			return out[i].ProviderID < out[j].ProviderID
		}
		return out[i].ModelID < out[j].ModelID
	})
	return out, nil
}

// ProviderModelListingEntries exposes each offering under its provider's
// reserved namespace. Bare logical names remain available for automatic routing.
func ProviderModelListingEntries(scope config.ModelScope) []map[string]any {
	offerings, err := ModelOfferings()
	if err != nil {
		return nil
	}
	return providerListingEntries(scope, offerings)
}

func providerListingEntries(scope config.ModelScope, offerings []domain.ModelOffering) []map[string]any {
	instances, err := providers.SnapshotInstances()
	if err != nil {
		return nil
	}
	byID := make(map[domain.ProviderInstanceID]domain.ProviderInstance, len(instances))
	for _, instance := range instances {
		byID[instance.ID] = instance
	}
	cfg := liveConfig()
	out := make([]map[string]any, 0, len(offerings))
	for _, offering := range offerings {
		instance := byID[offering.ProviderID]
		prefix := cfg.ProviderModelPrefix(string(offering.ProviderID))
		if prefix == "" || !instance.Enabled || offering.Disabled || offering.Delisted || !offeringScopeAllows(scope, offering) {
			continue
		}
		id := prefix + "/" + offering.ModelID
		if cfg.ExcludesModel(id) || cfg.ExcludesModel(offering.ModelID) {
			continue
		}
		ownedBy := instance.Name
		source := "provider"
		switch offering.ProviderID {
		case "cline":
			ownedBy, source = "cline", "cline"
		case "opencode":
			ownedBy, source = "opencode", "zen"
		}
		entry := map[string]any{
			"id": id, "object": "model", "created": time.Now().UnixMilli(),
			"owned_by": ownedBy, "alias_of": offering.ModelID,
			"providerId": string(offering.ProviderID), "providerName": instance.Name, "source": source,
		}
		if offering.Context > 0 {
			entry["context_length"] = offering.Context
		}
		if offering.Output > 0 {
			entry["max_output_tokens"] = offering.Output
		}
		advertiseThinking(entry, offering.ThinkingLevels)
		if len(offering.InputModalities) > 0 {
			entry["input_modalities"] = append([]string(nil), offering.InputModalities...)
		}
		if len(offering.OutputModalities) > 0 {
			entry["output_modalities"] = append([]string(nil), offering.OutputModalities...)
		}
		if offering.TierSignal == modelcatalog.TierSignalDeclared {
			entry["verification"] = "declared"
		}
		out = append(out, entry)
	}
	return out
}

func advertiseThinking(entry map[string]any, levels []string) {
	if len(levels) == 0 {
		return
	}
	entry["reasoning"] = true
	entry["thinking_levels"] = slices.Clone(levels)
	entry["supported_reasoning_efforts"] = slices.Clone(levels)
	options := make([]map[string]string, 0, len(levels))
	for _, level := range levels {
		options = append(options, map[string]string{"effort": level, "description": level})
	}
	entry["supported_reasoning_levels"] = options
}

// Unpinned IDs and combos only promise modes common to all eligible routes.
// A provider-specific name always retains its own declared modes.
func commonLevels(a, b []string) []string {
	var out []string
	for _, level := range a {
		if slices.Contains(b, level) {
			out = append(out, level)
		}
	}
	return out
}

func listingLevels(scope config.ModelScope, offerings []domain.ModelOffering) map[string][]string {
	byID := map[string][]string{}
	cfg := liveConfig()
	for _, o := range offerings {
		if !o.ProviderEnabled || o.Disabled || o.Delisted || !offeringScopeAllows(scope, o) {
			continue
		}
		levels := o.ThinkingLevels
		if prefix := cfg.ProviderModelPrefix(string(o.ProviderID)); prefix != "" {
			byID[prefix+"/"+o.ModelID] = levels
		}
		if prev, ok := byID[o.ModelID]; ok {
			levels = commonLevels(prev, levels)
		}
		byID[o.ModelID] = levels
	}
	return byID
}

// offeringScopeAllows reports whether an offering belongs in the client model
// list under the given scope.
func offeringScopeAllows(scope config.ModelScope, offering domain.ModelOffering) bool {
	switch scope {
	case config.ModelScopeFree:
		return offering.FreeOnlyEligible()
	case config.ModelScopePaid:
		return !offeringKnownFree(offering)
	default:
		return true
	}
}
