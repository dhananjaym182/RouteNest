import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const ui = name => readFileSync(new URL('../internal/admin/ui/' + name, import.meta.url), 'utf8');

// ---------- Minimal DOM used by 02_nav.js route tests ----------
class ClassList {
  constructor(el) { this.el = el; this.set = new Set(); }
  add(...names) { names.filter(Boolean).forEach(name => this.set.add(name)); }
  remove(...names) { names.forEach(name => this.set.delete(name)); }
  contains(name) { return this.set.has(name); }
  toggle(name, force) {
    const on = force === undefined ? !this.set.has(name) : !!force;
    if (on) this.set.add(name); else this.set.delete(name);
    return on;
  }
  toString() { return [...this.set].join(' '); }
}

class Element {
  constructor(tag, attributes = {}) {
    this.tagName = tag.toUpperCase();
    this.attributes = {};
    this.dataset = {};
    this.style = {};
    this.children = [];
    this.parentElement = null;
    this.listeners = {};
    this.textContent = '';
    this.classList = new ClassList(this);
    Object.entries(attributes).forEach(([key, value]) => this.setAttribute(key, value));
  }
  setAttribute(name, value) {
    value = String(value);
    this.attributes[name] = value;
    if (name === 'class') {
      this.classList.set = new Set(value.split(/\s+/).filter(Boolean));
    } else if (name.startsWith('data-')) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
      this.dataset[key] = value;
    } else if (name === 'id') {
      this.id = value;
    }
  }
  getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attributes, name) ? this.attributes[name] : null; }
  removeAttribute(name) { delete this.attributes[name]; }
  addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
  appendChild(child) { child.parentElement = this; this.children.push(child); return child; }
  insertBefore(child, ref) {
    child.parentElement = this;
    const index = this.children.indexOf(ref);
    if (index < 0) this.children.push(child); else this.children.splice(index, 0, child);
    return child;
  }
  get nextSibling() {
    if (!this.parentElement) return null;
    const siblings = this.parentElement.children;
    return siblings[siblings.indexOf(this) + 1] || null;
  }
  querySelectorAll(selector) { return queryAll(this, selector); }
  querySelector(selector) { return queryAll(this, selector)[0] || null; }
  closest(selector) {
    let node = this;
    while (node) {
      if (matches(node, selector)) return node;
      node = node.parentElement;
    }
    return null;
  }
  getBoundingClientRect() { return { top: 0, height: 20 }; }
  get offsetWidth() { return this.style.display === 'none' ? 0 : 100; }
  focus() {}
}

function matchesSelector(el, selector) {
  let rest = selector.trim();
  const scopeChild = rest.startsWith(':scope > ');
  if (scopeChild) rest = rest.slice(':scope > '.length);
  const tagMatch = rest.match(/^([a-z0-9]+)/i);
  if (tagMatch) {
    if (el.tagName !== tagMatch[1].toUpperCase()) return false;
    rest = rest.slice(tagMatch[0].length);
  }
  while (rest) {
    if (rest.startsWith('.')) {
      const m = rest.match(/^\.([A-Za-z0-9_-]+)/);
      if (!m || !el.classList.contains(m[1])) return false;
      rest = rest.slice(m[0].length);
    } else if (rest.startsWith('[')) {
      const m = rest.match(/^\[([A-Za-z0-9_-]+)(?:="([^"]*)")?\]/);
      if (!m) return false;
      if (m[2] === undefined) {
        if (!(m[1] in el.attributes)) return false;
      } else if ((el.getAttribute(m[1]) ?? el.dataset[m[1].replace(/^data-/, '').replace(/-([a-z])/g, (_, c) => c.toUpperCase())]) !== m[2]) {
        return false;
      }
      rest = rest.slice(m[0].length);
    } else {
      return false;
    }
  }
  return !scopeChild;
}
function matches(el, selector) {
  // Supports simple descendant selectors used by 02_nav.js.
  const parts = selector.trim().split(/\s+/);
  if (parts.length > 1) {
    if (!matchesSelector(el, parts[parts.length - 1])) return false;
    let node = el.parentElement;
    let i = parts.length - 2;
    while (node && i >= 0) {
      if (matches(node, parts[i])) i--;
      node = node.parentElement;
    }
    return i < 0;
  }
  return matchesSelector(el, selector);
}
function descendants(root, out = []) {
  for (const child of root.children) {
    out.push(child);
    descendants(child, out);
  }
  return out;
}
function queryAll(root, selector) {
  if (selector.includes(',')) return selector.split(',').flatMap(part => queryAll(root, part.trim()));
  const scopeChild = selector.trim().startsWith(':scope > ');
  const parts = selector.trim().split(/\s+/);
  const lastScope = scopeChild ? parts[parts.length - 1] : null;
  if (scopeChild && root.children.length) {
    const base = selector.slice(selector.indexOf('>') + 1).trim();
    return root.children.filter(child => matchesSelector(child, base));
  }
  const all = descendants(root);
  const seen = new Set();
  for (const el of all) {
    if (matches(el, selector) && !seen.has(el)) {
      seen.add(el);
      if (lastScope) return [el];
    }
  }
  return [...seen];
}

function buildNavigation({ savedSubtabs = {} } = {}) {
  const calls = [];
  const historyWrites = [];
  const storage = { ...savedSubtabs };
  const session = {};
  const body = new Element('body');
  const navRoot = new Element('div', { class: 'sidebar-nav' });
  const section = new Element('div', { class: 'nav-section' });
  const sectionLabel = new Element('div', { class: 'nav-section-label' });
  sectionLabel.textContent = 'Connections';
  section.appendChild(sectionLabel);
  const navItems = {};
  const addNav = (key, attributes, label) => {
    const el = new Element('button', { class: 'nav-item', ...attributes });
    const span = new Element('span', { class: 'nav-label' });
    span.textContent = label;
    el.appendChild(span);
    section.appendChild(el);
    navItems[key] = el;
  };
  addNav('providers', { 'data-tab': 'providers' }, 'Providers');
  addNav('credentials', { 'data-tab': 'credentials' }, 'Accounts & Credentials');
  addNav('client-keys', { 'data-subtab': 'client-keys', class: 'nav-item nav-sub-item' }, 'API Keys');
  addNav('settings', { 'data-tab': 'settings' }, 'System Settings');
  addNav('updates', { 'data-tab': 'updates' }, 'Updates');
  addNav('about', { 'data-tab': 'about' }, 'About RouteNest');
  navRoot.appendChild(section);
  body.appendChild(navRoot);

  const panels = {};
  for (const tab of ['dashboard', 'providers', 'credentials', 'settings', 'updates', 'about']) {
    const panel = new Element('div', { class: 'tab-panel', id: 'tab-' + tab });
    panel.style.display = 'none';
    panels[tab] = panel;
    body.appendChild(panel);
  }
  const credentialsPanel = panels.credentials;
  const subtabNav = new Element('div', { class: 'subtabs page-subtabs', 'data-page': 'credentials' });
  const connsTab = new Element('button', { class: 'subtab active', 'data-sub': 'conns' });
  const keysTab = new Element('button', { class: 'subtab', 'data-sub': 'client-keys' });
  subtabNav.appendChild(connsTab);
  subtabNav.appendChild(keysTab);
  credentialsPanel.appendChild(subtabNav);
  const connsPage = new Element('div', { class: 'page-subpage', 'data-subpage': 'conns' });
  const keysPage = new Element('div', { class: 'page-subpage', 'data-subpage': 'client-keys' });
  keysPage.style.display = 'none';
  credentialsPanel.appendChild(connsPage);
  credentialsPanel.appendChild(keysPage);
  const settingsPanel = panels.settings;
  const otherSubtabNav = new Element('div', { class: 'subtabs page-subtabs', 'data-page': 'other' });
  const otherTab = new Element('button', { class: 'subtab active', 'data-sub': 'one' });
  otherSubtabNav.appendChild(otherTab);
  settingsPanel.appendChild(otherSubtabNav);

  const ids = new Map();
  ids.set('currentPageTitle', new Element('div', { id: 'currentPageTitle' }));
  ids.set('currentNavSection', new Element('div', { id: 'currentNavSection' }));
  for (const [tab, panel] of Object.entries(panels)) ids.set('tab-' + tab, panel);

  const document = {
    body,
    documentElement: new Element('html'),
    querySelectorAll(selector) {
      if (selector === '.nav-item') return Object.values(navItems);
      if (selector === '.page-subtabs') return [subtabNav, otherSubtabNav];
      if (selector === '#importTabs .tab') return [];
      if (selector === '.nav-section .nav-item[data-tab]') return Object.values(navItems).filter(el => 'tab' in el.dataset);
      if (selector === '.nav-section .nav-item') return Object.values(navItems);
      return queryAll(body, selector);
    },
    querySelector(selector) {
      if (selector.startsWith('#tab-credentials .access-danger-details')) return null;
      const all = this.querySelectorAll(selector);
      return all[0] || null;
    },
    getElementById(id) { return ids.get(id) || null; },
    createElement(tag) { return new Element(tag); },
  };
  const location = { hash: '', href: 'http://127.0.0.1/admin/', pathname: '/admin/' };
  const documentElement = document.documentElement;
  const context = vm.createContext({
    _: id => document.getElementById(id),
    t: value => value,
    document,
    window: {},
    location,
    history: {
      replaceState(_state, _title, url) {
        historyWrites.push(url);
        location.hash = url.startsWith('#') ? url : '#' + String(url).split('#')[1];
      },
    },
    localStorage: {
      getItem: key => Object.prototype.hasOwnProperty.call(storage, key) ? storage[key] : null,
      setItem: (key, value) => { storage[key] = String(value); },
      removeItem: key => { delete storage[key]; },
    },
    sessionStorage: {
      getItem: key => Object.prototype.hasOwnProperty.call(session, key) ? session[key] : null,
      setItem: (key, value) => { session[key] = String(value); },
    },
    setTimeout: fn => { fn(); return 1; },
    clearTimeout() {},
    loadGlobal: () => calls.push('loadGlobal'),
    loadAccounts: () => calls.push('loadAccounts'),
    loadConnections: () => calls.push('loadConnections'),
    loadStats: () => calls.push('loadStats'),
    loadKeys: () => calls.push('loadKeys'),
    renderConfigurationCredentials: () => calls.push('renderConfigurationCredentials'),
    refreshSaveBar: () => calls.push('refreshSaveBar'),
    setActiveTab: value => session.__tab = value,
    closeMobileNav() {},
    closeProviderSetup() {},
    openProviderSetup: kind => calls.push('setup:' + kind),
    applyVersionSnapshot() {},
    syncSettingsPage: () => calls.push('syncSettingsPage'),
    checkForUpdate: () => calls.push('checkForUpdate'),
    renderAdminPrincipal() {},
    loadAdminSessions() {}, loadAdminUsers() {}, loadTrustedDevices() {}, loadSSOProviders() {},
    adminHasPermission: () => true,
    loadQuickStart() {},
    loadQuota() {},
    loadCombos() {},
    loadProviders() {},
    loadClineProxyConfig() {},
    loadGlobalHealth() {},
    applyRoutingAccess() {},
    applyLang() {},
  });
  vm.runInContext(ui('js/02_nav.js'), context, { filename: '02_nav.js' });
  return { context, calls, historyWrites, location, documentElement, ids, panels, subtabNav, connsTab, keysTab, connsPage, keysPage, navItems, storage, session, run: source => vm.runInContext(source, context) };
}

test('credentials routes are deterministic and independent of saved subtabs', () => {
  const uiState = buildNavigation({ savedSubtabs: { cline_admin_subtab_credentials: 'client-keys' } });
  assert.deepEqual(JSON.parse(uiState.run("JSON.stringify(parseAdminRoute('#credentials'))")), { tab: 'credentials', sub: 'conns', hash: 'credentials', raw: 'credentials' });
  assert.deepEqual(JSON.parse(uiState.run("JSON.stringify(parseAdminRoute('#client-keys'))")), { tab: 'credentials', sub: 'client-keys', hash: 'client-keys', raw: 'client-keys' });
  assert.deepEqual(JSON.parse(uiState.run("JSON.stringify(parseAdminRoute('#accounts'))")), { tab: 'credentials', sub: 'conns', hash: 'credentials', raw: 'accounts' });
  assert.equal(uiState.run("parseAdminRoute('#import').openClineImport"), true);
  assert.equal(uiState.run("parseAdminRoute('#updates').tab"), 'updates');

  // The saved client-keys preference did not hijack the initial page.
  assert.equal(uiState.keysPage.style.display, 'none');
  assert.equal(uiState.connsTab.classList.contains('active'), true);
  assert.equal(uiState.keysTab.classList.contains('active'), false);

  uiState.run("applyTab('credentials')");
  assert.equal(uiState.location.hash, '#credentials');
  assert.equal(uiState.panels.credentials.style.display, 'block');
  assert.equal(uiState.connsPage.style.display, '');
  assert.equal(uiState.keysPage.style.display, 'none');
  assert.equal(uiState.connsTab.classList.contains('active'), true);
  assert.equal(uiState.navItems.credentials.classList.contains('active'), true);
  assert.equal(uiState.navItems['client-keys'].classList.contains('active'), false);
  assert.equal(uiState.ids.get('currentPageTitle').textContent, 'Accounts & Credentials');

  uiState.run("applyTab('client-keys')");
  assert.equal(uiState.location.hash, '#client-keys');
  assert.equal(uiState.panels.credentials.style.display, 'block');
  assert.equal(uiState.keysPage.style.display, '');
  assert.equal(uiState.connsPage.style.display, 'none');
  assert.equal(uiState.keysTab.classList.contains('active'), true);
  assert.equal(uiState.navItems['client-keys'].classList.contains('active'), true);
  assert.equal(uiState.navItems['client-keys'].getAttribute('aria-current'), 'page');
  assert.equal(uiState.navItems.credentials.classList.contains('nav-parent-active'), true);
  assert.equal(uiState.navItems.credentials.getAttribute('aria-current'), null);

  // Returning through the sidebar resets the section to Provider Credentials.
  uiState.run("applyTab('credentials')");
  assert.equal(uiState.location.hash, '#credentials');
  assert.equal(uiState.connsPage.style.display, '');
  assert.equal(uiState.keysPage.style.display, 'none');
  assert.equal(uiState.navItems.credentials.classList.contains('active'), true);
  assert.equal(uiState.navItems['client-keys'].classList.contains('active'), false);
});

test('credentials subtab clicks update the route and sidebar destination together', () => {
  const uiState = buildNavigation();
  uiState.run("applyTab('credentials')");
  uiState.run("switchPageSubTab('credentials', 'client-keys')");
  assert.equal(uiState.location.hash, '#client-keys');
  assert.equal(uiState.keysPage.style.display, '');
  assert.equal(uiState.connsPage.style.display, 'none');
  assert.equal(uiState.keysTab.getAttribute('aria-selected'), 'true');
  assert.equal(uiState.navItems['client-keys'].classList.contains('active'), true);
  assert.ok(uiState.calls.includes('loadKeys'));

  uiState.run("switchPageSubTab('credentials', 'conns')");
  assert.equal(uiState.location.hash, '#credentials');
  assert.equal(uiState.connsPage.style.display, '');
  assert.equal(uiState.navItems.credentials.classList.contains('active'), true);
  assert.ok(uiState.calls.includes('renderConfigurationCredentials'));
});

test('settings, updates, and about each own a distinct route', () => {
  const uiState = buildNavigation();
  for (const tab of ['settings', 'updates', 'about']) {
    uiState.run("applyTab('" + tab + "')");
    assert.equal(uiState.location.hash, '#' + tab);
    assert.equal(uiState.panels[tab].style.display, 'block');
    assert.equal(uiState.navItems[tab].classList.contains('active'), true);
    for (const other of ['dashboard', 'providers', 'credentials', 'settings', 'updates', 'about'].filter(item => item !== tab)) {
      assert.equal(uiState.panels[other].style.display, 'none', other + ' hidden while ' + tab + ' is active');
    }
  }
  assert.ok(uiState.calls.includes('syncSettingsPage'));
  assert.ok(uiState.calls.includes('checkForUpdate'));
});

// ---------- Settings and Updates behaviour ----------
const shellSource = ui('js/03_shell.js');
const externalSource = shellSource.slice(shellSource.indexOf('// Validate an external link'), shellSource.indexOf('// ========== 主题'));
const updatesSource = ui('js/25_settings_updates.js');

function externalHarness({ native = false, apiImpl, hasExternal = true } = {}) {
  const calls = [];
  const clicked = [];
  const toasts = [];
  const elements = new Map();
  const field = (id) => ({ id, textContent: '', className: '', hidden: false, disabled: false, href: '', style: {}, children: [], attrs: {}, appendChild(child) { this.children.push(child); child.parentElement = this; }, setAttribute(name, value) { this.attrs[name] = value; }, removeAttribute(name) { delete this.attrs[name]; }, onclick: null });
  for (const id of ['updatesStatusBadge', 'updatesCurrentVersion', 'updatesLatestVersion', 'updatesPublishedAt', 'updatesCheckedAt', 'updatesResult', 'updatesLatestReleaseLink', 'updatesReleaseSummary', 'updatesReleaseNotesDetails', 'updatesReleaseNotes', 'aboutVersion']) elements.set(id, field(id));
  const document = {
    body: { appendChild(el) { el.parentElement = this; }, removeChild(el) { el.parentElement = null; } },
    createElement(tag) {
      return {
        tagName: tag.toUpperCase(), href: '', target: '', rel: '', textContent: '', className: '', style: {}, children: [], attrs: {}, parentElement: null,
        setAttribute(name, value) { this.attrs[name] = value; },
        appendChild(child) { this.children.push(child); child.parentElement = this; },
        click() { clicked.push({ href: this.href, target: this.target, rel: this.rel }); },
        remove() { this.removed = true; },
      };
    },
  };
  const context = vm.createContext({
    _: id => elements.get(id) || null,
    document,
    URL,
    t: value => value,
    tx: value => value,
    LC: () => 'en-US',
    toast: (message, tone) => toasts.push({ message, tone }),
    nativeDesktopAvailable: () => native,
    openExternalLink: undefined,
    api: async (method, path, body) => {
      calls.push({ method, path, body });
      return apiImpl ? apiImpl(method, path, body) : { success: true, data: {} };
    },
    location: { href: 'http://127.0.0.1:3479/admin/' },
    history: { replaceState() {} },
    setTimeout, clearTimeout,
    _verCheckDone: false,
  });
  vm.runInContext(externalSource, context, { filename: '03_shell.js external' });
  if (hasExternal) vm.runInContext(updatesSource, context, { filename: '25_settings_updates.js' });
  return { context, elements, calls, clicked, toasts, run: source => vm.runInContext(source, context) };
}

test('ordinary browser external links open a tab directly and never call the server opener', async () => {
  const h = externalHarness({ native: false });
  const opened = await h.run("openExternal('https://github.com/dhananjaym182/RouteNest/releases')");
  assert.equal(opened, true);
  assert.equal(h.calls.length, 0);
  assert.equal(h.clicked.length, 1);
  assert.equal(h.clicked[0].href, 'https://github.com/dhananjaym182/RouteNest/releases');
  assert.equal(h.clicked[0].target, '_blank');
  assert.match(h.clicked[0].rel, /noopener/);
  assert.equal(h.toasts.some(toast => toast.tone === 'success'), false, 'browser navigation has no false server-opened toast');

  const invalid = await h.run("openExternal('javascript:alert(1)')");
  assert.equal(invalid, false);
  assert.equal(h.clicked.length, 1, 'invalid URL is not opened');
  assert.equal(h.toasts.at(-1).tone, 'error');
});

test('native external links report success only after the backend opener succeeds', async () => {
  const success = externalHarness({ native: true, apiImpl: async () => ({ success: true }) });
  assert.equal(await success.run("openExternal('https://github.com/dhananjaym182/RouteNest/releases')"), true);
  assert.deepEqual(JSON.parse(JSON.stringify(success.calls)), [{ method: 'POST', path: '/open-external', body: { url: 'https://github.com/dhananjaym182/RouteNest/releases' } }]);
  assert.equal(success.toasts.at(-1).message, '已在系统浏览器中打开');

  const failure = externalHarness({ native: true, apiImpl: async () => { throw new Error('no browser opener succeeded'); } });
  assert.equal(await failure.run("openExternal('https://github.com/dhananjaym182/RouteNest/releases')"), false);
  assert.equal(failure.toasts.some(toast => toast.tone === 'success'), false, 'failure never shows success feedback');
  assert.match(failure.toasts.at(-1).message, /no browser opener succeeded/);

  const event = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
  failure.context.event = event;
  failure.calls.length = 0;
  assert.equal(failure.run("openExternalLink(event, 'https://example.com')"), false);
  assert.equal(event.defaultPrevented, true);
  await Promise.resolve();
  assert.equal(failure.calls.length, 1, 'desktop link hands the URL to the backend');

  const browser = externalHarness({ native: false });
  const plainEvent = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
  browser.context.event = plainEvent;
  assert.equal(browser.run("openExternalLink(event, 'https://example.com')"), true);
  assert.equal(plainEvent.defaultPrevented, false, 'browser anchor keeps its native target=_blank behaviour');
});

test('updates page renders release details and keeps release links valid', async () => {
  const h = externalHarness({ native: false });
  const fixture = {
    current: 'v0.5.14-local.20261223', latest: 'v0.5.14', releaseName: 'RouteNest v0.5.14',
    releaseNotes: 'Stable notes\n- item', releaseURL: 'https://github.com/dhananjaym182/RouteNest/releases/tag/v0.5.14',
    publishedAt: '2026-12-20T10:00:00Z', checkedAt: 1797975583000, updateAvailable: true,
  };
  h.context.fixture = fixture;
  h.context.api = async (method, path) => {
    h.calls.push({ method, path });
    return { data: fixture };
  };
  const btn = { innerHTML: '', disabled: false, attrs: {}, setAttribute(name, value) { this.attrs[name] = value; }, removeAttribute(name) { delete this.attrs[name]; } };
  h.context.btn = btn;
  await h.run('checkForUpdate(true, btn)');
  assert.equal(h.calls.at(-1).path, '/version-check?force=1');
  assert.equal(h.elements.get('updatesStatusBadge').textContent, '发现新版本 v0.5.14');
  assert.match(h.elements.get('updatesStatusBadge').className, /warning/);
  assert.equal(h.elements.get('updatesCurrentVersion').textContent, 'v0.5.14-local.20261223');
  assert.equal(h.elements.get('updatesLatestVersion').textContent, 'v0.5.14');
  assert.match(h.elements.get('updatesResult').textContent, /发现新版本 v0\.5\.14/);
  assert.equal(h.elements.get('updatesLatestReleaseLink').href, fixture.releaseURL);
  assert.equal(h.elements.get('updatesReleaseSummary').children[0].textContent, 'RouteNest v0.5.14');
  assert.equal(h.elements.get('updatesReleaseNotesDetails').hidden, false);
  assert.equal(h.elements.get('updatesReleaseNotes').textContent, fixture.releaseNotes);
  assert.equal(btn.disabled, false);

  // Unsafe release URLs fall back to the official releases page.
  h.elements.get('updatesLatestReleaseLink').href = '';
  h.context.api = async () => ({ data: { ...fixture, releaseURL: 'javascript:alert(1)' } });
  await h.run('checkForUpdate(false, null)');
  assert.equal(h.elements.get('updatesLatestReleaseLink').href, 'https://github.com/dhananjaym182/RouteNest/releases');

  // Failed first check reports failure, not "up to date" or success.
  h.context.api = async () => ({ data: { current: fixture.current, error: 'rate limited' } });
  await h.run('checkForUpdate(true, null)');
  assert.equal(h.elements.get('updatesStatusBadge').textContent, '检查失败');
  assert.match(h.elements.get('updatesStatusBadge').className, /negative/);
  assert.match(h.elements.get('updatesResult').textContent, /rate limited/);
});

test('settings page syncs model scope and does not let viewers edit it', () => {
  const h = externalHarness({ native: false });
  const scope = { value: 'all', disabled: false };
  const topScope = { value: 'all' };
  const readonly = { hidden: true };
  const elements = h.elements;
  elements.set('settingsModelScope', scope);
  elements.set('settingsModelScopeReadOnly', readonly);
  elements.set('modelScopeSwitch', topScope);
  let canWrite = true;
  h.context.adminHasPermission = () => canWrite;
  h.context.document.querySelector = () => null;
  h.context.loadConfig = () => {};
  vm.runInContext(ui('js/05_model_scope.js'), h.context, { filename: '05_model_scope.js' });
  h.run("applyModelScopeUI('free')");
  assert.equal(scope.value, 'free');
  assert.equal(topScope.value, 'free');
  assert.equal(scope.disabled, false);
  assert.equal(readonly.hidden, true);

  canWrite = false;
  h.run("applyModelScopeUI('paid')");
  assert.equal(scope.value, 'paid');
  assert.equal(scope.disabled, true);
  assert.equal(readonly.hidden, false);
});
