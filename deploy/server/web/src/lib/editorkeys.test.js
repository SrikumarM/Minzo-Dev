// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { KEY_GROUPS, formatKeys, isMac } from './editorkeys.js';

test('formatKeys writes Ctrl and Alt, or Cmd and Option on a Mac, and spells out chords', () => {
  assert.equal(formatKeys('Mod+Shift+Alt+Arrows', false), 'Ctrl+Shift+Alt+Arrows');
  assert.equal(formatKeys('Mod+Shift+Alt+Arrows', true), 'Cmd+Shift+Option+Arrows');
  assert.equal(formatKeys('Mod+K Mod+0', false), 'Ctrl+K, then Ctrl+0');
  assert.equal(formatKeys('Ctrl+Alt+[', true), 'Ctrl+Option+[');
});

test('isMac reads the platform', () => {
  assert.equal(isMac({ platform: 'MacIntel' }), true);
  assert.equal(isMac({ platform: 'Win32' }), false);
  assert.equal(isMac(null), false);
});

test('the key table has the seven groups and no binding twice within a group', () => {
  assert.deepEqual(KEY_GROUPS.map((g) => g.name), ['Selection', 'Multi-cursor', 'Lines', 'Folding', 'Search', 'Completion', 'File']);
  for (const g of KEY_GROUPS) {
    const seen = new Set();
    for (const row of g.rows) {
      assert.ok(row.what && row.keys.length);
      for (const k of row.keys) {
        assert.ok(!seen.has(k), `${k} is listed twice in ${g.name}`);
        seen.add(k);
      }
    }
  }
});
