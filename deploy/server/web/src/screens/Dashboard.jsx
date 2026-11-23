// SPDX-License-Identifier: Apache-2.0
//
// Dashboard: what is failing, what waits for the user's review, what is deployed where, and
// whether the agents can take work (docs/web-ui.md section 3). The five regions are now one strip
// of tabs over one open section, which gets the whole canvas. The strip is the screen's summary
// line, not its chrome: each tab that can be in a state needing a person bubbles that number
// (approvals waiting, failing pipelines, offline agents), so nothing a closed tab hides goes
// unnoticed. Those three polls live here, because a tab cannot count what nothing polls; Recent
// runs and What's deployed where carry nothing to bubble and poll inside their own section, which
// is mounted only while it is open. Each section still loads, fails and empties on its own (KTD4):
// one failed call marks its tab and fills its card, and leaves the strip and the others standing.
// The open tab is in the address as ?tab=, replaced rather than pushed, so a reload or a shared
// link keeps it while five tab clicks do not fill the back button. Props: the route table in app.jsx.
import { api } from '../lib/api.js';
import { allPages, dashboardTab, dashboardTabs, everyPage, expiry, firstErrorText, offlineTargets } from '../lib/dashboard.js';
import { runTitle } from '../lib/pipelines.js';
import { projectPath } from '../lib/router.js';
import { shortBranch } from '../lib/run.js';
import { navigate, usePoll } from '../hooks.js';
import { DeployedGrid } from '../ui/DeployedGrid.jsx';
import { Icon } from '../ui/Icon.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { ROW, Table } from '../ui/Table.jsx';
import { Duration, Time } from '../ui/Time.jsx';

const EVERY = 15000;

// The tab is the open section's heading, so the card's own heading is left to screen readers: it
// still names the region (Panel's aria-labelledby) and carries its count, and it takes no room.
const HEAD = '[&>header]:sr-only';

export default function Dashboard({ project, query, session }) {
  const p = encodeURIComponent(project);
  const pipelinesLink = <a href={projectPath(project, '/pipelines')}>Open pipelines</a>;
  // As the sidebar's count: the reviews tab shows for a user who may view approvals in any project (R85).
  const { global, projects } = session.me.effective;
  const mayReview = [global, ...Object.values(projects)].some((g) => g['approvals.view']);
  const pools = session.can('pools.view');
  const reviews = usePoll(async () => (mayReview ? (await everyPage('/api/approvals?decidable=true')).items : null), mayReview ? EVERY : null, [mayReview]);
  const failing = usePoll(async () => (await api(`/api/projects/${p}/pipelines?failing=true`)).items, EVERY, [project]);
  const agents = usePoll(
    // Pool counts need a global role, because GET /api/pools is global (KTD5); offline targets come
    // from this project's environments, so every role sees them.
    async () => {
      const envs = (await allPages(api, '/api/environments')).filter((e) => e.project === project);
      const [list, lists] = await Promise.all([
        pools ? allPages(api, '/api/pools') : [],
        Promise.all(envs.map(async (e) => ({ environment: e, resources: await allPages(api, `/api/environments/${e.id}/resources`) }))),
      ]);
      return { pools: list, targets: offlineTargets(lists) };
    },
    EVERY,
    [project, pools],
  );
  const tabs = dashboardTabs({ reviews, failing, agents }, { mayReview, pools });
  const tab = dashboardTab(tabs, query.get('tab'));
  // The first section is the bare address, so the sidebar's Dashboard link and this one are one page.
  const show = (id) => navigate(projectPath(project, id === tabs[0].id ? '' : `?tab=${id}`), { replace: true });
  return (
    <>
      <PageHeader title="Dashboard" />
      <Tabs label="Dashboard sections" tabs={tabs.map(pill)} value={tab} onChange={show} />
      {tab === 'recent' && <Recent p={p} project={project} link={session.can('runs.queue', project) && pipelinesLink} />}
      {tab === 'reviews' && <ReviewPanel poll={reviews} className={HEAD} />}
      {tab === 'failing' && <Failing poll={failing} />}
      {tab === 'deployed' && <Deployed p={p} project={project} link={pipelinesLink} />}
      {tab === 'agents' && <Agents poll={agents} project={project} pools={pools} />}
    </>
  );
}

// The bubble of what needs a person, in the shape the sidebar's count badge uses (app.jsx), since
// the reviews one counts the very same approvals. A bubble or no bubble is the whole signal for a
// reader who sees no colour, so the tone only says which kind, and the words beside the digit say
// it again: the digit is hidden from screen readers, which hear "Agents, 4 offline" instead. A
// section whose count could not be read shows a dim lamp, not nothing, which would read as quiet.
const BUBBLE = { wait: 'bg-wait-tint text-wait', bad: 'bg-bad-tint text-bad', warn: 'bg-warn-tint text-warn' };

const pill = (t) => ({
  id: t.id,
  label: (
    <span className="flex items-center gap-2">
      {t.label}
      {t.count != null && (
        <span className={`inline-flex h-5 min-w-5 items-center justify-center rounded-full px-1.5 text-xs leading-none font-semibold tabular-nums ${BUBBLE[t.tone]}`}>
          <span aria-hidden="true">{t.count}</span>
          <span className="sr-only">
            , {t.count} {t.unit}
          </span>
        </span>
      )}
      {t.failed && (
        <>
          <Icon name="unknown" size={14} />
          <span className="sr-only">, the count could not be read</span>
        </>
      )}
    </span>
  ),
});

// The stacked items of the reviews and failing pipelines, and the ruled rows of the other lists.
const ITEM = 'border-b border-rule py-3.5';
const TITLE = 'flex min-w-0 items-center gap-2 text-[14.5px] font-bold';
const META = 'mt-0.5 text-sm text-ink-2';

function Failing({ poll }) {
  return (
    <Panel
      className={HEAD}
      title="Failing pipelines"
      scroll
      count={poll.data?.length}
      poll={poll}
      empty={(d) => d.length === 0}
      emptyText="Every pipeline passed its last run on its default branch."
    >
      {(d) => (
        <ul>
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
// as the server sends them, each linking to its run page, where it is decided (R85). The Dashboard
// polls this list itself, for its tab's bubble, and renders the panel below with the poll it holds;
// the all-projects Overview has no tab strip, so it polls here and keeps the visible heading.
export function Reviews() {
  const poll = usePoll(async () => (await everyPage('/api/approvals?decidable=true')).items, EVERY);
  return <ReviewPanel poll={poll} />;
}

function ReviewPanel({ poll, className }) {
  return (
    <Panel className={className} title="Waiting for your review" scroll count={poll.data?.length} poll={poll} empty={(d) => d.length === 0} emptyText="No approval waits for your decision.">
      {(d) => (
        <ul>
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
      className={HEAD}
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

function Agents({ poll, project, pools }) {
  return (
    <Panel
      className={HEAD}
      title="Agents"
      scroll
      poll={poll}
      empty={(d) => d.pools.length === 0 && d.targets.length === 0}
      emptyText={pools ? 'No agent pool exists, and no deployment target is offline.' : 'No deployment target of this project is offline.'}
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
            <p className={`${ROW} text-ink-2`}>No deployment target of this project is offline.</p>
          ) : (
            <ul>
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
    <Panel className={HEAD} title="Recent runs" scroll poll={poll} empty={(d) => d.length === 0} emptyText="No run has started in this project yet." emptyAction={link || null}>
      {(d) => <RunList runs={d} />}
    </Panel>
  );
}

// RunList is the ruled list of runs: state, title, pipeline, branch and reason, and the times. With
// showProject each line also names the project, for a list that spans projects.
export function RunList({ runs, showProject = false }) {
  return (
    <ul>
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
