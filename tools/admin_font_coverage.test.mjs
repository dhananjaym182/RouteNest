import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';

// The embedded Noto Sans SC subset must cover every CJK character rendered by
// the shipped admin console and server messages. Without a system CJK fallback
// in minimal/headless environments, missing glyphs render as tofu boxes.
const root = new URL('../', import.meta.url);
const read = path => readFileSync(new URL(path, root), 'utf8');

function collectFiles(dir, suffix, out = []) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) collectFiles(path, suffix, out);
    else if (entry.name !== '01_fonts.css' && suffix(entry.name)) out.push(path);
  }
  return out;
}

function cmapFormat4(font) {
  const view = new DataView(font.buffer, font.byteOffset, font.byteLength);
  const numTables = view.getUint16(4, false);
  let cmapOffset = -1;
  for (let i = 0; i < numTables; i++) {
    const record = 12 + i * 16;
    const tag = String.fromCharCode(font[record], font[record + 1], font[record + 2], font[record + 3]);
    if (tag === 'cmap') { cmapOffset = view.getUint32(record + 8, false); break; }
  }
  assert.ok(cmapOffset >= 0, 'embedded font has no cmap table');
  const numSubtables = view.getUint16(cmapOffset + 2, false);
  let subtable = -1;
  for (let i = 0; i < numSubtables; i++) {
    const record = cmapOffset + 4 + i * 8;
    const relative = cmapOffset + view.getUint32(record + 4, false);
    if (view.getUint16(relative, false) === 4) { subtable = relative; break; }
  }
  assert.ok(subtable >= 0, 'embedded font has no format 4 cmap');
  const segCount = view.getUint16(subtable + 6, false) / 2;
  const endCodes = subtable + 14;
  const startCodes = endCodes + segCount * 2 + 2;
  const idDeltas = startCodes + segCount * 2;
  const idRangeOffsets = idDeltas + segCount * 2;
  const hasGlyph = cp => {
    for (let i = 0; i < segCount; i++) {
      const end = view.getUint16(endCodes + i * 2, false);
      if (cp > end) continue;
      const start = view.getUint16(startCodes + i * 2, false);
      if (cp < start) return false;
      const delta = view.getInt16(idDeltas + i * 2, false);
      const rangeOffset = view.getUint16(idRangeOffsets + i * 2, false);
      if (rangeOffset === 0) return ((cp + delta) & 0xffff) !== 0;
      const glyphAddress = idRangeOffsets + i * 2 + rangeOffset + (cp - start) * 2;
      if (glyphAddress + 1 >= font.length) return false;
      const glyph = view.getUint16(glyphAddress, false);
      return glyph !== 0 && ((glyph + delta) & 0xffff) !== 0;
    }
    return false;
  };
  return hasGlyph;
}

test('embedded Noto Sans SC subset covers every CJK character used by admin UI and server messages', () => {
  const css = read('internal/admin/ui/css/01_fonts.css');
  const match = css.match(/font-family:"Noto Sans SC"[\s\S]*?src:url\(data:font\/ttf;base64,([^)]+)\)/);
  assert.ok(match, 'embedded Noto Sans SC font-face is missing');
  const hasGlyph = cmapFormat4(Buffer.from(match[1], 'base64'));
  const cjk = /[\u3000-\u303f\u4e00-\u9fff\uff00-\uffef]/;
  const files = [
    ...collectFiles(new URL('../internal/admin/ui/js/', import.meta.url).pathname, name => name.endsWith('.js')),
    ...collectFiles(new URL('../internal/admin/ui/html/', import.meta.url).pathname, name => name.endsWith('.html')),
    ...collectFiles(new URL('../internal/admin/ui/css/', import.meta.url).pathname, name => name.endsWith('.css')),
    ...collectFiles(new URL('../internal/', import.meta.url).pathname, name => name.endsWith('.go')),
  ];
  const missing = new Set();
  for (const file of files) {
    for (const char of readFileSync(file, 'utf8')) {
      if (cjk.test(char) && !hasGlyph(char.codePointAt(0))) missing.add(char);
    }
  }
  assert.deepEqual([...missing].sort(), [], 'CJK characters missing from embedded font subset: ' + [...missing].join(''));
});

test('shipped admin markup does not rely on dingbat glyphs missing from embedded fonts', () => {
  // The embedded Inter/Noto subsets do not carry check/cross/geometric-shape
  // dingbats. Statuses and carets use inline SVG or CSS shapes instead so they
  // never turn into tofu boxes on minimal Linux/headless installs.
  const root = new URL('../', import.meta.url);
  const files = [
    ...collectFiles(new URL('../internal/admin/ui/html/', import.meta.url).pathname, name => name.endsWith('.html')),
    ...collectFiles(new URL('../internal/admin/ui/js/', import.meta.url).pathname, name => name.endsWith('.js')),
  ];
  const offenders = [];
  for (const file of files) {
    let source = readFileSync(file, 'utf8');
    if (file.endsWith('.js')) {
      source = source.replace(/\/\*[\s\S]*?\*\//g, '').replace(/(^|[^:])\/\/.*$/gm, '$1');
    }
    const match = source.match(/[✓✕✗▸▾]/);
    if (match) offenders.push(file + ' contains ' + match[0]);
  }
  assert.deepEqual(offenders, [], 'replace missing symbol glyphs with SVG or CSS shapes: ' + offenders.join(', '));
});
