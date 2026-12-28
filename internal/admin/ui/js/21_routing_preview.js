// Server-authoritative routing preview for the existing Routing Inspector.
// Every value comes from POST /routing/preview; this file never reimplements
// planner policy, ranking or eligibility.

let _routePreviewData = null;
let _routePreviewLoadGen = 0;
let _routePreviewAutoKey = '';

function routePreviewAddUnique(list, seen, value) {
  const id = String(value == null ? '' : value).trim();
  if (!id || seen[id]) return;
  seen[id] = true;
  list.push(id);
}

function routePreviewModelIDs() {
  const data = _routeInspectorData || {};
  const seen = {};
  const pinned = [];
  const rest = [];
  routePreviewAddUnique(pinned, seen, data.config && data.config.defaultModel);
  ((data.config && data.config.modelChain) || []).forEach(id => routePreviewAddUnique(pinned, seen, id));
  (data.combos || []).forEach(combo => routePreviewAddUnique(pinned, seen, combo && combo.id));
  (data.offerings || []).forEach(o => routePreviewAddUnique(rest, seen, o && o.modelId));
  (_cachedModels || []).forEach(m => routePreviewAddUnique(rest, seen, m && m.id));
  routePreviewAddUnique(rest, seen, 'free');
  rest.sort((a, b) => a.localeCompare(b));
  return pinned.concat(rest);
}

function routePreviewDefaultModel(data) {
  const preferred = String((data.config && data.config.defaultModel) || '');
  if (preferred) return preferred;
  if (_routeInspectorModel) return _routeInspectorModel;
  const offered = (data.offerings || []).find(o => o && o.modelId);
  if (offered) return String(offered.modelId);
  const combo = (data.combos || []).find(c => c && c.id);
  return combo ? String(combo.id) : 'free';
}

function routePreviewPopulate() {
  const data = _routeInspectorData;
  if (!data || !_('routePreviewSection')) return;
  const modelInput = _('routePreviewModel');
  const providerInput = _('routePreviewProvider');
  if (!modelInput || !providerInput) return;

  const modelList = _('routePreviewModelList');
  if (modelList) {
    const seen = {};
    modelList.innerHTML = '';
    routePreviewModelIDs().forEach(id => {
      if (seen[id]) return;
      seen[id] = true;
      const option = document.createElement('option');
      option.value = id;
      modelList.appendChild(option);
    });
  }
  const comboById = {};
  (data.combos || []).forEach(combo => { if (combo && combo.id) comboById[String(combo.id)] = combo; });
  if (modelList) {
    Array.from(modelList.options).forEach(option => {
      const combo = comboById[option.value];
      if (combo && combo.name) option.label = combo.name;
    });
  }

  const providerList = _('routePreviewProviderList');
  if (providerList) {
    providerList.innerHTML = '';
    const seen = {};
    (data.instances || []).forEach(instance => {
      if (!instance) return;
      [instance.id, instance.name].forEach(value => {
        const id = String(value == null ? '' : value).trim();
        if (!id || seen[id]) return;
        seen[id] = true;
        const option = document.createElement('option');
        option.value = id;
        if (instance.id && instance.name && id === String(instance.id)) option.label = instance.name;
        providerList.appendChild(option);
      });
    });
  }

  if (!String(modelInput.value || '').trim()) modelInput.value = routePreviewDefaultModel(data);
}

function routePreviewEnsure() {
  if (!_('routePreviewSection') || !_routeInspectorData) return;
  routePreviewPopulate();
  const key = [
    _('routePreviewModel') ? _('routePreviewModel').value.trim() : '',
    _('routePreviewProvider') ? _('routePreviewProvider').value.trim() : '',
    _('routePreviewOnlyFree') ? _('routePreviewOnlyFree').value : ''
  ].join('\u0000');
  if (_routePreviewData && key === _routePreviewAutoKey) return;
  return loadRoutePreview();
}

function routePreviewShowError(message) {
  const err = _('routePreviewError');
  if (err) {
    err.hidden = false;
    err.innerHTML = '<div class="ri-error-head">' + esc(t('实时路由预览失败')) + '</div>' +
      '<div class="ri-error-msg">' + esc(message || t('未知')) + '</div>' +
      '<button type="button" class="btn btn-sm" onclick="loadRoutePreview(true)">' + esc(t('重试')) + '</button>';
  }
  const result = _('routePreviewResult');
  if (result) result.innerHTML = '';
}

async function loadRoutePreview(force) {
  const section = _('routePreviewSection');
  if (!section) return;
  const modelInput = _('routePreviewModel');
  const model = modelInput ? modelInput.value.trim() : '';
  const err = _('routePreviewError');
  if (err) { err.hidden = true; err.innerHTML = ''; }
  if (!model) {
    _routePreviewData = null;
    routePreviewShowError(t('请输入逻辑模型、别名或组合 ID'));
    return;
  }
  const generation = ++_routePreviewLoadGen;
  const result = _('routePreviewResult');
  if (result) result.innerHTML = '<div class="ri-skeleton"><span class="skeleton"></span><span class="skeleton w70"></span><span class="skeleton w45"></span></div>';
  const body = { model: model };
  const provider = _('routePreviewProvider') ? _('routePreviewProvider').value.trim() : '';
  if (provider) body.provider = provider;
  const onlyFree = _('routePreviewOnlyFree') ? _('routePreviewOnlyFree').value : 'config';
  if (onlyFree === 'true' || onlyFree === 'false') body.onlyFree = onlyFree === 'true';
  try {
    const response = await api('POST', '/routing/preview', body);
    if (generation !== _routePreviewLoadGen) return;
    _routePreviewData = response.data && response.data.preview ? response.data.preview : null;
    _routePreviewAutoKey = [model, provider, onlyFree].join('\u0000');
    if (!_routePreviewData) throw new Error(t('服务端没有返回预览结果'));
    renderRoutePreview();
  } catch (e) {
    if (generation !== _routePreviewLoadGen) return;
    _routePreviewData = null;
    routePreviewShowError(e && e.message ? e.message : t('未知'));
  }
}

function routePreviewModeLabel(mode) {
  if (mode === 'combo') return t('组合模式');
  if (mode === 'single') return t('单一模型（固定）');
  if (mode === 'fallback_chain') return t('全局回退链');
  return mode ? String(mode) : t('未知');
}

function routePreviewAccessLabel(access) {
  if (typeof _globalAccess !== 'undefined' && _globalAccess[access]) return _globalAccess[access];
  return access || t('未知');
}

function routePreviewReasonLabel(reason) {
  const known = {
    provider_disabled: 'Provider 已停用',
    provider_not_pinned: '未被 Provider 固定条件选中',
    offering_disabled: '模型授权已停用',
    offering_delisted: '模型已下架',
    offering_inactive: '模型授权非活动',
    not_free_eligible: '不符合仅免费策略',
    provider_cooldown: 'Provider 冷却中',
    model_cooldown: '模型冷却中',
    credential_cooldown: '凭据冷却中',
    egress_cooldown: '出口冷却中',
    credential_missing: '没有可用凭据',
    credential_expired: '凭据已过期',
    auth_expired: '授权已过期',
    model_gone: '上游模型不可用',
    budget_exhausted: '预算已耗尽',
    negative_weight: '负权重',
    invalid_entry: '组合条目无效或无法解析'
  };
  return t(known[reason] || reason || '未知');
}

function routePreviewLimitationLabel(code) {
  const known = {
    read_only: '只读预览不会调用上游、消耗配额或改变冷却/预算。',
    not_a_guarantee: '预览不是投递保证。',
    conditions_may_change: 'Provider 条件可能在预览与实际请求之间变化。',
    session_affinity_not_applied: '预览未应用会话亲和；真实请求可能绑定到其他 Provider 或账号。',
    dispatch_mode_not_enforced: '当前 dispatch 模式不会直接使用此计划投递真实请求。',
    free_only_preview_override: '仅免费策略只对本次预览覆盖，未修改全局配置。',
    runtime_state_degraded: '运行时状态降级或过期；可用性与预算证据可能不完整。',
    credentials_hidden: '凭据数量需要 credential.write 权限才能查看。'
  };
  return t(known[code] || code || '未知');
}

function routePreviewRuntimeChip(state) {
  const rs = state && state.runtimeState ? state.runtimeState : {};
  const healthy = state && state.planningStateAvailable === true && rs.ready === true && !rs.degraded && !rs.stale;
  if (!healthy) return routeInspectorChip('未知 / 降级', 'unknown');
  return routeInspectorChip('就绪', 'positive');
}

function routePreviewCredentialCell(candidate, policy) {
  if (!policy || policy.credentialCountsVisible !== true) return '<span class="ri-unknown">' + esc(t('未知（需要 credential.write）')) + '</span>';
  if (typeof candidate.credentialCount !== 'number') return '<span class="ri-unknown">' + esc(t('未知')) + '</span>';
  return '<span class="ri-pri">' + formatNumber(candidate.credentialCount) + '</span>';
}

function routePreviewProviderCell(candidate) {
  return '<div class="ri-provider">' +
    '<strong>' + esc(candidate.providerName || candidate.providerId || t('未知')) + '</strong>' +
    routeInspectorMono(candidate.providerId || t('未知')) +
    (candidate.pinned ? routeInspectorChip('已固定', 'accent') : '') +
    '</div>';
}

function routePreviewModelCell(candidate) {
  const upstream = candidate.upstreamModelId && candidate.upstreamModelId !== candidate.modelId
    ? routeInspectorMono(candidate.upstreamModelId) : '';
  return '<div class="ri-provider">' + routeInspectorMono(candidate.modelId || t('未知')) + upstream + '</div>';
}

function routePreviewAccessCell(candidate) {
  return '<div class="ri-chips">' +
    routeInspectorChip(routePreviewAccessLabel(candidate.access), accessTone(candidate.access)) +
    routeInspectorChip(candidate.allowanceVerified ? '授权已验证' : '授权未验证', candidate.allowanceVerified ? 'positive' : 'unknown') +
    routeInspectorChip(candidate.freeOnlyEligible ? '符合仅免费' : '不符合仅免费', candidate.freeOnlyEligible ? 'positive' : 'warning') +
    (candidate.freeOnlyBasis ? '<span class="ri-hint">' + esc(t('依据')) + ' ' + esc(candidate.freeOnlyBasis) + '</span>' : '') +
    '</div>';
}

function routePreviewSignalCell(candidate) {
  const bits = [];
  bits.push('<span class="ri-pri">' + esc(t('优先级')) + ' ' + formatNumber(candidate.priority || 0) + ' · ' + esc(t('权重')) + ' ' + formatNumber(candidate.weight || 0) + '</span>');
  if (candidate.quality && candidate.quality.hasSamples) {
    const rate = Math.round((candidate.quality.successRate || 0) * 100);
    bits.push('<span class="ri-hint">' + esc(t('成功率')) + ' ' + formatNumber(rate) + '%</span>');
  }
  if (candidate.egress) {
    const egress = [candidate.egress.mode, candidate.egress.source, candidate.egress.endpoint].filter(Boolean).join(' · ');
    if (egress) bits.push('<span class="ri-hint">' + esc(t('出口')) + ' ' + routeInspectorMono(egress) + '</span>');
  }
  return '<div class="rp-cell-stack">' + bits.join('') + '</div>';
}

function routePreviewSelectedHTML(preview) {
  const selected = preview.selected;
  if (!selected) {
    return '<div class="ri-empty"><strong>' + esc(t('没有符合条件的候选')) + '</strong>' +
      '<span>' + esc(t('请检查 Provider 状态、模型授权、冷却、预算或仅免费策略。')) + '</span></div>';
  }
  const why = [];
  why.push(t('先按访问等级排序，再应用轮询策略，最后使用优先级与创建顺序。'));
  if (preview.policy.onlyFree) why.push(t('仅免费策略已应用。'));
  if (preview.policy.pinned) why.push(t('Provider 固定后不会继续回退到其他 Provider。'));
  const cool = (preview.excluded || []).some(x => /cooldown|budget_exhausted/.test(String(x.reason || '')));
  if (cool) why.push(t('部分候选因冷却或预算被排除。'));
  return '<div class="rp-selected">' +
    '<div class="rp-selected-head">' +
      '<span class="rp-selected-kicker">' + esc(t('首个候选')) + '</span>' +
      '<strong>' + esc(selected.providerName || selected.providerId || t('未知')) + '</strong>' +
      routeInspectorChip(routePreviewModeLabel(preview.policy.mode), 'accent') +
    '</div>' +
    '<div class="ri-fact-grid rp-selected-facts">' +
      routeInspectorFact('Provider', routeInspectorMono(selected.providerId || t('未知'))) +
      routeInspectorFact('模型 / 上游', routePreviewModelCell(selected)) +
      routeInspectorFact('访问 / 仅免费', routePreviewAccessCell(selected)) +
      routeInspectorFact('凭据数', routePreviewCredentialCell(selected, preview.policy)) +
    '</div>' +
    '<div class="ri-chips rp-why">' + why.map(text => routeInspectorChip(text, 'neutral')).join('') + '</div>' +
    '</div>';
}

function routePreviewCandidatesHTML(preview) {
  const candidates = preview.candidates || [];
  if (!candidates.length) return '';
  const rows = candidates.map(candidate =>
    '<tr>' +
      '<td><span class="ri-order">' + candidate.order + '</span><span class="ri-hint">' + esc(t('分组')) + ' ' + (Number(candidate.group) + 1) + '</span></td>' +
      '<td>' + routePreviewProviderCell(candidate) + '</td>' +
      '<td>' + routePreviewModelCell(candidate) + '</td>' +
      '<td>' + routePreviewAccessCell(candidate) + '</td>' +
      '<td>' + routePreviewCredentialCell(candidate, preview.policy) + '</td>' +
      '<td>' + routePreviewSignalCell(candidate) + '</td>' +
    '</tr>').join('');
  const cards = candidates.map(candidate =>
    '<article class="ri-card">' +
      '<div class="ri-card-head"><span class="ri-order">' + candidate.order + '</span>' + routePreviewProviderCell(candidate) + '</div>' +
      '<div class="ri-card-grid">' +
        routeInspectorFact('模型 / 上游', routePreviewModelCell(candidate)) +
        routeInspectorFact('访问 / 仅免费', routePreviewAccessCell(candidate)) +
        routeInspectorFact('凭据数', routePreviewCredentialCell(candidate, preview.policy)) +
        routeInspectorFact('排序信号 / 出口', routePreviewSignalCell(candidate)) +
      '</div>' +
    '</article>').join('');
  return '<div class="ri-subhead">' + esc(t('有序候选')) + '</div>' +
    '<div class="ri-table-wrap"><table class="ri-table rp-table"><thead><tr>' +
      '<th>' + esc(t('顺序')) + '</th><th>Provider</th><th>' + esc(t('模型 / 上游')) + '</th>' +
      '<th>' + esc(t('访问 / 仅免费')) + '</th><th>' + esc(t('凭据数')) + '</th><th>' + esc(t('排序信号 / 出口')) + '</th>' +
    '</tr></thead><tbody>' + rows + '</tbody></table></div>' +
    '<div class="ri-card-list">' + cards + '</div>';
}

function routePreviewExclusionsHTML(preview) {
  const excluded = preview.excluded || [];
  if (!excluded.length) {
    return '<div class="ri-subhead">' + esc(t('排除的候选')) + '</div><div class="ri-empty">' + esc(t('没有排除候选')) + '</div>';
  }
  const items = excluded.map(item =>
    '<li><div class="ri-provider"><strong>' + esc(item.providerId || t('未知')) + '</strong>' + routeInspectorMono(item.modelId || t('未知')) + '</div>' +
      '<span class="ri-chip warning">' + esc(routePreviewReasonLabel(item.reason)) + '</span></li>').join('');
  return '<div class="ri-subhead">' + esc(t('排除的候选')) + ' · ' + formatNumber(excluded.length) + '</div>' +
    '<ul class="ri-state-list rp-exclusions">' + items + '</ul>';
}

function routePreviewEvidenceHTML(preview) {
  const evidence = preview.evidence || {};
  const observations = evidence.observations || [];
  const budgets = evidence.budgetExhausted || [];
  const observationRows = observations.slice(0, 40).map(observation => {
    const scope = observation.scope || {};
    const scopeText = [scope.providerId, scope.modelId, scope.egressId].filter(Boolean).join(' / ') || t('未知');
    const time = routeInspectorTime(observation.resetAt) || routeInspectorTime(observation.until);
    const bits = [
      routeInspectorChip(_globalObservations[observation.kind] || observation.kind || t('未知'), routeInspectorObservationTone(observation.kind)),
      observation.confidence ? routeInspectorChip(_globalConfidence[observation.confidence] || observation.confidence, 'neutral') : '',
      observation.source ? routeInspectorMono(observation.source) : '',
      time ? '<span class="ri-chip warning">' + esc(t('冷却至')) + ' ' + esc(routeInspectorDate(time)) + '</span>' : ''
    ].filter(Boolean);
    return '<li><div class="ri-provider"><strong>' + esc(scopeText) + '</strong></div><div class="ri-chips">' + bits.join('') + '</div></li>';
  }).join('');
  const budgetRows = budgets.map(item =>
    '<li><div class="ri-provider"><strong>' + esc(item.providerId || t('未知')) + '</strong>' + routeInspectorMono(item.modelId || t('未知')) + '</div>' +
      routeInspectorChip('预算已耗尽', 'warning') + '</li>').join('');
  const observationNote = observations.length > 40
    ? '<div class="ri-hint">' + esc(t('已显示前 40 条，共 N 条').replace('N', formatNumber(observations.length))) + '</div>' : '';
  return '<div class="ri-subhead">' + esc(t('可用性与预算证据')) + '</div>' +
    '<div class="rp-evidence-grid">' +
      '<div class="rp-evidence-col"><div class="ri-sub-label">' + esc(t('已知观察数')) + ' · ' + formatNumber(observations.length) + '</div>' +
        (observationRows ? '<ul class="ri-state-list">' + observationRows + '</ul>' : '<div class="ri-empty">' + esc(t('没有任何活动观察')) + '</div>') + observationNote + '</div>' +
      '<div class="rp-evidence-col"><div class="ri-sub-label">' + esc(t('预算耗尽')) + ' · ' + formatNumber(budgets.length) + '</div>' +
        (budgetRows ? '<ul class="ri-state-list">' + budgetRows + '</ul>' : '<div class="ri-empty">' + esc(t('没有预算耗尽的 Provider / 模型')) + '</div>') + '</div>' +
    '</div>';
}

function routePreviewSummaryHTML(preview) {
  const combo = preview.combo;
  const runtime = preview.state && preview.state.runtimeState ? preview.state.runtimeState : {};
  const mode = routePreviewModeLabel(preview.policy.mode);
  const onlyFree = preview.policy.onlyFree
    ? (preview.policy.onlyFreeSource === 'preview_override' ? '仅免费（预览覆盖）' : '仅免费（全局配置）')
    : (preview.policy.onlyFreeSource === 'preview_override' ? '允许付费（预览覆盖）' : '允许付费（全局配置）');
  const session = preview.policy.sessionAffinityApplied
    ? routeInspectorChip('已应用', 'positive')
    : (preview.policy.sessionAffinityConfigured ? routeInspectorChip('配置开启，预览未应用', 'warning') : routeInspectorChip('关闭', 'neutral'));
  const modelValue = preview.resolvedModel && preview.clientModel && preview.clientModel !== preview.resolvedModel
    ? routeInspectorMono(preview.clientModel) + '<span class="ri-hint"> → </span>' + routeInspectorMono(preview.resolvedModel)
    : routeInspectorMono(preview.resolvedModel || preview.clientModel || t('未知'));
  return '<div class="ri-fact-grid">' +
    routeInspectorFact('请求模型', routeInspectorMono(preview.requestedModel || t('未知'))) +
    routeInspectorFact('客户端解析模型', modelValue) +
    routeInspectorFact('路由模式', '<div class="ri-chips">' + routeInspectorChip(mode, 'accent') +
      (combo ? routeInspectorChip(combo.name || combo.id, 'neutral') : '') +
      (preview.policy.pinned ? routeInspectorChip(preview.policy.pin || 'Provider 固定', 'warning') : '') + '</div>') +
    routeInspectorFact('轮询策略', routeInspectorMono(preview.policy.strategy || t('未知'))) +
    routeInspectorFact('Free-only', '<div class="ri-chips">' + routeInspectorChip(onlyFree, preview.policy.onlyFree ? 'positive' : 'neutral') + '</div>') +
    routeInspectorFact('分发模式', routeInspectorMono(preview.policy.dispatchMode || t('未知'))) +
    routeInspectorFact('会话亲和', '<div class="ri-chips">' + session + '</div>') +
    routeInspectorFact('快照时间 / 状态', '<div class="ri-chips">' + routeInspectorChip(routeInspectorDate(preview.state && preview.state.capturedAt), 'neutral') + routePreviewRuntimeChip(preview.state) + '</div>') +
    '</div>' +
    '<div class="ri-hint rp-state-hint">' + esc(t('运行时状态')) + ': ' + esc(runtime.backend || t('未知')) +
      (runtime.reason ? ' · ' + esc(runtime.reason) : '') + '</div>';
}

function routePreviewLimitationsHTML(preview) {
  const items = (preview.limitations || []).map(code =>
    '<li>' + esc(routePreviewLimitationLabel(code)) + '</li>').join('');
  return '<div class="ri-subhead">' + esc(t('限制')) + '</div>' +
    '<ul class="rp-limitations">' + items + '</ul>';
}

function renderRoutePreview() {
  const preview = _routePreviewData;
  const result = _('routePreviewResult');
  if (!preview || !result) return;
  result.innerHTML =
    routePreviewSummaryHTML(preview) +
    routePreviewSelectedHTML(preview) +
    routePreviewCandidatesHTML(preview) +
    routePreviewExclusionsHTML(preview) +
    routePreviewEvidenceHTML(preview) +
    routePreviewLimitationsHTML(preview);
}
