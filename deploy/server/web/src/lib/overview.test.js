// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { inFlight, overviewRows, poolTotals } from './dashboard.js';

const run = (status, result, at) => ({ status, result, createdAt: at });
test('overview rows count failures, active runs and reviews, and put what needs a look first', () => {
  const rows = overviewRows(
    ['b', 'a', 'c', 'locked'],
    {
      a: [{ lastRun: run('completed', 'Succeeded', '2026-01-01T00:00:00Z') }, { lastRun: null }],
      b: [{ lastRun: run('completed', 'Failed', '2026-01-02T00:00:00Z') }, { lastRun: run('inProgress', null, '2026-01-03T00:00:00Z') }],
      c: [],
      locked: null,
    },
    [{ project: 'a' }, { project: 'a' }, { project: 'c' }],
  );
  assert.deepEqual(rows.map((r) => r.project), ['b', 'a', 'c', 'locked']);
  assert.deepEqual([rows[0].pipelines, rows[0].failed, rows[0].active, rows[0].waiting], [2, 1, 1, 0]);
  assert.equal(rows[0].last.status, 'inProgress');
  assert.deepEqual([rows[1].pipelines, rows[1].failed, rows[1].waiting], [2, 0, 2]);
  assert.equal(rows[3].readable, false);
});

test('runs in flight are running or waiting, and a completed one is neither', () => {
  const runs = [run('completed', 'Succeeded'), { status: 'running' }, { status: 'running', waitingReason: 'approval' }, { status: 'queued' }];
  assert.deepEqual(inFlight(runs), { active: 3, running: 1, queued: 2 });
  assert.deepEqual(inFlight([]), { active: 0, running: 0, queued: 0 });
});

test('pool totals add the agents of every pool', () => {
  const t = poolTotals([{ agents: { idle: 2, busy: 1, offline: 1, disabled: 0 } }, { agents: { idle: 0, busy: 0, offline: 0, disabled: 3 } }, {}]);
  assert.deepEqual(t, { idle: 2, busy: 1, offline: 1, disabled: 3, online: 3, total: 7 });
});
