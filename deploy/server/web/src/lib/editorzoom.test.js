// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { clampZoom, stepZoom, loadZoom, saveZoom, ZOOM_MIN, ZOOM_MAX, ZOOM_DEFAULT } from './editorzoom.js';

test('clampZoom holds the bounds', () => {
  assert.equal(clampZoom(5), ZOOM_MIN);
  assert.equal(clampZoom(100), ZOOM_MAX);
  assert.equal(clampZoom(14), 14);
});

test('stepZoom moves one whole px and clamps', () => {
  assert.equal(stepZoom(13, 1), 14);
  assert.equal(stepZoom(13, -1), 12);
  assert.equal(stepZoom(ZOOM_MAX, 1), ZOOM_MAX);
  assert.equal(stepZoom(ZOOM_MIN, -1), ZOOM_MIN);
  assert.equal(stepZoom(ZOOM_DEFAULT, 1), 14); // 12.5 rounds to 13, then +1
});

test('loadZoom and saveZoom round-trip through localStorage', () => {
  const store = {};
  global.localStorage = {
    getItem: (k) => (k in store ? store[k] : null),
    setItem: (k, v) => {
      store[k] = String(v);
    },
  };
  try {
    assert.equal(loadZoom(), ZOOM_DEFAULT); // nothing saved yet
    saveZoom(16);
    assert.equal(loadZoom(), 16);
    saveZoom(999); // an out-of-range stored value is clamped when read
    assert.equal(loadZoom(), ZOOM_MAX);
  } finally {
    delete global.localStorage;
  }
});

test('loadZoom falls back to the default when storage throws', () => {
  global.localStorage = {
    getItem: () => {
      throw new Error('blocked');
    },
  };
  try {
    assert.equal(loadZoom(), ZOOM_DEFAULT);
  } finally {
    delete global.localStorage;
  }
});
