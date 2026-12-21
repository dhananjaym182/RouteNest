import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

test('request log labels distinguish selected effort, translation, budget and omission', () => {
  const js = readFileSync(new URL('../internal/admin/ui/js/14_logs.js', import.meta.url), 'utf8');
  const ctx = vm.createContext({ t: x => x, esc: x => String(x).replaceAll('<', '&lt;'), _: () => null, document: { addEventListener() {} } });
  vm.runInContext(js, ctx);
  const row = { model: 'example', requestedReasoningEffort: 'ultra', reasoningEffort: 'xhigh' };
  assert.match(ctx.logModelCell(row), /ultra.*xhigh/);
  assert.match(ctx.logModelCell({ model: 'm', requestedReasoningEffort: 'minimal' }), /minimal.*未发送/);
  assert.match(ctx.logModelCell({ model: 'm', reasoningEffort: 'enabled', thinkingBudget: 4096 }), /4096/);
  assert.doesNotMatch(ctx.logModelCell({ model: 'm', reasoningEffort: '<tag>' }), /<tag>/);
  vm.runInContext("_logSearch = 'xhigh'", ctx);
  assert.ok(ctx.logMatches(row));
  assert.equal(ctx.logMatches({ model: 'example' }), false);
});
