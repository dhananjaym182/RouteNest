package routing

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"routenest/internal/accounts"
	"routenest/internal/domain"
	"routenest/internal/egress"
	"routenest/internal/providers"
	"routenest/internal/zen"
)

func CallClineAPI(params map[string]any, stream bool) (*http.Response, *domain.Account, error) {
	model, _ := params["model"].(string)
	delete(params, ServedByParam)
	delete(params, ProviderNameParam)
	delete(params, providers.ProviderIDParam)

	bare, pin, refErr := ResolveModelReference(model)
	if refErr != nil {
		if legacyBare, legacyPin := providers.SplitPin(model); legacyPin != "" && liveConfig().OnlyFree && !ModelFreeOnlyEligible(legacyBare) {
			return nil, nil, fmt.Errorf("model %q is not eligible while onlyFree is enabled (%s)", model, FreeOnlyRefusalDetail(legacyBare))
		}
		return nil, nil, refErr
	}
	if model == "free" {
		return CallFreeClineAPI(params, stream)
	}
	if pin.active() {
		if liveConfig().OnlyFree && !ModelFreeOnlyEligible(model) {
			return nil, nil, fmt.Errorf("model %q is not eligible while onlyFree is enabled (%s)", model, FreeOnlyRefusalDetail(model))
		}
		params["model"] = bare
		if pin.FamilyID != "" {
			if pin.FamilyID == "cline" {
				resp, acc, err := callPinnedClineModel(params, stream, bare)
				if cause, stopped := egress.StopCause(err); stopped {
					return nil, acc, cause
				}
				return resp, acc, err
			}
			if pin.FamilyID == "opencode" {
				if !zen.GetConfig().Enabled {
					return nil, nil, &FreeModelUnavailableError{Message: "pinned OpenCode provider is disabled"}
				}
				zm, ok := zen.ResolveInfo(bare)
				if !ok || !zen.IsFreeModel(zm) {
					return nil, nil, &FreeModelUnavailableError{Message: fmt.Sprintf("model %q is not an available free OpenCode model", bare)}
				}
				resp, err := zen.Call(params, stream)
				return resp, nil, err
			}
			params[ServedByParam] = zen.UpstreamProvider
			resp, perr, attempted, provName := providers.CallFamilyAPI(params, stream, pin.FamilyID)
			if attempted && perr == nil {
				params[ProviderNameParam] = provName
				return resp, nil, nil
			}
			if !attempted {
				return nil, nil, &FreeModelUnavailableError{Message: fmt.Sprintf("provider family %q has no eligible route for model %q", pin.FamilyID, bare)}
			}
			if cause, stopped := egress.StopCause(perr); stopped {
				return nil, nil, cause
			}
			return nil, nil, perr
		}
		params[providers.ProviderIDParam] = string(pin.ProviderID)
		switch pin.ProviderID {
		case "cline":
			resp, acc, err := callPinnedClineModel(params, stream, bare)
			if cause, stopped := egress.StopCause(err); stopped {
				return nil, acc, cause
			}
			return resp, acc, err
		case "opencode":
			if !zen.GetConfig().Enabled {
				return nil, nil, &FreeModelUnavailableError{Message: "pinned OpenCode provider is disabled"}
			}
			zm, ok := zen.ResolveInfo(bare)
			if !ok || !zen.IsFreeModel(zm) {
				return nil, nil, &FreeModelUnavailableError{Message: fmt.Sprintf("model %q is not an available free OpenCode model", bare)}
			}
			resp, err := zen.Call(params, stream)
			return resp, nil, err
		}
		params[ServedByParam] = zen.UpstreamProvider
		if provider := providers.Find(string(pin.ProviderID)); provider != nil {
			params[ProviderNameParam] = provider.Name
		}
		providerPin := string(pin.ProviderID)
		if providerPin == "" {
			providerPin = pin.ProviderName
		}
		resp, perr, attempted, provName := providers.CallAPINamed(params, stream, providerPin)
		switch {
		case attempted && perr == nil:
			params[ServedByParam] = zen.UpstreamProvider
			params[ProviderNameParam] = provName
			return resp, nil, nil
		case !attempted:
			return nil, nil, &FreeModelUnavailableError{Message: providers.PinUnavailableReason(bare, providerPin)}
		default:
			return nil, nil, perr
		}
	}
	sorted := accounts.SortModelsByAvailability(ModelFallbackChain(model))
	chain := make([]string, 0, len(sorted)+1)
	chain = append(chain, model)
	for _, m := range sorted {
		if m != model {
			chain = append(chain, m)
		}
	}
	if liveConfig().OnlyFree {
		eligible := make([]string, 0, len(chain))
		for _, m := range chain {
			if ModelFreeOnlyEligible(m) {
				eligible = append(eligible, m)
			} else {
				log.Printf("  onlyFree: skipping model %q (access class %s)", m, ModelRouteAccess(m).Class)
			}
		}
		chain = eligible
		if len(chain) == 0 {
			return nil, nil, fmt.Errorf("onlyFree is enabled and model %q has no verified free route", model)
		}
	}
	// 会话亲和（管理员开关，默认关闭）：同一会话在 TTL 内钉到同一 Cline 账号。
	var affinitySk string
	if liveConfig().SessionAffinity.Enabled {
		affinitySk = providers.SessionKeyFromParams(params)
	}

	rounds, credCap, roundInterval := egress.RetryRoundSettings()
	for round := 0; round < rounds; round++ {
		if round > 0 && roundInterval > 0 {
			log.Printf("  retry round %d/%d for %q after %s cooldown window", round+1, rounds, model, roundInterval)
			time.Sleep(roundInterval)
		}
		for _, m := range chain {
			_, chainPin, refErr := ResolveModelReference(m)
			if refErr != nil {
				continue
			}
			if chainPin.active() {
				ep := WithModel(params, m)
				resp, acc, err := CallClineAPI(ep, stream)
				if err == nil {
					copyServingParams(params, ep)
					return resp, acc, nil
				}
				continue
			}

			ep := WithModel(params, m)
			if pResp, pErr, attempted, provName := providers.CallAPI(ep, stream); attempted {
				if pErr == nil {
					if m != model {
						log.Printf("  model fallback: %q unavailable, serving via provider %q", model, m)
					}
					params["model"] = m
					params[ServedByParam] = zen.UpstreamProvider
					params[ProviderNameParam] = provName
					params[providers.ProviderIDParam] = ep[providers.ProviderIDParam]
					return pResp, nil, nil
				}

				if cause, stopped := egress.StopCause(pErr); stopped {
					return nil, nil, cause
				}
			}

			pickAcc := accounts.PickAccountForModelStrict
			if m != model {
				pickAcc = accounts.PickAccountForModelLeastUsed
			}
			attempts := 0
			for {
				if credCap > 0 && attempts >= credCap {
					break
				}
				acc, pinned := accounts.PickAffinityAccount(affinitySk, m)
				if !pinned {
					acc = pickAcc(m)
				}
				if acc == nil {
					break
				}
				attempts++
				resp, usedAcc, err := CallClineAPIWithAccountCtx(context.Background(), acc, WithModel(params, m), stream)
				accounts.ObserveAffinityOutcome(affinitySk, usedAcc, err)
				if err == nil {
					if m != model {
						log.Printf("  model fallback: %q cooling on all accounts, serving via %q", model, m)
					}
					params["model"] = m
					return resp, usedAcc, nil
				}
				var accountErr *ClineAccountUnavailableError
				if errors.As(err, &accountErr) {
					continue
				}

				if stop, cooldown, matched := egress.RuleDecision(err); matched {
					if cooldown && usedAcc != nil {
						SetModelCooldown(usedAcc, m, egress.RuleCooldownUntil(egress.ErrorStatus(err)))
					}
					if stop {
						egress.LogRuleHit("stop", egress.ErrorStatus(err), "pool model "+m)
						return nil, usedAcc, egress.WrapStop(err)
					}
					egress.LogRuleHit("continue", egress.ErrorStatus(err), "pool model "+m)
				}
				apiErr, ok := err.(*egress.APIError)
				if ok && apiErr.StatusCode == http.StatusPaymentRequired {

					SetModelCooldown(usedAcc, m, time.Now().Add(30*time.Minute))
					log.Printf("  model %q on %s: insufficient credits (402), cooling for 30m, trying next account", m, usedAcc.Email)
					continue
				}
				if !ok || apiErr.StatusCode != http.StatusTooManyRequests {

					if !hasAnyFallbackLeft(model, m) {
						return nil, usedAcc, err
					}
					break
				}

			}
		}
	}

	if model != "" {
		params["model"] = model
	}
	if hasActiveAccounts() {
		return nil, nil, &FreeModelUnavailableError{Message: fmt.Sprintf("model %q is cooling on all accounts and no fallback model is available", model)}
	}
	return nil, nil, &FreeModelUnavailableError{Message: "no active accounts available. Use --login or admin API to add accounts"}
}

// hasActiveAccounts 池中是否存在 active 状态的账号。
func hasActiveAccounts() bool {
	p := accounts.LoadPool()
	accounts.PoolMu.Lock()
	defer accounts.PoolMu.Unlock()
	for _, a := range p.Accounts {
		if a.Status == "active" {
			return true
		}
	}
	return false
}

func CallFreeClineAPI(params map[string]any, stream bool) (*http.Response, *domain.Account, error) {
	return managedFreeRouteRunner(params, stream)
}

func copyServingParams(dst, src map[string]any) {
	for _, key := range []string{"model", ServedByParam, ProviderNameParam, providers.ProviderIDParam} {
		if value, ok := src[key]; ok {
			dst[key] = value
		} else {
			delete(dst, key)
		}
	}
}

// A Cline pin can rotate credentials for this model, but never changes the
// model or falls through to a custom provider or OpenCode.
func callPinnedClineModel(params map[string]any, stream bool, model string) (*http.Response, *domain.Account, error) {
	tried := map[string]bool{}
	for {
		account := accounts.PickAccountForModelStrict(model)
		if account == nil || tried[account.AccountID] {
			return nil, nil, &FreeModelUnavailableError{Message: fmt.Sprintf("model %q has no eligible Cline accounts", model)}
		}
		tried[account.AccountID] = true
		resp, used, err := CallClineAPIWithAccountCtx(context.Background(), account, params, stream)
		if err == nil {
			return resp, used, nil
		}
		var unavailable *ClineAccountUnavailableError
		if errors.As(err, &unavailable) {
			continue
		}
		status := egress.ErrorStatus(err)
		if stop, cooldown, matched := egress.RuleDecision(err); matched {
			if cooldown && used != nil {
				SetModelCooldown(used, model, egress.RuleCooldownUntil(status))
			}
			if stop {
				egress.LogRuleHit("stop", status, "pinned cline model "+model)
				return nil, used, egress.WrapStop(err)
			}
		}
		if status == http.StatusTooManyRequests || status == http.StatusPaymentRequired {
			if status == http.StatusPaymentRequired && used != nil {
				SetModelCooldown(used, model, time.Now().Add(30*time.Minute))
			}
			continue
		}
		return nil, used, err
	}
}
