// Provider-family identity, catalog routing defaults, and legacy review.
// Families describe client routing identity; all displayed route facts remain
// attached to their provider-instance offerings.
function pfT(text) {
  if (typeof LANG !== 'undefined' && LANG === 'zh' && typeof I18N_REV !== 'undefined' && I18N_REV[text]) return I18N_REV[text];
  return t(text);
}
let _providerFamilyData = null;
let _providerFamilyLoaded = false;
let _providerFamilyLoad = null;
let _providerFamilyError = '';
let _providerFamilyMigrationPreview = null;
let _providerFamilyMigrationChoices = { familyJoins: {}, rawModelDefaults: {}, comboEntryFamilies: {} };
let _providerFamilyMigrationBusy = false;

async function loadProviderFamilies(force) {
  if (_providerFamilyLoad) return _providerFamilyLoad;
  if (_providerFamilyLoaded && !force) return _providerFamilyData;
  _providerFamilyLoad = (async () => {
    try {
      const response = await api('GET', '/provider-families');
      const data = response && response.data;
      if (!data || !Array.isArray(data.families) || !Array.isArray(data.offerings)) throw new Error(pfT('Provider family response is invalid'));
      _providerFamilyData = {
        families: data.families,
        offerings: data.offerings,
        migration: data.migration || {},
        defaultProviderByModel: data.defaultProviderByModel || {},
      };
      _providerFamilyLoaded = true;
      _providerFamilyError = '';
      if (typeof renderProviderInventoryFamilySummary === 'function' && typeof _globalData !== 'undefined' && _globalData) {
        renderProviderInventoryFamilySummary(_globalData);
      }
      if (typeof renderModelList === 'function' && typeof _cachedModels !== 'undefined' && _cachedModels) renderModelList();
      if (typeof renderProviderFamilyControl === 'function') renderProviderFamilyControl();
      return _providerFamilyData;
    } catch (error) {
      _providerFamilyLoaded = true;
      _providerFamilyError = error && error.message || pfT('Provider families are unavailable');
      _providerFamilyData = null;
      if (typeof renderModelList === 'function' && typeof _cachedModels !== 'undefined' && _cachedModels) renderModelList();
      throw error;
    } finally {
      _providerFamilyLoad = null;
    }
  })();
  return _providerFamilyLoad;
}

function providerFamilyRows() {
  return _providerFamilyData && Array.isArray(_providerFamilyData.families) ? _providerFamilyData.families : [];
}

function providerFamilyCatalogRows() {
  return (_providerFamilyData && Array.isArray(_providerFamilyData.offerings) ? _providerFamilyData.offerings : [])
    .filter(row => row && row.familyId && row.modelId)
    .map(row => ({ ...row, instances: Array.isArray(row.instances) ? row.instances.slice() : [] }))
    .sort((left, right) => String(left.qualifiedId || '').localeCompare(String(right.qualifiedId || ''), LC(), { numeric: true }));
}

function providerFamilyByID(id) {
  return providerFamilyRows().find(family => family.id === id) || null;
}

function providerFamilyPrefixPreview(name) {
  let prefix = String(name || '').trim().toLowerCase().replace(/[^a-z0-9]/g, '').replace(/^[0-9]+/, '');
  if (!prefix) prefix = 'pf';
  if (prefix.length === 1) prefix = 'p' + prefix;
  prefix = prefix.slice(0, 2);
  const reserved = new Set(providerFamilyRows().map(family => family.prefix));
  if (typeof _tunBaseCfg !== 'undefined' && _tunBaseCfg && _tunBaseCfg.providerModelPrefixes) {
    Object.keys(_tunBaseCfg.providerModelPrefixes).forEach(value => reserved.add(value));
  }
  if (!reserved.has(prefix)) return prefix;
  let suffix = 2;
  while (reserved.has(prefix + '_' + suffix)) suffix++;
  return prefix + '_' + suffix;
}

function providerFamilyChoiceValue() {
  const select = _('provFamily');
  return select ? String(select.value || '__new__') : '__new__';
}

function providerFamilyFormValue() {
  const selected = providerFamilyChoiceValue();
  return selected === '__new__' ? '' : selected;
}

function renderProviderFamilyControl(provider) {
  const select = _('provFamily');
  if (!select) return;
  if (arguments.length && !provider) _provFamilyChoice = '__new__';
  const currentProvider = arguments.length ? provider : (typeof _provBaseData !== 'undefined' ? _provBaseData : null);
  const editing = !!(currentProvider && currentProvider.id);
  const definitionID = typeof _provDefinitionID === 'undefined' ? '' : String(_provDefinitionID || '');
  const boundDefinition = definitionID && providerFamilyRows().find(family => family.definitionId === definitionID);
  const fixedID = editing ? String(currentProvider.familyId || '') : (boundDefinition ? String(boundDefinition.id) : '');
  const priorChoice = typeof _provFamilyChoice === 'string' ? _provFamilyChoice : '';
  const chosen = fixedID || priorChoice || '__new__';
  const families = providerFamilyRows().filter(family => !family.tombstoned || family.id === chosen)
    .slice().sort((left, right) => String(left.name || left.id).localeCompare(String(right.name || right.id), LC(), { sensitivity: 'base' }));
  select.innerHTML = '<option value="__new__">' + esc(pfT('New provider family')) + '</option>' + families.map(family =>
    '<option value="' + escAttr(family.id) + '">' + esc(family.name || family.id) + ' · ' + esc(family.prefix) + '/ · ' + esc(family.id) + (family.tombstoned ? ' · ' + esc(pfT('Reserved')) : '') + '</option>').join('');
  select.value = chosen;
  select.disabled = editing || !!boundDefinition;
  if (!select.value) select.value = '__new__';
  _provFamilyChoice = select.value;
  const family = providerFamilyByID(select.value);
  const name = _('provFamilyName'), prefix = _('provFamilyPrefix'), preview = _('provFamilyPreview');
  if (name) name.textContent = family ? (family.name || family.id) : (select.value === '__new__' ? pfT('New provider family') : '—');
  if (prefix) prefix.textContent = family ? family.prefix + '/' : providerFamilyPrefixPreview(_('provName') && _('provName').value);
  if (preview) {
    preview.textContent = family ? pfT('Family alias') + ': ' + family.prefix + '/' :
      pfT('Preview only; the server reserves the final prefix on save') + ': ' + providerFamilyPrefixPreview(_('provName') && _('provName').value) + '/';
  }
  const confirmWrap = _('provFamilyJoinConfirmWrap');
  const confirm = _('provFamilyJoinConfirm');
  const needsJoinConfirm = !editing && !boundDefinition && !!family;
  if (confirmWrap) confirmWrap.hidden = !needsJoinConfirm;
  if (!needsJoinConfirm && confirm) confirm.checked = false;
  const note = _('provFamilyIdentityNote');
  if (note) {
    note.textContent = editing ? pfT('Provider family is immutable after save. Instance settings and accounts remain separate.') :
      boundDefinition ? pfT('This preset is assigned to its registered provider family.') :
        pfT('A new provider gets its own family unless you deliberately join an existing family.');
  }
}

function onProviderFamilyChoiceChange() {
  _provFamilyChoice = providerFamilyChoiceValue();
  const confirm = _('provFamilyJoinConfirm');
  if (confirm) confirm.checked = false;
  renderProviderFamilyControl();
  if (typeof refreshSaveBar === 'function') refreshSaveBar();
}

function providerFamilyJoinConfirmed() {
  if (typeof _editingProviderId === 'string' && _editingProviderId) return true;
  if (typeof _provDefinitionID === 'string' && _provDefinitionID) return true;
  if (!providerFamilyFormValue()) return true;
  const confirm = _('provFamilyJoinConfirm');
  return !!(confirm && confirm.checked);
}

function providerFamilyModelMatches(row, query) {
  if (!query) return true;
  const values = [row.modelId, row.qualifiedId, row.familyName, row.familyId];
  (row.instances || []).forEach(instance => values.push(instance.providerName, instance.providerId, instance.upstreamModelId));
  return values.filter(Boolean).join(' ').toLowerCase().includes(query);
}

function providerFamilyCatalogHTML(row) {
  const modelID = String(row.modelId || '');
  const qualifiedID = String(row.qualifiedId || ((row.prefix || '') + '/' + modelID));
  const children = row.instances || [];
  const eligible = Number(row.eligibleCount) || 0;
  const total = Number(row.instanceCount) || children.length;
  const defaultFamily = _providerFamilyData && _providerFamilyData.defaultProviderByModel && _providerFamilyData.defaultProviderByModel[modelID];
  const peers = providerFamilyCatalogRows().filter(item => item.modelId === modelID);
  const options = '<option value=""' + (!peers.some(item => item.familyId === defaultFamily) ? ' selected' : '') + '>' + esc(pfT('Choose a family')) + '</option>' + peers.map(item => '<option value="' + escAttr(item.familyId) + '"' + (item.familyId === defaultFamily ? ' selected' : '') + '>' +
    esc((item.familyName || item.familyId) + ' · ' + item.qualifiedId) + '</option>').join('');
  const access = row.accessSummary || pfT('Varies');
  const cost = row.costSummary || pfT('Varies');
  const details = children.map(instance => {
    const active = !!instance.providerEnabled && !instance.disabled && !instance.delisted && (!instance.status || instance.status === 'active');
    return '<div class="provider-family-child"><div class="provider-family-child-title"><strong>' + esc(instance.providerName || instance.providerId) +
      '</strong><code>' + esc(instance.providerId) + '</code></div><div class="provider-family-child-facts">' +
      '<span>' + esc(pfT('Upstream model')) + ' <code>' + esc(instance.upstreamModelId || modelID) + '</code></span>' +
      '<span>' + esc(pfT('Access')) + ': ' + esc(instance.access || pfT('Unknown state')) + '</span>' +
      '<span>' + esc(pfT('Context')) + ': ' + esc(instance.context ? formatTokenCount(instance.context) : '—') + '</span>' +
      '<span class="provider-family-eligibility ' + (active ? 'is-available' : 'is-unavailable') + '">' + esc(pfT(active ? 'Eligible' : 'Unavailable')) + '</span></div></div>';
  }).join('');
  const status = eligible === total && total > 0 ? 'available' : eligible > 0 ? 'partial' : 'unavailable';
  const defaultControl = peers.length ? '<label class="provider-family-default"><span>' + esc(pfT('Default for bare model ID')) + '</span><select aria-label="' + escAttr(pfT('Default family for') + ' ' + modelID) + '" onchange="setDefaultProviderFamily(' + globalJS(modelID) + ', this.value)">' + options + '</select></label>' : '';
  return '<article class="provider-family-model" data-family-id="' + escAttr(row.familyId) + '" data-model-id="' + escAttr(modelID) + '">' +
    '<div class="provider-family-model-main"><div class="provider-family-model-id"><button type="button" class="model-provider-name provider-family-qualified" onclick="copyText(' + globalJS(qualifiedID) + ')" aria-label="' + escAttr(pfT('Copy model name') + ': ' + qualifiedID) + '"><code>' + esc(qualifiedID) + '</code></button><span>' + esc(pfT('Raw model ID')) + ' <code>' + esc(modelID) + '</code></span></div>' +
      '<div class="provider-family-model-facts"><span>' + esc(row.familyName || row.familyId) + '</span><code>' + esc(row.familyId) + '</code>' +
        '<span>' + esc(pfT(status === 'available' ? 'Available' : status === 'partial' ? 'Partially available' : 'Unavailable')) + ' · ' + eligible + '/' + total + ' ' + esc(pfT('instances')) + '</span>' +
        '<span>' + esc(pfT('Access')) + ': ' + esc(access) + '</span><span>' + esc(pfT('Cost')) + ': ' + esc(cost) + '</span></div>' + defaultControl +
    '</div><details class="provider-family-model-details"><summary>' + esc(pfT('Provider instances')) + ' · ' + total + '</summary><div class="provider-family-child-list">' +
      (details || '<span class="hint-sm">' + esc(pfT('No provider instances')) + '</span>') + '</div></details></article>';
}

// Provider family routing is an added dimension, not a replacement for the
// catalog: the rows above stay the place to toggle, test and edit a model, and
// the family section below carries identity, defaults and instance mapping.
function renderProviderFamilyCatalogSection() {
  const host = _('modelFamilySection');
  if (!host) return;
  if (typeof renderProviderFamilyModelCatalog !== 'function') { host.hidden = true; host.innerHTML = ''; return; }
  if (renderProviderFamilyModelCatalog(host)) { host.hidden = false; return; }
  host.hidden = true;
  host.innerHTML = '';
}

// Renders into #modelFamilySection (not #modelsList): the family catalog is an
// additional routing view, and the operational catalog keeps its own controls.
function renderProviderFamilyModelCatalog(host) {
  const section = host || _('modelFamilySection');
  if (!section) return true;
  const list = _('modelFamilySectionBody') || section;
  if (!_providerFamilyLoaded) return false;
  if (!_providerFamilyData) {
    list.innerHTML = '<div class="system-empty" role="alert"><strong>' + esc(pfT('Provider family catalog unavailable')) + '</strong><span>' + esc(_providerFamilyError || pfT('Refresh to retry.')) + '</span><button type="button" class="btn btn-sm" onclick="loadProviderFamilies(true)">' + esc(pfT('Retry')) + '</button></div>';
    return true;
  }
  const q = String(_modelFilters && _modelFilters.search || '').trim().toLowerCase();
  const cost = String(_modelFilters && _modelFilters.cost || '');
  const status = String(_modelFilters && _modelFilters.status || '');
  let rows = providerFamilyCatalogRows().filter(row => providerFamilyModelMatches(row, q));
  if (cost) rows = rows.filter(row => String(row.costSummary || '').toLowerCase().includes(cost === 'free' ? 'free' : 'paid'));
  if (status === 'disabled') rows = rows.filter(row => Number(row.eligibleCount) === 0);
  if (status === 'enabled') rows = rows.filter(row => Number(row.eligibleCount) > 0);
  if (_modelFilters && _modelFilters.provider) rows = rows.filter(row => row.familyId === _modelFilters.provider);
  const familyFilter = String(((_('modelFilterFamily') || {}).value) || '');
  if (familyFilter) rows = rows.filter(row => row.familyId === familyFilter);
  // The shared provider filter keeps its normal catalog meaning (source); the
  // family list only narrows further when a family id happens to be selected.
  if (!rows.length) {
    // Keep the section chrome (and its family filter) so an empty result is
    // still recoverable without clearing every catalog filter.
    list.innerHTML = '<div class="system-empty"><strong>' + esc(pfT(providerFamilyCatalogRows().length ? 'No matching family offerings' : 'No provider family offerings')) + '</strong>' +
      (providerFamilyCatalogRows().length ? '<button type="button" class="btn btn-sm" onclick="clearModelFilters()">' + esc(pfT('Clear filters')) + '</button>' : '') + '</div>';
    return true;
  }
  const all = providerFamilyCatalogRows();
  const select = _('modelFilterFamily');
  if (select) {
    const families = providerFamilyRows().filter(family => !family.tombstoned);
    select.innerHTML = '<option value="">' + esc(pfT('全部 Provider families')) + '</option>' + families.map(family =>
      '<option value="' + escAttr(family.id) + '"' + (family.id === familyFilter ? ' selected' : '') + '>' + esc((family.name || family.id) + ' · ' + family.prefix + '/') + '</option>').join('');
    select.value = familyFilter;
  }
  list.innerHTML = '<div class="model-family-section-head">' +
      '<span>' + esc(pfT('Provider family offerings')) + ' <b>' + all.length + '</b></span>' +
      '<span>' + esc(pfT('Distinct raw model IDs')) + ' <b>' + new Set(all.map(row => row.modelId)).size + '</b></span>' +
    '</div>' +
    '<div class="provider-family-catalog" aria-label="' + escAttr(pfT('Provider family model catalog')) + '">' + rows.map(providerFamilyCatalogHTML).join('') + '</div>';
  return true;
}

function onModelFamilyFilterChange(value) {
  renderProviderFamilyModelCatalog();
}

async function setDefaultProviderFamily(modelID, familyID) {
  if (!modelID || !familyID) return;
  try {
    await api('POST', '/provider-families/default', { modelId: modelID, familyId: familyID });
    if (_providerFamilyData) _providerFamilyData.defaultProviderByModel[modelID] = familyID;
    toast(pfT('Default provider family saved') + ': ' + familyID, 'success');
    if (typeof renderModelList === 'function') renderModelList();
  } catch (error) {
    toast(pfT('Could not save provider family default') + ': ' + (error && error.message || ''), 'error');
    if (typeof loadProviderFamilies === 'function') await loadProviderFamilies(true).catch(() => {});
  }
}

function migrationChoiceLabel(offering) {
  return (offering.qualifiedId || offering.modelId || '') + ' · ' + (offering.familyName || offering.familyId || '') +
    ' · ' + (Number(offering.eligibleCount) || 0) + '/' + (Number(offering.instanceCount) || 0) + ' ' + pfT('eligible instances') +
    (offering.accessSummary ? ' · ' + offering.accessSummary : '') + (offering.costSummary ? ' · ' + offering.costSummary : '');
}

function migrationComboDescription(key) {
  const preview = _providerFamilyMigrationPreview || {};
  const match = String(key || '').match(/^(.*):(\d+)$/);
  const combo = match && (preview.preservedCombos || []).find(item => item.id === match[1]);
  const index = match ? Number(match[2]) : -1;
  const entry = combo && combo.entries && combo.entries[index];
  return combo ? (combo.name || combo.id) + ' · ' + (entry && entry.model || pfT('entry') + ' ' + (index + 1)) : String(key || '');
}

function migrationCandidateSelect(decision, kind) {
  const store = kind === 'combo' ? _providerFamilyMigrationChoices.comboEntryFamilies : _providerFamilyMigrationChoices.rawModelDefaults;
  const current = store[decision.modelId] || '';
  const options = (decision.candidates || []).map(candidate => '<option value="' + escAttr(candidate.familyId) + '"' + (current === candidate.familyId ? ' selected' : '') + '>' +
    esc(migrationChoiceLabel(candidate)) + '</option>').join('');
  const handler = kind === 'combo' ? 'selectProviderFamilyMigrationCombo' : 'selectProviderFamilyMigrationDefault';
  return '<label class="provider-family-migration-choice"><span>' + esc(kind === 'combo' ? migrationComboDescription(decision.modelId) : decision.modelId) + '</span>' +
    '<small>' + esc(decision.reason || '') + '</small><select aria-label="' + escAttr(pfT('Choose provider family for') + ' ' + decision.modelId) + '" onchange="' + handler + '(' + globalJS(decision.modelId) + ', this.value)">' +
    '<option value="">' + esc(pfT('Choose a family')) + '</option>' + options + '</select></label>';
}

function renderProviderFamilyMigration() {
  const body = _('providerFamilyMigrationBody');
  if (!body) return;
  const preview = _providerFamilyMigrationPreview;
  if (!preview) {
    body.innerHTML = '<div class="system-empty">' + esc(pfT('Migration review has not been loaded.')) + '</div>';
    return;
  }
  const defaults = preview.unresolvedDefaults || [];
  const combos = preview.unresolvedComboEntries || [];
  const freeChoices = preview.freeRouteCandidates || [];
  const joins = Object.entries(preview.proposedMembership || {}).filter(([instanceID]) => !['cline', 'opencode'].includes(instanceID));
  const joinRows = joins.map(([instanceID, familyID]) => {
    const current = _providerFamilyMigrationChoices.familyJoins[instanceID] || familyID;
    const choices = providerFamilyRows().filter(family => !family.tombstoned).map(family => '<option value="' + escAttr(family.id) + '"' + (current === family.id ? ' selected' : '') + '>' + esc(family.name || family.id) + ' · ' + esc(family.prefix) + '/</option>').join('');
    return '<label class="provider-family-migration-choice"><span>' + esc(instanceID) + '</span><small>' + esc(pfT('Choose an explicit family join only when these instances represent the same provider family.')) + '</small><select aria-label="' + escAttr(pfT('Family for provider instance') + ' ' + instanceID) + '" onchange="selectProviderFamilyMigrationJoin(' + globalJS(instanceID) + ', this.value)">' + choices + '</select></label>';
  }).join('');
  const count = (preview.proposedFamilies || []).filter(family => !family.tombstoned).length;
  const freeRows = freeChoices.map((candidate, index) => {
    const key = candidate.familyId + '\u0000' + candidate.modelId;
    const selectedIndex = _providerFamilyMigrationChoices.freeRouteKeys.indexOf(key);
    const checked = selectedIndex >= 0 ? ' checked' : '';
    const order = selectedIndex >= 0 ? '<span class="combo-entry-idx">' + (selectedIndex + 1) + '</span> ' : '';
    const controls = selectedIndex < 0 ? '' : '<button type="button" class="btn btn-sm"' + (selectedIndex === 0 ? ' disabled' : '') + ' onclick="moveProviderFamilyFreeRouteEntry(' + index + ', -1)" aria-label="' + escAttr(pfT('Move free route entry up')) + '">↑</button>' +
      '<button type="button" class="btn btn-sm"' + (selectedIndex === _providerFamilyMigrationChoices.freeRouteKeys.length - 1 ? ' disabled' : '') + ' onclick="moveProviderFamilyFreeRouteEntry(' + index + ', 1)" aria-label="' + escAttr(pfT('Move free route entry down')) + '">↓</button>';
    return '<label class="provider-family-migration-choice"><span>' + order + '<input type="checkbox"' + checked + ' onchange="toggleProviderFamilyFreeRouteEntry(' + index + ', this.checked)"> ' + esc(migrationChoiceLabel(candidate)) + '</span><span>' + controls + '</span></label>';
  }).join('');
  const freeSection = preview.freeRouteNeedsReview || preview.preservedFreeRoute
    ? '<section class="provider-family-migration-group"><h3>' + esc(pfT('Managed free route')) + '</h3>' +
      '<p>' + esc(pfT('Choose free-route models, then use the up/down controls to set their order; or explicitly disable the alias.')) + '</p>' + freeRows +
      '<label class="provider-family-migration-choice"><span><input type="checkbox" id="providerFamilyDisableFreeRoute"' + (_providerFamilyMigrationChoices.disableFreeRoute ? ' checked' : '') + ' onchange="toggleProviderFamilyFreeRouteDisabled(this.checked)"> ' + esc(pfT('Explicitly disable the free compatibility route')) + '</span></label>' +
      '</section>' : '';
  body.innerHTML = '<div class="provider-family-migration-summary" role="status"><strong>' + esc(providerFamilyMigrationStatusLabel(preview.status)) + '</strong><span>' + count + ' ' + esc(pfT('families')) + '</span>' +
    '<span>' + defaults.length + ' ' + esc(pfT('unresolved defaults')) + '</span><span>' + combos.length + ' ' + esc(pfT('combo entries to review')) + '</span></div>' +
    (joinRows ? '<details class="provider-family-migration-group"><summary>' + esc(pfT('Review provider-family joins')) + ' · ' + joins.length + '</summary><div>' + joinRows + '</div></details>' : '') +
    (defaults.length ? '<section class="provider-family-migration-group"><h3>' + esc(pfT('Unresolved bare-model defaults')) + '</h3>' + defaults.map(item => migrationCandidateSelect(item, 'default')).join('') + '</section>' : '') +
    (combos.length ? '<section class="provider-family-migration-group"><h3>' + esc(pfT('Ambiguous legacy combo entries')) + '</h3>' + combos.map(item => migrationCandidateSelect(item, 'combo')).join('') + '</section>' : '') +
    freeSection +
    '<div class="field-error provider-family-migration-error" role="alert"' + (preview.error ? '' : ' hidden') + '>' + esc(preview.error || '') + '</div>';
  const summary = _('providerFamilyMigrationSummary');
  if (summary) summary.textContent = (preview.reportId ? preview.reportId + ' · ' : '') + providerFamilyMigrationStatusLabel(preview.status) + (preview.dryRun ? ' · ' + pfT('Dry run; no changes have been made') : '');
  const apply = _('providerFamilyMigrationApply');
  const freeValid = !preview.freeRouteNeedsReview || _providerFamilyMigrationChoices.disableFreeRoute || _providerFamilyMigrationChoices.freeRouteKeys.length > 0;
  if (apply) apply.disabled = _providerFamilyMigrationBusy || !defaults.every(item => _providerFamilyMigrationChoices.rawModelDefaults[item.modelId]) || !combos.every(item => _providerFamilyMigrationChoices.comboEntryFamilies[item.modelId]) || !freeValid;
}

function providerFamilyMigrationStatusLabel(status) {
  const labels = {
    ready: pfT('Ready to apply'), needs_decision: pfT('Needs review'), complete: pfT('Complete'), failed: pfT('Failed'), pending: pfT('Pending migration'),
  };
  return labels[status] || pfT('Unknown state');
}

async function openProviderFamilyMigration() {
  const body = _('providerFamilyMigrationBody');
  if (body) body.innerHTML = globalSkeleton();
  _providerFamilyMigrationChoices = { familyJoins: {}, rawModelDefaults: {}, comboEntryFamilies: {}, freeRouteKeys: [], disableFreeRoute: false };
  try {
    await loadProviderFamilies();
    const response = await api('GET', '/provider-families/migration');
    _providerFamilyMigrationPreview = response.data || null;
    renderProviderFamilyMigration();
  } catch (error) {
    _providerFamilyMigrationPreview = { status: 'failed', error: error && error.message || pfT('Migration preview failed'), proposedFamilies: [], proposedMembership: {}, unresolvedDefaults: [], unresolvedComboEntries: [] };
    renderProviderFamilyMigration();
  }
}

function toggleProviderFamilyFreeRouteEntry(index, enabled) {
	const candidate = (_providerFamilyMigrationPreview && _providerFamilyMigrationPreview.freeRouteCandidates || [])[Number(index)];
	if (!candidate) return;
	const key = candidate.familyId + '\u0000' + candidate.modelId;
	const selected = new Set(_providerFamilyMigrationChoices.freeRouteKeys || []);
	if (enabled) selected.add(key); else selected.delete(key);
	_providerFamilyMigrationChoices.freeRouteKeys = Array.from(selected);
	if (selected.size) _providerFamilyMigrationChoices.disableFreeRoute = false;
	renderProviderFamilyMigration();
}

function moveProviderFamilyFreeRouteEntry(index, direction) {
	const candidate = (_providerFamilyMigrationPreview && _providerFamilyMigrationPreview.freeRouteCandidates || [])[Number(index)];
	if (!candidate) return;
	const key = candidate.familyId + '\u0000' + candidate.modelId;
	const order = _providerFamilyMigrationChoices.freeRouteKeys;
	const from = order.indexOf(key), to = from + Number(direction);
	if (from < 0 || to < 0 || to >= order.length) return;
	const next = order.slice();
	[next[from], next[to]] = [next[to], next[from]];
	_providerFamilyMigrationChoices.freeRouteKeys = next;
	renderProviderFamilyMigration();
}

function toggleProviderFamilyFreeRouteDisabled(disabled) {
  _providerFamilyMigrationChoices.disableFreeRoute = !!disabled;
  if (disabled) _providerFamilyMigrationChoices.freeRouteKeys = [];
  renderProviderFamilyMigration();
}

function selectProviderFamilyMigrationDefault(modelID, familyID) {
  if (familyID) _providerFamilyMigrationChoices.rawModelDefaults[modelID] = familyID;
  else delete _providerFamilyMigrationChoices.rawModelDefaults[modelID];
  renderProviderFamilyMigration();
}

function selectProviderFamilyMigrationCombo(entryID, familyID) {
  if (familyID) _providerFamilyMigrationChoices.comboEntryFamilies[entryID] = familyID;
  else delete _providerFamilyMigrationChoices.comboEntryFamilies[entryID];
  renderProviderFamilyMigration();
}

function selectProviderFamilyMigrationJoin(instanceID, familyID) {
  const original = _providerFamilyMigrationPreview && _providerFamilyMigrationPreview.proposedMembership && _providerFamilyMigrationPreview.proposedMembership[instanceID];
  if (familyID && familyID !== original) _providerFamilyMigrationChoices.familyJoins[instanceID] = familyID;
  else delete _providerFamilyMigrationChoices.familyJoins[instanceID];
  renderProviderFamilyMigration();
}

async function applyProviderFamilyMigration() {
  if (_providerFamilyMigrationBusy || !_providerFamilyMigrationPreview) return;
  const preview = _providerFamilyMigrationPreview;
  if (!(preview.unresolvedDefaults || []).every(item => _providerFamilyMigrationChoices.rawModelDefaults[item.modelId]) ||
      !(preview.unresolvedComboEntries || []).every(item => _providerFamilyMigrationChoices.comboEntryFamilies[item.modelId])) {
    return;
  }
  _providerFamilyMigrationBusy = true;
  renderProviderFamilyMigration();
  try {
	    const choices = {
	      rawModelDefaults: _providerFamilyMigrationChoices.rawModelDefaults,
	      comboEntryFamilies: _providerFamilyMigrationChoices.comboEntryFamilies,
	    };
	    if (preview.freeRouteNeedsReview) {
	      choices.disableFreeRoute = _providerFamilyMigrationChoices.disableFreeRoute;
	      choices.freeRouteEntries = (_providerFamilyMigrationChoices.freeRouteKeys || []).map(key => {
	        const split = key.indexOf('\u0000');
	        return { model: key.slice(split + 1), providerFamilyId: key.slice(0, split) };
	      });
	    }
    if (Object.keys(_providerFamilyMigrationChoices.familyJoins).length) choices.familyJoins = _providerFamilyMigrationChoices.familyJoins;
    await api('POST', '/provider-families/migration/apply', choices);
    toast(pfT('Provider family migration applied'), 'success');
    _providerFamilyMigrationPreview = null;
    await loadProviderFamilies(true);
    await openProviderFamilyMigration();
  } catch (error) {
    _providerFamilyMigrationPreview.error = error && error.message || pfT('Migration apply failed');
    renderProviderFamilyMigration();
  } finally {
    _providerFamilyMigrationBusy = false;
    renderProviderFamilyMigration();
  }
}

document.addEventListener('change', event => {
  if (event.target && event.target.id === 'provName') renderProviderFamilyControl();
});
