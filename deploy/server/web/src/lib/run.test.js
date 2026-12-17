// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  after, approvalsLine, approvalsOfAttempt, artifactsLine, attemptSpan, FINAL_RECHECK_MS, finalFresh, attemptLine, attemptsOf, autoPick, banner, bytes, cardLine, checksLine, currentStages, deploymentRows, deploysTo,
  dispatchGrid, edgeTone, errorIssues, firstLog, isLastStage, jobName, jobsLine, locate, myPin, named, passedLine, path, repositoryRows, repositorySummary, rerunButtons, retentionText, runPollMs,
  shortRef, shownAttempt, sortLeases, stageColumns, targetLine, track, when, WAITING_POLL_MS, RUN_POLL_MS, pollMs, hasQueuedDispatch, STREAM_BACKSTOP_MS, QUEUE_POLL_MS,
} from './run.js';

const st = (name, dependsOn = []) => ({ name, dependsOn, jobs: [] });

test('stageColumns puts each stage one column past its deepest dependency, in plan order', () => {
  const cols = stageColumns([st('Build'), st('Lint'), st('Test', ['Build']), st('Deploy_staging', ['build', 'Test']), st('Docs', ['Lint'])]);
  assert.deepEqual(
    cols.map((c) => c.map((s) => s.name)),
    [['Build', 'Lint'], ['Test', 'Docs'], ['Deploy_staging']],
  );
});

test('track: the line runs solid into stages that ran, dashed ahead, and stops after a failure', () => {
  assert.deepEqual(track({ status: 'completed', result: 'Succeeded' }), { into: 'ran', out: 'ran' });
  assert.deepEqual(track({ status: 'waiting', waitingReason: 'approval' }), { into: 'ran', out: 'ahead' });
  assert.deepEqual(track({ status: 'running' }), { into: 'ran', out: 'ahead' });
  assert.deepEqual(track({ status: 'completed', result: 'Failed' }), { into: 'ran', out: 'stop' });
  assert.deepEqual(track({ status: 'completed', result: 'Skipped' }), { into: 'ahead', out: 'ahead' });
  assert.deepEqual(track({ status: 'pending' }), { into: 'ahead', out: 'ahead' });
});

const line = (stepSeq, lineNo, text) => ({ stepSeq, lineNo, text });

test('targetLine opens an error at the ##[error] line holding its message, else the first error, else the last line', () => {
  const lines = [line(1, 1, 'ok'), line(2, 1, '##[error]restore failed'), line(2, 2, 'Process: exit code 1'), line(2, 3, '##[error]Process completed with exit code 1.'), line(3, 1, 'next')];
  assert.equal(targetLine(lines, { seq: 2, message: 'exit code 1' }, false), '2:3');
  assert.equal(targetLine(lines, { seq: 2, message: 'disk full' }, false), '2:1');
  assert.equal(targetLine([line(2, 1, 'a'), line(2, 2, 'b'), line(3, 1, 'c')], { seq: 2, message: 'x' }, false), '2:2');
  assert.equal(targetLine(lines, { seq: 2 }, false), '2:1', 'a step opens at its first line');
});

test('targetLine waits for more lines until the step is complete', () => {
  const partial = [line(2, 1, '##[error]restore failed')];
  assert.equal(targetLine(partial, { seq: 2, message: 'exit code 1' }, false), undefined);
  assert.equal(targetLine(partial, { seq: 2, message: 'exit code 1' }, true), '2:1');
  assert.equal(targetLine([line(1, 1, 'a')], { seq: 2 }, false), undefined);
  assert.equal(targetLine([line(1, 1, 'a')], { seq: 2 }, true), null, 'a step with no lines has no target');
});

test('after orders event ids by step, then line', () => {
  assert.equal(after('3:42', '3:41'), true);
  assert.equal(after('4:1', '3:41'), true);
  assert.equal(after('3:41', '3:41'), false);
  assert.equal(after('3:9', '3:41'), false);
  assert.equal(after('1:1', null), true);
});

test('dispatchGrid: one row per batch, one cell per target, outcome hooks under their target', () => {
  const d = (id, hook, batchNo, resource, result) => ({ id, hook, batchNo, resource, agent: resource, status: 'completed', result });
  const grid = dispatchGrid([
    d(1, 'lifecycle', 1, 'web-01', 'Succeeded'),
    d(2, 'lifecycle', 2, 'web-02', 'Failed'),
    d(3, 'lifecycle', 3, 'web-03', 'Skipped'),
    d(4, 'on_failure', 2, 'web-02', 'Succeeded'),
  ]);
  assert.deepEqual(
    grid.map((b) => [b.batchNo, b.targets.map((t) => [t.resource, t.dispatches.map((x) => x.id)])]),
    [
      [1, [['web-01', [1]]]],
      [2, [['web-02', [2, 4]]]],
      [3, [['web-03', [3]]]],
    ],
  );
  assert.equal(dispatchGrid([{ id: 9, hook: 'job', status: 'running' }]), null, 'not a VM deployment');
});

test('errorIssues lists every error as stage > job > step: message, with where its log is', () => {
  const timeline = {
    stages: [
      {
        name: 'Build',
        jobs: [
          {
            name: 'Test',
            instance: 'linux',
            issues: [{ type: 'warning', message: 'slow' }],
            dispatches: [
              {
                id: 7,
                steps: [
                  { seq: 1, name: 'Checkout', issues: [{ type: 'warning', message: 'w' }] },
                  { seq: 2, name: 'Run script', issues: [{ type: 'error', message: 'exit code 1' }] },
                ],
              },
            ],
          },
        ],
      },
      { name: 'Deploy', jobs: [{ name: 'IIS', issues: [{ type: 'error', message: 'check failed' }], dispatches: [] }] },
    ],
  };
  assert.deepEqual(errorIssues(timeline), [
    { where: 'Build > Test (linux) > Run script', message: 'exit code 1', dispatchId: 7, seq: 2 },
    { where: 'Deploy > IIS', message: 'check failed' },
  ]);
});

test('bytes reads sizes in binary units with one decimal', () => {
  assert.equal(bytes(512), '512 B');
  assert.equal(bytes(48213377), '46.0 MB');
  assert.equal(bytes(1536), '1.5 KB');
});

test('autoPick opens the running step, else the first failed step, else nothing', () => {
  const tl = (dispatches) => ({ stages: [{ name: 'Build', jobs: [{ name: 'Test', dispatches }] }] });
  const done = { id: 1, status: 'completed', steps: [{ seq: 1, status: 'completed', result: 'Succeeded' }, { seq: 2, status: 'completed', result: 'Failed' }] };
  const running = { id: 2, status: 'running', steps: [{ seq: 1, status: 'completed', result: 'Succeeded' }, { seq: 2, status: 'running' }] };
  assert.deepEqual(autoPick(tl([done, running])), { dispatchId: 2, seq: 2 });
  assert.deepEqual(autoPick(tl([done])), { dispatchId: 1, seq: 2 });
  assert.deepEqual(autoPick(tl([{ id: 3, status: 'running', steps: [] }])), { dispatchId: 3, seq: null });
  assert.equal(autoPick(tl([{ id: 4, status: 'completed', steps: [{ seq: 1, result: 'Succeeded' }] }])), null);
});

test('locate names where a dispatch log is', () => {
  const timeline = { stages: [{ name: 'Deploy', jobs: [{ name: 'IIS', dispatches: [{ id: 5, resource: 'web-01', steps: [{ seq: 1, name: 'Stop pool' }] }] }] }] };
  assert.equal(locate(timeline, { dispatchId: 5, seq: 1 }).path, 'Deploy > IIS on web-01 > Stop pool');
  assert.equal(locate(timeline, { dispatchId: 5, seq: null }).path, 'Deploy > IIS on web-01');
  assert.equal(locate(timeline, { dispatchId: 9, seq: 1 }), null);
});

test('the implicit __default stage and job read as Default, and paths leave them out', () => {
  assert.equal(named('__default'), 'Default');
  assert.equal(named('Build'), 'Build');
  assert.equal(jobName({ name: '__default', instance: '' }), 'Default');
  assert.equal(jobName({ name: 'Ship', instance: 'eu' }), 'Ship (eu)');
  assert.equal(path('__default', '__default', 'Run unit tests'), 'Run unit tests');
  assert.equal(path('Deploy', 'Web', ''), 'Deploy > Web');
});

const ap = (status, over = {}) => ({ id: 1, status, environment: 'production', stage: 'Deploy_production', canApprove: false, ...over });

test('AE21: banner words one or several pending approvals, actionable or not', () => {
  assert.deepEqual(banner([ap('pending', { canApprove: true })]), { text: '1 approval needs your review before this run can continue to production', review: true });
  assert.deepEqual(banner([ap('pending')]), { text: 'Waiting for 1 approval before production', review: false });
  assert.deepEqual(banner([ap('pending', { id: 1 }), ap('pending', { id: 2, environment: 'staging', stage: 'Deploy_staging' })]), {
    text: 'Waiting for 2 approvals before production and staging',
    review: false,
  });
  assert.deepEqual(banner([ap('pending', { id: 1, canApprove: true }), ap('pending', { id: 2, canApprove: true })]), {
    text: '2 approvals need your review before this run can continue to production',
    review: true,
  });
  // R82: the actionable ones are counted when the user can act on any; a manual approval names its stage.
  assert.deepEqual(banner([ap('pending', { id: 1, canApprove: true, environment: undefined, stage: 'Release', job: 'Sign' }), ap('pending', { id: 2 })]), {
    text: '1 approval needs your review before this run can continue to Release',
    review: true,
  });
  assert.equal(banner([ap('approved'), ap('rejected')]), null);
  assert.equal(banner([]), null);
});

const job = (status, result = null) => ({ status, result });

test('jobsLine reads "n of m jobs completed", or Failed for a failed stage', () => {
  assert.equal(jobsLine({ status: 'running', jobs: [job('completed', 'Succeeded'), job('running')] }, 2), '1 of 2 jobs completed');
  assert.equal(jobsLine({ status: 'completed', result: 'Succeeded', jobs: [job('completed', 'Succeeded')] }, 1), '1 of 1 jobs completed');
  assert.equal(jobsLine({ status: 'completed', result: 'Failed', jobs: [job('completed', 'Failed'), job('completed', 'Succeeded')] }, 2), 'Failed');
  assert.equal(jobsLine({ status: 'pending', jobs: [] }, 3), '0 of 3 jobs completed', 'a stage not started counts its planned jobs');
});

test('approvalsLine reads "n of m approved" for a stage that had approvals', () => {
  assert.equal(approvalsLine([ap('approved'), ap('pending')]), '1 of 2 approved');
  assert.equal(approvalsLine([ap('pending')]), '0 of 1 approved');
  assert.equal(approvalsLine([]), null);
});

test('R86: checksLine counts the pending approvals and lock waits of a waiting stage', () => {
  const waiting = (reason) => ({ status: 'waiting', waitingReason: reason });
  assert.equal(checksLine(waiting('approval'), [ap('pending'), ap('approved')]), '1 check in progress');
  assert.equal(checksLine(waiting('approval'), [ap('pending', { id: 1 }), ap('pending', { id: 2 })]), '2 checks in progress');
  assert.equal(checksLine(waiting('lock'), []), '1 check in progress');
  assert.equal(checksLine({ status: 'running' }, [ap('pending')]), null);
  assert.equal(checksLine(waiting('manual'), []), null, 'a manual start is not a check');
});

const row = (name, attempt, extra = {}) => ({ name, attempt, status: 'completed', result: 'Succeeded', jobs: [], ...extra });

test('attempts: a card shows the picked attempt, else the newest; superseded rows leave the current timeline', () => {
  const stages = [row('Build', 1), row('Test', 2), row('test', 1, { supersededAt: '2026-10-01T00:00:00Z' }), row('Deploy', 1)];
  const tests = attemptsOf(stages, 'Test');
  assert.deepEqual(tests.map((a) => a.attempt), [1, 2], 'oldest first, names match without case');
  assert.equal(shownAttempt(tests, undefined).attempt, 2);
  assert.equal(shownAttempt(tests, 1).attempt, 1);
  assert.equal(shownAttempt(tests, 7).attempt, 2, 'an unknown pick falls back to the newest');
  assert.equal(attemptLine(tests, tests[1]), 'Attempt 2 of 2');
  assert.equal(attemptLine(tests, tests[0]), 'Attempt 1 of 2');
  assert.equal(attemptLine(attemptsOf(stages, 'Build'), stages[0]), null);
  assert.deepEqual(currentStages({ stages }).stages.map((s) => `${s.name}${s.attempt}`), ['Build1', 'Test2', 'Deploy1']);
});

test('rerunButtons: which controls a stage card gets (design 6.4)', () => {
  const ok = { status: 'completed', result: 'Succeeded', jobs: [job('completed', 'Succeeded')] };
  const base = { runDone: true, allowed: true, last: false };
  assert.deepEqual(rerunButtons({ stage: ok, ...base }), [{ mode: 'stage', label: 'Rerun just this stage', more: [{ mode: 'all', label: 'Rerun all jobs' }] }]);
  assert.deepEqual(rerunButtons({ stage: ok, ...base, last: true }), [{ mode: 'stage', label: 'Rerun Stage' }]);
  const bad = { status: 'completed', result: 'Failed', jobs: [job('completed', 'Failed'), job('completed', 'Succeeded')] };
  assert.deepEqual(rerunButtons({ stage: bad, ...base }).map((b) => b.mode), ['failed', 'all']);
  assert.deepEqual(rerunButtons({ stage: { ...bad, result: 'Canceled', jobs: [job('completed', 'Canceled')] }, ...base }).map((b) => b.label), ['Rerun failed jobs', 'Rerun all jobs']);
  assert.deepEqual(rerunButtons({ stage: { ...bad, jobs: [job('completed', 'Succeeded')] }, ...base }).map((b) => b.mode), ['all'], 'a failed stage with no failed job offers only all');
  assert.deepEqual(rerunButtons({ stage: { ...ok, result: 'SucceededWithIssues' }, ...base }).map((b) => b.mode), ['stage']);
  for (const stage of [{ ...ok, result: 'Skipped' }, { ...ok, status: 'running' }, { ...ok, supersededAt: '2026-10-01T00:00:00Z' }]) {
    assert.deepEqual(rerunButtons({ stage, ...base }), []);
  }
  assert.deepEqual(rerunButtons({ stage: ok, ...base, runDone: false }), [], 'an unfinished run');
  assert.deepEqual(rerunButtons({ stage: ok, ...base, allowed: false }), [], 'no runs.rerun');
});

test('rerunButtons: a stage whose inputs retention removed keeps its buttons, disabled with the reason', () => {
  const why = 'Retention removed the logs, variables or artifacts of Build, which stage Deploy reads from, so it cannot be rerun.';
  const base = { runDone: true, allowed: true, last: false };
  const ok = { status: 'completed', result: 'Succeeded', jobs: [job('completed', 'Succeeded')], rerunBlocked: why };
  assert.deepEqual(rerunButtons({ stage: ok, ...base }), [{ mode: 'stage', label: 'Rerun just this stage', blocked: why }], 'no menu behind a blocked button');
  const bad = { status: 'completed', result: 'Failed', jobs: [job('completed', 'Failed')], rerunBlocked: why };
  assert.ok(rerunButtons({ stage: bad, ...base }).every((b) => b.blocked === why));
  assert.deepEqual(rerunButtons({ stage: { ...ok, rerunBlocked: '' }, ...base }).map((b) => b.blocked), [undefined]);
  assert.deepEqual(rerunButtons({ stage: ok, ...base, allowed: false }), [], 'still none without runs.rerun');
});

test('isLastStage: no other stage depends on it; deploysTo names the plan environments', () => {
  const plan = [{ name: 'Build' }, { name: 'Test', dependsOn: ['build'] }, { name: 'Deploy', dependsOn: ['Test'] }];
  assert.deepEqual(plan.map((s) => isLastStage(plan, s.name)), [false, false, true]);
  assert.deepEqual(deploysTo({ jobs: [{ name: 'a' }, { environment: { name: 'prod' } }, { environment: { name: 'prod' } }] }), ['prod']);
  assert.deepEqual(deploysTo(undefined), []);
});

test('cardLine, passedLine, artifactsLine: the stage card counts', () => {
  const j = (status, result) => ({ status, result, startedAt: status === 'pending' ? null : '2026-10-01T00:00:00Z' });
  assert.equal(cardLine({ status: 'completed', result: 'Succeeded', jobs: [j('completed', 'Succeeded')] }, 1), '1 job completed');
  assert.equal(cardLine({ status: 'completed', result: 'Succeeded', jobs: [j('completed'), j('completed')] }, 2), '2 jobs completed');
  assert.equal(cardLine({ status: 'running', jobs: [j('completed'), j('running')] }, 2), '1 of 2 jobs completed');
  assert.equal(cardLine({ status: 'completed', result: 'Failed', jobs: [j('completed', 'Failed')] }, 1), 'Failed');
  assert.equal(cardLine({ status: 'waiting', waitingReason: 'approval', jobs: [] }, 1), 'Waiting for approval');
  assert.equal(cardLine({ status: 'pending', jobs: [] }, 3), '0 of 3 jobs completed');
  const queued = { status: 'running', dispatches: [{ status: 'queued' }] };
  assert.equal(cardLine({ status: 'running', jobs: [queued] }, 1), 'Waiting for an agent');
  assert.equal(cardLine({ status: 'running', jobs: [queued, j('running')] }, 2), '0 of 2 jobs completed', 'another job runs');
  const past = { status: 'completed', result: 'Succeeded', checks: 2, jobs: [j('completed')] };
  assert.equal(passedLine(past), '2 checks passed');
  assert.equal(passedLine({ ...past, checks: 1 }), '1 check passed');
  assert.equal(passedLine({ ...past, checks: 0 }), null);
  assert.equal(passedLine({ ...past, status: 'waiting', jobs: [] }), null, 'a stage still at its gate passed nothing');
  assert.equal(passedLine({ ...past, jobs: [j('pending')] }), null, 'a stage no job of which started');
  assert.equal(artifactsLine(1), '1 artifact');
  assert.equal(artifactsLine(3), '3 artifacts');
  assert.equal(artifactsLine(0), null);
});

test("leases: priority order, the banner sentence and the caller's own pin", () => {
  const l = (kind, label, over = {}) => ({ kind, label, id: kind === 'pin' ? 4 : null, createdBy: null, createdByUserId: null, ...over });
  const items = [l('recent', 'One of the 3 newest successful runs of P'), l('pin', 'Retained by Rita', { createdBy: 'Rita', createdByUserId: 7 }), l('environment', 'Deployed to production')];
  assert.deepEqual(sortLeases(items).map((x) => x.kind), ['pin', 'environment', 'recent']);
  assert.equal(retentionText({ retained: true, items }), 'Retained by Rita, and 2 other leases');
  assert.equal(retentionText({ retained: true, items: [items[0]] }), 'One of the 3 newest successful runs of P');
  assert.equal(retentionText({ retained: true, items: [items[1], items[2]] }), 'Retained by Rita, and 1 other lease');
  assert.equal(retentionText({ retained: false, items: [] }), null);
  assert.equal(myPin({ items }, 7).id, 4);
  assert.equal(myPin({ items }, 8), undefined);
  assert.equal(myPin({ items: [{ ...items[1], createdBy: 'Rita' }] }, undefined), undefined, 'the same display name is not the same user');
});

test('repositoryRows: self first, pipeline resources with their run', () => {
  const run = {
    repositories: [
      { alias: 'self', path: 'team/web', connection: 'web-git', ref: 'refs/heads/main', sha: 'a'.repeat(40) },
      { alias: 'tpl', path: 'team/tpl', connection: 'web-git', ref: 'refs/tags/v1', sha: 'b'.repeat(40) },
    ],
    resources: { self: { sha: 'a'.repeat(40) }, up: { pipeline: 'build-lib', run: 41 }, off: { pipeline: 'x' } },
  };
  const rows = repositoryRows(run);
  assert.deepEqual(rows.map((r) => [r.alias, r.path, r.ref, r.related]), [['self', 'team/web', 'main', null], ['tpl', 'team/tpl', 'v1', null], ['up', 'Pipeline build-lib', '', 41], ['off', 'Pipeline x', '', null]]);
  assert.equal(shortRef('refs/heads/feature/x'), 'feature/x');
  assert.deepEqual(repositorySummary(rows), { count: 4, names: ['team/web', 'team/tpl'], more: 2 });
  assert.deepEqual(repositorySummary([]), { count: 0, names: [], more: 0 });
});

test('deploymentRows: deployment jobs with their plan environment, and the current marker', () => {
  const run = { id: 9, pipelineId: 3, plan: { stages: [{ name: 'Deploy_prod', jobs: [{ name: 'Web', environment: { name: 'production' } }] }, { name: 'Build', jobs: [{ name: 'Compile' }] }] } };
  const web = { id: 2, name: 'Web', kind: 'deployment', status: 'completed', result: 'Succeeded', startedAt: 's', finishedAt: 'f', dispatches: [{ agent: 'web-01', resource: 'web-01' }, { agent: 'web-02', resource: 'web-02' }] };
  const tl = { stages: [{ name: 'Build', jobs: [{ id: 1, name: 'Compile', kind: 'job', dispatches: [] }] }, { name: 'Deploy_prod', jobs: [web] }] };
  const deployed = { environments: [{ id: 5, name: 'production' }], items: [{ pipelineId: 3, cells: { production: { live: { runId: 9 } } } }] };
  const [r] = deploymentRows(run, tl, deployed);
  assert.deepEqual([r.environment, r.environmentId, r.stage, r.job, r.targets, r.current], ['production', 5, 'Deploy_prod', 'Web', ['web-01', 'web-02'], true]);
  assert.equal(deploymentRows(run, tl, { ...deployed, items: [{ pipelineId: 3, cells: { production: { live: { runId: 12 } } } }] })[0].current, false);
  assert.equal(deploymentRows(run, tl, null)[0].current, false);
  assert.equal(deploymentRows(run, { stages: [tl.stages[0]] }, deployed).length, 0);
});

test('when reads a date and time in the given zone', () => {
  assert.equal(when('2026-10-24T10:46:00Z', 'UTC'), '24 Oct 2026, 10:46');
  assert.equal(when(null), '');
});

test('attemptSpan times the current attempt: a rerun clears finishedAt and moves the start to attemptStartedAt', () => {
  const first = { startedAt: '2026-10-24T10:00:00Z', finishedAt: '2026-10-24T10:05:00Z', attemptStartedAt: null };
  assert.deepEqual(attemptSpan(first), { start: '2026-10-24T10:00:00Z', end: '2026-10-24T10:05:00Z' });
  const rerun = { startedAt: '2026-10-24T10:00:00Z', finishedAt: null, attemptStartedAt: '2026-10-24T11:00:00Z', firstFinishedAt: '2026-10-24T10:05:00Z' };
  assert.deepEqual(attemptSpan(rerun), { start: '2026-10-24T11:00:00Z', end: null }, 'open: counts from the rerun, not from the first start');
  assert.deepEqual(attemptSpan({ ...rerun, finishedAt: '2026-10-24T11:02:00Z' }), { start: '2026-10-24T11:00:00Z', end: '2026-10-24T11:02:00Z' });
  assert.deepEqual(attemptSpan({ startedAt: null, finishedAt: null }), { start: null, end: null });
});

test('runPollMs backs the poll off to 15 s for a run parked on a person, 3 s otherwise', () => {
  const held = { status: 'running', waitingReason: 'approval' };
  assert.equal(runPollMs({ status: 'running' }), RUN_POLL_MS);
  assert.equal(runPollMs(held, [{ status: 'pending' }]), WAITING_POLL_MS);
  assert.equal(runPollMs(held, [{ status: 'approved' }, { status: 'pending' }]), WAITING_POLL_MS, 'another stage still waits');
  assert.equal(runPollMs({ status: 'running', waitingReason: 'manual' }, []), WAITING_POLL_MS, 'no approval moves a manual start');
  assert.equal(runPollMs({ status: 'queued' }), RUN_POLL_MS);
  assert.equal(runPollMs(undefined), RUN_POLL_MS, 'before the first read');
});

test('runPollMs stays at 3 s between the last approval and the sweep that starts the stage', () => {
  const held = { status: 'running', waitingReason: 'approval' };
  assert.equal(runPollMs(held, [{ status: 'approved' }]), RUN_POLL_MS, 'the held lamp must not sit there for 15 s');
  assert.equal(runPollMs(held, [{ status: 'rejected' }]), RUN_POLL_MS);
  assert.equal(runPollMs(held, null), WAITING_POLL_MS, 'approvals unread: the run is still parked');
  assert.equal(runPollMs(held, []), WAITING_POLL_MS, 'none shown at approvals.view Own is not none pending');
});

test('finalFresh: a completed run is read again after 30 s, a stale or running one at once', () => {
  const at = 1_000_000;
  const done = { run: { status: 'completed' }, at };
  assert.equal(finalFresh(done, at + 1000), true);
  assert.equal(finalFresh(done, at + FINAL_RECHECK_MS - 1), true);
  assert.equal(finalFresh(done, at + FINAL_RECHECK_MS), false, 'a rerun, pin or approval by someone else is picked up');
  assert.equal(finalFresh({ ...done, stale: true }, at + 1000), false);
  assert.equal(finalFresh({ run: { status: 'running' }, at }, at + 1000), false);
  assert.equal(finalFresh(null, at), false);
});

test('approvalsOfAttempt keeps the approvals of the attempt a stage card shows', () => {
  const a = (id, stageAttempt) => ({ id, stage: 'Deploy', stageAttempt });
  const all = [a(1, 1), a(2, 2), a(3, 2), { id: 4, stage: 'Deploy' }];
  assert.deepEqual(approvalsOfAttempt(all, 2).map((x) => x.id), [2, 3]);
  assert.deepEqual(approvalsOfAttempt(all, 1).map((x) => x.id), [1, 4], 'no stageAttempt means attempt 1');
  assert.deepEqual(approvalsOfAttempt(all, undefined).map((x) => x.id), [1, 4]);
  assert.equal(checksLine({ status: 'waiting' }, approvalsOfAttempt([{ ...a(5, 1), status: 'pending' }, { ...a(6, 2), status: 'pending' }], 2)), '1 check in progress');
});

test('withAttempt lists the earlier attempt of the stage a picked log belongs to', async () => {
  const { withAttempt } = await import('./run.js');
  const job = (id) => ({ id, name: 'j', dispatches: [{ id, steps: [] }] });
  const build = { name: 'Build', attempt: 1, jobs: [job(1)] };
  const deploy1 = { name: 'Deploy', attempt: 1, supersededAt: '2026-11-01T00:00:00Z', jobs: [job(2)] };
  const deploy2 = { name: 'Deploy', attempt: 2, jobs: [job(3)] };
  const timeline = { runId: 7, stages: [build, deploy2] };
  const history = [build, deploy1, deploy2];
  assert.deepEqual(withAttempt(timeline, history, 2).stages, [build, deploy1]);
  assert.equal(withAttempt(timeline, history, 3), timeline);
  assert.equal(withAttempt(timeline, history, null), timeline);
});

test('pollMs polls as before without the event stream, and only as a backstop with it', () => {
  const queued = { stages: [{ jobs: [{ dispatches: [{ status: 'queued' }] }] }] };
  const running = { stages: [{ jobs: [{ dispatches: [{ status: 'running' }] }] }] };
  assert.equal(pollMs(false, { status: 'running' }, null, running), RUN_POLL_MS);
  assert.equal(pollMs(false, { status: 'running', waitingReason: 'manual' }, [], running), WAITING_POLL_MS);
  assert.equal(pollMs(true, { status: 'running' }, null, running), STREAM_BACKSTOP_MS);
  assert.equal(pollMs(true, { status: 'running' }, null, queued), QUEUE_POLL_MS, 'why a job waits changes with other runs');
  assert.equal(hasQueuedDispatch(undefined), false);
  assert.equal(hasQueuedDispatch({ stages: [{ jobs: [] }] }), false);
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
