// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { statusOf, approvalReason } from './status.js';

test('every section 2 value, and the manual and fork waits, map to a label and a lamp', () => {
  const cases = [
    [{ status: 'queued' }, 'Queued', 'queued'],
    [{ status: 'running' }, 'Running', 'running'],
    [{ status: 'waiting', waitingReason: 'approval' }, 'Pending approval', 'held'],
    [{ status: 'waiting', waitingReason: 'lock' }, 'Waiting for lock', 'waiting'],
    [{ status: 'waiting', waitingReason: 'manual' }, 'Waiting for manual start', 'waiting'],
    [{ status: 'queued', waitingReason: 'fork' }, 'Waiting for authorization', 'waiting'],
    [{ status: 'running', waitingReason: 'approval' }, 'Pending approval', 'held'],
    [{ status: 'completed', result: 'Succeeded' }, 'Succeeded', 'succeeded'],
    [{ status: 'completed', result: 'SucceededWithIssues' }, 'Succeeded with issues', 'issues'],
    [{ status: 'completed', result: 'Failed' }, 'Failed', 'failed'],
    [{ status: 'completed', result: 'Canceled' }, 'Canceled', 'canceled'],
    [{ status: 'completed', result: 'Skipped' }, 'Skipped', 'skipped'],
    [{ status: 'idle' }, 'Idle', 'idle'],
    [{ status: 'offline' }, 'Offline', 'offline'],
    // an agent's or pool's job is a dispatch, which says finished, not completed
    [{ status: 'finished', result: 'Succeeded' }, 'Succeeded', 'succeeded'],
    [{ status: 'finished', result: 'Failed' }, 'Failed', 'failed'],
  ];
  for (const [input, label, lamp] of cases) assert.deepEqual(statusOf(input), { label, lamp }, JSON.stringify(input));
});

test('each cannotApproveReason reads as a plain sentence', () => {
  assert.equal(approvalReason('requester'), 'You requested this run.');
  assert.equal(approvalReason('no_permission'), 'You do not have permission to approve releases in this project.');
  assert.equal(approvalReason('not_approver'), 'You are not one of the approvers for this approval.');
  assert.equal(approvalReason('already_decided'), 'You already decided on this approval.');
  assert.equal(approvalReason('not_pending'), 'This approval is no longer pending.');
});
