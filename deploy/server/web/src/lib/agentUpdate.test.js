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
});
