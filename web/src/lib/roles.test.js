// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { can, roleIn } from './roles.js';

// The seeded matrix of docs/rbac.md, as GET /api/roles answers it.
const all = ['users.manage', 'projects.manage', 'connections.manage', 'secrets.manage', 'tasks.import', 'pools.manage',
  'agents.manage', 'regtokens.manage', 'environments.manage', 'pipelines.manage', 'runs.queue', 'runs.cancel',
  'releases.approve', 'runs.redeploy', '*.read'];
const roles = [
  { id: 'admin', permissions: all },
  { id: 'release_manager', permissions: ['runs.queue', 'runs.cancel', 'releases.approve', 'runs.redeploy', '*.read'] },
  { id: 'developer', permissions: ['pipelines.manage', 'runs.queue', 'runs.cancel', '*.read'] },
  { id: 'viewer', permissions: ['*.read'] },
];

test('AE6: a global Admin who is a Viewer in platform cannot act on platform runs but still manages users', () => {
  const me = { roles: [{ role: 'admin', project: null }, { role: 'viewer', project: 'platform' }] };
  for (const perm of ['runs.cancel', 'runs.redeploy', 'runs.queue']) assert.equal(can(me, roles, perm, 'platform'), false, perm);
  assert.equal(can(me, roles, '*.read', 'platform'), true);
  assert.equal(can(me, roles, 'users.manage'), true);
  assert.equal(can(me, roles, 'regtokens.manage', 'platform'), true); // global-only: judged on the global role
  assert.equal(can(me, roles, 'runs.cancel', 'payments'), true);
});

test('the project role overrides the global role, else the global role applies', () => {
  const me = { roles: [{ role: 'viewer', project: null }, { role: 'developer', project: 'payments' }] };
  assert.equal(roleIn(me, 'platform'), 'viewer');
  assert.equal(roleIn(me, 'payments'), 'developer');
  assert.equal(roleIn(me, null), 'viewer');
  assert.equal(can(me, roles, 'runs.queue', 'payments'), true);
  assert.equal(can(me, roles, 'runs.queue', 'platform'), false);
});

test('a user with only project roles holds nothing on global screens', () => {
  const me = { roles: [{ role: 'admin', project: 'web' }] };
  assert.equal(can(me, roles, '*.read'), false);
  assert.equal(can(me, roles, 'users.manage', 'web'), false);
  assert.equal(can(me, roles, 'environments.manage', 'web'), true);
});
