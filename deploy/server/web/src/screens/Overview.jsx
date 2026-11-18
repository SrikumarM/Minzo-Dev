// SPDX-License-Identifier: Apache-2.0
//
// Overview: the Dashboard of every project at once, opened from "All projects" in the project
// switcher (docs/web-ui.md section 3, ADR 0046). Six figures first (runs today, success rate and
// median time over 7 days, runs in progress, agents online, reviews waiting), then the runs of the
// last 7 days as bars beside the health of each agent pool; below them one row per project says what
// needs a look (pipelines whose newest run failed, runs in progress or queued, reviews waiting) and
// opens that project's Dashboard, then the newest runs of every project and the reviews the user can
// decide. It reads only routes the project screens read: one pipeline list and one run list per
// project, the agent pools for a user who may view them, and the approvals.
// shortcut: the reads grow with the number of projects (two calls each, in parallel), add an
// all-projects summary route when a server holds hundreds of projects (TD-141).
import { api } from '../lib/api.js';
import { allPages, everyPage, overviewRows, overviewStats, poolTotals, windowCapped } from '../lib/dashboard.js';
import { projectPath } from '../lib/router.js';
import { span } from '../lib/time.js';
import { usePoll } from '../hooks.js';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { PoolHealth, StatTile, StatTiles, StatTilesSkeleton, TrendChart } from '../ui/Widgets.jsx';
import { Reviews, RunList } from './Dashboard.jsx';

const EVERY = 15000;
// LIMIT runs are read from each project for the figures; the list shows the newest SHOWN of them.
const LIMIT = 100;
const SHOWN = 15;
const dash = <span className="text-ink-2">-</span>;

export default function Overview({ session }) {
  const { global, projects: grants } = session.me.effective;
  const reviews = [global, ...Object.values(grants)].some((g) => g['approvals.view']);
  const viewPools = session.can('pools.view');
  const poll = usePoll(
    async () => {
      const lists = {};
      const runs = [];
      let capped = false;
      await Promise.all(
        session.projects.map(async (p) => {
          const e = encodeURIComponent(p);
          lists[p] = await allPages(api, `/api/projects/${e}/pipelines`).catch(() => null); // no access: a dash
          if (!lists[p]) return;
          const items = await api(`/api/runs?project=${e}&limit=${LIMIT}`).then((r) => r.items, () => []);
          capped ||= windowCapped(items, LIMIT);
          runs.push(...items);
        }),
      );
      const [approvals, pools] = await Promise.all([
        reviews ? everyPage('/api/approvals?decidable=true').then((d) => d.items, () => []) : [],
        viewPools ? allPages(api, '/api/pools').catch(() => null) : null,
      ]);
      const names = new Map(Object.values(lists).flatMap((l) => l ?? []).map((x) => [x.id, x.name]));
      runs.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
      return {
        rows: overviewRows(session.projects, lists, approvals),
        stats: overviewStats(runs),
        capped,
        approvals: approvals.length,
        pools,
        runs: runs.slice(0, SHOWN).map((r) => ({ ...r, pipeline: names.get(r.pipelineId) ?? '' })),
      };
    },
    EVERY,
    [session.projects.join('\n'), reviews, viewPools],
  );
  const num = (n, bad) => (n === 0 ? dash : <span className={bad ? 'font-semibold text-bad' : 'font-semibold'}>{n}</span>);
  return (
    <>
      <PageHeader title="Dashboard" description={`All projects, ${session.projects.length}. Projects that need a look come first.`} />
      <Figures poll={poll} reviews={reviews} />
      <div className="grid items-start gap-[34px] lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)] lg:gap-11">
        <Panel
          title="Runs, last 7 days"
          poll={poll}
          empty={(d) => d.stats.daily.every((x) => x.ok + x.failed + x.other === 0)}
          emptyText="No run was made in the last 7 days."
        >
          {(d) => <TrendChart days={d.stats.daily} capped={d.capped} />}
        </Panel>
        <Panel
          title="Agent pools"
          scroll
          poll={poll}
          empty={(d) => !d.pools?.length}
          emptyText={viewPools ? 'No agent pool exists yet.' : 'Agent pools show for a user who may view agents.'}
          emptyAction={viewPools ? <a href="/agents">Open agents</a> : null}
        >
          {(d) => <PoolHealth pools={d.pools} />}
        </Panel>
      </div>
      <Panel className="mt-[34px]" title="Projects" scroll poll={poll} shape="table" empty={(d) => d.rows.length === 0} emptyText="You can see no project yet.">
        {(d) => (
          <Table
            label="Projects"
            head={['Project', { label: 'Pipelines', num: true }, { label: 'Last run failed', num: true }, { label: 'Running or queued', num: true }, { label: 'Waiting for review', num: true }, 'Latest run']}
          >
            {d.rows.map((r) => (
              <tr key={r.project}>
                <td>
                  <a className="font-semibold" href={projectPath(r.project)}>
                    {r.project}
                  </a>
                </td>
                <td className="num">{r.readable ? r.pipelines : dash}</td>
                <td className="num">{r.readable ? num(r.failed, true) : dash}</td>
                <td className="num">{r.readable ? num(r.active) : dash}</td>
                <td className="num">{reviews ? num(r.waiting) : dash}</td>
                <td>
                  {r.last ? (
                    <span className="flex items-center gap-2 whitespace-nowrap">
                      <Status status={r.last.status} result={r.last.result} reason={r.last.waitingReason} compact />
                      <a href={`/runs/${r.last.id}`}>{r.last.buildNumber ?? r.last.number}</a>
                      <Time iso={r.last.finishedAt ?? r.last.startedAt ?? r.last.createdAt} />
                    </span>
                  ) : (
                    dash
                  )}
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      <div className="mt-[34px] grid items-start gap-[34px] lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)] lg:gap-11">
        <Panel title="Recent runs" scroll poll={poll} empty={(d) => d.runs.length === 0} emptyText="No run has started in any project yet.">
          {(d) => <RunList runs={d.runs} showProject />}
        </Panel>
        {reviews && <Reviews />}
      </div>
    </>
  );
}

// Figures is the row of stat tiles. A failed read leaves it out: the panels below say why.
function Figures({ poll, reviews }) {
  if (poll.error) return null;
  if (!poll.data) return <StatTilesSkeleton />;
  const { stats: s, pools, approvals } = poll.data;
  const agents = pools && poolTotals(pools);
  return (
    <StatTiles>
      <StatTile label="Runs today" value={s.today} note={s.todayFailed ? `${s.todayFailed} failed` : 'None failed'} />
      <StatTile label="Success rate" value={s.rate == null ? '-' : `${Math.round(s.rate * 100)}%`} note={s.finished ? `Last 7 days, ${s.finished} finished` : 'No finished run in 7 days'} />
      <StatTile label="Median duration" value={s.median == null ? '-' : span(s.median)} note="Last 7 days" />
      <StatTile label="Running or queued" value={s.active} note={`${s.running} running, ${s.queued} waiting`} />
      <StatTile
        label="Agents online"
        value={agents ? `${agents.online} of ${agents.total}` : '-'}
        note={agents ? (agents.offline ? `${agents.offline} offline` : 'None offline') : 'Needs access to agents'}
        tone={agents?.offline ? 'bad' : undefined}
      />
      <StatTile
        label="Waiting for review"
        value={reviews ? approvals : '-'}
        note={reviews ? 'Reviews you can decide' : 'Needs access to approvals'}
        tone={reviews && approvals ? 'wait' : undefined}
      />
    </StatTiles>
  );
}
