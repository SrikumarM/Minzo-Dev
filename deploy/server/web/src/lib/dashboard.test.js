// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { allPages, approvalStatus, dashboardTab, dashboardTabs, deliveryPath, expiry, firstErrorText, offlineTargets, overviewTabs, seesApprovals } from './dashboard.js';

test('seesApprovals is true when approvals.view is held globally or in any project', () => {
  assert.equal(seesApprovals({ global: { 'approvals.view': true }, projects: {} }), true);
  assert.equal(seesApprovals({ global: {}, projects: { web: { 'runs.view': true }, ops: { 'approvals.view': true } } }), true);
  assert.equal(seesApprovals({ global: {}, projects: { web: { 'runs.view': true } } }), false);
  assert.equal(seesApprovals({ global: {}, projects: {} }), false);
});

test('allPages follows nextCursor and asks for full pages', async () => {
  const asked = [];
  const pages = {
    '/api/approvals?status=pending&limit=200': { items: [{ id: 3 }, { id: 2 }], nextCursor: 'c2' },
    '/api/approvals?status=pending&limit=200&cursor=c2': { items: [{ id: 1 }], nextCursor: null },
    '/api/pools?limit=200': { items: [{ id: 9 }], nextCursor: null },
  };
  const get = async (path) => (asked.push(path), pages[path]);
  assert.deepEqual(await allPages(get, '/api/approvals?status=pending'), [{ id: 3 }, { id: 2 }, { id: 1 }]);
  assert.deepEqual(await allPages(get, '/api/pools'), [{ id: 9 }]);
  assert.equal(asked.length, 3);
});

test('firstErrorText joins the non-empty parts as stage > job > step: message', () => {
  assert.equal(firstErrorText({ stage: 'Deploy_dev', job: 'SetUp', step: 'Run script', message: 'exit code 1' }), 'Deploy_dev > SetUp > Run script: exit code 1');
  assert.equal(firstErrorText({ stage: 'Deploy_dev', job: 'SetUp', step: '', message: 'target offline: web-04' }), 'Deploy_dev > SetUp: target offline: web-04');
  assert.equal(firstErrorText({ stage: '', job: '', step: '', message: 'pipeline.yml: unknown key' }), 'pipeline.yml: unknown key');
  assert.equal(firstErrorText({ stage: '__default', job: '__default', step: 'Run unit tests', message: 'failed' }), 'Run unit tests: failed');
  assert.equal(firstErrorText(null), '');
});

test('expiry warns under one hour and reads the time left', () => {
  const now = Date.parse('2026-10-23T10:00:00Z');
  assert.deepEqual(expiry('2026-10-23T10:58:00Z', now), { text: 'Expires in 58 min', soon: true });
  assert.deepEqual(expiry('2026-10-23T16:58:00Z', now), { text: 'Expires in 6 h 58 min', soon: false });
  assert.deepEqual(expiry('2026-10-23T11:00:00Z', now), { text: 'Expires in 1 h', soon: false });
  assert.deepEqual(expiry('2026-10-23T09:59:00Z', now), { text: 'Expiring now', soon: true });
});

test('offlineTargets lists enabled offline agents once, with every environment they serve', () => {
  const staging = { id: 1, name: 'staging' };
  const production = { id: 2, name: 'production' };
  const web04 = { id: 34, name: 'web-04', agentId: 60, agentStatus: 'offline', enabled: true };
  const got = offlineTargets([
    { environment: staging, resources: [web04, { id: 31, name: 'web-01', agentId: 57, agentStatus: 'idle', enabled: true }] },
    {
      environment: production,
      resources: [
        { ...web04, id: 40 },
        { id: 41, name: 'db-01', agentId: 61, agentStatus: 'offline', enabled: false },
        { id: 42, name: 'app-02', agentId: 62, agentStatus: 'offline', enabled: true },
        {
          id: 43, name: 'iis', agentId: 0, agentStatus: '', enabled: false, kind: 'pool', poolId: 5, agents: 3, onlineAgents: 1,
          poolAgents: [
            { agentId: 70, name: 'iis-01', state: 'offline', enabled: true },
            { agentId: 71, name: 'iis-02', state: 'offline', enabled: false },
            { agentId: 72, name: 'iis-03', state: 'idle', enabled: true },
            { agentId: 62, name: 'app-02', state: 'offline', enabled: true },
          ],
        },
      ],
    },
  ]);
  assert.deepEqual(got, [
    { agentId: 62, name: 'app-02', environments: [production] },
    { agentId: 70, name: 'iis-01', environments: [production] },
    { agentId: 60, name: 'web-04', environments: [staging, production] },
  ]);
});

test('approvalStatus gives every approval status a label and a lamp', () => {
  assert.deepEqual(approvalStatus('pending'), { label: 'Pending approval', lamp: 'held' });
  assert.deepEqual(approvalStatus('approved'), { label: 'Approved', lamp: 'succeeded' });
  assert.deepEqual(approvalStatus('rejected'), { label: 'Rejected', lamp: 'failed' });
  assert.deepEqual(approvalStatus('expired'), { label: 'Expired', lamp: 'skipped' });
  assert.deepEqual(approvalStatus('canceled'), { label: 'Canceled', lamp: 'canceled' });
});

// The tab strip: the labels of the six sections, and a bubble only where something needs a person.
const polls = (over = {}) => ({ reviews: { data: [] }, failing: { data: [] }, agents: { data: { pools: [], targets: [] } }, ...over });
const ids = (tabs) => tabs.map((t) => t.id);
const bubbles = (tabs) => tabs.filter((t) => t.count != null || t.failed).map((t) => ({ id: t.id, count: t.count, unit: t.unit, tone: t.tone, failed: t.failed }));

test('dashboardTabs names every section and bubbles none of them while nothing needs a person', () => {
  const tabs = dashboardTabs(polls(), { mayReview: true, pools: true });
  assert.deepEqual(ids(tabs), ['recent', 'health', 'reviews', 'failing', 'deployed', 'agents']);
  assert.deepEqual(
    tabs.map((t) => t.label),
    ['Recent runs', 'Pipeline health', 'Waiting for your review', 'Failing pipelines', "What's deployed where", 'Agents'],
  );
  assert.deepEqual(bubbles(tabs), [], 'an empty section shows no zero');
  // Loading is the same: no number until its poll answers.
  assert.deepEqual(bubbles(dashboardTabs(polls({ failing: { data: undefined, error: null } }), { mayReview: true, pools: true })), []);
});

test('dashboardTabs bubbles the approvals waiting, the failing pipelines and the offline agents', () => {
  const tabs = dashboardTabs(
    polls({
      reviews: { data: [{ id: 1 }, { id: 2 }] },
      failing: { data: [{ id: 7 }] },
      agents: { data: { pools: [{ agents: { idle: 2, busy: 0, offline: 3, disabled: 0 } }, { agents: { idle: 0, busy: 1, offline: 1, disabled: 0 } }], targets: [{ agentId: 60 }] } },
    }),
    { mayReview: true, pools: true },
  );
  assert.deepEqual(bubbles(tabs), [
    { id: 'reviews', count: 2, unit: 'waiting', tone: 'wait', failed: undefined },
    { id: 'failing', count: 1, unit: 'failing', tone: 'bad', failed: undefined },
    // Every offline agent of every pool, as the Overview counts them, not that plus the one target.
    { id: 'agents', count: 4, unit: 'offline', tone: 'warn', failed: undefined },
  ]);
});

test('dashboardTabs counts offline deployment targets for a caller who may not read the pools', () => {
  const data = { pools: [], targets: [{ agentId: 60 }, { agentId: 62 }] };
  const tabs = dashboardTabs(polls({ agents: { data } }), { mayReview: false, pools: false });
  assert.deepEqual(ids(tabs), ['recent', 'health', 'failing', 'deployed', 'agents'], 'no reviews tab without approvals.view');
  assert.deepEqual(bubbles(tabs), [{ id: 'agents', count: 2, unit: 'offline targets', tone: 'warn', failed: undefined }]);
});

test('dashboardTabs marks a section whose count could not be read, not as a quiet one', () => {
  const tabs = dashboardTabs(polls({ failing: { data: [{ id: 7 }], error: new Error('down') } }), { mayReview: true, pools: true });
  assert.deepEqual(bubbles(tabs), [{ id: 'failing', count: undefined, unit: undefined, tone: undefined, failed: true }], 'the stale count is not shown either');
});

test('dashboardTab opens what ?tab= names, else Recent runs', () => {
  const tabs = dashboardTabs(polls(), { mayReview: true, pools: true });
  assert.equal(dashboardTab(tabs, 'agents'), 'agents');
  assert.equal(dashboardTab(tabs, null), 'recent', 'no ?tab= at all');
  assert.equal(dashboardTab(tabs, 'nope'), 'recent');
  assert.equal(dashboardTab(dashboardTabs(polls(), { mayReview: false, pools: false }), 'reviews'), 'recent', 'a tab this caller does not get');
});

// The delivery path: three answers meet in one card, and each of them can disagree with the others.
const envs = [
  { id: 2, project: 'web', name: 'Production', position: 2, production: true, resources: 3, lastDeployment: { runId: 10, status: 'completed', result: 'Failed', sourceMessage: 'hotfix: promo rounding' } },
  { id: 1, project: 'web', name: 'staging', position: 1, production: false, resources: 0, lastDeployment: { runId: 5, status: 'completed', result: 'Succeeded', sourceMessage: 'release 2.15' } },
];
const cell = (runId, buildNumber, extra = {}) => ({ live: { runId, buildNumber, sourceSha: 'cd5e0cd77f17eede', startedAt: '2026-11-24T02:18:21Z', finishedAt: null, ...extra }, mixed: null });

test('deliveryPath orders the path by position and takes the live build from the deployments answer', () => {
  const deployments = {
    items: [
      { pipelineId: 3, pipeline: 'dash-approve', cells: { staging: cell(5, '20261124.1', { finishedAt: '2026-11-24T02:18:22Z' }) } },
      { pipelineId: 4, pipeline: 'deploy-halt', cells: { production: cell(8, '20261124.1', { finishedAt: '2026-11-24T02:18:23Z' }) } },
    ],
  };
  const path = deliveryPath({ environments: envs, deployments, approvals: [], project: 'web' });
  assert.deepEqual(
    path.map((c) => [c.name, c.live.buildNumber, c.live.pipeline, c.status.label, c.targets, c.production]),
    [
      ['staging', '20261124.1', 'dash-approve', 'Deployed', 0, false],
      // the last attempt on production failed, which the live build alone cannot say: the live
      // build is by definition a deployment that succeeded, and it is an older run than run 10
      ['Production', '20261124.1', 'deploy-halt', 'Last deploy failed', 3, true],
    ],
  );
  // the message belongs to lastDeployment's run, so it only reads where that is the live run
  assert.equal(path[0].message, 'release 2.15');
  assert.equal(path[1].message, null, "another run's commit message is not hung under this build");
});

test('deliveryPath takes the newest live build of the pipelines that deploy to one environment', () => {
  const deployments = {
    items: [
      { pipelineId: 7, pipeline: 'older', cells: { Staging: cell(4, '20261124.1', { finishedAt: '2026-11-24T01:00:00Z' }) } },
      { pipelineId: 8, pipeline: 'newer', cells: { staging: cell(6, '20261124.3', { finishedAt: '2026-11-24T03:00:00Z' }) } },
      { pipelineId: 9, pipeline: 'running', cells: { staging: cell(7, '20261124.4', { startedAt: '2026-11-24T02:00:00Z' }) } },
    ],
  };
  const [staging] = deliveryPath({ environments: [envs[1]], deployments, approvals: [], project: 'web' });
  // environment names ignore case, as the server compares them, and a cell with no finishedAt is
  // judged on the time it started rather than falling to the bottom of the order
  assert.equal(staging.live.pipeline, 'newer');
});

test('deliveryPath words every state an environment can be in, loudest first', () => {
  const only = (environments, deployments, approvals = []) => deliveryPath({ environments, deployments, approvals, project: 'web' })[0];
  const staging = (extra) => [{ ...envs[1], ...extra }];
  const deployed = { items: [{ pipelineId: 1, pipeline: 'p', cells: { staging: cell(5, '1') } }] };
  const waits = [{ id: 1, project: 'WEB', environment: 'STAGING', runId: 5 }];
  assert.equal(only(staging(), deployed, waits).status.label, 'Waiting for approval');
  assert.deepEqual(only(staging(), deployed, waits).waiting, waits, 'the strip only carries this environment of this project');
  assert.deepEqual(only(staging(), deployed, [{ id: 2, project: 'other', environment: 'staging' }]).waiting, []);
  assert.deepEqual(only(staging(), deployed, [{ id: 3, project: 'web', environment: null, job: 'Sign off' }]).waiting, [], 'a manual approval waits on a job, not here');
  assert.equal(only(staging({ lastDeployment: { runId: 9, status: 'running', result: null } }), deployed).status.label, 'Running');
  assert.equal(only(staging({ lastDeployment: { runId: 9, status: 'running', result: null, waitingReason: 'lock' } }), deployed).status.label, 'Waiting for lock');
  assert.equal(only(staging({ lastDeployment: null }), deployed).status.label, 'Deployed');
  assert.deepEqual(only(staging({ lastDeployment: null }), { items: [{ pipelineId: 1, pipeline: 'p', cells: { staging: { ...cell(5, '1'), mixed: { count: 1, total: 3 } } } }] }).status, {
    lamp: 'issues',
    label: 'Targets on different builds',
  });
  // nothing ever deployed here: idle, never the good-news green
  assert.deepEqual(only(staging({ lastDeployment: null }), { items: [] }).status, { lamp: 'skipped', label: 'Nothing deployed' });
  assert.equal(only(staging({ lastDeployment: null }), { items: [] }).live, null);
});

test('deliveryPath stands up to an answer that has not come back', () => {
  assert.deepEqual(deliveryPath({ environments: [], deployments: undefined, approvals: [], project: 'web' }), []);
  assert.deepEqual(deliveryPath({ project: 'web' }), []);
  const [one] = deliveryPath({ environments: [envs[1]], deployments: { items: [] }, project: 'web' });
  assert.deepEqual(one.waiting, []);
});

// The all-projects Overview's strip: the same bubble rule over one poll, and only one count.
const over = (data, error = null) => overviewTabs({ poll: { data, error } }, { mayReview: true });

test('overviewTabs names the Overview sections and bubbles nothing the chips above already say', () => {
  const tabs = over({ pools: [] });
  assert.deepEqual(ids(tabs), ['activity', 'reviews', 'projects', 'runs', 'pools']);
  assert.deepEqual(
    tabs.map((t) => t.label),
    ['Run activity', 'Waiting for your review', 'Projects', 'Recent runs', 'Agent pools'],
  );
  // the failing pipelines and the waiting approvals are in the alert chips row, not here
  assert.deepEqual(bubbles(tabs), []);
  assert.deepEqual(bubbles(over(undefined)), [], 'nothing until the poll answers');
  assert.equal(dashboardTab(tabs, null), 'activity', 'the bare /overview is the first section');
  assert.equal(dashboardTab(tabs, 'pools'), 'pools');
});

test('overviewTabs bubbles the offline agents of every pool, and nothing for a caller who reads none', () => {
  const pools = [{ agents: { idle: 2, busy: 0, offline: 3, disabled: 0 } }, { agents: { idle: 0, busy: 1, offline: 1, disabled: 0 } }];
  assert.deepEqual(bubbles(over({ pools })), [{ id: 'pools', count: 4, unit: 'offline', tone: 'warn', failed: undefined }]);
  // GET /api/pools is global (KTD5): without that role the screen reads no pool, which is not a
  // count of nought offline agents, so the tab carries no number and its panel says why
  assert.deepEqual(bubbles(over({ pools: null })), []);
  assert.deepEqual(bubbles(over({ pools: [] }, new Error('down'))), [{ id: 'pools', count: undefined, unit: undefined, tone: undefined, failed: true }]);
});

test('overviewTabs drops the reviews tab for a user who can decide no approval anywhere', () => {
  const tabs = overviewTabs({ poll: { data: { pools: [] }, error: null } }, { mayReview: false });
  assert.deepEqual(ids(tabs), ['activity', 'projects', 'runs', 'pools']);
  assert.equal(dashboardTab(tabs, 'reviews'), 'activity', 'an old link to a tab this caller does not get');
});
