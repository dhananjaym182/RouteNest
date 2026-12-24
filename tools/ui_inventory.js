// Browser inventory of the admin console: every tab and subtab, the visible
// controls with their inline handlers, the element IDs, the /admin/api calls each
// view makes, and any console or page errors.
//
// Usage:
//   PLAYWRIGHT_CORE=/path/to/playwright-core node tools/ui_inventory.js <baseUrl> <out.json>
// Set CHROME_PATH to a Chromium binary if the bundled one is not installed.
//
// Multi-viewport / theme audit (optional):
//   VIEWPORTS=1440,1280,1024,768,390,360 THEMES=light,dark \
//     PLAYWRIGHT_CORE=/path/to/playwright-core node tools/ui_inventory.js <baseUrl> <out.json>
// With VIEWPORTS set, the script also records per-viewport layout checks:
// document horizontal overflow, elements overflowing the viewport, clipped
// primary text, and dialogs outside the viewport. Without it, the original
// single 1400x900 inventory runs unchanged.
//
// Authenticated harness (required for protected admin routes):
//   ADMIN_TEST_BOOTSTRAP_SECRET=... ADMIN_TEST_PASSWORD=... \
//     node tools/ui_inventory.js <baseUrl> <out.json>
// Bootstraps/logs in against a disposable fresh instance, reuses the storage
// state for every page, and records the role and viewport/theme matrix. Never
// point this at a production server.
const fs = require('fs');
const pw = require(process.env.PLAYWRIGHT_CORE || 'playwright-core');

const [base, out] = process.argv.slice(2);
if (!base || !out) {
  console.error('usage: ui_inventory.js <baseUrl> <out.json>');
  process.exit(2);
}

const viewports = (process.env.VIEWPORTS || '').split(',').map(Number).filter(Number.isFinite);
const themes = (process.env.THEMES || 'light,dark').split(',').map(s => s.trim()).filter(Boolean);
const multiViewport = viewports.length > 0;
const bootstrapSecret = process.env.ADMIN_TEST_BOOTSTRAP_SECRET || '';
const testPassword = process.env.ADMIN_TEST_PASSWORD || '';

async function authenticate(browser, baseUrl) {
  if (!bootstrapSecret || !testPassword) return null;
  const setup = await browser.newContext();
  try {
    const origin = new URL(baseUrl).origin;
    const bootstrap = await setup.request.post(new URL('/admin/api/auth/bootstrap', baseUrl).href, {
      headers: { Origin: origin }, data: { secret: bootstrapSecret, password: testPassword },
    });
    if (bootstrap.status() !== 200 && bootstrap.status() !== 409) {
      throw new Error('Temporary administrator bootstrap failed: ' + bootstrap.status());
    }
    if (bootstrap.status() === 409) {
      const login = await setup.request.post(new URL('/admin/api/login', baseUrl).href, {
        headers: { Origin: origin }, data: { username: 'admin', password: testPassword },
      });
      if (login.status() !== 200) throw new Error('Temporary administrator login failed: ' + login.status());
    }
    return await setup.storageState();
  } finally {
    await setup.close();
  }
}

async function setTheme(page, theme) {
  await page.evaluate(t => {
    document.documentElement.setAttribute('data-theme', t);
    try { localStorage.setItem('cline_admin_theme', t); } catch (e) {}
  }, theme);
}

// Layout checks for the currently rendered view. Returns a list of problems.
async function layoutChecks(page) {
  return page.evaluate(() => {
    const issues = [];
    const doc = document.documentElement;
    const vw = window.innerWidth;
    if (doc.scrollWidth > doc.clientWidth + 1) {
      issues.push({ kind: 'doc-overflow', detail: doc.scrollWidth + '>' + doc.clientWidth });
    }
    for (const el of document.querySelectorAll('body *')) {
      if (!el.getClientRects().length) continue;
      const cs = getComputedStyle(el);
      if (cs.position === 'fixed') continue;
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      if (r.right > vw + 2 && cs.overflowX !== 'auto' && cs.overflowX !== 'scroll') {
        let p = el.parentElement, inScroll = false;
        while (p) {
          const pcs = getComputedStyle(p);
          if (pcs.overflowX === 'auto' || pcs.overflowX === 'scroll') { inScroll = true; break; }
          p = p.parentElement;
        }
        if (!inScroll) {
          issues.push({ kind: 'elem-overflow', tag: el.tagName, cls: (el.className || '').toString().slice(0, 60), right: Math.round(r.right), vw });
        }
      }
    }
    for (const el of document.querySelectorAll('h1,h2,h3,.page-title,.section-title,.btn,label,.nav-label,.stat-value')) {
      if (!el.getClientRects().length) continue;
      const cs = getComputedStyle(el);
      if (cs.overflow === 'hidden' && el.scrollWidth > el.clientWidth + 2 && el.innerText.trim()) {
        issues.push({ kind: 'clipped', tag: el.tagName, cls: (el.className || '').toString().slice(0, 40), text: el.innerText.trim().slice(0, 40) });
      }
    }
    for (const d of document.querySelectorAll('.modal.open, .drawer.open, dialog[open]')) {
      const r = d.getBoundingClientRect();
      if (r.width > 0 && (r.left < -2 || r.right > vw + 2)) {
        issues.push({ kind: 'dialog-outside', cls: d.className.toString().slice(0, 40), left: Math.round(r.left), right: Math.round(r.right), vw });
      }
    }
    return issues;
  });
}

async function main() {
  const browser = await pw.chromium.launch({
    executablePath: process.env.CHROME_PATH || undefined,
    args: ['--no-sandbox'],
  });
  const storageState = await authenticate(browser, base);
  const context = await browser.newContext({ viewport: { width: 1400, height: 900 }, storageState: storageState || undefined });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push('pageerror: ' + e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push('console: ' + m.text()); });
  page.on('response', r => { if (r.status() >= 400) errors.push('http ' + r.status() + ': ' + r.url()); });

  let apiCalls = new Set();
  page.on('request', r => {
    const u = new URL(r.url());
    if (u.pathname.startsWith('/admin/api')) apiCalls.add(r.method() + ' ' + u.pathname);
  });

  await page.goto(base + '/admin/', { waitUntil: 'networkidle' });
  const tabs = await page.$$eval('.nav-item[data-tab]', els => els.map(e => e.getAttribute('data-tab')));

  const result = { tabs: {}, errors: null, harness: { authenticated: !!storageState, viewports: multiViewport ? viewports : [1400], themes: multiViewport ? themes : ['light'] } };
  if (multiViewport) result.layout = { checks: 0, failures: [] };

  for (const tab of tabs) {
    apiCalls = new Set();
    await page.goto(base + '/admin/#' + tab, { waitUntil: 'networkidle' });
    await page.waitForTimeout(400);
    const subs = await page.evaluate(t => {
      const panel = document.getElementById('tab-' + t);
      return panel ? [...panel.querySelectorAll('.subtab[data-sub]')].map(e => e.getAttribute('data-sub')) : [];
    }, tab);
    const views = [{ sub: null }].concat([...new Set(subs)].map(s => ({ sub: s })));
    const tabResult = { subviews: {} };
    for (const v of views) {
      if (v.sub) {
        await page.evaluate(([tab, sub]) => {
          const panel = document.getElementById('tab-' + tab);
          const el = panel && panel.querySelector(`.subtab[data-sub="${sub}"]`);
          if (el) el.click();
        }, [tab, v.sub]);
        await page.waitForTimeout(250);
      }
      const snap = await page.evaluate(() => {
        const visible = el => {
          const r = el.getBoundingClientRect();
          return r.width > 0 && r.height > 0 && getComputedStyle(el).visibility !== 'hidden';
        };
        const controls = [];
        for (const el of document.querySelectorAll('[onclick]')) {
          if (!visible(el)) continue;
          const label = (el.innerText || el.getAttribute('title') || el.getAttribute('aria-label') || '').trim().slice(0, 60);
          controls.push({ tag: el.tagName.toLowerCase(), id: el.id || '', onclick: el.getAttribute('onclick'), label });
        }
        const ids = [...document.querySelectorAll('[id]')].filter(visible).map(e => e.id).sort();
        return { controls, ids };
      });
      tabResult.subviews[v.sub || 'default'] = {
        controls: snap.controls.map(c => JSON.stringify(c)).sort(),
        ids: snap.ids,
      };
    }
    tabResult.apiCalls = [...apiCalls].sort();
    result.tabs[tab] = tabResult;

    if (multiViewport) {
      for (const theme of themes) {
        for (const width of viewports) {
          await page.setViewportSize({ width, height: 900 });
          await setTheme(page, theme);
          await page.goto(base + '/admin/#' + tab, { waitUntil: 'networkidle' });
          await page.waitForTimeout(400);
          for (const v of views) {
            if (v.sub) {
              await page.evaluate(([tab, sub]) => {
                const panel = document.getElementById('tab-' + tab);
                const el = panel && panel.querySelector(`.subtab[data-sub="${sub}"]`);
                if (el) el.click();
              }, [tab, v.sub]);
              await page.waitForTimeout(250);
            }
            const issues = await layoutChecks(page);
            result.layout.checks++;
            for (const issue of issues.slice(0, 8)) {
              result.layout.failures.push({ tab, sub: v.sub || 'default', theme, width, ...issue });
            }
          }
        }
      }
    }
  }
  result.errors = errors;
  await browser.close();
  fs.writeFileSync(out, JSON.stringify(result, null, 2));
  const layoutNote = multiViewport ? ` layoutChecks=${result.layout.checks} layoutFailures=${result.layout.failures.length}` : '';
  console.log(`tabs=${tabs.length} errors=${errors.length}${layoutNote} -> ${out}`);
}

main().catch(e => { console.error(e); process.exit(1); });
