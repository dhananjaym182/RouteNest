package providers

// Owner operations behind the provider admin endpoints. Request parsing and
// response envelopes live in internal/admin; these functions hold the rules,
// persistence and probes.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"routenest/internal/config"
	"routenest/internal/connections"
	"routenest/internal/domain"
	"routenest/internal/platform"
	"routenest/internal/protocol/openaichat"
	"routenest/internal/providerreg"
	"routenest/internal/providerstate"
	"routenest/internal/transport"
)

// ErrProviderNotFound is returned when no saved provider has the requested ID.
var ErrProviderNotFound = errors.New("provider not found")

// Overview is the provider list shown in the admin console.
type Overview struct {
	Providers     []CustomProvider
	Health        map[string]*providerHealth
	AccountHealth map[string][]int
}

// ProviderOverview returns the saved providers with their health and recent
// account outcomes.
// logs is the request-log snapshot the caller provides; account health is derived from it.
func ProviderOverview(logs []domain.RequestLog) Overview {
	return Overview{
		Providers:     List(),
		Health:        providerHealthSnapshot(),
		AccountHealth: accountRecentOutcomes(logs),
	}
}

// AccountOutcomes returns recent success and failure history per account.
func AccountOutcomes(logs []domain.RequestLog) map[string][]int {
	return accountRecentOutcomes(logs)
}

// SaveCustomProvider normalises and validates p, stores it, and refreshes the
// model projection. A validation failure returns an error whose message is
// meant for the operator.
func SaveCustomProvider(p CustomProvider) (CustomProvider, error) {
	return SaveCustomProviderWithPreview(p, "")
}

// SaveCustomProviderWithPreview attaches levels only for explicitly selected
// IDs. A missing or superseded preview cannot change the saved membership.
func SaveCustomProviderWithPreview(p CustomProvider, previewID string) (CustomProvider, error) {
	modelLifecycleMu.Lock()
	defer modelLifecycleMu.Unlock()
	if err := ensureProviderFamiliesLocked(); err != nil {
		return CustomProvider{}, fmt.Errorf("prepare provider family state: %w", err)
	}
	requestedDefinitionID := strings.TrimSpace(p.DefinitionID)
	previousID := p.ID
	p.Name = strings.TrimSpace(p.Name)
	p.BaseURL = strings.TrimSpace(strings.TrimRight(p.BaseURL, "/"))
	p.APIKey = strings.TrimSpace(p.APIKey)
	p.DefinitionID = strings.TrimSpace(p.DefinitionID)
	p.AuthType = strings.ToLower(strings.TrimSpace(p.AuthType))
	if p.AuthType != "" && p.AuthType != domain.ProviderAuthTypeAPIKey && p.AuthType != domain.ProviderAuthTypeOAuth {
		return CustomProvider{}, errors.New(`authType must be "api_key" or "oauth"`)
	}
	protocol, protocolOK := NormalizeAPIProtocol(p.APIProtocol)
	if !protocolOK {
		return CustomProvider{}, errors.New(`apiProtocol must be "openai-chat", "openai-responses", "anthropic" or "gemini"`)
	}
	p.APIProtocol = protocol
	if p.Name == "" || p.BaseURL == "" {
		return CustomProvider{}, errors.New("name and baseURL are required")
	}
	if !strings.HasPrefix(p.BaseURL, "http://") && !strings.HasPrefix(p.BaseURL, "https://") {
		return CustomProvider{}, errors.New("baseURL must start with http:// or https://")
	}
	// OAuth login presets own their endpoint. Canonicalising it here keeps the
	// protocol, adapter and declared catalogue stable when the stored URL drifts.
	if definition, ok := DefinitionFor(providerreg.Builtin(), &p); ok {
		if p.DefinitionID == "" {
			p.DefinitionID = definition.ID
		}
		if definition.AuthFlow != "" &&
			(p.AuthType == domain.ProviderAuthTypeOAuth || (p.AuthType == "" && len(connections.ProviderConnIDs(&p)) > 0)) {
			p.BaseURL = canonicalProviderBaseURL(&p)
		}
	}
	// 清洗模型 ID 与请求头
	var models []string
	seen := map[string]bool{}
	for _, m := range p.ModelIDs {
		m = strings.TrimSpace(m)
		if m != "" && !seen[m] {
			seen[m] = true
			models = append(models, m)
		}
	}
	p.ModelIDs = models
	// Creating a provider from a declared-catalogue preset should leave it
	// routable immediately, so seed the definition's list when the administrator
	// did not choose models. Edits keep whatever set the provider already has.
	if p.ID == "" && len(p.ModelIDs) == 0 {
		if definition, ok := DefinitionFor(providerreg.Builtin(), &p); ok && isDeclaredCatalogPreset(definition) {
			p.ModelIDs = append(p.ModelIDs, definition.ModelIDs...)
		}
	}
	modelMap, mapErr := SanitizeModelMap(p.ModelIDs, p.ModelMap)
	if mapErr != nil {
		return CustomProvider{}, mapErr
	}
	p.ModelMap = modelMap
	hdrs := map[string]string{}
	for k, v := range p.Headers {
		k = strings.TrimSpace(k)
		if k != "" {
			hdrs[k] = strings.TrimSpace(v)
		}
	}
	p.Headers = hdrs
	if p.TimeoutSec < 0 || p.TimeoutSec > 600 {
		p.TimeoutSec = 0
	}
	normalizedProxy, proxyErr := transport.NormalizeProxySpec(p.ProxyURL)
	if proxyErr != nil {
		return CustomProvider{}, proxyErr
	}
	p.ProxyURL = normalizedProxy
	if p.Weight < 0 {
		p.Weight = -1 // explicit exclusion from weighted_round_robin
	}
	if p.Weight > 1_000_000 {
		p.Weight = 1_000_000
	}
	if p.RpmLimit < 0 {
		p.RpmLimit = 0
	}
	if p.DailyLimit < 0 {
		p.DailyLimit = 0
	}
	if p.TokenLimit < 0 {
		p.TokenLimit = 0
	}
	// token 配额窗口：空默认 monthly；未知值拒绝，避免静默落到错误粒度。
	p.TokenWindow = strings.ToLower(strings.TrimSpace(p.TokenWindow))
	if p.TokenWindow == "" {
		p.TokenWindow = "monthly"
	} else if p.TokenWindow != "monthly" && p.TokenWindow != "daily" {
		return CustomProvider{}, errors.New(`tokenWindow must be "monthly" or "daily"`)
	}
	// Free-only 处理方式由管理员显式选择：未知值拒绝（猜错会放行付费模型）；
	// 默认值 detect 存为空，使未改动的 provider 记录与此设置出现前完全一致。
	accessPolicy, policyOK := domain.NormalizeProviderAccessPolicy(string(p.AccessPolicy))
	if !policyOK {
		return CustomProvider{}, errors.New(`accessPolicy must be "detect", "all_free" or "allow_all"`)
	}
	p.AccessPolicy = accessPolicy.Effective()
	// Wave-4 pool hygiene: keep only connection IDs that still exist.
	seenConn := map[string]bool{}
	var cids []string
	for _, id := range p.ConnectionIDs {
		id = strings.TrimSpace(id)
		if id == "" || seenConn[id] || !connections.ConnectionExists(id) {
			continue
		}
		seenConn[id] = true
		cids = append(cids, id)
	}
	p.ConnectionIDs = cids
	if p.ConnectionID != "" && !connections.ConnectionExists(p.ConnectionID) {
		p.ConnectionID = ""
	}
	// Persist the legacy singular binding as part of the pool on this save.
	if p.ConnectionID != "" {
		found := false
		for _, id := range p.ConnectionIDs {
			if id == p.ConnectionID {
				found = true
				break
			}
		}
		if !found {
			p.ConnectionIDs = append(p.ConnectionIDs, p.ConnectionID)
		}
		p.ConnectionID = ""
	}
	// One credential mode per provider. Legacy mixed records are inferred as
	// OAuth (connections win) and must be cleaned up on their next save.
	if p.AuthType == "" {
		p.AuthType = EffectiveAuthType(&p)
	}
	bound := connections.ProviderConnIDs(&p)
	if p.APIKey != "" && len(bound) > 0 {
		return CustomProvider{}, errors.New("provider has both an API key and bound connections; choose one auth mode")
	}
	if p.AuthType == domain.ProviderAuthTypeAPIKey && len(bound) > 0 {
		return CustomProvider{}, errors.New("API-key providers cannot bind login connections; choose one auth mode")
	}
	if err := validateProviderConnections(&p); err != nil {
		return CustomProvider{}, err
	}
	if err := ensureModelPrefixForProvider(&p); err != nil {
		return CustomProvider{}, fmt.Errorf("reserve provider model namespace: %w", err)
	}
	familyProvider := p
	familyProvider.DefinitionID = requestedDefinitionID
	nextFamilyState, err := resolveProviderFamilyForSave(&familyProvider)
	if err != nil {
		return CustomProvider{}, fmt.Errorf("assign provider family: %w", err)
	}
	p.FamilyID = familyProvider.FamilyID
	beforeFamilyState, err := SnapshotProviderFamilies()
	if err != nil {
		return CustomProvider{}, err
	}
	stagedFamilyState, err := stageProviderFamilyOperation(beforeFamilyState, nextFamilyState, p.ID, "provider-save")
	if err != nil {
		return CustomProvider{}, err
	}
	if err := commitFamilyState(stagedFamilyState); err != nil {
		return CustomProvider{}, fmt.Errorf("journal provider family save: %w", err)
	}
	saved, err := UpsertChecked(&p)
	if err != nil {
		_ = clearFamilyOperation(beforeFamilyState)
		return CustomProvider{}, fmt.Errorf("save provider: %w", err)
	}
	nextFamilyState.PendingOperation = nil
	if err := commitFamilyState(nextFamilyState); err != nil {
		return CustomProvider{}, fmt.Errorf("provider saved but family state needs repair: %w", err)
	}
	syncModels() // 模型列表 / 回退链立即反映变更
	if previewID != "" {
		if batch, err := PendingImport(previewID); err == nil && batch.ProviderID == previousID && batch.SourceBaseURL == saved.BaseURL && batch.SourceProtocol == Protocol(&saved) && time.Since(batch.CreatedAt) < time.Hour {
			levels := make(map[string][]string)
			for _, item := range batch.Items {
				if len(item.ThinkingLevels) > 0 {
					levels[item.ModelID] = item.ThinkingLevels
				}
			}
			if len(levels) > 0 {
				reconcileProviderOfferings(saved, nil, nil, levels)
			}
			if previousID == "" {
				DiscardImport(previewID)
			}
		}
	}
	if err := seedUniqueFamilyDefaults(); err != nil {
		return CustomProvider{}, fmt.Errorf("seed unambiguous provider-family defaults: %w", err)
	}
	log.Printf("admin: provider saved name=%s models=%d enabled=%v", saved.Name, len(saved.ModelIDs), saved.Enabled)
	return saved, nil
}

// DeleteCustomProvider removes a saved provider and its model and recheck state.
func DeleteCustomProvider(id string) error {
	modelLifecycleMu.Lock()
	defer modelLifecycleMu.Unlock()
	if err := ensureProviderFamiliesLocked(); err != nil {
		return fmt.Errorf("prepare provider family state: %w", err)
	}
	beforeFamilyState, err := SnapshotProviderFamilies()
	if err != nil {
		return err
	}
	operationState := beforeFamilyState.Clone()
	if _, ok := operationState.InstanceFamilies[domain.ProviderInstanceID(id)]; !ok {
		return ErrProviderNotFound
	}
	removedProvider := Find(id)
	var removedName string
	var removedModels []string
	removedFamily := beforeFamilyState.InstanceFamilies[domain.ProviderInstanceID(id)]
	if removedProvider != nil {
		removedName = removedProvider.Name
		removedModels = append(removedModels, removedProvider.ModelIDs...)
	}
	stagedFamilyState, err := stageProviderFamilyOperation(beforeFamilyState, operationState, id, "provider-delete")
	if err != nil {
		return err
	}
	if err := commitFamilyState(stagedFamilyState); err != nil {
		return fmt.Errorf("journal provider family delete: %w", err)
	}
	if err := DeleteChecked(id); err != nil {
		_ = clearFamilyOperation(beforeFamilyState)
		if errors.Is(err, ErrProviderNotFound) {
			return ErrProviderNotFound
		}
		return fmt.Errorf("delete provider: %w", err)
	}
	if err := tombstoneProviderFamily(id); err != nil {
		return fmt.Errorf("tombstone provider family: %w", err)
	}
	syncModels() // 清理该 provider 声明的池内模型条目
	if removedProvider == nil {
		if err := config.PruneProviderInstanceReferences(id); err != nil {
			return fmt.Errorf("prune recovered provider references: %w", err)
		}
	}
	if err := pruneDeletedProviderReferences(id, removedName, removedFamily, removedModels); err != nil {
		return fmt.Errorf("prune deleted provider references: %w", err)
	}
	if err := seedUniqueFamilyDefaults(); err != nil {
		return fmt.Errorf("reseed provider-family defaults: %w", err)
	}
	clearProviderRecheck(id)
	log.Printf("admin: provider deleted id=%s", id)
	return nil
}

// pruneDeletedProviderReferences removes combo/route pins that can no longer
// resolve after a provider instance is deleted. Global references survive when
// another offering still serves the same model, and family pins survive when a
// sibling provider in the family still offers it.
func pruneDeletedProviderReferences(providerID, providerName string, familyID domain.ProviderFamilyID, models []string) error {
	if len(models) == 0 {
		return nil
	}
	offerings, err := ModelRemovalOfferingsProvider()
	if err != nil {
		return err
	}
	globalLive := make(map[string]bool, len(models))
	for _, offering := range offerings {
		globalLive[offering.ModelID] = true
	}
	nameLive := false
	for _, provider := range List() {
		if strings.EqualFold(strings.TrimSpace(provider.Name), strings.TrimSpace(providerName)) {
			nameLive = true
			break
		}
	}
	for _, modelID := range models {
		familyLive := false
		if familyID != "" {
			familyLive, err = remainingFamilyOffering(familyID, modelID)
			if err != nil {
				return err
			}
		}
		ref := domain.ModelRemovalRef{
			ID: modelID, Source: "provider", ProviderID: providerID, Provider: providerName,
			ProviderFamilyID: familyID, FamilyModelRemoved: !familyLive,
		}
		if err := pruneModelReferences(ref, !globalLive[modelID], true, !nameLive); err != nil {
			return err
		}
	}
	return nil
}

// ProbeSavedProvider sends one minimal request through a saved provider. An empty
// model falls back to the provider's first model ID.
// applyDraftMapping makes a probe use the editor's per-row draft: a non-empty
// upstreamModel replaces whatever the provider had saved for model, and a value
// equal to the name clears it ("send the name unchanged"). An empty value leaves
// the saved mapping alone. An invalid draft is returned as a failed test result,
// not as a transport error.
func applyDraftMapping(target *CustomProvider, model, upstreamModel string) map[string]any {
	upstreamModel = strings.TrimSpace(upstreamModel)
	if upstreamModel == "" {
		return nil
	}
	mapped, err := SanitizeModelMap([]string{model}, map[string]string{model: upstreamModel})
	if err != nil {
		return map[string]any{"ok": false, "model": model, "durationMs": 0, "error": err.Error()}
	}
	next := make(map[string]string, len(target.ModelMap)+1)
	for name, upstream := range target.ModelMap {
		next[name] = upstream
	}
	delete(next, model)
	for name, upstream := range mapped {
		next[name] = upstream
	}
	target.ModelMap = next
	return nil
}

// providerProbeModelAttempts bounds how many declared models a no-model probe
// tries before reporting failure.
const providerProbeModelAttempts = 4

// ProbeSavedProvider tests one model on a saved provider. A non-empty
// upstreamModel overrides the saved mapping for this probe only.
func ProbeSavedProvider(id, model, upstreamModel string) (map[string]any, error) {
	Load()
	Mu.Lock()
	var target *CustomProvider
	for _, p := range CustomProviders {
		if p.ID == id {
			cp := *cloneProvider(p)
			target = &cp
			break
		}
	}
	Mu.Unlock()
	if target == nil {
		return nil, ErrProviderNotFound
	}
	if model == "" && len(target.ModelIDs) > 0 {
		// The first declared model can be unavailable to a specific account
		// (WorkBuddy's hy3 is gated per tenant), so probe a few in order and
		// report the first success instead of failing connectivity outright.
		attempts := target.ModelIDs
		if len(attempts) > providerProbeModelAttempts {
			attempts = attempts[:providerProbeModelAttempts]
		}
		var first map[string]any
		for _, candidate := range attempts {
			if failure := applyDraftMapping(target, candidate, ""); failure != nil {
				return failure, nil
			}
			result := runProviderMiniTest(target, candidate)
			if first == nil {
				first = result
			}
			if ok, _ := result["ok"].(bool); ok {
				return result, nil
			}
		}
		if first != nil {
			return providerProbeHint(target, first), nil
		}
	}
	if failure := applyDraftMapping(target, model, upstreamModel); failure != nil {
		return failure, nil
	}
	return providerProbeHint(target, runProviderMiniTest(target, model)), nil
}

// providerProbeHint explains a WorkBuddy "service info not found" response:
// that model is absent from the account's CLI catalogue, not an auth failure.
func providerProbeHint(p *CustomProvider, result map[string]any) map[string]any {
	if ok, _ := result["ok"].(bool); ok {
		return result
	}
	msg, _ := result["error"].(string)
	if !strings.Contains(msg, "service info not found") {
		return result
	}
	if definition, ok := DefinitionFor(providerreg.Builtin(), p); !ok || definition.ID != "workbuddy" {
		return result
	}
	result["error"] = msg + " (this model is not in the account's WorkBuddy CLI catalogue; open Select Models to refresh it)"
	return result
}

// ProbeUnsavedProvider tests a configuration that is not stored. Nothing is
// persisted. A missing model is reported as a failed probe, not an error.
func ProbeUnsavedProvider(baseURL, apiKey, apiProtocol string, headers map[string]string, model, upstreamModel string) (map[string]any, error) {
	baseURL = strings.TrimSpace(strings.TrimRight(baseURL, "/"))
	if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		return nil, errors.New("baseURL must start with http:// or https://")
	}
	if model == "" {
		// 临时 provider 未声明模型列表，空 model 无从发起补全，需给出明确说明。
		return map[string]any{
			"ok": false, "model": "", "durationMs": 0,
			"error": "model is required when testing an unsaved provider",
		}, nil
	}
	protocol, ok := NormalizeAPIProtocol(apiProtocol)
	if !ok {
		return nil, errors.New(`apiProtocol must be "openai-chat", "openai-responses", "anthropic" or "gemini"`)
	}
	target := &CustomProvider{
		BaseURL:     baseURL,
		APIKey:      strings.TrimSpace(apiKey),
		APIProtocol: protocol,
		Headers:     headers,
		TimeoutSec:  20, // 探测用短超时
	}
	if failure := applyDraftMapping(target, model, upstreamModel); failure != nil {
		return failure, nil
	}
	return runProviderMiniTest(target, model), nil
}

// PresetEntry is one built-in provider preset, as shown in the console.
type PresetEntry struct {
	Key           string
	Name          string
	BaseURL       string
	ModelIDs      []string
	ModelsFetcher *providerreg.ModelsFetcher
	Headers       map[string]string
	Notes         string
	FreeTier      bool
	Kind          string
	LoginFlow     bool
	AuthFlow      string
	Featured      bool
	Logo          string
}

// PresetEntries lists the built-in presets in catalogue order.
func PresetEntries() []PresetEntry {
	reg := providerreg.Builtin()
	out := make([]PresetEntry, 0, reg.Len())
	for _, k := range reg.OrderedIDs() {
		p, _ := reg.Get(k)
		// Built-in runtime providers participate in the global provider system,
		// not the legacy "add a custom provider" preset picker. The additive
		// provider-system admin API exposes them later in the migration.
		if p.RuntimeBuiltin {
			continue
		}
		kind := p.Kind
		if kind == "" {
			if p.FreeTier {
				kind = "freeTier"
			} else {
				kind = "other"
			}
		}
		out = append(out, PresetEntry{Key: k, Name: p.Name, BaseURL: p.BaseURL, Headers: p.Headers, Notes: p.Notes, FreeTier: p.FreeTier, ModelIDs: p.ModelIDs, ModelsFetcher: p.ModelsFetcher, Kind: kind, LoginFlow: p.LoginFlow, AuthFlow: p.AuthFlow, Featured: p.Featured, Logo: p.Logo})
	}
	return out
}

// ResetCooldowns clears transient legacy, normalized and bound-connection
// cooldowns for a provider, optionally narrowed to one model. Configured budget
// evidence and permanent auth/model evidence are preserved. The return value is
// the number of legacy compatibility entries removed.
func ResetCooldowns(id, model string) int {
	Load()
	Mu.Lock()
	var removed int
	var connectionIDs []string
	for _, provider := range CustomProviders {
		if provider != nil && provider.ID == id {
			connectionIDs = connections.ProviderConnIDs(provider)
			break
		}
	}
	for key := range Cooldowns {
		pid := strings.SplitN(key, ":", 2)[0]
		if pid != id {
			continue
		}
		if model != "" {
			if i := strings.Index(key, ":"); i >= 0 {
				keyModel := key[i+1:]
				if keyModel != "" && keyModel != model {
					continue
				}
			}
		}
		delete(Cooldowns, key)
		removed++
	}
	if removed > 0 {
		saveProviderCooldownsLocked()
	}
	Mu.Unlock()
	connectionRemoved := connections.ClearConnectionCooldowns(connectionIDs...)
	normalizedRemoved := 0
	if providerstate.HasDefault() {
		var err error
		normalizedRemoved, err = providerstate.Default().ClearCooldowns(domain.ProviderInstanceID(id), model)
		if err != nil {
			log.Printf("admin: provider cooldown reset state id=%s model=%s: %v", id, model, err)
		}
	}
	if removed > 0 || normalizedRemoved > 0 || connectionRemoved > 0 {
		log.Printf("admin: provider cooldown reset id=%s model=%s removed=%d normalized=%d connections=%d", id, model, removed, normalizedRemoved, connectionRemoved)
	}
	return removed
}

// runProviderMiniTest 用 ProbeCall 发一条安全预算（1024 tokens / 单条 "hi"）
// 非流式补全，返回测试结果 map：durationMs/model/ok,error?/inputTokens?/outputTokens?。
// 预算不能用 16：推理模型会整份耗在 reasoning 上导致上游空正文假失败（issue #32）。
func runProviderMiniTest(p *CustomProvider, model string) map[string]any {
	params := map[string]any{
		"model":      model,
		"max_tokens": 1024,
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
	}
	started := time.Now()
	resp, err := ProbeCall(p, params, false)
	result := map[string]any{"durationMs": time.Since(started).Milliseconds(), "model": model}
	if upstream := UpstreamModelFor(*p, model); upstream != model {
		result["upstreamModel"] = upstream
	}
	if err != nil {
		result["ok"] = false
		result["error"] = platform.Truncate(err.Error(), 300)
		return result
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		if data, ok := obj["data"].(map[string]any); ok {
			obj = data
		}
		obj = openaichat.NormalizeResponse(obj)
	}
	result["ok"] = true
	if u := openaichat.ParseUsage(obj["usage"]); u.Valid {
		result["inputTokens"] = u.Prompt
		result["outputTokens"] = u.Completion
	}
	return result
}
