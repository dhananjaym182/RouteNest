package domain

import "time"

// ComboEntry is one ordered entry in a model combo.
type ComboEntry struct {
	Model    string `json:"model"`
	Disabled bool   `json:"disabled,omitempty"`
	// ProviderFamilyID pins this entry to one explicit provider family. It is
	// additive so old source/provider instance pins remain readable unchanged.
	ProviderFamilyID ProviderFamilyID `json:"providerFamilyId,omitempty"`
	// Source pins an upstream: "", "cline", "zen", or "provider".
	Source string `json:"source,omitempty"`
	// Provider is the target custom provider when Source == "provider".
	Provider string `json:"provider,omitempty"`
}

// ModelCombo is a named, ordered, enableable model combo.
type ModelCombo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
	Enabled     bool   `json:"enabled"`
	// Managed marks a system-owned combo whose ID/lifecycle are reserved while
	// its ordered entries remain operator-editable.
	Managed           bool `json:"managed,omitempty"`
	EmergencyFallback bool `json:"emergencyFallback,omitempty"`
	// EmergencyFallbackComboID selects an explicit ordered combo to run only
	// after every entry in this combo fails. The legacy bool alone never opens a
	// hidden global/free-model fallback path.
	EmergencyFallbackComboID string       `json:"emergencyFallbackComboId,omitempty"`
	Entries                  []ComboEntry `json:"entries"`
	// Revision is an optimistic-concurrency token. UpsertCombo and combo toggle/
	// prune operations increment it; clients may send the revision they loaded so
	// a stale save is rejected instead of overwriting a newer edit. A zero
	// revision is accepted as a legacy/no-check request for backward compatibility.
	Revision  int       `json:"revision,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}
