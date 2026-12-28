// Run with: node --test tools/admin_credentials_page.test.mjs
// Accounts & Credentials (#credentials): permission gating, load / failure states, the summary,
// account-health refresh, the generated-key banner timer, the Cline pool tab and handler escaping.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const ui = name => readFileSync(new URL('../internal/admin/ui/' + name, import.meta.url), 'utf8');
const assets = ['04_accounts.js', '05_settings.js', '05_model_scope.js', '11_connections.js', '15_dashboard.js'];
// 01_core.js needs the whole i18n dictionary at load; take only its real escaping helpers.
const coreLine = prefix => ui('js/01_core.js').split('\n').find(line => line.startsWith(prefix));
const escapeHTML = value => String(value == null ? '' : value).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

function createUI({ permissions = ['credential.write'], api: apiImpl } = {}) {
  const elements = new Map();
  const field = (extra = {}) => ({ innerHTML: '', textContent: '', value: '', hidden: false, style: {}, dataset: {}, children: [], appendChild() {}, querySelector: () => null, querySelectorAll: () => [], ...extra });
  const subpages = ['conns', 'cline', 'inventory', 'client-keys'].map(name => field({ dataset: { subpage: name } }));
  const tabs = field();
  const panel = field({
    querySelector: selector => selector === '.credential-view-tabs' ? tabs : null,
    querySelectorAll: selector => selector === ':scope > .page-subpage' ? subpages : [],
  });
  for (const id of ['credentialSummary', 'credentialAccessNote', 'connectionsList', 'dashAttention', 'keysList', 'keyGenResult', 'keyNameInput', 'accountTableBody', 'accountCards', 'accountPager', 'accSearchCount', 'selCount', 'delCount', 'resetCount', 'accSelAll']) elements.set(id, field());
  elements.set('tab-credentials', panel);
  elements.get('credentialAccessNote').hidden = true;

  const calls = [];
  const timers = [];
  const toasts = [];
  const context = vm.createContext({
    _: id => elements.get(id) || null,
    esc: escapeHTML,
    document: {
      createElement: () => { const el = field(); el.addEventListener = () => {}; el.setAttribute = () => {}; el.appendChild = child => el.children.push(child); return el; },
      querySelector: () => null, querySelectorAll: () => [], addEventListener() {},
    },
    window: {},
    t: value => value, tx: value => value,
    uiIcon: name => '<i class="ic-' + name + '"></i>',
    ICON_LOGINS: '', ICON_ACCOUNTS: '',
    formatNumber: value => String(value), formatTokenCount: value => String(value), formatDateTime: () => '', formatCooldown: () => '',
    countLabel: undefined,
    toast: (message, kind) => toasts.push({ message, kind }),
    showConfirm: async () => true,
    copyText() {}, fallbackCopy() {},
    adminHasPermission: permission => permissions.includes(permission),
    loadStats() {}, loadGlobal() {}, renderModelUsage() {}, _cachedModels: [{}],
    refreshProvDetailIfOpen() {}, renderConnPick() {}, connImportBuildSelect() {}, flowLabel: value => value,
    _globalData: null,
    setTimeout: (fn, ms) => { timers.push({ fn, ms, cleared: false }); return timers.length - 1; },
    clearTimeout: id => { if (timers[id]) timers[id].cleared = true; },
    Date, JSON, Math, Set, Object, Array, String, Number,
    api: async (method, path, body) => { calls.push(method + ' ' + path); return apiImpl ? apiImpl(method, path, body) : { data: {} }; },
  });
  context.window = context;
  vm.runInContext([coreLine('const escAttr'), coreLine('const jsArg')].join('\n'), context, { filename: '01_core.js (escaping helpers)' });
  for (const asset of assets) vm.runInContext(ui('js/' + asset), context, { filename: asset });
  return {
    context, calls, timers, toasts, elements, subpages, tabs,
    run: source => vm.runInContext(source, context),
    html: id => elements.get(id).innerHTML,
  };
}

const okApi = (accounts = [], connections = [], health = {}) => async (method, path) => {
  if (path === '/accounts') return { data: { accounts } };
  if (path === '/connections') return { data: { connections, flows: [], flowLabels: {} } };
  if (path === '/account-health') return { data: { accounts: health } };
  if (path === '/keys') return { data: { keys: [] } };
  return { data: {} };
};

test('without credential.write nothing is requested, and the page explains why instead of showing empty states', async () => {
  const page = createUI({ permissions: ['admin.view'], api: okApi() });
  await page.run('loadAccounts()');
  await page.run('loadConnections()');
  assert.deepEqual(page.calls, [], 'no 403-bound call is made');
  assert.equal(page.toasts.length, 0, 'no error toast');
  assert.equal(page.elements.get('credentialAccessNote').hidden, false, 'the explanation is shown');
  assert.equal(page.tabs.hidden, true, 'the sub-tabs are hidden');
  assert.ok(page.subpages.every(p => p.hidden), 'every sub-page is hidden');
  assert.equal(page.html('credentialSummary'), '', 'no summary tiles that read "none connected"');
  assert.doesNotMatch(page.html('connectionsList'), /暂无登录连接/);
});

test('with credential.write the explanation is hidden and the sub-pages are available', async () => {
  const page = createUI({ api: okApi([{ accountId: 'acc_1', email: 'a@x.test', status: 'active' }]) });
  await page.run('loadAccounts()');
  assert.equal(page.elements.get('credentialAccessNote').hidden, true);
  assert.equal(page.tabs.hidden, false);
  assert.ok(page.subpages.every(p => p.hidden === false));
});

test('the dashboard attention panel does not claim the pool is healthy when the role cannot read it', async () => {
  const denied = createUI({ permissions: ['admin.view'], api: okApi() });
  await denied.run('renderAttention()');
  assert.match(denied.html('dashAttention'), /账号与连接状态需要凭据管理权限/);
  assert.doesNotMatch(denied.html('dashAttention'), /账号池健康/);
  assert.deepEqual(denied.calls, []);

  const allowed = createUI({ api: okApi() });
  await allowed.run('renderAttention()');
  assert.match(allowed.html('dashAttention'), /账号池健康/);
});

test('a failed connections load is shown as a failure with a retry, not as "no connections"', async () => {
  const page = createUI({ api: async (method, path) => { if (path === '/connections') throw new Error('boom <b>x</b>'); return { data: {} }; } });
  await page.run('loadConnections()');
  const html = page.html('connectionsList');
  assert.match(html, /加载登录连接失败/);
  assert.match(html, /boom &lt;b&gt;x&lt;\/b&gt;/, 'the message is escaped');
  assert.match(html, /loadConnections\(true\)/, 'retry reloads fresh');
  assert.doesNotMatch(html, /暂无登录连接/);
});

test('summary tiles say loading until their own source answers, and failed when it fails', async () => {
  const page = createUI({ api: async (method, path) => { if (path === '/connections') throw new Error('down'); return { data: {} }; } });
  page.run('renderCredentialSummary()');
  let html = page.html('credentialSummary');
  assert.equal((html.match(/加载中…/g) || []).length, 3, 'all three tiles are loading, none claims 0');
  assert.doesNotMatch(html, /尚未登录|尚未配置/);

  await page.run('loadConnections()');
  html = page.html('credentialSummary');
  assert.match(html, /is-error[\s\S]*加载失败/);
  assert.equal((html.match(/加载失败/g) || []).length, 1, 'only the failed tile reports failure');
  assert.equal((html.match(/加载中…/g) || []).length, 2);
});

test('summary shows real counts once loaded, including a genuine zero', async () => {
  const page = createUI({ api: okApi([{ accountId: 'a1', email: 'x', status: 'active' }, { accountId: 'a2', email: 'y', status: 'active' }], []) });
  await page.run('loadConnections()');
  await page.run('loadAccounts()');
  page.run("_globalData = { credentials: [{ id: 'c1', providerIds: ['p1'], usageCount: 4 }] }; renderCredentialSummary()");
  const html = page.html('credentialSummary');
  assert.match(html, /summary-value">0<[\s\S]*尚未登录/, 'a loaded, empty OAuth list is a real zero');
  assert.match(html, /summary-value">1<[\s\S]*个 Provider/);
  assert.match(html, /summary-value">2<[\s\S]*内置账号池/);
});

test('a failed /accounts load marks the pool tile failed', async () => {
  const page = createUI({ api: async (method, path) => { if (path === '/accounts') throw new Error('nope'); return { data: { accounts: {} } }; } });
  await page.run('loadAccounts()');
  assert.match(page.html('credentialSummary'), /内置账号池|加载失败/);
  assert.match(page.html('credentialSummary'), /is-error/);
  assert.equal(page.toasts.length, 1);
});

test('account health is refetched on every account load and survives a failed refresh', async () => {
  let healthCalls = 0, fail = false;
  const page = createUI({
    api: async (method, path) => {
      if (path === '/account-health') { healthCalls++; if (fail) throw new Error('x'); return { data: { accounts: { acc_1: [1, 1, 0] } } }; }
      if (path === '/accounts') return { data: { accounts: [{ accountId: 'acc_1', email: 'a@x.test', status: 'active' }] } };
      return { data: {} };
    },
  });
  await page.run('loadAccounts()');
  await page.run('loadAccounts()');
  assert.equal(healthCalls, 2, 'refetched, not cached for the page lifetime');
  assert.match(page.html('accountTableBody'), /heat-blocks/);
  fail = true;
  await page.run('loadAccounts()');
  assert.equal(healthCalls, 3);
  assert.match(page.html('accountTableBody'), /heat-blocks/, 'previous strips are kept when the refresh fails');
});

test('a second generated key is not wiped by the first key\'s timer', async () => {
  const page = createUI({ api: async (method, path) => path === '/keys/generate' ? { data: { key: 'sk-' + Math.random() } } : { data: { keys: [] } } });
  page.elements.get('keyNameInput').value = 'first';
  await page.run('generateKey(null)');
  page.elements.get('keyNameInput').value = 'second';
  await page.run('generateKey(null)');
  const live = page.timers.filter(t => !t.cleared);
  assert.equal(page.timers.length, 2);
  assert.equal(live.length, 1, 'the first timer was cancelled; only the latest one can clear the banner');
  assert.equal(page.timers[0].cleared, true);
});

test('the key name is required and sent when generating a key', async () => {
  const bodies = [];
  const page = createUI({
    api: async (method, path, body) => {
      bodies.push({ method, path, body });
      if (path === '/keys/generate') return { data: { key: 'cline_named' } };
      return { data: { keys: [] } };
    },
  });
  page.elements.get('keyNameInput').value = '   ';
  await page.run('generateKey(null)');
  assert.equal(bodies.length, 0, 'a blank name does not call the API');
  assert.equal(page.toasts.at(-1).kind, 'error', 'the missing name is reported');
  page.elements.get('keyNameInput').value = '  CI  ';
  await page.run('generateKey(null)');
  const generated = bodies.find(call => call.path === '/keys/generate');
  assert.equal(generated.body.name, 'CI');
});

test('client API key page shows OpenAI and Anthropic base URLs from the current origin', () => {
  const page = createUI();
  page.elements.set('clientKeyOpenAIUrl', { textContent: '' });
  page.elements.set('clientKeyAnthropicUrl', { textContent: '' });
  page.run("location = { origin: 'http://127.0.0.1:3467/' }; applyClientKeyEndpoints()");
  assert.equal(page.elements.get('clientKeyOpenAIUrl').textContent, 'http://127.0.0.1:3467/v1');
  assert.equal(page.elements.get('clientKeyAnthropicUrl').textContent, 'http://127.0.0.1:3467');
});

test('named keys show their name and unnamed keys read as legacy', async () => {
  const page = createUI({
    api: async (method, path) => path === '/keys'
      ? { data: { keys: ['cline_named', 'cline_legacy'], keyNames: { cline_named: 'CI' } } }
      : { data: {} },
  });
  const list = page.elements.get('keysList');
  list.appendChild = child => list.children.push(child);
  await page.run('loadKeys()');
  const rows = list.children;
  assert.equal(rows.length, 2);
  assert.equal(rows[0].children[0].children[0].textContent, 'CI');
  assert.equal(rows[1].children[0].children[0].textContent, '旧版密钥');
});

test('a failed key-list load shows the reason and a retry', async () => {
  const page = createUI({ api: async () => { throw new Error('store <i>down</i>'); } });
  await page.run('loadKeys()');
  const html = page.html('keysList');
  assert.match(html, /加载失败: store &lt;i&gt;down&lt;\/i&gt;/);
  assert.match(html, /onclick="loadKeys\(\)"/);
});

test('header refresh reloads provider credentials only, and never requests client keys', async () => {
  const allowed = createUI({ api: okApi() });
  allowed.context.loadConnections = async () => {};
  allowed.run('refreshCredentials()');
  await Promise.resolve();
  assert.ok(allowed.calls.includes('GET /accounts'));
  assert.ok(!allowed.calls.includes('GET /keys'), 'client keys are loaded on the Client API Keys page only');

  const denied = createUI({ permissions: ['admin.view'], api: okApi() });
  denied.context.loadConnections = async () => {};
  denied.run('refreshCredentials()');
  await Promise.resolve();
  assert.deepEqual(denied.calls.filter(call => call !== 'GET /stats'), [], 'only /stats (admin.view) is allowed');
});

// Decode an HTML attribute value the way the parser does, then run it as the event handler would.
const decodeAttr = value => value.replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
function runHandlers(html, id) {
  const seen = [];
  const sandbox = vm.createContext({
    alert: () => seen.push('INJECTED'),
    ...Object.fromEntries(['onSelAccount', 'testAccount', 'resetAccount', 'deleteAccount', 'testConnection', 'deleteConnection', 'toggleConnStats'].map(name => [name, (...args) => seen.push([name, args[0]])])),
    toggleModelUsage() {}, // handlers that take no id are irrelevant here
    openDashboardModelUsage() {},
  });
  const handlers = [...html.matchAll(/ on(?:click|change)="([^"]*)"/g)].map(m => decodeAttr(m[1]));
  for (const code of handlers) vm.runInContext(`(function(){ ${code} }).call({ checked: true })`, sandbox);
  return { seen, count: handlers.length };
}

test('hostile account and connection ids stay one string argument and never execute', async () => {
  const evil = `x');alert(1);//"><img src=x onerror=alert(2)>`;
  const page = createUI({ api: okApi([{ accountId: evil, email: 'a@x.test', status: 'active' }], [{ id: evil, provider: 'kilocode', status: 'active', authType: 'device_code', email: 'e@x.test' }]) });
  await page.run('loadAccounts()');
  await page.run('loadConnections()');
  for (const [name, html] of [['table', page.html('accountTableBody')], ['cards', page.html('accountCards')], ['connections', page.html('connectionsList')]]) {
    assert.doesNotMatch(html, /<img/, name + ': no injected element');
    const { seen, count } = runHandlers(html, evil);
    assert.ok(count >= 3, name + ': handlers were found (' + count + ')');
    assert.ok(!seen.includes('INJECTED'), name + ': hostile id executed code');
    assert.ok(seen.every(entry => entry[1] === evil), name + ': every handler received the id intact');
  }
  assert.match(page.html('accountTableBody'), /data-account-id="x&#39;\);alert\(1\)/);
});

test('"select all" fallback reads account ids from data-account-id, not from the handler text', () => {
  const page = createUI();
  const ids = [];
  const box = { checked: true };
  const checkboxes = ["a'1", 'b"2'].map(id => ({ dataset: { accountId: id }, checked: false, getAttribute: () => { throw new Error('must not parse onchange'); } }));
  page.context.document.querySelectorAll = () => checkboxes;
  page.run('_accSearch = ""; _lastAccountList = []');
  page.run('toggleAllAccountSel({ checked: true })');
  assert.deepEqual(JSON.parse(page.run('JSON.stringify([..._checkedAccounts])')), ["a'1", 'b"2']);
  assert.ok(checkboxes.every(cb => cb.checked));
  assert.ok(box && ids);
});

test('provider credentials and Cline diagnostics are two tabs on the credentials page', () => {
  const html = ui('html/pages/accounts.html');
  const tabs = [...html.matchAll(/<button[^>]*data-sub="([^"]+)"/g)].map(match => match[1]);
  assert.deepEqual(tabs, ['conns', 'cline'], 'one tab for other providers, one for Cline diagnostics and the account pool');
  assert.match(html, /data-subpage="conns"[^>]*id="credentialUnifiedView"/);
  assert.match(html, /data-subpage="cline"[^>]*id="clineCredentialDiagnostics"/);
  assert.doesNotMatch(html, /<details[^>]*clineCredentialDiagnostics|<summary>Cline/, 'Cline diagnostics are a tab, not a collapsed details block');
  for (const id of ['accountTableBody', 'accountCards', 'accountPager', 'poolCapBar', 'statTotal', 'configurationCredentials', 'clineCredentialDiagnostics']) {
    assert.ok(html.includes(`id="${id}"`), id + ' belongs to the credentials views');
  }
  assert.ok(html.includes('id="connectionsList"') && html.includes('id="configurationCredentials"'));
  assert.ok(!html.includes('data-conn-provider-groups'), 'credentials do not duplicate the OAuth integration directory');
  assert.doesNotMatch(html, /id="keysList"|id="credentialClientKeys"|data-sub="client-keys"/, 'client API keys moved to their own page');
  assert.match(html, /onclick="refreshCredentials\(\)">刷新/);
  assert.match(html, /id="credentialAccessNote"[^>]*hidden/);
});

test('Model Usage lives on the dashboard and is fed by every provider source', () => {
  const dash = ui('html/pages/dashboard.html');
  const accounts = ui('html/pages/accounts.html');
  const js = ui('js/15_dashboard.js');
  assert.match(dash, /id="modelUsageSection"/, 'Model Usage section belongs to the overview page');
  assert.doesNotMatch(accounts, /id="modelUsageSection"/, 'Model Usage is no longer on the credentials page');
  assert.match(js, /api\('GET', '\/model-usage'\)/, 'dashboard reads the merged model-usage endpoint');
  assert.match(js, /'Cline 账号池'/, 'pool rows are grouped');
  assert.match(js, /'登录连接'/, 'connection rows are grouped');
  assert.match(js, /'Provider 请求日志'/, 'provider API-key rows are grouped');
});

test('client API keys are a standalone page and their note describes what Copy actually does', () => {
  const html = ui('html/pages/api_keys.html'), settings = ui('js/05_settings.js');
  assert.doesNotMatch(html + settings, /新密钥只在生成后短暂完整显示|完整密钥已隐藏|新密钥仅在此处完整显示/);
  assert.match(html, /点击「复制」会复制完整密钥/);
  assert.match(html, /id="tab-client-keys"/);
  assert.match(html, /id="keysList"/);
  assert.match(html, /data-admin-permission="credential.write"/);
});

test('accounts page owns upstream credentials only and the client keys page owns inbound keys', () => {
  const html = ui('html/pages/accounts.html');
  const keys = ui('html/pages/api_keys.html');
  const dictionarySource = ui('js/01_i18n.js');
  const dictionary = new Function(dictionarySource.slice(dictionarySource.indexOf('const I18N = {'), dictionarySource.indexOf('\n};', dictionarySource.indexOf('const I18N = {')) + 3).replace('const I18N =', 'return'))();

  const subtitle = html.match(/class="large-subtitle">([^<]+)</)[1];
  assert.match(subtitle, /RouteNest 调用上游 Provider/, 'subtitle names the upstream provider direction');
  assert.doesNotMatch(subtitle, /客户端调用 RouteNest/, 'accounts page no longer owns client keys');
  assert.doesNotMatch(html, /客户端 API 密钥/, 'accounts page no longer mentions client keys');
  assert.doesNotMatch(html, /credential-boundary/, 'the old scope note is gone');
  assert.ok(dictionary[subtitle], 'accounts subtitle has an English translation');

  const keysSubtitle = keys.match(/class="large-subtitle">([^<]+)</)[1];
  assert.match(keysSubtitle, /客户端调用 RouteNest/, 'client API key page names the inbound direction');
  assert.ok(dictionary[keysSubtitle], 'client API key subtitle has an English translation');
  assert.match(keys, /data-admin-permission="credential.write"/);
  const header = keys.slice(keys.indexOf('<div class="page-header">'), keys.indexOf('id="apiKeyAccessNote"'));
  assert.doesNotMatch(header, /id="genKeyButton"|id="keyNameInput"/, 'generate controls live in the page body, not the header');
  assert.match(keys, /class="key-create-panel"[\s\S]*id="keyNameInput"[\s\S]*id="genKeyButton"/, 'key creation is the main body panel');
  assert.match(keys, /required aria-required="true"/, 'key name is mandatory');
  assert.match(keys, /id="clientKeyOpenAIUrl"/);
  assert.match(keys, /id="clientKeyAnthropicUrl"/);
  assert.ok(!keys.includes('<h2 class="section-title"><span>客户端 API 密钥'), 'no duplicate Client API Keys heading');
});
