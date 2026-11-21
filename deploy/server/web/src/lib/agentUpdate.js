// SPDX-License-Identifier: Apache-2.0
//
// updateChip maps an agent's self-update state to the Chip lamp and word shown in the Agents table.
// A pending or running update to a version older than the one the agent reports is a rollback and
// says so, because "Updating" while an agent is being moved backwards reads as the opposite of
// what is happening (ADR 0058).
import { compareVersions } from './agentVersions.js';

const BY_STATUS = {
  pending: ['waiting', 'Pending'],
  updating: ['running', 'Updating'],
  done: ['succeeded', 'Updated'],
  failed: ['failed', 'Failed'],
};

export function updateChip(a) {
  const back = a.updateVersion && a.version && compareVersions(a.updateVersion, a.version) < 0;
  if (a.updateStatus === 'pending' || a.updateStatus === 'updating') {
    return { lamp: BY_STATUS[a.updateStatus][0], label: back ? 'Rolling back' : BY_STATUS[a.updateStatus][1] };
  }
  if (a.updateStatus) return { lamp: BY_STATUS[a.updateStatus]?.[0] ?? 'unknown', label: BY_STATUS[a.updateStatus]?.[1] ?? a.updateStatus };
  if (a.updateAvailable) return { lamp: 'waiting', label: 'Available' };
  return { lamp: null, label: 'Current' };
}
