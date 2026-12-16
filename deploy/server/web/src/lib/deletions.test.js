// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { decidesDeletes, facts, kindLabel, kindWord, needed, requestStatus } from './deletions.js';

test('facts lists what goes with the object, without the zeros and the fields that are no counts', () => {
  assert.deepEqual(facts({ name: 'web', force: true, pipelines: 1, runs: 12, environments: 0, artifactBytes: 2048, onlyHereUsers: ['x'] }), ['1 pipeline', '12 runs', '2.0 KB of artifacts']);
  assert.deepEqual(facts(undefined), []);
});

test('needed counts the approvals still missing', () => {
  assert.equal(needed({ minApprovals: 2, approvals: 1 }), '1 more approval needed');
  assert.equal(needed({ minApprovals: 3, approvals: 0 }), '3 more approvals needed');
});

test('kinds and states have words, and an unknown one shows as it is', () => {
  assert.equal(kindWord('variablegroup'), 'variable group');
  assert.equal(kindLabel('templatelibrary'), 'Template libraries');
  assert.equal(kindWord('new'), 'new');
  assert.deepEqual(requestStatus('deleted'), { label: 'Deleted', lamp: 'succeeded' });
  assert.deepEqual(requestStatus('new'), { label: 'new', lamp: 'unknown' });
});

test('decidesDeletes looks at the global role and every project role', () => {
  assert.equal(decidesDeletes({ global: {}, projects: { web: { 'deletions.approve': 'all' } } }), true);
  assert.equal(decidesDeletes({ global: { 'deletions.view': 'own' }, projects: {} }), false);
});
