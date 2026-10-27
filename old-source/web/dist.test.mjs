// SPDX-License-Identifier: Apache-2.0
//
// Checks the built dist/ against the CSP in web/embed.go and the one-chunk rule (ADR 0024, TD-110):
// no inline script, <style> element or style attribute in index.html, one .js and one .css under
// dist/assets, and no data: URI in the stylesheet. npm run build runs it after vite build.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';

const html = readFileSync('dist/index.html', 'utf8');
const assets = readdirSync('dist/assets');

test('index.html has no inline script, style element or style attribute', () => {
  assert.doesNotMatch(html, /<script(?![^>]*\ssrc=)[^>]*>/, 'dist/index.html: a <script> without src');
  assert.doesNotMatch(html, /<style[\s>]/, 'dist/index.html: a <style> element');
  assert.doesNotMatch(html, /\sstyle=/, 'dist/index.html: a style= attribute');
});

test('one script and one stylesheet, with no data: URI', () => {
  const js = assets.filter((f) => f.endsWith('.js'));
  const css = assets.filter((f) => f.endsWith('.css'));
  assert.equal(js.length, 1, `dist/assets: expected one .js, got ${js.join(', ')}`);
  assert.equal(css.length, 1, `dist/assets: expected one .css, got ${css.join(', ')}`);
  for (const f of css) assert.doesNotMatch(readFileSync(`dist/assets/${f}`, 'utf8'), /url\(\s*['"]?data:/, `dist/assets/${f}: a data: URI`);
});

test('the stylesheet and the script reference no external origin, and the two fonts ship', () => {
  // The CSP allows 'self' only (web/embed.go); an @import url(http...) or an absolute URL would be blocked.
  for (const f of assets.filter((f) => f.endsWith('.js') || f.endsWith('.css'))) {
    const text = readFileSync(`dist/assets/${f}`, 'utf8');
    assert.doesNotMatch(text, /@import\s+(?:url\(\s*)?['"]?(?:https?:)?\/\//i, `dist/assets/${f}: an @import of an external stylesheet`);
    if (f.endsWith('.css')) assert.doesNotMatch(text, /url\(\s*['"]?(?:https?:)?\/\//i, `dist/assets/${f}: an external url()`);
    // shortcut: the script check looks at quoted http(s) literals only, so it allows the w3.org namespace
    // strings React and lucide embed (not fetched); upgrade to a CSP-level check if one of those starts loading.
    const origins = [...text.matchAll(/['"`](https?:\/\/[^'"`\s]+)/g)].map((m) => m[1]).filter((u) => !/^https?:\/\/(www\.w3\.org|react\.dev|reactjs\.org)\//.test(u));
    assert.deepEqual(origins, [], `dist/assets/${f}: external origins`);
  }
});

test('Archivo and JetBrains Mono ship as .woff2 files in dist/assets', () => {
  for (const face of ['archivo', 'jetbrains-mono']) assert.ok(assets.some((f) => f.startsWith(face) && f.endsWith('.woff2')), `dist/assets: no ${face}*.woff2`);
});
