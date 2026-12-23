// Run with: node --test tools/admin_provider_featured.test.mjs
// Featured presets (for example a sponsor) stay pinned above the normal provider
// groups in both the Connect Provider directory and the legacy preset picker.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const presets = [
  { key: 'malibu', name: 'Malibu', baseURL: 'https://api.malibu.tech/v1', kind: 'freeTier', freeTier: true, featured: true, logo: '/admin/assets/providers/malibu.png', modelsFetcher: { url: 'https://api.malibu.tech/v1/models', type: 'openai' } },
  { key: 'agentrouter', name: 'AgentRouter', baseURL: 'https://agentrouter.org/v1', kind: 'freeTier', freeTier: true },
  { key: 'github-copilot', name: 'GitHub Copilot', baseURL: 'https://api.githubcopilot.com', kind: 'freeTier', freeTier: true, loginFlow: true, authFlow: 'github' },
  { key: 'ollama-local', name: 'Local Ollama', baseURL: 'http://127.0.0.1:11434/v1', kind: 'local', freeTier: true },
];

function loadScript(path, elements, globals = {}) {
  const context = vm.createContext({
    URL, Date, setTimeout, clearTimeout,
    document: { addEventListener() {}, querySelector: () => null, querySelectorAll: () => [] },
    _: id => elements.get(id) || null,
    t: value => value,
    esc: escapeHTML,
    escAttr: escapeHTML,
    globalJS: value => JSON.stringify(value),
    globalSkeleton: () => '<div class="skeleton"></div>',
    globalEmpty: text => '<div class="system-empty">' + escapeHTML(text) + '</div>',
    _connFlows: [],
    _flowLogos: {},
    ...globals,
  });
  vm.runInContext(readFileSync(new URL('../internal/admin/ui/js/' + path, import.meta.url), 'utf8'), context, { filename: path });
  return context;
}

test('Connect Provider directory pins the featured preset above hardcoded and grouped choices', () => {
  const elements = new Map([
    ['providerSetupChoices', { innerHTML: '' }],
    ['providerSetupFilters', { innerHTML: '' }],
    ['providerSetupSearch', { value: '', disabled: false, readOnly: false }],
  ]);
  const context = loadScript('19_provider_setup.js', elements);
  context._presetList = presets;
  vm.runInContext('renderProviderSetupChoices()', context);
  const html = elements.get('providerSetupChoices').innerHTML;
  const malibu = html.indexOf('data-setup-key="malibu"');
  assert.ok(malibu >= 0, 'Malibu card is rendered');
  assert.ok(malibu < html.indexOf('data-setup-kind="cline"'), 'Malibu precedes Cline');
  assert.ok(malibu < html.indexOf('data-setup-kind="opencode"'), 'Malibu precedes OpenCode');
  assert.ok(malibu < html.indexOf('data-setup-kind="api"'), 'Malibu precedes Custom API endpoint');
  assert.ok(malibu < html.indexOf('data-setup-key="agentrouter"'), 'Malibu precedes the normal API-key group');
  assert.match(html.slice(malibu, malibu + 420), /data-setup-featured="true"/);
  assert.match(html.slice(malibu, malibu + 420), /\/admin\/assets\/providers\/malibu\.png/);
  assert.equal((html.match(/data-setup-key="malibu"/g) || []).length, 1, 'Malibu is not duplicated in its category group');
  assert.ok(html.indexOf('connect-provider-featured') < html.indexOf('setupGroup-oauth'));

  vm.runInContext("_providerSetupCategory = 'apikey'; renderProviderSetupChoices()", context);
  const apiHTML = elements.get('providerSetupChoices').innerHTML;
  assert.ok(apiHTML.indexOf('data-setup-key="malibu"') < apiHTML.indexOf('data-setup-kind="api"'), 'Malibu stays first in the API-key filter');
  assert.equal((apiHTML.match(/data-setup-key="malibu"/g) || []).length, 1);
});

test('Connect Provider search keeps the featured match pinned first', () => {
  const elements = new Map([
    ['providerSetupChoices', { innerHTML: '' }],
    ['providerSetupFilters', { innerHTML: '' }],
    ['providerSetupSearch', { value: 'malibu', disabled: false, readOnly: false }],
  ]);
  const context = loadScript('19_provider_setup.js', elements);
  context._presetList = presets;
  vm.runInContext('renderProviderSetupChoices()', context);
  const html = elements.get('providerSetupChoices').innerHTML;
  assert.equal((html.match(/data-setup-key="malibu"/g) || []).length, 1);
  assert.doesNotMatch(html, /data-setup-kind="cline"/);
});

test('legacy preset picker pins the featured preset first without duplicating its kind group', () => {
  const elements = new Map([
    ['presetSearch', { value: '' }],
    ['presetCount', { textContent: '' }],
    ['presetPickerList', { innerHTML: '' }],
  ]);
  const context = loadScript('09_providers_pickers.js', elements);
  vm.runInContext('_presetList = ' + JSON.stringify(presets), context);
  vm.runInContext('renderPresetPickerList()', context);
  const html = elements.get('presetPickerList').innerHTML;
  const malibu = html.indexOf("applyPreset('malibu')");
  assert.ok(malibu >= 0, 'Malibu row is rendered');
  assert.ok(malibu < html.indexOf("applyPreset('agentrouter')"), 'Malibu is ahead of the freeTier group');
  assert.ok(html.indexOf('preset-group-title">推荐服务') < html.indexOf('preset-group-title">免费额度'));
  assert.equal((html.match(/applyPreset\('malibu'\)/g) || []).length, 1, 'Malibu is not repeated in its kind group');

  vm.runInContext("_presetFilter = 'freeTier'; renderPresetPickerList()", context);
  const filtered = elements.get('presetPickerList').innerHTML;
  assert.ok(filtered.indexOf("applyPreset('malibu')") < filtered.indexOf("applyPreset('agentrouter')"));
  assert.equal((filtered.match(/applyPreset\('malibu'\)/g) || []).length, 1);
});
