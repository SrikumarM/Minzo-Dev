// SPDX-License-Identifier: Apache-2.0
//
// updateChip maps an agent's self-update state to the Chip lamp and word shown in the Agents table.
const BY_STATUS = {
  pending: ['waiting', 'Pending'],
  updating: ['running', 'Updating'],
  done: ['succeeded', 'Updated'],
  failed: ['failed', 'Failed'],
};

export function updateChip(a) {
  if (a.updateStatus) return { lamp: BY_STATUS[a.updateStatus]?.[0] ?? 'unknown', label: BY_STATUS[a.updateStatus]?.[1] ?? a.updateStatus };
  if (a.updateAvailable) return { lamp: 'waiting', label: 'Available' };
  return { lamp: null, label: 'Current' };
}
