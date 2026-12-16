// SPDX-License-Identifier: Apache-2.0
//
// The run page's times without their waits (lib/runTime.js; docs/web-ui.md section 2, Durations).
//   <Ran jobs approvals live before none />  how long jobs really ran; none (nothing by default) until one did.
//   <RunParts run stages approvals />  the Summary card's split of the run's time, which adds up to it.
import { ranSeconds, runParts } from '../../lib/runTime.js';
import { span } from '../../lib/time.js';
import { useNow } from '../../ui/Time.jsx';

export function Ran({ jobs, approvals = [], live, before = '', none = null }) {
  const seconds = ranSeconds(jobs, approvals, useNow(live));
  return seconds > 0 ? (
    <span className="tabular-nums">
      {before}
      {span(seconds)}
    </span>
  ) : (
    none
  );
}

export function RunParts({ run, stages, approvals }) {
  const parts = runParts(run, stages, approvals, useNow(!run.finishedAt));
  if (!parts.length) return null;
  return (
    <dl className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-sm text-ink-2" data-testid="run-parts">
      {parts.map(([label, seconds]) => (
        <div key={label} className="inline-flex gap-1.5" title={label === 'Other' ? 'Between stages, or waiting for an environment lock or a manual start' : undefined}>
          <dt>{label}</dt>
          <dd className="font-semibold text-ink tabular-nums">{span(seconds)}</dd>
        </div>
      ))}
    </dl>
  );
}
