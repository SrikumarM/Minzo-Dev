// SPDX-License-Identifier: Apache-2.0
//
// updateChip maps an agent's self-update state to the Chip lamp and word shown in the Agents table.
// A pending or running update to a version older than the one the agent reports is a rollback and
// says so, because "Updating" while an agent is being moved backwards reads as the opposite of
// what is happening (ADR 0058). A finished update has no word of its own: the server keeps "done" for
// good, so what counts is whether a newer version is there now.
import { compareVersions } from './agentVersions.js';

const BY_STATUS = {
  pending: ['waiting', 'Pending'],
  updating: ['running', 'Updating'],
  failed: ['failed', 'Failed'],
};

// updateBusy reports an update that is asked for or running. "done" and "failed" stay on the agent for
// good, so neither may hide the Update button of a newer version.
export const updateBusy = (a) => a.updateStatus === 'pending' || a.updateStatus === 'updating';

export function updateChip(a) {
  const back = a.updateVersion && a.version && compareVersions(a.updateVersion, a.version) < 0;
  if (updateBusy(a)) {
    return { lamp: BY_STATUS[a.updateStatus][0], label: back ? 'Rolling back' : BY_STATUS[a.updateStatus][1] };
  }
  if (a.updateStatus && a.updateStatus !== 'done') return { lamp: BY_STATUS[a.updateStatus]?.[0] ?? 'unknown', label: BY_STATUS[a.updateStatus]?.[1] ?? a.updateStatus };
  if (a.updateAvailable) return { lamp: 'waiting', label: 'Available' };
  return { lamp: null, label: 'Current' };
}
