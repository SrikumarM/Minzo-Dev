// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { updateBusy, updateChip } from './agentUpdate.js';

test('updateChip', () => {
  assert.deepEqual(updateChip({ updateStatus: 'failed' }), { lamp: 'failed', label: 'Failed' });
  // An update that finished long ago says nothing about the version offered now.
  assert.deepEqual(updateChip({ updateStatus: 'done', updateAvailable: true }), { lamp: 'waiting', label: 'Available' });
  assert.deepEqual(updateChip({ updateStatus: 'done', updateAvailable: false }), { lamp: null, label: 'Current' });
  assert.equal(updateChip({ updateStatus: 'pending' }).label, 'Pending');
  assert.equal(updateChip({ updateStatus: 'updating' }).lamp, 'running');
  assert.deepEqual(updateChip({ updateAvailable: true }), { lamp: 'waiting', label: 'Available' });
  assert.deepEqual(updateChip({}), { lamp: null, label: 'Current' });
  // A pending or running update to an older version is a rollback.
  assert.equal(updateChip({ updateStatus: 'pending', version: '1.5.0', updateVersion: '1.4.0' }).label, 'Rolling back');
  assert.equal(updateChip({ updateStatus: 'updating', version: '1.5.0', updateVersion: '1.4.0' }).label, 'Rolling back');
  assert.equal(updateChip({ updateStatus: 'updating', version: '1.5.0', updateVersion: '1.4.0' }).lamp, 'running');
  assert.equal(updateChip({ updateStatus: 'pending', version: '1.4.0', updateVersion: '1.5.0' }).label, 'Pending');
  // A failed update keeps its own word, whichever direction it went.
  assert.equal(updateChip({ updateStatus: 'failed', version: '1.5.0', updateVersion: '1.4.0' }).label, 'Failed');
});

test('updateBusy: only an update on its way hides the Update button', () => {
  assert.deepEqual(['pending', 'updating', 'done', 'failed', ''].map((updateStatus) => updateBusy({ updateStatus })), [true, true, false, false, false]);
});
