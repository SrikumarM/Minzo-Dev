// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { ranSeconds, runParts } from './runTime.js';

const T0 = Date.parse('2026-12-16T07:01:00Z');
const iso = (s) => (s == null ? null : new Date(T0 + s * 1000).toISOString());
const step = (from, to) => ({ startedAt: iso(from), finishedAt: iso(to) });
const ran = (from, to) => ({ status: 'completed', steps: [step(from, to), step(to, to)] });
const job = (from, to, dispatches, more) => ({ name: 'Build', kind: 'job', startedAt: iso(from), finishedAt: iso(to), dispatches, ...more });
const stage = (name, jobs, more) => ({ name, attempt: 1, jobs, ...more });
const run = (from, to) => ({ startedAt: iso(from), finishedAt: iso(to) });
const NOW = T0 + 10_000_000;

// The reported run: Build waited 9 min 47 s for an agent and ran 63 s, Deploy 160 s and 26 s.
test('a run that waited for an agent: the stages show only what ran, and the parts add up', () => {
  const build = job(0, 650, [ran(587, 650)]);
  const deploy = job(650, 836, [ran(810, 836)]);
  assert.equal(ranSeconds([build], [], NOW), 63);
  assert.equal(ranSeconds([deploy], [], NOW), 26);
  const parts = runParts(run(0, 836), [stage('Build', [build]), stage('Deploy', [deploy])], [], NOW);
  assert.deepEqual(parts, [['Running', 89], ['Waiting for an agent', 747]]);
  assert.equal(parts.reduce((n, [, s]) => n + s, 0), 836);
});

test('parallel jobs count once, and a job that queues while another runs is not waiting', () => {
  const jobs = [job(0, 60, [ran(0, 60)]), job(0, 90, [ran(50, 90)])];
  assert.equal(ranSeconds(jobs, [], NOW), 90);
  assert.deepEqual(runParts(run(0, 90), [stage('Build', jobs)], [], NOW), [['Running', 90]]);
});

test('a later batch that waits for its agent is waiting, not running', () => {
  const rolling = job(0, 100, [ran(10, 40), ran(70, 100)]);
  assert.equal(ranSeconds([rolling], [], NOW), 60);
  assert.deepEqual(runParts(run(0, 100), [stage('Deploy', [rolling])], [], NOW), [['Running', 60], ['Waiting for an agent', 40]]);
});

test('an approval between stages is its own part; a gap nothing explains is Other', () => {
  const stages = [stage('Build', [job(0, 60, [ran(0, 60)])]), stage('Deploy', [job(400, 430, [ran(400, 430)])])];
  const approval = { kind: 'environment', stage: 'Deploy', status: 'approved', requestedAt: iso(60), expiresAt: iso(9000), decisions: [{ at: iso(360) }] };
  assert.deepEqual(runParts(run(0, 430), stages, [approval], NOW), [['Running', 90], ['Waiting for approval', 300], ['Other', 40]]);
  // the caller may not read approvals
  assert.deepEqual(runParts(run(0, 430), stages, [], NOW), [['Running', 90], ['Other', 340]]);
  // closed with no decision: the run's end cuts it short
  assert.deepEqual(runParts(run(0, 200), stages.slice(0, 1), [{ ...approval, status: 'expired', decisions: [] }], NOW), [['Running', 60], ['Waiting for approval', 140]]);
});

test('a server job runs without an agent, except while its manual approval waits', () => {
  const server = job(0, 100, [], { name: 'Confirm', kind: 'server' });
  const asked = { kind: 'manual', stage: 'Gate', job: 'Confirm', status: 'approved', requestedAt: iso(10), expiresAt: iso(9000), decisions: [{ at: iso(90) }] };
  assert.equal(ranSeconds([server], [asked], NOW), 20);
  assert.deepEqual(runParts(run(0, 100), [stage('Gate', [server])], [asked], NOW), [['Running', 20], ['Waiting for approval', 80]]);
});

test('a live run counts to now', () => {
  const queued = job(0, null, [{ status: 'queued', steps: [] }]);
  assert.equal(ranSeconds([queued], [], T0 + 30_000), 0);
  assert.deepEqual(runParts(run(0, null), [stage('Build', [queued])], [], T0 + 30_000), [['Waiting for an agent', 30]]);
  const running = job(0, null, [{ status: 'running', steps: [step(20, null)] }]);
  assert.deepEqual(runParts(run(0, null), [stage('Build', [running])], [], T0 + 30_000), [['Running', 10], ['Waiting for an agent', 20]]);
  assert.deepEqual(runParts({ startedAt: null }, [], [], NOW), [], 'a run that has not started');
});

test('a rerun splits only its own attempt, and a carried job ran nothing in it', () => {
  const old = job(0, 60, [ran(0, 60)]);
  const again = { startedAt: iso(0), attemptStartedAt: iso(1000), finishedAt: iso(1050) };
  const stages = [stage('Build', [old], { supersededAt: iso(1000) }), stage('Build', [{ ...old, carried: true }, job(1000, 1050, [ran(1010, 1050)])], { attempt: 2 })];
  assert.deepEqual(runParts(again, stages, [], NOW), [['Running', 40], ['Waiting for an agent', 10]]);
  assert.equal(ranSeconds(stages[1].jobs, [], NOW), 40);
  assert.equal(ranSeconds([stages[1].jobs[0]], [], NOW), 60, 'alone, the carried job shows the time it took');
});

test('a lost agent leaves a step with no end: the job ends it', () => {
  assert.equal(ranSeconds([job(0, 100, [{ status: 'completed', steps: [step(10, 20), step(20, null)] }])], [], NOW), 90);
});

test('rounding never breaks the sum', () => {
  const parts = runParts(run(0, 10.9), [stage('Build', [job(0, 10.9, [ran(5.5, 10.9)])])], [], NOW);
  assert.equal(parts.reduce((n, [, s]) => n + s, 0), 10);
  const quick = runParts(run(0, 5), [stage('Build', [job(0, 5, [ran(4.8, 5)])])], [], NOW);
  assert.deepEqual(quick.map(([label]) => label), ['Running', 'Waiting for an agent'], 'a run that ran under a second still says so');
});
