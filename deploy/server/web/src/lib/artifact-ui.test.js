// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { artifactDownloadPath, stageLog } from './run.js';
import { backTarget } from './router.js';

test('artifactDownloadPath names the run and escapes the artifact name', () => {
  assert.equal(artifactDownloadPath(7, 'drop'), '/api/runs/7/artifacts/drop/download');
  assert.equal(artifactDownloadPath(7, 'a b/c'), '/api/runs/7/artifacts/a%20b%2Fc/download');
});

const job = (id, steps = []) => ({ id, name: 'j' + id, dispatches: id ? [{ id, steps }] : [] });

test('stageLog opens the first job that has a log, at its first failed step', () => {
  assert.deepEqual(stageLog({ jobs: [job(5), job(6)] }), { dispatchId: 5, seq: null });
  assert.deepEqual(stageLog({ jobs: [job(0), job(6, [{ seq: 2, result: 'Succeeded' }, { seq: 3, result: 'Failed' }])] }), { dispatchId: 6, seq: 3 });
});

test('stageLog is undefined for a stage with no job to open; an earlier attempt still opens', () => {
  assert.equal(stageLog({ jobs: [] }), undefined);
  assert.equal(stageLog({ jobs: [{ name: 'pending', dispatches: [] }] }), undefined);
  assert.deepEqual(stageLog({ supersededAt: '2026-11-02T00:00:00Z', jobs: [job(5)] }), { dispatchId: 5, seq: null });
});

test('backTarget goes back in history after an in-app move and to the parent list otherwise', () => {
  assert.equal(backTarget(0, '/guide'), '/guide');
  assert.equal(backTarget(1, '/guide'), null);
  assert.equal(backTarget(3, '/guide'), null);
});
