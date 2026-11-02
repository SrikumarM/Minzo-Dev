// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { describe, inheritWord, previewSentence, toBody, toForm } from './retention.js';

test('toForm leaves an inheriting field empty and keeps 0', () => {
  assert.deepEqual(toForm({ keepRuns: 20, keepDays: 0, cacheDays: null }), { keepRuns: '20', keepDays: '0', cacheDays: '', cacheMaxMb: '' });
});

test('toBody turns empty into null and numbers into numbers', () => {
  assert.deepEqual(toBody({ keepRuns: ' 5 ', keepDays: '', cacheDays: '0', cacheMaxMb: '' }).body, { keepRuns: 5, keepDays: null, cacheDays: 0, cacheMaxMb: null });
});

test('toBody refuses what the server would', () => {
  for (const bad of ['-1', '1.5', 'x', '100001']) assert.match(toBody({ keepRuns: bad }).error, /Keep the newest runs must be a whole number from 0 to 100000/);
  assert.match(toBody({ keepDays: '3651' }).error, /Keep runs for/);
});

test('describe says how N and D combine', () => {
  assert.equal(describe({ keepRuns: 0, keepDays: 0 }), 'Every finished run is kept.');
  assert.match(describe({ keepRuns: 1, keepDays: 0 }), /beyond the newest 1 run of its pipeline\.$/);
  assert.match(describe({ keepRuns: 0, keepDays: 30 }), /30 days after it finishes\.$/);
  assert.match(describe({ keepRuns: 20, keepDays: 30 }), /only when it is beyond the newest 20 runs of its pipeline and finished more than 30 days ago\./);
});

test('inheritWord and previewSentence', () => {
  assert.equal(inheritWord(0), 'Inherits no limit');
  assert.equal(inheritWord(7), 'Inherits 7');
  assert.equal(previewSentence({ count: 0 }), 'This policy deletes no run now.');
  assert.equal(previewSentence({ count: 3, capped: false, artifactBytes: 2048 }), 'This policy deletes 3 runs now, freeing 2.0 KB of artifacts.');
  assert.match(previewSentence({ count: 10000, capped: true, artifactBytes: 0 }), /10,000 or more runs/);
});
