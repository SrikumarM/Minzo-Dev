// SPDX-License-Identifier: Apache-2.0
//
// Environments: the run's deployment jobs (design 5): environment (a link when the user may read
// environments), stage, job, result, where it ran (agent or VM targets), when it started, how long
// it took, and a "Current" chip when this run is the environment's newest successful deployment of
// the pipeline (GET /api/projects/{p}/deployments/current). Below 640px each row stacks its cells.
// Props: run, timeline (current attempts).
import { api } from '../../lib/api.js';
import { deploymentRows } from '../../lib/run.js';
import { projectPath } from '../../lib/router.js';
import { usePoll, useSession } from '../../hooks.js';
import { Chip } from '../../ui/Chip.jsx';
import { Empty } from '../../ui/Empty.jsx';
import { Status } from '../../ui/Status.jsx';
import { Duration, Time } from '../../ui/Time.jsx';

const CELL = 'px-4 py-3 align-top max-sm:flex max-sm:gap-3 max-sm:px-4 max-sm:py-1.5 max-sm:before:w-24 max-sm:before:shrink-0 max-sm:before:font-semibold max-sm:before:text-ink-2 max-sm:before:content-[attr(data-label)]';
const HEAD = ['Environment', 'Stage', 'Job', 'Result', 'Agent or targets', 'Started', 'Duration'];

export function Environments({ run, timeline }) {
  const session = useSession();
  const deployed = usePoll(() => api(`/api/projects/${encodeURIComponent(run.project)}/deployments/current`), null, [run.project, run.id, run.status]);
  const rows = deploymentRows(run, timeline, deployed.data);
  const link = (r) => (r.environmentId && session.can('environments.view', run.project) ? <a href={projectPath(run.project, `/environments/${r.environmentId}`)}>{r.environment}</a> : r.environment);
  return (
    <section aria-label="Deployments of this run" className="overflow-hidden rounded-panel border border-rule bg-panel shadow-card">
      {deployed.error && (
        <p role="alert" className="px-4 pt-3 text-bad">
          {deployed.error.message}
        </p>
      )}
      {rows.length === 0 ? (
        <Empty>This run has no deployment job, so it deployed to no environment.</Empty>
      ) : (
        <div role="region" aria-label="Deployments" tabIndex={0} className="overflow-x-auto">
          <table className="w-full border-collapse text-left max-sm:block [&_tbody]:max-sm:block [&_thead]:max-sm:hidden">
            <thead>
              <tr>
                {HEAD.map((h) => (
                  <th key={h} scope="col" className="border-b border-rule px-4 py-2.5 text-xs font-semibold whitespace-nowrap text-ink-2">
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.key} className="border-b border-rule last:border-b-0 max-sm:block max-sm:py-2.5">
                  <th scope="row" data-label="Environment" className={`${CELL} font-semibold`}>
                    <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
                      {link(r)}
                      {r.current && <Chip lamp="succeeded">Current</Chip>}
                    </span>
                  </th>
                  <td data-label="Stage" className={`${CELL} [overflow-wrap:anywhere]`}>
                    {r.stage}
                  </td>
                  <td data-label="Job" className={`${CELL} [overflow-wrap:anywhere]`}>
                    {r.job}
                  </td>
                  <td data-label="Result" className={CELL}>
                    <Status status={r.status} result={r.result} />
                  </td>
                  <td data-label="Agent or targets" className={`${CELL} [overflow-wrap:anywhere]`}>
                    {r.targets.length ? r.targets.join(', ') : <span className="text-ink-2">-</span>}
                  </td>
                  <td data-label="Started" className={CELL}>
                    <Time iso={r.startedAt} />
                  </td>
                  <td data-label="Duration" className={CELL}>
                    <Duration start={r.startedAt} end={r.finishedAt} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
