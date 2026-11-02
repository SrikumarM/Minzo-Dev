// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { groupRepos } from './wizard.js';

test('repositories fold into folders by namespace, loose ones first, sorted without regard to case', () => {
  const tree = groupRepos([{ path: 'SL-IBE/x' }, { path: 'od-ibe/b' }, { path: 'solo' }, { path: 'OD-IBE/a' }, { path: 'g/sub/deep' }]);
  assert.deepEqual(
    tree.map((t) => [t.group, t.items.map((i) => i.name)]),
    [['', ['solo']], ['g/sub', ['deep']], ['od-ibe', ['b']], ['OD-IBE', ['a']], ['SL-IBE', ['x']]],
  );
  assert.equal(tree[3].items[0].path, 'OD-IBE/a');
  assert.deepEqual(groupRepos([]), []);
});
