// SPDX-License-Identifier: Apache-2.0
//
// DeployedGrid: what's deployed where (docs/web-ui.md section 3), one row per pipeline and one
// column per environment in the server's order (environment id). Each cell leads with the build
// number in the monospace face, then when and by whom; a column that does not fit scrolls inside
// the table's frame, so the page never scrolls sideways, while the pipeline column stays pinned.
// Below 640px each pipeline stacks its environments, each labelled with its name (data-env).
// Props: data (GET /api/projects/{p}/deployments/current).
import { Icon } from './Icon.jsx';
import { Table } from './Table.jsx';
import { Time } from './Time.jsx';

export function DeployedGrid({ data }) {
  return (
    <div className="max-sm:[&_table]:block max-sm:[&_tbody]:block max-sm:[&_thead]:hidden">
      <Table label="Deployed builds by environment" head={['Pipeline', ...data.environments.map((e) => e.name)]}>
        {data.items.map((row) => (
          <tr key={row.pipelineId} className="group [&>*]:min-w-36 [&>*]:align-top max-sm:block">
            <th scope="row" className="bg-panel group-hover:bg-tint sm:sticky sm:left-0 sm:z-[1] max-sm:block">
              {row.pipeline}
            </th>
            {data.environments.map((e) => (
              <td key={e.id} data-env={e.name} className="max-sm:flex max-sm:gap-3 max-sm:before:w-24 max-sm:before:shrink-0 max-sm:before:font-semibold max-sm:before:text-ink-2 max-sm:before:content-[attr(data-env)]">
                <Cell cell={row.cells[e.name]} />
              </td>
            ))}
          </tr>
        ))}
      </Table>
    </div>
  );
}

function Cell({ cell }) {
  if (!cell) return <span className="text-ink-2">-</span>;
  const { live, mixed, undeployed } = cell;
  return (
    <div className="flex flex-col gap-0.5">
      <p className="flex flex-wrap items-baseline gap-x-2">
        <a href={`/runs/${live.runId}`} className="font-mono text-[12.5px] font-semibold no-underline hover:underline">
          {live.buildNumber}
        </a>
        <span className="font-mono text-xs text-ink-2">{live.sourceSha.slice(0, 7)}</span>
      </p>
      <p className="text-sm text-ink-2">
        <Time iso={live.finishedAt ?? live.startedAt} />
        {live.requestedBy && `, by ${live.requestedBy}`}
      </p>
      {live.isRedeploy && live.redeployOfBuildNumber && <p className="text-sm text-wait">Redeploy of {live.redeployOfBuildNumber}</p>}
      {mixed && (
        <p className="inline-flex items-center gap-1.5 text-sm font-semibold text-warn">
          <Icon name="issues" size={14} />
          <a href={`/runs/${mixed.runId}`}>
            Mixed: {mixed.count} of {mixed.total} targets on {mixed.buildNumber}
          </a>
        </p>
      )}
      {undeployed > 0 && (
        <p className="inline-flex items-center gap-1.5 text-sm font-semibold text-warn">
          <Icon name="issues" size={14} />
          {undeployed} {undeployed === 1 ? 'target has' : 'targets have'} no successful deployment
        </p>
      )}
    </div>
  );
}
