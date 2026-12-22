package domain

// ModelOffering is one Provider Instance's route to a logical model. It is a
// read model during migration; existing persistence remains domain.Model.
type ModelOffering struct {
	ProviderID      ProviderInstanceID `json:"providerId"`
	ModelID         string             `json:"modelId"`
	UpstreamModelID string             `json:"upstreamModelId"`
	Access          AccessClass        `json:"access"`
	// Cost is the instance-scoped legacy pricing signal. It is copied for
	// projection only; family summaries never replace this child fact.
	Cost              string   `json:"cost,omitempty"`
	AllowanceVerified bool     `json:"allowanceVerified"`
	TierSignal        string   `json:"tierSignal,omitempty"`
	TierDecidedAt     int64    `json:"tierDecidedAt,omitempty"`
	ProviderEnabled   bool     `json:"providerEnabled"`
	Status            string   `json:"status,omitempty"`
	Disabled          bool     `json:"disabled,omitempty"`
	Delisted          bool     `json:"delisted,omitempty"`
	Manual            bool     `json:"manual,omitempty"`
	Custom            bool     `json:"custom,omitempty"`
	Context           int      `json:"context,omitempty"`
	Output            int      `json:"output,omitempty"`
	MetaLocked        bool     `json:"metaLocked,omitempty"`
	ThinkingLevels    []string `json:"thinkingLevels,omitempty"`
	ThinkingDeclared  bool     `json:"-"`
	InputModalities   []string `json:"inputModalities,omitempty"`
	OutputModalities  []string `json:"outputModalities,omitempty"`
	// ProviderPolicy is the administrator's Free-only setting for the provider
	// that owns this route. It is read when the route is checked and is not
	// stored per model, so changing it needs no re-sync. Empty means detect.
	ProviderPolicy ProviderAccessPolicy `json:"providerAccessPolicy,omitempty"`
}

func (offering ModelOffering) Key() OfferingKey {
	return OfferingKey{ProviderID: offering.ProviderID, ModelID: offering.ModelID}
}

// FreeOnlyDecision applies the administrator's choices to this route: a tier
// set by hand on the model, then the provider's Free-only setting, then the
// model's detected access class. Only TierSignal "manual" counts as a hand-set
// tier; the Manual and Custom flags describe how the model entered the catalog.
func (offering ModelOffering) FreeOnlyDecision() FreeOnlyDecision {
	return DecideFreeOnly(offering.Access, offering.AllowanceVerified, offering.TierSignal == "manual", offering.ProviderPolicy)
}

func (offering ModelOffering) FreeOnlyEligible() bool {
	return offering.FreeOnlyDecision().Eligible
}

// CapabilityEvidenceClass records where a capability value came from. A value
// present in a registry or discovery response is not automatically verified.
type CapabilityEvidenceClass string

const (
	CapabilityEvidenceVerified CapabilityEvidenceClass = "verified"
	CapabilityEvidenceDeclared CapabilityEvidenceClass = "declared"
	CapabilityEvidenceManual   CapabilityEvidenceClass = "manual"
	CapabilityEvidenceUnknown  CapabilityEvidenceClass = "unknown"
)

// CapabilityFact is one read-only capability value and its provenance. EvidenceAt
// is Unix seconds and is populated only where the source actually records a time.
type CapabilityFact struct {
	Values     []string                `json:"values,omitempty"`
	Value      string                  `json:"value,omitempty"`
	Limit      int                     `json:"limit,omitempty"`
	Evidence   CapabilityEvidenceClass `json:"evidence"`
	EvidenceAt int64                   `json:"evidenceAt,omitempty"`
}

// ModelCapabilityEvidence is the administrative evidence projection for one
// provider-scoped model offering. It does not alter routing or free-only policy.
type ModelCapabilityEvidence struct {
	InputModalities  CapabilityFact `json:"inputModalities"`
	OutputModalities CapabilityFact `json:"outputModalities"`
	ThinkingLevels   CapabilityFact `json:"thinkingLevels"`
	ContextLimit     CapabilityFact `json:"contextLimit"`
	OutputLimit      CapabilityFact `json:"outputLimit"`
	ToolUse          CapabilityFact `json:"toolUse"`
	Access           CapabilityFact `json:"access"`
}

// CapabilityEvidence classifies existing metadata conservatively:
//   - modalities and administrator-set thinking values are Manual. Catalog
//     thinking levels are Declared until verified by a provider;
//   - context/output limits are Manual when locked by an administrator,
//     otherwise Declared (registry/seed/default metadata, not runtime proof);
//   - access is Verified only with an explicit allowance verification signal,
//     Manual for an administrator-set tier, Declared for detected tier signals,
//     and Unknown otherwise. Tool-use support has no reliable source, so it stays
//     Unknown rather than being guessed.
func (offering ModelOffering) CapabilityEvidence() ModelCapabilityEvidence {
	manualValues := func(values []string) CapabilityFact {
		if len(values) == 0 {
			return CapabilityFact{Evidence: CapabilityEvidenceUnknown}
		}
		return CapabilityFact{Values: append([]string(nil), values...), Evidence: CapabilityEvidenceManual}
	}
	limit := func(value int) CapabilityFact {
		if value <= 0 {
			return CapabilityFact{Evidence: CapabilityEvidenceUnknown}
		}
		evidence := CapabilityEvidenceDeclared
		if offering.MetaLocked {
			evidence = CapabilityEvidenceManual
		}
		return CapabilityFact{Limit: value, Evidence: evidence}
	}
	access := CapabilityFact{Evidence: CapabilityEvidenceUnknown}
	if offering.Access != "" && offering.Access != AccessUnknown {
		access.Value = string(offering.Access)
		switch {
		case offering.TierSignal == "manual":
			access.Evidence = CapabilityEvidenceManual
		case offering.AllowanceVerified:
			access.Evidence = CapabilityEvidenceVerified
		case offering.TierSignal != "":
			access.Evidence = CapabilityEvidenceDeclared
		}
		if access.Evidence != CapabilityEvidenceUnknown && offering.TierDecidedAt > 0 {
			access.EvidenceAt = offering.TierDecidedAt
		}
	}
	thinking := manualValues(offering.ThinkingLevels)
	if offering.ThinkingDeclared && len(thinking.Values) > 0 {
		thinking.Evidence = CapabilityEvidenceDeclared
	}
	return ModelCapabilityEvidence{
		InputModalities:  manualValues(offering.InputModalities),
		OutputModalities: manualValues(offering.OutputModalities),
		ThinkingLevels:   thinking,
		ContextLimit:     limit(offering.Context),
		OutputLimit:      limit(offering.Output),
		ToolUse:          CapabilityFact{Evidence: CapabilityEvidenceUnknown},
		Access:           access,
	}
}
