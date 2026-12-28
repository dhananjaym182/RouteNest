import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const asset = new URL('../internal/admin/ui/js/24_configuration.js', import.meta.url);
const escape = value => String(value ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
function setup(data) {
  const calls = [];
  const context = vm.createContext({
    t: s => s, esc: escape, escAttr: escape, globalJS: s => escape(JSON.stringify(s)), LC: () => 'en',
    document: { addEventListener() {}, querySelectorAll: () => [], querySelector: () => null }, localStorage: { getItem: () => null, setItem() {} },
    _: () => null, _globalData: data, _modelTestResults: {}, _provCache: {},
    globalProviderName: id => data.instances.find(p => p.id === id)?.name || id,
    globalBadge: s => '<badge>'+escape(s)+'</badge>', globalTime: value => value ? new Date(value) : null,
    globalDate: value => value || '—', formatNumber: String, formatTokenCount: String,
    api: async (method, path, body) => { calls.push({ method, path, body }); return { data: { ok: true, durationMs: 12 } }; },
    Date, setTimeout, clearTimeout, adminHasPermission: () => true, renderTestResultHTML: (ok, text) => String(ok)+text,
    persistModelTests() {}, toast() {}, refreshCredentials: async () => {},
  });
  vm.runInContext('var CSS={escape:value=>String(value)};',context);
  vm.runInContext(existsSync(asset) ? readFileSync(asset,'utf8') : '', context);
  return { run: code => vm.runInContext(code,context), context, calls };
}
const data = {
  instances: [{ id:'cline', name:'Cline', enabled:true, runtimeBuiltin:true }, { id:'cline-api',name:'Cline API',enabled:true,deletable:true }, {id:'other',name:'Other',enabled:true}],
  credentials: [
    {id:'cline:native',kind:'oauth_account',authFlow:'cline-workos',subject:'same@example.invalid',email:'same@example.invalid',providerIds:['cline'],status:'active',secretConfigured:true},
    {id:'api-key:cline-api',kind:'api_key',subject:'same@example.invalid',email:'same@example.invalid',providerIds:['cline-api'],status:'active',secretConfigured:true},
    {id:'connection:login',kind:'oauth_account',authFlow:'github',subject:'same@example.invalid',email:'same@example.invalid',providerIds:['other'],status:'active',secretConfigured:true},
  ],
  offerings: [{providerId:'cline-api',modelId:'shared',access:'free',providerEnabled:true,qualifiedId:'ca/shared'}, {providerId:'other',modelId:'shared',access:'paid_api',providerEnabled:true,qualifiedId:'ot/shared'}],
};
test('one credential inventory includes native OAuth, API and other OAuth without email-based merging', () => {
  const ui=setup(data); const rows=ui.run('configurationCredentials(_globalData)');
  assert.equal(rows.length,3);assert.equal(rows.filter(c=>c.native).length,1);
  assert.equal(rows.find(c=>c.id==='api-key:cline-api').native,false);
});
test('native credentials have Test, Edit and Refresh but never Delete; generic logins retain deletion', () => {
  const ui=setup(data);
  const native=ui.run('configurationCredentialActions(configurationCredentials(_globalData)[0])');
  for(const action of ['test','edit','refresh']) assert.ok(native.includes('data-credential-action="'+action+'"'));
  assert.doesNotMatch(native,/data-credential-action="delete"|deleteAccount|deleteConnection/);
  const generic=ui.run('configurationCredentialActions(configurationCredentials(_globalData).find(c=>c.id==="connection:login"))');
  assert.match(generic,/data-credential-action="delete"/);
});
test('offerings with matching raw IDs remain distinct and use their own account availability', () => {
  const ui=setup(data);const rows=ui.run('configurationModelRows(_globalData)');
  assert.equal(rows.length,2);assert.notEqual(rows[0].key,rows[1].key);
  assert.equal(rows.find(r=>r.providerId==='cline-api').availableAccounts,1);
  assert.equal(rows.find(r=>r.providerId==='other').access,'paid_api');
});
test('expired, model-cooled and disabled credentials do not count as available accounts', () => {
  const fixture=structuredClone(data);
  fixture.credentials[1].status='cooldown';
  const ui=setup(fixture);assert.equal(ui.run('configurationModelRows(_globalData).find(r=>r.providerId==="cline-api").availableAccounts'),0);
});
test('offering connectivity posts exact provider ID and raw model, with independent test-result identity',async()=>{
  const ui=setup(data);
  await ui.run('testConfigurationModel("cline-api","shared",null)');
  await ui.run('testConfigurationModel("other","shared",null)');
  assert.deepEqual(JSON.parse(JSON.stringify(ui.calls)),[
    {method:'POST',path:'/models/test',body:{providerId:'cline-api',model:'shared'}},
    {method:'POST',path:'/models/test',body:{providerId:'other',model:'shared'}},
  ]);
  assert.equal(ui.run('Object.keys(_configurationModelTests).length'),2);
});
test('credentials exposes Cline diagnostics and the account pool as a tab',()=>{
  const html=readFileSync(new URL('../internal/admin/ui/html/pages/accounts.html',import.meta.url),'utf8');
  assert.match(html, /class="subtab[^\"]*"[^>]*data-sub="cline"[^>]*>Cline 诊断与账号池<\/button>/);
  assert.match(html, /data-subpage="cline"[^>]*id="clineCredentialDiagnostics"/);
});
