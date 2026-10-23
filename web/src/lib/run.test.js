// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { after, approvalsLine, autoPick, banner, bytes, canRedeploy, checksLine, dispatchGrid, errorIssues, jobName, jobsLine, locate, named, path, stageColumns, targetLine, track } from './run.js';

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

const run = (over) => ({ result: 'Succeeded', isRedeploy: false, reason: 'IndividualCI', pullRequest: null, artifacts: [{ name: 'drop', pruned: false }], ...over });

test('canRedeploy follows section 6 plus the refusals the page can see (KTD6)', () => {
  assert.equal(canRedeploy(run()), true);
  assert.equal(canRedeploy(run({ artifacts: [] })), true, 'artifacts of pinned runs are the server\'s call');
  assert.equal(canRedeploy(run({ result: 'SucceededWithIssues' })), false);
  assert.equal(canRedeploy(run({ result: null })), false);
  assert.equal(canRedeploy(run({ isRedeploy: true })), false);
  assert.equal(canRedeploy(run({ reason: 'PullRequest', pullRequest: { number: 4 } })), false);
  assert.equal(canRedeploy(run({ artifacts: [{ name: 'drop', pruned: false }, { name: 'docs', pruned: true }] })), false);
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
