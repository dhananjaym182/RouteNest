package routing

import (
	"fmt"
	"strings"

	"routenest/internal/config"
	"routenest/internal/zen"
)

// DispatchTarget resolves which model should serve a request whose requested
// model cannot be dispatched under the current policy (disabled by the
// administrator, outside the free/paid scope, or a paid OpenCode model that
// cannot be proxied). It walks the configured fallback chain and returns the
// first candidate that is enabled and in scope, so the request degrades like
// any other upstream failure instead of failing at ingress.
//
// Explicit provider references (pinned models and named combos) are never
// rewritten: the client named an exact target. They return unchanged and keep
// their existing errors.
//
// A *defaulted* family selection is not an explicit reference: the client asked
// for a bare model id and the family default only guessed which provider serves
// it. When that provider no longer offers the model (a delisted or now-paid
// catalogue entry is the common case) the request degrades to the fallback
// chain instead of failing with a provider-specific error.
//
// The second return value is a short reason for logging when the model was
// replaced. An error is returned only when the requested model is unusable and
// no eligible fallback exists.
func DispatchTarget(requested string) (model string, reason string, replaced bool, err error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return requested, "", false, nil
	}
	if _, ok := comboCatalog.FindCombo(requested); ok {
		return requested, "", false, nil
	}
	bare, pin, refErr := ResolveModelReference(requested)
	if explicitPin(pin) {
		return requested, "", false, nil
	}
	if refErr != nil {
		// A model that providers still list but cannot pin to one family is an
		// ambiguity, not a wrong model name: fail closed as before. A model no
		// provider lists at all is simply the wrong model for this gateway, so
		// it degrades to the fallback chain.
		if bare == "" || modelOfferedByAnyProvider(bare) {
			return requested, "", false, nil
		}
		reason = blockReasonUnresolvable
	} else {
		reason = dispatchBlockReason(bare, false)
		if reason == "" {
			reason = defaultedPinBlockReason(pin, bare)
		}
	}
	if reason == "" {
		return requested, "", false, nil
	}
	for _, candidate := range dispatchFallbackCandidates(bare) {
		if candidate == requested || candidate == bare {
			continue
		}
		// The "free" alias is the built-in free fallback chain, not a named
		// route that owns its own order: it is a legitimate last resort, but
		// only while its route is enabled.
		if combo, ok := comboCatalog.FindCombo(candidate); ok {
			if candidate != "free" || !combo.Enabled {
				continue
			}
		}
		cBare, cPin, cErr := ResolveModelReference(candidate)
		if cErr != nil {
			continue
		}
		if dispatchBlockReason(cBare, explicitPin(cPin)) != "" || defaultedPinBlockReason(cPin, cBare) != "" {
			continue
		}
		return candidate, reason, true, nil
	}
	if refErr != nil {
		// An unknown/unresolvable model must never block the request: fall back
		// to the configured default model, then the built-in free alias, before
		// giving up.
		for _, candidate := range []string{DefaultModel(), "free"} {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" || candidate == requested {
				continue
			}
			cBare, cPin, cErr := ResolveModelReference(candidate)
			if cErr != nil {
				continue
			}
			if dispatchBlockReason(cBare, explicitPin(cPin)) != "" || defaultedPinBlockReason(cPin, cBare) != "" {
				continue
			}
			return candidate, reason, true, nil
		}
		return requested, reason, false, refErr
	}
	return requested, reason, false, dispatchBlockError(requested, reason)
}

// explicitPin reports whether the reference names one exact provider. A
// defaulted family selection is only a guess and may still fall back.
func explicitPin(pin CandidatePin) bool {
	return pin.active() && !pin.Defaulted
}

// defaultedPinBlockReason classifies a bare model whose provider came from the
// family default rather than from the client. The OpenCode family is backed by
// a separate free catalogue, so a model that catalogue no longer lists (or now
// prices) cannot be served by the guessed pin even though the family still
// records it. Such a request degrades to the fallback chain instead of failing
// with a provider-specific "not an available free OpenCode model" error.
func defaultedPinBlockReason(pin CandidatePin, bare string) string {
	if !pin.Defaulted || pin.FamilyID != "opencode" {
		return ""
	}
	if zm, ok := zen.ResolveInfo(bare); ok && zen.IsFreeModel(zm) {
		return ""
	}
	return "zen-paid"
}

// modelOfferedByAnyProvider reports whether any configured provider offering
// still lists the model id (enabled or not). It separates an ambiguous bare
// model from a model name that no provider knows at all.
func modelOfferedByAnyProvider(modelID string) bool {
	if modelID == "" {
		return true
	}
	offerings, err := ModelOfferings()
	if err != nil {
		return true
	}
	for _, offering := range offerings {
		if offering.ModelID == modelID {
			return true
		}
	}
	return false
}

// dispatchBlockReason classifies why a model cannot be dispatched. Pinned
// references skip the OpenCode check: their provider owns the upstream choice.
func dispatchBlockReason(bare string, pinned bool) string {
	scope := liveConfig().EffectiveModelScope()
	switch {
	case IsModelDisabled(bare):
		return "disabled"
	case !ModelScopeEligible(bare) && !hasOfferingInScope(bare, scope):
		// A provider-scoped offering can qualify even when the shared catalog
		// entry does not: the planner checks the offering, not the bare name.
		return "scope"
	case !pinned && zen.RouteModel(bare) == "reject" && !hasNonZenOffering(bare):
		return "zen-paid"
	}
	return ""
}

// hasOfferingInScope reports whether an enabled provider offering of the model
// is allowed under the scope.
func hasOfferingInScope(modelID string, scope config.ModelScope) bool {
	offerings, err := ModelOfferings()
	if err != nil {
		return false
	}
	for _, offering := range offerings {
		if offering.ModelID != modelID || !offering.ProviderEnabled || offering.Disabled || offering.Delisted ||
			(offering.Status != "" && offering.Status != "active") {
			continue
		}
		if offeringScopeAllows(scope, offering) {
			return true
		}
	}
	return false
}

// hasNonZenOffering reports whether a non-OpenCode provider serves the model,
// which makes a same-ID clash with a paid OpenCode model routable.
func hasNonZenOffering(modelID string) bool {
	offerings, err := ModelOfferings()
	if err != nil {
		return false
	}
	for _, offering := range offerings {
		if offering.ModelID != modelID || offering.ProviderID == "opencode" || offering.ProviderID == "cline" ||
			!offering.ProviderEnabled || offering.Disabled || offering.Delisted ||
			(offering.Status != "" && offering.Status != "active") {
			continue
		}
		return true
	}
	return false
}

// dispatchFallbackCandidates returns the configured fallback references without
// expanding compatibility aliases into hidden model chains. Named combos own
// their explicit order and are dispatched separately.
func dispatchFallbackCandidates(bare string) []string {
	chain := ModelFallbackChain(bare)
	out := make([]string, 0, len(chain))
	seen := make(map[string]bool, len(chain))
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range chain {
		add(id)
	}
	return out
}

const blockReasonUnresolvable = "unresolvable"

func dispatchBlockError(requested, reason string) error {
	switch reason {
	case blockReasonUnresolvable:
		return fmt.Errorf("model %q is not offered by any configured provider and no fallback model is available", requested)
	case "disabled":
		return fmt.Errorf("model %q is disabled and no fallback model is available", requested)
	case "scope":
		if msg := ScopeRejection(requested); msg != "" {
			return fmt.Errorf("%s; no fallback model is available", msg)
		}
		return fmt.Errorf("model %q is outside the current model scope and no fallback model is available", requested)
	case "zen-paid":
		return fmt.Errorf("model %q is a paid opencode model and no fallback model is available; only free opencode models are proxied", requested)
	}
	return fmt.Errorf("model %q is unavailable and no fallback model is available", requested)
}
