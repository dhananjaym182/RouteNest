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
	if refErr != nil || pin.active() {
		return requested, "", false, nil
	}
	reason = dispatchBlockReason(bare, false)
	if reason == "" {
		return requested, "", false, nil
	}
	for _, candidate := range dispatchFallbackCandidates(bare) {
		if candidate == requested || candidate == bare {
			continue
		}
		if _, ok := comboCatalog.FindCombo(candidate); ok {
			continue
		}
		cBare, cPin, cErr := ResolveModelReference(candidate)
		if cErr != nil {
			continue
		}
		if dispatchBlockReason(cBare, cPin.active()) != "" {
			continue
		}
		return candidate, reason, true, nil
	}
	return requested, reason, false, dispatchBlockError(requested, reason)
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

// dispatchFallbackCandidates expands the configured fallback chain, resolving
// the "free" alias to the built-in free chain and dropping duplicates.
func dispatchFallbackCandidates(bare string) []string {
	chain := ModelFallbackChain(bare)
	out := make([]string, 0, len(chain)+len(FreeModelChain))
	seen := make(map[string]bool, len(chain)+len(FreeModelChain))
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range chain {
		if id == "free" {
			for _, free := range FreeModelChain {
				add(free)
			}
			continue
		}
		add(id)
	}
	return out
}

func dispatchBlockError(requested, reason string) error {
	switch reason {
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
