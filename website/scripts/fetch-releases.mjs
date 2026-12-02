#!/usr/bin/env node
// Refresh website release metadata from published GitHub Releases.
// Read-only, bounded, and non-fatal: on any failure the existing
// assets/data/releases.json fallback is kept and the build continues.

import { writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const OUT = path.join(SCRIPT_DIR, '..', 'assets', 'data', 'releases.json');
const REPO = 'dhananjaym182/RouteNest';
const API = `https://api.github.com/repos/${REPO}/releases?per_page=10`;
const LATEST = `https://api.github.com/repos/${REPO}/releases/latest`;
const MAX_BODY = 40000;
const MAX_ASSETS = 40;

async function main() {
  const headers = {
    Accept: 'application/vnd.github+json',
    'X-GitHub-Api-Version': '2022-11-28',
    'User-Agent': 'RouteNest-website-build'
  };
  if (process.env.GITHUB_TOKEN) headers.Authorization = `Bearer ${process.env.GITHUB_TOKEN}`;

  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 15000);
  let response;
  try {
    response = await fetch(API, { headers, signal: controller.signal });
  } catch (error) {
    console.warn(`[releases] request failed (${error.message}); keeping fallback data.`);
    return;
  } finally {
    clearTimeout(timer);
  }

  if (!response.ok) {
    console.warn(`[releases] GitHub API returned ${response.status}; keeping fallback data.`);
    return;
  }

  let payload;
  try {
    payload = await response.json();
  } catch {
    console.warn('[releases] response was not valid JSON; keeping fallback data.');
    return;
  }
  if (!Array.isArray(payload)) {
    console.warn('[releases] unexpected response shape; keeping fallback data.');
    return;
  }

  // The paginated list endpoint can be briefly stale after publishing a release.
  // Merge the dedicated latest endpoint so a new release appears immediately.
  try {
    const latestController = new AbortController();
    const latestTimer = setTimeout(() => latestController.abort(), 10000);
    try {
      const latestResponse = await fetch(LATEST, { headers, signal: latestController.signal });
      if (latestResponse.ok) {
        const latest = await latestResponse.json();
        if (latest && latest.draft !== true && typeof latest.tag_name === 'string' && latest.tag_name) {
          payload = [latest, ...payload.filter((r) => r && r.tag_name !== latest.tag_name)];
        }
      }
    } finally {
      clearTimeout(latestTimer);
    }
  } catch (error) {
    console.warn(`[releases] latest-release lookup failed (${error.message}); using the list response.`);
  }

  const releases = payload
    .filter((r) => r && r.draft !== true && typeof r.tag_name === 'string' && r.tag_name)
    .slice(0, 10)
    .map((r) => ({
      tag: r.tag_name,
      name: typeof r.name === 'string' && r.name.trim() ? r.name.trim() : r.tag_name,
      date: r.published_at || r.created_at || '',
      prerelease: r.prerelease === true,
      url: typeof r.html_url === 'string' ? r.html_url : `https://github.com/${REPO}/releases/tag/${r.tag_name}`,
      body: typeof r.body === 'string' ? r.body.slice(0, MAX_BODY) : '',
      assets: Array.isArray(r.assets)
        ? r.assets.map((a) => a && typeof a.name === 'string' ? a.name : '').filter(Boolean).slice(0, MAX_ASSETS)
        : []
    }));

  if (!releases.length) {
    console.log('[releases] no published releases found; keeping fallback data.');
    return;
  }

  const data = {
    source: 'github',
    generatedAt: new Date().toISOString(),
    releases
  };
  try {
    await writeFile(OUT, JSON.stringify(data, null, 2) + '\n', 'utf8');
    console.log(`[releases] wrote ${releases.length} release(s) to ${path.relative(process.cwd(), OUT)}.`);
  } catch (error) {
    console.warn(`[releases] could not write metadata (${error.message}); keeping fallback data.`);
  }
}

main().catch((error) => {
  console.warn(`[releases] unexpected error (${error.message}); keeping fallback data.`);
});
