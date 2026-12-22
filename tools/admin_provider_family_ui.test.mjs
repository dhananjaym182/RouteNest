import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const escapeHTML = value => String(value).replace(/[&<>"']/g, character => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[character]));

function createUI(families = []) {
  const elements = new Map();
  const field = (extra = {}) => ({ value: '', textContent: '', innerHTML: '', hidden: false, disabled: false, checked: false, style: {}, dataset: {}, focus() {}, classList: { add() {}, remove() {}, toggle() {}, contains: () => false }, ...extra });
  for (const id of ['providerFamilyMigrationDetails', 'providerFamilyMigrationBody', 'providerFamilyMigrationSummary', 'providerFamilyMigrationApply', 'provFamily', 'provFamilyName', 'provFamilyPrefix', 'provFamilyJoinConfirm', 'provFamilyJoinConfirmWrap', 'provFamilyPreview', 'provFamilyIdentityNote', 'providerFamilyCatalog', 'provName']) elements.set(id, field());
  const calls = [];
  let familyResponse = { data: { families: [], offerings: [], migration: {}, defaultProviderByModel: {} } };
  let migration = migrationPreview();
  const context = vm.createContext({
    _: id => elements.get(id) || null,
    t: value => value, I18N_REV: { 'New provider family': '新建 Provider family' }, esc: escapeHTML, escAttr: escapeHTML, LC: () => 'en', formatTokenCount: value => String(value),
    toast: () => {}, globalJS: value => escapeHTML(JSON.stringify(String(value))),
    globalSkeleton: () => '<loading>',
    api: async (method, path, body) => {
      calls.push({ method, path, body });
      if (path === '/provider-families') return familyResponse;
      if (path === '/provider-families/migration') return { data: migration };
      if (path === '/provider-families/migration/apply') return { data: { status: 'complete' } };
      if (path === '/provider-families/default') return { data: body };
      throw new Error('unexpected request ' + method + ' ' + path);
    },
    confirm: async () => true,
    document: { addEventListener() {}, querySelectorAll: () => [] },
  });
  vm.runInContext(readFileSync(new URL('../internal/admin/ui/js/06_providers_custom.js', import.meta.url), 'utf8'), context);
  vm.runInContext(readFileSync(new URL('../internal/admin/ui/js/23_provider_families.js', import.meta.url), 'utf8'), context);
  const setResponse = value => { familyResponse = { data: value }; };
  const run = source => vm.runInContext(source, context);
  return { calls, elements, run, setResponse, setMigration: value => { migration = value; }, html: id => elements.get(id).innerHTML };
}

const offerings = [
  { familyId: 'family_a', familyName: 'Family A', prefix: 'fa', modelId: 'shared/model', qualifiedId: 'fa/shared/model', instanceCount: 2, eligibleCount: 1, availability: 'partial', instances: [
    { providerId: 'a1', providerName: 'A1', upstreamModelId: 'vendor/a', access: 'free', providerEnabled: true, context: 1000 },
    { providerId: 'a2', providerName: 'A2', upstreamModelId: 'vendor/a2', access: 'paid_api', providerEnabled: false, context: 2000 },
  ] },
  { familyId: 'family_b', familyName: 'Family B', prefix: 'fb', modelId: 'shared/model', qualifiedId: 'fb/shared/model', instanceCount: 1, eligibleCount: 1, availability: 'available', instances: [
    { providerId: 'b1', providerName: 'B1', upstreamModelId: 'vendor/b', access: 'paid_api', providerEnabled: true, context: 4000 },
  ] },
];

function migrationPreview() {
  return {
    dryRun: true, status: 'needs_decision', reportId: 'pfm_test',
    proposedMembership: { a1: 'family_a', a2: 'family_a', b1: 'family_b' },
    proposedDefaults: {},
    unresolvedDefaults: [{ modelId: 'shared/model', reason: 'multiple provider families', candidates: offerings }],
    unresolvedComboEntries: [{ modelId: 'combo-a:0', reason: 'legacy entry', candidates: offerings }],
  };
}

test('translation lookup maps English component labels back to Chinese dictionary keys', () => {
  const core = readFileSync(new URL('../internal/admin/ui/js/01_core.js', import.meta.url), 'utf8');
  const definition = core.match(/function t\(s\)\s*\{[\s\S]*?\n\}/);
  assert.ok(definition, 't() definition found');
  const context = vm.createContext({
    LANG: 'zh', I18N: { '新建 Provider family': 'New provider family' },
    I18N_REV: { 'New provider family': '新建 Provider family' },
  });
  vm.runInContext(definition[0], context);
  assert.equal(vm.runInContext('t("New provider family")', context), '新建 Provider family');
});

test('family catalog keeps same raw model separate across families and shows child instances', async () => {
  const ui = createUI();
  ui.setResponse({ families: [], offerings, migration: {}, defaultProviderByModel: { 'shared/model': 'family_b' } });
  await ui.run('loadProviderFamilies()');
  const rows = ui.run('providerFamilyCatalogRows()');
  assert.equal(rows.length, 2);
  assert.deepEqual(JSON.parse(JSON.stringify(rows.map(row => [row.qualifiedId, row.instances.map(instance => instance.providerId)]))), [
    ['fa/shared/model', ['a1', 'a2']],
    ['fb/shared/model', ['b1']],
  ]);
});

test('default-family selection posts the raw model and exact selected family', async () => {
  const ui = createUI();
  await ui.run('setDefaultProviderFamily("shared/model", "family_b")');
  assert.deepEqual(JSON.parse(JSON.stringify(ui.calls.find(call => call.path === '/provider-families/default'))), { method: 'POST', path: '/provider-families/default', body: { modelId: 'shared/model', familyId: 'family_b' } });
});

test('family catalog names remain keyboard-accessible copy actions', async () => {
  const ui = createUI();
  ui.setResponse({ families: [], offerings, migration: {}, defaultProviderByModel: {} });
  await ui.run('loadProviderFamilies()');
  const html = ui.run('providerFamilyCatalogHTML(providerFamilyCatalogRows()[0])');
  assert.match(html, /<button type="button"[^>]*onclick="copyText\(/);
  assert.match(html, /aria-label="[^"]*fa\/shared\/model/);
});

test('an unresolved bare default is shown as unresolved rather than an implicit first family', async () => {
  const ui = createUI();
  ui.setResponse({ families: [], offerings, migration: {}, defaultProviderByModel: {} });
  await ui.run('loadProviderFamilies()');
  const html = ui.run('providerFamilyCatalogHTML(providerFamilyCatalogRows()[0])');
  assert.match(html, /<option value="" selected>/);
  assert.match(html, /Choose a family/);
});

test('new custom providers default to a new family and require an explicit existing-family join', async () => {
  const ui = createUI();
  ui.setResponse({ families: [
    { id: 'family_a', name: 'A', prefix: 'aa' },
    { id: 'family_b', name: 'B', prefix: 'bb' },
  ], offerings: [], migration: {}, defaultProviderByModel: {} });
  await ui.run('loadProviderFamilies()');
  ui.run('renderProviderFamilyControl(null)');
  assert.equal(ui.elements.get('provFamily').value, '__new__');
  assert.match(ui.elements.get('provFamily').innerHTML, /New provider family/);
  ui.elements.get('provFamily').value = 'family_b';
  ui.run('onProviderFamilyChoiceChange()');
  assert.equal(ui.elements.get('provFamilyJoinConfirmWrap').hidden, false);
  assert.equal(ui.elements.get('provFamilyJoinConfirm').checked, false);
  assert.equal(ui.run('providerFamilyFormValue()'), 'family_b');
});

test('opening a fresh custom provider resets a previously selected family join', async () => {
  const ui = createUI();
  ui.setResponse({ families: [
    { id: 'family_a', name: 'A', prefix: 'aa' },
    { id: 'family_b', name: 'B', prefix: 'bb' },
  ], offerings: [], migration: {}, defaultProviderByModel: {} });
  await ui.run('loadProviderFamilies()');
  ui.run('_provFamilyChoice = "family_b"; renderProviderFamilyControl(null)');
  assert.equal(ui.elements.get('provFamily').value, '__new__');
  assert.equal(ui.elements.get('provFamilyJoinConfirmWrap').hidden, true);
});

test('editing keeps the saved family read-only with its reserved prefix', async () => {
  const ui = createUI();
  ui.setResponse({ families: [{ id: 'family_a', name: 'A', prefix: 'aa' }], offerings: [], migration: {}, defaultProviderByModel: {} });
  await ui.run('loadProviderFamilies()');
  ui.run('_provBaseData = { id: "instance-a", familyId: "family_a" }; renderProviderFamilyControl()');
  assert.equal(ui.elements.get('provFamily').value, 'family_a');
  assert.equal(ui.elements.get('provFamily').disabled, true);
  assert.equal(ui.elements.get('provFamilyPrefix').textContent, 'aa/');
});

test('migration review submits only explicit choices for unresolved defaults and combo entries', async () => {
  const ui = createUI();
  ui.setResponse({ families: [], offerings, migration: {}, defaultProviderByModel: {} });
  await ui.run('openProviderFamilyMigration()');
  ui.run('selectProviderFamilyMigrationDefault("shared/model", "family_b")');
  ui.run('selectProviderFamilyMigrationCombo("combo-a:0", "family_a")');
  await ui.run('applyProviderFamilyMigration()');
  assert.deepEqual(JSON.parse(JSON.stringify(ui.calls.find(call => call.path === '/provider-families/migration/apply'))), {
    method: 'POST', path: '/provider-families/migration/apply',
    body: { rawModelDefaults: { 'shared/model': 'family_b' }, comboEntryFamilies: { 'combo-a:0': 'family_a' } },
  });
});

test('free-route migration requires an explicit disabled decision or an ordered family-pinned list', async () => {
  const ui = createUI();
  const candidateA = { familyId: 'family_a', familyName: 'Family A', qualifiedId: 'fa/free-a', modelId: 'free-a', eligibleCount: 1, instanceCount: 1, accessSummary: 'free', costSummary: 'free' };
  const candidateB = { familyId: 'family_b', familyName: 'Family B', qualifiedId: 'fb/free-b', modelId: 'free-b', eligibleCount: 1, instanceCount: 1, accessSummary: 'free', costSummary: 'free' };
  ui.setResponse({ families: [], offerings, migration: {}, defaultProviderByModel: {} });
  ui.setMigration({ ...migrationPreview(), freeRouteNeedsReview: true, freeRouteCandidates: [candidateA, candidateB] });
  await ui.run('openProviderFamilyMigration()');
  ui.run('selectProviderFamilyMigrationDefault("shared/model", "family_a"); selectProviderFamilyMigrationCombo("combo-a:0", "family_a")');
  assert.equal(ui.elements.get('providerFamilyMigrationApply').disabled, true);
  ui.run('toggleProviderFamilyFreeRouteEntry(1, true); toggleProviderFamilyFreeRouteEntry(0, true); moveProviderFamilyFreeRouteEntry(0, -1)');
  assert.equal(ui.elements.get('providerFamilyMigrationApply').disabled, false);
  await ui.run('applyProviderFamilyMigration()');
  const posted = ui.calls.find(call => call.path === '/provider-families/migration/apply').body;
  assert.deepEqual(JSON.parse(JSON.stringify(posted.freeRouteEntries)), [
    { model: 'free-a', providerFamilyId: 'family_a' },
    { model: 'free-b', providerFamilyId: 'family_b' },
  ]);
  assert.equal(posted.disableFreeRoute, false);
});
