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

// agentsEvery is how often the Agents list is read, in ms: fast while an update moves, so Pending,
// Updating and Current follow one another on screen. An update that waits for an offline agent does
// not count: it can wait for days.
export const agentsEvery = (agents = []) =>
  agents.some((a) => a.updateStatus === 'updating' || (a.updateStatus === 'pending' && a.status !== 'offline')) ? 3000 : 15000;

export function updateChip(a) {
  const back = a.updateVersion && a.version && compareVersions(a.updateVersion, a.version) < 0;
  if (updateBusy(a)) {
    return { lamp: BY_STATUS[a.updateStatus][0], label: back ? 'Rolling back' : BY_STATUS[a.updateStatus][1] };
  }
  if (a.updateStatus && a.updateStatus !== 'done') return { lamp: BY_STATUS[a.updateStatus]?.[0] ?? 'unknown', label: BY_STATUS[a.updateStatus]?.[1] ?? a.updateStatus };
  if (a.updateAvailable) return { lamp: 'waiting', label: 'Available' };
  return { lamp: null, label: 'Current' };
}
