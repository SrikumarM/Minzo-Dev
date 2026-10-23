// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { allPages, approvalStatus, decidedOnly, expiry, firstErrorText, offlineTargets, oldestFirst } from './dashboard.js';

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

test('oldestFirst orders by request time, then id', () => {
  const list = [
    { id: 5, requestedAt: '2026-10-23T09:00:00Z' },
    { id: 2, requestedAt: '2026-10-22T09:00:00Z' },
    { id: 4, requestedAt: '2026-10-23T09:00:00Z' },
  ];
  assert.deepEqual(oldestFirst(list).map((a) => a.id), [2, 4, 5]);
});

test('decidedOnly keeps server order, drops pending and repeats', () => {
  const first = [{ id: 9, status: 'pending' }, { id: 8, status: 'approved' }, { id: 7, status: 'canceled' }];
  const older = [{ id: 7, status: 'canceled' }, { id: 6, status: 'rejected' }, { id: 5, status: 'expired' }];
  assert.deepEqual(decidedOnly(first, older).map((a) => a.id), [8, 7, 6, 5]);
});

test('approvalStatus gives every approval status a label and a lamp', () => {
  assert.deepEqual(approvalStatus('pending'), { label: 'Pending approval', lamp: 'held' });
  assert.deepEqual(approvalStatus('approved'), { label: 'Approved', lamp: 'succeeded' });
  assert.deepEqual(approvalStatus('rejected'), { label: 'Rejected', lamp: 'failed' });
  assert.deepEqual(approvalStatus('expired'), { label: 'Expired', lamp: 'skipped' });
  assert.deepEqual(approvalStatus('canceled'), { label: 'Canceled', lamp: 'canceled' });
});
