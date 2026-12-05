import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

function clientSetupUI() {
  const context = vm.createContext({
    t: value => value,
    esc: value => String(value == null ? '' : value).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;'),
    escAttr: value => String(value == null ? '' : value).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;'),
    _: () => null,
    document: null,
  });
  vm.runInContext(readFileSync(new URL('../internal/admin/ui/js/15_client_setup.js', import.meta.url), 'utf8'), context);
  const run = source => vm.runInContext(source, context);
  const call = (fn, arg) => run(fn + '(' + JSON.stringify(arg) + ')');
  return { run, call };
}

const plan = {
  client: 'claude-code',
  configPath: '/home/<user>/.claude/settings.json',
  fileExists: true,
  willCreate: false,
  willModify: true,
  alreadyConfigured: false,
  willBackup: true,
  planHash: 'hash-value',
  changes: [
    { key: 'env.ANTHROPIC_BASE_URL', action: 'set', before: 'https://api.example.test', after: 'http://127.0.0.1:3457', beforePresent: true, afterPresent: true },
    { key: 'env.ANTHROPIC_AUTH_TOKEN', action: 'set', sensitive: true, beforePresent: true, afterPresent: true },
    { key: 'model', action: 'set', before: 'old-model', after: 'provider/model-a', beforePresent: true, afterPresent: true },
  ],
  warnings: ['plaintext_credential', 'managed_settings_may_override'],
  prerequisites: ['restart_client'],
};

test('browser mode explains why automatic setup is unavailable', () => {
  const ui = clientSetupUI();
  const html = ui.run('autoClientSetupBrowserNoticeHTML()');
  assert.match(html, /RouteNest Desktop/);
  assert.match(html, /普通浏览器/);
});

test('unsupported clients include a precise reason and never offer setup', () => {
  const ui = clientSetupUI();
  const html = ui.call('autoClientSetupUnsupportedHTML', [
    { id: 'codex-cli', name: 'Codex CLI', status: 'unsupported', detail: 'responses_subset_unverified' },
    { id: 'cline-roo', name: 'Cline / Roo Code', status: 'unsupported', detail: 'no_programmatic_configuration' },
  ]);
  assert.match(html, /Codex CLI/);
  assert.match(html, /Responses/);
  assert.match(html, /Cline \/ Roo Code/);
  assert.match(html, /VS Code/);
  assert.doesNotMatch(html, /autoClientSetupConfigure/);
});

test('preview shows the exact diff, masks secrets, and escapes paths', () => {
  const ui = clientSetupUI();
  ui.run('autoClientSetupState().confirmed = false');
  const html = ui.call('autoClientSetupPlanHTML', plan);
  assert.match(html, /ANTHROPIC_AUTH_TOKEN/);
  assert.match(html, /已设置/);
  assert.match(html, /将替换/);
  assert.match(html, /provider\/model-a/);
  assert.match(html, /&lt;user&gt;/);
  assert.doesNotMatch(html, /<user>/);
  assert.match(html, /id="autoClientSetupApply" disabled/);
  assert.match(html, /plaintext_credential|Claude Code/);
  assert.doesNotMatch(html, /hash-value/);
});

test('preview requires an explicit confirmation before applying', () => {
  const ui = clientSetupUI();
  ui.run('autoClientSetupState().confirmed = true');
  const html = ui.call('autoClientSetupPlanHTML', plan);
  assert.doesNotMatch(html, /id="autoClientSetupApply" disabled/);
  assert.match(html, /应用配置/);
});

test('already-configured preview does not offer a write', () => {
  const ui = clientSetupUI();
  const html = ui.call('autoClientSetupPlanHTML', { ...plan, alreadyConfigured: true, willModify: false, willBackup: false, changes: [] });
  assert.match(html, /配置未更改/);
  assert.doesNotMatch(html, /autoClientSetupApply/);
  assert.doesNotMatch(html, /autoClientSetupConfirm/);
});

test('key choices show only saved labels and masks', () => {
  const ui = clientSetupUI();
  const html = ui.run('autoClientSetupKeyOptions(' + JSON.stringify([
    { ref: 'ref-one', name: 'CI runner', masked: 'cline_1••••abcd' },
    { ref: 'ref-two', masked: 'cline_2••••wxyz' },
  ]) + ',"ref-two")');
  assert.match(html, /CI runner/);
  assert.match(html, /cline_1••••abcd/);
  assert.match(html, /旧版密钥/);
  assert.doesNotMatch(html, /cline_[A-Za-z0-9_-]{20,}/);
  assert.match(html, /value="ref-two" selected/);
});

test('known setup errors map to actionable messages', () => {
  const ui = clientSetupUI();
  assert.match(ui.call('clientSetupErrorMessage', { code: 'client_config_changed' }), /重新预览/);
  assert.match(ui.call('clientSetupErrorMessage', { code: 'client_config_verification_failed' }), /恢复/);
  assert.match(ui.call('clientSetupErrorMessage', { code: 'permission_denied' }), /不够|权限|配置失败/);
});

test('status labels never treat unknown as healthy', () => {
  const ui = clientSetupUI();
  assert.equal(ui.call('autoClientSetupStatusLabel', 'connected'), '已连接 RouteNest');
  assert.equal(ui.call('autoClientSetupStatusLabel', 'unsupported'), '不支持自动设置');
  assert.equal(ui.call('autoClientSetupStatusLabel', 'something-new'), '未知');
});
