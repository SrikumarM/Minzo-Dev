// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { approvalWords } from './dashboard.js';

test('approvalWords calls a ManualPause@1 approval a pause that is resumed', () => {
  assert.deepEqual(approvalWords({ task: 'ManualPause', approvals: 0, minApprovals: 1 }), {
    title: 'Pause',
    waiting: 'Paused',
    approve: 'Resume',
    approved: 'Resumed',
  });
});

test('approvalWords keeps the approval words for every other approval', () => {
  for (const a of [{ kind: 'environment' }, { kind: 'manual', task: 'ManualApproval' }]) {
    const w = approvalWords({ ...a, approvals: 1, minApprovals: 2 });
    assert.equal(w.title, 'Approval');
    assert.equal(w.waiting, 'Waiting for approval, 1 of 2');
    assert.equal(w.approve, 'Approve');
    assert.equal(w.approved, 'Approved');
  }
});
