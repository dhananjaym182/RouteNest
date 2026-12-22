package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ProviderFamilyID identifies a provider implementation/marketplace family.
// It is independent from both a configured provider instance and its accounts.
type ProviderFamilyID string

// Valid reports whether id is a usable stable family identity.
func (id ProviderFamilyID) Valid() bool { return validSystemID(string(id)) }

var providerFamilyPrefixPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// ProviderFamily is the durable, immutable identity shared only by provider
// instances that an operator has explicitly placed in the same family.
// Name is presentation data; ID and Prefix are reserved for the lifetime of
// the record, including after the family is tombstoned.
type ProviderFamily struct {
	ID           ProviderFamilyID     `json:"id"`
	DefinitionID ProviderDefinitionID `json:"definitionId,omitempty"`
	Name         string               `json:"name"`
	Prefix       string               `json:"prefix"`
	CreatedAt    time.Time            `json:"createdAt,omitempty"`
	UpdatedAt    time.Time            `json:"updatedAt,omitempty"`
	Tombstoned   bool                 `json:"tombstoned,omitempty"`
	Reserved     bool                 `json:"reserved,omitempty"`
}

// ProviderFamilyMigrationItem records one stable, reviewable migration step.
// CandidateFamilyIDs contain identities only and are safe for admin projection.
type ProviderFamilyMigrationItem struct {
	ID                 string             `json:"id"`
	Kind               string             `json:"kind"`
	Status             string             `json:"status"`
	Message            string             `json:"message,omitempty"`
	ModelID            string             `json:"modelId,omitempty"`
	InstanceID         ProviderInstanceID `json:"instanceId,omitempty"`
	CandidateFamilyIDs []ProviderFamilyID `json:"candidateFamilyIds,omitempty"`
	SelectedFamilyID   ProviderFamilyID   `json:"selectedFamilyId,omitempty"`
}

// ProviderFamilyMigration is a deterministic report plus the resumable state
// of the compatibility migration.
type ProviderFamilyMigration struct {
	Version   int                           `json:"version,omitempty"`
	Status    string                        `json:"status,omitempty"`
	Pending   bool                          `json:"pending,omitempty"`
	UpdatedAt time.Time                     `json:"updatedAt,omitempty"`
	Items     []ProviderFamilyMigrationItem `json:"items,omitempty"`
}

// ProviderFamilyOperation is the write-ahead journal used when a provider or
// config store and family state must be updated as one recoverable operation.
// Payload is deliberately opaque here; providers owns its meaning and replay.
type ProviderFamilyOperation struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Status    string    `json:"status"`
	Payload   string    `json:"payload,omitempty"`
	StartedAt time.Time `json:"startedAt,omitempty"`
}

// ProviderFamilyStateVersion is the schema version written by this build.
const ProviderFamilyStateVersion = 1

// ProviderFamilyState owns immutable family records and routing preferences.
// Instance-specific offering, account and credential facts remain elsewhere.
type ProviderFamilyState struct {
	Version                int                                     `json:"version"`
	Families               map[ProviderFamilyID]ProviderFamily     `json:"families"`
	InstanceFamilies       map[ProviderInstanceID]ProviderFamilyID `json:"instanceFamilies"`
	FamilyPrefixes         map[string]ProviderFamilyID             `json:"familyPrefixes"`
	DefaultProviderByModel map[string]ProviderFamilyID             `json:"defaultProviderByModel"`
	Migration              ProviderFamilyMigration                 `json:"migration,omitempty"`
	PendingOperation       *ProviderFamilyOperation                `json:"pendingOperation,omitempty"`
}

// NewProviderFamilyState returns an empty, current-version state with owned
// maps, ready for validation or persistence.
func NewProviderFamilyState() ProviderFamilyState {
	return ProviderFamilyState{
		Version:                ProviderFamilyStateVersion,
		Families:               map[ProviderFamilyID]ProviderFamily{},
		InstanceFamilies:       map[ProviderInstanceID]ProviderFamilyID{},
		FamilyPrefixes:         map[string]ProviderFamilyID{},
		DefaultProviderByModel: map[string]ProviderFamilyID{},
	}
}

// Clone returns a deep copy so callers cannot mutate state owned by a registry
// or store through a snapshot.
func (state ProviderFamilyState) Clone() ProviderFamilyState {
	clone := state
	clone.Families = make(map[ProviderFamilyID]ProviderFamily, len(state.Families))
	for id, family := range state.Families {
		clone.Families[id] = family
	}
	clone.InstanceFamilies = make(map[ProviderInstanceID]ProviderFamilyID, len(state.InstanceFamilies))
	for id, familyID := range state.InstanceFamilies {
		clone.InstanceFamilies[id] = familyID
	}
	clone.FamilyPrefixes = make(map[string]ProviderFamilyID, len(state.FamilyPrefixes))
	for prefix, familyID := range state.FamilyPrefixes {
		clone.FamilyPrefixes[prefix] = familyID
	}
	clone.DefaultProviderByModel = make(map[string]ProviderFamilyID, len(state.DefaultProviderByModel))
	for modelID, familyID := range state.DefaultProviderByModel {
		clone.DefaultProviderByModel[modelID] = familyID
	}
	clone.Migration.Items = append([]ProviderFamilyMigrationItem(nil), state.Migration.Items...)
	for index := range clone.Migration.Items {
		clone.Migration.Items[index].CandidateFamilyIDs = append([]ProviderFamilyID(nil), state.Migration.Items[index].CandidateFamilyIDs...)
	}
	if state.PendingOperation != nil {
		operation := *state.PendingOperation
		clone.PendingOperation = &operation
	}
	return clone
}

// Validate rejects corrupt or ambiguous family identity state. Default model
// availability is checked by the provider owner, which has offering data.
func (state ProviderFamilyState) Validate() error {
	if state.Version != ProviderFamilyStateVersion {
		return fmt.Errorf("unsupported provider family state version %d", state.Version)
	}
	if state.Families == nil || state.InstanceFamilies == nil || state.FamilyPrefixes == nil || state.DefaultProviderByModel == nil {
		return fmt.Errorf("provider family state maps must be initialized")
	}
	prefixOwners := map[string]ProviderFamilyID{}
	for id, family := range state.Families {
		if !id.Valid() || family.ID != id {
			return fmt.Errorf("invalid or mismatched provider family ID %q", id)
		}
		if strings.TrimSpace(family.Name) == "" {
			return fmt.Errorf("provider family %q has an empty name", id)
		}
		if !providerFamilyPrefixPattern.MatchString(family.Prefix) {
			return fmt.Errorf("provider family %q has invalid prefix %q", id, family.Prefix)
		}
		if owner, exists := prefixOwners[family.Prefix]; exists && owner != id {
			return fmt.Errorf("provider family prefix %q is reserved by both %q and %q", family.Prefix, owner, id)
		}
		prefixOwners[family.Prefix] = id
	}
	for prefix, id := range state.FamilyPrefixes {
		family, exists := state.Families[id]
		if !exists || family.Prefix != prefix {
			return fmt.Errorf("provider family prefix %q points to unknown or mismatched family %q", prefix, id)
		}
		if owner, exists := prefixOwners[prefix]; exists && owner != id {
			return fmt.Errorf("provider family prefix %q is reserved by both %q and %q", prefix, owner, id)
		}
		prefixOwners[prefix] = id
	}
	for instanceID, familyID := range state.InstanceFamilies {
		if !instanceID.Valid() {
			return fmt.Errorf("invalid provider instance ID %q in family membership", instanceID)
		}
		if _, exists := state.Families[familyID]; !exists {
			return fmt.Errorf("provider instance %q refers to unknown family %q", instanceID, familyID)
		}
	}
	for modelID, familyID := range state.DefaultProviderByModel {
		if strings.TrimSpace(modelID) == "" || modelID != strings.TrimSpace(modelID) {
			return fmt.Errorf("invalid raw model ID %q in family defaults", modelID)
		}
		if _, exists := state.Families[familyID]; !exists {
			return fmt.Errorf("raw model %q refers to unknown default family %q", modelID, familyID)
		}
	}
	if operation := state.PendingOperation; operation != nil && (strings.TrimSpace(operation.ID) == "" || strings.TrimSpace(operation.Kind) == "") {
		return fmt.Errorf("pending provider family operation must have an ID and kind")
	}
	return nil
}

// SortedFamilies returns all family records in stable ID order, including
// tombstones so their reserved namespaces remain visible to administrators.
func (state ProviderFamilyState) SortedFamilies() []ProviderFamily {
	ids := make([]ProviderFamilyID, 0, len(state.Families))
	for id := range state.Families {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]ProviderFamily, 0, len(ids))
	for _, id := range ids {
		out = append(out, state.Families[id])
	}
	return out
}

// ProviderFamilyOffering is a selectable family/model projection. Child
// ModelOffering rows remain authoritative for provider-specific state.
type ProviderFamilyOffering struct {
	FamilyID      ProviderFamilyID `json:"familyId"`
	FamilyName    string           `json:"familyName"`
	Prefix        string           `json:"prefix"`
	ModelID       string           `json:"modelId"`
	QualifiedID   string           `json:"qualifiedId"`
	InstanceCount int              `json:"instanceCount"`
	EligibleCount int              `json:"eligibleCount"`
	Availability  string           `json:"availability"`
	AccessSummary string           `json:"accessSummary,omitempty"`
	CostSummary   string           `json:"costSummary,omitempty"`
	Instances     []ModelOffering  `json:"instances"`
}
