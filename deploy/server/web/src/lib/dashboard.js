// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the Dashboard (docs/web-ui.md section 3) and the run page's approvals, and the
// list reader every screen uses.
import { span } from './time.js';
import { sameName } from './names.js';
import { path } from './run.js';
import { statusOf } from './status.js';
import { api } from './api.js';

// allPages reads every page of a list route through get (lib/api.js api), 200 items at a time.
export async function allPages(get, path) {
  const items = [];
  let cursor = null;
  do {
    const page = await get(`${path}${path.includes('?') ? '&' : '?'}limit=200${cursor ? '&cursor=' + encodeURIComponent(cursor) : ''}`);
    items.push(...page.items);
    cursor = page.nextCursor;
  } while (cursor);
  return items;
}

// everyPage reads every page of a list route, in the list answer's shape. An AbortSignal is
// forwarded to every page read, so a superseded poll's fan-out cancels (usePoll, lib/api.js).
export const everyPage = (path, signal) => allPages(signal ? (u) => api(u, { signal }) : api, path).then((items) => ({ items, nextCursor: null }));

// seesApprovals is true when a user may view approvals anywhere - globally or in any one project
// (R85). The sidebar badge, the Dashboard and the Overview all gate the one shared approvals poll
// on this, so a user who can decide no approval reads none.
export const seesApprovals = (effective) => [effective.global, ...Object.values(effective.projects)].some((g) => g['approvals.view']);

// firstErrorText reads a failing pipeline's firstError as "stage > job > step: message"; a
// compile failure has no stage, and a job that failed before any step has no step.
export function firstErrorText(e) {
  if (!e) return '';
  const where = path(e.stage, e.job, e.step);
  return where ? `${where}: ${e.message}` : e.message;
}

// expiry is the time left on a pending approval, and soon under one hour (the warning style).
export function expiry(iso, now = Date.now()) {
  const s = (Date.parse(iso) - now) / 1000;
  return { text: s > 0 ? `Expires in ${span(s)}` : 'Expiring now', soon: s < 3600 };
}

// offlineTargets lists each enabled offline agent among the environments' resources once, by name,
// with every environment it is a target of. lists is [{environment, resources}]; a pool resource
// carries the agents of GET .../resources/{id}/agents as poolAgents, each a target of its own.
export function offlineTargets(lists) {
  const byAgent = new Map();
  for (const { environment, resources } of lists) {
    const agents = resources.flatMap((r) => (r.kind === 'pool' ? (r.poolAgents ?? []).map((a) => ({ ...a, agentStatus: a.state })) : [r]));
    for (const r of agents) {
      if (!r.enabled || r.agentStatus !== 'offline') continue;
      if (!byAgent.has(r.agentId)) byAgent.set(r.agentId, { agentId: r.agentId, name: r.name, environments: [] });
      // an agent may be both a resource and in a pool resource of one environment: list it once
      const envs = byAgent.get(r.agentId).environments;
      if (!envs.includes(environment)) envs.push(environment);
    }
  }
  return [...byAgent.values()].sort((a, b) => a.name.localeCompare(b.name));
}

// when reads the time a deployment happened: a deployment job still running has no finishedAt, and
// a cell of GET .../deployments/current may carry either, so the newer of two live builds is judged
// on whichever each one has. An unparseable or missing pair sorts oldest, never newest.
const when = (r) => Date.parse(r?.finishedAt ?? r?.startedAt) || 0;

// deliveryPath is the project's environments as the Delivery path cards of design board 02, in
// promotion order - (position, id), the order the environment list and the deployed grid already
// agree on - each with the build that is live in it, the approval that waits for it, and the words
// of its state.
//
// Three answers meet here and none of them alone is the card. `environments` (GET /api/environments
// for this project) knows the name, the place in the path, the production flag and how many
// deployment targets the environment has, and its lastDeployment is the newest deployment
// *attempt*, which may have failed. `deployments` (GET .../deployments/current) knows what is
// actually live: the server picks that build per pipeline and environment, and the newest of those
// across the pipelines is the environment's live build, which is a different run from the last
// attempt whenever the last attempt failed or halted part way. `approvals` are the pending ones the
// caller may decide, so an environment waiting on somebody else's decision carries no strip here.
//
// The commit message is only shown when the last attempt and the live build are the same run:
// lastDeployment carries a sourceMessage and the live cell does not, and hanging one run's message
// under another run's build number states a fact that is not true. The short SHA always stands, and
// it comes from the live build itself.
export function deliveryPath({ environments = [], deployments, approvals = [], project }) {
  const live = new Map(); // environment name (lower case, as the server compares) -> the live build
  for (const row of deployments?.items ?? []) {
    for (const [name, cell] of Object.entries(row.cells)) {
      if (!cell?.live) continue;
      const key = name.toLowerCase();
      const now = { ...cell.live, pipeline: row.pipeline, pipelineId: row.pipelineId, mixed: cell.mixed };
      if (when(now) >= when(live.get(key))) live.set(key, now);
    }
  }
  return [...environments]
    .sort((a, b) => a.position - b.position || a.id - b.id)
    .map((e) => {
      const build = live.get(e.name.toLowerCase()) ?? null;
      const last = e.lastDeployment ?? null;
      const waiting = approvals.filter((a) => a.environment && sameName(a.environment, e.name) && (!project || sameName(a.project, project)));
      return {
        id: e.id,
        name: e.name,
        production: e.production,
        targets: e.resources,
        live: build,
        // the message belongs to lastDeployment's run, so it only reads under that run's build
        message: build && last && last.runId === build.runId ? last.sourceMessage : null,
        waiting,
        status: pathStatus({ waiting, last, build }),
      };
    });
}

// pathStatus words an environment's state for its chip, loudest first: a decision somebody must
// make, then a deployment still in flight, then a last attempt that failed - which is the one
// reading the live build alone cannot give, because the live build is by definition a deployment
// that succeeded - then targets that disagree, then the quiet case. An environment nothing ever
// deployed to is idle rather than green: it has no history to be healthy about.
function pathStatus({ waiting, last, build }) {
  if (waiting.length > 0) return { lamp: 'held', label: 'Waiting for approval' };
  if (last && last.status !== 'completed') return statusOf(last);
  if (last?.result === 'Failed') return { lamp: 'failed', label: 'Last deploy failed' };
  if (build?.mixed) return { lamp: 'issues', label: 'Targets on different builds' };
  if (build) return { lamp: 'succeeded', label: 'Deployed' };
  return { lamp: 'skipped', label: 'Nothing deployed' };
}

// The Dashboard's six sections, shown one at a time behind a tab strip (docs/web-ui.md section 3).
// Three of them can be in a state that needs a person, and their tab carries that number as a
// bubble, so nothing a closed tab hides goes unnoticed. The other three have nothing to flag: a
// window of ten recent runs has no total worth reading, and a failed run in it is already counted
// by Failing pipelines, an environment waiting on a deploy is not in the deployments answer, and
// Pipeline health reads the window rather than right now, so a figure of it needs no decision.
// Pipeline health sits second rather than first so the bare /p/{project} keeps meaning Recent runs
// and no saved link moves (design board 02, ADR 0060 action 5).
const SECTIONS = [
  { id: 'recent', label: 'Recent runs' },
  { id: 'health', label: 'Pipeline health' },
  { id: 'reviews', label: 'Waiting for your review' },
  { id: 'failing', label: 'Failing pipelines' },
  { id: 'deployed', label: "What's deployed where" },
  { id: 'agents', label: 'Agents' },
];

// bubble is what a section's tab shows beside its label: nothing while its poll loads or when
// nothing needs a person, {count, unit, tone} above zero, and {failed} when the poll failed, which
// is not the same as nothing - a count that could not be read must not read as a quiet section.
// A zero is never shown: a strip of zeroes teaches a reader to stop looking at the numbers. The
// tones are the ones the Overview's alert chips give these same three signals (lib/stats.js).
const bubble = (tab, { data, error }, count, unit, tone) => (error ? { ...tab, failed: true } : data !== undefined && count > 0 ? { ...tab, count, unit, tone } : tab);

// dashboardTabs is the Dashboard's tab strip: every section in reading order, each {id, label} plus
// its bubble. polls are the three {data, error} of usePoll that feed one (a tab cannot count what
// nothing polls, so the Dashboard holds those three itself). mayReview drops the reviews tab for a
// user who can decide no approval anywhere (R85). pools is true when the caller may read every pool
// (GET /api/pools is global, KTD5), which decides the agents number: every offline agent, as the
// Overview's figure counts them, or, without that role, only this project's offline deployment
// targets. The two are never added: a target is an agent of a pool, so the sum counts it twice.
export function dashboardTabs({ reviews, failing, agents }, { mayReview, pools }) {
  const [recent, health, review, failed, deployed, agent] = SECTIONS;
  const offline = agents.data && (pools ? poolTotals(agents.data.pools).offline : agents.data.targets.length);
  return [
    recent,
    health,
    mayReview && bubble(review, reviews, reviews.data?.length, 'waiting', 'wait'),
    bubble(failed, failing, failing.data?.length, 'failing', 'bad'),
    deployed,
    bubble(agent, agents, offline, pools ? 'offline' : 'offline targets', 'warn'),
  ].filter(Boolean);
}

// The all-projects Overview's sections (docs/web-ui.md section 3 "All projects"). It carries the
// same strip as a project's Dashboard, so it uses the same bubble rule and the same reader below.
// Only Agent pools can be in a state that needs a person; the alert chips above the strip already
// report the failing pipelines and the waiting approvals of every project, and repeating either
// as a bubble would count the same thing twice on one screen.
const OVERVIEW_SECTIONS = [
  { id: 'activity', label: 'Run activity' },
  { id: 'reviews', label: 'Waiting for your review' },
  { id: 'projects', label: 'Projects' },
  { id: 'runs', label: 'Recent runs' },
  { id: 'pools', label: 'Agent pools' },
];

// overviewTabs is that strip. poll is the one {data, error} the screen already holds for its chips
// and its figures, which is why Agent pools can bubble at all: a tab cannot count what nothing
// polls, and the pools are in it. mayReview drops the reviews tab for a user who can decide no
// approval anywhere (R85); a user without pools.view reads no pool, so that tab keeps its label
// and no number, and its panel says why.
export function overviewTabs({ poll }, { mayReview }) {
  const [activity, review, projects, runs, agents] = OVERVIEW_SECTIONS;
  const offline = poll.data?.pools && poolTotals(poll.data.pools).offline;
  return [activity, mayReview && review, projects, runs, bubble(agents, poll, offline, 'offline', 'warn')].filter(Boolean);
}

// dashboardTab is the section ?tab= asks for, or the first one when it names none, an unknown one,
// or one this caller does not get (an old link to the reviews tab without approvals.view). It
// reads the tabs it is given, so both strips land on their own first section.
export const dashboardTab = (tabs, want) => (tabs.some((t) => t.id === want) ? want : tabs[0].id);

const STATUS = {
  pending: ['Pending approval', 'held'],
  approved: ['Approved', 'succeeded'],
  rejected: ['Rejected', 'failed'],
  expired: ['Expired', 'skipped'],
  canceled: ['Canceled', 'canceled'],
};

// approvalStatus is an approval's label and lamp (an Icon name).
export function approvalStatus(status) {
  const [label, lamp] = STATUS[status] ?? [status, 'unknown'];
  return { label, lamp };
}

// approvalWords names an approval's parts: a ManualPause@1 step's is a pause that a user resumes,
// any other an approval that a user approves. Both are decided through the approve route.
export function approvalWords(a) {
  if (a.task === 'ManualPause') return { title: 'Pause', waiting: 'Paused', approve: 'Resume', approved: 'Resumed' };
  return { title: 'Approval', waiting: `Waiting for approval, ${a.approvals} of ${a.minApprovals}`, approve: 'Approve', approved: 'Approved' };
}

// overviewRows folds the pipelines of each project (null when the caller cannot read them) and the
// approvals the caller may decide into one row per project for the all-projects Dashboard: how
// many pipelines, how many whose newest run failed, how many runs are in progress or queued, how
// many reviews wait, and the newest run. Projects with failures come first, then those with
// reviews waiting, then by name.
export function overviewRows(projects, lists, approvals) {
  const waiting = new Map();
  for (const a of approvals) waiting.set(a.project, (waiting.get(a.project) ?? 0) + 1);
  const when = (r) => Date.parse(r.finishedAt ?? r.startedAt ?? r.createdAt) || 0;
  const rows = projects.map((project) => {
    const list = lists[project];
    const runs = (list ?? []).map((p) => p.lastRun).filter(Boolean);
    return {
      project,
      readable: list != null,
      pipelines: list?.length ?? 0,
      failed: runs.filter((r) => r.status === 'completed' && r.result === 'Failed').length,
      active: runs.filter((r) => r.status !== 'completed').length,
      waiting: waiting.get(project) ?? 0,
      last: runs.sort((a, b) => when(b) - when(a))[0] ?? null,
    };
  });
  return rows.sort((a, b) => b.failed - a.failed || b.waiting - a.waiting || a.project.localeCompare(b.project, undefined, { sensitivity: 'base' }));
}

const TREND_DAYS = 7;

// median is the middle of xs (the mean of the two middle ones for an even count), null for none.
export function median(xs) {
  if (xs.length === 0) return null;
  const s = [...xs].sort((a, b) => a - b);
  const m = s.length >> 1;
  return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2;
}

// dayStart is local midnight of the day t falls in; days step by calendar day, so a day with a
// clock change is still one bucket.
const dayStart = (t, add = 0) => {
  const d = new Date(t);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + add).getTime();
};

// overviewStats folds runs (the list route's items, any projects) into the figures of the
// all-projects Dashboard: runs created today and how many of those failed; over the last TREND_DAYS
// days the success rate (Succeeded or SucceededWithIssues of the runs that Succeeded, had issues or
// Failed; a canceled or skipped run is neither), the median time in seconds of those runs, and one bucket per
// day, oldest first, counting ok, failed and other runs; and right now the runs in progress, how
// many of them are running and how many queued or waiting. rate and median are null with nothing to
// measure.
export function overviewStats(runs, now = Date.now()) {
  const today = dayStart(now);
  const first = dayStart(now, -(TREND_DAYS - 1));
  const daily = Array.from({ length: TREND_DAYS }, (_, i) => ({ at: dayStart(first, i), ok: 0, failed: 0, other: 0 }));
  const seconds = [];
  let todayRuns = 0;
  let todayFailed = 0;
  let active = 0;
  let running = 0;
  for (const r of runs) {
    if (r.status !== 'completed') {
      active++;
      if (r.status === 'running' && !r.waitingReason) running++;
    }
    const made = Date.parse(r.createdAt);
    if (!(made >= first)) continue;
    const bucket = daily.findLast((d) => d.at <= made); // a run made after now (clock skew) lands today
    const good = r.status === 'completed' && (r.result === 'Succeeded' || r.result === 'SucceededWithIssues');
    const bad = r.status === 'completed' && r.result === 'Failed';
    bucket[good ? 'ok' : bad ? 'failed' : 'other']++;
    if (made >= today) {
      todayRuns++;
      if (bad) todayFailed++;
    }
    const took = (Date.parse(r.finishedAt) - Date.parse(r.startedAt)) / 1000;
    if ((good || bad) && took >= 0) seconds.push(took); // a canceled run's time says nothing about the pipeline
  }
  const ok = daily.reduce((n, d) => n + d.ok, 0);
  const failed = daily.reduce((n, d) => n + d.failed, 0);
  return {
    today: todayRuns,
    todayFailed,
    rate: ok + failed ? ok / (ok + failed) : null,
    finished: ok + failed,
    median: median(seconds),
    active,
    running,
    queued: active - running,
    daily,
  };
}

// windowCapped is true when a run list read newest first with the given limit stops inside the
// trend window: it came back full and its oldest run is still within TREND_DAYS days, so older
// runs of that window were not read.
export function windowCapped(items, limit, now = Date.now()) {
  if (items.length < limit) return false;
  return Date.parse(items[items.length - 1].createdAt) >= dayStart(now, -(TREND_DAYS - 1));
}

// poolTotals adds up the agents of pools ({agents: {idle, busy, offline, disabled}}); online is
// idle plus busy, and total counts every agent.
export function poolTotals(pools) {
  const t = { idle: 0, busy: 0, offline: 0, disabled: 0 };
  for (const p of pools) for (const k of Object.keys(t)) t[k] += p.agents?.[k] ?? 0;
  return { ...t, online: t.idle + t.busy, total: t.idle + t.busy + t.offline + t.disabled };
}
