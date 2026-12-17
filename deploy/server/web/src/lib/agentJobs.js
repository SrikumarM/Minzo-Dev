// SPDX-License-Identifier: Apache-2.0
//
// The Jobs tabs of an agent and of a pool (docs/web-ui.md section 9): how a job from
// GET /api/agents/{id}/jobs reads in a row. Pure: no DOM, so node --test loads it.
import { serverNow } from './clock.js';
import { span } from './time.js';

// jobHref opens the run on the job's log (the first step of its dispatch).
export const jobHref = (j) => `/runs/${j.runId}#step=1&dispatch=${j.dispatchId}`;

// jobName is the job's name, with its matrix instance when it has one.
export const jobName = (j) => (j.instance ? `${j.job} (${j.instance})` : j.job);

// waitedText is how long the job waited for an agent: queued to claimed, to now while it still
// queues, "<1s" under a second and "-" when it never queued.
export function waitedText(j, now = serverNow()) {
  if (!j.queuedAt) return '-';
  const ms = (j.claimedAt ? Date.parse(j.claimedAt) : now) - Date.parse(j.queuedAt);
  return ms < 1000 ? '<1s' : span(ms / 1000);
}

// startOf is where a job's duration starts: its start, else its claim.
export const startOf = (j) => j.startedAt ?? j.claimedAt ?? null;
