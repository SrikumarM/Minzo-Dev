// SPDX-License-Identifier: Apache-2.0
//
// RunRef: the shared run reference in lists: status lamp and label, build number linking to the
// run, branch short name and short SHA. Props: run (a run item of GET /api/runs).
import { shortBranch } from '../lib/run.js';
import { Status } from './Status.jsx';

// shortcut: no sourceMessage on runs, so lists show the branch and short SHA instead of the commit message; show it once runs carry sourceMessage (TD-77)
export function RunRef({ run }) {
  return (
    <span className="run-ref">
      <Status status={run.status} result={run.result} reason={run.waitingReason} />
      <a href={`/runs/${run.id}`}>{run.buildNumber}</a>
      <span>{shortBranch(run.sourceBranch)}</span>
      <span className="mono">{run.sourceSha.slice(0, 7)}</span>
    </span>
  );
}
