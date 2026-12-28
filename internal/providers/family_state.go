package providers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"routenest/internal/catalogversion"
	"sort"
	"strings"
	"sync"
	"time"

	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/models"
	"routenest/internal/platform"
	"routenest/internal/providerreg"
	providerfamilystore "routenest/internal/store/providerfamilies"
)

var (
	familyStateMu             sync.Mutex
	familyStatePath           string
	familyStateLoaded         bool
	familyFamilies            = domain.NewProviderFamilyState()
	saveProviderFamilyState   = providerfamilystore.Save
	pruneTombstonedFamilyRefs = config.PruneProviderFamilyReferences
)

type providerFamilyJournalPayload struct {
	ProviderID       domain.ProviderInstanceID `json:"providerId"`
	Family           domain.ProviderFamily     `json:"family"`
	PreviousFamilyID domain.ProviderFamilyID   `json:"previousFamilyId,omitempty"`
}

func ensureFamilyStatePath() string {
	if familyStatePath == "" {
		familyStatePath = providerfamilystorePath()
	}
	return familyStatePath
}

func providerfamilystorePath() string {
	return platform.ResolveDataPath(providerfamilystore.FileName, nil)
}

func loadFamilyStateLocked() error {
	resolvedPath := providerfamilystorePath()
	if familyStatePath != resolvedPath {
		familyStatePath = resolvedPath
		familyStateLoaded = false
	}
	if familyStateLoaded {
		return nil
	}
	state, err := providerfamilystore.Load(ensureFamilyStatePath())
	if err != nil {
		return err
	}
	familyFamilies = state
	familyStateLoaded = true
	return nil
}

func saveFamilyStateLocked(state domain.ProviderFamilyState) error {
	if err := saveProviderFamilyState(ensureFamilyStatePath(), state); err != nil {
		return err
	}
	familyFamilies = state.Clone()
	familyStateLoaded = true
	catalogversion.Bump()
	return nil
}

func validateFamilyStateTransition(before, after domain.ProviderFamilyState) error {
	if err := after.Validate(); err != nil {
		return err
	}
	for id, family := range before.Families {
		next, exists := after.Families[id]
		if !exists {
			return fmt.Errorf("provider family %q cannot be deleted; tombstone it instead", id)
		}
		if next.ID != family.ID || next.Prefix != family.Prefix || next.DefinitionID != family.DefinitionID {
			return fmt.Errorf("provider family %q identity, definition, and prefix are immutable", id)
		}
	}
	for prefix, id := range before.FamilyPrefixes {
		if after.FamilyPrefixes[prefix] != id {
			return fmt.Errorf("provider family prefix %q cannot be reassigned", prefix)
		}
	}
	return nil
}

func commitFamilyState(state domain.ProviderFamilyState) error {
	familyStateMu.Lock()
	defer familyStateMu.Unlock()
	if err := loadFamilyStateLocked(); err != nil {
		return err
	}
	if err := validateFamilyStateTransition(familyFamilies, state); err != nil {
		return err
	}
	return saveFamilyStateLocked(state)
}

// SnapshotProviderFamilies returns a deep-copy family-state snapshot. It does
// not allocate missing identities; startup/lifecycle owners do that explicitly.
func SnapshotProviderFamilies() (domain.ProviderFamilyState, error) {
	familyStateMu.Lock()
	defer familyStateMu.Unlock()
	if err := loadFamilyStateLocked(); err != nil {
		return domain.ProviderFamilyState{}, err
	}
	return familyFamilies.Clone(), nil
}

func randomFamilyID() (domain.ProviderFamilyID, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate provider family ID: %w", err)
	}
	return domain.ProviderFamilyID("family_" + hex.EncodeToString(raw[:])), nil
}

func familyPrefixStem(name string) string {
	compact := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(strings.TrimSpace(name)))
	compact = strings.TrimLeft(compact, "0123456789")
	if compact == "" {
		return "pf"
	}
	if len(compact) == 1 {
		return "p" + compact
	}
	return compact[:2]
}

func familyPrefixAvailable(state domain.ProviderFamilyState, prefix string) bool {
	if _, exists := state.FamilyPrefixes[prefix]; exists {
		return false
	}
	proxy := config.Live()
	if proxy.ProviderModelPrefixes != nil {
		if _, exists := proxy.ProviderModelPrefixes[prefix]; exists {
			return false
		}
	}
	for _, alias := range proxy.ModelAliases {
		aliasPrefix, _, qualified := strings.Cut(strings.TrimSpace(alias.Alias), "/")
		if qualified && aliasPrefix == prefix {
			return false
		}
	}
	for _, model := range models.Snapshot() {
		modelPrefix, _, qualified := strings.Cut(strings.TrimSpace(model.ID), "/")
		if qualified && modelPrefix == prefix {
			return false
		}
	}
	return true
}

func allocateFamilyPrefix(state domain.ProviderFamilyState, name string, id domain.ProviderFamilyID) (string, error) {
	stem := familyPrefixStem(name)
	if definition, ok := providerregBuiltin().Get(string(id)); ok {
		stem = providerModelPrefixStem(CustomProvider{Name: definition.Name, DefinitionID: definition.ID})
	}
	if familyPrefixAvailable(state, stem) {
		return stem, nil
	}
	digest := sha256.Sum256([]byte(id))
	suffix := hex.EncodeToString(digest[:])
	for length := 6; length <= len(suffix); length += 2 {
		candidate := stem + "_" + suffix[:length]
		if familyPrefixAvailable(state, candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("cannot reserve a provider family prefix for %q", name)
}

func ensureFamilyRecord(state *domain.ProviderFamilyState, id domain.ProviderFamilyID, definitionID domain.ProviderDefinitionID, name, prefix string, now time.Time) error {
	if existing, ok := state.Families[id]; ok {
		if existing.Prefix != prefix || existing.ID != id {
			return fmt.Errorf("provider family %q has immutable identity conflict", id)
		}
		if existing.DefinitionID != "" && definitionID != "" && existing.DefinitionID != definitionID {
			return fmt.Errorf("provider family %q has immutable definition conflict", id)
		}
		return nil
	}
	if !id.Valid() {
		return fmt.Errorf("invalid provider family ID %q", id)
	}
	if state.FamilyPrefixes[prefix] != "" && state.FamilyPrefixes[prefix] != id {
		return fmt.Errorf("provider family prefix %q is already reserved", prefix)
	}
	state.Families[id] = domain.ProviderFamily{
		ID: id, DefinitionID: definitionID, Name: strings.TrimSpace(name), Prefix: prefix,
		CreatedAt: now, UpdatedAt: now, Reserved: true,
	}
	state.FamilyPrefixes[prefix] = id
	return nil
}

func ensureBuiltInFamilies(state *domain.ProviderFamilyState, now time.Time) error {
	if err := ensureFamilyRecord(state, "cline", "cline", "Cline", "cl", now); err != nil {
		return err
	}
	if err := ensureFamilyRecord(state, "opencode", "opencode", "OpenCode Zen", "op", now); err != nil {
		return err
	}
	state.InstanceFamilies["cline"] = "cline"
	state.InstanceFamilies["opencode"] = "opencode"
	return nil
}

// familyDisplayName resolves the presentation name for a family. Legacy
// records can carry an empty name (validation only guards new records), and
// showing a raw family_<hex> ID in pickers is unreadable. Fall back to the
// member instance's name, then to the family ID as a last resort.
func familyDisplayName(family domain.ProviderFamily, instanceName string) string {
	if name := strings.TrimSpace(family.Name); name != "" {
		return name
	}
	if name := strings.TrimSpace(instanceName); name != "" {
		return name
	}
	return string(family.ID)
}

// providerInstanceNames maps instance IDs to their display names for family
// presentation fallbacks. SnapshotInstances can fail (broken registry state);
// name resolution is cosmetic, so an error yields an empty map instead of
// failing the whole offering snapshot.
func providerInstanceNames() map[domain.ProviderInstanceID]string {
	instances, err := SnapshotInstances()
	if err != nil {
		return map[domain.ProviderInstanceID]string{}
	}
	names := make(map[domain.ProviderInstanceID]string, len(instances))
	for _, instance := range instances {
		names[instance.ID] = instance.Name
	}
	return names
}

func familyForProvider(state domain.ProviderFamilyState, p CustomProvider, now time.Time) (domain.ProviderFamilyID, error) {
	instanceID := domain.ProviderInstanceID(p.ID)
	if existing, ok := state.InstanceFamilies[instanceID]; ok {
		if p.FamilyID != "" && p.FamilyID != existing {
			return "", fmt.Errorf("provider %q cannot be reassigned from family %q to %q", p.ID, existing, p.FamilyID)
		}
		return existing, nil
	}
	if p.FamilyID != "" {
		if family, ok := state.Families[p.FamilyID]; ok {
			if family.Tombstoned {
				return "", fmt.Errorf("provider %q requested tombstoned family %q", p.ID, p.FamilyID)
			}
			return p.FamilyID, nil
		}
		// The provider file can have been committed just before a crash prevented
		// the family-state commit. Recreate the same identity/prefix on startup.
		prefix, err := allocateFamilyPrefix(state, p.Name, p.FamilyID)
		if err != nil {
			return "", err
		}
		if err := ensureFamilyRecord(&state, p.FamilyID, "", p.Name, prefix, now); err != nil {
			return "", err
		}
		return p.FamilyID, nil
	}
	if definitionID := strings.TrimSpace(p.DefinitionID); definitionID != "" {
		definition, ok := providerregBuiltin().Get(definitionID)
		if !ok {
			goto newCustomFamily
		}
		id := domain.ProviderFamilyID(definition.ID)
		family, exists := state.Families[id]
		if !exists {
			prefix, err := allocateFamilyPrefix(state, definition.Name, id)
			if err != nil {
				return "", err
			}
			if err := ensureFamilyRecord(&state, id, domain.ProviderDefinitionID(definition.ID), definition.Name, prefix, now); err != nil {
				return "", err
			}
		} else if family.DefinitionID != domain.ProviderDefinitionID(id) {
			return "", fmt.Errorf("provider definition %q maps to conflicting family %q", definition.ID, id)
		}
		return id, nil
	}

newCustomFamily:
	id, err := randomFamilyID()
	if err != nil {
		return "", err
	}
	prefix, err := allocateFamilyPrefix(state, p.Name, id)
	if err != nil {
		return "", err
	}
	if err := ensureFamilyRecord(&state, id, "", p.Name, prefix, now); err != nil {
		return "", err
	}
	return id, nil
}

// providerregBuiltin is a small indirection for tests and keeps family
// lifecycle code independent from provider-registry mutation.
func providerregBuiltin() *providerreg.Registry { return providerreg.Builtin() }

// EnsureProviderFamilies repairs missing legacy memberships and reserves
// built-in family identities. It is intended for startup and migration, not
// request-time inference.
func EnsureProviderFamilies() error {
	modelLifecycleMu.Lock()
	defer modelLifecycleMu.Unlock()
	return ensureProviderFamiliesLocked()
}

func ensureProviderFamiliesLocked() error {
	providers := List()
	for _, provider := range providers {
		if provider.ID == "cline" || provider.ID == "opencode" {
			return fmt.Errorf("custom provider id %q collides with a built-in provider instance", provider.ID)
		}
	}
	before, err := SnapshotProviderFamilies()
	if err != nil {
		return err
	}
	next := before.Clone()
	now := time.Now()
	var replayMemberships map[domain.ProviderInstanceID]domain.ProviderFamilyID
	if operation := before.PendingOperation; operation != nil && operation.Kind == "provider-save" {
		var payload providerFamilyJournalPayload
		if err := json.Unmarshal([]byte(operation.Payload), &payload); err != nil {
			return fmt.Errorf("decode pending provider-family save journal %q: %w", operation.ID, err)
		}
		committed := false
		for _, provider := range providers {
			if domain.ProviderInstanceID(provider.ID) == payload.ProviderID && provider.FamilyID == payload.Family.ID {
				if err := ensureFamilyRecord(&next, payload.Family.ID, payload.Family.DefinitionID, payload.Family.Name, payload.Family.Prefix, now); err != nil {
					return err
				}
				next.InstanceFamilies[payload.ProviderID] = payload.Family.ID
				committed = true
				break
			}
		}
		if !committed {
			if payload.PreviousFamilyID == "" {
				delete(next.InstanceFamilies, payload.ProviderID)
			} else {
				next.InstanceFamilies[payload.ProviderID] = payload.PreviousFamilyID
			}
			if family, exists := next.Families[payload.Family.ID]; exists && payload.Family.ID != payload.PreviousFamilyID {
				member := false
				for instanceID, familyID := range next.InstanceFamilies {
					if instanceID != payload.ProviderID && familyID == payload.Family.ID {
						member = true
					}
				}
				if !member {
					family.Tombstoned = true
					family.UpdatedAt = now
					next.Families[payload.Family.ID] = family
				}
			}
		}
	}
	if operation := before.PendingOperation; operation != nil && operation.Kind == "provider-family-migration" {
		var payload providerFamilyMigrationJournalPayload
		if err := json.Unmarshal([]byte(operation.Payload), &payload); err != nil {
			return fmt.Errorf("decode pending provider-family migration journal %q: %w", operation.ID, err)
		}
		for _, family := range payload.Families {
			if existing, ok := next.Families[family.ID]; ok {
				if existing.Prefix != family.Prefix || existing.DefinitionID != family.DefinitionID {
					return fmt.Errorf("pending migration conflicts with immutable family %q", family.ID)
				}
				continue
			}
			next.Families[family.ID] = family
			next.FamilyPrefixes[family.Prefix] = family.ID
		}
		for instanceID, familyID := range payload.Memberships {
			next.InstanceFamilies[instanceID] = familyID
		}
		for modelID, familyID := range payload.Defaults {
			next.DefaultProviderByModel[modelID] = familyID
		}
		proxyConfig := config.Snapshot()
		proxyConfig.Combos = payload.Combos
		if payload.FreeRoute != nil {
			free := *payload.FreeRoute
			free.Entries = append([]domain.ComboEntry(nil), payload.FreeRoute.Entries...)
			proxyConfig.FreeRouteCombo = &free
		}
		if err := config.PublishChecked(proxyConfig); err != nil {
			return fmt.Errorf("replay provider-family migration config: %w", err)
		}
		next.Migration = domain.ProviderFamilyMigration{
			Version: 1, Status: "complete", UpdatedAt: now,
			Items: migrationItems(ProviderFamilyMigrationPreview{ProposedDefaults: payload.Defaults}, "applied"),
		}
		replayMemberships = payload.Memberships
	}
	if err := ensureBuiltInFamilies(&next, now); err != nil {
		return err
	}
	providerUpdates := make([]CustomProvider, 0)
	for _, provider := range providers {
		if familyID, ok := replayMemberships[domain.ProviderInstanceID(provider.ID)]; ok && provider.FamilyID != familyID {
			provider.FamilyID = familyID
			providerUpdates = append(providerUpdates, provider)
		}
		id, err := familyForProvider(next, provider, now)
		if err != nil {
			return err
		}
		next.InstanceFamilies[domain.ProviderInstanceID(provider.ID)] = id
		if provider.FamilyID != id {
			provider.FamilyID = id
			found := false
			for i := range providerUpdates {
				if providerUpdates[i].ID == provider.ID {
					providerUpdates[i] = provider
					found = true
					break
				}
			}
			if !found {
				providerUpdates = append(providerUpdates, provider)
			}
		}
	}
	active := map[domain.ProviderInstanceID]bool{"cline": true, "opencode": true}
	for _, provider := range providers {
		active[domain.ProviderInstanceID(provider.ID)] = true
	}
	for instanceID, familyID := range next.InstanceFamilies {
		if active[instanceID] {
			continue
		}
		delete(next.InstanceFamilies, instanceID)
		family := next.Families[familyID]
		family.Tombstoned = true
		family.UpdatedAt = now
		next.Families[familyID] = family
	}
	for id, family := range next.Families {
		member := false
		for _, familyID := range next.InstanceFamilies {
			if familyID == id {
				member = true
				break
			}
		}
		if !member && id != "cline" && id != "opencode" && !family.Tombstoned {
			family.Tombstoned = true
			family.UpdatedAt = now
			next.Families[id] = family
		}
	}
	next.PendingOperation = nil
	if err := validateFamilyStateTransition(before, next); err != nil {
		return err
	}
	for i := range providerUpdates {
		if _, err := UpsertChecked(&providerUpdates[i]); err != nil {
			return fmt.Errorf("persist provider family membership for %q: %w", providerUpdates[i].ID, err)
		}
	}
	if reflect.DeepEqual(before, next) {
		return seedUniqueFamilyDefaults()
	}
	if err := commitFamilyState(next); err != nil {
		return err
	}
	return seedUniqueFamilyDefaults()
}

func seedUniqueFamilyDefaults() error {
	offerings, err := SnapshotFamilyOfferings()
	if err != nil {
		return err
	}
	byModel := map[string]map[domain.ProviderFamilyID]bool{}
	for _, offering := range offerings {
		if byModel[offering.ModelID] == nil {
			byModel[offering.ModelID] = map[domain.ProviderFamilyID]bool{}
		}
		byModel[offering.ModelID][offering.FamilyID] = true
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		return err
	}
	next := state.Clone()
	changed := false
	for modelID, families := range byModel {
		if len(families) != 1 || next.DefaultProviderByModel[modelID] != "" {
			continue
		}
		for familyID := range families {
			next.DefaultProviderByModel[modelID] = familyID
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return commitFamilyState(next)
}

func resolveProviderFamilyForSave(p *CustomProvider) (domain.ProviderFamilyState, error) {
	if p == nil {
		return domain.ProviderFamilyState{}, errors.New("provider is nil")
	}
	if p.ID == "" {
		p.ID = GenID()
	}
	state, err := SnapshotProviderFamilies()
	if err != nil {
		return domain.ProviderFamilyState{}, err
	}
	next := state.Clone()
	if err := ensureBuiltInFamilies(&next, time.Now()); err != nil {
		return domain.ProviderFamilyState{}, err
	}
	existing := Find(p.ID)
	currentFamily := state.InstanceFamilies[domain.ProviderInstanceID(p.ID)]
	if existing != nil && currentFamily == "" {
		currentFamily = existing.FamilyID
	}
	if existing != nil && p.FamilyID != "" && currentFamily != "" && p.FamilyID != currentFamily {
		return domain.ProviderFamilyState{}, fmt.Errorf("provider %q cannot be reassigned from family %q to %q", p.ID, currentFamily, p.FamilyID)
	}
	if existing != nil && p.FamilyID == "" {
		p.FamilyID = currentFamily
	}
	if existing == nil && p.FamilyID != "" {
		family, ok := state.Families[p.FamilyID]
		if !ok || family.Tombstoned {
			return domain.ProviderFamilyState{}, fmt.Errorf("provider %q requested unknown or tombstoned family %q", p.ID, p.FamilyID)
		}
	}
	id, err := familyForProvider(next, *p, time.Now())
	if err != nil {
		return domain.ProviderFamilyState{}, err
	}
	p.FamilyID = id
	next.InstanceFamilies[domain.ProviderInstanceID(p.ID)] = id
	if err := next.Validate(); err != nil {
		return domain.ProviderFamilyState{}, err
	}
	return next, nil
}

func providerFamilyOperationID() (string, error) {
	id, err := randomFamilyID()
	if err != nil {
		return "", err
	}
	return "op_" + strings.TrimPrefix(string(id), "family_"), nil
}

func stageProviderFamilyOperation(before domain.ProviderFamilyState, familyState domain.ProviderFamilyState, providerID string, kind string) (domain.ProviderFamilyState, error) {
	familyID := familyState.InstanceFamilies[domain.ProviderInstanceID(providerID)]
	family, ok := familyState.Families[familyID]
	if !ok {
		return domain.ProviderFamilyState{}, fmt.Errorf("provider %q has no family record to journal", providerID)
	}
	opID, err := providerFamilyOperationID()
	if err != nil {
		return domain.ProviderFamilyState{}, err
	}
	payload, err := json.Marshal(providerFamilyJournalPayload{
		ProviderID: domain.ProviderInstanceID(providerID), Family: family,
		PreviousFamilyID: before.InstanceFamilies[domain.ProviderInstanceID(providerID)],
	})
	if err != nil {
		return domain.ProviderFamilyState{}, err
	}
	stage := before.Clone()
	if _, exists := stage.Families[family.ID]; !exists {
		stage.Families[family.ID] = family
		stage.FamilyPrefixes[family.Prefix] = family.ID
	}
	stage.InstanceFamilies[domain.ProviderInstanceID(providerID)] = family.ID
	stage.PendingOperation = &domain.ProviderFamilyOperation{
		ID: opID, Kind: kind, Status: "pending", Payload: string(payload), StartedAt: time.Now(),
	}
	return stage, nil
}

func clearFamilyOperation(before domain.ProviderFamilyState) error {
	clean := before.Clone()
	clean.PendingOperation = nil
	return commitFamilyState(clean)
}

func clearFamilyDefaults(state *domain.ProviderFamilyState, familyID domain.ProviderFamilyID) {
	for modelID, defaultFamily := range state.DefaultProviderByModel {
		if defaultFamily == familyID {
			delete(state.DefaultProviderByModel, modelID)
		}
	}
}

func tombstoneProviderFamily(instanceID string) error {
	next, err := SnapshotProviderFamilies()
	if err != nil {
		return err
	}
	id := next.InstanceFamilies[domain.ProviderInstanceID(instanceID)]
	delete(next.InstanceFamilies, domain.ProviderInstanceID(instanceID))
	if id == "" {
		next.PendingOperation = nil
		return nil
	}
	for _, memberID := range next.InstanceFamilies {
		if memberID == id {
			next.PendingOperation = nil
			return commitFamilyState(next)
		}
	}
	family := next.Families[id]
	family.Tombstoned = true
	family.UpdatedAt = time.Now()
	next.Families[id] = family
	clearFamilyDefaults(&next, id)
	next.PendingOperation = nil
	if err := commitFamilyState(next); err != nil {
		return err
	}
	if err := pruneTombstonedFamilyRefs(id); err != nil {
		return fmt.Errorf("prune combo references for family %q: %w", id, err)
	}
	return nil
}

// SnapshotFamilyOfferings derives one selectable row per family/raw model and
// retains every provider-instance offering as a child row.
func SnapshotFamilyOfferings() ([]domain.ProviderFamilyOffering, error) {
	state, err := SnapshotProviderFamilies()
	if err != nil {
		return nil, err
	}
	offerings, err := SnapshotModelOfferings()
	if err != nil {
		return nil, err
	}
	instanceNames := providerInstanceNames()
	byKey := map[string]*domain.ProviderFamilyOffering{}
	for _, offering := range offerings {
		familyID := state.InstanceFamilies[offering.ProviderID]
		family, ok := state.Families[familyID]
		if !ok || family.Tombstoned {
			continue
		}
		key := string(familyID) + "\x00" + offering.ModelID
		row := byKey[key]
		if row == nil {
			row = &domain.ProviderFamilyOffering{FamilyID: familyID, FamilyName: familyDisplayName(family, instanceNames[offering.ProviderID]), Prefix: family.Prefix, ModelID: offering.ModelID, QualifiedID: family.Prefix + "/" + offering.ModelID, Availability: "unavailable"}
			byKey[key] = row
		}
		row.Instances = append(row.Instances, offering)
		row.InstanceCount++
		if offering.ProviderEnabled && !offering.Disabled && !offering.Delisted && (offering.Status == "" || offering.Status == "active") {
			row.EligibleCount++
		}
	}
	out := make([]domain.ProviderFamilyOffering, 0, len(byKey))
	for _, row := range byKey {
		sort.Slice(row.Instances, func(i, j int) bool { return row.Instances[i].ProviderID < row.Instances[j].ProviderID })
		if row.EligibleCount == row.InstanceCount && row.EligibleCount > 0 {
			row.Availability = "available"
		} else if row.EligibleCount > 0 && row.EligibleCount < row.InstanceCount {
			row.Availability = "partial"
		}
		accesses := map[string]bool{}
		costs := map[string]bool{}
		for _, child := range row.Instances {
			accesses[string(child.Access)] = true
			costs[child.Cost] = true
		}
		if len(accesses) == 1 {
			for access := range accesses {
				row.AccessSummary = access
			}
		} else if len(accesses) > 1 {
			row.AccessSummary = "varies"
		}
		if len(costs) == 1 {
			for cost := range costs {
				row.CostSummary = cost
			}
		} else if len(costs) > 1 {
			row.CostSummary = "varies"
		}
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].QualifiedID != out[j].QualifiedID {
			return out[i].QualifiedID < out[j].QualifiedID
		}
		return out[i].FamilyID < out[j].FamilyID
	})
	return out, nil
}

// SetDefaultProviderFamily atomically selects the family for a bare raw model.
// It validates the current family offering rather than merely trusting family
// identity records.
func SetDefaultProviderFamily(modelID string, familyID domain.ProviderFamilyID) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" || familyID == "" {
		return errors.New("model ID and family ID are required")
	}
	offerings, err := SnapshotFamilyOfferings()
	if err != nil {
		return err
	}
	found := false
	for _, offering := range offerings {
		if offering.ModelID == modelID && offering.FamilyID == familyID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("family %q has no eligible offering for model %q", familyID, modelID)
	}
	next, err := SnapshotProviderFamilies()
	if err != nil {
		return err
	}
	next.DefaultProviderByModel[modelID] = familyID
	if err := validateFamilyStateTransition(next, next); err != nil {
		return err
	}
	return commitFamilyState(next)
}

// JoinProviderFamily explicitly joins an existing custom provider instance to
// an existing family. This is an administrative identity change, so it is
// journaled and cannot be inferred from names, URLs, or model overlap.
func JoinProviderFamily(instanceID domain.ProviderInstanceID, familyID domain.ProviderFamilyID) error {
	modelLifecycleMu.Lock()
	defer modelLifecycleMu.Unlock()
	if !instanceID.Valid() || familyID == "" {
		return fmt.Errorf("provider instance and family IDs are required")
	}
	if instanceID == "cline" || instanceID == "opencode" {
		return fmt.Errorf("built-in provider instances cannot join another family")
	}
	provider := Find(string(instanceID))
	if provider == nil {
		return ErrProviderNotFound
	}
	movedModelIDs := append([]string(nil), provider.ModelIDs...)
	movedProviderName := provider.Name
	before, err := SnapshotProviderFamilies()
	if err != nil {
		return err
	}
	movedOldFamily := before.InstanceFamilies[instanceID]
	if movedOldFamily == "" {
		movedOldFamily = provider.FamilyID
	}
	family, ok := before.Families[familyID]
	if !ok || family.Tombstoned {
		return fmt.Errorf("provider family %q does not exist or is tombstoned", familyID)
	}
	if provider.FamilyID == familyID && before.InstanceFamilies[instanceID] == familyID {
		return nil
	}
	next := before.Clone()
	next.InstanceFamilies[instanceID] = familyID
	tombstonedOldFamily := domain.ProviderFamilyID("")
	if oldFamilyID := movedOldFamily; oldFamilyID != "" && oldFamilyID != familyID {
		stillUsed := false
		for otherID, memberFamily := range next.InstanceFamilies {
			if otherID != instanceID && memberFamily == oldFamilyID {
				stillUsed = true
				break
			}
		}
		if !stillUsed {
			oldFamily := next.Families[oldFamilyID]
			oldFamily.Tombstoned = true
			oldFamily.UpdatedAt = time.Now()
			next.Families[oldFamilyID] = oldFamily
			clearFamilyDefaults(&next, oldFamilyID)
			tombstonedOldFamily = oldFamilyID
		}
	}
	provider.FamilyID = familyID
	operationID, err := providerFamilyOperationID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(providerFamilyJournalPayload{
		ProviderID: instanceID, Family: family, PreviousFamilyID: before.InstanceFamilies[instanceID],
	})
	if err != nil {
		return err
	}
	stage := before.Clone()
	stage.PendingOperation = &domain.ProviderFamilyOperation{ID: operationID, Kind: "provider-save", Status: "pending", Payload: string(payload), StartedAt: time.Now()}
	if err := commitFamilyState(stage); err != nil {
		return err
	}
	if _, err := UpsertChecked(provider); err != nil {
		_ = clearFamilyOperation(before)
		return err
	}
	next.PendingOperation = nil
	if err := commitFamilyState(next); err != nil {
		return err
	}
	if tombstonedOldFamily != "" {
		if err := pruneTombstonedFamilyRefs(tombstonedOldFamily); err != nil {
			return fmt.Errorf("prune combo references for family %q: %w", tombstonedOldFamily, err)
		}
	}
	if movedOldFamily != "" && movedOldFamily != familyID {
		for _, modelID := range movedModelIDs {
			live, liveErr := remainingFamilyOffering(movedOldFamily, modelID)
			if liveErr != nil {
				return fmt.Errorf("check family %q offering after move: %w", movedOldFamily, liveErr)
			}
			if live {
				continue
			}
			ref := domain.ModelRemovalRef{
				ID: modelID, Source: "provider", ProviderID: string(instanceID), Provider: movedProviderName,
				ProviderFamilyID: movedOldFamily, FamilyModelRemoved: true,
			}
			if err := pruneModelReferences(ref, false, false, false); err != nil {
				return fmt.Errorf("prune stale family combo entries for family %q: %w", movedOldFamily, err)
			}
		}
	}
	if err := seedUniqueFamilyDefaults(); err != nil {
		return fmt.Errorf("reseed provider-family defaults after move: %w", err)
	}
	return nil
}
