const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync(new URL('../internal/admin/ui/js/04_accounts.js', `file://${__dirname}/`), 'utf8');

function harness(confirmResult = true) {
  const calls = [];
  const toasts = [];
  const button = { disabled: false, innerHTML: 'Delete all accounts' };
  const context = {
    showConfirm: async message => { calls.push(['confirm', message]); return confirmResult; },
    api: async (...args) => { calls.push(['api', ...args]); return { success: true }; },
    toast: (...args) => { toasts.push(args); },
    loadAccounts: async () => { calls.push(['loadAccounts']); },
    loadStats: async () => { calls.push(['loadStats']); },
    loadGlobal: async value => { calls.push(['loadGlobal', value]); },
    t: value => value,
    console,
  };
  vm.createContext(context);
  vm.runInContext(source, context);
  context.loadAccounts = async () => { calls.push(['loadAccounts']); };
  context.loadStats = async () => { calls.push(['loadStats']); };
  context.loadGlobal = async value => { calls.push(['loadGlobal', value]); };
  return { context, calls, toasts, button };
}

test('deleteAllAccounts refuses native credential deletion without a request or host UI action', async () => {
  const { context, calls, toasts, button } = harness(true);
  await Promise.all([context.deleteAllAccounts(button), context.deleteAllAccounts(button)]);
  assert.equal(calls.filter(call => call[0] === 'api').length, 0);
  assert.equal(calls.filter(call => call[0] === 'confirm').length, 0);
  assert.equal(button.disabled, false);
  assert.equal(button.innerHTML, 'Delete all accounts');
  assert.equal(toasts.length, 2);
  assert.equal(toasts[0][1], 'info');
  const security = fs.readFileSync(new URL('../internal/admin/ui/html/pages/security.html', `file://${__dirname}/`), 'utf8');
  assert.doesNotMatch(security, /onclick="deleteAllAccounts\(/);
});
