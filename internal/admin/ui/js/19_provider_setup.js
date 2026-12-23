// One setup entry point over the existing credential owners. No new API or store.
let _providerSetupLoad = null;
let _providerSetupError = false;
let _providerSetupMounted = null;
let _providerSetupFocus = null;
let _providerSetupReturnFocus = true;
let _providerSetupAuthContext = null;
let _providerSetupGeneration = 0;
// A hung connections/presets read must not leave the search box silently inert.
const PROVIDER_SETUP_DIRECTORY_TIMEOUT_MS = 10000;

async function loadProviderSetupDirectory() {
  if (_providerSetupLoad) return _providerSetupLoad;
  _providerSetupError = false;
  _providerSetupLoad = (async () => {
    try {
      let timer = 0;
      const timeout = new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error('directory timeout')), PROVIDER_SETUP_DIRECTORY_TIMEOUT_MS);
      });
      const directory = Promise.all([
        loadConnections(),
        _presetList.length ? Promise.resolve() : api('GET', '/providers/presets').then(d => {
          _presetList = (d.data && d.data.presets) || [];
        }),
      ]);
      directory.catch(() => {});
      try {
        await Promise.race([directory, timeout]);
      } finally { clearTimeout(timer); }
      if (_connLoadFailed) _providerSetupError = true;
    } catch (e) { _providerSetupError = true; }
    finally { _providerSetupLoad = null; renderProviderSetupChoices(); }
  })();
  return _providerSetupLoad;
}

// Connection categories, in the order an operator usually wants them. The
// category is derived from how the service actually authenticates, not from its
// billing kind: a preset that runs an OAuth login flow is an OAuth service even
// when it also has a free tier.
const SETUP_CATEGORIES = [
  { id: 'oauth', label: 'OAuth 登录', note: '浏览器登录账号，无需手填密钥' },
  { id: 'apikey', label: 'API Key 连接', note: '填写服务地址与 API Key' },
  { id: 'free', label: '免费 / 免密钥', note: '公共端点，无需 API Key' },
  { id: 'local', label: '本地与自建', note: '本机或自建 OpenAI 兼容服务' },
];
let _providerSetupCategory = 'all';
const _providerSetupExpanded = {};
// Long groups are capped so 100+ services stay scannable; the cap is per
// category and resets whenever the operator changes the filter.
const SETUP_GROUP_CAP = 8;

function toggleProviderSetupGroup(id) {
  _providerSetupExpanded[id] = !_providerSetupExpanded[id];
  renderProviderSetupChoices();
}

function providerSetupCategoryOf(choice) {
  if (choice.kind === 'cline') return 'oauth';
  if (choice.kind === 'opencode') return 'apikey';
  if (choice.kind === 'api') return 'apikey';
  if (choice.kind === 'oauth') return 'oauth';
  const preset = choice.preset;
  if (preset) {
    // A login preset is an OAuth credential even when its device flow is not
    // available; the fallback is an explicit token import, not an API key.
    if (preset.loginFlow) return 'oauth';
    if (preset.kind === 'local') return 'local';
    if (preset.kind === 'free') return 'free';
  }
  return 'apikey';
}

function providerSetupHost(baseURL) {
  try { return new URL(baseURL).host; } catch (e) { return baseURL || ''; }
}

// Search the same values the card shows (translated name, subtitle host) plus
// the preset identity and connection method, so "custom", "oauth", a provider
// key or a host all match.
function providerSetupHaystack(c) {
  const category = SETUP_CATEGORIES.find(entry => entry.id === providerSetupCategoryOf(c));
  const preset = c.preset || {};
  const host = preset.baseURL ? providerSetupHost(preset.baseURL) : '';
  return [
    c.name, t(c.name), c.note, t(c.note), c.key, c.kind,
    preset.key, preset.name, preset.baseURL, host, host.replace(/^www\./, ''),
    preset.kind, preset.authFlow, preset.loginFlow ? 'oauth login' : '',
    category && category.id, category && t(category.label), category && t(category.note),
    providerSetupCategoryOf(c),
  ].filter(Boolean).join(' ').toLowerCase();
}

function renderProviderSetupFilters(choices) {
  const box = _('providerSetupFilters');
  if (!box) return;
  const counts = {};
  choices.forEach(c => { const id = providerSetupCategoryOf(c); counts[id] = (counts[id] || 0) + 1; });
  const chips = [{ id: 'all', label: '全部', count: choices.length }]
    .concat(SETUP_CATEGORIES.filter(c => counts[c.id]).map(c => ({ id: c.id, label: c.label, count: counts[c.id] })));
  box.innerHTML = chips.map(c =>
    '<button type="button" class="connect-filter-chip' + (c.id === _providerSetupCategory ? ' is-active' : '') + '"' +
    ' aria-pressed="' + (c.id === _providerSetupCategory ? 'true' : 'false') + '"' +
    ' data-setup-filter="' + escAttr(c.id) + '" onclick="setProviderSetupCategory(' + globalJS(c.id) + ')">' +
    '<span>' + esc(t(c.label)) + '</span><span class="connect-filter-count">' + c.count + '</span></button>').join('');
}

function setProviderSetupCategory(id) {
  _providerSetupCategory = id;
  Object.keys(_providerSetupExpanded).forEach(k => { delete _providerSetupExpanded[k]; });
  renderProviderSetupChoices();
}

// The search field is focused when the drawer opens. Disabling it while the
// catalogue loads would blur it (and the drawer), so loading uses readOnly and
// only the error state disables it, parking focus on the drawer's close button.
function setProviderSetupSearchMode(mode) {
  const search = _('providerSetupSearch');
  if (!search) return;
  if (mode === 'error' && document.activeElement === search) {
    const close = _('providerSetup') && _('providerSetup').querySelector('.drawer-close');
    if (close) close.focus();
  }
  search.disabled = mode === 'error';
  search.readOnly = mode === 'loading';
}

function renderProviderSetupChoices() {
  const box = _('providerSetupChoices');
  if (!box) return;
  if (_providerSetupLoad) {
    setProviderSetupSearchMode('loading');
    box.innerHTML = globalSkeleton();
    return;
  }
  if (_providerSetupError) {
    setProviderSetupSearchMode('error');
    if (_('providerSetupFilters')) _('providerSetupFilters').innerHTML = '';
    box.innerHTML = '<div class="setup-error">' + esc(t('无法加载服务目录')) +
      '<button type="button" class="btn btn-sm" onclick="loadProviderSetupDirectory()">' + esc(t('重试')) + '</button></div>';
    return;
  }
  setProviderSetupSearchMode('ready');
  const choices = [
    { kind: 'cline', name: 'Cline', logo: '/admin/assets/providers/cline.png', note: 'Native OAuth login, refresh token or batch import' },
    { kind: 'opencode', name: 'OpenCode Zen', logo: '/admin/assets/providers/opencode.png', note: 'Built-in provider; configure endpoint and policy' },
    { kind: 'api', name: 'Custom API endpoint', logo: '', note: 'Custom OpenAI-compatible or other supported endpoint' },
    ..._presetList.map(p => ({ kind: 'preset', key: p.key, name: p.name, logo: p.logo || '', preset: p, featured: p.featured === true,
      note: p.loginFlow ? (_connFlows.includes(p.authFlow) ? 'OAuth login or import token' : 'Import token')
        : (p.kind === 'local' ? 'Local service' : p.kind === 'free' ? 'No API key required' : 'API key connection') })),
  ];
  // A supported flow without a preset remains an account-import workflow; do
  // not invent the endpoint/model configuration needed to route that service.
  const presetFlows = new Set(_presetList.filter(p => p.loginFlow).map(p => p.authFlow));
  _connFlows.filter(flow => !presetFlows.has(flow)).forEach(flow => {
    choices.push({ kind: 'oauth', key: flow, name: flowLabel(flow), logo: _flowLogos[flow] || '', note: '登录账号后配置 Provider' });
  });
  renderProviderSetupFilters(choices);
  const query = _('providerSetupSearch').value.trim().toLowerCase();
  const matched = choices.filter(c => providerSetupHaystack(c).includes(query));
  const shown = _providerSetupCategory === 'all' ? matched : matched.filter(c => providerSetupCategoryOf(c) === _providerSetupCategory);
  if (!shown.length) {
    box.innerHTML = globalEmpty(_providerSetupCategory === 'all' ? '没有匹配的服务' : '该连接方式下没有匹配的服务');
    return;
  }
  const card = c => {
    // Inside a category group the type label is redundant, so show where the
    // service actually lives; keep the type label when the list is flat.
    const note = c.preset && c.preset.baseURL && _providerSetupCategory === 'all'
      ? providerSetupHost(c.preset.baseURL) : t(c.note);
    const monogram = '<span class="connect-provider-monogram">' + esc(Array.from(c.name)[0]) + '</span>';
    const icon = c.logo
      ? '<span class="connect-provider-icon"><img src="' + escAttr(c.logo) + '" alt="" aria-hidden="true" onerror="this.parentElement.classList.add(\'logo-error\')">' + monogram + '</span>'
      : '<span class="connect-provider-icon" aria-hidden="true">' + monogram + '</span>';
    return '<button type="button" class="connect-provider-choice" data-setup-kind="' + escAttr(c.kind) + '" data-setup-key="' + escAttr(c.key || '') + '"' +
      ' data-setup-category="' + escAttr(providerSetupCategoryOf(c)) + '"' +
      (c.featured ? ' data-setup-featured="true"' : '') +
      ' onclick="chooseProviderSetup(' + globalJS(c.kind) + ',' + globalJS(c.key || '') + ')">' +
      icon + '<span><strong>' + esc(t(c.name)) +
      '</strong><small>' + esc(note) + '</small></span><span aria-hidden="true">→</span></button>';
  };
  const featured = shown.filter(c => c.featured);
  const rest = shown.filter(c => !c.featured);
  // A single flat list when the operator narrowed to one category; otherwise
  // group under a heading so 100+ services stay scannable. Featured presets
  // (for example a sponsor) stay pinned above the normal category groups.
  if (_providerSetupCategory !== 'all') {
    box.innerHTML = '<div class="connect-provider-grid">' + featured.concat(rest).map(card).join('') + '</div>';
    return;
  }
  const featuredHTML = featured.length
    ? '<section class="connect-provider-group connect-provider-featured" aria-label="' + escAttr(t('推荐服务')) + '">' +
      '<h3 class="connect-provider-group-title">' + esc(t('推荐服务')) + '</h3>' +
      '<div class="connect-provider-grid">' + featured.map(card).join('') + '</div></section>'
    : '';
  const groupsHTML = SETUP_CATEGORIES.map(cat => {
    const group = rest.filter(c => providerSetupCategoryOf(c) === cat.id);
    if (!group.length) return '';
    const expanded = !!_providerSetupExpanded[cat.id];
    const visible = expanded ? group : group.slice(0, SETUP_GROUP_CAP);
    const more = group.length > visible.length
      ? '<button type="button" class="btn btn-sm connect-group-more" onclick="toggleProviderSetupGroup(' + globalJS(cat.id) + ')">' +
        esc(t('显示全部')) + ' ' + group.length + '</button>'
      : (expanded && group.length > SETUP_GROUP_CAP
        ? '<button type="button" class="btn btn-sm connect-group-more" onclick="toggleProviderSetupGroup(' + globalJS(cat.id) + ')">' + esc(t('收起')) + '</button>' : '');
    return '<section class="connect-provider-group" aria-labelledby="setupGroup-' + cat.id + '">' +
      '<h3 class="connect-provider-group-title" id="setupGroup-' + cat.id + '">' + esc(t(cat.label)) +
      '<span class="connect-provider-group-note">' + esc(t(cat.note)) + '</span></h3>' +
      '<div class="connect-provider-grid">' + visible.map(card).join('') + '</div>' + more + '</section>';
  }).join('');
  box.innerHTML = featuredHTML + (groupsHTML || (featured.length ? '' : globalEmpty('没有匹配的服务')));
}

async function openProviderSetup(kind, key, preserveRoute) {
  _providerSetupFocus = document.activeElement;
  _providerSetupReturnFocus = true;
  if (!preserveRoute) applyTab('providers');
  showProviderSetupDirectory();
  const generation = ++_providerSetupGeneration;
  setDrawerGuard('providerSetup', () => {
    const closedGeneration = ++_providerSetupGeneration;
    const mounted = !!_providerSetupMounted;
    restoreProviderSetupForm();
    if (mounted) loadGlobal(false);
    if (_providerSetupReturnFocus) setTimeout(() => {
      if (closedGeneration !== _providerSetupGeneration) return;
      const target = [_providerSetupFocus, _('connectProviderBtn'), document.querySelector('.nav-item.active'), _('mobileNavBtn')]
        .find(el => el && el.isConnected && el.getClientRects().length);
      if (target) target.focus();
    }, 0);
    return true;
  });
  openDrawer('providerSetup');
  _('providerSetupSearch').focus();
  const pending = loadProviderSetupDirectory();
  renderProviderSetupChoices();
  await pending;
  if (generation === _providerSetupGeneration && kind && _('providerSetup').classList.contains('open') && !_providerSetupError) await chooseProviderSetup(kind, key);
}

function restoreProviderSetupForm() {
  const mounted = _providerSetupMounted;
  if (!mounted) return;
  mounted.marker.replaceWith(mounted.node);
  mounted.node.style.display = mounted.display;
  if (mounted.ariaHidden == null) mounted.node.removeAttribute('aria-hidden');
  else mounted.node.setAttribute('aria-hidden', mounted.ariaHidden);
  _providerSetupMounted = null;
}

function showProviderSetupDirectory() {
  restoreProviderSetupForm();
  _('providerSetupWorkspace').hidden = true;
  _('providerSetupDirectory').hidden = false;
  _('providerSetupSearch').value = '';
  _providerSetupCategory = 'all';
  Object.keys(_providerSetupExpanded).forEach(k => { delete _providerSetupExpanded[k]; });
  renderProviderSetupChoices();
  if (_('providerSetup').classList.contains('open')) _('providerSetupSearch').focus();
}

function mountProviderSetupForm(node, title) {
  if (!node) return;
  restoreProviderSetupForm();
  const marker = document.createComment('provider setup form location');
  node.before(marker);
  _providerSetupMounted = { node, marker, display: node.style.display, ariaHidden: node.getAttribute('aria-hidden') };
  _('providerSetupContent').append(node);
  node.style.display = 'block';
  node.setAttribute('aria-hidden', 'false');
  _('providerSetupSelectedTitle').textContent = title;
  _('providerSetupWorkspace').hidden = false;
  _('providerSetupDirectory').hidden = true;
  const first = node.querySelector('button,input,select,textarea');
  if (first) first.focus();
  applyLang();
}

async function closeProviderSetup(returnFocus) {
  _providerSetupReturnFocus = returnFocus !== false;
  await closeDrawer('providerSetup');
}

async function chooseProviderSetup(kind, key) {
  if (kind === 'cline') {
    mountProviderSetupForm(_('loginImportSection'), 'Cline');
    toggleLoginImport(true);
    document.querySelector('#importTabs [data-tab="oauth"]').click();
    return;
  }
  if (kind === 'opencode') {
    const node = _('providerNativeOpenCode');
    mountProviderSetupForm(node, 'OpenCode Zen');
    await Promise.all([loadOcConfig(), loadZenHeaders()]);
    if (_providerSetupMounted && _providerSetupMounted.node === node && _('providerSetup').classList.contains('open')) _('ocEnabled').focus();
    loadStats();
    return;
  }
  if (kind === 'cline-config') {
    mountProviderSetupForm(_('providerNativeCline'), 'Cline');
    await loadConfig();
    return;
  }
  const preset = _presetList.find(p => kind === 'preset' ? p.key === key : kind === 'oauth' && p.loginFlow && p.authFlow === key);
  if (kind === 'preset' && !preset) return;
  if (kind === 'oauth' && !_connFlows.includes(key)) return;
  await closeProviderSetup(false);
  if (preset) applyPreset(preset.key);
  else {
    showProviderEditor();
    if (kind === 'oauth') prepareProviderLogin({ authFlow: key, name: flowLabel(key) });
  }
  _('provName').focus();
}

function setupProviderInstance(id) {
  const instance = ((_globalData && _globalData.instances) || []).find(p => String(p.id) === String(id));
  if (!instance) return;
  if (instance.runtimeBuiltin && instance.id === 'cline') openProviderSetup('cline-config');
  else if (instance.runtimeBuiltin && instance.id === 'opencode') openProviderSetup('opencode');
  else if (instance.deletable) editProvider(instance.id);
}

function prepareProviderLogin(preset) {
  _providerSetupAuthContext = { flow: preset.authFlow || '', sessionId: null };
  _provAuthType = 'oauth';
  const modeSelect = _('provAuthType');
  if (modeSelect) modeSelect.value = 'oauth';
  if (typeof applyProviderAuthModeUI === 'function') applyProviderAuthModeUI();
  const flow = preset.authFlow || '';
  const existing = (_connList || []).filter(connection => connection.provider === flow && connection.status === 'active');
  const box = _('providerAuthSetup');
  box.hidden = false;
  box.innerHTML = '<strong>' + esc(t('连接登录账号')) + ' · ' + esc(preset.name || flowLabel(flow)) + '</strong>' +
    '<p id="providerAuthSetupStatus">' + esc(existing.length
      ? t('检测到该服务已有账号。可读取现有账号的模型，或登录/导入另一个账号。')
      : t('先登录或导入 Token，再确认模型并保存 Provider。')) + '</p>' +
    '<div class="action-row">' +
    (existing.length ? '<button type="button" class="btn btn-sm btn-primary" onclick="useExistingProviderConnections(' + globalJS(flow) + ')">' + esc(t('读取已连接账号模型')) + '</button>' : '') +
    (_connFlows.includes(flow)
      ? '<button type="button" id="providerAuthLoginBtn" class="btn btn-sm' + (existing.length ? '' : ' btn-primary') + '" onclick="startProviderLogin(' + globalJS(flow) + ',this)">' + esc(t(existing.length ? '添加账号' : '登录账号')) + '</button>' : '') +
    '<button type="button" class="btn btn-sm" onclick="importProviderSetupToken(' + globalJS(flow) + ')">' + esc(t('导入 Token')) + '</button></div>';
}

function useExistingProviderConnections(flow) {
  const ids = (_connList || []).filter(connection => connection.provider === flow && connection.status === 'active').map(connection => connection.id);
  if (!ids.length) return;
  initConnPick(ids);
  renderConnPick();
  refreshSaveBar();
  const status = _('providerAuthSetupStatus');
  if (status) status.textContent = t('已选择该服务现有账号。请读取模型并保存 Provider，或添加另一个账号。');
  fetchProviderModels(_('provFetchModelsBtn'));
}

function providerSetupLoginStarted(flow, sessionId, expectedContext) {
  const context = _providerSetupAuthContext;
  if (context && (expectedContext === undefined || context === expectedContext) && context.flow === flow && _('providerEditor').classList.contains('open')) context.sessionId = sessionId;
}

async function providerSetupLoginComplete(connection, sessionId, expectedContext) {
  const context = _providerSetupAuthContext;
  if (!context || (expectedContext !== undefined && context !== expectedContext) || !connection || !connection.id || context.flow !== connection.provider ||
      (sessionId && context.sessionId !== sessionId) || !_('providerEditor').classList.contains('open')) return;
  toggleConnPick(connection.id, true);
  renderConnPick();
  const status = _('providerAuthSetupStatus');
  if (status) status.textContent = t('账号已连接并选中。正在读取此账号可用的模型…');
  const fetchButton = _('provFetchModelsBtn');
  if (fetchButton && typeof fetchProviderModels === 'function') await fetchProviderModels(fetchButton);
  if (!status) return;
  const picker = _('provPickerModal');
  if (picker && picker.style.display === 'flex') {
    status.textContent = _provPickerDeclared
      ? t('账号已连接。该上游只提供静态模型声明；请确认所选模型后保存 Provider。')
      : t('账号已连接，模型已读取；请选择模型并保存 Provider。');
  } else {
    status.textContent = t('账号已连接，但自动发现模型失败。可重试，或保存后手动添加模型。');
  }
}

async function importProviderSetupToken(flow) {
  await showConnectionImport();
  const select = _('connImpProvider');
  if (flow && Array.from(select.options).some(option => option.value === flow)) {
    select.value = flow;
    connImportProviderChange();
  }
}

document.addEventListener('keydown', event => {
  if (event.key !== 'Tab' || _openDrawers[_openDrawers.length - 1] !== 'providerSetup' || _modalLayerOpen()) return;
  const items = Array.from(_('providerSetup').querySelectorAll('button,input,select,textarea,a[href]'))
    .filter(el => !el.disabled && el.getClientRects().length);
  if (!items.length) return;
  const first = items[0], last = items[items.length - 1];
  if (event.shiftKey && (document.activeElement === first || !_('providerSetup').contains(document.activeElement))) {
    event.preventDefault(); last.focus();
  } else if (!event.shiftKey && (document.activeElement === last || !_('providerSetup').contains(document.activeElement))) {
    event.preventDefault(); first.focus();
  }
});
