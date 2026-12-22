package routing

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"routenest/internal/config"
	"routenest/internal/domain"
)

// Preview request/response codes are stable for administrator clients. They
// never carry provider secrets or credential material.
const (
	PreviewInvalidModel        = "invalid_model"
	PreviewModelRejected       = "model_rejected"
	PreviewModelDisabled       = "model_disabled"
	PreviewComboDisabled       = "combo_disabled"
	PreviewProviderPinInvalid  = "provider_pin_invalid"
	PreviewProviderPinAmbig    = "provider_pin_ambiguous"
	PreviewProviderPinConflict = "provider_pin_conflict"
	PreviewProviderPinCombo    = "provider_pin_with_combo"
	PreviewStateUnavailable    = "state_unavailable"
)

// PreviewError is a bounded, typed preview failure. Message is safe to return
// to an authenticated administrator; internally detailed causes are logged by
// the HTTP adapter instead of being copied into the response.
type PreviewError struct {
	Code    string
	Message string
	// Cause is for server-side logging only and must never be serialized.
	Cause error `json:"-"`
}

func (e *PreviewError) Error() string { return e.Message }

func (e *PreviewError) Unwrap() error { return e.Cause }

func previewError(code, message string) *PreviewError {
	return &PreviewError{Code: code, Message: message}
}

type PreviewOptions struct {
	ModelID                 string
	ProviderPin             string
	OnlyFree                *bool
	IncludeCredentialCounts bool
	Now                     time.Time
}

type PreviewPolicy struct {
	Strategy                  string            `json:"strategy"`
	DispatchMode              string            `json:"dispatchMode"`
	OnlyFree                  bool              `json:"onlyFree"`
	ModelScope                config.ModelScope `json:"modelScope"`
	OnlyFreeSource            string            `json:"onlyFreeSource"`
	Mode                      string            `json:"mode"`
	Pinned                    bool              `json:"pinned"`
	Pin                       string            `json:"pin,omitempty"`
	SessionAffinityConfigured bool              `json:"sessionAffinityConfigured"`
	SessionAffinityApplied    bool              `json:"sessionAffinityApplied"`
	CredentialCountsVisible   bool              `json:"credentialCountsVisible"`
}

type PreviewCombo struct {
	ID                       string `json:"id"`
	Name                     string `json:"name,omitempty"`
	Enabled                  bool   `json:"enabled"`
	EmergencyFallback        bool   `json:"emergencyFallback"`
	EmergencyFallbackComboID string `json:"emergencyFallbackComboId,omitempty"`
	EntryCount               int    `json:"entryCount"`
}

type PreviewQuality struct {
	HasSamples   bool    `json:"hasSamples"`
	SuccessRate  float64 `json:"successRate,omitempty"`
	AvgLatencyMS float64 `json:"avgLatencyMS,omitempty"`
}

type PreviewEgress struct {
	Mode     string `json:"mode,omitempty"`
	Source   string `json:"source,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
}

type PreviewCandidate struct {
	Order             int            `json:"order"`
	Group             int            `json:"group"`
	ProviderID        string         `json:"providerId"`
	ProviderName      string         `json:"providerName"`
	AdapterID         string         `json:"adapterId,omitempty"`
	ModelID           string         `json:"modelId"`
	UpstreamModelID   string         `json:"upstreamModelId"`
	Access            string         `json:"access"`
	AllowanceVerified bool           `json:"allowanceVerified"`
	FreeOnlyEligible  bool           `json:"freeOnlyEligible"`
	FreeOnlyBasis     string         `json:"freeOnlyBasis"`
	Pinned            bool           `json:"pinned"`
	CredentialCount   *int           `json:"credentialCount,omitempty"`
	Priority          int            `json:"priority"`
	Weight            int            `json:"weight"`
	Quality           PreviewQuality `json:"quality"`
	Egress            PreviewEgress  `json:"egress"`
}

type PreviewExclusion struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
	Reason     string `json:"reason"`
}

type PreviewOfferingKey struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
}

type PreviewEvidence struct {
	Observations    []domain.AvailabilityObservation `json:"observations"`
	BudgetExhausted []PreviewOfferingKey             `json:"budgetExhausted"`
}

type PreviewState struct {
	CapturedAt             time.Time                 `json:"capturedAt"`
	PlanningStateAvailable bool                      `json:"planningStateAvailable"`
	RuntimeState           domain.RuntimeStateHealth `json:"runtimeState"`
}

type PreviewResult struct {
	RequestedModel string             `json:"requestedModel"`
	ClientModel    string             `json:"clientModel"`
	ResolvedModel  string             `json:"resolvedModel,omitempty"`
	AliasApplied   bool               `json:"aliasApplied"`
	Combo          *PreviewCombo      `json:"combo,omitempty"`
	Policy         PreviewPolicy      `json:"policy"`
	Candidates     []PreviewCandidate `json:"candidates"`
	Selected       *PreviewCandidate  `json:"selected,omitempty"`
	Excluded       []PreviewExclusion `json:"excluded"`
	Evidence       PreviewEvidence    `json:"evidence"`
	State          PreviewState       `json:"state"`
	Limitations    []string           `json:"limitations"`
}

func previewInputValid(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// PreviewPlan computes the current server-authoritative candidate plan with the
// same snapshot and planning functions used by unified dispatch. It performs no
// upstream calls and no durable writes.
func PreviewPlan(options PreviewOptions) (PreviewResult, error) {
	model := strings.TrimSpace(options.ModelID)
	providerPin := strings.TrimSpace(options.ProviderPin)
	if model == "" || len(model) > 256 || !previewInputValid(model) {
		return PreviewResult{}, previewError(PreviewInvalidModel, "model must be a non-empty model reference")
	}
	if len(providerPin) > 256 || !previewInputValid(providerPin) {
		return PreviewResult{}, previewError(PreviewProviderPinInvalid, "provider pin is invalid")
	}
	if ConfigProvider == nil {
		return PreviewResult{}, previewError(PreviewStateUnavailable, "routing planning state is unavailable")
	}
	cfg := liveConfig()
	now := options.Now
	if now.IsZero() {
		now = time.Now()
	}

	if providerPin != "" {
		if _, ok := comboCatalog.FindCombo(model); ok {
			return PreviewResult{}, previewError(PreviewProviderPinCombo, "a provider pin cannot be combined with a model combo")
		}
		if _, refPin, err := ResolveModelReference(model); err == nil && refPin.active() && !refPin.Defaulted {
			return PreviewResult{}, previewError(PreviewProviderPinConflict, "the model reference already contains a provider pin")
		}
	}

	var pin CandidatePin
	clientModel := model
	if providerPin != "" {
		resolved, err := ResolveProviderPin(providerPin)
		if err != nil {
			code := PreviewProviderPinInvalid
			if strings.Contains(strings.ToLower(err.Error()), "ambiguous") {
				code = PreviewProviderPinAmbig
			}
			return PreviewResult{}, previewError(code, err.Error())
		}
		prefix := cfg.ProviderModelPrefix(string(resolved.ProviderID))
		switch {
		case prefix != "":
			clientModel = prefix + "/" + model
		case !strings.Contains(model, "@"):
			// Providers added after startup may not have a compact namespace yet.
			// The legacy stable-ID pin is still a production model reference.
			clientModel = model + "@" + string(resolved.ProviderID)
		default:
			return PreviewResult{}, previewError(PreviewProviderPinConflict, "the model reference already contains an @ pin")
		}
		pin = resolved
	}

	clientResolved, reject := ResolveClientModel(clientModel)
	if reject != "" {
		if strings.Contains(strings.ToLower(reject), "collides with a built-in provider instance") {
			return PreviewResult{}, previewError(PreviewStateUnavailable, "routing planning state is unavailable")
		}
		return PreviewResult{}, previewError(PreviewModelRejected, reject)
	}

	combo, isCombo := comboCatalog.FindCombo(clientResolved)
	if isCombo {
		if !combo.Enabled {
			return PreviewResult{}, previewError(PreviewComboDisabled, fmt.Sprintf("model combo %q is disabled", combo.ID))
		}
	} else if IsModelDisabled(clientResolved) {
		return PreviewResult{}, previewError(PreviewModelDisabled, fmt.Sprintf("model %q is disabled", clientResolved))
	}

	resolvedModel := clientResolved
	effectivePin := pin
	if !isCombo {
		bare, refPin, err := ResolveModelReference(clientResolved)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "collides with a built-in provider instance") {
				return PreviewResult{}, &PreviewError{Code: PreviewStateUnavailable, Message: "routing planning state is unavailable", Cause: err}
			}
			return PreviewResult{}, previewError(PreviewInvalidModel, err.Error())
		}
		resolvedModel = bare
		if refPin.active() {
			if effectivePin.active() && !refPin.Defaulted &&
				(effectivePin.ProviderID != refPin.ProviderID || effectivePin.FamilyID != refPin.FamilyID) {
				return PreviewResult{}, previewError(PreviewProviderPinConflict, "the model reference conflicts with the provider pin")
			}
			if !effectivePin.active() || !refPin.Defaulted {
				effectivePin = refPin
			}
		}
	}

	scope := cfg.EffectiveModelScope()
	scopeSource := "configuration"
	if options.OnlyFree != nil {
		if *options.OnlyFree {
			scope = config.ModelScopeFree
		} else {
			scope = config.ModelScopeAll
		}
		scopeSource = "preview_override"
	}
	onlyFree := scope == config.ModelScopeFree

	snapshotOptions := SnapshotOptions{
		ModelID: clientResolved, OnlyFree: onlyFree, Scope: scope, Strategy: cfg.Strategy,
		Pin: pin, Now: now, ReadOnly: true,
	}
	input, capture, err := buildCandidateSnapshot(snapshotOptions)
	if err != nil {
		return PreviewResult{}, &PreviewError{Code: PreviewStateUnavailable, Message: "routing planning state is unavailable", Cause: err}
	}

	var plan CandidatePlan
	if isCombo {
		plan, err = planComboFromInput(input, combo)
	} else if effectivePin.active() && !effectivePin.Defaulted {
		plan = planFromInput(input, nil)
	} else {
		plan = planFromInput(input, ModelFallbackChain(clientResolved))
	}
	if err != nil {
		return PreviewResult{}, &PreviewError{Code: PreviewStateUnavailable, Message: "routing planning state is unavailable", Cause: err}
	}
	capture = filterPreviewEvidence(capture, plan, resolvedModel)

	policy := PreviewPolicy{
		Strategy: cfg.Strategy, DispatchMode: string(cfg.DispatchMode),
		OnlyFree: onlyFree, ModelScope: scope, OnlyFreeSource: scopeSource,
		Pinned:                    effectivePin.active() && !effectivePin.Defaulted,
		SessionAffinityConfigured: cfg.SessionAffinity.Enabled,
		SessionAffinityApplied:    false,
		CredentialCountsVisible:   options.IncludeCredentialCounts,
	}
	if effectivePin.ProviderID != "" {
		policy.Pin = string(effectivePin.ProviderID)
	}
	if isCombo {
		policy.Mode = "combo"
	} else if effectivePin.active() && !effectivePin.Defaulted {
		policy.Mode = "single"
	} else {
		policy.Mode = "fallback_chain"
	}

	result := PreviewResult{
		RequestedModel: model,
		ClientModel:    clientResolved,
		ResolvedModel:  resolvedModel,
		AliasApplied:   clientResolved != model && providerPin == "",
		Policy:         policy,
		Candidates:     previewCandidates(plan.Candidates, options.IncludeCredentialCounts),
		Excluded:       previewExclusions(plan.Excluded),
		Evidence:       previewEvidence(capture, options.IncludeCredentialCounts),
		State: PreviewState{
			CapturedAt:             input.Now.UTC(),
			PlanningStateAvailable: true,
			RuntimeState:           capture.RuntimeState,
		},
		Limitations: previewLimitations(cfg, capture, options),
	}
	if isCombo {
		result.Combo = &PreviewCombo{
			ID: combo.ID, Name: combo.Name, Enabled: combo.Enabled,
			EmergencyFallback: combo.EmergencyFallback, EmergencyFallbackComboID: combo.EmergencyFallbackComboID,
			EntryCount: len(combo.Entries),
		}
	}
	if len(result.Candidates) > 0 {
		selected := result.Candidates[0]
		result.Selected = &selected
	}
	if result.Candidates == nil {
		result.Candidates = []PreviewCandidate{}
	}
	if result.Excluded == nil {
		result.Excluded = []PreviewExclusion{}
	}
	if result.Evidence.Observations == nil {
		result.Evidence.Observations = []domain.AvailabilityObservation{}
	}
	if result.Evidence.BudgetExhausted == nil {
		result.Evidence.BudgetExhausted = []PreviewOfferingKey{}
	}
	return result, nil
}

func previewCandidates(candidates []Candidate, includeCredentialCounts bool) []PreviewCandidate {
	out := make([]PreviewCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		freeOnly := candidate.Offering.FreeOnlyDecision()
		entry := PreviewCandidate{
			Order: candidate.Order, Group: candidate.Group,
			ProviderID: string(candidate.ProviderID), ProviderName: candidate.ProviderName,
			AdapterID: candidate.AdapterID, ModelID: candidate.ModelID, UpstreamModelID: candidate.UpstreamModelID,
			Access: string(candidate.Access), AllowanceVerified: candidate.Offering.AllowanceVerified,
			FreeOnlyEligible: freeOnly.Eligible, FreeOnlyBasis: string(freeOnly.Basis),
			Pinned: candidate.Pinned, Priority: candidate.Signals.Priority, Weight: candidate.Signals.Weight,
			Quality: PreviewQuality{
				HasSamples: candidate.Signals.Quality.HasSamples, SuccessRate: candidate.Signals.Quality.SuccessRate,
				AvgLatencyMS: candidate.Signals.Quality.AvgLatencyMS,
			},
			Egress: PreviewEgress{
				Mode: string(candidate.Egress.Mode), Source: candidate.Egress.Source, Endpoint: candidate.Egress.Endpoint,
			},
		}
		if includeCredentialCounts {
			count := len(candidate.Credentials)
			entry.CredentialCount = &count
		}
		out = append(out, entry)
	}
	return out
}

func previewExclusions(exclusions []CandidateExclusion) []PreviewExclusion {
	out := make([]PreviewExclusion, 0, len(exclusions))
	for _, exclusion := range exclusions {
		out = append(out, PreviewExclusion{
			ProviderID: string(exclusion.ProviderID), ModelID: exclusion.ModelID, Reason: string(exclusion.Reason),
		})
	}
	return out
}

func filterPreviewEvidence(capture snapshotCapture, plan CandidatePlan, resolvedModel string) snapshotCapture {
	providers := make(map[domain.ProviderInstanceID]bool)
	models := make(map[string]bool)
	if resolvedModel != "" {
		models[resolvedModel] = true
	}
	for _, candidate := range plan.Candidates {
		providers[candidate.ProviderID] = true
		models[candidate.ModelID] = true
	}
	for _, exclusion := range plan.Excluded {
		providers[exclusion.ProviderID] = true
		models[exclusion.ModelID] = true
	}
	observations := make([]domain.AvailabilityObservation, 0, len(capture.Observations))
	for _, observation := range capture.Observations {
		if !providers[observation.Scope.ProviderID] {
			continue
		}
		if observation.Scope.ModelID != "" && !models[observation.Scope.ModelID] {
			continue
		}
		observations = append(observations, observation)
	}
	budgets := make(map[domain.OfferingKey]bool)
	for key, exhausted := range capture.BudgetExhausted {
		if exhausted && providers[key.ProviderID] && models[key.ModelID] {
			budgets[key] = true
		}
	}
	return snapshotCapture{Observations: observations, BudgetExhausted: budgets, RuntimeState: capture.RuntimeState}
}

func previewEvidence(capture snapshotCapture, includeCredentialIdentities bool) PreviewEvidence {
	observations := make([]domain.AvailabilityObservation, 0, len(capture.Observations))
	for _, observation := range capture.Observations {
		observation.Scope.CredentialID = ""
		observations = append(observations, observation)
	}
	if includeCredentialIdentities {
		observations = append([]domain.AvailabilityObservation(nil), capture.Observations...)
	}
	keys := make([]domain.OfferingKey, 0, len(capture.BudgetExhausted))
	for key := range capture.BudgetExhausted {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].ProviderID != keys[j].ProviderID {
			return keys[i].ProviderID < keys[j].ProviderID
		}
		return keys[i].ModelID < keys[j].ModelID
	})
	budgets := make([]PreviewOfferingKey, 0, len(keys))
	for _, key := range keys {
		budgets = append(budgets, PreviewOfferingKey{ProviderID: string(key.ProviderID), ModelID: key.ModelID})
	}
	return PreviewEvidence{
		Observations:    observations,
		BudgetExhausted: budgets,
	}
}

func previewLimitations(cfg *config.Proxy, capture snapshotCapture, options PreviewOptions) []string {
	out := []string{"read_only", "not_a_guarantee", "conditions_may_change"}
	if cfg.SessionAffinity.Enabled {
		out = append(out, "session_affinity_not_applied")
	}
	if cfg.DispatchMode != config.DispatchModeEnforce {
		out = append(out, "dispatch_mode_not_enforced")
	}
	if options.OnlyFree != nil {
		out = append(out, "free_only_preview_override")
	}
	if !capture.RuntimeState.Ready || capture.RuntimeState.Degraded || capture.RuntimeState.Stale {
		out = append(out, "runtime_state_degraded")
	}
	if !options.IncludeCredentialCounts {
		out = append(out, "credentials_hidden")
	}
	return out
}
