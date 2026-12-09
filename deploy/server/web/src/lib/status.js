// SPDX-License-Identifier: Apache-2.0
//
// Status labels and lamps (docs/web-ui.md section 2 and section 19). A lamp names an Icon shape.

const STATUS = {
  queued: ['Queued', 'queued'],
  running: ['Running', 'running'],
  approval: ['Pending approval', 'held'],
  lock: ['Waiting for lock', 'waiting'],
  manual: ['Waiting for manual start', 'waiting'],
  fork: ['Waiting for authorization', 'waiting'],
  Succeeded: ['Succeeded', 'succeeded'],
  SucceededWithIssues: ['Succeeded with issues', 'issues'],
  Failed: ['Failed', 'failed'],
  Canceled: ['Canceled', 'canceled'],
  Skipped: ['Skipped', 'skipped'],
  idle: ['Idle', 'idle'],
  busy: ['Busy', 'busy'],
  offline: ['Offline', 'offline'],
  disabled: ['Disabled', 'disabled'],
};

// statusOf maps a run, stage, job or agent state to {label, lamp}. A stage not started yet
// (pending) reads Queued; a dispatch says finished where a run says completed, so both read the
// result; a value the table lacks shows as itself with a plain ring.
export function statusOf({ status, result, waitingReason } = {}) {
  const done = status === 'completed' || status === 'finished';
  const key = done ? result : waitingReason || (status === 'pending' ? 'queued' : status);
  const [label, lamp] = STATUS[key] ?? [String(key ?? '-'), 'unknown'];
  return { label, lamp };
}

const REASONS = {
  requester: 'You requested this run.',
  no_permission: 'You do not have permission to approve releases in this project.',
  not_approver: 'You are not one of the approvers for this approval.',
  already_decided: 'You already decided on this approval.',
  not_pending: 'This approval is no longer pending.',
};

// approvalReason says why the user cannot decide an approval (cannotApproveReason).
export const approvalReason = (reason) => REASONS[reason] ?? '';
