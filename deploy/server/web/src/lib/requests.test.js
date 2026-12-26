// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { approvalOf, decides, detailsOf, goesWith, groupsOf, kindOfCall, needed, requestStatus, titleOf } from './requests.js';

const req = (kind, name, ...events) => ({ kind, name, events: events.map(([action, data]) => ({ action, data })) });

test('titleOf says what the request does, from its kind and its first event', () => {
  assert.equal(titleOf(req('user.create', 'bob', ['user.create'], ['role.assign'])), 'Add user bob');
  assert.equal(titleOf(req('user.roles', 'bob', ['role.revoke'])), 'Change the roles of user bob');
  assert.equal(titleOf(req('project.delete', 'web', ['project.delete'])), 'Delete project web');
  assert.equal(titleOf(req('task.delete', 'WebhookNotify', ['task.delete'])), 'Delete task WebhookNotify');
  assert.equal(titleOf(req('connection.save', 'git', ['connection.create'])), 'Add connection git');
  assert.equal(titleOf(req('connection.save', 'git', ['connection.update'])), 'Change connection git');
  assert.equal(titleOf(req('regtoken.delete', 'fleet', ['regtoken.revoke'])), 'Revoke registration token fleet');
  assert.equal(titleOf(req('signin.provider', 'corp', ['auth.oidc_provider_create'])), 'Add sign-in provider corp');
  assert.equal(titleOf(req('pipeline.disable', 'app', ['pipeline.resume'])), 'Resume pipeline app');
  assert.equal(titleOf(req('retention.save', '', ['retention.update'])), 'Change the retention rules');
  assert.equal(titleOf(req('new.thing', 'x')), 'Change new x');
});

test('goesWith lists what a delete takes along, without the zeros and the fields that are no counts', () => {
  const data = { name: 'web', force: true, pipelines: 1, runs: 12, environments: 0, artifactBytes: 2048, onlyHereUsers: ['x'] };
  assert.deepEqual(goesWith(req('project.delete', 'web', ['project.delete', data])), ['1 pipeline', '12 runs', '2.0 KB of artifacts']);
  assert.deepEqual(goesWith(req('project.delete', 'web')), []);
  assert.deepEqual(goesWith(req('project.create', 'web', ['project.create', data])), []);
});

test('detailsOf shows each role, the old and new values and what a new object gets', () => {
  const roles = req('user.roles', 'bob', ['role.revoke', { role: 'viewer', project: null }], ['role.assign', { role: 'admin', project: 'web' }]);
  assert.deepEqual(detailsOf(roles), [
    { field: 'Takes away the role', value: 'viewer, everywhere' },
    { field: 'Gives the role', value: 'admin in web' },
  ]);
  assert.deepEqual(detailsOf(req('user.signin', 'bob', ['user.update', { old: { email: 'a@x.test' }, new: { email: 'b@x.test' } }])), [{ field: 'Email', before: 'a@x.test', after: 'b@x.test' }]);
  assert.deepEqual(detailsOf(req('user.create', 'bob', ['user.create', { username: 'bob', email: 'b@x.test' }])), [{ field: 'Email', value: 'b@x.test' }]);
});

test('groupsOf keeps the kinds the server has and adds the ones this build does not know', () => {
  assert.deepEqual(groupsOf(['user.create', 'new.thing']), [
    { label: 'People and access', kinds: [['user.create', 'Add a user']] },
    { label: 'Other changes', kinds: [['new.thing', 'new.thing']] },
  ]);
});

test('needed counts the approvals still missing', () => {
  assert.equal(needed({ minApprovals: 2, approvals: 1 }), '1 more approval needed');
  assert.equal(needed({ minApprovals: 3, approvals: 0 }), '3 more approvals needed');
});

test('states have words, and an unknown one shows as it is', () => {
  assert.deepEqual(requestStatus('done'), { label: 'Done', lamp: 'succeeded' });
  assert.deepEqual(requestStatus('new'), { label: 'new', lamp: 'unknown' });
});

test('decides looks at the global roles only', () => {
  assert.equal(decides({ global: { 'requests.approve': 'all' }, projects: {} }), true);
  assert.equal(decides({ global: {}, projects: { web: { 'requests.approve': 'all' } } }), false);
  assert.equal(decides({ global: { 'requests.view': 'own' }, projects: {} }), false);
});

test('kindOfCall names the kind of a call, and nothing for a part of an object', () => {
  const d = { 'project.delete': ['DELETE /api/projects/{id}'], 'user.disable': ['POST /api/users/{id}/disable'] };
  assert.equal(kindOfCall(d, 'DELETE', '/api/projects/3?force=true'), 'project.delete');
  assert.equal(kindOfCall(d, 'POST', '/api/users/7/disable'), 'user.disable');
  assert.equal(kindOfCall(d, 'DELETE', '/api/projects/web/pipelines/7'), undefined);
  assert.equal(kindOfCall(d, 'POST', '/api/projects/3'), undefined);
});

test('approvalOf: capped to the people there are, 0 for nobody else, null when none is needed', () => {
  const d = { approvals: 2, kinds: ['project.delete'], otherApprovers: 1 };
  assert.equal(approvalOf(d, 'project.delete'), 1);
  assert.equal(approvalOf({ ...d, otherApprovers: 0 }, 'project.delete'), 0);
  assert.equal(approvalOf(d, 'pool.delete'), null);
  assert.equal(approvalOf({ ...d, approvals: 0 }, 'project.delete'), null);
});
