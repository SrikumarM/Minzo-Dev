// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { list, rollbackFor, sourceRunId } from './deployments.js';

const items = [{ pipeline: 'app', pipelineId: 3, sourceRunId: 20 }];
const row = (over) => ({ pipeline: 'app', runId: 10, status: 'completed', result: 'Succeeded', redeployOfRunId: null, ...over });

test('sourceRunId is the redeploy source, else the run', () => {
  assert.equal(sourceRunId(row({})), 10);
  assert.equal(sourceRunId(row({ runId: 30, redeployOfRunId: 12 })), 12);
});

test('rollbackFor accepts an earlier successful deployment of a pipeline with a live version', () => {
  assert.equal(rollbackFor(row({}), items), items[0]);
});

test('rollbackFor refuses what is live, a redeploy of what is live, and what did not succeed', () => {
  assert.equal(rollbackFor(row({ runId: 20 }), items), null);
  assert.equal(rollbackFor(row({ runId: 31, redeployOfRunId: 20 }), items), null);
  assert.equal(rollbackFor(row({ result: 'Failed' }), items), null);
  assert.equal(rollbackFor(row({ result: 'SucceededWithIssues' }), items), null);
  assert.equal(rollbackFor(row({ status: 'running', result: null }), items), null);
  assert.equal(rollbackFor(row({ pipeline: 'other' }), items), null);
  assert.equal(rollbackFor(row({}), []), null);
});

test('rollbackFor accepts a redeploy row whose source is not live', () => {
  assert.equal(rollbackFor(row({ runId: 31, redeployOfRunId: 12 }), items), items[0]);
});

test('list joins names or shows a dash', () => {
  assert.equal(list(['drop', 'docs']), 'drop, docs');
  assert.equal(list([]), '-');
  assert.equal(list(undefined), '-');
});
