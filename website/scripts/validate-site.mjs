#!/usr/bin/env node
// Dependency-free validation for the static site before GitHub Pages deployment.
// Checks required files, internal links and anchors, base-path usage, and JSON data.

import { readFileSync, existsSync, statSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const SITE = path.resolve(SCRIPT_DIR, '..');
const BASE = '/RouteNest/';
const errors = [];

function walk(dir) {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === '.git') continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walk(full));
    else out.push(full);
  }
  return out;
}

function rel(file) { return path.relative(SITE, file).split(path.sep).join('/'); }

const required = [
  'index.html', 'features/index.html', 'docs/index.html', 'developers/index.html',
  'updates/index.html', 'download/index.html', '404.html', 'robots.txt', 'sitemap.xml',
  'assets/css/base.css', 'assets/css/pages.css', 'assets/css/docs.css',
  'assets/js/theme-init.js', 'assets/js/site.js', 'assets/js/developers.js',
  'assets/images/logo.svg', 'assets/data/releases.json', 'assets/data/updates.json',
  'assets/data/providers.json'
];
for (const file of required) {
  if (!existsSync(path.join(SITE, file))) errors.push(`missing required file: ${file}`);
}

const htmlFiles = walk(SITE).filter((f) => f.endsWith('.html'));
const pageInfo = new Map();
for (const file of htmlFiles) {
  const page = rel(file);
  const src = readFileSync(file, 'utf8');
  const ids = new Set();
  for (const m of src.matchAll(/\bid\s*=\s*"([^"]+)"/g)) ids.add(m[1]);
  pageInfo.set(page, ids);

  if (!/<html[\s>]/i.test(src)) errors.push(`${page}: missing <html> root`);
  if (!/<title>[^<]+<\/title>/i.test(src)) errors.push(`${page}: missing <title>`);
  if (!/name="viewport"/i.test(src)) errors.push(`${page}: missing viewport meta`);
  if (!/charset="utf-8"/i.test(src)) errors.push(`${page}: missing charset meta`);
  if (page !== '404.html') {
    if (!/name="description"/i.test(src)) errors.push(`${page}: missing meta description`);
    if (!/rel="canonical"/i.test(src)) errors.push(`${page}: missing canonical link`);
  }
  if (!/assets\/css\/base\.css/.test(src)) errors.push(`${page}: missing base.css`);

  for (const m of src.matchAll(/(?:href|src)\s*=\s*"([^"]*)"/g)) {
    checkRef(page, m[1]);
  }
}

function checkRef(page, raw) {
  let ref = raw.trim();
  if (!ref) return;
  if (/^(https?:|mailto:|tel:|data:|javascript:)/i.test(ref)) return;
  if (ref.startsWith('//')) return;

  let fragment = '';
  const hashAt = ref.indexOf('#');
  if (hashAt >= 0) { fragment = ref.slice(hashAt + 1); ref = ref.slice(0, hashAt); }
  if (!ref) {
    if (fragment && pageInfo.has(page) && !pageInfo.get(page).has(fragment)) {
      errors.push(`${page}: missing anchor #${fragment}`);
    }
    return;
  }

  let target;
  if (ref.startsWith(BASE)) {
    target = ref.slice(BASE.length);
  } else if (ref.startsWith('/')) {
    errors.push(`${page}: link "${raw}" must be under ${BASE}`);
    return;
  } else {
    target = path.posix.normalize(path.posix.join(path.posix.dirname(page), ref));
  }
  if (!target || target === '.') target = 'index.html';
  if (target.endsWith('/')) target += 'index.html';
  else if (!path.posix.extname(target)) target += '/index.html';

  const full = path.join(SITE, target);
  if (!existsSync(full) || statSync(full).isDirectory()) {
    errors.push(`${page}: broken link "${raw}" (resolved ${target})`);
    return;
  }
  if (fragment && target.endsWith('.html')) {
    const ids = pageInfo.get(target);
    if (ids && !ids.has(fragment)) errors.push(`${page}: missing anchor #${fragment} in ${target}`);
  }
}

// GitHub documentation links must point at tracked repository files. This
// catches invented paths; it does not prove that a future tag exists remotely.
const REPO_BLOB = 'https://github.com/dhananjaym182/RouteNest/blob/';
for (const file of htmlFiles) {
  const page = rel(file);
  const src = readFileSync(file, 'utf8');
  for (const m of src.matchAll(/https:\/\/github\.com\/dhananjaym182\/RouteNest\/blob\/[^\s"'<>]+/g)) {
    const url = m[0];
    if (!url.startsWith(REPO_BLOB)) continue;
    const rest = url.slice(REPO_BLOB.length).split('#')[0].split('?')[0];
    const slash = rest.indexOf('/');
    if (slash < 0) continue;
    const target = decodeURIComponent(rest.slice(slash + 1));
    if (!target) continue;
    if (!existsSync(path.join(SITE, '..', target))) {
      errors.push(`${page}: GitHub documentation path does not exist locally: ${target}`);
    }
  }
}

// JSON data must parse and use the expected shapes.
for (const name of ['assets/data/releases.json', 'assets/data/updates.json', 'assets/data/providers.json']) {
  try {
    const data = JSON.parse(readFileSync(path.join(SITE, name), 'utf8'));
    if (name.endsWith('releases.json') && !Array.isArray(data.releases)) errors.push(`${name}: missing releases[]`);
    if (name.endsWith('updates.json') && !Array.isArray(data.entries)) errors.push(`${name}: missing entries[]`);
    if (name.endsWith('providers.json')) {
      if (!Array.isArray(data.providers)) errors.push(`${name}: missing providers[]`);
      if (!data.stats || typeof data.stats.definitions !== 'number') errors.push(`${name}: missing stats.definitions`);
      if (Array.isArray(data.providers)) {
        if (data.stats && data.stats.definitions !== data.providers.length) errors.push(`${name}: stats.definitions does not match providers[]`);
        for (const provider of data.providers) {
          if (!provider || typeof provider.id !== 'string' || typeof provider.name !== 'string' || typeof provider.baseURL !== 'string') {
            errors.push(`${name}: provider entry missing id, name or baseURL`);
            break;
          }
        }
      }
    }
  } catch (error) {
    errors.push(`${name}: invalid JSON (${error.message})`);
  }
}

// Sitemap URLs must resolve to real pages at the Base URL.
try {
  const sitemap = readFileSync(path.join(SITE, 'sitemap.xml'), 'utf8');
  for (const m of sitemap.matchAll(/<loc>([^<]+)<\/loc>/g)) {
    const url = m[1].trim();
    const marker = url.indexOf(BASE);
    if (marker < 0) { errors.push(`sitemap: URL not under ${BASE}: ${url}`); continue; }
    let target = url.slice(marker + BASE.length).split('#')[0].split('?')[0];
    if (!target || target.endsWith('/')) target += 'index.html';
    else if (!path.posix.extname(target)) target += '/index.html';
    if (!existsSync(path.join(SITE, target))) errors.push(`sitemap: missing page ${target}`);
  }
} catch (error) {
  errors.push(`sitemap.xml: ${error.message}`);
}

const robots = readFileSync(path.join(SITE, 'robots.txt'), 'utf8');
if (!/Sitemap:\s*https:\/\/dhananjaym182\.github\.io\/RouteNest\/sitemap\.xml/.test(robots)) {
  errors.push('robots.txt: missing absolute sitemap URL');
}

if (errors.length) {
  console.error(`Site validation failed with ${errors.length} issue(s):`);
  for (const error of errors) console.error(`  - ${error}`);
  process.exit(1);
}
console.log(`Site validation passed: ${htmlFiles.length} HTML page(s), required assets, links, anchors and data OK.`);
