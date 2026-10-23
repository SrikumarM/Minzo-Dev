// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the run page (docs/web-ui.md section 6): the track's columns and line styles,
// the stage cards' lines, the approvals banner, the Redeploy rule, error issues and the log line
// they open, and the VM dispatch grid.
import { lineKind, parseCursor } from './logs.js';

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

// canRedeploy is KTD6: Succeeded, not a redeploy, not a pull request run, and none of the run's own
// artifacts pruned. The server's 409 covers the refusals the page cannot see.
export const canRedeploy = (run) =>
  run.result === 'Succeeded' && !run.isRedeploy && run.reason !== 'PullRequest' && !run.pullRequest && !run.artifacts.some((a) => a.pruned);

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
