// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { deletionItems, pipelineDeletionBlocker, poolDeletionBlocker, poolDeletionItems, poolInUse, runDeletionBlocker, runDeletionItems } from './pipelines.js';

const size = (n) => `${n} B`;

test('deletionItems lists only what the preview counts', () => {
  const none = { runs: 1, artifacts: 0, artifactBytes: 0, retainedRuns: 0, deployments: [], downstreamPipelines: [] };
  assert.deepEqual(deletionItems(none, size), ['1 run with their logs and test results']);
  const all = {
    runs: 3,
    artifacts: 2,
    artifactBytes: 10,
    retainedRuns: 1,
    deployments: [
      { environment: 'staging', runs: 2 },
      { environment: 'prod', runs: 1 },
    ],
    downstreamPipelines: [{ project: 'p', name: 'web', runs: 1 }],
  };
  assert.deepEqual(deletionItems(all, size), [
    '3 runs with their logs and test results',
    '2 artifacts (10 B)',
    'Deployment history in environments staging, prod: they will show no deployment from this pipeline',
    '1 retained run loses its pin',
    'Downstream pipeline web can no longer redeploy runs that used its artifacts',
  ]);
});

test('poolDeletionItems names agents, their targets, and the tokens and robots it changes or deletes', () => {
  const bare = { agents: 0, resources: [], tokens: [], robots: [], deletedTokens: [], deletedRobots: [], activeDispatches: 0 };
  assert.deepEqual(poolDeletionItems(bare, 'linux'), [`Pipelines that name the pool fail their jobs with "pool 'linux' does not exist"`]);
  const items = poolDeletionItems(
    {
      ...bare,
      agents: 2,
      resources: [
        { project: 'platform', environment: 'production', name: 'a1' },
        { project: 'platform', environment: 'production', name: 'a2' },
        { project: 'web', environment: 'staging', name: 'b1' },
      ],
      tokens: ['ci', 'only'],
      deletedTokens: ['only', 'old'],
      robots: ['r1', 'r2'],
    },
    'linux',
  );
  assert.deepEqual(items.slice(0, 4), [
    '2 agents: deleted, and their credentials stop working',
    'Deployment targets platform/production: a1, a2; web/staging: b1: removed from their environments',
    'Registration token ci loses the pool',
    'Registration tokens only, old are deleted, since this is their only pool (one that still owns an agent in another pool is revoked instead)',
  ]);
  assert.equal(items[4], 'Robots r1, r2 lose the pool');
  assert.equal(items.length, 6);
});

test('poolInUse and poolDeletionBlocker: jobs and missing All-scope permissions block', () => {
  const bare = { agents: 0, resources: [], tokens: [], robots: [], deletedTokens: [], deletedRobots: [], activeDispatches: 0 };
  const all = () => 'all';
  assert.equal(poolInUse({ ...bare, deletedTokens: ['x'] }), false, 'a token whose only pool it is goes with a plain delete');
  assert.equal(poolInUse({ ...bare, tokens: ['x'] }), true);
  assert.equal(poolDeletionBlocker({ ...bare, agents: 1, deletedTokens: ['t'], deletedRobots: ['r'] }, all), '');
  assert.match(poolDeletionBlocker({ ...bare, activeDispatches: 1 }, all), /^1 job is queued or running/);
  const own = (p) => (p === 'agents.delete' ? 'own' : undefined);
  assert.equal(
    poolDeletionBlocker({ ...bare, agents: 1, deletedTokens: ['t'], deletedRobots: ['r'] }, own),
    'Deleting this pool needs agents.delete, regtokens.revoke, robots.revoke at All scope, which you do not hold.',
  );
});

test('pipelineDeletionBlocker names unfinished runs, downstream readers and a just-finished run', () => {
  assert.equal(pipelineDeletionBlocker({ activeRuns: 0, downstreamActive: 0, finishing: 0 }), '');
  const all = pipelineDeletionBlocker({ activeRuns: 2, downstreamActive: 1, finishing: 1 });
  assert.match(all, /^2 runs of this pipeline have not finished/);
  assert.match(all, /1 run of other pipelines still reads its artifacts/);
  assert.match(all, /has just finished\. Try again in a moment\.$/);
});

test('runDeletionItems names artifacts, environments with the current one, and downstream runs', () => {
  const bare = { active: false, retained: false, artifacts: 0, artifactBytes: 0, deployments: [], downstreamRuns: [], redeployRuns: [] };
  assert.deepEqual(runDeletionItems(bare, size), ['Its logs and test results']);
  const full = {
    ...bare,
    artifacts: 1,
    artifactBytes: 5,
    deployments: [
      { environment: 'staging', current: false },
      { environment: 'production', current: true },
    ],
    downstreamRuns: [{ id: 9, project: 'web', pipeline: 'api', number: 4 }],
  };
  assert.deepEqual(runDeletionItems(full, size), [
    'Its logs, test results and 1 artifact (5 B)',
    'Environments staging, production lose this deployment from their history; production, where it is the current deployment, shows the previous one',
    'Downstream run api #4 can no longer redeploy with its artifacts',
  ]);
});

test('runDeletionBlocker says what to do for each blocker', () => {
  const bare = { active: false, retained: false, redeployRuns: [] };
  assert.equal(runDeletionBlocker(bare), '');
  assert.match(runDeletionBlocker({ ...bare, active: true }), /^The run has not finished\. Cancel it/);
  assert.match(runDeletionBlocker({ ...bare, retained: true }), /Release the pin first/);
  assert.equal(runDeletionBlocker({ ...bare, redeployRuns: [5, 7] }), 'Redeploy runs #5, #7 were made from this run. Delete them first.');
  assert.match(runDeletionBlocker({ ...bare, downstreamActive: true }), /^Runs of other pipelines still read its artifacts/);
  assert.equal(runDeletionBlocker({ ...bare, finishing: true }), 'The run has just finished. Try again in a moment.');
});
