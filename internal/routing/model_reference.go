package routing

import (
	"fmt"
	"log"
	"strings"

	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/models"
	"routenest/internal/providers"
)

// ResolveModelReference separates a client model reference from its upstream
// ID. Compact namespaces carry a stable provider identity; their entire tail
// is an upstream ID, including slashes and literal @ characters.
func ResolveModelReference(raw string) (string, CandidatePin, error) {
	raw = strings.TrimSpace(raw)
	cfg := modelReferenceConfig()
	instances, err := providers.SnapshotInstances()
	if err != nil {
		return "", CandidatePin{}, err
	}
	offerings, err := ModelOfferings()
	if err != nil {
		return "", CandidatePin{}, err
	}
	familyState, err := providers.SnapshotProviderFamilies()
	if err != nil {
		return "", CandidatePin{}, err
	}
	modelID, pin, err := resolveModelReference(raw, cfg, instances, offerings, familyState)
	if err == nil && pin.Repaired && pin.FamilyID != "" {
		if repairErr := providers.SetDefaultProviderFamily(strings.TrimSpace(raw), pin.FamilyID); repairErr != nil {
			log.Printf("routing: persist repaired default family %q for %q: %v", pin.FamilyID, raw, repairErr)
		}
	}
	if err != nil {
		_, name := providers.SplitPin(raw)
		matches := 0
		for _, instance := range instances {
			if name != "" && strings.EqualFold(strings.TrimSpace(instance.Name), name) {
				matches++
			}
		}
		// Legacy execution supports an explicit display-name redundancy group.
		// The snapshot planner still rejects ambiguity; compact and stable-ID
		// references never acquire display-name group semantics.
		if matches > 1 {
			return modelID, CandidatePin{ProviderName: name}, nil
		}
	}
	return modelID, pin, err
}

func resolveModelReference(raw string, cfg *config.Proxy, instances []domain.ProviderInstance, offerings []domain.ModelOffering, familyStates ...domain.ProviderFamilyState) (string, CandidatePin, error) {
	raw = strings.TrimSpace(raw)
	// "free" is a compatibility route name, not a provider model offering. Its
	// ordered concrete route is expanded by the free-route owner; resolving the
	// alias itself must not ask the bare-model default resolver for a family.
	if raw == "free" {
		return raw, CandidatePin{}, nil
	}
	var familyState domain.ProviderFamilyState
	if len(familyStates) > 0 {
		familyState = familyStates[0]
	}
	if prefix, tail, qualified := strings.Cut(raw, "/"); qualified {
		if familyID := familyState.FamilyPrefixes[prefix]; familyID != "" {
			if strings.TrimSpace(tail) == "" {
				return "", CandidatePin{}, fmt.Errorf("provider family model reference %q requires a model ID", raw)
			}
			if !familyOffersModel(familyState, familyID, tail, offerings) {
				return tail, CandidatePin{FamilyID: familyID}, fmt.Errorf("provider family %q does not offer model %q", familyID, tail)
			}
			return tail, CandidatePin{FamilyID: familyID}, nil
		}
	}
	if modelID, providerID, qualified := cfg.SplitProviderModel(raw); qualified {
		if strings.TrimSpace(modelID) == "" {
			return "", CandidatePin{}, fmt.Errorf("provider model reference %q requires a model ID", raw)
		}
		return modelID, CandidatePin{ProviderID: domain.ProviderInstanceID(providerID)}, nil
	}
	// An exact upstream ID wins over the legacy @ syntax. Compact namespaces
	// remain unambiguous even when an upstream ID ends in a provider's name.
	for _, offering := range offerings {
		if offering.ModelID == raw {
			if familyID := familyState.DefaultProviderByModel[raw]; familyID != "" {
				if !familyOffersModel(familyState, familyID, raw, offerings) {
					if replacement, ok := uniqueOfferingFamily(familyState, raw, offerings); ok {
						return raw, CandidatePin{FamilyID: replacement, Defaulted: true, Repaired: true}, nil
					}
					return raw, CandidatePin{FamilyID: familyID, Defaulted: true}, fmt.Errorf("configured default provider family %q no longer offers model %q", familyID, raw)
				}
				return raw, CandidatePin{FamilyID: familyID, Defaulted: true}, nil
			}
			if len(familyState.Families) > 0 {
				return raw, CandidatePin{}, fmt.Errorf("model %q has no configured default provider family", raw)
			}
			return raw, CandidatePin{}, nil
		}
	}
	if familyID := familyState.DefaultProviderByModel[raw]; familyID != "" {
		if !familyOffersModel(familyState, familyID, raw, offerings) {
			return raw, CandidatePin{FamilyID: familyID, Defaulted: true}, fmt.Errorf("configured default provider family %q no longer offers model %q", familyID, raw)
		}
		return raw, CandidatePin{FamilyID: familyID, Defaulted: true}, nil
	}
	if len(familyState.Families) > 0 && !strings.Contains(raw, "@") && !strings.HasPrefix(raw, "opencode/") {
		return raw, CandidatePin{}, fmt.Errorf("model %q has no configured default provider family", raw)
	}
	if modelID, legacy := strings.CutPrefix(raw, "opencode/"); legacy {
		return modelID, CandidatePin{}, nil
	}
	modelID, rawPin := providers.SplitPin(raw)
	if rawPin == "" {
		return raw, CandidatePin{}, nil
	}
	// Reserved identities stay IDs after deletion, so a new display name
	// cannot capture an old pin.
	for _, reservedID := range cfg.ProviderModelPrefixes {
		if reservedID == rawPin {
			return modelID, CandidatePin{ProviderID: domain.ProviderInstanceID(rawPin)}, nil
		}
	}
	pin, err := resolveCandidatePin(instances, rawPin)
	return modelID, pin, err
}

func familyOffersModel(state domain.ProviderFamilyState, familyID domain.ProviderFamilyID, modelID string, offerings []domain.ModelOffering) bool {
	family, ok := state.Families[familyID]
	if !ok || family.Tombstoned {
		return false
	}
	for _, offering := range offerings {
		if offering.ModelID == modelID && state.InstanceFamilies[offering.ProviderID] == familyID {
			return true
		}
	}
	return false
}

func uniqueOfferingFamily(state domain.ProviderFamilyState, modelID string, offerings []domain.ModelOffering) (domain.ProviderFamilyID, bool) {
	var found domain.ProviderFamilyID
	for _, offering := range offerings {
		if offering.ModelID != modelID {
			continue
		}
		familyID := state.InstanceFamilies[offering.ProviderID]
		family, ok := state.Families[familyID]
		if !ok || family.Tombstoned {
			continue
		}
		if found != "" && found != familyID {
			return "", false
		}
		found = familyID
	}
	return found, found != ""
}

// ResolveComboEntry converts a qualified reference into the existing raw model
// plus source/provider fields. An explicit, conflicting source is rejected.
// Already pinned raw IDs are never interpreted as legacy @ references.
func ResolveComboEntry(entry domain.ComboEntry) (domain.ComboEntry, error) {
	entry.Model = strings.TrimSpace(entry.Model)
	entry.Source = strings.TrimSpace(entry.Source)
	entry.Provider = strings.TrimSpace(entry.Provider)
	familyState, err := providers.SnapshotProviderFamilies()
	if err != nil {
		return entry, err
	}
	modelID, providerID, qualified := modelReferenceConfig().SplitProviderModel(entry.Model)
	var pin CandidatePin
	if entry.ProviderFamilyID != "" {
		if _, ok := familyState.Families[entry.ProviderFamilyID]; !ok {
			return entry, fmt.Errorf("combo entry %q refers to unknown provider family %q", entry.Model, entry.ProviderFamilyID)
		}
		if prefix, tail, ok := strings.Cut(entry.Model, "/"); ok && familyState.FamilyPrefixes[prefix] == entry.ProviderFamilyID {
			modelID = tail
		} else {
			modelID = entry.Model
		}
		pin.FamilyID = entry.ProviderFamilyID
	} else if prefix, tail, ok := strings.Cut(entry.Model, "/"); ok && familyState.FamilyPrefixes[prefix] != "" {
		if strings.TrimSpace(tail) == "" {
			return entry, fmt.Errorf("provider family model reference %q requires a model ID", entry.Model)
		}
		modelID = tail
		pin.FamilyID = familyState.FamilyPrefixes[prefix]
	} else if qualified {
		if strings.TrimSpace(modelID) == "" {
			return entry, fmt.Errorf("provider model reference %q requires a model ID", entry.Model)
		}
		pin.ProviderID = domain.ProviderInstanceID(providerID)
	} else if entry.Source == "" {
		var err error
		modelID, pin, err = ResolveModelReference(entry.Model)
		if err == nil && pin.Defaulted {
			// Legacy combo entries were written before provider-family routing
			// existed. A bare model entry is a model-level alternative, not an
			// explicit pin to the current default family: if that family stops
			// serving the model, another enabled family (or the next combo
			// entry) must still be able to serve the request. Newer entries
			// selected from the family catalog carry ProviderFamilyID
			// explicitly and stay isolated to that family.
			pin = CandidatePin{}
		} else if err != nil {
			// A bare model offered by multiple families has no default family,
			// and an obsolete default may no longer offer it. Preserve the
			// legacy auto-routing semantics for that raw model instead of
			// rejecting the whole combo entry.
			if offerings, offerErr := ModelOfferings(); offerErr == nil {
				for _, offering := range offerings {
					if offering.ModelID == entry.Model {
						modelID, pin, err = entry.Model, CandidatePin{}, nil
						break
					}
				}
			}
			if err != nil {
				return entry, err
			}
		}
	} else {
		return entry, nil
	}
	if !pin.active() {
		return entry, nil
	}
	if pin.FamilyID != "" {
		if entry.Source != "" || entry.Provider != "" {
			return entry, fmt.Errorf("combo entry %q cannot combine a provider-family pin with legacy source/provider pins", entry.Model)
		}
		entry.Model = modelID
		entry.Source = ""
		entry.Provider = ""
		entry.ProviderFamilyID = pin.FamilyID
		return entry, nil
	}
	wantedSource := "provider"
	switch pin.ProviderID {
	case "cline":
		wantedSource = "cline"
	case "opencode":
		wantedSource = "zen"
	}
	if entry.Source != "" && entry.Source != wantedSource {
		return entry, fmt.Errorf("model reference %q conflicts with source %q", entry.Model, entry.Source)
	}
	if wantedSource == "provider" && entry.Provider != "" && entry.Provider != string(pin.ProviderID) {
		instances, err := providers.SnapshotInstances()
		if err != nil {
			return entry, err
		}
		explicit, err := resolveCandidatePin(instances, entry.Provider)
		if err != nil || explicit.ProviderID != pin.ProviderID {
			return entry, fmt.Errorf("model reference %q conflicts with provider %q", entry.Model, entry.Provider)
		}
	}
	entry.Model = modelID
	entry.Source = wantedSource
	entry.Provider = ""
	if wantedSource == "provider" {
		entry.Provider = string(pin.ProviderID)
		if entry.Provider == "" {
			entry.Provider = pin.ProviderName
		}
	}
	return entry, nil
}

// ComboEntryModelReference retains a source pin when resolving policy and
// capability metadata. It is a client reference, never an upstream model ID.
func ComboEntryModelReference(entry domain.ComboEntry) string {
	if entry.ProviderFamilyID != "" {
		if state, err := providers.SnapshotProviderFamilies(); err == nil {
			if family, ok := state.Families[entry.ProviderFamilyID]; ok {
				return family.Prefix + "/" + entry.Model
			}
		}
	}
	providerID := entry.Provider
	switch entry.Source {
	case "cline":
		providerID = "cline"
	case "zen":
		providerID = "opencode"
	case "provider":
	default:
		return entry.Model
	}
	if prefix := modelReferenceConfig().ProviderModelPrefix(providerID); prefix != "" {
		return prefix + "/" + entry.Model
	}
	if providerID != "" {
		return entry.Model + "@" + providerID
	}
	return entry.Model
}

// Reference normalization can also be used by independently configured combo
// and compaction modules before the full application composition is installed.
func modelReferenceConfig() *config.Proxy {
	if ConfigProvider != nil {
		return ConfigProvider()
	}
	return config.Live()
}

// ModelForReference resolves capability metadata from the selected offering.
// It never borrows the first same-name model from another provider.
func ModelForReference(raw string) (domain.Model, bool) {
	modelID, pin, err := ResolveModelReference(raw)
	if err != nil {
		return domain.Model{}, false
	}
	if !pin.active() {
		for _, model := range ModelsProvider() {
			if model.ID == modelID {
				return model, true
			}
		}
		return domain.Model{}, false
	}
	offerings, err := ModelOfferings()
	if err != nil {
		return domain.Model{}, false
	}
	if pin.FamilyID != "" {
		instances, err := providers.SnapshotInstances()
		if err != nil {
			return domain.Model{}, false
		}
		instancesByID := map[domain.ProviderInstanceID]domain.ProviderInstance{}
		for _, instance := range instances {
			instancesByID[instance.ID] = instance
		}
		for _, offering := range offerings {
			instance := instancesByID[offering.ProviderID]
			if offering.ModelID == modelID && instance.FamilyID == pin.FamilyID && instance.Enabled && offering.ProviderEnabled && !offering.Disabled && !offering.Delisted {
				return modelFromOffering(offering), true
			}
		}
		return domain.Model{}, false
	}
	for _, offering := range offerings {
		if offering.ModelID == modelID && offering.ProviderID == pin.ProviderID {
			return modelFromOffering(offering), true
		}
	}
	return domain.Model{}, false
}

func modelFromOffering(offering domain.ModelOffering) domain.Model {
	source := models.SourceProvider
	switch offering.ProviderID {
	case "cline":
		source = models.SourceRemote
	case "opencode":
		source = models.SourceZen
	}
	cost := models.CostPass
	if offering.FreeOnlyEligible() {
		cost = models.CostFree
	} else if offering.Access == domain.AccessUnknown {
		cost = ""
	}
	return domain.Model{
		ID: offering.ModelID, Source: source, Cost: cost, Status: offering.Status,
		Disabled: offering.Disabled, Delisted: offering.Delisted, Custom: offering.Custom,
		Context: offering.Context, Output: offering.Output, MetaLocked: offering.MetaLocked,
		TierSignal: offering.TierSignal, TierDecidedAt: offering.TierDecidedAt,
		ThinkingLevels:   append([]string(nil), offering.ThinkingLevels...),
		InputModalities:  append([]string(nil), offering.InputModalities...),
		OutputModalities: append([]string(nil), offering.OutputModalities...),
	}
}
