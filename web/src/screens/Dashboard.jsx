// SPDX-License-Identifier: Apache-2.0
//
// Dashboard: what is failing, what waits for the user's review, what is deployed where, and
// whether the agents can take work (docs/web-ui.md section 3). Five regions of one sheet divided
// by rules, each polling, failing and emptying on its own. Props: see the route table in app.jsx.
import { api } from '../lib/api.js';
import { allPages, everyPage, expiry, firstErrorText, offlineTargets } from '../lib/dashboard.js';
import { runTitle } from '../lib/pipelines.js';
import { projectPath } from '../lib/router.js';
import { shortBranch } from '../lib/run.js';
import { usePoll } from '../hooks.js';
import { DeployedGrid } from '../ui/DeployedGrid.jsx';
import { Icon } from '../ui/Icon.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import './delivery.css';

const EVERY = 15000;

export default function Dashboard({ project, session }) {
  const p = encodeURIComponent(project);
  const pipelinesLink = <a href={projectPath(project, '/pipelines')}>Open pipelines</a>;
  // As the sidebar's count: the panel shows for a user who may view approvals in any project (R85).
  const { global, projects } = session.me.effective;
  const reviews = [global, ...Object.values(projects)].some((g) => g['approvals.view']);
  return (
    <>
      <PageHeader title="Dashboard" />
      <div className="regions">
        <div className="cols">
          <Failing p={p} project={project} />
          {reviews && <Reviews />}
        </div>
        <Deployed p={p} link={pipelinesLink} project={project} />
        <div className="cols">
          <Agents project={project} global={session.can('pools.view')} />
          <Recent p={p} project={project} link={session.can('runs.queue', project) && pipelinesLink} />
        </div>
      </div>
    </>
  );
}

function Failing({ p, project }) {
  const poll = usePoll(async () => (await api(`/api/projects/${p}/pipelines?failing=true`)).items, EVERY, [project]);
  return (
    <Panel
      title="Failing pipelines"
      count={poll.data?.length}
      poll={poll}
      empty={(d) => d.length === 0}
      emptyText="Every pipeline passed its last run on its default branch."
    >
      {(d) => (
        <ul className="rows">
          {d.map((f) => (
            <li key={f.id}>
              <p className="row-title">
                <Status status="completed" result="Failed" compact />
                <a href={`/runs/${f.failedRun.id}`}>
                  {f.name} {f.failedRun.buildNumber}
                </a>
              </p>
              {f.firstError && <p className="detail">{firstErrorText(f.firstError)}</p>}
              <p className="meta">
                {f.failureStreak === 1 ? 'Failed' : `${f.failureStreak} failed runs in a row, the first`} <Time iso={f.failingSince} />
                {f.failedRun.requestedBy && `, requested by ${f.failedRun.requestedBy}`}
              </p>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

// Reviews: every pending approval the user can decide, in every project they read, oldest first
// as the server sends them, each linking to its run page, where it is decided (R85).
function Reviews() {
  const poll = usePoll(async () => (await everyPage('/api/approvals?decidable=true')).items, EVERY);
  return (
    <Panel title="Waiting for your review" count={poll.data?.length} poll={poll} empty={(d) => d.length === 0} emptyText="No approval waits for your decision.">
      {(d) => (
        <ul className="rows">
          {d.map((a) => {
            const left = expiry(a.expiresAt);
            return (
              <li key={a.id}>
                <p className="row-title">
                  <Icon name="held" />
                  <a href={`/runs/${a.runId}`}>
                    {a.pipeline} {a.buildNumber}
                  </a>
                </p>
                <p className="meta">
                  {a.environment ? `Environment ${a.environment}` : `Job ${a.job}`}, stage {a.stage}, project {a.project}
                  {a.requestedBy && `, requested by ${a.requestedBy}`} <Time iso={a.requestedAt} />
                </p>
                <p className={left.soon ? 'meta soon' : 'meta'}>{left.text}</p>
              </li>
            );
          })}
        </ul>
      )}
    </Panel>
  );
}

function Deployed({ p, project, link }) {
  const poll = usePoll(() => api(`/api/projects/${p}/deployments/current`), EVERY, [project]);
  return (
    <Panel
      title="What's deployed where"
      poll={poll}
      empty={(d) => d.items.length === 0}
      emptyText="No pipeline has deployed to an environment yet."
      emptyAction={link}
    >
      {(d) => <DeployedGrid data={d} />}
    </Panel>
  );
}

// Agents: pool counts need a global role, because GET /api/pools is global (KTD5); offline
// targets come from this project's environments, so every role sees them.
function Agents({ project, global }) {
  const poll = usePoll(
    async () => {
      const envs = (await allPages(api, '/api/environments')).filter((e) => e.project === project);
      const [pools, lists] = await Promise.all([
        global ? allPages(api, '/api/pools') : [],
        Promise.all(envs.map(async (e) => ({ environment: e, resources: await allPages(api, `/api/environments/${e.id}/resources`) }))),
      ]);
      return { pools, targets: offlineTargets(lists) };
    },
    EVERY,
    [project, global],
  );
  return (
    <Panel
      title="Agents"
      poll={poll}
      empty={(d) => d.pools.length === 0 && d.targets.length === 0}
      emptyText={global ? 'No agent pool exists, and no deployment target is offline.' : 'No deployment target of this project is offline.'}
    >
      {(d) => (
        <>
          {d.pools.length > 0 && (
            <Table label="Agents by pool" head={['Pool', { label: 'Idle', num: true }, { label: 'Busy', num: true }, { label: 'Offline', num: true }, { label: 'Disabled', num: true }]}>
              {d.pools.map((pool) => (
                <tr key={pool.id}>
                  <td>
                    <a href={`/agents?pool=${encodeURIComponent(pool.name)}`}>{pool.name}</a>
                  </td>
                  <td className="num">{pool.agents.idle}</td>
                  <td className="num">{pool.agents.busy}</td>
                  <td className="num">{pool.agents.offline}</td>
                  <td className="num">{pool.agents.disabled}</td>
                </tr>
              ))}
            </Table>
          )}
          {d.targets.length === 0 ? (
            <p className="detail muted">No deployment target of this project is offline.</p>
          ) : (
            <ul className="rows">
              {d.targets.map((t) => (
                <li key={t.agentId} className="row-title">
                  <Icon name="offline" />
                  <span>
                    Offline target {t.name} (
                    {t.environments.map((e, i) => (
                      <span key={e.id}>
                        {i > 0 && ', '}
                        <a href={projectPath(project, `/environments/${e.id}`)}>{e.name}</a>
                      </span>
                    ))}
                    )
                  </span>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </Panel>
  );
}

function Recent({ p, project, link }) {
  const poll = usePoll(
    async () => {
      const [runs, pipelines] = await Promise.all([api(`/api/runs?project=${p}&limit=10`), allPages(api, `/api/projects/${p}/pipelines`)]);
      const names = new Map(pipelines.map((x) => [x.id, x.name]));
      return runs.items.map((r) => ({ ...r, pipeline: names.get(r.pipelineId) ?? '' }));
    },
    EVERY,
    [project],
  );
  return (
    <Panel title="Recent runs" poll={poll} empty={(d) => d.length === 0} emptyText="No run has started in this project yet." emptyAction={link || null}>
      {(d) => (
        <ul className="rows">
          {d.map((r) => (
            <li key={r.id}>
              <p className="row-title">
                <Status status={r.status} result={r.result} reason={r.waitingReason} />
                <a href={`/runs/${r.id}`}>{runTitle(r)}</a>
                <span>{r.pipeline}</span>
              </p>
              <p className="meta">
                {shortBranch(r.sourceBranch)}, {r.reason}
                {r.requestedBy && ` by ${r.requestedBy}`},{' '}
                {r.startedAt ? (
                  <>
                    started <Time iso={r.startedAt} />, ran <Duration start={r.startedAt} end={r.finishedAt} />
                  </>
                ) : (
                  <>
                    queued <Time iso={r.createdAt} />
                  </>
                )}
              </p>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
