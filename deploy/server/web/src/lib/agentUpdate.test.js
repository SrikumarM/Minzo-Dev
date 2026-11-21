// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { updateChip } from './agentUpdate.js';

test('updateChip', () => {
  assert.deepEqual(updateChip({ updateStatus: 'failed' }), { lamp: 'failed', label: 'Failed' });
  assert.deepEqual(updateChip({ updateStatus: 'done', updateAvailable: true }), { lamp: 'succeeded', label: 'Updated' });
  assert.equal(updateChip({ updateStatus: 'pending' }).label, 'Pending');
  assert.equal(updateChip({ updateStatus: 'updating' }).lamp, 'running');
  assert.deepEqual(updateChip({ updateAvailable: true }), { lamp: 'waiting', label: 'Available' });
  assert.deepEqual(updateChip({}), { lamp: null, label: 'Current' });
  // A pending or running update to an older version is a rollback.
  assert.equal(updateChip({ updateStatus: 'pending', version: '1.5.0', updateVersion: '1.4.0' }).label, 'Rolling back');
  assert.equal(updateChip({ updateStatus: 'updating', version: '1.5.0', updateVersion: '1.4.0' }).label, 'Rolling back');
  assert.equal(updateChip({ updateStatus: 'updating', version: '1.5.0', updateVersion: '1.4.0' }).lamp, 'running');
  assert.equal(updateChip({ updateStatus: 'pending', version: '1.4.0', updateVersion: '1.5.0' }).label, 'Pending');
  // A finished update keeps its own word, whichever direction it went.
  assert.equal(updateChip({ updateStatus: 'failed', version: '1.5.0', updateVersion: '1.4.0' }).label, 'Failed');
});
