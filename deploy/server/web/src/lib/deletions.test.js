// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { approvalOf, decidesDeletes, facts, kindLabel, kindOfPath, kindWord, needed, requestStatus } from './deletions.js';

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

test('kindOfPath names the kind of a delete call, and nothing for a part of an object', () => {
  assert.equal(kindOfPath('/api/projects/3'), 'project');
  assert.equal(kindOfPath('/api/projects/web/pipelines/7'), 'pipeline');
  assert.equal(kindOfPath('/api/templates/2'), 'templatelibrary');
  assert.equal(kindOfPath('/api/templates/2/tags/v1'), undefined);
  assert.equal(kindOfPath('/api/environments/2/resources/9'), undefined);
  assert.equal(kindOfPath('/api/runs/5'), undefined);
});

test('approvalOf: capped to the people there are, 0 for nobody else, null when none is needed', () => {
  const d = { approvals: 2, kinds: ['project'], otherApprovers: 1 };
  assert.equal(approvalOf(d, 'project'), 1);
  assert.equal(approvalOf({ ...d, otherApprovers: 0 }, 'project'), 0);
  assert.equal(approvalOf(d, 'pool'), null);
  assert.equal(approvalOf({ ...d, approvals: 0 }, 'project'), null);
});
