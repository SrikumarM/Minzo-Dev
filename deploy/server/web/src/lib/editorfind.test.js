// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { SearchQuery } from '@codemirror/search';
import { EditorState } from '@codemirror/state';
import { findCount } from './editorfind.js';

const count = (doc, query, anchor = 0, head = anchor) => findCount(EditorState.create({ doc, selection: { anchor, head } }), new SearchQuery(query));

test('the count follows the query, its options and the selected match', () => {
  const doc = 'env: dev\nEnv: prod\nenvironment: x\n';
  assert.deepEqual(count(doc, { search: '' }), { text: '', none: true });
  assert.deepEqual(count(doc, { search: 'env' }), { text: '3 found', none: false });
  assert.equal(count(doc, { search: 'env' }, 9, 12).text, '2 of 3');
  assert.equal(count(doc, { search: 'env' }, 12, 9).text, '2 of 3'); // selected backwards
  assert.equal(count(doc, { search: 'env', caseSensitive: true }).text, '2 found');
  assert.equal(count(doc, { search: 'env', wholeWord: true }).text, '2 found');
  assert.equal(count(doc, { search: '^env.*:', regexp: true, caseSensitive: true }).text, '2 found');
  assert.deepEqual(count(doc, { search: 'stage' }), { text: 'No matches', none: true });
  assert.deepEqual(count(doc, { search: '(', regexp: true }), { text: 'Invalid pattern', none: true });
});

test('counting stops at 1000 matches', () => {
  assert.equal(count('a\n'.repeat(1500), { search: 'a' }).text, '1000+ found');
});
