// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { SIZE, edgeTone, jobNode, layers, layoutGraph, rollup } from './graph.js';
import { firstLog } from './run.js';

const st = (name, dependsOn = [], jobs = [{ name: 'J', dependsOn: [] }]) => ({ name, dependsOn, jobs });
const names = (cols) => cols.map((c) => c.map((i) => i.name));

test('layers puts an item one column past its deepest dependency, in plan order', () => {
  const items = [st('Build'), st('Test', ['build']), st('Lint', ['Build']), st('Ship', ['Test', 'Lint']), st('Docs')];
  assert.deepEqual(names(layers(items, (s) => s.dependsOn)), [['Build', 'Docs'], ['Test', 'Lint'], ['Ship']]);
});

test('layers orders a column by the rows of its dependencies, fewer crossings', () => {
  const items = [st('A'), st('B'), st('X', ['B']), st('Y', ['A'])];
  assert.deepEqual(names(layers(items, (s) => s.dependsOn)), [['A', 'B'], ['Y', 'X']]);
});

test('layers survives a cycle, a self dependency and an unknown name', () => {
  const items = [st('A', ['B']), st('B', ['A']), st('C', ['C', 'nope'])];
  const cols = layers(items, (s) => s.dependsOn);
  assert.equal(cols.flat().length, 3);
  assert.ok(names(cols)[0].includes('C'));
  const g = layoutGraph(items);
  assert.equal(g.stages.length, 3);
  assert.equal(g.edges.length, 1); // only the forward edge of the cycle is drawn
});

test('layoutGraph is deterministic and lays stages left to right with their jobs inside', () => {
  const plan = [
    st('Build', [], [{ name: 'Compile', dependsOn: [] }, { name: 'Pack', dependsOn: ['compile'] }]),
    st('Test', ['Build']),
    st('Lint', ['Build']),
    st('Ship', ['Test', 'Lint']),
  ];
  const a = layoutGraph(plan);
  assert.deepEqual(a, layoutGraph(plan));
  const [build, testStage, lint, ship] = a.stages;
  assert.equal(build.x, 0);
  assert.ok(testStage.x > build.x + build.w && ship.x > testStage.x + testStage.w);
  assert.equal(testStage.x, lint.x);
  assert.ok(lint.y > testStage.y);
  assert.deepEqual(a.edges.map((e) => e.id).sort(), ['build>lint', 'build>test', 'lint>ship', 'test>ship']);
  // two jobs in two columns inside Build, joined by one edge, relative to the stage
  const [compile, pack] = build.jobs;
  assert.ok(pack.x >= compile.x + compile.w + SIZE.jobGapX);
  assert.deepEqual(build.edges.map((e) => e.id), ['compile>pack']);
  assert.deepEqual(pack.after, ['compile']);
  assert.ok(build.w >= pack.x + pack.w && build.h >= pack.y + pack.h);
  assert.equal(a.width, ship.x + ship.w);
  // an edge starts at a right edge and ends at a left edge
  const e = a.edges.find((x) => x.id === 'build>test');
  assert.deepEqual(e.dots[0], [build.x + build.w, build.y + SIZE.head / 2]);
  assert.deepEqual(e.dots[1], [testStage.x, testStage.y + SIZE.head / 2]);
});

test('layoutGraph fan-out and fan-in inside a stage', () => {
  const jobs = [{ name: 'Setup', dependsOn: [] }, { name: 'A', dependsOn: ['Setup'] }, { name: 'B', dependsOn: ['Setup'] }, { name: 'Done', dependsOn: ['A', 'B'] }];
  const [s] = layoutGraph([st('S', [], jobs)]).stages;
  assert.deepEqual(s.edges.map((e) => e.id).sort(), ['a>done', 'b>done', 'setup>a', 'setup>b']);
  assert.equal(new Set(s.jobs.map((j) => j.x)).size, 3);
  assert.equal(s.jobs[1].x, s.jobs[2].x);
  assert.notEqual(s.jobs[1].y, s.jobs[2].y);
});

test('layoutGraph copes with an empty plan, a stage without jobs and a job dependency outside the stage', () => {
  assert.deepEqual(layoutGraph([]), { width: 0, height: 0, stages: [], edges: [] });
  assert.deepEqual(layoutGraph(null).stages, []);
  const g = layoutGraph([st('Empty', [], []), st('Odd', [], [{ name: 'X', dependsOn: ['elsewhere'] }])]);
  assert.equal(g.stages[0].jobs.length, 0);
  assert.deepEqual(g.stages[1].jobs[0].after, []);
  assert.equal(g.stages[1].edges.length, 0);
});

test('rollup takes the worst result and reads unfinished parts as running', () => {
  const c = (result) => ({ status: 'completed', result });
  assert.deepEqual(rollup([]), { status: 'pending', result: null });
  assert.deepEqual(rollup([{ status: 'pending' }]), { status: 'pending', result: null });
  assert.deepEqual(rollup([c('Succeeded'), { status: 'pending' }]), { status: 'running', result: null });
  assert.equal(rollup([c('Succeeded'), c('Failed')]).result, 'Failed');
  assert.equal(rollup([c('Succeeded'), c('Canceled')]).result, 'Canceled');
  assert.equal(rollup([c('Succeeded'), c('SucceededWithIssues')]).result, 'SucceededWithIssues');
  assert.equal(rollup([c('Skipped'), c('Skipped')]).result, 'Skipped');
  assert.equal(rollup([c('Skipped'), c('Succeeded')]).result, 'Succeeded');
});

test('jobNode matches instances by name and inherits a skipped stage', () => {
  const stage = { status: 'running', result: null, jobs: [{ name: 'Test', instance: 'a', status: 'completed', result: 'Succeeded' }, { name: 'test', instance: 'b', status: 'running' }, { name: 'Other', status: 'completed', result: 'Failed' }] };
  const n = jobNode({ name: 'Test' }, stage);
  assert.equal(n.instances.length, 2);
  assert.equal(n.status, 'running');
  assert.equal(jobNode({ name: 'Nope' }, stage).status, 'pending');
  assert.deepEqual(jobNode({ name: 'J' }, { status: 'completed', result: 'Skipped', jobs: [] }), { instances: [], status: 'completed', result: 'Skipped' });
  assert.equal(jobNode({ name: 'J' }, undefined).status, 'pending');
});

test('edgeTone is live into a running node, bad into a failed one, ok into a reached one, dashed otherwise', () => {
  assert.deepEqual(edgeTone({ status: 'running' }), { kind: 'live', dashed: false });
  assert.deepEqual(edgeTone({ status: 'completed', result: 'Failed' }), { kind: 'bad', dashed: false });
  assert.deepEqual(edgeTone({ status: 'completed', result: 'Succeeded' }), { kind: 'ok', dashed: false });
  assert.deepEqual(edgeTone({ status: 'waiting' }), { kind: 'ok', dashed: false });
  assert.deepEqual(edgeTone({ status: 'pending' }), { kind: 'rule', dashed: true });
  assert.deepEqual(edgeTone({ status: 'completed', result: 'Skipped' }), { kind: 'rule', dashed: true });
});

test('firstLog opens the first failed step, else the first dispatch', () => {
  const d = (id, ...results) => ({ id, steps: results.map((result, i) => ({ seq: i + 1, result })) });
  assert.deepEqual(firstLog({ dispatches: [d(1, 'Succeeded'), d(2, 'Succeeded', 'Failed')] }), { dispatchId: 2, seq: 2 });
  assert.deepEqual(firstLog({ dispatches: [d(1, 'Succeeded')] }), { dispatchId: 1, seq: null });
  assert.equal(firstLog({ dispatches: [] }), undefined);
});
