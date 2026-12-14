// SPDX-License-Identifier: Apache-2.0
//
// Dashboard: what is failing, what waits for the user's review, what is deployed where, and
// whether the agents can take work (docs/web-ui.md section 3, design board 02-project).
//
// Three regions stand above the strip, because they are the screen's answer to "how is this
// project" and a reader should not have to open a tab to get it: the project's own header with the
// one chip of what needs a person and the window toggle; the five key figures of that window; and
// the delivery path, one card per environment in promotion order with the build that is live in it.
// Everything on them obeys ADR 0060: one span, named by the toggle, and no sparkline, chart or
// panel heading quietly covering more days than the value beside it.
//
// The six sections below are one strip of tabs over one open section, which gets the whole canvas.
// The strip is the screen's summary line, not its chrome: each tab that can be in a state needing
// a person bubbles that number (approvals waiting, failing pipelines, offline agents), so nothing
// a closed tab hides goes unnoticed. Those three polls live here, because a tab cannot count what
// nothing polls, and so do the two the always-visible regions read; Recent runs and What's
// deployed where carry nothing to bubble and poll inside their own section, which is mounted only
// while it is open, and Pipeline health needs no poll at all because it reads the window answer
// the key figures already hold. Each region still loads, fails and empties on its own (KTD4): one
// failed call marks its tab and fills its card, and leaves the strip and the others standing.
// The open tab is in the address as ?tab=, replaced rather than pushed, so a reload or a shared
// link keeps it while six tab clicks do not fill the back button. Props: the route table in app.jsx.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { allPages, dashboardTab, dashboardTabs, deliveryPath, expiry, firstErrorText, offlineTargets, seesApprovals } from '../lib/dashboard.js';
import { runTitle } from '../lib/pipelines.js';
import { projectPath } from '../lib/router.js';
import { shortBranch } from '../lib/run.js';
import { countDelta, durationDelta, durText, failureBars, initials, projectChip, rateDelta, rateText, rateTone, runTimes, series, windowWord, WINDOWS } from '../lib/stats.js';
import { zone } from '../lib/time.js';
import { navigate, useApprovals, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { DeployedGrid } from '../ui/DeployedGrid.jsx';
import { Icon } from '../ui/Icon.jsx';
import { H1 } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { RunTimeChart } from '../ui/Spark.jsx';
import { Status } from '../ui/Status.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { ROW, RULE, Table } from '../ui/Table.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { StatTile, StatTiles, StatTilesSkeleton } from '../ui/Widgets.jsx';

const EVERY = 15000;
// The fill of a success rate, graded at the board's 90 and 80 marks (lib/stats.js rateTone).
const RATE = { ok: 'text-ok', warn: 'text-warn', bad: 'text-bad', idle: 'text-ink-2' };

// The tab is the open section's heading, so the card's own heading is left to screen readers: it
// still names the region (Panel's aria-labelledby) and carries its count, and it takes no room.
export const HEAD = '[&>header]:sr-only';

export default function Dashboard({ project, query, session }) {
  const p = encodeURIComponent(project);
  const pipelinesLink = <a href={projectPath(project, '/pipelines')}>Open pipelines</a>;
  // As the sidebar's count: the reviews tab shows for a user who may view approvals in any project (R85).
  const mayReview = seesApprovals(session.me.effective);
  const pools = session.can('pools.view');
  // The delivery path needs the environment list, which is its own permission (as the run page's
  // Review panel reads it); without it the card says so rather than filling with a refusal.
  const mayEnvs = session.can('environments.view', project);
  const [days, setDays] = useState(WINDOWS[0]);
  // The window is cut in the user's own zone: the one chosen in Preferences, else the browser's.
  // Left to the server the days would be UTC days, and "today" would end at the wrong hour.
  const tz = zone() ?? Intl.DateTimeFormat().resolvedOptions().timeZone;
  // the approvals the user can decide come from the one shared poll (P5), not a poll of our own
  const reviews = useApprovals();
  const failing = usePoll(async () => (await api(`/api/projects/${p}/pipelines?failing=true`)).items, EVERY, [project]);
  const agents = usePoll(
    // Pool counts need a global role, because GET /api/pools is global (KTD5); offline targets come
    // from this project's environments, so every role sees them.
    async (signal) => {
      const get = (u) => api(u, { signal });
      const envs = (await allPages(get, '/api/environments')).filter((e) => e.project === project);
      const [list, lists] = await Promise.all([
        pools ? allPages(get, '/api/pools') : [],
        Promise.all(
          envs.map(async (e) => {
            const resources = await allPages(get, `/api/environments/${e.id}/resources`);
            // A pool resource's agents are read only when some are offline, so a healthy pool costs nothing;
            // one removed since the resources read lists none until the next poll.
            for (const r of resources) {
              if (r.kind === 'pool' && r.onlineAgents < r.agents)
                r.poolAgents = (await get(`/api/environments/${e.id}/resources/${r.id}/agents`).catch(() => ({ items: [] }))).items;
            }
            return { environment: e, resources };
          }),
        ),
      ]);
      return { pools: list, targets: offlineTargets(lists) };
    },
    EVERY,
    [project, pools],
  );
  // One call for the window: the five figures and their sparklines, the pipeline health table, the
  // run-time chart and the failure bars all read it, so the toggle moves every one of them at once
  // and none can end up describing a different span (ADR 0060). It polls on its own, so switching
  // the window reloads nothing else and a failure here leaves the rest of the screen standing.
  const stats = usePoll(() => api(`/api/runs/stats?project=${p}&days=${days}&tz=${encodeURIComponent(tz)}`), EVERY, [project, days, tz]);
  // The delivery path's own read. It repeats the environment list the agents poll also reads, which
  // is two cheap reads rather than one region's failure taking the other's card down with it. The
  // pipeline count rides along because the header's line counts the same project with it, and a
  // count assembled from two polls could show one of them stale.
  const delivery = usePoll(
    async () => {
      const [environments, deployments, pipelines] = await Promise.all([
        mayEnvs ? allPages(api, `/api/environments?project=${p}`) : [],
        api(`/api/projects/${p}/deployments/current`),
        allPages(api, `/api/projects/${p}/pipelines`),
      ]);
      return { environments, deployments, pipelines: pipelines.length };
    },
    EVERY,
    [project, mayEnvs],
  );
  const tabs = dashboardTabs({ reviews, failing, agents }, { mayReview, pools });
  const tab = dashboardTab(tabs, query.get('tab'));
  // The first section is the bare address, so the sidebar's Dashboard link and this one are one page.
  const show = (id) => navigate(projectPath(project, id === tabs[0].id ? '' : `?tab=${id}`), { replace: true });
  return (
    <>
      <ProjectHeader
        project={project}
        // mayReview decides whether approvals are readable at all: null is "nothing to read here",
        // undefined is "not read yet", and the chip must not confuse the two (lib/stats.js).
        chip={projectChip({ failing: failing.data?.length, waiting: mayReview ? reviews.data?.length : null, failed: Boolean(failing.error || (mayReview && reviews.error)) })}
        counts={delivery.data}
        days={days}
        onWindow={setDays}
      />
      <Figures stats={stats} days={days} production={delivery.data?.environments.filter((e) => e.production).length} />
      <Delivery poll={delivery} approvals={reviews.data ?? []} project={project} mayEnvs={mayEnvs} />
      <Tabs label="Dashboard sections" tabs={tabs.map(pill)} value={tab} onChange={show} />
      {tab === 'recent' && <Recent p={p} project={project} link={session.can('runs.queue', project) && pipelinesLink} />}
      {tab === 'health' && <Health poll={stats} days={days} project={project} />}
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

export const pill = (t) => ({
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

// ProjectHeader is the board's project block: the monogram, the project's name as the screen's one
// h1 - the sidebar already says Dashboard, and the name is what a reader needs to know they are on
// the right project - the chip of what needs a person, a line of what the project holds, the way
// into its pipelines, and the window toggle every figure below follows.
//
// The board's line carried a description, a pipeline count, a repository and a default branch. A
// project in this app is an id, a name and a time of creation: it has no description, no
// repository and no default branch, those belong to each pipeline, so three quarters of that line
// would have to be invented. What is left is true and still worth reading:
// how many pipelines and how many environments the project holds. The line waits for the counts
// rather than guessing at them, so it appears once, filled, instead of counting up from nothing.
function ProjectHeader({ project, chip, counts, days, onWindow }) {
  const of = (n, word) => `${n} ${n === 1 ? word : `${word}s`}`;
  return (
    <header className="mb-4 flex flex-wrap items-end justify-between gap-4">
      <div className="flex min-w-0 flex-[1_1_420px] items-start gap-3">
        {/* the monogram is decoration: the name it abbreviates is the h1 right beside it */}
        <span aria-hidden="true" className="inline-flex size-10 shrink-0 items-center justify-center rounded-panel bg-brand text-sm font-bold text-on-ink">
          {initials(project)}
        </span>
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            <h1 className={H1}>{project}</h1>
            <Chip lamp={chip.lamp}>{chip.label}</Chip>
          </div>
          {counts && (
            <p className="mt-1.5 text-ink-2">
              {of(counts.pipelines, 'pipeline')}, {of(counts.environments.length, 'environment')}
            </p>
          )}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <a className="button" href={projectPath(project, '/pipelines')}>
          Open pipelines
        </a>
        {/* the negative margin takes back the pill row's own gap, so it sits on the title's line */}
        <div className="-mb-3.5">
          <Tabs label="Window" tabs={WINDOWS.map((n) => ({ id: n, label: `${n} days` }))} value={days} onChange={onWindow} />
        </div>
      </div>
    </header>
  );
}

// Figures is the board's five key figures of the window, each with the change against the window
// before and the shape of it. Every sparkline is sliced to the window its value and note name
// (ADR 0060 rule 1), and every delta against a window in which nothing ran says there is nothing
// to compare rather than reporting growth from one reading (rule 2, lib/stats.js countDelta).
//
// A null is never a zero: no completed run is not a nought per cent success rate, no finished run
// is not a run that took no time, and no fixed failure is not an instant fix. lib/stats.js reads
// each of them as "No data" and the note says which of the two it is.
function Figures({ stats, days, production }) {
  // A later failure keeps the figures it already has, as usePoll keeps the data: a row that empties
  // every fifteen seconds on a flaky connection is less use than one reading slightly behind.
  if (stats.error && stats.data === undefined)
    return (
      <div className={`mb-[34px] ${RULE}`}>
        <p className="text-bad" role="alert">
          {stats.error.message}
        </p>
      </div>
    );
  if (stats.data === undefined) return <StatTilesSkeleton cols={5} />;
  const { current: now, previous: before, days: buckets } = stats.data;
  const over = windowWord(days);
  const runs = countDelta(now.runs, before.runs, days);
  const rate = rateDelta(now.successRate, before.successRate, days);
  const median = durationDelta(now.medianSeconds, before.medianSeconds, days);
  const deploys = countDelta(now.deploys, before.deploys, days);
  const fix = durationDelta(now.timeToFixSeconds, before.timeToFixSeconds, days);
  // finished is what a rate was measured over: a canceled run is nobody's failure (rest.md).
  const finished = now.completed - now.canceled;
  return (
    <StatTiles cols={5}>
      <StatTile label="Runs" value={now.runs} note={`${over}, ${now.failed} failed`} delta={runs?.text} trend={runs?.trend} spark={series(buckets, 'runs', days)} />
      <StatTile
        label="Success rate"
        value={rateText(now.successRate)}
        note={now.successRate == null ? `${over}, nothing completed` : `${over}, ${finished} finished`}
        tone={now.successRate != null && now.successRate < 80 ? 'bad' : undefined}
        delta={rate?.text}
        trend={rate?.trend}
        spark={series(buckets, 'successRate', days)}
        format={rateText}
      />
      <StatTile
        label="Median run time"
        value={durText(now.medianSeconds)}
        note={now.p95Seconds == null ? `${over}, no run finished` : `95th percentile ${durText(now.p95Seconds)}`}
        delta={median?.text}
        trend={median?.trend}
        spark={series(buckets, 'medianSeconds', days)}
        format={durText}
      />
      <StatTile
        label="Production deploys"
        value={now.deploys}
        // The figure follows the production flag on an environment, not its name, so a project
        // that has flagged none deploys nowhere production by definition. Saying so stops that
        // nought posing as a measurement of a release that did not happen.
        note={production === 0 ? 'No environment is marked production' : over}
        delta={deploys?.text}
        trend={deploys?.trend}
        spark={series(buckets, 'deploys', days)}
      />
      <StatTile
        label="Time to fix a failure"
        value={durText(now.timeToFixSeconds)}
        note={now.timeToFixSeconds == null ? `${over}, no failure was fixed` : `median, ${over.toLowerCase()}`}
        delta={fix?.text}
        trend={fix?.trend}
        spark={series(buckets, 'timeToFixSeconds', days)}
        format={durText}
      />
    </StatTiles>
  );
}

// Delivery is the board's delivery path: one card per environment in promotion order, inside the
// one card the panel draws. What is live in an environment, what waits for a decision on it and
// what the last attempt did are three different facts, and lib/dashboard.js deliveryPath keeps
// them apart; this only words them.
function Delivery({ poll, approvals, project, mayEnvs }) {
  return (
    <Panel
      className="mb-[34px]"
      title="Delivery path"
      actions={<a href={projectPath(project, '/environments')}>Environments</a>}
      poll={poll}
      empty={(d) => d.environments.length === 0}
      emptyText={mayEnvs ? 'This project has no environment yet, so nothing deploys anywhere.' : 'The delivery path shows for a user who may view environments.'}
      emptyAction={mayEnvs ? <a href={projectPath(project, '/environments')}>Open environments</a> : null}
    >
      {(d) => <PathCards cards={deliveryPath({ environments: d.environments, deployments: d.deployments, approvals, project })} project={project} />}
    </Panel>
  );
}

function PathCards({ cards, project }) {
  return (
    <ul className="grid items-start gap-3.5 sm:grid-cols-2 lg:grid-cols-3" aria-label="Environments in promotion order">
      {cards.map((c) => (
        <li key={c.id} className="flex min-w-0 flex-col gap-2 rounded-panel border border-rule p-3.5">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="min-w-0 flex-1 text-[14.5px] font-bold">
              <a className="no-underline hover:underline" href={projectPath(project, `/environments/${c.id}`)}>
                {c.name}
              </a>
            </h3>
            <Chip lamp={c.status.lamp}>{c.status.label}</Chip>
          </div>
          {c.live ? (
            <>
              {/* the build number, not a version tag: this app pins no versions to a run (TD-126) */}
              <p className="flex flex-wrap items-baseline gap-x-2">
                <a className="font-mono text-base font-semibold no-underline hover:underline" href={`/runs/${c.live.runId}`}>
                  {c.live.buildNumber}
                </a>
                <span className="min-w-0 truncate text-sm text-ink-2">{c.live.pipeline}</span>
              </p>
              <p className="text-sm break-words text-ink-2">
                <span className="font-mono text-xs">{c.live.sourceSha.slice(0, 7)}</span>
                {c.message && ` ${c.message}`}
              </p>
            </>
          ) : (
            <p className="text-sm text-ink-2">No build is live here.</p>
          )}
          <p className="flex flex-wrap gap-x-3.5 gap-y-1 text-xs text-ink-3">
            {c.live?.requestedBy && <span>by {c.live.requestedBy}</span>}
            {c.live && (
              <span>
                <Time iso={c.live.finishedAt ?? c.live.startedAt} />
              </span>
            )}
            <span>
              {c.targets} {c.targets === 1 ? 'target' : 'targets'}
            </span>
            {c.production && <span>production</span>}
          </p>
          {/* the tinted strip only shows for an approval this user may decide, so the buttons are
              never offered to somebody who would be refused; the decision itself is made on the run
              page, which holds the comment box, the eligibility reason and the refusal (R85) */}
          {c.waiting.map((a) => {
            const left = expiry(a.expiresAt);
            return (
              <div key={a.id} className="mt-0.5 rounded-ctl bg-wait-tint p-2.5">
                <p className="text-sm">
                  <strong className="font-semibold text-wait">
                    {a.pipeline} {a.buildNumber}
                  </strong>{' '}
                  waits for your decision at stage {a.stage}. {left.text}.
                </p>
                {/* the card is a third of a row wide, so the two ways on get their own line rather
                    than wrapping one word at a time beside the sentence */}
                <p className="mt-2 flex flex-wrap gap-2">
                  <a className="button" href={`/runs/${a.runId}`} aria-label={`Approve ${a.pipeline} ${a.buildNumber} on its run page`}>
                    Approve
                  </a>
                  <a className="button" href={projectPath(project, `/environments/${c.id}`)} aria-label={`Review the ${c.name} environment`}>
                    Review
                  </a>
                </p>
              </div>
            );
          })}
        </li>
      ))}
    </ul>
  );
}

// Health is the Pipeline health tab: the board's three analytical panels, all three reading the
// window the toggle names from the one stats call, so no heading, axis or column can describe a
// different span (ADR 0060 rule 3). The window is in the column headers rather than in the panel's
// heading, because the tab is that heading and the strip has no room for a date range.
function Health({ poll, days, project }) {
  const over = windowWord(days).toLowerCase();
  return (
    <>
      <Panel
        className={HEAD}
        title="Pipeline health"
        scroll
        poll={poll}
        shape="table"
        empty={(s) => s.pipelines.length === 0}
        emptyText={`No pipeline of this project ran in the ${over}.`}
      >
        {(s) => <PipelineHealth rows={s.pipelines} days={days} project={project} />}
      </Panel>
      <div className="mt-[34px] grid items-start gap-[34px] lg:grid-cols-[minmax(0,1.65fr)_minmax(0,1fr)] lg:gap-11">
        <Panel title={`Run time, ${over}`} poll={poll} empty={(s) => runTimes(s.days, days).every((p) => p.median == null && p.p95 == null)} emptyText={`No run finished in the ${over}.`}>
          {(s) => <RunTimeChart points={runTimes(s.days, days)} format={durText} />}
        </Panel>
        <Panel title={`Where runs fail, ${over}`} poll={poll} empty={(s) => failureBars(s.failures).length === 0} emptyText={`No run failed in the ${over}.`}>
          {(s) => <FailureBars rows={failureBars(s.failures)} />}
        </Panel>
      </div>
    </>
  );
}

// PipelineHealth is the board's table: every pipeline that ran in the window, with its runs as
// lamps oldest left, its success rate graded at 90 and 80, and its median. The lamps are the same
// Status lamps the rest of the app uses, each with its own shape and its own hover and spoken
// label, so a reader who sees no colour still reads the strip. The rate carries how many runs it
// was measured over: 100% of one run and 100% of forty are not the same claim.
function PipelineHealth({ rows, days, project }) {
  return (
    <Table
      label="Pipeline health"
      head={['Pipeline', 'Runs, oldest left', { label: `Success, ${days} days`, num: true }, { label: 'Median', num: true }, { label: 'Last run', num: true }]}
    >
      {rows.map((r) => (
        <tr key={r.id}>
          <td>
            <a className="font-semibold" href={projectPath(project, `/pipelines/${r.id}`)}>
              {r.name}
            </a>
            {r.folder && <span className="block text-xs text-ink-3">{r.folder}</span>}
          </td>
          <td>
            <span className="inline-flex flex-wrap items-center gap-[3px]">
              {r.runs.map((run, i) => (
                <Status key={i} status={run.status} result={run.result} reason={run.waitingReason} compact size={13} />
              ))}
            </span>
          </td>
          <td className="num">
            <span className={`font-semibold ${RATE[rateTone(r.successRate)]}`}>{rateText(r.successRate)}</span>
            <span className="block text-xs text-ink-2">{r.judged === 0 ? 'none finished' : `${r.judged} finished`}</span>
          </td>
          <td className="num font-mono text-xs">{durText(r.medianSeconds)}</td>
          <td className="num text-ink-2">
            <Time iso={r.lastRunAt} />
          </td>
        </tr>
      ))}
    </Table>
  );
}

// FailureBars is the board's bar rows: where in the project's pipelines the window's failures
// happened, worst first. The count stands in words beside every bar, so the bar is a comparison
// and never the reading itself, and a failure the server recorded no reason for shows none rather
// than an empty quotation.
function FailureBars({ rows }) {
  return (
    <ul>
      {rows.map((f) => (
        <li key={f.key} className="border-b border-rule py-3">
          <p className="flex flex-wrap items-baseline gap-x-3.5">
            <span className="min-w-0 flex-1 font-semibold break-words">{f.name}</span>
            <span className="text-sm whitespace-nowrap text-ink-2 tabular-nums">
              {f.failures} {f.failures === 1 ? 'failure' : 'failures'}
            </span>
          </p>
          <span aria-hidden="true" className="mt-1.5 block h-1.5 overflow-hidden rounded-chip bg-tint">
            <span className="block h-1.5 rounded-chip bg-bad" style={{ width: `${f.share}%` }} />
          </span>
          {f.reason && <p className="mt-1.5 text-xs text-ink-2">{f.reason}</p>}
        </li>
      ))}
    </ul>
  );
}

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
// as the server sends them, each linking to its run page, where it is decided (R85). It reads the
// one shared approvals poll (P5), the same the sidebar badge and the Dashboard chip read, rather
// than polling the route a third time.
export function Reviews({ className }) {
  return <ReviewPanel poll={useApprovals()} className={className} />;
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
