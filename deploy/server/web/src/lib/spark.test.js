// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { points, says, scale } from './spark.js';

const S = { w: 84, top: 3, bottom: 25 };

test('scale draws the boards sparkline geometry', () => {
  // the boards' spark(): x is i * 84 / (n - 1), y is 25 - (v - min) / range * 22
  assert.deepEqual(scale([30, 34, 29, 41, 38, 43, 48], S), [
    [
      [0, 23.8],
      [14, 19.2],
      [28, 25],
      [42, 11.1],
      [56, 14.6],
      [70, 8.8],
      [84, 3],
    ],
  ]);
});

test('scale keeps a null as a gap in its place in time, never a dip to zero', () => {
  const runs = scale([10, null, 10, 20], { ...S, w: 30 });
  assert.deepEqual(runs, [[[0, 25]], [[20, 25], [30, 3]]]);
  assert.equal(points(runs[0]), '0,25 0,25'); // a lone reading is a dot, not nothing
});

test('scale centres a flat series it scaled itself, and floors one given lo and hi', () => {
  assert.deepEqual(scale([7, 7, 7], S), [[[0, 14], [42, 14], [84, 14]]]);
  assert.deepEqual(scale([0, 0], { ...S, lo: 0, hi: 1 }), [[[0, 25], [84, 25]]]);
});

test('scale survives an empty, an all-null and a one-point series', () => {
  assert.deepEqual(scale([], S), []);
  assert.deepEqual(scale([null, undefined, NaN], S), []);
  assert.deepEqual(scale([5], S), [[[42, 14]]]); // the one point sits mid-box
});

test('scale holds a reading outside a given lo and hi on the edge of the box', () => {
  assert.deepEqual(scale([-5, 50], { ...S, lo: 0, hi: 10 }), [[[0, 25], [84, 3]]]);
});

test('says restates a series as words, with the gaps counted', () => {
  assert.equal(says([]), 'No data');
  assert.equal(says([null, null]), 'No data');
  assert.equal(says([3]), 'One reading, 3');
  assert.equal(says([1, null, 4]), '2 readings, 1 to 4, lowest 1, highest 4, 1 with no data');
  assert.equal(says([7, 7]), '2 readings, 7 to 7, level at 7');
  assert.equal(
    says([60, 120], (s) => `${s / 60}m`),
    '2 readings, 1m to 2m, lowest 1m, highest 2m',
  );
});
