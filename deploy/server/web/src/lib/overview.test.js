// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { median, overviewRows, overviewStats, poolTotals, windowCapped } from './dashboard.js';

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

// now is 15:00 local on 2 Nov 2026; at() builds a local time so the day buckets do not depend on the
// machine's zone.
const now = new Date(2026, 10, 2, 15, 0, 0).getTime();
const at = (daysAgo, hour = 10) => new Date(2026, 10, 2 - daysAgo, hour).toISOString();
const done = (result, daysAgo, took = 60, hour = 10) => ({
  status: 'completed',
  result,
  createdAt: at(daysAgo, hour),
  startedAt: at(daysAgo, hour),
  finishedAt: new Date(new Date(at(daysAgo, hour)).getTime() + took * 1000).toISOString(),
});

test('median is the middle value, the mean of the two middle ones, and null for none', () => {
  assert.equal(median([]), null);
  assert.equal(median([5]), 5);
  assert.equal(median([9, 1, 5]), 5);
  assert.equal(median([4, 1, 3, 2]), 2.5);
});

test('overview stats count today, the 7-day rate and median, the daily buckets and what is in progress', () => {
  const runs = [
    done('Succeeded', 0, 30, 9),
    done('Failed', 0, 90, 12),
    done('SucceededWithIssues', 1, 60),
    done('Succeeded', 6, 120),
    done('Canceled', 2), // neither a success nor a failure
    done('Succeeded', 7), // eight days of history: outside the window
    { status: 'running', createdAt: at(0, 14), startedAt: at(0, 14) },
    { status: 'running', waitingReason: 'approval', createdAt: at(0, 13) },
    { status: 'queued', createdAt: at(0, 14) },
  ];
  const s = overviewStats(runs, now);
  assert.equal(s.today, 5); // the two finished today and the three in progress
  assert.equal(s.todayFailed, 1);
  assert.equal(s.finished, 4);
  assert.equal(s.rate, 0.75);
  assert.equal(s.median, 75); // 30, 60, 90 and 120; the canceled run is not timed
  assert.deepEqual([s.active, s.running, s.queued], [3, 1, 2]);
  assert.equal(s.daily.length, 7);
  assert.deepEqual([s.daily[6].ok, s.daily[6].failed, s.daily[6].other], [1, 1, 3]);
  assert.deepEqual([s.daily[5].ok, s.daily[0].ok, s.daily[4].other], [1, 1, 1]);
  assert.ok(s.daily.every((d, i) => i === 0 || d.at > s.daily[i - 1].at));
});

test('overview stats are empty-safe', () => {
  const s = overviewStats([], now);
  assert.deepEqual([s.today, s.rate, s.median, s.active, s.finished], [0, null, null, 0, 0]);
  assert.equal(s.daily.length, 7);
  assert.equal(overviewStats([{ status: 'completed', result: 'Canceled', createdAt: 'nonsense' }], now).daily.flatMap((d) => [d.ok, d.failed, d.other]).join(''), '0'.repeat(21));
});

test('a full run list that still reaches into the window was cut short', () => {
  const list = (n, daysAgo) => Array.from({ length: n }, () => done('Succeeded', daysAgo));
  assert.equal(windowCapped(list(3, 1), 5, now), false); // not full
  assert.equal(windowCapped(list(5, 1), 5, now), true); // full, and its oldest is yesterday
  assert.equal(windowCapped(list(5, 9), 5, now), false); // full, but the window is covered
});

test('pool totals add the agents of every pool', () => {
  const t = poolTotals([{ agents: { idle: 2, busy: 1, offline: 1, disabled: 0 } }, { agents: { idle: 0, busy: 0, offline: 0, disabled: 3 } }, {}]);
  assert.deepEqual(t, { idle: 2, busy: 1, offline: 1, disabled: 3, online: 3, total: 7 });
});
