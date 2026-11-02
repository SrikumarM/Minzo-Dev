// SPDX-License-Identifier: Apache-2.0
import test, { mock } from 'node:test';
import assert from 'node:assert/strict';
import { currentSkew, getTick, liveSeconds, noteServerTime, serverNow, subscribeTick, tickers } from './clock.js';
import { elapsed, span } from './time.js';

test('the format is seconds, then minutes and seconds, then hours and minutes', () => {
  assert.equal(span(9), '9 s');
  assert.equal(span(251), '4 min 11 s');
  assert.equal(span(3600 * 17 + 120), '17 h 2 min');
});

test('a skew of a few seconds moves the clock, and rounding noise does not', () => {
  const now = Date.now();
  noteServerTime(new Date(now + 20000).toUTCString(), now, now);
  assert.ok(Math.abs(currentSkew() - 20000) < 1000, `skew ${currentSkew()}`);
  assert.ok(Math.abs(serverNow() - (Date.now() + 20000)) < 1000);
  noteServerTime(new Date(now + 700).toUTCString(), now, now); // under the Date header's one-second grain
  assert.equal(currentSkew(), 0);
  noteServerTime('not a date', now, now);
  assert.equal(currentSkew(), 0);
});

test('a duration never reads negative, whatever the clocks say', () => {
  const start = '2026-11-02T09:00:10Z';
  const before = Date.parse('2026-11-02T09:00:00Z'); // the browser is behind the server
  assert.equal(liveSeconds(start, null, before), 0);
  assert.equal(liveSeconds(start, null, Date.parse('2026-11-02T09:00:25.900Z')), 15);
  assert.equal(liveSeconds(start, '2026-11-02T09:01:10Z', before), 60); // finished: the server's figure
  assert.equal(elapsed(start, null, before), '0 s');
  assert.equal(elapsed(null, null), '-');
});

test('one interval serves every listener, runs while any listens, and stops with the last', () => {
  mock.timers.enable({ apis: ['setInterval'] });
  try {
    let a = 0;
    let b = 0;
    const offA = subscribeTick(() => a++);
    const offB = subscribeTick(() => b++);
    const base = getTick();
    mock.timers.tick(3000);
    assert.equal(getTick(), base + 3);
    assert.deepEqual([a, b], [3, 3]);
    assert.equal(tickers(), 2);
    offA();
    mock.timers.tick(1000);
    assert.deepEqual([a, b], [3, 4]);
    offB();
    mock.timers.tick(5000);
    assert.equal(getTick(), base + 4); // nothing listens, nothing ticks
    assert.equal(tickers(), 0);
  } finally {
    mock.timers.reset();
  }
});
