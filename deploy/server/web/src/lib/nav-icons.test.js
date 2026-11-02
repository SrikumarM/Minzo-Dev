// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// The nav model names one icon per sidebar item, and the rail and the expanded list both draw it from
// there. Every item must name one, and Glyph must define it.
test('every sidebar item names an icon that Glyph defines', () => {
  const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
  const nav = read('./nav.js');
  const glyphs = read('../ui/Glyph.jsx');
  const defined = (name) => new RegExp(String.raw`^\s+(?:${name}|'${name}'):`, 'm').test(glyphs);
  const items = [...nav.matchAll(/\{ (?:screen|label): '([^']+)'[^}\n]*\}/g)].map((m) => m[0]);
  assert.ok(items.length >= 19, `found ${items.length} items`);
  for (const line of items) {
    const icon = /icon: '([^']+)'/.exec(line)?.[1];
    assert.ok(icon, `no icon in ${line}`);
    assert.ok(defined(icon), `Glyph does not define ${icon}`);
  }
  assert.ok(defined('signout'));
});
