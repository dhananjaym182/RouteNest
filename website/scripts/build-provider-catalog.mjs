#!/usr/bin/env node
// Generates assets/data/providers.json from the compile-time provider registry.
// The website never calls a provider API. Re-run after editing provider presets:
//   node website/scripts/build-provider-catalog.mjs

import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const SITE = path.resolve(SCRIPT_DIR, '..');
const REPO = path.resolve(SITE, '..');
const REGISTRY = path.join(REPO, 'internal/providerreg');
const OUT = path.join(SITE, 'assets/data/providers.json');

const imported = JSON.parse(readFileSync(path.join(REGISTRY, 'imported.json'), 'utf8'));
const manualDir = path.join(REGISTRY, 'manual');
const manual = readdirSync(manualDir)
  .filter((name) => name.endsWith('.json'))
  .map((name) => JSON.parse(readFileSync(path.join(manualDir, name), 'utf8')));

const protocolLabels = {
  'openai-chat': 'OpenAI Chat Completions',
  'openai-responses': 'OpenAI Responses',
  qoder: 'Qoder protocol',
  cline: 'Cline adapter',
  'opencode-zen': 'OpenCode Zen'
};

function flowsFor(preset) {
  if (Array.isArray(preset.authFlows) && preset.authFlows.length) return preset.authFlows.slice();
  return preset.authFlow ? [preset.authFlow] : [];
}

function authFor(preset, runtime) {
  if (preset.id === 'cline') return { label: 'Cline account or refresh token', kind: 'runtime' };
  if (preset.id === 'opencode') return { label: 'Public or session identity', kind: 'runtime' };
  if (flowsFor(preset).length) return { label: 'Browser or device login', kind: 'login' };
  if (preset.kind === 'local') return { label: 'Local runtime; key depends on setup', kind: 'local' };
  return { label: 'API key or custom credential', kind: 'api' };
}

function normalize(entry, provenance) {
  const preset = entry;
  const runtime = preset.runtimeBuiltin === true;
  const auth = authFor(preset, runtime);
  const modelIds = Array.isArray(preset.modelIds) ? preset.modelIds.slice() : [];
  const capabilities = preset.capabilities && typeof preset.capabilities === 'object'
    ? Object.fromEntries(Object.entries(preset.capabilities).sort(([a], [b]) => a.localeCompare(b)))
    : {};
  const modelSource = preset.modelsFetcher ? 'endpoint' : (modelIds.length ? 'seed' : 'none');
  return {
    id: preset.id,
    name: preset.name,
    baseURL: preset.baseURL,
    protocol: preset.protocol || 'openai-chat',
    protocolLabel: protocolLabels[preset.protocol || 'openai-chat'] || (preset.protocol || 'OpenAI Chat Completions'),
    kind: preset.kind || '',
    freeTier: preset.freeTier === true,
    featured: preset.featured === true,
    runtime,
    registryOrigin: provenance,
    auth: auth.label,
    authKind: auth.kind,
    loginFlow: auth.kind === 'login',
    modelIds,
    modelSource,
    modelCatalogueEndpoint: preset.modelsFetcher && typeof preset.modelsFetcher.url === 'string' ? preset.modelsFetcher.url : '',
    capabilities,
    capabilitiesDeclared: Object.keys(capabilities).length > 0,
    definitionPath: provenance === 'manual'
      ? 'internal/providerreg/manual/' + preset.id + '.json'
      : 'internal/providerreg/imported.json'
  };
}

const providers = [
  ...Object.values(imported).map((preset) => normalize(preset, 'imported')),
  ...manual.map((preset) => normalize(preset, 'manual'))
].sort((a, b) => (Number(b.featured) - Number(a.featured)) || a.name.localeCompare(b.name, 'en', { sensitivity: 'base' }));

const selectable = providers.filter((p) => !p.runtime);
const stats = {
  definitions: providers.length,
  selectable: selectable.length,
  runtime: providers.length - selectable.length,
  freeTierHints: selectable.filter((p) => p.freeTier).length,
  loginPresets: selectable.filter((p) => p.loginFlow).length,
  localPresets: selectable.filter((p) => p.kind === 'local').length,
  catalogueEndpoints: selectable.filter((p) => p.modelSource === 'endpoint').length,
  bundledSeedPresets: selectable.filter((p) => p.modelSource === 'seed').length
};

const data = {
  source: 'internal/providerreg',
  generatedBy: 'website/scripts/build-provider-catalog.mjs',
  note: 'Generated from compile-time provider presets. This is not a live availability, pricing, entitlement or integration-certification list.',
  stats,
  providers
};

writeFileSync(OUT, JSON.stringify(data, null, 2) + '\n');
console.log(`Wrote ${providers.length} provider definitions to ${path.relative(REPO, OUT)}`);
console.log(JSON.stringify(stats));
