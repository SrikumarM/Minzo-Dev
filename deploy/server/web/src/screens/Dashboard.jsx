// SPDX-License-Identifier: Apache-2.0
//
// Dashboard: what is failing, what waits for the user's review, what is deployed where, and
// whether the agents can take work (docs/web-ui.md section 3). Five regions, each polling, failing
// and emptying on its own: recent runs beside the reviews and failing pipelines, then the deployed
// grid and the agents. Props: see the route table in app.jsx.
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
import { ROW, RULE, Table } from '../ui/Table.jsx';
import { Duration, Time } from '../ui/Time.jsx';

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
      <div className="grid items-start gap-[34px] lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)] lg:gap-11">
        <Recent p={p} project={project} link={session.can('runs.queue', project) && pipelinesLink} />
        <div className="min-w-0">
          {reviews && <Reviews />}
          <Failing p={p} project={project} className={reviews ? 'mt-[34px]' : ''} />
        </div>
      </div>
      <Deployed p={p} link={pipelinesLink} project={project} />
      <Agents project={project} global={session.can('pools.view')} />
    </>
  );
}

// The stacked items of the reviews and failing pipelines, and the ruled rows of the other lists.
const ITEM = 'border-b border-rule py-3.5';
const TITLE = 'flex min-w-0 items-center gap-2 text-[14.5px] font-bold';
const META = 'mt-0.5 text-sm text-ink-2';

function Failing({ p, project, className }) {
  const poll = usePoll(async () => (await api(`/api/projects/${p}/pipelines?failing=true`)).items, EVERY, [project]);
  return (
    <Panel
      className={className}
      title="Failing pipelines"
      scroll
      count={poll.data?.length}
      poll={poll}
      empty={(d) => d.length === 0}
      emptyText="Every pipeline passed its last run on its default branch."
    >
      {(d) => (
        <ul className={RULE}>
          {d.map((f) => (
            <li key={f.id} className={ITEM}>
              <h3 className={TITLE}>
                <Status status="completed" result="Failed" compact />
                <a className="no-underline hover:underline" href={`/runs/${f.failedRun.id}`}>
                  {f.name} {f.failedRun.buildNumber}
                </a>
              </h3>
              <p className={META}>
                {f.failureStreak === 1 ? 'Failed' : `${f.failureStreak} failed runs in a row, the first`} <Time iso={f.failingSince} />
                {f.failedRun.requestedBy && `, requested by ${f.failedRun.requestedBy}`}
              </p>
              {f.firstError && <p className="mt-2 font-mono text-xs break-words text-bad">{firstErrorText(f.firstError)}</p>}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

// Reviews: every pending approval the user can decide, in every project they read, oldest first
// as the server sends them, each linking to its run page, where it is decided (R85).
export function Reviews() {
  const poll = usePoll(async () => (await everyPage('/api/approvals?decidable=true')).items, EVERY);
  return (
    <Panel title="Waiting for your review" scroll count={poll.data?.length} poll={poll} empty={(d) => d.length === 0} emptyText="No approval waits for your decision.">
      {(d) => (
        <ul className={RULE}>
          {d.map((a) => {
            const left = expiry(a.expiresAt);
            return (
              <li key={a.id} className={ITEM}>
                {/* a paragraph, not an h3: the region's one heading is its h2 */}
                <p className={TITLE}>
                  <Icon name="held" />
                  <a className="no-underline hover:underline" href={`/runs/${a.runId}`}>
                    {a.pipeline} {a.buildNumber}
                  </a>
                </p>
                <p className={META}>
                  {a.environment ? `Environment ${a.environment}` : `Job ${a.job}`}, stage {a.stage}, project {a.project}
                  {a.requestedBy && `, requested by ${a.requestedBy}`} <Time iso={a.requestedAt} />
                </p>
                <p className={left.soon ? 'mt-0.5 text-sm font-semibold text-warn' : META}>{left.text}</p>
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
      className="mt-[34px]"
      title="What's deployed where"
      scroll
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
      className="mt-[34px]"
      title="Agents"
      scroll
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
            <p className={`${d.pools.length ? '' : RULE} ${ROW} text-ink-2`}>No deployment target of this project is offline.</p>
          ) : (
            <ul className={d.pools.length ? undefined : RULE}>
              {d.targets.map((t) => (
                <li key={t.agentId} className={`flex items-center gap-2 font-semibold ${ROW}`}>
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
    <Panel title="Recent runs" scroll poll={poll} empty={(d) => d.length === 0} emptyText="No run has started in this project yet." emptyAction={link || null}>
      {(d) => <RunList runs={d} />}
    </Panel>
  );
}

// RunList is the ruled list of runs: state, title, pipeline, branch and reason, and the times. With
// showProject each line also names the project, for a list that spans projects.
export function RunList({ runs, showProject = false }) {
  return (
    <ul className={RULE}>
      {runs.map((r) => (
        <li key={r.id} className={`grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3.5 gap-y-0.5 sm:grid-cols-[176px_minmax(0,1fr)_auto] ${ROW}`}>
          <Status status={r.status} result={r.result} reason={r.waitingReason} />
          <span className="min-w-0 max-sm:col-span-2 max-sm:row-start-2">
            <a className="block truncate font-semibold no-underline hover:underline" href={`/runs/${r.id}`}>
              {runTitle(r)}
            </a>
            <span className="block truncate text-[12.5px] text-ink-2">
              {showProject && `${r.project}, `}
              {r.pipeline}, {shortBranch(r.sourceBranch)}, {r.reason}
              {r.requestedBy && ` by ${r.requestedBy}`}
            </span>
          </span>
          <span className="flex flex-col items-end text-right text-sm whitespace-nowrap text-ink-2 tabular-nums">
            {r.startedAt ? (
              <>
                <Time iso={r.startedAt} />
                <Duration start={r.startedAt} end={r.finishedAt} />
              </>
            ) : (
              <span>
                queued <Time iso={r.createdAt} />
              </span>
            )}
          </span>
        </li>
      ))}
    </ul>
  );
}
