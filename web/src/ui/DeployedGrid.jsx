// SPDX-License-Identifier: Apache-2.0
//
// DeployedGrid: what's deployed where (docs/web-ui.md section 3), one row per pipeline and one
// column per environment in the server's order (environment id). The pipeline column stays put
// while the environment columns scroll inside the panel; below 640px each pipeline stacks its
// environments, so production is never off screen on a phone.
// Props: data (GET /api/projects/{p}/deployments/current).
import { Icon } from './Icon.jsx';
import { Table } from './Table.jsx';
import { Time } from './Time.jsx';

export function DeployedGrid({ data }) {
  return (
    <div className="deployed">
      <Table label="Deployed builds by environment" head={['Pipeline', ...data.environments.map((e) => e.name)]}>
        {data.items.map((row) => (
          <tr key={row.pipelineId}>
            <th scope="row">{row.pipeline}</th>
            {data.environments.map((e) => (
              <td key={e.id} data-env={e.name}>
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
  if (!cell) return <span className="muted">-</span>;
  const { live, mixed } = cell;
  return (
    <>
      <p>
        <a href={`/runs/${live.runId}`}>{live.buildNumber}</a> <span className="mono">{live.sourceSha.slice(0, 7)}</span>
      </p>
      <p className="meta">
        <Time iso={live.finishedAt ?? live.startedAt} />
        {live.requestedBy && `, by ${live.requestedBy}`}
      </p>
      {live.isRedeploy && live.redeployOfBuildNumber && <p className="meta">Redeploy of {live.redeployOfBuildNumber}</p>}
      {mixed && (
        <p className="status">
          <Icon name="issues" />
          <a href={`/runs/${mixed.runId}`}>
            Mixed: {mixed.count} of {mixed.total} targets on {mixed.buildNumber}
          </a>
        </p>
      )}
    </>
  );
}
