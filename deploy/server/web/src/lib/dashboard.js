// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the Dashboard (docs/web-ui.md section 3) and the run page's approvals, and the
// list reader every screen uses.
import { span } from './time.js';
import { path } from './run.js';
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

// everyPage reads every page of a list route, in the list answer's shape.
export const everyPage = (path) => allPages(api, path).then((items) => ({ items, nextCursor: null }));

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
// with every environment it is a target of. lists is [{environment, resources}].
export function offlineTargets(lists) {
  const byAgent = new Map();
  for (const { environment, resources } of lists) {
    for (const r of resources) {
      if (!r.enabled || r.agentStatus !== 'offline') continue;
      if (!byAgent.has(r.agentId)) byAgent.set(r.agentId, { agentId: r.agentId, name: r.name, environments: [] });
      byAgent.get(r.agentId).environments.push(environment);
    }
  }
  return [...byAgent.values()].sort((a, b) => a.name.localeCompare(b.name));
}

// The Dashboard's five sections, shown one at a time behind a tab strip (docs/web-ui.md section 3).
// Three of them can be in a state that needs a person, and their tab carries that number as a
// bubble, so nothing a closed tab hides goes unnoticed. The other two have nothing to flag: a
// window of ten recent runs has no total worth reading, and a failed run in it is already counted
// by Failing pipelines, while an environment waiting on a deploy is not in the deployments answer.
const SECTIONS = [
  { id: 'recent', label: 'Recent runs' },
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
  const [recent, review, failed, deployed, agent] = SECTIONS;
  const offline = agents.data && (pools ? poolTotals(agents.data.pools).offline : agents.data.targets.length);
  return [
    recent,
    mayReview && bubble(review, reviews, reviews.data?.length, 'waiting', 'wait'),
    bubble(failed, failing, failing.data?.length, 'failing', 'bad'),
    deployed,
    bubble(agent, agents, offline, pools ? 'offline' : 'offline targets', 'warn'),
  ].filter(Boolean);
}

// dashboardTab is the section ?tab= asks for, or Recent runs when it names none, an unknown one, or
// one this caller does not get (an old link to the reviews tab without approvals.view).
export const dashboardTab = (tabs, want) => (tabs.some((t) => t.id === want) ? want : SECTIONS[0].id);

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

export const TREND_DAYS = 7;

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
