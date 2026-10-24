// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { sidebar, can, parse, toggleGroup, toggleRail, stored, MAX_PROJECTS } from './nav.js';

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
    'Projects: All projects',
    '-: Dashboard',
    'Delivery: Pipelines',
    'Delivery: Environments',
    'Agents: Pools and agents',
    'Project settings: Connections',
    'Project settings: Library',
    'Administration: Users',
    'Administration: Roles',
    'Administration: Audit log',
    '-: Guide',
    '-: My account',
  ]);
  assert.deepEqual(
    nav.groups.find((g) => g.label === 'Agents').items.map((i) => i.href),
    ['/agents'],
  );
  assert.equal(labels(nav).some((l) => l.includes('Tasks')), false, 'the Tasks screen is gone');
});

test('group ids and order: Projects, the Dashboard, Delivery, Agents, Project settings, Administration', () => {
  const nav = sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, 'web', ['web']);
  assert.deepEqual(
    nav.groups.map((g) => [g.id, g.label]),
    [['projects', 'Projects'], ['top', null], ['delivery', 'Delivery'], ['agents', 'Agents'], ['settings', 'Project settings'], ['admin', 'Administration']],
  );
});

const names = (n) => Array.from({ length: n }, (_, i) => `p${String(i + 1).padStart(2, '0')}`);
const projectsOf = (nav) => nav.groups.find((g) => g.id === 'projects');

test('AE10: the Projects category lists 3 projects and All projects, marking the current one', () => {
  const nav = sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, 'p02', names(3));
  const g = projectsOf(nav);
  assert.deepEqual(g.items.map((i) => i.label), ['p01', 'p02', 'p03', 'All projects']);
  assert.deepEqual(g.items.filter((i) => i.current).map((i) => i.label), ['p02']);
  assert.deepEqual(g.items.map((i) => i.href), ['/p/p01', '/p/p02', '/p/p03', '/admin/projects']);
  assert.equal(g.scroll, false);
});

test('AE10: with 9 projects it lists the current one, the first 7 others and All projects (9)', () => {
  const g = projectsOf(sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, 'p09', names(9)));
  assert.equal(MAX_PROJECTS, 8);
  assert.deepEqual(g.items.map((i) => i.label), [...names(7), 'p09', 'All projects (9)']);
  const first = projectsOf(sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, 'p01', names(9)));
  assert.deepEqual(first.items.map((i) => i.label), [...names(8), 'All projects (9)']);
  const unlisted = projectsOf(sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, 'elsewhere', names(9)));
  assert.equal(unlisted.items.filter((i) => i.project).length, 8, 'a current project the caller cannot list takes no place');
});

test('names are listed in name order without regard to case', () => {
  const g = projectsOf(sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, 'web', ['web', 'Zed', 'alpha', 'Mixed-Case']));
  assert.deepEqual(g.items.slice(0, 4).map((i) => i.label), ['alpha', 'Mixed-Case', 'web', 'Zed']);
});

test('a caller who cannot view projects sees every project in a scrolling list and no All projects link', () => {
  const views = all(VIEWS.filter((id) => id !== 'projects.view'));
  const g = projectsOf(sidebar(CATALOGUE, { global: views, projects: {} }, 'p01', names(12)));
  assert.equal(g.items.length, 12);
  assert.equal(g.scroll, true);
  assert.equal(g.items.some((i) => i.label.startsWith('All projects')), false);
});

test('a caller with no project sees All projects alone, and none at all without projects.view', () => {
  const nav = sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, undefined, []);
  assert.deepEqual(projectsOf(nav).items.map((i) => i.label), ['All projects']);
  assert.equal(projectsOf(sidebar(CATALOGUE, { global: { 'guide.view': 'all' }, projects: {} }, undefined, [])), undefined);
});

test('Pools and agents opens /agents, or /pools for a caller who cannot view agents', () => {
  const href = (views) => {
    const nav = sidebar(CATALOGUE, { global: all(views), projects: {} }, 'web');
    return nav.groups.find((g) => g.id === 'agents').items.find((i) => i.label === 'Pools and agents');
  };
  assert.equal(href(['pools.view', 'agents.view']).href, '/agents');
  assert.equal(href(['pools.view']).href, '/pools');
  assert.deepEqual(href(['agents.view']).routes, ['agents', 'pools'], 'current on either page');
});

test('stored finds a project in any case', () => {
  assert.equal(stored(['Mixed-Case'], 'mixed-CASE'), 'Mixed-Case');
  assert.equal(stored(['web'], 'api'), undefined);
  assert.equal(stored(['null'], null), undefined);
});

test('parse keeps only what it understands: bad JSON, unknown ids and wrong types give the defaults', () => {
  const none = { rail: false, closed: [] };
  for (const raw of [null, undefined, 'not json', '{', 7, [], { closed: 'delivery' }]) assert.deepEqual(parse(raw), none, String(raw));
  assert.deepEqual(parse({ v: 1, rail: true, closed: ['delivery', 'nope', 'delivery', 'top'] }), { rail: true, closed: ['delivery'] });
  assert.deepEqual(parse('{"rail":true,"closed":["admin"]}'), { rail: true, closed: ['admin'] });
  assert.deepEqual(parse({ rail: 'yes' }), none);
});

test('toggleGroup and toggleRail round-trip, and an unknown id changes nothing', () => {
  const s0 = parse(null);
  const s1 = toggleGroup(s0, 'delivery');
  assert.deepEqual(s1.closed, ['delivery']);
  assert.deepEqual(toggleGroup(s1, 'delivery'), s0);
  assert.equal(toggleGroup(s0, 'nope'), s0);
  assert.equal(toggleGroup(s0, 'top'), s0, 'the unlabelled top group has no toggle');
  assert.equal(toggleRail(s0).rail, true);
  assert.deepEqual(toggleRail(toggleRail(s0)), s0);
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
