// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the run page (docs/web-ui.md section 6): the track's columns and line styles,
// the stage cards' lines, the approvals banner, the Redeploy rule, error issues and the log line
// they open, and the VM dispatch grid.
import { lineKind, parseCursor } from './logs.js';
import { settings } from './prefs.js';
import { clockOpts, zone } from './time.js';

// stageColumns lays plan stages out in dependsOn columns: a stage sits one column past its
// deepest dependency, and each column keeps plan order. The compiler refuses cycles.
export function stageColumns(stages) {
  const byName = new Map(stages.map((s) => [s.name.toLowerCase(), s]));
  const depth = new Map();
  const col = (s) => {
    if (!depth.has(s)) {
      const deps = (s.dependsOn ?? []).map((n) => byName.get(n.toLowerCase())).filter(Boolean);
      depth.set(s, deps.length ? Math.max(...deps.map(col)) + 1 : 0);
    }
    return depth.get(s);
  };
  const cols = [];
  for (const s of stages) (cols[col(s)] ??= []).push(s);
  return cols;
}

const PASSED = new Set(['Succeeded', 'SucceededWithIssues']);

// track is how the drawn line meets a stage: into it solid when the stage was reached ('ran') or
// dashed ('ahead'), and out of it solid after a pass, dashed while it is not done, or 'stop' at a
// failure or cancel.
export function track(stage) {
  const done = stage.status === 'completed';
  const reached = done ? stage.result !== 'Skipped' : stage.status === 'running' || stage.status === 'waiting';
  const out = !done || stage.result === 'Skipped' ? 'ahead' : PASSED.has(stage.result) ? 'ran' : 'stop';
  return { into: reached ? 'ran' : 'ahead', out };
}

// edgeTone is the look of an edge into a stage: live into one running, bad into one that failed, ok
// into any other that was reached, a dashed rule into one that was not (plan U8).
export function edgeTone(stage) {
  if (track(stage).into !== 'ran') return { kind: 'rule', dashed: true };
  if (stage.status === 'running') return { kind: 'live', dashed: false };
  if (stage.status === 'completed' && stage.result === 'Failed') return { kind: 'bad', dashed: false };
  return { kind: 'ok', dashed: false };
}

// path joins stage, job and step names as "a > b > c", leaving out empty parts and the implicit
// __default stage and job that a pipeline without stages or jobs gets.
export const path = (...parts) => parts.filter((p) => p && p !== '__default').join(' > ');

// named shows the implicit __default stage or job of a pipeline without stages or jobs as "Default".
export const named = (name) => (name === '__default' ? 'Default' : name);

export const jobName = (j) => (j.instance ? `${named(j.name)} (${j.instance})` : named(j.name));

// errorIssues lists the timeline's error issues as {where, message}, with dispatchId and seq when a
// step reported it (its log can open), in timeline order.
export function errorIssues(timeline) {
  const out = [];
  for (const s of timeline.stages) {
    for (const j of s.jobs) {
      for (const d of j.dispatches) {
        for (const step of d.steps) {
          for (const i of step.issues ?? []) {
            if (i.type === 'error') out.push({ where: path(s.name, jobName(j), step.name), message: i.message, dispatchId: d.id, seq: step.seq });
          }
        }
      }
      for (const i of j.issues ?? []) if (i.type === 'error') out.push({ where: path(s.name, jobName(j)), message: i.message });
    }
  }
  return out;
}

const id = (l) => `${l.stepSeq}:${l.lineNo}`;

// targetLine is the id of the line a selection opens at: a step's first line, or for an error
// issue (which has no log position, KTD6) the step's first ##[error] line holding the message,
// else its first ##[error] line, else its last line. undefined: more lines are needed (complete
// is false while later pages or stream lines may still hold the step); null: the step has none.
export function targetLine(lines, { seq, message }, complete) {
  const mine = lines.filter((l) => l.stepSeq === seq);
  complete ||= lines.some((l) => l.stepSeq > seq);
  if (message == null) return mine.length ? id(mine[0]) : complete ? null : undefined;
  const errors = mine.filter((l) => lineKind(l.text).kind === 'error');
  const hit = errors.find((l) => lineKind(l.text).text.includes(message));
  if (hit) return id(hit);
  if (!complete) return undefined;
  const at = errors[0] ?? mine.at(-1);
  return at ? id(at) : null;
}

// after tells whether event id a comes after b (null: nothing received yet), so no line shows twice.
export function after(a, b) {
  if (b == null) return true;
  const x = parseCursor(a);
  const y = parseCursor(b);
  return x.step > y.step || (x.step === y.step && x.line > y.line);
}

// dispatchGrid groups a VM deployment's dispatches into batches of targets, with the on_failure
// and on_success dispatches under their target; null when the job has no VM targets.
export function dispatchGrid(dispatches) {
  if (!dispatches.some((d) => d.batchNo)) return null;
  const batches = new Map();
  const cells = new Map();
  const cell = (d) => {
    if (!batches.has(d.batchNo)) batches.set(d.batchNo, { batchNo: d.batchNo, targets: [] });
    const c = { resource: d.resource, dispatches: [] };
    batches.get(d.batchNo).targets.push(c);
    cells.set(d.resource, c);
    return c;
  };
  for (const d of dispatches) if (d.hook === 'lifecycle') (cells.get(d.resource) ?? cell(d)).dispatches.push(d);
  for (const d of dispatches) if (d.hook !== 'lifecycle') (cells.get(d.resource) ?? cell(d)).dispatches.push(d);
  return [...batches.values()].sort((a, b) => a.batchNo - b.batchNo);
}

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'];

// bytes reads a size in binary units: "512 B", "46.0 MB".
export function bytes(n) {
  const i = Math.min(UNITS.length - 1, n > 0 ? Math.floor(Math.log(n) / Math.log(1024)) : 0);
  return i === 0 ? `${n} B` : `${(n / 1024 ** i).toFixed(1)} ${UNITS[i]}`;
}

// shortBranch drops refs/heads/ from a branch ref.
export const shortBranch = (ref) => ref.replace(/^refs\/heads\//, '');

// autoPick is the log the run page opens before the user picks one: the running dispatch at its
// running step, else the first failed step.
export function autoPick(timeline) {
  const ds = timeline.stages.flatMap((s) => s.jobs.flatMap((j) => j.dispatches));
  const live = ds.find((d) => d.status === 'running' || d.status === 'canceling');
  if (live) return { dispatchId: live.id, seq: (live.steps.findLast((s) => s.status === 'running') ?? live.steps.at(-1))?.seq ?? null };
  for (const d of ds) {
    const s = d.steps.find((x) => x.result === 'Failed');
    if (s) return { dispatchId: d.id, seq: s.seq };
  }
  return null;
}

// locate finds a picked dispatch in the timeline with its path, "stage > job > step".
export function locate(timeline, { dispatchId, seq }) {
  for (const s of timeline.stages) {
    for (const j of s.jobs) {
      const d = j.dispatches.find((x) => x.id === dispatchId);
      if (!d) continue;
      const step = d.steps.find((x) => x.seq === seq);
      const where = d.resource ? `${jobName(j)} on ${d.resource}` : jobName(j);
      return { dispatch: d, path: path(s.name, where, step?.name) };
    }
  }
  return null;
}

const several = (n, one, many) => `${n} ${n === 1 ? one : many}`;

// banner is the run page's approvals banner (R82), or null with nothing pending: the user's
// actionable approvals when there is one, with review true, else every pending one. A manual
// approval, which has no environment, names its stage.
export function banner(approvals) {
  const pending = approvals.filter((a) => a.status === 'pending');
  const mine = pending.filter((a) => a.canApprove);
  const list = mine.length ? mine : pending;
  if (!list.length) return null;
  const where = [...new Set(list.map((a) => a.environment || a.stage))].join(' and ');
  const n = list.length;
  return mine.length
    ? { text: `${several(n, 'approval needs', 'approvals need')} your review before this run can continue to ${where}`, review: true }
    : { text: `Waiting for ${several(n, 'approval', 'approvals')} before ${where}`, review: false };
}

// jobsLine is a stage card's progress (R71): "n of m jobs completed", or Failed. planned counts
// the plan's jobs, for a stage that has not started any.
export function jobsLine(stage, planned) {
  if (stage.status === 'completed' && stage.result === 'Failed') return 'Failed';
  const done = stage.jobs.filter((j) => j.status === 'completed').length;
  return `${done} of ${stage.jobs.length || planned} jobs completed`;
}

// approvalsLine is "n of m approved" over a stage's approvals, or null when it had none (R71).
export const approvalsLine = (approvals) =>
  approvals.length ? `${approvals.filter((a) => a.status === 'approved').length} of ${approvals.length} approved` : null;

// checksLine is a waiting stage's "n checks in progress": its pending approvals and its lock wait
// (R86); null when the stage is not waiting on a check, as before a manual start.
export function checksLine(stage, approvals) {
  if (stage.status !== 'waiting') return null;
  const n = approvals.filter((a) => a.status === 'pending').length + (stage.waitingReason === 'lock' ? 1 : 0);
  return n ? `${several(n, 'check', 'checks')} in progress` : null;
}

// A completed run is read again this often, so a rerun, a pin or an approval another user made
// shows without a reload; a run that is not final is read at the poll's own pace.
export const FINAL_RECHECK_MS = 30000;

// How often the run page polls while the run is not final: every 3 s normally, but every 15 s once
// the run is parked on a person (P5). The server sets waitingReason (approval, manual or fork) only
// when nothing else is still running, so it alone marks a parked run - a run's own status is only
// queued, running or completed, never 'waiting' (api/rest.md). A run parked for days then costs one
// poll every 15 s, not four requests every 3 s. A final run is handled by finalFresh, not here.
export const RUN_POLL_MS = 3000;
export const WAITING_POLL_MS = 15000;

// runPollMs picks the cadence from the last read run. approvals are that run's approvals, or null
// when the caller may not read them. A run whose waitingReason is still 'approval' once every
// approval it shows is decided is no longer parked: deciding does not move the stage, the next
// scheduler sweep does, and store.TickRunIDs keeps an approval wait on that 2 s sweep. Backing off
// there left the header and the stage card on the held lamp, "Pending approval", for up to 15 s
// after the approval while the jobs already ran. An empty list is not "all decided": the approvals
// were unread, filtered away at approvals.view Own (R18), or not written yet, so it stays parked.
// shortcut: an Own viewer who sees only an earlier stage's decided approval polls at 3 s while a later stage waits on one hidden from them; match approvals to the waiting stage when that costs real requests (TD-297)
export const runPollMs = (run, approvals = null) => {
  if (!run?.waitingReason) return RUN_POLL_MS;
  if (run.waitingReason === 'approval' && approvals?.length && approvals.every((a) => a.status !== 'pending')) return RUN_POLL_MS;
  return WAITING_POLL_MS;
};

// While the run's event stream (GET /api/runs/{id}/events) is open, the server says when the run
// changed, so polling is only a backstop: every 60 s, or every 10 s while a job waits for an agent,
// because why it waits (busy agents, the queue ahead) changes with other runs, which send this
// stream nothing. Without the stream the page polls as before.
export const STREAM_BACKSTOP_MS = 60000;
export const QUEUE_POLL_MS = 10000;

// hasQueuedDispatch reports whether a job of the timeline waits for an agent.
export const hasQueuedDispatch = (timeline) =>
  !!timeline?.stages?.some((s) => s.jobs?.some((j) => j.dispatches?.some((d) => d.status === 'queued')));

// pollMs is the run page's poll cadence: runPollMs without the stream, else the backstop.
export const pollMs = (streaming, run, approvals, timeline) => {
  if (!streaming) return runPollMs(run, approvals);
  return hasQueuedDispatch(timeline) ? QUEUE_POLL_MS : STREAM_BACKSTOP_MS;
};

// finalFresh says the page may keep what it drew: the run is completed, nothing marked it stale and
// it was read less than FINAL_RECHECK_MS before now (ms). last is {run, stale, at} or null.
export const finalFresh = (last, now) => !!last && !last.stale && last.run.status === 'completed' && now - last.at < FINAL_RECHECK_MS;

// --- attempts (ADR 0026): a rerun adds a stage row with attempt + 1 and supersedes the older one.

// currentStages drops the superseded attempts of a timeline read with ?attempts=all.
export const currentStages = (timeline) => ({ ...timeline, stages: timeline.stages.filter((s) => !s.supersededAt) });

// attemptsOf lists the rows of the stage called name, oldest attempt first.
export const attemptsOf = (stages, name) =>
  stages.filter((s) => s.name.toLowerCase() === name.toLowerCase()).sort((a, b) => (a.attempt ?? 1) - (b.attempt ?? 1));

// shownAttempt is the attempt a stage card shows: the one picked, else the newest.
export const shownAttempt = (attempts, picked) => attempts.find((a) => (a.attempt ?? 1) === picked) ?? attempts.at(-1);

// approvalsOfAttempt keeps the approvals asked for the given attempt of a stage; one without a
// stageAttempt (an older server) counts as attempt 1.
export const approvalsOfAttempt = (approvals, attempt) => approvals.filter((a) => (a.stageAttempt ?? 1) === (attempt ?? 1));

// attemptLine is "Attempt 2 of 2", or null while the stage ran once.
export const attemptLine = (attempts, shown) => (attempts.length > 1 ? `Attempt ${shown.attempt ?? 1} of ${attempts.length}` : null);

// --- rerun buttons (design 6.4)

const RERUNNABLE = new Set(['Succeeded', 'SucceededWithIssues', 'Failed', 'Canceled']);

// isLastStage: no other plan stage depends on it, so "Rerun Stage" is the whole of what follows.
export const isLastStage = (stages, name) => !stages.some((s) => (s.dependsOn ?? []).some((d) => d.toLowerCase() === name.toLowerCase()));

// rerunButtons says which rerun controls a stage card offers as [{mode, label, more?: [{mode, label}]}].
// A superseded attempt, a stage that is not finished, a skipped one, an unfinished run or a caller
// without runs.rerun gets none. A failed or canceled stage offers its failed jobs and all of them; a
// stage that passed offers itself, with "Rerun all jobs" behind an arrow unless it is the last stage.
// A stage the server marks rerunBlocked (retention removed what it reads from) gets the same buttons,
// each with blocked: the reason, to show disabled with a tooltip; none has a menu behind it.
export function rerunButtons({ stage, last, runDone, allowed }) {
  if (!allowed || !runDone || stage.supersededAt || stage.status !== 'completed' || !RERUNNABLE.has(stage.result)) return [];
  let buttons;
  if (stage.result === 'Failed' || stage.result === 'Canceled') {
    const failed = stage.jobs.some((j) => j.result === 'Failed' || j.result === 'Canceled');
    buttons = [...(failed ? [{ mode: 'failed', label: 'Rerun failed jobs' }] : []), { mode: 'all', label: 'Rerun all jobs' }];
  } else {
    buttons = last ? [{ mode: 'stage', label: 'Rerun Stage' }] : [{ mode: 'stage', label: 'Rerun just this stage', more: [{ mode: 'all', label: 'Rerun all jobs' }] }];
  }
  return stage.rerunBlocked ? buttons.map(({ mode, label }) => ({ mode, label, blocked: stage.rerunBlocked })) : buttons;
}

// firstLog is where a job's log opens: its first failed step, else its first dispatch (seq null:
// the job itself).
export function firstLog(job) {
  for (const d of job.dispatches) {
    const s = d.steps.find((x) => x.result === 'Failed');
    if (s) return { dispatchId: d.id, seq: s.seq };
  }
  return job.dispatches[0] && { dispatchId: job.dispatches[0].id, seq: null };
}

// stageLog is where the title of a stage card opens: the log of the first job that has one, or
// undefined for a stage that ran no job. An earlier attempt's logs open too: they stay with its rows.
export function stageLog(stage) {
  for (const j of stage.jobs) {
    const log = j.id && firstLog(j);
    if (log) return log;
  }
  return undefined;
}

// withAttempt is the timeline the Jobs view lists: the current attempts, except that the stage of
// dispatchId shows the earlier attempt it belongs to, so a log picked on an earlier attempt opens
// with that attempt's jobs beside it.
export function withAttempt(timeline, history, dispatchId) {
  const has = (s) => s.jobs.some((j) => j.dispatches.some((d) => d.id === dispatchId));
  const old = dispatchId != null && history.find((s) => s.supersededAt && has(s));
  if (!old) return timeline;
  return { ...timeline, stages: timeline.stages.map((s) => (s.name.toLowerCase() === old.name.toLowerCase() ? old : s)) };
}

// artifactDownloadPath is the route that redirects to a presigned download of a run's artifact.
export const artifactDownloadPath = (runId, name) => `/api/runs/${runId}/artifacts/${encodeURIComponent(name)}/download`;

// deploysTo is the environment names the plan's jobs of a stage deploy to.
export const deploysTo = (planStage) => [...new Set((planStage?.jobs ?? []).map((j) => j.environment?.name).filter(Boolean))];

// --- stage card lines

const count = (n, one, many) => `${n} ${n === 1 ? one : many}`;

// queuedJob: a running job none of whose dispatches an agent has claimed yet shows as queued, not
// spinning, so a job held behind other work does not look like it runs.
export const queuedJob = (j) => j.status === 'running' && j.dispatches?.length > 0 && j.dispatches.every((d) => d.status === 'queued');

// cardLine is the progress line of a stage card: "2 jobs completed", Failed, Waiting for approval,
// Waiting for an agent while no job of the stage has one.
export function cardLine(stage, planned) {
  const waits = { approval: 'Waiting for approval', lock: 'Waiting for lock', manual: 'Waiting for manual start', fork: 'Waiting for authorization' }[stage.waitingReason];
  if (stage.status === 'waiting' && waits) return waits;
  if (stage.status === 'completed' && ['Failed', 'Canceled', 'Skipped'].includes(stage.result)) return stage.result;
  const open = stage.jobs.filter((j) => j.status === 'running');
  if (open.length && open.every(queuedJob)) return 'Waiting for an agent';
  const total = stage.jobs.length || planned;
  const done = stage.jobs.filter((j) => j.status === 'completed').length;
  return done === total && total > 0 ? `${count(done, 'job', 'jobs')} completed` : `${done} of ${total} jobs completed`;
}

// passedLine is "N checks passed" for a stage that got past its gate (a job started) and whose
// environments hold checks; null otherwise.
export const passedLine = (stage) =>
  stage.checks > 0 && stage.status !== 'waiting' && stage.jobs.some((j) => j.startedAt) ? `${count(stage.checks, 'check', 'checks')} passed` : null;

// artifactsLine is "1 artifact" or "N artifacts", null with none.
export const artifactsLine = (n) => (n > 0 ? count(n, 'artifact', 'artifacts') : null);

// --- retention leases (design 4)

const LEASE_ORDER = ['pin', 'environment', 'environment_keep', 'redeploy_source', 'pinned_resource', 'recent'];

// sortLeases puts leases in priority order (the server already does; this keeps the banner right if it changes).
export const sortLeases = (items) => [...items].sort((a, b) => LEASE_ORDER.indexOf(a.kind) - LEASE_ORDER.indexOf(b.kind));

// retentionText is the banner's sentence: the first lease by priority and how many others hold the run.
export function retentionText(leases) {
  if (!leases?.retained || !leases.items.length) return null;
  const [first] = sortLeases(leases.items);
  const more = leases.items.length - 1;
  return more > 0 ? `${first.label}, and ${count(more, 'other lease', 'other leases')}` : first.label;
}

// myPin is the caller's own pin on a run, or undefined; a pin names its creator by createdByUserId,
// since display names are not unique.
export const myPin = (leases, userId) => leases?.items.find((l) => l.kind === 'pin' && l.createdByUserId === userId);

// --- summary card and tables

// attemptSpan is the start and end the Summary card times: the current attempt of the run. A rerun
// clears finishedAt and reopens the run, so the span starts when the attempt began (attemptStartedAt),
// else when the run started; end is null while the run is open.
export const attemptSpan = (run) => ({ start: run.attemptStartedAt ?? run.startedAt ?? null, end: run.finishedAt ?? null });

// when reads a time as "24 Oct 2026, 18:46" in the given zone (the browser's by default).
export const when = (iso, timeZone = settings.timeZone) =>
  iso ? new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short', ...(settings.timeFormat === 'auto' ? {} : clockOpts()), timeZone: zone(timeZone) }).format(Date.parse(iso)) : '';

// shortRef drops refs/heads/ and refs/tags/ from a ref.
export const shortRef = (ref) => (ref ?? '').replace(/^refs\/(heads|tags)\//, '');

// repositoryRows are the rows of the run page's Repositories table: each repository (self first)
// with its path, connection, ref and version, then each pipeline resource with the run it was
// resolved from.
export function repositoryRows(run) {
  const rows = (run.repositories ?? []).map((r) => ({ alias: r.alias, path: r.path, connection: r.connection, ref: shortRef(r.ref), sha: r.sha, related: null }));
  for (const [alias, r] of Object.entries(run.resources ?? {})) {
    if (r.sha) {
      if (!rows.some((x) => x.alias === alias)) rows.push({ alias, path: '', connection: '', ref: shortRef(r.ref), sha: r.sha, related: null });
    } else {
      rows.push({ alias, path: r.pipeline ? `Pipeline ${r.pipeline}` : '', connection: '', ref: '', sha: '', related: r.run ?? null });
    }
  }
  return rows;
}

// repositorySummary is the Summary card's Repositories cell: the count, the first names and "+N".
export function repositorySummary(rows) {
  const names = rows.slice(0, 2).map((r) => r.path || r.alias);
  return { count: rows.length, names, more: Math.max(0, rows.length - names.length) };
}

// deploymentRows are the run's deployment jobs for the Environments tab, in timeline order, each with
// its environment (from the plan), where it ran, and current: the run is the environment's newest
// successful deployment of this pipeline (GET deployments/current).
export function deploymentRows(run, timeline, deployed) {
  const envOf = new Map();
  for (const s of run.plan?.stages ?? []) for (const j of s.jobs ?? []) if (j.environment?.name) envOf.set(`${s.name}/${j.name}`.toLowerCase(), j.environment.name);
  const mine = deployed?.items?.find((i) => i.pipelineId === run.pipelineId);
  const rows = [];
  for (const s of timeline.stages) {
    for (const j of s.jobs) {
      if (j.kind !== 'deployment') continue;
      const environment = envOf.get(`${s.name}/${j.name}`.toLowerCase()) ?? '';
      rows.push({
        key: j.id,
        environment,
        environmentId: deployed?.environments?.find((e) => e.name === environment)?.id,
        stage: s.name,
        job: jobName(j),
        status: j.status,
        result: j.result,
        targets: [...new Set(j.dispatches.map((d) => d.resource || d.agent).filter(Boolean))],
        startedAt: j.startedAt,
        finishedAt: j.finishedAt,
        current: j.result === 'Succeeded' && mine?.cells?.[environment]?.live.runId === run.id,
      });
    }
  }
  return rows;
}
