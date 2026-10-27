// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { read, write } from './storage.js';

const memory = (init = {}) => ({ data: { ...init }, getItem(k) { return this.data[k] ?? null; }, setItem(k, v) { this.data[k] = v; } });
const broken = { getItem() { throw new Error('blocked'); }, setItem() { throw new DOMException('full', 'QuotaExceededError'); } };

test('read returns the stored value, and null for a missing key', () => {
  const s = memory({ k: '{"rail":true}' });
  assert.deepEqual(read('k', s), { rail: true });
  assert.equal(read('none', s), null);
});

test('read returns null when the getter throws and when the value is bad JSON', () => {
  assert.equal(read('k', broken), null);
  assert.equal(read('k', memory({ k: '{oops' })), null);
  assert.equal(read('k', undefined), null);
});

test('write stores JSON, and does nothing when the setter throws or the quota errors', () => {
  const s = memory();
  write('k', { a: 1 }, s);
  assert.equal(s.data.k, '{"a":1}');
  assert.doesNotThrow(() => write('k', 1, broken));
});
