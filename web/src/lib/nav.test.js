// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { sidebar, can } from './nav.js';

// The view rows of GET /api/permissions (plan R16), plus two action rows, as the server sends them.
const CATALOGUE = [
  ['dashboard.view', 'Dashboard', 'project'],
  ['pipelines.view', 'Pipelines', 'project'],
  ['pipelines.create', 'Pipelines', 'project'],
  ['runs.view', 'Pipelines', 'project'],
  ['approvals.view', 'Pipelines', 'project'],
  ['environments.view', 'Environments', 'project'],
  ['pools.view', 'Pools and agents', 'global'],
  ['agents.view', 'Pools and agents', 'global'],
  ['regtokens.view', 'Tokens', 'global'],
  ['robots.view', 'Robots', 'global'],
  ['connections.view', 'Connections', 'project'],
  ['variablegroups.view', 'Library', 'project'],
  ['securefiles.view', 'Library', 'project'],
  ['users.view', 'Users', 'global'],
  ['roles.view', 'Roles', 'global'],
  ['projects.view', 'Projects', 'global'],
  ['projects.create', 'Projects', 'global'],
  ['audit.view', 'Audit log', 'global'],
  ['tasks.view', 'Tasks', 'global'],
  ['guide.view', 'Guide', 'any'],
].map(([id, screen, judged]) => ({ id, screen, judged }));

const VIEWS = CATALOGUE.filter((e) => e.id.endsWith('.view')).map((e) => e.id);
const all = (ids) => Object.fromEntries(ids.map((id) => [id, 'all']));

// labels flattens a sidebar to "Group: item" strings, "-" for the ungrouped top and bottom.
const labels = ({ groups, bottom }) => [
  ...groups.flatMap((g) => g.items.map((i) => `${g.label ?? '-'}: ${i.label}`)),
  ...bottom.map((i) => `-: ${i.label}`),
];

test('AE20: Own in web sees Dashboard, Pipelines, Guide and My account only', () => {
  // GET /api/me effective for a user whose only assignment is the built-in Own role in web.
  const effective = {
    global: { 'guide.view': 'all' },
    projects: {
      web: {
        'dashboard.view': 'own',
        'pipelines.view': 'own',
        'pipelines.create': 'all',
        'runs.view': 'own',
        'approvals.view': 'own',
        'guide.view': 'all',
      },
    },
  };
  const nav = sidebar(CATALOGUE, effective, 'web');
  assert.deepEqual(labels(nav), ['-: Dashboard', 'Delivery: Pipelines', '-: Guide', '-: My account']);
  assert.deepEqual(
    nav.groups.flatMap((g) => g.items.map((i) => i.href)),
    ['/p/web', '/p/web/pipelines'],
  );
  assert.equal(nav.groups.some((g) => ['Agents', 'Project settings', 'Administration'].includes(g.label)), false);
});

test('a Viewer sees the Agents group with Pools and agents only, and every other screen', () => {
  const views = all(VIEWS.filter((id) => id !== 'regtokens.view' && id !== 'robots.view'));
  const nav = sidebar(CATALOGUE, { global: views, projects: {} }, 'web');
  assert.deepEqual(labels(nav), [
    '-: Dashboard',
    'Delivery: Pipelines',
    'Delivery: Environments',
    'Agents: Pools and agents',
    'Project settings: Connections',
    'Project settings: Library',
    'Administration: Users',
    'Administration: Roles',
    'Administration: Projects',
    'Administration: Audit log',
    'Administration: Tasks',
    '-: Guide',
    '-: My account',
  ]);
  assert.deepEqual(
    nav.groups.find((g) => g.label === 'Agents').items.map((i) => i.href),
    ['/agents'],
  );
});

test('a user with no assignment sees no Guide and still sees My account', () => {
  const nav = sidebar(CATALOGUE, { global: {}, projects: {} }, undefined);
  assert.deepEqual(labels(nav), ['-: My account']);
});

test('project screens follow the project assignment over the global one, and need a project', () => {
  // Global Viewer, but only Own in web with no Environments: web hides Environments, api keeps it.
  const effective = { global: all(VIEWS), projects: { web: { 'pipelines.view': 'own' } } };
  const items = (project) => labels(sidebar(CATALOGUE, effective, project));
  assert.equal(items('web').includes('Delivery: Environments'), false);
  assert.equal(items('web').includes('Delivery: Pipelines'), true);
  assert.equal(items('api').includes('Delivery: Environments'), true);
  // Global screens stay on the global assignment.
  assert.equal(items('web').includes('Administration: Users'), true);
  // With no project there is no project screen to link to.
  assert.equal(items(undefined).includes('Delivery: Pipelines'), false);
});

test('can judges a permission like the server: project role first, global-only on the global role', () => {
  const cat = [...CATALOGUE, { id: 'runs.cancel', screen: 'Pipelines', judged: 'project' }, { id: 'users.create', screen: 'Users', judged: 'global' }];
  const effective = {
    global: { 'runs.cancel': 'all', 'users.create': 'all' },
    projects: { web: { 'runs.view': 'all', 'users.create': 'all' } },
  };
  assert.equal(can(cat, effective, 'runs.cancel', 'web'), false, 'the web role replaces the global one');
  assert.equal(can(cat, effective, 'runs.cancel', 'api'), true, 'no role in api: the global role applies');
  assert.equal(can(cat, effective, 'runs.cancel'), true);
  assert.equal(can(cat, effective, 'users.create', 'web'), true);
  assert.equal(can(cat, { global: {}, projects: { web: { 'users.create': 'all' } } }, 'users.create'), false);
  assert.equal(can(cat, effective, 'no.such'), false);
});
