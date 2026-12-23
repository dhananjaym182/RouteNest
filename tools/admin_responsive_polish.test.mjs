import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const read = path => readFileSync(new URL('../' + path, import.meta.url), 'utf8');
const css = read('internal/admin/ui/css/102_console_polish.css');
const manifest = read('internal/admin/ui_manifest.go');

test('final console polish layer ships after the existing optimization layers', () => {
  assert.match(manifest, /"ui\/css\/102_console_polish\.css"/);
  assert.ok(manifest.indexOf('"ui/css/101_configuration.css"') < manifest.indexOf('"ui/css/102_console_polish.css"'));
});

test('responsive shell hides the duplicate small-screen title and keeps the compact controls', () => {
  assert.match(css, /@media \(max-width:640px\)\{[\s\S]*?\.topbar-copy\{display:none\}/);
  assert.match(css, /@media \(max-width:1240px\)\{[\s\S]*?\.top-tools \.lang-switch\{display:none\}/);
  assert.match(css, /@media \(max-width:980px\)\{[\s\S]*?\.top-tools \.theme-switch\{display:none\}/);
  assert.match(css, /@media \(max-width:980px\)\{[\s\S]*?\.gateway-url #gatewayStatusLabel\{display:none\}/);
  assert.match(css, /\.nav-edge-toggle\{[\s\S]*?top:50%/);
  // The off-canvas drawer must keep its footer (theme/language/sign-out) inside
  // the viewport and scroll only the navigation list.
  assert.match(css, /@media \(max-width:900px\)\{[\s\S]*?\.sidebar\{width:min\(304px,86vw\);height:100vh;height:100dvh\}/);
  assert.match(css, /@media \(max-width:900px\)\{[\s\S]*?\.sidebar-nav\{flex:1 1 auto;min-height:0;overflow-y:auto/);
});

test('inventory tables switch to card projections before their columns become cramped', () => {
  assert.match(css, /@container provider-inventory \(max-width:1000px\)\{[\s\S]*?#globalInstances \.provider-table-wrap\{display:none\}/);
  assert.match(css, /@container provider-inventory \(max-width:1000px\)\{[\s\S]*?grid-template-columns:repeat\(auto-fit,minmax\(min\(100%,320px\),1fr\)\)/);
  assert.match(css, /@container credential-inventory \(max-width:1040px\)\{[\s\S]*?#configurationCredentials \.credential-table-wrap\{display:none\}/);
  assert.match(css, /@container model-offerings \(max-width:1000px\)\{[\s\S]*?\.config-offering-cards\{[\s\S]*?display:grid/);
  assert.match(css, /@container combos-list \(max-width:820px\)\{[\s\S]*?#combosList \.combos-table\{display:block;width:100%;min-width:0/);
});

test('model offering cards use structured metadata and stack without overlapping badges', () => {
  const js = read('internal/admin/ui/js/24_configuration.js');
  const card = js.slice(js.indexOf('function configurationOfferingCardHTML(row)'), js.indexOf('function refreshModelsPage()'));
  assert.match(card, /class="pc-head"/);
  assert.match(card, /class="pc-badges"/);
  assert.match(card, /class="pc-meta-grid"/);
  assert.ok(card.indexOf('class="pc-meta-grid"') < card.indexOf('class="pc-actions"'));
  assert.match(css, /\.configuration-page \.config-offering-card \.pc-head\{display:flex;flex-wrap:wrap/);
  assert.match(css, /\.configuration-page \.config-offering-card \.pc-meta-grid\{display:grid;grid-template-columns:repeat\(2,minmax\(0,1fr\)\)/);
});

test('routing combos become self-describing cards on narrow screens', () => {
  const js = read('internal/admin/ui/js/12_combos.js');
  assert.match(js, /comboLabels = \[t\('组合 ID'\), t\('名称'\), t\('分类'\), t\('条目'\), t\('状态'\), t\('操作'\)\]/);
  assert.match(js, /setAttribute\('data-label', comboLabels\[index\]\)/);
  assert.match(css, /content:attr\(data-label\)/);
});

test('model, provider and credential pages share the same page-kicker structure', () => {
  for (const path of ['internal/admin/ui/html/pages/providers.html', 'internal/admin/ui/html/pages/accounts.html']) {
    assert.match(read(path), /<div class="page-kicker">连接管理<\/div>/);
  }
  assert.match(read('internal/admin/ui/html/pages/models.html'), /<div class="page-kicker">模型管理<\/div>/);
  assert.match(css, /\.configuration-page \.page-kicker\{[\s\S]*?display:block/);
});

test('provider compact card actions wrap inside the card instead of overflowing', () => {
  assert.match(css, /#globalInstances \.provider-compact-item \.pc-actions \.mgmt-actions\{flex-wrap:wrap/);
  assert.match(css, /#globalInstances \.provider-compact-item \.pc-actions \.btn\{min-height:32px;padding:4px 8px/);
});
