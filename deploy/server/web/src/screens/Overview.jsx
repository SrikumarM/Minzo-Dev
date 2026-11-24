// SPDX-License-Identifier: Apache-2.0
//
// Overview: the Dashboard of every project at once, opened from "All projects" in the project
// switcher (docs/web-ui.md section 3, ADR 0046, design board 01-overview). What needs a look comes
// first and stays on screen: the chips under the heading and six figures with the change against
// the window before and the shape of it. Under them the sections are one strip of tabs over one
// open section, the strip a project's Dashboard already uses (lib/dashboard.js overviewTabs), so
// the two screens read and behave the same way: the runs of the window as bars, the reviews the
// user can decide, one row per project which opens that project's Dashboard, the newest runs of
// every project, and the agent pools.
//
// Only Agent pools can bubble here. The chips above the strip already report the failing pipelines
// and the waiting approvals of every project, and the same count twice on one screen teaches a
// reader to read neither.
//
// The window figures come from one call, GET /api/runs/stats, cut into the browser's own days, so
// "today" is the user's today and the series is not capped by how many runs a list read returns.
// The live counters do not: GET /api/runs needs a project, so what is in flight and the newest runs
// still cost one run list per project, as the pipeline lists do.
// shortcut: those reads grow with the number of projects (two calls each, in parallel), add an
// all-projects run route when a server holds hundreds of projects (TD-141).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { allPages, dashboardTab, everyPage, overviewRows, overviewStats, overviewTabs, poolTotals } from '../lib/dashboard.js';
import { projectPath } from '../lib/router.js';
import { activeWords, activity, alerts, countDelta, durText, durationDelta, health, initials, rateDelta, rateText, rateTone, series, trendDays, windowWord, withFigures, WINDOWS } from '../lib/stats.js';
import { zone } from '../lib/time.js';
import { navigate, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Icon } from '../ui/Icon.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { PoolHealth, StatTile, StatTiles, StatTilesSkeleton, TrendChart } from '../ui/Widgets.jsx';
import { HEAD, pill, Reviews, RunList } from './Dashboard.jsx';

const EVERY = 15000;
// LIMIT runs are read from each project for what is in flight; the list shows the newest SHOWN.
const LIMIT = 100;
const SHOWN = 15;
// The bar chart draws the window the toggle names, so the two never disagree on screen.
const dash = <span className="text-ink-2">-</span>;
// What a tile says when its own read failed; the panels below carry the error itself.
const UNREAD = 'Could not be read.';

export default function Overview({ query, session }) {
  const { global, projects: grants } = session.me.effective;
  const reviews = [global, ...Object.values(grants)].some((g) => g['approvals.view']);
  const viewPools = session.can('pools.view');
  const [days, setDays] = useState(WINDOWS[0]);
  // The days are cut in the user's own zone: the one chosen in Preferences, else the browser's.
  // Left to the server they would be UTC days, and "today" would end at the wrong hour.
  const tz = zone() ?? Intl.DateTimeFormat().resolvedOptions().timeZone;
  // The window's figures, one call for the tiles, their sparklines, the bar chart and the project
  // rows. It polls on its own, so switching the window reloads nothing else, and a failure here
  // leaves the projects, the runs and the pools on the screen.
  const stats = usePoll(() => api(`/api/runs/stats?days=${days}&tz=${encodeURIComponent(tz)}`), EVERY, [days, tz]);
  const poll = usePoll(
    async () => {
      const lists = {};
      const runs = [];
      await Promise.all(
        session.projects.map(async (p) => {
          const e = encodeURIComponent(p);
          lists[p] = await allPages(api, `/api/projects/${e}/pipelines`).catch(() => null); // no access: a dash
          if (!lists[p]) return;
          const items = await api(`/api/runs?project=${e}&limit=${LIMIT}`).then((r) => r.items, () => []);
          runs.push(...items);
        }),
      );
      const [approvals, pools] = await Promise.all([
        reviews ? everyPage('/api/approvals?decidable=true').then((d) => d.items, () => []) : [],
        viewPools ? allPages(api, '/api/pools').catch(() => null) : null,
      ]);
      const names = new Map(Object.values(lists).flatMap((l) => l ?? []).map((x) => [x.id, x.name]));
      runs.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
      const rows = overviewRows(session.projects, lists, approvals);
      return {
        rows,
        // overviewStats is read here only for what is in flight right now; every figure over the
        // window comes from GET /api/runs/stats, which is not capped by LIMIT.
        live: overviewStats(runs),
        pipelines: rows.reduce((n, r) => n + r.pipelines, 0),
        approvals: approvals.length,
        failing: rows.reduce((n, r) => n + r.failed, 0),
        pools,
        runs: runs.slice(0, SHOWN).map((r) => ({ ...r, pipeline: names.get(r.pipelineId) ?? '' })),
      };
    },
    EVERY,
    [session.projects.join('\n'), reviews, viewPools],
  );
  const d = poll.data;
  const agents = d?.pools && poolTotals(d.pools);
  const counted = [`${session.projects.length} ${session.projects.length === 1 ? 'project' : 'projects'}`];
  if (d) counted.push(`${d.pipelines} ${d.pipelines === 1 ? 'pipeline' : 'pipelines'}`);
  if (agents) counted.push(`${agents.total} ${agents.total === 1 ? 'agent' : 'agents'}`);
  // The strip: every section in reading order, with the one bubble this screen draws. The tab is
  // the open section's heading, so each card's own heading is left to screen readers (HEAD), which
  // is how a project's Dashboard words the same strip.
  const tabs = overviewTabs({ poll }, { mayReview: reviews });
  const tab = dashboardTab(tabs, query.get('tab'));
  // The first section is the bare /overview, so the switcher's "All projects" and this are one page.
  const show = (id) => navigate(id === tabs[0].id ? '/overview' : `/overview?tab=${id}`, { replace: true });
  return (
    <>
      <PageHeader
        title="Overview"
        description={`${counted.join(', ')}. Projects that need a look come first.`}
        actions={
          // The board offers 24 hours as well; GET /api/runs/stats cuts days, and takes 7 or 30.
          // The negative margin takes back the pill row's own gap, so it sits on the title's line.
          <div className="-mb-3.5">
            <Tabs label="Window" tabs={WINDOWS.map((n) => ({ id: n, label: `${n} days` }))} value={days} onChange={setDays} />
          </div>
        }
      />
      <Alerts failing={d?.failing} waiting={reviews ? d?.approvals : undefined} pools={d?.pools} />
      <Figures stats={stats} poll={poll} days={days} reviews={reviews} agents={agents} />
      <Tabs label="Overview sections" tabs={tabs.map(pill)} value={tab} onChange={show} />
      {tab === 'activity' && (
        <Panel
          className={HEAD}
          title={`Run activity, ${windowWord(days).toLowerCase()}`}
          poll={stats}
          empty={(s) => activity((s.days ?? []).slice(-days)).runs === 0}
          emptyText={`No run was made in the ${windowWord(days).toLowerCase()}.`}
        >
          {/* the window is in the three figures above the chart and in its spoken summary, so
              hiding the heading does not hide which span is drawn (ADR 0060 rule 3) */}
          {(s) => <Activity buckets={s.days} days={days} />}
        </Panel>
      )}
      {tab === 'reviews' && <Reviews className={HEAD} />}
      {tab === 'projects' && (
        <Panel className={HEAD} title="Projects" scroll poll={poll} shape="table" empty={(x) => x.rows.length === 0} emptyText="You can see no project yet.">
          {/* no ?? [] : an answer that has not come back leaves the figures undefined, which says
              nothing about a project, where an empty list would call every one of them quiet */}
          {(x) => (
            <>
              {/* the order is not obvious from the rows, and the hidden heading can no longer
                  carry the note, so it stands at the top of the card instead */}
              <p className="mb-2.5 text-sm text-ink-2">Sorted by what needs a look.</p>
              <Projects rows={withFigures(x.rows, stats.data?.projects)} days={days} />
            </>
          )}
        </Panel>
      )}
      {tab === 'runs' && (
        <Panel className={HEAD} title="Recent runs" scroll poll={poll} empty={(x) => x.runs.length === 0} emptyText="No run has started in any project yet.">
          {(x) => <RunList runs={x.runs} showProject />}
        </Panel>
      )}
      {tab === 'pools' && (
        <Panel
          className={HEAD}
          title="Agent pools"
          scroll
          poll={poll}
          empty={(x) => !x.pools?.length}
          emptyText={viewPools ? 'No agent pool exists yet.' : 'Agent pools show for a user who may view agents.'}
          emptyAction={viewPools ? <a href="/agents">Open agents</a> : null}
        >
          {(x) => <PoolHealth pools={x.pools} />}
        </Panel>
      )}
    </>
  );
}

const CHIP = { bad: 'bg-bad-tint text-bad', wait: 'bg-wait-tint text-wait', warn: 'bg-warn-tint text-warn' };

// Alerts is the row of chips under the heading: the loud things, each with its lamp, because colour
// is never the only signal. Nothing wrong draws no row, and a count the caller cannot read makes no
// claim either way (lib/stats.js alerts).
function Alerts({ failing, waiting, pools }) {
  const list = alerts({ failing, waiting, pools });
  if (list.length === 0) return null;
  return (
    <ul className="mb-[26px] flex flex-wrap gap-2.5" aria-label="What needs a look">
      {list.map((a) => {
        const chip = (
          <span className={`inline-flex min-h-9 items-center gap-2 rounded-full px-3.5 text-sm font-semibold ${CHIP[a.tone]}`}>
            <Icon name={a.lamp} size={14} />
            {a.text}
          </span>
        );
        return <li key={a.key}>{a.href ? <a href={a.href} className="no-underline">{chip}</a> : chip}</li>;
      })}
    </ul>
  );
}

// Figures is the row of stat tiles: three over the window from GET /api/runs/stats, with the change
// against the window before and a sparkline over both windows, and three counters of right now,
// which have no series to draw. Each tile answers from its own read, so one failing leaves the rest
// standing; both failing leaves the row out and the panels below say why.
function Figures({ stats, poll, days, reviews, agents }) {
  // The skeleton stands until both reads have settled, so no tile ever says "could not be read"
  // about one that is still on its way; switching the window settles the stats read again.
  const settled = (p) => p.data !== undefined || p.error;
  if (stats.error && poll.error) return null;
  if (!settled(stats) || !settled(poll)) return <StatTilesSkeleton />;
  const now = stats.data?.current;
  const before = stats.data?.previous;
  const buckets = stats.data?.days ?? [];
  const live = poll.data?.live;
  const over = windowWord(days);
  const runs = now && countDelta(now.runs, before.runs, days);
  const rate = now && rateDelta(now.successRate, before.successRate, days);
  const median = now && durationDelta(now.medianSeconds, before.medianSeconds, days);
  // finished is what a rate was measured over: a canceled run is nobody's failure (rest.md).
  const finished = now ? now.completed - now.canceled : 0;
  return (
    <StatTiles>
      <StatTile
        label="Runs"
        value={now ? now.runs : dash}
        note={now ? `${over}, ${now.failed} failed` : UNREAD}
        delta={runs?.text}
        trend={runs?.trend}
        spark={series(buckets, 'runs', days)}
      />
      <StatTile
        label="Success rate"
        value={now ? rateText(now.successRate) : dash}
        note={now ? (now.successRate == null ? `${over}, nothing completed` : `${over}, ${finished} finished`) : UNREAD}
        tone={now && now.successRate != null && now.successRate < 80 ? 'bad' : undefined}
        delta={rate?.text}
        trend={rate?.trend}
        spark={series(buckets, 'successRate', days)}
        format={rateText}
      />
      <StatTile
        label="Median run time"
        value={now ? durText(now.medianSeconds) : dash}
        note={now ? (now.p95Seconds == null ? `${over}, no run finished` : `95th percentile ${durText(now.p95Seconds)}`) : UNREAD}
        delta={median?.text}
        trend={median?.trend}
        spark={series(buckets, 'medianSeconds', days)}
        format={durText}
      />
      <StatTile label="In progress" value={live ? live.active : dash} note={live ? `${live.running} running, ${live.queued} waiting` : UNREAD} />
      <StatTile
        label="Agents online"
        value={agents ? `${agents.online} of ${agents.total}` : dash}
        note={agents ? (agents.offline ? `${agents.offline} offline` : 'None offline') : 'Needs access to agents'}
        tone={agents?.offline ? 'bad' : undefined}
      />
      <StatTile
        label="Waiting for review"
        value={reviews ? (poll.data ? poll.data.approvals : dash) : dash}
        note={reviews ? (poll.data ? 'Reviews you can decide' : UNREAD) : 'Needs access to approvals'}
        tone={reviews && poll.data?.approvals ? 'wait' : undefined}
      />
    </StatTiles>
  );
}

// Activity is the bar chart's three figures and the chart, both over the window the toggle names,
// so the figures, the bars and the tiles above them never describe different spans.
function Activity({ buckets, days }) {
  const shown = buckets.slice(-days);
  const a = activity(shown);
  const figures = [
    [a.runs, `runs in ${days} days`],
    [a.failed, a.failed === 1 ? 'failed' : 'failed runs'],
    [a.busiest ?? dash, a.busiest ? `busiest day, ${a.busiestRuns} runs` : 'busiest day'],
  ];
  return (
    <>
      {/* the figure above its word, as a list rather than a definition list: the chart's own
          figcaption already names each series, so these are three readings, not three terms */}
      <ul className="mb-3.5 flex flex-wrap gap-x-7 gap-y-2">
        {figures.map(([value, word]) => (
          <li key={word}>
            <b className="block text-xl font-bold tabular-nums">{value}</b>
            <span className="text-xs text-ink-2">{word}</span>
          </li>
        ))}
      </ul>
      <TrendChart days={trendDays(buckets, days)} />
    </>
  );
}

// The fill of a success bar; the percentage stands beside it, so the bar is never the only signal.
const BAR = { ok: 'bg-ok', warn: 'bg-warn', bad: 'bg-bad', idle: 'bg-idle' };

// Projects is one row per project: who it is and how many pipelines it holds, its health, its
// success rate, runs and median over the window, what is in flight, and its newest run. A project
// with no run in the window has no figures at all (lib/stats.js withFigures), and its cells say so
// rather than reading nought runs at nought per cent.
function Projects({ rows, days }) {
  return (
    <Table
      label="Projects"
      head={['Project', 'Health', { label: `Success, ${days} days`, num: true }, { label: 'Runs', num: true }, { label: 'Median', num: true }, 'In flight', 'Latest run']}
    >
      {rows.map((r) => {
        const h = health(r);
        const f = r.figures;
        return (
          <tr key={r.project}>
            <td>
              <span className="flex items-center gap-2.5">
                <span aria-hidden="true" className="inline-flex size-[30px] shrink-0 items-center justify-center rounded-ctl bg-tint text-xs font-bold text-ink-2">
                  {initials(r.project)}
                </span>
                <span className="flex min-w-0 flex-col">
                  <a className="truncate font-semibold" href={projectPath(r.project)}>
                    {r.project}
                  </a>
                  <span className="text-xs text-ink-3">{r.readable ? `${r.pipelines} ${r.pipelines === 1 ? 'pipeline' : 'pipelines'}` : 'No access to its pipelines'}</span>
                </span>
              </span>
            </td>
            <td>
              <Chip lamp={h.lamp}>{h.label}</Chip>
            </td>
            {/* a dash where there is nothing to say (no figures read, or none to read), and
                "No data" only where the project ran and nothing of it completed */}
            <td className="num">
              {f == null ? (
                dash
              ) : f.successRate == null ? (
                <span className="text-ink-2">{rateText(null)}</span>
              ) : (
                <span className="inline-flex items-center justify-end gap-2.5">
                  <span aria-hidden="true" className="hidden h-1.5 w-[86px] overflow-hidden rounded-chip bg-tint sm:block">
                    <span className={`block h-1.5 rounded-chip ${BAR[rateTone(f.successRate)]}`} style={{ width: `${Math.max(2, Math.min(100, f.successRate))}%` }} />
                  </span>
                  <span className="font-semibold">{rateText(f.successRate)}</span>
                </span>
              )}
            </td>
            <td className="num">{f == null ? dash : f.runs}</td>
            <td className="num font-mono text-xs">{f == null ? dash : durText(f.medianSeconds)}</td>
            <td className="text-ink-2">{activeWords(r)}</td>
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
        );
      })}
    </Table>
  );
}
