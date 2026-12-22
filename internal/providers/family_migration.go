package providers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"routenest/internal/config"
	"routenest/internal/domain"
)

// ProviderFamilyMigrationPreview is a redacted deterministic dry-run report.
// It contains provider identities and counts, never credentials or headers.
type ProviderFamilyMigrationPreview struct {
	DryRun                 bool                               `json:"dryRun"`
	Status                 string                             `json:"status"`
	ProposedFamilies       []domain.ProviderFamily            `json:"proposedFamilies"`
	ProposedMembership     map[string]domain.ProviderFamilyID `json:"proposedMembership"`
	ProposedDefaults       map[string]domain.ProviderFamilyID `json:"proposedDefaults"`
	UnresolvedDefaults     []ProviderFamilyMigrationDecision  `json:"unresolvedDefaults"`
	UnresolvedComboEntries []ProviderFamilyMigrationDecision  `json:"unresolvedComboEntries,omitempty"`
	ComboEntryFamilies     map[string]domain.ProviderFamilyID `json:"comboEntryFamilies"`
	LegacyInstancePrefixes map[string]string                  `json:"legacyInstancePrefixes"`
	PreservedAliases       []config.ModelAlias                `json:"preservedAliases"`
	PreservedModelChain    []string                           `json:"preservedModelChain"`
	PreservedCombos        []domain.ModelCombo                `json:"preservedCombos"`
	PreservedFreeRoute     *domain.ModelCombo                 `json:"preservedFreeRoute,omitempty"`
	FreeRouteNeedsReview   bool                               `json:"freeRouteNeedsReview"`
	FreeRouteCandidates    []domain.ProviderFamilyOffering    `json:"freeRouteCandidates,omitempty"`
	Warnings               []string                           `json:"warnings,omitempty"`
	ReportID               string                             `json:"reportId"`
}

// ProviderFamilyMigrationDecision describes one operator decision needed to
// safely migrate an ambiguous raw model ID.
type ProviderFamilyMigrationDecision struct {
	ModelID    string                          `json:"modelId"`
	Candidates []domain.ProviderFamilyOffering `json:"candidates"`
	Reason     string                          `json:"reason"`
}

// ProviderFamilyMigrationChoices contains explicit operator choices. It is
// deliberately limited to raw-model defaults at this migration stage.
type ProviderFamilyMigrationChoices struct {
	FamilyJoins        map[domain.ProviderInstanceID]domain.ProviderFamilyID `json:"familyJoins,omitempty"`
	RawModelDefaults   map[string]domain.ProviderFamilyID                    `json:"rawModelDefaults"`
	ComboEntryFamilies map[string]domain.ProviderFamilyID                    `json:"comboEntryFamilies,omitempty"`
	FreeRouteEntries   []domain.ComboEntry                                   `json:"freeRouteEntries,omitempty"`
	DisableFreeRoute   bool                                                  `json:"disableFreeRoute,omitempty"`
}

type providerFamilyMigrationJournalPayload struct {
	Families    []domain.ProviderFamily                               `json:"families"`
	Memberships map[domain.ProviderInstanceID]domain.ProviderFamilyID `json:"memberships"`
	Defaults    map[string]domain.ProviderFamilyID                    `json:"defaults"`
	Combos      []domain.ModelCombo                                   `json:"combos,omitempty"`
	FreeRoute   *domain.ModelCombo                                    `json:"freeRoute,omitempty"`
}

func providerFamilyMigrationReportID(providers []CustomProvider, state domain.ProviderFamilyState) string {
	parts := make([]string, 0, len(providers)+len(state.Families))
	for _, provider := range providers {
		parts = append(parts, provider.ID+":"+strings.Join(provider.ModelIDs, ","))
	}
	sort.Strings(parts)
	digest := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return "pfm_" + hex.EncodeToString(digest[:8])
}

// PreviewProviderFamilyMigration computes proposed membership and bare-model
// defaults without writing provider, config, family, or model state.
func PreviewProviderFamilyMigration() (ProviderFamilyMigrationPreview, error) {
	providers := List()
	state, err := SnapshotProviderFamilies()
	if err != nil {
		return ProviderFamilyMigrationPreview{}, err
	}
	next := state.Clone()
	now := time.Now()
	if err := ensureBuiltInFamilies(&next, now); err != nil {
		return ProviderFamilyMigrationPreview{}, err
	}
	preview := ProviderFamilyMigrationPreview{
		DryRun: true, Status: "needs_decision", ProposedMembership: map[string]domain.ProviderFamilyID{},
		ProposedDefaults: map[string]domain.ProviderFamilyID{}, LegacyInstancePrefixes: map[string]string{},
		ComboEntryFamilies:  map[string]domain.ProviderFamilyID{},
		PreservedAliases:    append([]config.ModelAlias(nil), config.Live().ModelAliases...),
		PreservedModelChain: append([]string(nil), config.Live().ModelChain...),
	}
	for _, provider := range providers {
		id, err := familyForMigration(&next, provider, now)
		if err != nil {
			return ProviderFamilyMigrationPreview{}, err
		}
		preview.ProposedMembership[provider.ID] = id
		next.InstanceFamilies[domain.ProviderInstanceID(provider.ID)] = id
	}
	for id, family := range next.Families {
		if _, existed := state.Families[id]; !existed {
			family.CreatedAt = time.Time{}
			family.UpdatedAt = time.Time{}
			next.Families[id] = family
		}
	}
	for instanceID, familyID := range next.InstanceFamilies {
		preview.ProposedMembership[string(instanceID)] = familyID
	}

	prefixes := config.Live().ProviderModelPrefixes
	for prefix, instanceID := range prefixes {
		preview.LegacyInstancePrefixes[prefix] = instanceID
	}
	preview.PreservedCombos = currentMigrationCombos()
	if cfg := config.Live(); cfg.FreeRouteCombo != nil {
		free := *cfg.FreeRouteCombo
		free.Entries = append([]domain.ComboEntry(nil), cfg.FreeRouteCombo.Entries...)
		preview.PreservedFreeRoute = &free
	} else {
		preview.FreeRouteNeedsReview = true
	}

	familyOfferings, err := familyOfferingsForMembership(next)
	if err != nil {
		return ProviderFamilyMigrationPreview{}, err
	}
	modelFamilies := map[string]map[domain.ProviderFamilyID]bool{}
	offeringsByModel := map[string][]domain.ProviderFamilyOffering{}
	for _, offering := range familyOfferings {
		if modelFamilies[offering.ModelID] == nil {
			modelFamilies[offering.ModelID] = map[domain.ProviderFamilyID]bool{}
		}
		modelFamilies[offering.ModelID][offering.FamilyID] = true
		offeringsByModel[offering.ModelID] = append(offeringsByModel[offering.ModelID], offering)
	}
	modelIDs := make([]string, 0, len(modelFamilies))
	for modelID := range modelFamilies {
		modelIDs = append(modelIDs, modelID)
	}
	sort.Strings(modelIDs)
	for _, modelID := range modelIDs {
		families := make([]domain.ProviderFamilyID, 0, len(modelFamilies[modelID]))
		for familyID := range modelFamilies[modelID] {
			families = append(families, familyID)
		}
		sort.Slice(families, func(i, j int) bool { return families[i] < families[j] })
		if saved := state.DefaultProviderByModel[modelID]; saved != "" && modelFamilies[modelID][saved] {
			preview.ProposedDefaults[modelID] = saved
			continue
		}
		if len(families) == 1 {
			preview.ProposedDefaults[modelID] = families[0]
			continue
		}
		candidates := append([]domain.ProviderFamilyOffering(nil), offeringsByModel[modelID]...)
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].FamilyID < candidates[j].FamilyID })
		preview.UnresolvedDefaults = append(preview.UnresolvedDefaults, ProviderFamilyMigrationDecision{
			ModelID: modelID, Candidates: candidates, Reason: "multiple provider families offer this raw model ID",
		})
	}
	preview.UnresolvedComboEntries = unresolvedComboEntries(preview.PreservedCombos, offeringsByModel)
	preview.FreeRouteCandidates = migrationFreeRouteCandidates(familyOfferings)
	for _, combo := range preview.PreservedCombos {
		for index, entry := range combo.Entries {
			if entry.Disabled || entry.ProviderFamilyID != "" || entry.Source != "" || entry.Provider != "" {
				continue
			}
			families := uniqueOfferingFamilies(offeringsByModel[entry.Model])
			if len(families) == 1 {
				preview.ComboEntryFamilies[comboEntryDecisionID(combo.ID, index)] = families[0]
			}
		}
	}
	preview.ProposedFamilies = next.SortedFamilies()
	preview.ReportID = providerFamilyMigrationReportID(providers, state)
	if len(preview.UnresolvedDefaults) == 0 && len(preview.UnresolvedComboEntries) == 0 && !preview.FreeRouteNeedsReview {
		preview.Status = "ready"
	}
	return preview, nil
}

func migrationFreeRouteCandidates(offerings []domain.ProviderFamilyOffering) []domain.ProviderFamilyOffering {
	out := make([]domain.ProviderFamilyOffering, 0, len(offerings))
	for _, offering := range offerings {
		freeEligible := false
		for _, instance := range offering.Instances {
			if instance.ProviderEnabled && !instance.Disabled && !instance.Delisted && (instance.Status == "" || instance.Status == "active") && instance.FreeOnlyEligible() {
				freeEligible = true
				break
			}
		}
		if freeEligible {
			out = append(out, offering)
		}
	}
	return out
}

func currentMigrationCombos() []domain.ModelCombo {
	combos := config.Live().Combos
	out := make([]domain.ModelCombo, len(combos))
	for index, combo := range combos {
		out[index] = combo
		out[index].Entries = append([]domain.ComboEntry(nil), combo.Entries...)
	}
	return out
}

func migrationFamilyID(provider CustomProvider) domain.ProviderFamilyID {
	if provider.DefinitionID != "" {
		if definition, ok := providerregBuiltin().Get(provider.DefinitionID); ok {
			return domain.ProviderFamilyID(definition.ID)
		}
	}
	digest := sha256.Sum256([]byte(provider.ID))
	return domain.ProviderFamilyID("family_legacy_" + hex.EncodeToString(digest[:10]))
}

func familyForMigration(state *domain.ProviderFamilyState, provider CustomProvider, now time.Time) (domain.ProviderFamilyID, error) {
	instanceID := domain.ProviderInstanceID(provider.ID)
	if id := state.InstanceFamilies[instanceID]; id != "" {
		return id, nil
	}
	id := provider.FamilyID
	if id == "" {
		id = migrationFamilyID(provider)
	}
	if family, ok := state.Families[id]; ok {
		if family.Tombstoned {
			return "", fmt.Errorf("provider %q points to tombstoned family %q", provider.ID, id)
		}
		return id, nil
	}
	name := provider.Name
	var definitionID domain.ProviderDefinitionID
	if provider.DefinitionID != "" {
		if definition, ok := providerregBuiltin().Get(provider.DefinitionID); ok {
			name = definition.Name
			definitionID = domain.ProviderDefinitionID(definition.ID)
		}
	}
	prefix, err := allocateFamilyPrefix(*state, name, id)
	if err != nil {
		return "", err
	}
	if err := ensureFamilyRecord(state, id, definitionID, name, prefix, now); err != nil {
		return "", err
	}
	family := state.Families[id]
	family.CreatedAt = time.Time{}
	family.UpdatedAt = time.Time{}
	state.Families[id] = family
	state.InstanceFamilies[instanceID] = id
	return id, nil
}

func familyOfferingsForMembership(state domain.ProviderFamilyState) ([]domain.ProviderFamilyOffering, error) {
	offerings, err := SnapshotModelOfferings()
	if err != nil {
		return nil, err
	}
	instanceNames := providerInstanceNames()
	groups := map[string]*domain.ProviderFamilyOffering{}
	for _, child := range offerings {
		familyID := state.InstanceFamilies[child.ProviderID]
		family, ok := state.Families[familyID]
		if !ok || family.Tombstoned {
			continue
		}
		key := string(familyID) + "\x00" + child.ModelID
		row := groups[key]
		if row == nil {
			row = &domain.ProviderFamilyOffering{FamilyID: familyID, FamilyName: familyDisplayName(family, instanceNames[child.ProviderID]), Prefix: family.Prefix, ModelID: child.ModelID, QualifiedID: family.Prefix + "/" + child.ModelID, Availability: "unavailable"}
			groups[key] = row
		}
		row.Instances = append(row.Instances, child)
		row.InstanceCount++
		if child.ProviderEnabled && !child.Disabled && !child.Delisted && (child.Status == "" || child.Status == "active") {
			row.EligibleCount++
		}
	}
	out := make([]domain.ProviderFamilyOffering, 0, len(groups))
	for _, row := range groups {
		if row.EligibleCount == row.InstanceCount && row.EligibleCount > 0 {
			row.Availability = "available"
		} else if row.EligibleCount > 0 {
			row.Availability = "partial"
		}
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].QualifiedID < out[j].QualifiedID })
	return out, nil
}

// ApplyProviderFamilyMigration validates explicit defaults and atomically
// records a completed migration report. Family memberships are assigned only
// through the ordinary save/lifecycle owner; the migration never silently
// groups same-name providers.
func ApplyProviderFamilyMigration(choices ProviderFamilyMigrationChoices) (ProviderFamilyMigrationPreview, error) {
	preview, err := PreviewProviderFamilyMigration()
	if err != nil {
		return ProviderFamilyMigrationPreview{}, err
	}
	providerIDs := map[domain.ProviderInstanceID]bool{}
	providerDefinitions := map[domain.ProviderInstanceID]bool{}
	for _, provider := range List() {
		if provider.DefinitionID != "" {
			if _, ok := providerregBuiltin().Get(provider.DefinitionID); ok {
				providerDefinitions[domain.ProviderInstanceID(provider.ID)] = true
			}
		}
	}
	for instanceID := range preview.ProposedMembership {
		providerIDs[domain.ProviderInstanceID(instanceID)] = true
	}
	familyIDs := map[domain.ProviderFamilyID]bool{}
	for _, family := range preview.ProposedFamilies {
		familyIDs[family.ID] = !family.Tombstoned
	}
	for instanceID, familyID := range choices.FamilyJoins {
		if instanceID == "cline" || instanceID == "opencode" || providerDefinitions[instanceID] || !providerIDs[instanceID] || !familyIDs[familyID] {
			return preview, fmt.Errorf("provider family join %q -> %q is not a current migration target", instanceID, familyID)
		}
		preview.ProposedMembership[string(instanceID)] = familyID
	}
	// Recompute model-family candidates after explicit joins so an operator may
	// resolve duplicate legacy integrations into one shared family.
	modelFamilies := map[string]map[domain.ProviderFamilyID]bool{}
	familyOfferings, err := familyOfferingsForMembershipFromPreview(preview)
	if err != nil {
		return preview, err
	}
	offeringsByModel := map[string][]domain.ProviderFamilyOffering{}
	for _, offering := range familyOfferings {
		if modelFamilies[offering.ModelID] == nil {
			modelFamilies[offering.ModelID] = map[domain.ProviderFamilyID]bool{}
		}
		modelFamilies[offering.ModelID][offering.FamilyID] = true
		offeringsByModel[offering.ModelID] = append(offeringsByModel[offering.ModelID], offering)
	}
	for modelID, candidates := range modelFamilies {
		if len(candidates) == 1 {
			for familyID := range candidates {
				preview.ProposedDefaults[modelID] = familyID
			}
		}
	}
	preview.UnresolvedDefaults = unresolvedMigrationDefaults(modelFamilies, familyOfferings)
	preview.UnresolvedComboEntries = unresolvedComboEntries(preview.PreservedCombos, offeringsByModel)
	preview.FreeRouteCandidates = migrationFreeRouteCandidates(familyOfferings)
	for key, familyID := range choices.ComboEntryFamilies {
		valid := false
		// A retried reviewed payload may refer to an entry that the first apply
		// already pinned. Accept only the identical, still-declared target; do
		// not let retries reassign an existing pin or revive a stale offering.
		for _, combo := range preview.PreservedCombos {
			for index, entry := range combo.Entries {
				if comboEntryDecisionID(combo.ID, index) == key && entry.ProviderFamilyID == familyID && modelFamilies[entry.Model][familyID] {
					valid = true
				}
			}
		}
		for _, unresolved := range preview.UnresolvedComboEntries {
			if unresolved.ModelID == key {
				for _, candidate := range unresolved.Candidates {
					if candidate.FamilyID == familyID {
						valid = true
					}
				}
			}
		}
		if !valid {
			return preview, fmt.Errorf("combo entry %q has no eligible family choice %q", key, familyID)
		}
		preview.ComboEntryFamilies[key] = familyID
	}
	for _, unresolved := range preview.UnresolvedComboEntries {
		if preview.ComboEntryFamilies[unresolved.ModelID] == "" {
			return preview, fmt.Errorf("combo entry %q needs an explicit family choice", unresolved.ModelID)
		}
	}
	for _, unresolved := range preview.UnresolvedDefaults {
		selected := choices.RawModelDefaults[unresolved.ModelID]
		valid := false
		for _, candidate := range unresolved.Candidates {
			if candidate.FamilyID == selected {
				valid = true
				break
			}
		}
		if !valid {
			return preview, fmt.Errorf("raw model %q needs an explicit eligible family default", unresolved.ModelID)
		}
		preview.ProposedDefaults[unresolved.ModelID] = selected
	}
	for modelID := range choices.RawModelDefaults {
		if _, exists := preview.ProposedDefaults[modelID]; !exists {
			return preview, fmt.Errorf("raw model %q has no migration default decision", modelID)
		}
	}
	freeRoute := preview.PreservedFreeRoute
	if len(choices.FreeRouteEntries) > 0 {
		entries, err := validateMigrationFreeRouteEntries(choices.FreeRouteEntries, preview.FreeRouteCandidates)
		if err != nil {
			return preview, err
		}
		freeRoute = &domain.ModelCombo{ID: "free", Name: "Managed free route", Managed: true, Enabled: true, Entries: entries}
	} else if choices.DisableFreeRoute {
		freeRoute = &domain.ModelCombo{ID: "free", Name: "Managed free route", Managed: true, Enabled: false}
	} else if preview.FreeRouteNeedsReview {
		return preview, fmt.Errorf("the free compatibility route needs an explicit ordered family list or an explicit disabled decision")
	}
	if freeRoute == nil {
		return preview, fmt.Errorf("the free compatibility route migration decision is missing")
	}
	preview.PreservedFreeRoute = freeRoute
	preview.FreeRouteNeedsReview = false

	modelLifecycleMu.Lock()
	defer modelLifecycleMu.Unlock()
	before, err := SnapshotProviderFamilies()
	if err != nil {
		return preview, err
	}
	next := before.Clone()
	for _, family := range preview.ProposedFamilies {
		if _, exists := next.Families[family.ID]; !exists {
			next.Families[family.ID] = family
			next.FamilyPrefixes[family.Prefix] = family.ID
		}
	}
	for providerID, familyID := range preview.ProposedMembership {
		instanceID := domain.ProviderInstanceID(providerID)
		if instanceID.Valid() {
			next.InstanceFamilies[instanceID] = familyID
		}
	}
	for id, family := range next.Families {
		if id == "cline" || id == "opencode" {
			continue
		}
		member := false
		for _, familyID := range next.InstanceFamilies {
			if familyID == id {
				member = true
				break
			}
		}
		if !member && !family.Tombstoned {
			family.Tombstoned = true
			family.UpdatedAt = time.Now()
			next.Families[id] = family
		}
	}
	for modelID, familyID := range preview.ProposedDefaults {
		next.DefaultProviderByModel[modelID] = familyID
	}
	updatedCombos := make([]domain.ModelCombo, len(preview.PreservedCombos))
	for comboIndex, combo := range preview.PreservedCombos {
		updatedCombos[comboIndex] = combo
		updatedCombos[comboIndex].Entries = append([]domain.ComboEntry(nil), combo.Entries...)
		for entryIndex := range updatedCombos[comboIndex].Entries {
			entry := &updatedCombos[comboIndex].Entries[entryIndex]
			key := comboEntryDecisionID(combo.ID, entryIndex)
			if familyID := preview.ComboEntryFamilies[key]; familyID != "" && entry.Source == "" && entry.Provider == "" {
				entry.ProviderFamilyID = familyID
			}
		}
	}
	preview.PreservedCombos = updatedCombos
	proxyConfig := config.Snapshot()
	proxyConfig.Combos = updatedCombos
	proxyConfig.FreeRouteCombo = freeRoute
	next.Migration = domain.ProviderFamilyMigration{
		Version: 1, Status: "complete", UpdatedAt: time.Now(),
		Items: migrationItems(preview, "applied"),
	}
	journalPayload, err := json.Marshal(providerFamilyMigrationJournalPayload{
		Families: preview.ProposedFamilies, Memberships: stringMemberships(preview.ProposedMembership), Defaults: preview.ProposedDefaults, Combos: updatedCombos, FreeRoute: freeRoute,
	})
	if err != nil {
		return preview, err
	}
	operationID, err := providerFamilyOperationID()
	if err != nil {
		return preview, err
	}
	stage := before.Clone()
	stage.PendingOperation = &domain.ProviderFamilyOperation{ID: operationID, Kind: "provider-family-migration", Status: "pending", Payload: string(journalPayload), StartedAt: time.Now()}
	if err := commitFamilyState(stage); err != nil {
		return preview, err
	}
	for providerID, familyID := range preview.ProposedMembership {
		provider := Find(providerID)
		if provider == nil || provider.FamilyID == familyID {
			continue
		}
		provider.FamilyID = familyID
		if _, err := UpsertChecked(provider); err != nil {
			return preview, fmt.Errorf("persist migrated provider family for %q: %w", providerID, err)
		}
	}
	if err := config.PublishChecked(proxyConfig); err != nil {
		return preview, fmt.Errorf("persist migrated combo family pins: %w", err)
	}
	next.PendingOperation = nil
	if err := validateFamilyStateTransition(before, next); err != nil {
		return preview, err
	}
	if err := commitFamilyState(next); err != nil {
		return preview, err
	}
	preview.ProposedFamilies = next.SortedFamilies()
	preview.Status = "complete"
	preview.DryRun = false
	preview.UnresolvedDefaults = nil
	return preview, nil
}

func validateMigrationFreeRouteEntries(entries []domain.ComboEntry, candidates []domain.ProviderFamilyOffering) ([]domain.ComboEntry, error) {
	byKey := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		byKey[string(candidate.FamilyID)+"\x00"+candidate.ModelID] = true
	}
	seen := map[string]bool{}
	out := make([]domain.ComboEntry, 0, len(entries))
	for _, entry := range entries {
		entry.Model = strings.TrimSpace(entry.Model)
		if entry.Model == "" || entry.ProviderFamilyID == "" || strings.TrimSpace(entry.Source) != "" || strings.TrimSpace(entry.Provider) != "" || entry.Disabled {
			return nil, fmt.Errorf("free route entries must be enabled raw-model IDs pinned to one provider family")
		}
		key := string(entry.ProviderFamilyID) + "\x00" + entry.Model
		if !byKey[key] {
			return nil, fmt.Errorf("free route entry %q is not an eligible free model in provider family %q", entry.Model, entry.ProviderFamilyID)
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate free route entry %q", entry.Model)
		}
		seen[key] = true
		out = append(out, entry)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("free route order must contain at least one entry")
	}
	return out, nil
}

func comboEntryDecisionID(comboID string, index int) string {
	return fmt.Sprintf("%s:%d", comboID, index)
}

func uniqueOfferingFamilies(offerings []domain.ProviderFamilyOffering) []domain.ProviderFamilyID {
	seen := map[domain.ProviderFamilyID]bool{}
	for _, offering := range offerings {
		seen[offering.FamilyID] = true
	}
	ids := make([]domain.ProviderFamilyID, 0, len(seen))
	for familyID := range seen {
		ids = append(ids, familyID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func unresolvedComboEntries(combos []domain.ModelCombo, offerings map[string][]domain.ProviderFamilyOffering) []ProviderFamilyMigrationDecision {
	var out []ProviderFamilyMigrationDecision
	for _, combo := range combos {
		for index, entry := range combo.Entries {
			if entry.Disabled || entry.ProviderFamilyID != "" || entry.Source != "" || entry.Provider != "" {
				continue
			}
			families := uniqueOfferingFamilies(offerings[entry.Model])
			if len(families) <= 1 {
				continue
			}
			candidates := make([]domain.ProviderFamilyOffering, 0, len(families))
			for _, offering := range offerings[entry.Model] {
				candidates = append(candidates, offering)
			}
			out = append(out, ProviderFamilyMigrationDecision{
				ModelID: comboEntryDecisionID(combo.ID, index), Candidates: candidates,
				Reason: "legacy combo entry has no family pin",
			})
		}
	}
	return out
}

func stringMemberships(in map[string]domain.ProviderFamilyID) map[domain.ProviderInstanceID]domain.ProviderFamilyID {
	out := make(map[domain.ProviderInstanceID]domain.ProviderFamilyID, len(in))
	for id, familyID := range in {
		instanceID := domain.ProviderInstanceID(id)
		if instanceID.Valid() {
			out[instanceID] = familyID
		}
	}
	return out
}

func familyOfferingsForMembershipFromPreview(preview ProviderFamilyMigrationPreview) ([]domain.ProviderFamilyOffering, error) {
	state := domain.NewProviderFamilyState()
	for _, family := range preview.ProposedFamilies {
		state.Families[family.ID] = family
		state.FamilyPrefixes[family.Prefix] = family.ID
	}
	for instanceID, familyID := range preview.ProposedMembership {
		state.InstanceFamilies[domain.ProviderInstanceID(instanceID)] = familyID
	}
	return familyOfferingsForMembership(state)
}

func unresolvedMigrationDefaults(modelFamilies map[string]map[domain.ProviderFamilyID]bool, offerings []domain.ProviderFamilyOffering) []ProviderFamilyMigrationDecision {
	byModel := map[string][]domain.ProviderFamilyOffering{}
	for _, offering := range offerings {
		byModel[offering.ModelID] = append(byModel[offering.ModelID], offering)
	}
	models := make([]string, 0, len(modelFamilies))
	for modelID, families := range modelFamilies {
		if len(families) > 1 {
			models = append(models, modelID)
		}
	}
	sort.Strings(models)
	out := make([]ProviderFamilyMigrationDecision, 0, len(models))
	for _, modelID := range models {
		candidates := byModel[modelID]
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].FamilyID < candidates[j].FamilyID })
		out = append(out, ProviderFamilyMigrationDecision{ModelID: modelID, Candidates: candidates, Reason: "multiple provider families offer this raw model ID"})
	}
	return out
}

func migrationItems(preview ProviderFamilyMigrationPreview, status string) []domain.ProviderFamilyMigrationItem {
	ids := make([]string, 0, len(preview.ProposedDefaults))
	for modelID := range preview.ProposedDefaults {
		ids = append(ids, modelID)
	}
	sort.Strings(ids)
	items := make([]domain.ProviderFamilyMigrationItem, 0, len(ids))
	for _, modelID := range ids {
		items = append(items, domain.ProviderFamilyMigrationItem{
			ID: "default:" + modelID, Kind: "raw-model-default", Status: status,
			ModelID: modelID, SelectedFamilyID: preview.ProposedDefaults[modelID],
		})
	}
	return items
}

// ProviderFamilyMigrationReady reports whether strict bare-model routing can
// proceed with the persisted migration state.
func ProviderFamilyMigrationReady() bool {
	preview, err := PreviewProviderFamilyMigration()
	return err == nil && len(preview.UnresolvedDefaults) == 0
}
