// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { loading, pageLine } from './pending.js';

const follow = (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const seen = [];
  return { seen, stop: pageLine(() => seen.push('show'), () => seen.push('finish')), tick: (ms) => t.mock.timers.tick(ms) };
};

test('a page that is ready within 150 ms shows no line', (t) => {
  const done = loading();
  const { seen, tick } = follow(t);
  tick(100);
  done();
  tick(100);
  assert.deepEqual(seen, ['finish']);
});

test('the line shows until the last load has ended, and a load that follows another keeps it', (t) => {
  const first = loading();
  const { seen, tick } = follow(t);
  tick(150);
  assert.deepEqual(seen, ['show']);
  first();
  first(); // twice is once
  tick(30);
  const second = loading();
  tick(5000);
  assert.deepEqual(seen, ['show']);
  second();
  tick(60);
  assert.deepEqual(seen, ['show', 'finish']);
  const refresh = loading(); // after the end nothing starts it again
  tick(1000);
  refresh();
  assert.deepEqual(seen, ['show', 'finish']);
});

test('the line ends after 30 s whatever still loads, and a stopped one says nothing', (t) => {
  const stuck = loading();
  const a = follow(t);
  a.tick(30000);
  assert.deepEqual(a.seen, ['show', 'finish']);
  const seen = [];
  pageLine(() => seen.push('show'), () => seen.push('finish'))();
  a.tick(31000);
  assert.deepEqual(seen, []);
  stuck();
});
