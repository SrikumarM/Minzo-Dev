// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { list } from './deployments.js';

test('list joins names or shows a dash', () => {
  assert.equal(list(['drop', 'docs']), 'drop, docs');
  assert.equal(list([]), '-');
  assert.equal(list(undefined), '-');
});
