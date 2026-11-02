// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { failedFirst, ms, passRate, percent, resultJob, testTotals } from './tests.js';

const run = (id, passed, failed, skipped, durationMs) => ({ id, passed, failed, skipped, durationMs });

test('testTotals sums the counts and durations; passRate counts only tests that ran', () => {
  const t = testTotals([run(1, 10, 2, 3, 1500), run(2, 28, 0, 1, 500)]);
  assert.deepEqual(t, { passed: 38, failed: 2, skipped: 4, total: 44, durationMs: 2000 });
  assert.equal(passRate(t), '95.0%');
  assert.equal(passRate(testTotals([run(1, 0, 0, 4, 0)])), '-');
  assert.equal(passRate(testTotals([])), '-');
});

test('percent keeps one decimal and never rounds up to 100%', () => {
  assert.equal(percent(80, 100), '80.0%');
  assert.equal(percent(1999, 2000), '99.9%');
  assert.equal(percent(2, 3), '66.6%');
  assert.equal(percent(0, 0), '-');
});

test('resultJob names the stage, the job with its leg, and a later attempt', () => {
  assert.equal(resultJob({ stage: 'Build', job: 'test', instance: 'linux', attempt: 1, dispatchId: 9 }), 'Build > test (linux)');
  assert.equal(resultJob({ stage: '__default', job: '__default', attempt: 2, dispatchId: 9 }), 'Default > Default, attempt 2');
  assert.equal(resultJob({ stage: '', job: '', attempt: 1, dispatchId: 9 }), 'Dispatch 9');
});

test('ms reads milliseconds, seconds and minutes', () => {
  assert.equal(ms(0), '0 ms');
  assert.equal(ms(850), '850 ms');
  assert.equal(ms(12_480), '12.4 s');
  assert.equal(ms(251_000), '4 min 11 s');
  assert.equal(ms(120_000), '2 min');
});

test('failedFirst puts test runs with failures first and keeps the order otherwise', () => {
  const runs = [run(1, 1, 0, 0, 0), run(2, 0, 1, 0, 0), run(3, 1, 0, 0, 0), run(4, 0, 2, 0, 0)];
  assert.deepEqual(
    failedFirst(runs).map((r) => r.id),
    [2, 4, 1, 3],
  );
  assert.deepEqual(
    runs.map((r) => r.id),
    [1, 2, 3, 4],
  );
});
