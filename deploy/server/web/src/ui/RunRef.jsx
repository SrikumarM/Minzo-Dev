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
    <span className="inline-flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
      <Status status={run.status} result={run.result} reason={run.waitingReason} compact />
      <a href={`/runs/${run.id}`} className="font-semibold no-underline hover:underline">{runTitle(run)}</a>
      <span className="text-sm text-ink-2">{shortBranch(run.sourceBranch)}</span>
      <span className="font-mono text-xs text-ink-2">{run.sourceSha.slice(0, 7)}</span>
    </span>
  );
}
