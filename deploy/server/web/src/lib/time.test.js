// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { relative, absolute, dayOf, elapsed } from './time.js';

const now = Date.parse('2026-10-23T10:12:00Z');

test('relative under 7 days, a date beyond', () => {
  assert.equal(relative('2026-10-23T10:00:00Z', now), '12 min ago');
  assert.equal(relative('2026-10-23T06:00:00Z', now), '4 h ago');
  assert.equal(relative('2026-10-20T10:00:00Z', now), '3 days ago');
  assert.equal(relative('2026-10-23T16:12:00Z', now), 'in 6 h');
  assert.equal(relative('2026-10-15T10:00:00Z', now, 'UTC'), '15 Oct 2026');
});

test('dayOf counts calendar days in the zone, not 24-hour spans', () => {
  assert.equal(dayOf('2026-10-23T00:05:00Z', now, 'UTC'), 'Today, 00:05');
  assert.equal(dayOf('2026-10-22T23:55:00Z', now, 'UTC'), 'Yesterday, 23:55');
  assert.equal(dayOf('2026-10-22T23:55:00Z', now, 'Asia/Kuala_Lumpur'), 'Today, 07:55');
  assert.equal(dayOf('2026-10-21T23:55:00Z', now, 'UTC'), '2 days ago');
  assert.equal(dayOf('2026-10-17T23:55:00Z', now, 'UTC'), '6 days ago');
  assert.equal(dayOf('2026-10-16T23:55:00Z', now, 'UTC'), '16 Oct 2026');
  assert.equal(dayOf('2026-10-23T10:12:30Z', now, 'UTC'), 'Today, 10:12'); // a clock slightly ahead
});

test('absolute shows the time with its zone', () => {
  assert.equal(absolute('2026-10-23T10:00:00Z', 'UTC'), '23 Oct 2026, 10:00:00 UTC');
});

test('elapsed runs from start to finish, or to now while running', () => {
  assert.equal(elapsed('2026-10-23T10:08:00Z', null, now), '4 min');
  assert.equal(elapsed('2026-10-23T10:07:49Z', null, now), '4 min 11 s');
  assert.equal(elapsed('2026-10-23T10:00:00Z', '2026-10-23T10:00:45Z', now), '45 s');
  assert.equal(elapsed('2026-10-22T17:10:00Z', '2026-10-23T10:12:00Z', now), '17 h 2 min');
  assert.equal(elapsed(null, null, now), '-');
  assert.equal(elapsed('2026-10-23T10:00:00.100Z', '2026-10-23T10:00:00.700Z', now), '<1 s');
});
