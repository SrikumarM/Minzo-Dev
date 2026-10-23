// SPDX-License-Identifier: Apache-2.0
//
// RunRef: the shared run reference in lists: the status lamp, the run's title ("build number •
// commit message", R66) linking to the run, then its branch and short SHA.
// Props: run (a run item of GET /api/runs).
import { runTitle } from '../lib/pipelines.js';
import { shortBranch } from '../lib/run.js';
import { Status } from './Status.jsx';

export function RunRef({ run }) {
  return (
    <span className="run-ref">
      <Status status={run.status} result={run.result} reason={run.waitingReason} compact />
      <a href={`/runs/${run.id}`}>{runTitle(run)}</a>
      <span className="muted">{shortBranch(run.sourceBranch)}</span>
      <span className="mono muted">{run.sourceSha.slice(0, 7)}</span>
    </span>
  );
}
