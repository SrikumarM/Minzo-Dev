// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { jobHref, jobName, startOf, waitedText } from './agentJobs.js';

const base = { runId: 7, dispatchId: 9, job: 'Compile', instance: '', queuedAt: '2026-11-02T09:00:00Z', claimedAt: '2026-11-02T09:00:00.400Z' };

test('jobHref opens the run on the first step of the job', () => {
  assert.equal(jobHref(base), '/runs/7#step=1&dispatch=9');
});

test('jobName adds the matrix instance', () => {
  assert.equal(jobName(base), 'Compile');
  assert.equal(jobName({ ...base, instance: 'linux' }), 'Compile (linux)');
});

test('waitedText is claimed minus queued, <1s when tiny, and live while the job still queues', () => {
  assert.equal(waitedText(base), '<1s');
  assert.equal(waitedText({ ...base, claimedAt: '2026-11-02T09:00:45Z' }), '45 s');
  assert.equal(waitedText({ ...base, claimedAt: '2026-11-02T09:02:05Z' }), '2 min 5 s');
  assert.equal(waitedText({ ...base, claimedAt: null }, Date.parse('2026-11-02T09:00:12Z')), '12 s');
  assert.equal(waitedText({ ...base, queuedAt: null }), '-');
});

test('startOf is the start, else the claim, else nothing', () => {
  assert.equal(startOf({ startedAt: 'a', claimedAt: 'b' }), 'a');
  assert.equal(startOf({ startedAt: null, claimedAt: 'b' }), 'b');
  assert.equal(startOf({}), null);
});
