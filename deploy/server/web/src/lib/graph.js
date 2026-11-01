// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the pipeline graph (docs/web-ui.md section 6, ADR 0040): the layered layout of a
// plan's stages and jobs, the status of a job node and the look of an edge. No DOM, no dependency;
// the component (screens/run/Graph.jsx) only paints what layoutGraph returns.
import { track } from './run.js';

export const SIZE = { jobW: 176, jobH: 46, jobGapX: 30, jobGapY: 10, pad: 12, head: 36, stageGapX: 60, stageGapY: 20, stageMinW: 260 };

const key = (n) => String(n).toLowerCase();

// layers puts items in columns by dependsOn: an item sits one column past its deepest dependency, and
// inside a column the order follows the average row of its dependencies (fewer crossings), then plan
// order, so the same plan always draws the same way. Names match without case; an unknown name or a
// dependency that would close a cycle (the compiler refuses cycles) is ignored.
export function layers(items, depsOf) {
  const by = new Map(items.map((i) => [key(i.name), i]));
  const depth = new Map();
  const busy = new Set();
  const walk = (i) => {
    if (depth.has(i)) return depth.get(i);
    if (busy.has(i)) return -1;
    busy.add(i);
    let d = 0;
    for (const n of depsOf(i) ?? []) {
      const dep = by.get(key(n));
      if (!dep || dep === i) continue;
      const x = walk(dep);
      if (x >= 0) d = Math.max(d, x + 1);
    }
    busy.delete(i);
    depth.set(i, d);
    return d;
  };
  items.forEach(walk);
  const cols = [];
  items.forEach((i) => (cols[depth.get(i)] ??= []).push(i));
  const row = new Map();
  const order = new Map(items.map((i, n) => [i, n]));
  cols.forEach((col, c) => {
    if (c > 0) {
      const bary = (i) => {
        const rows = (depsOf(i) ?? []).map((n) => by.get(key(n))).filter((d) => d && row.has(d) && depth.get(d) < c).map((d) => row.get(d));
        return rows.length ? rows.reduce((a, b) => a + b, 0) / rows.length : Infinity;
      };
      const b = new Map(col.map((i) => [i, bary(i)]));
      col.sort((x, y) => (b.get(x) === b.get(y) ? order.get(x) - order.get(y) : b.get(x) - b.get(y)));
    }
    col.forEach((i, r) => row.set(i, r));
  });
  return cols.map((c) => c ?? []);
}

// forward lists the dependency pairs [from, to] whose target sits in a later column than its source.
function forward(cols, depsOf, by) {
  const at = new Map();
  cols.forEach((col, c) => col.forEach((i) => at.set(i, c)));
  const out = [];
  for (const col of cols) {
    for (const to of col) {
      for (const n of depsOf(to) ?? []) {
        const from = by.get(key(n));
        if (from && at.get(from) < at.get(to)) out.push([from, to]);
      }
    }
  }
  return out;
}

// route is the orthogonal path from the right edge of a node to the left edge of another: across,
// down the gutter just before the target, across.
// shortcut: a path that skips columns runs behind the nodes between, hidden there, route it through a free lane when long skips are common (TD-265)
const route = (a, b, y1, y2, gap) => {
  const [x1, x2] = [a.x + a.w, b.x];
  return { id: `${a.key}>${b.key}`, from: a.key, to: b.key, d: `M${x1} ${y1}H${x2 - gap / 2}V${y2}H${x2}`, dots: [[x1, y1], [x2, y2]] };
};

// layoutGraph places a plan's stages and jobs on a grid of px. A stage is a lane holding its jobs in
// columns by their dependsOn; stages sit in columns by theirs. Returns {width, height, stages, edges}:
// each stage {key, name, x, y, w, h, jobs, edges} where a job {key, name, x, y, w, h, after} and a job
// edge {id, from, to, d, dots} are relative to their stage, and the top-level edges join stages
// (the same fields, absolute). A name is the plan's; key is it in lower case.
export function layoutGraph(planStages) {
  const S = SIZE;
  const stages = planStages ?? [];
  const sBy = new Map(stages.map((s) => [key(s.name), s]));
  const cols = layers(stages, (s) => s.dependsOn);
  const boxes = new Map();
  for (const s of stages) {
    const jobs = s.jobs ?? [];
    const jBy = new Map(jobs.map((j) => [key(j.name), j]));
    const jcols = layers(jobs, (j) => j.dependsOn);
    const rows = Math.max(1, ...jcols.map((c) => c.length));
    const w = Math.max(S.stageMinW, S.pad * 2 + Math.max(1, jcols.length) * S.jobW + Math.max(0, jcols.length - 1) * S.jobGapX);
    const h = S.head + S.pad + rows * S.jobH + (rows - 1) * S.jobGapY + S.pad;
    const placed = new Map();
    jcols.forEach((col, c) =>
      col.forEach((j, r) => placed.set(j, { key: key(j.name), name: j.name, x: S.pad + c * (S.jobW + S.jobGapX), y: S.head + S.pad + r * (S.jobH + S.jobGapY), w: S.jobW, h: S.jobH, after: (j.dependsOn ?? []).filter((n) => jBy.has(key(n)) && jBy.get(key(n)) !== j) }))
    );
    const edges = forward(jcols, (j) => j.dependsOn, jBy).map(([a, b]) => {
      const [pa, pb] = [placed.get(a), placed.get(b)];
      return route(pa, pb, pa.y + pa.h / 2, pb.y + pb.h / 2, S.jobGapX);
    });
    boxes.set(s, { key: key(s.name), name: s.name, x: 0, y: 0, w, h, jobs: jobs.map((j) => placed.get(j)), edges });
  }
  let x = 0;
  let height = 0;
  for (const col of cols) {
    let y = 0;
    for (const s of col) {
      Object.assign(boxes.get(s), { x, y });
      y += boxes.get(s).h + S.stageGapY;
    }
    height = Math.max(height, y - S.stageGapY);
    x += Math.max(0, ...col.map((s) => boxes.get(s).w)) + S.stageGapX;
  }
  const edges = forward(cols, (s) => s.dependsOn, sBy).map(([a, b]) => {
    const [pa, pb] = [boxes.get(a), boxes.get(b)];
    return route(pa, pb, pa.y + S.head / 2, pb.y + S.head / 2, S.stageGapX);
  });
  return { width: Math.max(0, x - S.stageGapX), height, stages: stages.map((s) => boxes.get(s)), edges };
}

// shortcut: a job with several instances is one node, draw one per instance when wide matrices need it (TD-267)
// rollup is the status of a node made of parts (a job's instances: matrix legs, parallel slots; none
// yet means pending): pending while none started, running while some are not done, else completed with
// the worst result.
export function rollup(parts) {
  if (!parts.length || parts.every((p) => p.status === 'pending')) return { status: 'pending', result: null };
  if (parts.some((p) => p.status !== 'completed')) return { status: 'running', result: null };
  const has = (r) => parts.some((p) => p.result === r);
  const result = has('Failed') ? 'Failed' : has('Canceled') ? 'Canceled' : has('SucceededWithIssues') ? 'SucceededWithIssues' : parts.every((p) => p.result === 'Skipped') ? 'Skipped' : 'Succeeded';
  return { status: 'completed', result };
}

// jobNode is what a plan job's node shows: its status rolled up over the timeline stage's instances
// of that name; a job the stage skipped or canceled before it began inherits that.
export function jobNode(planJob, stage) {
  const instances = (stage?.jobs ?? []).filter((j) => key(j.name) === key(planJob.name));
  const r = rollup(instances);
  if (!instances.length && stage?.status === 'completed' && (stage.result === 'Skipped' || stage.result === 'Canceled')) return { instances, status: 'completed', result: stage.result };
  return { instances, ...r };
}

// edgeTone is the look of an edge into a node: live into one running, bad into one that failed, ok
// into any other that was reached, a dashed rule into one that was not (plan U8).
export function edgeTone(node) {
  if (track(node).into !== 'ran') return { kind: 'rule', dashed: true };
  if (node.status === 'running') return { kind: 'live', dashed: false };
  if (node.status === 'completed' && node.result === 'Failed') return { kind: 'bad', dashed: false };
  return { kind: 'ok', dashed: false };
}
