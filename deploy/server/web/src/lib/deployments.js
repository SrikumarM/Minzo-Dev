// SPDX-License-Identifier: Apache-2.0
//
// Deployment history of an environment (docs/web-ui.md section 8, ADR 0038 and 0039).

// sourceRunId is the run a redeploy of deployment d starts from: its run, or the source of a redeploy run.
export const sourceRunId = (d) => d.redeployOfRunId ?? d.runId;

// rollbackFor returns the current-version entry that a "Roll back to this" on deployment row d
// would replace, or null when d is no target: it must have finished Succeeded and must not be what
// is live for its pipeline. items are the entries of GET /api/environments/{id}/current.
export function rollbackFor(d, items) {
  const cur = items.find((i) => i.pipeline === d.pipeline);
  return cur && d.status === 'completed' && d.result === 'Succeeded' && sourceRunId(d) !== cur.sourceRunId ? cur : null;
}

// list shows names as "a, b", or "-" when there are none.
export const list = (names) => (names?.length ? names.join(', ') : '-');
