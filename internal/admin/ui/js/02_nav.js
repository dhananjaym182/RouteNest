// ========== 导航 ==========
// Legacy source-oriented hashes remain aliases. Each canonical route maps to
// exactly one panel and section; hashes are written back to the URL.
const TAB_ALIASES = {
  global: 'providers',
  accounts: 'credentials',
  import: 'credentials',
  upstreams: 'network',
};
const ROUTE_ALIASES = {
  'client-keys': { tab: 'credentials', sub: 'client-keys' },
  'credentials/client-keys': { tab: 'credentials', sub: 'client-keys' },
  'credentials/conns': { tab: 'credentials', sub: 'conns' },
  'accounts': { tab: 'credentials', sub: 'conns' },
  'import': { tab: 'credentials', sub: 'conns', openClineImport: true },
};
function normalizeTabName(name) {
  return TAB_ALIASES[name] || name;
}

function canonicalRouteFor(tab, sub) {
  if (tab === 'credentials') return sub === 'client-keys' ? 'client-keys' : 'credentials';
  return tab;
}

function parseAdminRoute(name) {
  const raw = String(name == null ? '' : name).replace(/^#/, '').trim();
  if (!raw) return { tab: 'dashboard', sub: '', hash: 'dashboard', raw: '' };
  const alias = ROUTE_ALIASES[raw];
  if (alias) {
    const route = {
      tab: alias.tab,
      sub: alias.sub || '',
      hash: canonicalRouteFor(alias.tab, alias.sub || ''),
      raw,
    };
    if (alias.openClineImport) route.openClineImport = true;
    return route;
  }
  const slash = raw.indexOf('/');
  const tabPart = slash >= 0 ? raw.slice(0, slash) : raw;
  const subPart = slash >= 0 ? raw.slice(slash + 1) : '';
  let tab = normalizeTabName(tabPart);
  if (!tab || tab === 'accounts' || tab === 'import') tab = tab ? 'credentials' : 'dashboard';
  if (tab === 'credentials') {
    const sub = subPart === 'client-keys' ? 'client-keys' : 'conns';
    return { tab, sub, hash: canonicalRouteFor(tab, sub), raw };
  }
  return { tab, sub: subPart, hash: canonicalRouteFor(tab, subPart), raw };
}

function primaryNavTab(name) {
  return parseAdminRoute(name).tab;
}

let _activeTabName = '';
let _activeRouteSub = '';
let _tabNavigationGeneration = 0;

function navTargetFor(tab, sub) {
  if (tab === 'credentials' && sub === 'client-keys') {
    return document.querySelector('.nav-item[data-subtab="client-keys"]') || document.querySelector('.nav-item[data-tab="credentials"]');
  }
  return document.querySelector('.nav-item[data-tab="' + tab + '"]');
}

function applyNavHighlight(tab, sub) {
  const target = navTargetFor(tab, sub);
  document.querySelectorAll('.nav-item').forEach(e => {
    const on = e === target;
    e.classList.toggle('active', on);
    e.classList.remove('nav-parent-active');
    if (on) e.setAttribute('aria-current', 'page'); else e.removeAttribute('aria-current');
  });
  if (target && target.dataset.subtab) {
    const parent = document.querySelector('.nav-item[data-tab="credentials"]');
    if (parent) parent.classList.add('nav-parent-active');
  }
}

function syncCredentialPageTitle(sub) {
  const title = document.querySelector('#tab-credentials .large-title');
  if (title) title.textContent = t(sub === 'client-keys' ? '客户端 API 密钥' : '账号与凭据');
}

function updateShellContext(name, sub) {
  name = normalizeTabName(name || 'dashboard');
  const explicitSub = sub !== undefined ? sub : _activeRouteSub;
  const nav = navTargetFor(name, explicitSub) || document.querySelector('.nav-item[data-tab="' + name + '"]');
  const title = nav && nav.querySelector('.nav-label');
  const section = nav && nav.closest('.nav-section');
  const sectionLabel = section && section.querySelector('.nav-section-label');
  const titleEl = _('currentPageTitle');
  const sectionEl = _('currentNavSection');
  if (titleEl) titleEl.textContent = title ? title.textContent.trim() : t('概览');
  if (sectionEl) sectionEl.textContent = sectionLabel ? sectionLabel.textContent.trim() : t('工作区');
  if (typeof updateAdminAuthPageTitle === 'function') updateAdminAuthPageTitle(); // browser tab follows the page
}

function toggleLoginImport(forceOpen) {
  const body = _('loginImportBody'), btn = _('loginImportToggle');
  if (!body || !btn) return;
  const open = (forceOpen === undefined) ? body.style.display === 'none' : !!forceOpen;
  body.style.display = open ? '' : 'none';
  btn.innerHTML = open ? uiIcon('caretDown') : uiIcon('caretRight');
  const label = open ? '收起' : '展开';
  btn.title = label;
  btn.setAttribute('aria-label', label);
  btn.setAttribute('aria-expanded', open ? 'true' : 'false');
  applyLang();
}

function toggleModelUsage(forceOpen) {
  const body = _('modelUsageBody'), btn = _('modelUsageToggle');
  if (!body || !btn) return;
  const open = (forceOpen === undefined) ? body.style.display === 'none' : !!forceOpen;
  const diagnostics = body.closest('details');
  if (open && diagnostics) diagnostics.open = true;
  body.style.display = open ? '' : 'none';
  btn.innerHTML = open ? uiIcon('caretDown') : uiIcon('caretRight');
  const label = open ? '收起' : '展开';
  btn.title = label;
  btn.setAttribute('aria-label', label);
  btn.setAttribute('aria-expanded', open ? 'true' : 'false');
  applyLang();
}

async function showAccountLogin(subtab) {
  await openProviderSetup('cline');
  if (!_providerSetupMounted || _providerSetupMounted.node !== _('loginImportSection')) return;
  toggleLoginImport(true);
  if (subtab) {
    const tab = document.querySelector('#importTabs .tab[data-tab="' + subtab + '"]');
    if (tab) tab.click();
  }
  const sec = _('loginImportSection');
  if (sec) setTimeout(() => sec.scrollIntoView({ behavior: 'smooth', block: 'start' }), 50);
}

function applyTab(name){
	_tabNavigationGeneration++;
  const route = parseAdminRoute(name);
  let tab = route.tab;
  let sub = route.sub;
  if (!tab || !_('tab-' + tab)) tab = 'dashboard';
  if (tab === 'credentials') {
    const canWriteKeys = typeof adminHasPermission !== 'function' || adminHasPermission('credential.write');
    sub = (sub === 'client-keys' && canWriteKeys) ? 'client-keys' : 'conns';
  }
  if (tab !== 'providers' && typeof closeProviderSetup === 'function') {
    const setup = _('providerSetup');
    if (setup && setup.classList.contains('open')) closeProviderSetup(false);
  }
  applyNavHighlight(tab, sub);
  document.querySelectorAll('.tab-panel').forEach(e => e.style.display = 'none');
  const panel = _('tab-' + tab);
  if (panel) {
    panel.style.display = 'block';
    panel.classList.remove('enter');
    void panel.offsetWidth; // 强制重排以重放入场动画
    panel.classList.add('enter');
  }
  const canonical = canonicalRouteFor(tab, sub);
  try { history.replaceState(null, '', '#' + canonical); } catch(e){}
  _activeTabName = tab;
  _activeRouteSub = sub;
  setActiveTab(canonical);
  updateShellContext(tab, sub);
  if (typeof closeMobileNav === 'function') closeMobileNav();
  if (tab !== 'dashboard' && typeof stopDashPolling === 'function') stopDashPolling();
  if (tab !== 'logs' && typeof stopLogPolling === 'function') stopLogPolling();
  if (tab === 'dashboard') { applyLang(); if (typeof refreshOnboardingStatus === 'function') refreshOnboardingStatus(); loadStats(); loadAccounts(); loadDashboardOverview(); if (typeof loadDashboardActivity === 'function') loadDashboardActivity(); startDashPolling(); }
  else if (tab === 'credentials') {
    loadGlobal(); loadAccounts(); loadConnections(); loadStats();
    if (typeof adminHasPermission === 'function' && adminHasPermission('credential.write')) loadKeys();
    switchPageSubTab('credentials', sub, true);
  }
  else if (tab === 'logs') { loadRequestLogs(true); startLogPolling(); }
  else if (tab === 'routing') {
    if (typeof applyRoutingAccess === 'function') applyRoutingAccess();
    loadModels().then(() => { loadConfig(); if (typeof maybeLoadRouteInspector === 'function') maybeLoadRouteInspector(); });
  }
  else if (tab === 'models') {
    switchPageSubTab('modelviews', 'catalog', true);
    loadGlobal(); loadModels().then(() => { loadConfig(); });
  }
  else if (tab === 'combos') { loadCombos(); }
  else if (tab === 'network') { loadGlobal(); loadClineProxyConfig(); }
  else if (tab === 'providers') { loadGlobal(); loadProviders(); loadConnections(); }
  else if (tab === 'health') { loadGlobalHealth(); if (typeof gatewayDiagnosticsEnsure === 'function') gatewayDiagnosticsEnsure(); }
  else if (tab === 'security') {
    loadConfig();
    if (typeof adminHasPermission === 'function' && adminHasPermission('security.write')) {
      loadAdminSessions();
      if (typeof loadAdminUsers === 'function') loadAdminUsers();
      if (typeof loadTrustedDevices === 'function') loadTrustedDevices();
      if (typeof loadSSOProviders === 'function') loadSSOProviders();
    }
    renderAdminPrincipal(_adminPrincipal);
    // Restore last selected subtab or default to identity
    let saved = null;
    try { saved = localStorage.getItem(SUBTAB_KEY_PREFIX + 'security'); } catch(e) {}
    const defaultSub = saved && document.querySelector('.page-subtabs[data-page="security"] .subtab[data-sub="' + saved + '"]') ? saved : 'identity';
    switchPageSubTab('security', defaultSub, true);
  }
  else if (tab === 'quickstart') {
    if (typeof loadQuickStart === 'function') loadQuickStart();
  }
  else if (tab === 'quota') { loadQuota(true); }
  else if (tab === 'settings') { if (typeof syncSettingsPage === 'function') syncSettingsPage(); }
  else if (tab === 'updates') {
    const cfg = typeof _lastAdminConfig !== 'undefined' ? _lastAdminConfig : null;
    if (typeof applyVersionSnapshot === 'function') applyVersionSnapshot(cfg && cfg.version);
    if (typeof checkForUpdate === 'function' && (typeof _verCheckDone === 'undefined' || !_verCheckDone)) checkForUpdate(false);
  }
  else if (tab === 'about') {
    const cfg = typeof _lastAdminConfig !== 'undefined' ? _lastAdminConfig : null;
    if (typeof applyVersionSnapshot === 'function') applyVersionSnapshot(cfg && cfg.version);
    if (typeof loadStats === 'function') loadStats();
  }
  if (route.openClineImport) openProviderSetup('cline', '', true);
  refreshSaveBar();
}

function switchTab(name) { applyTab(name); }

// Open a settings area at a specific subtab instead of restoring whichever
// subtab happened to be active on the user's last visit.
function showPageSubTab(page, sub) {
  if (page === 'accounts') page = 'credentials'; // legacy alias
  if (page === 'credentials') {
    if (sub === 'client-keys') { applyTab('client-keys'); return; }
    applyTab('credentials');
    if (sub === 'pool' || sub === 'cline') {
      if (typeof scrollToCredentialDiagnostics === 'function') scrollToCredentialDiagnostics();
    }
    return;
  }
  if (page === 'security' && sub === 'keys') { applyTab('client-keys'); return; }
  if (page === 'security' && sub === 'access') { applyTab('security'); return; }
  if (page === 'security' && sub === 'danger') {
    applyTab('security');
    const danger = document.querySelector('#tab-security .access-danger-details');
    if (danger) { danger.open = true; danger.scrollIntoView({ behavior: 'smooth', block: 'start' }); }
    return;
  }
  if (page === 'routing' && sub === 'models') { applyTab('models'); return; }
  if ((page === 'upstreams' || page === 'network') && sub === 'zen') { openProviderSetup('opencode'); return; }
  if ((page === 'upstreams' || page === 'network') && sub === 'headers') { openProviderSetup('cline-config'); return; }
  if (page === 'upstreams' || page === 'network') { applyTab('network'); return; }
  applyTab(page);
  switchPageSubTab(page, sub);
}

// 顶栏一键刷新：重新加载当前页数据（对齐 CLIProxyAPI 面板的 header refresh）
function refreshAll(btn) {
  if (!_activeTabName) return;
  if (btn) {
    btn.classList.add('spinning');
    setTimeout(() => btn.classList.remove('spinning'), 800);
  }
  applyTab(canonicalRouteFor(_activeTabName, _activeRouteSub));
}

document.querySelectorAll('.nav-item').forEach(el => {
  el.addEventListener('click', () => {
    if (el.dataset.subtab) {
      // Dedicated sidebar destination (API Keys): route to its own hash and section.
      applyTab(el.dataset.subtab === 'client-keys' ? 'client-keys' : 'credentials');
      return;
    }
    applyTab(el.dataset.tab);
  });
});

// 从 URL/SessionStorage 恢复上次打开的标签页（统一在底部初始化时执行）

// ========== 侧栏排序（拖拽） ==========
// 排序持久化按布局版本隔离：ui/html/shell.html 侧栏重新分组后 bump NAV_LAYOUT_VERSION，
// 旧版本（含最早的裸数组格式）保存的顺序直接作废——否则旧顺序会在新分组上
// 逐条重演，把重排效果抵消掉（表现为「改了布局但侧栏看起来没变」）。
const NAV_ORDER_KEY = 'cline_admin_nav_order';
const NAV_LAYOUT_VERSION = '6';
function applyNavOrder() {
  let saved = null;
  try { saved = JSON.parse(localStorage.getItem(NAV_ORDER_KEY) || 'null'); } catch(e) {}
  if (!saved || saved.v !== NAV_LAYOUT_VERSION || !Array.isArray(saved.order) || !saved.order.length) {
    try { localStorage.removeItem(NAV_ORDER_KEY); } catch(e) {} // 清掉旧版本/裸数组遗留
    return;
  }
  const order = saved.order;
  const nav = document.querySelector('.nav-section').parentElement;
  const items = {};
  nav.querySelectorAll('.nav-section .nav-item[data-tab]').forEach(el => { items[el.dataset.tab] = el; });
  // 重排：按保存的顺序把条目移回其分区末尾，未知 tab 忽略（固定项不参与排序）
  order.forEach(tab => {
    const el = items[tab];
    if (!el) return;
    const sec = el.closest('.nav-section');
    if (!sec) return;
    sec.appendChild(el);
  });
}
function saveNavOrder() {
  const order = Array.from(document.querySelectorAll('.nav-section .nav-item[data-tab]')).map(el => el.dataset.tab);
  try { localStorage.setItem(NAV_ORDER_KEY, JSON.stringify({ v: NAV_LAYOUT_VERSION, order: order })); } catch(e) {}
}
function initNavDrag() {
  let dragged = null;
  // 固定项（.nav-pinned，如「快速开始」）和子页链接不参与拖拽排序
  document.querySelectorAll('.nav-section .nav-item[data-tab]').forEach(el => {
    el.draggable = true;
    el.addEventListener('dragstart', e => {
      if (document.documentElement.dataset.nav === 'collapsed') { e.preventDefault(); return; } // 轨道图标态拖拽目标靠猜，禁用
      dragged = el; el.classList.add('dragging'); try { e.dataTransfer.setData('text/plain', el.dataset.tab); } catch(err){} e.dataTransfer.effectAllowed = 'move';
    });
    el.addEventListener('dragend', () => { el.classList.remove('dragging'); document.querySelectorAll('.nav-item').forEach(x => x.classList.remove('drop-target')); dragged = null; });
    el.addEventListener('dragover', e => {
      e.preventDefault();
      if (!dragged || dragged === el) return;
      e.dataTransfer.dropEffect = 'move';
      document.querySelectorAll('.nav-item').forEach(x => x.classList.remove('drop-target'));
      el.classList.add('drop-target');
    });
    el.addEventListener('dragleave', () => el.classList.remove('drop-target'));
    el.addEventListener('drop', e => {
      e.preventDefault();
      if (!dragged || dragged === el) return;
      const sec = el.closest('.nav-section');
      const rect = el.getBoundingClientRect();
      const after = (e.clientY - rect.top) > rect.height / 2;
      sec.insertBefore(dragged, after ? el.nextSibling : el);
      dragged.classList.remove('dragging');
      document.querySelectorAll('.nav-item').forEach(x => x.classList.remove('drop-target'));
      saveNavOrder();
    });
  });
}
initNavDrag();
applyNavOrder();

// ========== 页内子导航（设置页顶部导航栏，划分功能子页） ==========
const SUBTAB_KEY_PREFIX = 'cline_admin_subtab_';
function switchPageSubTab(page, sub, skipSave) {
  if (page === 'routing' && sub === 'models') { applyTab('models'); return; }
  if (page === 'accounts') page = 'credentials'; // legacy alias
  if (page === 'credentials') {
    // The unified upstream inventory is the canonical default. Legacy pool/cline
    // links land on it rather than selecting a non-existent tab. Client API Keys
    // falls back when the current role cannot read or manage inbound keys.
    const canWriteKeys = typeof adminHasPermission !== 'function' || adminHasPermission('credential.write');
    sub = (sub === 'client-keys' && canWriteKeys) ? 'client-keys' : 'conns';
  }
  const nav = document.querySelector('.page-subtabs[data-page="' + page + '"]');
  if (!nav) return;
  if (page === 'credentials') syncCredentialPageTitle(sub);
  nav.querySelectorAll('.subtab').forEach(e => {
    const active = e.dataset.sub === sub;
    e.classList.toggle('active', active);
    e.setAttribute('aria-selected', active ? 'true' : 'false');
    e.tabIndex = active ? 0 : -1;
  });
  const panel = nav.closest('.tab-panel');
  if (panel) {
    panel.querySelectorAll(':scope > .page-subpage').forEach(g => {
      const active = g.dataset.subpage === sub;
      g.style.display = active ? '' : 'none';
      g.setAttribute('aria-hidden', active ? 'false' : 'true');
    });
  }
  if (page === 'credentials') {
    // Credentials subtabs are addressable routes: #credentials always means
    // Provider Credentials and #client-keys means Client API Keys.
    if (!skipSave) {
      const hash = canonicalRouteFor('credentials', sub);
      _activeTabName = 'credentials';
      _activeRouteSub = sub;
      try { history.replaceState(null, '', '#' + hash); } catch(e){}
      setActiveTab(hash);
      applyNavHighlight('credentials', sub);
      updateShellContext('credentials', sub);
    }
    if (!skipSave) onPageSubTabShown('credentials', sub);
    if (!skipSave) refreshSaveBar();
    return;
  }
  if (!skipSave) {
    if (page !== 'modelviews') {
      try { localStorage.setItem(SUBTAB_KEY_PREFIX + page, sub); } catch(e) {}
    }
    onPageSubTabShown(page, sub);
    // 子页切换后立即刷新悬浮保存条：调优卡的保存条只在其子页显示，切走即收起
    refreshSaveBar();
  }
}

// 子页显示时的按需加载钩子（用户点击切换时触发；首次进入由 applyTab 处理）
function onPageSubTabShown(page, sub) {
  if (page === 'providers' && sub === 'oauth') loadConnections();
  if (page === 'credentials' && sub === 'client-keys' && typeof loadKeys === 'function') loadKeys();
  if (page === 'credentials' && sub === 'conns' && typeof renderConfigurationCredentials === 'function') renderConfigurationCredentials();
  if (page === 'routing' && sub === 'inspect' && typeof routeInspectorShown === 'function') routeInspectorShown();
}
document.querySelectorAll('.page-subtabs').forEach(nav => {
  nav.setAttribute('role', 'tablist');
  nav.querySelectorAll('.subtab').forEach(el => {
    el.setAttribute('role', 'tab');
    el.setAttribute('aria-selected', el.classList.contains('active') ? 'true' : 'false');
    el.tabIndex = el.classList.contains('active') ? 0 : -1;
    el.addEventListener('click', () => switchPageSubTab(nav.dataset.page, el.dataset.sub));
    el.addEventListener('keydown', event => {
      const tabs = Array.from(nav.querySelectorAll('.subtab'));
      const index = tabs.indexOf(el);
      let next = -1;
      if (event.key === 'ArrowRight') next = (index + 1) % tabs.length;
      else if (event.key === 'ArrowLeft') next = (index - 1 + tabs.length) % tabs.length;
      else if (event.key === 'Home') next = 0;
      else if (event.key === 'End') next = tabs.length - 1;
      else if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); el.click(); return; }
      if (next >= 0) { event.preventDefault(); tabs[next].focus(); tabs[next].click(); }
    });
  });
  // 恢复上次选中的子页。Credentials views are addressed by hash instead, so
  // a previous visit to Client API Keys never overrides #credentials.
  if (nav.dataset.page === 'modelviews' || nav.dataset.page === 'credentials') return;
  let saved = null;
  try { saved = localStorage.getItem(SUBTAB_KEY_PREFIX + nav.dataset.page); } catch(e) {}
  if (saved && saved !== nav.querySelector('.subtab.active')?.dataset.sub && nav.querySelector('.subtab[data-sub="' + saved + '"]')) {
    switchPageSubTab(nav.dataset.page, saved, true);
  }
});

// 导入子标签
document.querySelectorAll('#importTabs .tab').forEach(el => {
  el.addEventListener('click', () => {
    document.querySelectorAll('#importTabs .tab').forEach(e => e.classList.remove('active'));
    el.classList.add('active');
    document.querySelectorAll('#import-oauth,#import-token,#import-batch').forEach(e => e.classList.remove('active'));
    _('import-' + el.dataset.tab).classList.add('active');
  });
});
