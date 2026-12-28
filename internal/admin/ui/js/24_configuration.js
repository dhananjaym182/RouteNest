// Provider configuration UX: inventories over the existing redacted read models.
// This is presentation only. Connection, account, provider and sync mutations
// remain with their original owners and permissions.
let _configurationCredentialFilter = '';
let _configurationProviderFilter = '';
let _configurationAccess = '';
function configurationOfferingPageSize() {
  return typeof window !== 'undefined' && window.matchMedia && window.matchMedia('(max-width:760px)').matches ? 10 : 20;
}
let _configurationOfferingLimit = configurationOfferingPageSize();
const _configurationModelTests = {};
let _configuredCredentialStatus = 'idle';

function configurationKey(providerId, modelId) { return JSON.stringify([String(providerId || ''), String(modelId || '')]); }
function configurationManageable(permission) { return typeof adminHasPermission !== 'function' || adminHasPermission(permission); }
function configurationOwnerKind(c) {
  if (c.id.startsWith('cline:')) return 'native-cline';
  if (c.kind === 'api_key') return 'api';
  return 'connection';
}
function configurationCredentials(data) {
  const seen = new Set();
  const instances = new Map(((data && data.instances) || []).map(p => [String(p.id), p]));
  return ((data && data.credentials) || []).flatMap(c => {
    // Session/public projections are provider state, not user accounts; keep
    // a native Cline API-key identity distinct from a same-email OAuth account.
    if (!c || !c.id || seen.has(c.id) || ['public', 'session'].includes(c.kind)) return [];
    seen.add(c.id);
    const ids = (c.providerIds || []).map(String);
    return [{ ...c, providerIds: ids, ownerKind: configurationOwnerKind(c), native: c.id.startsWith('cline:'),
      providerNames: ids.map(id => (instances.get(id) || {}).name || id) }];
  }).sort((a, b) => Number(b.native) - Number(a.native) || a.providerNames.join().localeCompare(b.providerNames.join()) || String(a.subject || a.id).localeCompare(String(b.subject || b.id)));
}
function configurationCredentialStatus(c) {
  const key = String(c.status || 'unknown');
  const label = { active: 'Active', expired: 'Expired', cooldown: 'Cooling down', disabled: 'Disabled', reauth_required: 'Reauthentication required', unknown: 'Unknown' }[key] || key;
  const tone = key === 'active' ? 'positive' : key === 'cooldown' ? 'warning' : key === 'unknown' ? 'unknown' : 'negative';
  return { label, tone };
}
function configurationCredentialFilterRows(rows) {
  const q = _configurationCredentialFilter.trim().toLowerCase();
  return rows.filter(c => (_configurationProviderFilter === '' || c.providerIds.includes(_configurationProviderFilter)) &&
    (!q || [c.subject, c.id, c.authFlow, c.kind, ...c.providerNames].join(' ').toLowerCase().includes(q)));
}
function configurationCredentialActions(c) {
  const test = c.native ? 'testAccount(' + globalJS(c.id.replace(/^cline:/, '')) + ',this)'
    : c.ownerKind === 'connection' ? 'testConnection(' + globalJS(c.id.replace(/^connection:/, '')) + ',this)'
    : 'testConfigurationCredential(this,' + globalJS(c.id) + ')';
  const edit = c.providerIds.map(id => '<button type="button" class="btn btn-sm" data-credential-action="edit" onclick="manageCredentialProvider(' + globalJS(id) + ')">' + esc(t('编辑 Provider')) + '</button>').join('');
  const remove = c.native ? '<span class="config-protected" title="' + escAttr(t('Native Cline connections are managed by their provider and cannot be deleted here')) + '">' + esc(t('Protected')) + '</span>'
    : c.ownerKind === 'connection' ? '<button type="button" class="btn btn-sm btn-danger" data-credential-action="delete" onclick="deleteConnection(' + globalJS(c.id.replace(/^connection:/, '')) + ')">' + esc(t('Delete')) + '</button>'
    : '';
  return '<div class="mgmt-actions config-actions">' +
    '<button type="button" class="btn btn-sm" data-credential-action="test" onclick="' + test + '">' + esc(t('Test')) + '</button>' +
    '<button type="button" class="btn btn-sm" data-credential-action="refresh" onclick="refreshConfigurationCredential(' + globalJS(c.id) + ',this)">' + esc(t('Refresh')) + '</button>' + edit + remove +
    '<span class="config-action-result" data-credential-result="' + escAttr(c.id) + '" role="status"></span></div>';
}
function configurationCredentialAuth(c) {
  if (c.native) return t('Cline OAuth');
  if (c.ownerKind === 'api') return t('API key');
  return (c.authFlow ? flowLabel(c.authFlow) : t({ oauth_account: 'OAuth', refresh_token: 'Refresh token', imported_token: 'Imported token' }[c.kind] || c.kind || 'Unknown')) + ' · ' + t('OAuth');
}
function configurationCredentialDetail(c) {
  if (!c) return;
  const box = _('credentialDetailBody'); if (!box) return;
  const title = _('credentialDetailTitle'); if (title) title.textContent = c.subject || c.id;
  const row = (label, value) => '<div class="detail-k">' + esc(t(label)) + '</div><div class="detail-v">' + value + '</div>';
  const models = Object.entries(c.modelCooldowns || {}).map(([id, at]) => '<div><code>' + esc(id) + '</code> · ' + esc(globalDate(at)) + '</div>').join('');
  box.innerHTML = '<div class="drawer-group"><div class="form-group-label">' + esc(t('Account')) + '</div><div class="detail-kv">' +
    row('Provider', esc(c.providerNames.join(' · ') || t('Unassigned'))) + row('Provider ID', '<code>' + esc(c.providerIds.join(', ') || '—') + '</code>') +
    row('Authentication', esc(configurationCredentialAuth(c))) + row('Connection type', esc(c.native ? t('Native OAuth') : c.ownerKind === 'api' ? t('API provider') : t('Provider connection'))) +
    row('Status', globalBadge(configurationCredentialStatus(c).label, configurationCredentialStatus(c).tone)) + row('Credential ID', '<code>' + esc(c.id) + '</code>') +
    row('Expires', esc(c.expiresAt ? globalDate(c.expiresAt) : '—')) + row('Cooldown', esc(c.cooldownUntil ? globalDate(c.cooldownUntil) : '—')) + '</div></div>' +
    '<div class="drawer-group"><div class="form-group-label">' + esc(t('Usage')) + '</div><div class="detail-kv">' + row('Requests', formatNumber(c.usageCount || 0)) + row('Tokens', formatTokenCount(c.totalTokens || 0)) + '</div></div>' +
    (models ? '<div class="drawer-group"><div class="form-group-label">' + esc(t('Model cooldowns')) + '</div><div class="detail-cooldowns">' + models + '</div></div>' : '') +
    (c.native ? '<div class="drawer-group"><div class="form-group-label">' + esc(t('Cline operations')) + '</div><div class="section-desc">' + esc(t('Cline account diagnostics and usage remain available on the Cline diagnostics tab.')) + '</div><div class="detail-actions"><button type="button" class="btn btn-sm" onclick="closeCredentialDetail();scrollToCredentialDiagnostics()">' + esc(t('Open Cline diagnostics')) + '</button></div></div>' : '') +
    '<div class="drawer-group"><div class="form-group-label">' + esc(t('Actions')) + '</div><div class="detail-actions">' + configurationCredentialActions(c) + '</div></div>' +
    '<div class="system-note drawer-note">' + esc(t('This redacted view never contains secrets.')) + '</div>';
  openDrawer('credentialDetail');
}
function scrollToCredentialDiagnostics() {
  if (typeof switchPageSubTab === 'function') switchPageSubTab('credentials', 'cline');
  const detail = document.getElementById('clineCredentialDiagnostics');
  if (detail) detail.scrollIntoView({ block: 'start' });
  if (typeof loadAccounts === 'function') loadAccounts();
}
async function testConfigurationCredential(btn, id) {
  const c = configurationCredentials(_globalData).find(item => item.id === id); if (!c || c.native || c.ownerKind === 'connection') return;
  const providerId = c.providerIds[0] || ''; const instance = ((_globalData && _globalData.instances) || []).find(p => p.id === providerId);
  const resultNode = document.querySelector('[data-credential-result="' + CSS.escape(id) + '"]');
  const original = btn ? btn.innerHTML : ''; if (btn) { btn.disabled = true; btn.innerHTML = '<span class="loading"></span>'; }
  try {
    if (!instance || !configurationManageable('provider.write')) throw new Error(t('Provider write permission is required for connectivity tests'));
    if (instance.runtimeBuiltin) { setupProviderInstance(providerId); toast(t('Provider settings opened. Use its Test action to check connectivity.'), 'info'); return; }
    const model = ((_globalData && _globalData.offerings) || []).find(o => String(o.providerId) === providerId && !o.disabled && !o.delisted);
    if (!model) throw new Error(t('Select and save a model on this provider before testing'));
    const d = await api('POST', '/providers/test', { id: providerId, model: model.modelId }); const r = d.data || {};
    if (resultNode) resultNode.innerHTML = renderTestResultHTML(!!r.ok, r.ok ? formatNumber(r.durationMs || 0) + 'ms' : (tx(r.error) || t('Failed')));
  } catch (e) { if (resultNode) resultNode.innerHTML = renderTestResultHTML(false, tx(e.message)); }
  finally { if (btn) { btn.disabled = false; btn.innerHTML = original; } }
}
async function refreshConfigurationCredential(id, btn) {
  const c = configurationCredentials(_globalData).find(item => item.id === id);
  const resultNode = document.querySelector('[data-credential-result="' + CSS.escape(String(id)) + '"]');
  const original = btn ? btn.innerHTML : ''; if (btn) { btn.disabled = true; btn.innerHTML = '<span class="loading"></span>'; }
  try {
    if (!c) throw new Error(t('Credential is no longer available'));
    if (c.native) { await refreshAllTokens(btn); await loadAccounts(); }
    else if (c.ownerKind === 'connection') await loadConnections(true);
    else await loadGlobal(false);
    if (resultNode) resultNode.textContent = t('Refreshed');
  } catch (e) { if (resultNode) resultNode.textContent = tx(e.message); }
  finally { if (btn) { btn.disabled = false; btn.innerHTML = original; } }
}
function openConfigurationCredentialDetail(id) {
  const c = configurationCredentials(_globalData).find(item => item.id === id); if (c) configurationCredentialDetail(c);
}
function renderConfigurationCredentials() {
  const box = _('configurationCredentials'); if (!box) return;
  if (!configurationManageable('credential.write')) { box.innerHTML = ''; return; }
  if (_configuredCredentialStatus === 'failed' && !_globalData) {
    box.innerHTML = '<div class="system-empty" role="alert"><strong>' + esc(t('Credentials are unavailable')) + '</strong><span>' + esc(t('Refresh to retry. Nothing has been reported as empty.')) + '</span><button type="button" class="btn btn-sm" onclick="refreshCredentials()">' + esc(t('Refresh')) + '</button></div>'; return;
  }
  if (!_globalData) { box.innerHTML = globalSkeleton(); return; }
  const all = configurationCredentials(_globalData); const rows = configurationCredentialFilterRows(all);
  const select = _('globalCredentialProviderFilter');
  if (select) {
    const ids = [...new Set(all.flatMap(c => c.providerIds))];
    select.innerHTML = '<option value="">' + esc(t('All providers')) + '</option>' + ids.map(id => '<option value="' + escAttr(id) + '">' + esc(globalProviderName(id)) + '</option>').join('');
    select.value = _configurationProviderFilter;
  }
  const summary = _('credentialSummary');
  if (summary) {
    const healthy = all.filter(c => c.status === 'active' && c.secretConfigured !== false).length;
    const attention = all.filter(c => c.status !== 'active' || c.secretConfigured === false).length;
    const kinds = new Set(all.map(c => c.ownerKind)).size;
    summary.innerHTML = [[all.length, '凭据总数'], [healthy, '活跃'], [attention, '需关注'], [kinds, '连接类型数']]
      .map(([value, label]) => '<div class="system-stat"><strong>' + formatNumber(value) + '</strong><span>' + esc(t(label)) + '</span></div>').join('');
  }
  if (!all.length) { box.innerHTML = '<div class="system-empty"><span>' + esc(t('尚无 Provider 凭据')) + '</span><button type="button" class="btn btn-sm btn-primary" onclick="openProviderSetup()">' + esc(t('连接账号')) + '</button></div>'; return; }
  if (!rows.length) { box.innerHTML = '<div class="system-empty"><span>' + esc(t('No credentials match these filters')) + '</span><button type="button" class="btn btn-sm" onclick="clearConfigurationCredentialFilters()">' + esc(t('Clear filters')) + '</button></div>'; return; }
  const table = rows.map(c => {
    const status = configurationCredentialStatus(c); const type = c.native ? ['Native Cline OAuth', 'accent'] : c.ownerKind === 'api' ? ['API provider', 'neutral'] : ['OAuth connection', 'neutral'];
    return '<tr data-credential-id="' + escAttr(c.id) + '">' +
      '<td><div class="mgmt-primary"><span class="mgmt-name" title="' + escAttr(c.subject || c.id) + '">' + esc(c.subject || c.id) + '</span><small class="mgmt-id">' + esc(configurationCredentialAuth(c)) + '</small></div></td>' +
      '<td><div class="mgmt-primary"><span class="mgmt-name" title="' + escAttr(c.providerNames.join(' · ') || t('Unassigned')) + '">' + esc(c.providerNames.join(' · ') || t('Unassigned')) + '</span>' + c.providerIds.map(id => '<code class="mgmt-id">' + esc(id) + '</code>').join('') + '</div></td>' +
      '<td>' + globalBadge(t(type[0]), type[1]) + '</td>' +
      '<td>' + globalBadge(status.label, status.tone) + (c.secretConfigured === false ? ' ' + globalBadge(t('Missing secret'), 'negative') : '') + '</td>' +
      '<td><button type="button" class="mgmt-link" onclick="openConfigurationCredentialDetail(' + globalJS(c.id) + ')">' + esc(t('Inspect')) + '</button></td>' +
      '<td>' + configurationCredentialActions(c) + '</td></tr>';
  }).join('');
  const compact = rows.map(c => {
    const status = configurationCredentialStatus(c);
    return '<article class="credential-compact-item" data-credential-id="' + escAttr(c.id) + '"><div class="pc-line1"><strong>' + esc(c.providerNames.join(' · ')) + '</strong>' + globalBadge(status.label, status.tone) + '</div>' +
      '<div class="pc-line2"><span>' + esc(c.subject || c.id) + '</span><span>' + esc(configurationCredentialAuth(c)) + '</span><span>' + esc(c.native ? 'Native Cline OAuth' : c.ownerKind === 'api' ? 'API provider' : 'OAuth connection') + '</span></div>' +
      '<div class="pc-actions">' + configurationCredentialActions(c) + '</div></article>';
  }).join('');
  box.innerHTML = '<div class="mgmt-table-wrap credential-table-wrap"><table class="mgmt-table credential-table"><caption class="sr-only">' + esc(t('Provider credentials')) + '</caption><thead><tr>' +
    '<th>' + esc(t('Account')) + '</th><th>Provider</th><th>' + esc(t('Connection type')) + '</th><th>' + esc(t('Status')) + '</th><th>' + esc(t('Details')) + '</th><th>' + esc(t('Actions')) + '</th></tr></thead><tbody>' + table + '</tbody></table></div>' +
    '<div class="credential-compact-list">' + compact + '</div>';
}
function setConfigurationCredentialFilter(value) { _configurationCredentialFilter = String(value || ''); renderConfigurationCredentials(); }
function clearConfigurationCredentialFilters() { _configurationCredentialFilter = ''; _configurationProviderFilter = ''; const input = _('credentialUnifiedSearch'); if (input) input.value = ''; renderConfigurationCredentials(); }

function configurationModelRows(data) {
  const instances = new Map(((data && data.instances) || []).map(p => [String(p.id), p]));
  const credentials = configurationCredentials(data);
  const now = Date.now();
  return ((data && data.offerings) || []).filter(o => {
    const provider = instances.get(String(o.providerId));
    return provider && (_configurationProviderFilter === '' || String(o.providerId) === _configurationProviderFilter) &&
      (!_configurationAccess || String(o.access || 'unknown') === _configurationAccess);
  }).map(o => {
    const key = configurationKey(o.providerId, o.modelId); const instance = instances.get(String(o.providerId));
    const bound = credentials.filter(c => c.providerIds.includes(String(o.providerId)));
    const q = String(o.qualifiedId || (String(o.providerId) + '/' + o.modelId));
    const subject = c => c.subject || c.email || c.id;
    const available = c => {
      if (c.status !== 'active' || c.secretConfigured === false) return false;
      const expiry = globalTime(c.expiresAt);
      if (expiry && expiry.getTime() <= now && !c.refreshable) return false;
      const cooldown = globalTime(c.modelCooldowns && c.modelCooldowns[o.modelId]);
      return !cooldown || cooldown.getTime() <= now;
    };
    const availability = bound.filter(available).map(c => subject(c));
    const accounts = availability.length;
    const state = o.disabled ? ['Disabled', 'negative'] : o.delisted ? ['Delisted', 'negative'] : !instance.enabled || !o.providerEnabled ? ['Provider disabled', 'negative'] : ['Enabled', 'positive'];
    return { ...o, key, provider: instance, qualifiedId: q, availableAccounts: accounts, availableAccountSubjects: availability, boundAccounts: bound, state, result: _configurationModelTests[key] || null };
  }).sort((a, b) => String(a.modelId).localeCompare(String(b.modelId), LC(), { numeric: true }) || String(a.providerId).localeCompare(String(b.providerId)));
}
function configurationCapabilities(row) {
  const ev = row.capabilityEvidence || {};
  const list = [];
  const modalities = (ev.inputModalities && ev.inputModalities.values) || row.inputModalities || [];
  if (modalities.includes('image')) list.push(t('Vision'));
  if (Array.isArray(row.thinkingLevels) && row.thinkingLevels.length) list.push(t('Reasoning'));
  if (ev.toolUse && ev.toolUse.value) list.push(t('Tool calling'));
  return list.length ? list.join(' · ') : t('Unknown');
}
function configurationModelActions(row) {
  const can = (permission, action, label, extra) => configurationManageable(permission) ? '<button type="button" class="btn btn-sm' + (extra ? ' ' + extra : '') + '" data-offering-action="' + action + '" onclick="' + action + '">' + esc(t(label)) + '</button>' : '';
  const test = configurationManageable('provider.write')
    ? '<button type="button" class="btn btn-sm" data-offering-action="test" onclick="testConfigurationModel(' + escAttr(JSON.stringify(row.providerId)) + ',' + escAttr(JSON.stringify(row.modelId)) + ',this)">' + esc(t('Test')) + '</button>'
    : '';
  const refresh = configurationManageable('provider.write')
    ? '<button type="button" class="btn btn-sm" data-offering-action="refresh" onclick="refreshConfigurationModel(' + escAttr(JSON.stringify(row.providerId)) + ',' + escAttr(JSON.stringify(row.modelId)) + ',this)">' + esc(t('Refresh')) + '</button>'
    : '';
  const edit = row.provider.runtimeBuiltin ? '<button type="button" class="btn btn-sm" data-offering-action="edit" onclick="setupProviderInstance(' + escAttr(JSON.stringify(row.providerId)) + ')">' + esc(t('编辑 Provider')) + '</button>'
    : can('provider.write', 'editProvider(' + escAttr(JSON.stringify(row.providerId)) + ')', '编辑 Provider');
  return '<div class="mgmt-actions config-actions">' + test + refresh + edit + '</div>';
}
function overlayConfigurationModelActions(host, row) {
  if (!host) return;
  const cell = host.querySelector('td:last-child .mgmt-actions');
  if (cell) cell.innerHTML = configurationModelActions(row);
}
function testConfigurationModel(providerId, modelId, btn) {
  const key = configurationKey(providerId, modelId); const outputs = document.querySelectorAll('[data-offering-result="' + CSS.escape(key) + '"]');
  const original = btn ? btn.innerHTML : ''; if (btn) { btn.disabled = true; btn.innerHTML = '<span class="loading"></span>'; }
  outputs.forEach(out => { out.textContent = t('测试中…'); });
  return api('POST', '/models/test', { model: modelId, providerId: providerId }).then(d => {
    const r = d.data || {}; const text = r.ok ? (String(r.providerId || providerId) + ' · ' + formatNumber(r.durationMs || 0) + 'ms') : (tx(r.error) || t('Failed'));
    _configurationModelTests[key] = { ok: !!r.ok, text, at: Date.now() };
    outputs.forEach(out => { out.innerHTML = renderTestResultHTML(!!r.ok, text); });
    return r;
  }).catch(e => {
    const text = tx(e.message) || t('Failed'); _configurationModelTests[key] = { ok: false, text, at: Date.now() };
    outputs.forEach(out => { out.textContent = text; });
    return null;
  }).finally(() => { if (btn) { btn.disabled = false; btn.innerHTML = original; } });
}
async function refreshConfigurationModel(providerId, modelId, btn) {
  const key = configurationKey(providerId, modelId); const outputs = document.querySelectorAll('[data-offering-result="' + CSS.escape(key) + '"]');
  const config = _globalData.instances.find(p => String(p.id) === String(providerId)); if (!config) return;
  outputs.forEach(out => { out.textContent = t('刷新中…'); });
  try {
    if (!config.runtimeBuiltin) {
      if (!configurationManageable('provider.write')) throw new Error(t('需要 Provider 写入权限'));
      await api('POST', '/providers/recheck', { id: providerId });
    }
    await Promise.all([loadGlobal(false), typeof loadModels === 'function' ? loadModels() : Promise.resolve()]);
    outputs.forEach(out => { out.textContent = t('已刷新'); });
  } catch (e) { outputs.forEach(out => { out.textContent = tx(e.message); }); }
}
function setConfigurationProviderFilter(value) {
  _configurationProviderFilter = String(value || '');
  if (_globalData) { renderConfigurationCredentials(); if (typeof renderGlobal === 'function') renderGlobal(); if (typeof renderModelList === 'function') renderModelList(); }
}
function setConfigurationModelAccess(value) { _configurationAccess = String(value || ''); _configurationOfferingLimit = configurationOfferingPageSize(); if (typeof renderModelList === 'function') renderModelList(); }
function configurationOfferingModel(modelId) {
  return ((_globalData && _globalData.offerings) || []).find(o => o.modelId === modelId) || {};
}
function configurationEnhanceModels() {
  if (!_globalData || typeof document === 'undefined') return;
  const rows = configurationModelRows(_globalData); const byKey = new Map(rows.map(row => [String(row.providerId) + '\u0000' + row.modelId, row]));
  document.querySelectorAll('#globalOfferings tbody tr').forEach(tr => {
    const providerId = tr.querySelector('td:nth-child(2) code'); const name = tr.querySelector('.mono-heading'); if (!providerId || !name) return;
    overlayConfigurationModelActions(tr, byKey.get(providerId.textContent + '\u0000' + name.textContent) || null);
  });
  document.querySelectorAll('#modelsList .model-row').forEach(row => {
    if (!row.querySelector('[data-focus="test"]') && !row.dataset.configEnhanced) return;
    const modelId = row.dataset.modelId; const offerings = ((_globalData && _globalData.offerings) || []).filter(o => o.modelId === modelId && !o.disabled && !o.delisted);
    const actions = row.querySelector('.model-row-actions'); if (!actions) return;
    if (!actions.querySelector('[data-focus="test"]')) return;
    // Preserve the existing logical-wide switch and metadata editor. For an
    // unambiguous offering, use the independent target-aware connectivity API.
    const testButton = actions.querySelector('[data-focus="test"]');
    if (testButton && offerings.length === 1) {
      testButton.dataset.offeringTest = '1'; testButton.title = t('Test this provider offering independently of routing defaults');
      testButton.onclick = event => { event.stopPropagation(); const p = actions.querySelector('[data-offering-test-result]'); if (p) p.innerHTML = ''; testConfigurationModel(offerings[0].providerId, modelId, testButton); };
    } else if (offerings.length > 1) {
      testButton.dataset.offeringsTest = '1';
      testButton.title = t('测试模型。请在下方选择具体 Provider offering 进行独立连通性测试。');
      testButton.onclick = event => { event.stopPropagation(); showConfigurationOfferingsForModel(modelId); };
    } else {
      const p = actions.querySelector('[data-offering-test-result]');
      if (p) p.innerHTML = '';
      testButton.title = t('Test a model. Choose a provider offer below for independent connectivity.');
      testButton.onclick = event => { event.stopPropagation(); const button = actions.querySelector('[data-focus="test"]'); if (button) testModelRow(modelId, button); };
    }
    if (testButton && !testButton.querySelector('[data-offering-test-result]')) {
      const outcome = document.createElement('span'); outcome.setAttribute('data-offering-test-result', ''); outcome.className = 'config-result'; testButton.parentElement.appendChild(outcome);
    }
  });
}
function showConfigurationOfferingsForModel(modelId) {
  const input = _('configurationOfferingSearch');
  if (input) input.value = String(modelId || '');
  _configurationProviderFilter = '';
  _configurationAccess = '';
  const access = _('configurationOfferingAccess'); if (access) access.value = '';
  if (typeof switchPageSubTab === 'function') switchPageSubTab('modelviews', 'catalog');
  renderConfigurationModels();
  const target = _('configurationOfferingSearch'); if (target) { target.focus(); target.scrollIntoView({ block: 'nearest' }); }
}
function configurationOfferingDetailsHTML(row) {
  return '<dl class="config-kv"><div><dt>' + esc(t('Provider ID')) + '</dt><dd><code>' + esc(row.providerId) + '</code></dd></div><div><dt>' + esc(t('Raw model ID')) + '</dt><dd><code>' + esc(row.modelId) + '</code></dd></div>' +
    '<div><dt>' + esc(t('Qualified name')) + '</dt><dd><code>' + esc(row.qualifiedId) + '</code></dd></div><div><dt>' + esc(t('Routing family alias')) + '</dt><dd>' + (row.familyQualifiedId ? '<code>' + esc(row.familyQualifiedId) + '</code>' : '—') + '</dd></div>' +
    '<div><dt>' + esc(t('Endpoint')) + '</dt><dd><code>' + esc(row.provider.baseURL || '—') + '</code></dd></div><div><dt>' + esc(t('Account availability')) + '</dt><dd>' + esc(row.boundAccounts.map(c => (c.subject || c.id) + ' · ' + configurationCredentialStatus(c).label).join('; ') || t('No credentials projected')) + '</dd></div></dl>' +
    (row.capabilityEvidence ? globalCapabilityEvidenceHTML(row.capabilityEvidence) : '');
}
function configurationOfferingCardHTML(row) {
  const mapped = row.upstreamModelId && row.upstreamModelId !== row.modelId ? ' → ' + row.upstreamModelId : '';
  const access = globalBadge(t(_globalAccess[row.access || 'unknown'] || '未知'), accessTone(row.access || 'unknown'));
  const state = globalBadge(t(_globalStatuses[row.state[0]] || row.state[0]), row.state[1]);
  const limits = (row.context ? formatTokenCount(row.context) : '—') + ' / ' + (row.output ? formatTokenCount(row.output) : '—');
  return '<article class="config-offering-card" data-offering-key="' + escAttr(row.key) + '">' +
    '<div class="pc-head"><button type="button" class="mgmt-link pc-model-link" onclick="copyText(' + globalJS(row.qualifiedId) + ')" title="' + escAttr(t('复制带 Provider 前缀的客户端模型名')) + '"><code>' + esc(row.qualifiedId) + '</code></button>' +
      '<div class="pc-badges">' + access + state + '</div></div>' +
    '<div class="pc-subline"><span>' + esc(row.provider.name) + '</span><span class="pc-dot" aria-hidden="true">·</span><span>' + esc(t(row.provider.runtimeBuiltin ? '内置' : '自定义')) + '</span></div>' +
    '<div class="pc-meta-grid">' +
      '<div class="pc-meta"><span class="pc-meta-label">' + esc(t('模型身份')) + '</span><strong class="pc-meta-value"><code>' + esc(row.modelId + mapped) + '</code></strong></div>' +
      '<div class="pc-meta"><span class="pc-meta-label">' + esc(t('限制')) + '</span><strong class="pc-meta-value" title="' + escAttr(t('上下文') + ' / ' + t('输出')) + '">' + esc(limits) + '</strong></div>' +
      '<div class="pc-meta"><span class="pc-meta-label">' + esc(t('可用账号')) + '</span><strong class="pc-meta-value">' + formatNumber(row.availableAccounts) + ' / ' + formatNumber(row.boundAccounts.length) + '</strong></div>' +
      '<div class="pc-meta"><span class="pc-meta-label">' + esc(t('能力')) + '</span><strong class="pc-meta-value">' + esc(configurationCapabilities(row)) + '</strong></div>' +
    '</div>' +
    '<div class="pc-actions"><div class="mgmt-actions config-actions">' + configurationModelActions(row) + '</div><span class="config-result" data-offering-result="' + escAttr(row.key) + '" role="status">' + (row.result ? renderTestResultHTML(row.result.ok, row.result.text) : '') + '</span></div>' +
    '<details class="config-offering-card-detail"><summary>' + esc(t('Availability, identities and capabilities')) + '</summary>' + configurationOfferingDetailsHTML(row) + '</details></article>';
}
function refreshModelsPage() {
  loadGlobal(true);
  loadModels();
  if (typeof loadProviderFamilies === 'function') loadProviderFamilies(true).catch(() => {});
}
function onConfigurationOfferingSearch() { _configurationOfferingLimit = configurationOfferingPageSize(); renderConfigurationModels(); }
function showMoreConfigurationOfferings() { _configurationOfferingLimit += configurationOfferingPageSize(); renderConfigurationModels(); }
function renderConfigurationModels() {
  const box = _('configurationOfferingList'); if (!box) return;
  if (!_globalData) { box.innerHTML = globalSkeleton(); return; }
  const filterInput = _('configurationOfferingSearch'); const query = String((filterInput && filterInput.value) || '').trim().toLowerCase();
  const all = configurationModelRows(_globalData);
  const rows = all.filter(row => !query || [row.modelId, row.upstreamModelId, row.qualifiedId, row.familyQualifiedId, row.provider.name, row.providerId, row.provider.description].filter(Boolean).join(' ').toLowerCase().includes(query));
  const shown = rows.slice(0, _configurationOfferingLimit);
  const select = _('configurationOfferingProvider');
  if (select) { const ids = [...new Set(all.map(r => String(r.providerId)))]; select.innerHTML = '<option value="">' + esc(t('全部 Provider')) + '</option>' + ids.map(id => '<option value="' + escAttr(id) + '">' + esc(globalProviderName(id)) + '</option>').join(''); select.value = _configurationProviderFilter; }
  const summary = _('configurationOfferingSummary');
  if (summary) summary.textContent = all.length ? t('正在显示') + ' ' + shown.length + ' / ' + rows.length + ' ' + t('条 Provider 模型授权') : '';
  if (!rows.length) {
    box.innerHTML = '<div class="system-empty"><strong>' + esc(t(all.length ? '没有符合筛选条件的模型授权' : '尚未发现 Provider 模型授权')) + '</strong>' +
      (all.length ? '<button type="button" class="btn btn-sm" onclick="clearConfigurationOfferingFilters()">' + esc(t('清除筛选')) + '</button>' :
        '<span>' + esc(t('请先连接 Provider，再同步或发现模型。')) + '</span><button type="button" class="btn btn-sm btn-primary" onclick="openProviderSetup()">' + esc(t('连接 Provider')) + '</button>') + '</div>'; return;
  }
  const table = shown.map(row => {
    const mapped = row.upstreamModelId && row.upstreamModelId !== row.modelId ? '<small class="mgmt-id">→ ' + esc(row.upstreamModelId) + '</small>' : '';
    const access = globalBadge(t(_globalAccess[row.access || 'unknown'] || '未知'), accessTone(row.access || 'unknown'));
    return '<tbody class="config-offering" data-offering-key="' + escAttr(row.key) + '"><tr>' +
      '<td><button type="button" class="mgmt-provider-name" onclick="toggleConfigurationOffering(this)" aria-expanded="false" title="' + escAttr(t('展开模型详情')) + '">' + uiIcon('caretRight') + '</button></td>' +
      '<td><div class="mgmt-primary"><button type="button" class="mgmt-link" onclick="copyText(' + globalJS(row.qualifiedId) + ')" title="' + escAttr(t('复制带 Provider 前缀的客户端模型名')) + '"><code>' + esc(row.qualifiedId) + '</code></button><small class="mgmt-id" title="' + escAttr(t('原始上游模型 ID')) + '">' + esc(row.modelId) + '</small>' + mapped + '</div></td>' +
      '<td><div class="mgmt-primary"><span class="mgmt-name">' + esc(row.provider.name) + '</span><code class="mgmt-id">' + esc(row.providerId) + '</code></div></td>' +
      '<td>' + access + (row.allowanceVerified ? '<small class="mgmt-id">' + esc(t('授权已验证')) + '</small>' : '') + '</td>' +
      '<td>' + (row.context ? formatTokenCount(row.context) : '—') + '<small class="mgmt-id">' + esc(t('输出')) + ' ' + (row.output ? formatTokenCount(row.output) : '—') + '</small></td>' +
      '<td><span class="config-capabilities">' + esc(configurationCapabilities(row)) + '</span></td>' +
      '<td>' + globalBadge(t(row.state[0]), row.state[1]) + (row.tierSignal && row.tierSignal !== 'manual' ? '<small class="mgmt-id">' + esc(t(_tierSignals[row.tierSignal] || row.tierSignal)) + '</small>' : '') + '</td>' +
      '<td><span class="config-account-count ' + (row.availableAccounts ? 'ok' : 'warn') + '">' + formatNumber(row.availableAccounts) + ' / ' + formatNumber(row.boundAccounts.length) + '</span><small class="mgmt-id">' + esc(t('可用账号')) + '</small></td>' +
      '<td><div class="mgmt-actions config-actions">' + configurationModelActions(row) + '</div><span class="config-result" data-offering-result="' + escAttr(row.key) + '" role="status">' + (row.result ? renderTestResultHTML(row.result.ok, row.result.text) : '') + '</span></td></tr>' +
      '<tr class="config-offering-detail" hidden><td colspan="9"><details class="config-offering-more"><summary>' + esc(t('可用性、身份与能力')) + '</summary>' + configurationOfferingDetailsHTML(row) + '</details></td></tr></tbody>';
  }).join('');
  const more = rows.length > shown.length ? '<div class="offerings-more"><span class="hint-xs">' + esc(t('正在显示')) + ' ' + shown.length + ' / ' + rows.length + '</span><button type="button" class="btn btn-sm" data-offering-more onclick="showMoreConfigurationOfferings()">' + esc(t('显示更多')) + '</button></div>' : '';
  box.innerHTML = '<div class="mgmt-table-wrap offering-table-wrap"><table class="mgmt-table config-offering-table"><caption class="sr-only">' + esc(t('各 Provider 模型授权')) + '</caption><thead><tr>' +
    '<th aria-label="' + escAttr(t('展开')) + '"></th><th>' + esc(t('模型身份')) + '</th><th>Provider</th><th>' + esc(t('访问类别')) + '</th><th>' + esc(t('限制')) + '</th><th>' + esc(t('能力')) + '</th><th>' + esc(t('状态')) + '</th><th>' + esc(t('账号数量')) + '</th><th>' + esc(t('操作')) + '</th></tr></thead>' + table + '</table></div>' +
    '<div class="config-offering-cards">' + shown.map(configurationOfferingCardHTML).join('') + '</div>' + more;
}
function toggleConfigurationOffering(btn) {
  const body = btn.closest('tbody'); const detail = body && body.querySelector('.config-offering-detail'); if (!detail) return;
  const open = detail.hidden; detail.hidden = !open; btn.setAttribute('aria-expanded', open ? 'true' : 'false'); btn.classList.toggle('open', open);
  btn.title = open ? t('收起模型详情') : t('展开模型详情');
}
function clearConfigurationOfferingFilters() { _configurationProviderFilter = ''; _configurationAccess = ''; _configurationOfferingLimit = configurationOfferingPageSize(); const input = _('configurationOfferingSearch'); if (input) input.value = ''; const access = _('configurationOfferingAccess'); if (access) access.value = ''; renderConfigurationModels(); renderConfigurationCredentials(); }
// Credentials subtab transitions are owned by switchPageSubTab so the active
// tab, subpage, URL hash and sidebar highlight cannot diverge.
