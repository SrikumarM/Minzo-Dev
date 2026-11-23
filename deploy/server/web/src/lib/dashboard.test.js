// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { allPages, approvalStatus, dashboardTab, dashboardTabs, expiry, firstErrorText, offlineTargets } from './dashboard.js';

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
      ],
    },
  ]);
  assert.deepEqual(got, [
    { agentId: 62, name: 'app-02', environments: [production] },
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

// The tab strip: the labels of the five sections, and a bubble only where something needs a person.
const polls = (over = {}) => ({ reviews: { data: [] }, failing: { data: [] }, agents: { data: { pools: [], targets: [] } }, ...over });
const ids = (tabs) => tabs.map((t) => t.id);
const bubbles = (tabs) => tabs.filter((t) => t.count != null || t.failed).map((t) => ({ id: t.id, count: t.count, unit: t.unit, tone: t.tone, failed: t.failed }));

test('dashboardTabs names every section and bubbles none of them while nothing needs a person', () => {
  const tabs = dashboardTabs(polls(), { mayReview: true, pools: true });
  assert.deepEqual(ids(tabs), ['recent', 'reviews', 'failing', 'deployed', 'agents']);
  assert.deepEqual(
    tabs.map((t) => t.label),
    ['Recent runs', 'Waiting for your review', 'Failing pipelines', "What's deployed where", 'Agents'],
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
  assert.deepEqual(ids(tabs), ['recent', 'failing', 'deployed', 'agents'], 'no reviews tab without approvals.view');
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
