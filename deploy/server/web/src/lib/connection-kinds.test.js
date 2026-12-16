// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// The Connections screen once kept its own map of kind labels and notes, which drifted from the
// server's and could not name a host product at all (docs/TRADEMARKS.md, enforced by
// internal/lint/brand_test.go). The labels now reach the UI through GET /api/connection-kinds, and
// gitprovider/kinds.go is the one place they are written. This reads the labels out of that file
// rather than repeating them, so it covers every kind added later as well.
test('no kind label from kinds.go is written into the web UI', () => {
  const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
  const kinds = read('../../../internal/server/gitprovider/kinds.go');
  const body = kinds.slice(kinds.indexOf('var KindInfos'));
  // Each entry is {<kind>, "<label>", "<description>", …}: the label is its second string, or
  // the name of a constant of the same file that holds it.
  const constant = (name) => kinds.match(new RegExp(`^const ${name} = "([^"]+)"`, 'm'))?.[1];
  const labels = [...body.matchAll(/^\t\{[^,]+, (?:"([^"]+)"|(\w+))/gm)].map((m) => m[1] ?? constant(m[2]));
  assert.ok(labels.every(Boolean), 'a label is a constant this test cannot find');
  assert.ok(labels.length >= 10, `found ${labels.length} labels in kinds.go`);

  const screen = read('../screens/Connections.jsx');
  for (const label of labels) {
    for (const quoted of [`'${label}'`, `"${label}"`, `>${label}<`]) {
      assert.ok(!screen.includes(quoted), `Connections.jsx writes the kind label ${quoted}; read it from GET /api/connection-kinds instead`);
    }
  }
  for (const gone of ['KIND_LABELS', 'KIND_NOTES']) {
    assert.ok(!screen.includes(gone), `Connections.jsx holds ${gone} again`);
  }
});
