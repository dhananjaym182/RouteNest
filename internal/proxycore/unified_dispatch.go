package proxycore

import (
	"context"
	"fmt"
	"log"
	"net/http"

	"routenest/internal/combos"
	"routenest/internal/compaction"
	"routenest/internal/config"
	"routenest/internal/contextsaving"
	"routenest/internal/dispatch"
	"routenest/internal/domain"
	"routenest/internal/protocol/reasoning"
	"routenest/internal/providers"
	"routenest/internal/routing"
	"routenest/internal/zen"
)

type unifiedDispatchCall struct {
	runtime     *dispatch.Runtime
	request     dispatch.Request
	mode        config.DispatchMode
	execution   *dispatch.Execution
	result      dispatch.Result
	diagnostics routing.PlanDiagnostics
	plan        routing.CandidatePlan
	params      map[string]any
	reqLog      *domain.RequestLog
}

func prepareUnifiedParams(params map[string]any, model, sessionID, protocol string, mode config.DispatchMode) (domain.ModelCombo, bool, error) {
	if combo, ok := combos.FindCombo(model); ok {
		if !combo.Enabled {
			return domain.ModelCombo{}, false, fmt.Errorf("model combo %q is disabled", model)
		}
		if out := compaction.MaybeCompact(params, combos.CompactionModel(combo), sessionID); out.Changed {
			log.Printf("  %s combo %q %s", protocol, combo.ID, out.Note)
		}
		return combo, true, nil
	}
	_, pin, err := routing.ResolveModelReference(model)
	if err != nil {
		return domain.ModelCombo{}, false, err
	}
	if pin.ProviderID != "" || pin.FamilyID != "" || pin.ProviderName != "" {
		compaction.CompactForRequest(params, compaction.ModelForCompaction(model), sessionID, protocol)
		return domain.ModelCombo{}, false, nil
	}
	if mode != config.DispatchModeEnforce && zen.RouteModel(model) == "reject" {
		return domain.ModelCombo{}, false, fmt.Errorf("model %q is a paid opencode model; only free models are proxied", model)
	}
	if zenModel, ok := zen.ResolveInfo(model); ok && zen.IsFreeModel(zenModel) {
		if out := compaction.MaybeCompact(params, zenModel, sessionID); out.Changed {
			log.Printf("  %s %s", protocol, out.Note)
		}
	} else {
		compaction.CompactForRequest(params, compaction.ModelForCompaction(model), sessionID, protocol)
	}
	return domain.ModelCombo{}, false, nil
}

func unifiedPlan(cfg *config.Proxy, model string, params map[string]any, combo domain.ModelCombo, isCombo, readOnly bool) (routing.CandidatePlan, routing.PlanDiagnostics, error) {
	options := routing.SnapshotOptions{
		ModelID: model, OnlyFree: cfg.EffectiveModelScope() == config.ModelScopeFree, Scope: cfg.EffectiveModelScope(), Strategy: cfg.Strategy,
		AffinityKey: providers.SessionKeyFromParams(params),
		ReadOnly:    readOnly,
	}
	if isCombo {
		return routing.SnapshotAndPlanCombo(options, combo)
	}
	_, pin, err := routing.ResolveModelReference(model)
	if err != nil {
		return routing.CandidatePlan{}, routing.PlanDiagnostics{}, err
	}
	if (pin.ProviderID != "" || pin.FamilyID != "" || pin.ProviderName != "") && !pin.Defaulted {
		return routing.SnapshotAndPlan(options, nil)
	}
	return routing.SnapshotAndPlan(options, routing.ModelFallbackChain(model))
}

func traceToAttemptLog(trace []dispatch.TraceRecord) []domain.AttemptLog {
	out := make([]domain.AttemptLog, 0, len(trace))
	for _, record := range trace {
		outcome := "failed"
		switch record.Outcome {
		case "selected", "success":
			outcome = "success"
		case "skipped":
			outcome = "skipped"
		}
		out = append(out, domain.AttemptLog{
			Model: record.ModelID, UpstreamModelID: record.UpstreamModelID,
			ReasoningEffort: record.ReasoningEffort, ThinkingBudget: record.ThinkingBudget,
			Order: record.Order, Group: record.Group, Status: record.StatusCode,
			Outcome: outcome, DispatchOutcome: record.Outcome,
			Reason: record.Reason, DurationMs: record.DurationMS,
			Provider: string(record.ProviderID), ProviderName: record.ProviderName,
			CredentialID: string(record.CredentialID), EgressID: record.EgressID,
		})
	}
	return out
}

func exclusionLogs(exclusions []routing.CandidateExclusion) []domain.PlannerExclusionLog {
	out := make([]domain.PlannerExclusionLog, 0, len(exclusions))
	for _, exclusion := range exclusions {
		out = append(out, domain.PlannerExclusionLog{
			ProviderID: string(exclusion.ProviderID), Model: exclusion.ModelID,
			Reason: string(exclusion.Reason),
		})
	}
	return out
}

func (call *unifiedDispatchCall) applyPlanMetadata(combo domain.ModelCombo, isCombo bool) {
	if call.reqLog == nil {
		return
	}
	call.reqLog.PlannerExclusions = exclusionLogs(call.diagnostics.Exclusions)
	if call.reqLog.RequestedModel == "" && call.diagnostics.RequestedModel != "" && call.diagnostics.RequestedModel != call.reqLog.Model {
		call.reqLog.RequestedModel = call.diagnostics.RequestedModel
	}
	if isCombo {
		if call.reqLog.RequestedModel == "" {
			call.reqLog.RequestedModel = combo.ID
		}
		call.reqLog.ComboID = combo.ID
		call.reqLog.ComboName = combo.Name
	}
}

func (call *unifiedDispatchCall) apply(result dispatch.Result) {
	call.result = result
	serving := result.Serving
	if serving.LogicalModelID == "" && len(result.Trace) > 0 {
		last := result.Trace[len(result.Trace)-1]
		serving = dispatch.CandidateAttempt{
			LogicalModelID: last.ModelID, UpstreamModelID: last.UpstreamModelID,
			ProviderID: last.ProviderID, ProviderName: last.ProviderName,
			CredentialID: last.CredentialID, EgressID: last.EgressID,
		}
	}
	if serving.LogicalModelID != "" {
		call.params["model"] = serving.LogicalModelID
		if call.reqLog != nil {
			if call.reqLog.RequestedModel == "" && call.request.RequestedModel != serving.LogicalModelID {
				call.reqLog.RequestedModel = call.request.RequestedModel
			}
			call.reqLog.Model = serving.LogicalModelID
		}
	}
	delete(call.params, routing.ServedByParam)
	delete(call.params, routing.ProviderNameParam)
	delete(call.params, providers.ProviderIDParam)
	if serving.ProviderID != "" && serving.ProviderID != "cline" && serving.ProviderID != "opencode" {
		call.params[routing.ServedByParam] = zen.UpstreamProvider
		call.params[routing.ProviderNameParam] = serving.ProviderName
		call.params[providers.ProviderIDParam] = string(serving.ProviderID)
	}
	if call.reqLog == nil {
		return
	}
	if result.RequestID != "" {
		call.reqLog.ID = result.RequestID
	}
	call.reqLog.BudgetAttemptID = result.AttemptID
	sent := reasoning.Sent(call.params)
	call.reqLog.ReasoningEffort, call.reqLog.ThinkingBudget = sent.Effort, sent.Budget
	call.reqLog.UpstreamModelID = serving.UpstreamModelID
	stampUpstream(call.reqLog, call.params)
	if serving.ProviderID == "opencode" {
		call.reqLog.Upstream = zen.UpstreamOpenCode
	} else if serving.ProviderID == "cline" {
		call.reqLog.Upstream = zen.UpstreamCline
	}
	if result.Account != nil {
		call.reqLog.AccountID = result.Account.AccountID
		call.reqLog.AccountEmail = result.Account.Email
	}
	if result.ConnectionID != "" {
		call.reqLog.ConnectionID = result.ConnectionID
	}
	call.applyObservability(result)
}

func (call *unifiedDispatchCall) applyObservability(result dispatch.Result) {
	if len(result.Trace) == 0 {
		return
	}
	call.result.Trace = append([]dispatch.TraceRecord(nil), result.Trace...)
	call.result.FallbackCount = result.FallbackCount
	if call.reqLog == nil {
		return
	}
	call.reqLog.Attempts = traceToAttemptLog(result.Trace)
	call.reqLog.FallbackCount = result.FallbackCount
	call.reqLog.FallbackUsed = result.FallbackCount > 0
}

func shadowCompare(diagnostics routing.PlanDiagnostics, result dispatch.Result) {
	planned := ""
	if len(diagnostics.Candidates) > 0 {
		planned = diagnostics.Candidates[0]
	}
	served := fmt.Sprintf("%s:%s:%s", result.Serving.ProviderID, result.Serving.LogicalModelID, result.Serving.UpstreamModelID)
	if planned != served {
		log.Printf("  dispatch shadow mismatch: planned=%q served=%q exclusions=%d", planned, served, len(diagnostics.Exclusions))
	}
}

func startUnifiedDispatch(ctx context.Context, params map[string]any, stream bool, protocol, sessionID string, reqLog *domain.RequestLog) (*unifiedDispatchCall, error) {
	model, _ := params["model"].(string)
	// A model the administrator disabled, put out of scope, or cannot proxy
	// (paid OpenCode) degrades to the fallback chain instead of failing at
	// ingress. The original name is kept on the request log for diagnosis.
	if target, reason, replaced, err := routing.DispatchTarget(model); err != nil {
		return nil, err
	} else if replaced {
		log.Printf("  %s model %q %s; falling back to %q", protocol, model, reason, target)
		if reqLog != nil && reqLog.RequestedModel == "" {
			reqLog.RequestedModel = model
		}
		model = target
		params["model"] = target
	}
	cfg := liveConfig()
	// Compress re-sent tool output before compaction estimates the request, so
	// both the compaction budget and the upstream body see the smaller payload.
	// Headroom keys tokenizers on the model; a combo name is not a model, so use
	// the combo's narrowest real entry when one exists.
	headroomModel := model
	if combo, ok := combos.FindCombo(model); ok {
		if resolved := combos.CompactionModel(combo); resolved.ID != "" {
			headroomModel = resolved.ID
		}
	}
	receipt := contextsaving.CompressParams(ctx, cfg.ContextSaver, headroomModel, params)
	if reqLog != nil {
		if receipt.Applied || receipt.Error != "" {
			reqLog.ContextSaver = &domain.ContextSaverReceipt{
				Engine:               receipt.Engine,
				EstimatedInputTokens: receipt.EstimatedInputTokens,
				BytesBefore:          receipt.BytesBefore,
				BytesAfter:           receipt.BytesAfter,
				EstimatedTokensSaved: receipt.EstimatedTokensSaved,
				MessagesCompressed:   receipt.MessagesCompressed,
				Filters:              receipt.Filters,
				Skipped:              receipt.Skipped,
				Error:                receipt.Error,
			}
		}
	}
	if receipt.Applied {
		log.Printf("  %s context saver: saved %d bytes (~%d tokens) via %s (%d messages)",
			protocol, receipt.BytesBefore-receipt.BytesAfter, receipt.EstimatedTokensSaved, receipt.Engine, receipt.MessagesCompressed)
	} else if receipt.Error != "" {
		log.Printf("  %s context saver skipped: %s", protocol, receipt.Error)
	}
	combo, isCombo, err := prepareUnifiedParams(params, model, sessionID, protocol, cfg.DispatchMode)
	if err != nil {
		return nil, err
	}
	if reqLog != nil {
		reqLog.ToolNames = clampParamsToolNames(params)
		requested := reasoning.Track(params)
		reqLog.RequestedReasoningEffort, reqLog.RequestedThinkingBudget = requested.Effort, requested.Budget
	}
	mode := cfg.DispatchMode
	// Combos are always executed through the canonical planner/executor. The
	// legacy combo loop remains only as a compatibility fallback for old data,
	// not as a second production execution engine.
	if isCombo && combo.ID != "free" {
		mode = config.DispatchModeEnforce
	}
	var (
		plan        routing.CandidatePlan
		diagnostics routing.PlanDiagnostics
	)
	if mode != config.DispatchModeLegacy || stream {
		// Legacy streaming uses a read-only plan only to bound pre-content
		// retries by eligible routes/credentials, not by model-chain length.
		readOnly := mode == config.DispatchModeLegacy && (!isCombo || combo.ID == "free")
		plan, diagnostics, err = unifiedPlan(cfg, model, params, combo, isCombo, readOnly)
		if err != nil {
			if mode == config.DispatchModeEnforce {
				return nil, err
			}
			log.Printf("  dispatch %s plan unavailable: %v", mode, err)
			plan, diagnostics = routing.CandidatePlan{}, routing.PlanDiagnostics{RequestedModel: model}
		}
	}
	runtime := dispatch.DefaultRuntime()
	requestID := ""
	if reqLog != nil {
		requestID = reqLog.ID
	}
	if requestID == "" {
		generated, idErr := dispatch.GenerateID()
		if idErr != nil {
			return nil, idErr
		}
		requestID = "req_" + generated
		if reqLog != nil {
			reqLog.ID = requestID
		}
	}
	request := dispatch.Request{
		RequestID: requestID, RequestedModel: model, Params: params, Stream: stream,
		SessionID: sessionID, Combo: isCombo,
	}
	call := &unifiedDispatchCall{
		runtime: runtime, request: request, mode: mode,
		diagnostics: diagnostics, plan: plan, params: params, reqLog: reqLog,
	}
	call.applyPlanMetadata(combo, isCombo)
	for truncateAttempt := 0; ; truncateAttempt++ {
		switch call.mode {
		case config.DispatchModeEnforce:
			attempts := routing.DispatchAttempts(plan)
			if len(attempts) == 0 {
				return nil, &routing.FreeModelUnavailableError{Message: fmt.Sprintf("model %q has no eligible provider candidates", model)}
			}
			call.execution, call.result, err = runtime.Executor.Execute(ctx, request, attempts)
		default:
			call.result, err = runtime.Legacy.ExecuteLegacy(ctx, request)
			if call.mode == config.DispatchModeShadow && err == nil {
				shadowCompare(diagnostics, call.result)
			}
		}
		if err == nil {
			call.apply(call.result)
			return call, nil
		}
		if truncateAttempt > 0 || !routing.IsContextLengthError(err) {
			call.apply(call.result)
			return nil, err
		}
		// Budget from the model that will actually serve the retry: a combo name
		// has no metadata, and the combo's narrowest entry is the real ceiling.
		zm := compaction.ModelForCompaction(model)
		if isCombo {
			zm = combos.CompactionModel(combo)
		}
		out, changed := compaction.RetryTruncate(params, zm)
		if !changed {
			// Compaction is off (or truncation could not reduce the body): surface
			// the upstream context error instead of silently rewriting history.
			call.apply(call.result)
			return nil, err
		}
		log.Printf("  %s %s", protocol, out.Note)
	}
}

// streamRetryLimit bounds pre-content stream retries. A combo must be allowed
// to reach every configured entry (or every planned candidate in enforce mode)
// instead of stopping at the single-model bootstrap retry default.
func (call *unifiedDispatchCall) streamRetryLimit() int {
	if call != nil && call.request.Combo {
		if call.mode == config.DispatchModeEnforce && call.plan.Candidates != nil {
			if attempts := len(routing.DispatchAttempts(call.plan)); attempts > 1 {
				return attempts - 1
			}
		}
		if combo, ok := combos.FindCombo(call.request.RequestedModel); ok {
			if entries := len(combo.Entries); entries > 1 {
				return entries - 1
			}
		}
		return 0
	}
	return effectiveBootstrapRetries()
}

func (call *unifiedDispatchCall) Retry(ctx context.Context, reason string) (*http.Response, *domain.Account, error) {
	var (
		result dispatch.Result
		err    error
	)
	if call.mode == config.DispatchModeEnforce && call.execution != nil {
		result, err = call.execution.Next(ctx, reason)
	} else {
		comboOffset := 0
		if call.request.Combo && reason == "empty_stream" {
			// The legacy combo path re-enters the ordered list. Skip the entry
			// that produced the empty pre-content stream so the retry advances
			// to the next configured entry, regardless of provider type.
			for _, record := range call.result.Trace {
				if record.Order > comboOffset {
					comboOffset = record.Order
				}
			}
		}
		retryRequest := call.request
		// apply() stores the serving raw model in params. Re-enter the original
		// reference so a retry cannot lose its family/instance pin or combo order.
		params := make(map[string]any, len(call.request.Params))
		for key, value := range call.request.Params {
			params[key] = value
		}
		params["model"] = call.request.RequestedModel
		retryRequest.Params = params
		retryRequest.ComboEntryOffset = comboOffset
		result, err = call.runtime.Legacy.ExecuteLegacy(ctx, retryRequest)
	}
	if err != nil {
		call.applyObservability(result)
		return nil, nil, err
	}
	call.apply(result)
	return result.Response, result.Account, nil
}

func (call *unifiedDispatchCall) MarkCommitted() {
	if call != nil && call.execution != nil {
		call.execution.MarkCommitted()
	}
}
