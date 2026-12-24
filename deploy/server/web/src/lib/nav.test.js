// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { sidebar, can, parse, toggleGroup, toggleRail, stateValue, stored, switchList, MAX_PROJECTS, SWITCH_LIMIT } from './nav.js';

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
  ['binaries.view', 'Agent binaries', 'global'],
  ['regtokens.view', 'Tokens', 'global'],
  ['connections.view', 'Connections', 'project'],
  ['variablegroups.view', 'Library', 'project'],
  ['securefiles.view', 'Library', 'project'],
  ['users.view', 'Users', 'global'],
  ['roles.view', 'Roles', 'global'],
  ['projects.view', 'Projects', 'global'],
  ['projects.create', 'Projects', 'global'],
  ['audit.view', 'Audit log', 'global'],
  ['org.view', 'Organization preferences', 'global'],
  ['requests.view', 'Approval requests', 'global'],
  ['requests.approve', 'Approval requests', 'global'],
  ['requests.manage', 'Approval settings', 'global'],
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

test('AE20: Own in web sees Dashboard, Pipelines and Guide only', () => {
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
  assert.deepEqual(labels(nav), ['-: Dashboard', 'Delivery: Pipelines', '-: Guide']);
  assert.deepEqual(
    nav.groups.flatMap((g) => g.items.map((i) => i.href)),
    ['/p/web', '/p/web/pipelines'],
  );
  assert.equal(nav.groups.some((g) => ['Agents', 'Project settings', 'User management', 'Organization'].includes(g.label)), false);
});

test('a Viewer sees the Agents group without Tokens, and every other screen', () => {
  const views = all(VIEWS.filter((id) => id !== 'regtokens.view'));
  const nav = sidebar(CATALOGUE, { global: views, projects: {} }, 'web');
  assert.deepEqual(labels(nav), [
    '-: Dashboard',
    'Delivery: Pipelines',
    'Delivery: Environments',
    'Agents: Tasks',
    'Agents: Pools and agents',
    'Agents: Agent binaries',
    'Project settings: Connections',
    'Project settings: Library',
    'User management: Users',
    'User management: Roles',
    'Approvals: Approval requests',
    'Organization: Organization preferences',
    'Organization: Projects',
    'Organization: Audit log',
    '-: Guide',
  ]);
  assert.deepEqual(
    nav.groups.find((g) => g.label === 'Agents').items.map((i) => i.href),
    ['/agents/tasks', '/agents', '/agents/binaries'],
  );
});

test('Tasks sits in Agents for tasks.view and hides without it', () => {
  const agents = (views) => sidebar(CATALOGUE, { global: all(views), projects: {} }, 'web').groups.find((g) => g.id === 'agents');
  const tasks = agents(['tasks.view', 'agents.view']).items.find((i) => i.label === 'Tasks');
  assert.deepEqual([tasks.href, tasks.icon, tasks.routes], ['/agents/tasks', 'tasks', ['tasks']]);
  assert.equal(agents(['agents.view']).items.some((i) => i.label === 'Tasks'), false);
  assert.equal(agents(['tasks.view']).items.length, 1, 'tasks.view alone shows the Agents group with Tasks');
  assert.equal(sidebar(CATALOGUE, { global: {}, projects: { web: all(['tasks.view']) } }, 'web').groups.length, 0, 'tasks.view is judged globally');
});

test('group ids and order: Dashboard, Delivery, Agents, Project settings, User management, Approvals, Organization; no Projects group', () => {
  const nav = sidebar(CATALOGUE, { global: all(VIEWS), projects: {} }, 'web');
  assert.deepEqual(
    nav.groups.map((g) => [g.id, g.label]),
    [['top', null], ['delivery', 'Delivery'], ['agents', 'Agents'], ['settings', 'Project settings'], ['user-management', 'User management'], ['approvals', 'Approvals'], ['organization', 'Organization']],
  );
  assert.equal(labels(nav).some((l) => l.includes('All projects')), false);
  assert.deepEqual(nav.groups.find((g) => g.id === 'delivery').items[0].routes, ['pipelines', 'pipelines-new', 'pipeline', 'pipeline-edit']);
  // Agent binaries stays current on all three of its tabs.
  assert.deepEqual(nav.groups.find((g) => g.id === 'agents').items.find((i) => i.label === 'Agent binaries').routes, ['binaries', 'binaries-versions', 'binaries-install']);
});

const names = (n) => Array.from({ length: n }, (_, i) => `p${String(i + 1).padStart(2, '0')}`);

test('switchList lists every project in name order without regard to case', () => {
  assert.equal(MAX_PROJECTS, 8);
  assert.deepEqual(switchList(['web', 'Zed', 'alpha', 'Mixed-Case'], 'web'), { items: ['alpha', 'Mixed-Case', 'web', 'Zed'], more: 0 });
});

test('switchList shows 20 of 25, keeps the current one among them and counts the rest', () => {
  assert.equal(SWITCH_LIMIT, 20);
  const first = switchList(names(25), 'p02');
  assert.deepEqual(first.items, names(20));
  assert.equal(first.more, 5);
  const last = switchList(names(25), 'p25');
  assert.equal(last.items.length, 20);
  assert.equal(last.items.at(-1), 'p25');
  assert.equal(last.items.includes('p20'), false);
  assert.equal(last.more, 5);
});

test('switchList filters by any-case text and has no more when the matches fit', () => {
  assert.deepEqual(switchList(['web', 'Web-API', 'platform'], 'web', ' WEB '), { items: ['web', 'Web-API'], more: 0 });
  assert.deepEqual(switchList(names(25), 'p01', 'p2'), { items: ['p20', 'p21', 'p22', 'p23', 'p24', 'p25'], more: 0 });
  assert.deepEqual(switchList(names(3), 'p01', 'zzz'), { items: [], more: 0 });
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

test('a global Admin with no project still reaches Projects, and no project screen shows', () => {
  const nav = sidebar(CATALOGUE, { global: all([...VIEWS, 'projects.create']), projects: {} }, undefined);
  assert.deepEqual(labels(nav), [
    'Agents: Tasks',
    'Agents: Pools and agents',
    'Agents: Tokens',
    'Agents: Agent binaries',
    'User management: Users',
    'User management: Roles',
    'Approvals: Approval requests',
    'Organization: Organization preferences',
    'Organization: Projects',
    'Organization: Audit log',
    '-: Guide',
  ]);
  const projects = nav.groups.find((g) => g.id === 'organization').items.find((i) => i.href === '/organization/projects');
  assert.deepEqual([projects.href, projects.routes], ['/organization/projects', ['projects']]);
});

test('Projects needs projects.view: create alone, or a role in one project, does not show it', () => {
  const admin = (effective) => labels(sidebar(CATALOGUE, effective, 'web')).includes('Organization: Projects');
  assert.equal(admin({ global: all(['projects.view']), projects: {} }), true);
  assert.equal(admin({ global: all(['projects.create']), projects: {} }), false);
  assert.equal(admin({ global: {}, projects: { web: all(['projects.view', 'pipelines.view']) } }), false, 'projects.view is judged globally');
});

test('stored finds a project in any case', () => {
  assert.equal(stored(['Mixed-Case'], 'mixed-CASE'), 'Mixed-Case');
  assert.equal(stored(['web'], 'api'), undefined);
  assert.equal(stored(['null'], null), undefined);
});

test('parse keeps only what it understands: bad JSON, unknown ids and wrong types give the defaults', () => {
  const none = { rail: false, closed: [] };
  for (const raw of [null, undefined, 'not json', '{', 7, [], { closed: 'delivery' }]) assert.deepEqual(parse(raw), none, String(raw));
  assert.deepEqual(parse({ v: 1, rail: true, closed: ['delivery', 'nope', 'delivery', 'top', 'projects'] }), { rail: true, closed: ['delivery'] });
  assert.deepEqual(parse('{"rail":true,"closed":["organization"]}'), { rail: true, closed: ['organization'] });
  assert.deepEqual(parse({ rail: 'yes' }), none);
});

test('every group with a heading folds, and stays folded when its stored state is read back', () => {
  const catalogue = [...CATALOGUE, { id: 'backups.view', screen: 'Backups', judged: 'global' }];
  const groups = sidebar(catalogue, { global: all([...VIEWS, 'backups.view']), projects: {} }, 'web').groups.filter((g) => g.label);
  assert.ok(groups.some((g) => g.id === 'backups'));
  for (const g of groups) assert.deepEqual(parse(stateValue(toggleGroup(parse(null), g.id))).closed, [g.id]);
});

test('toggleGroup and toggleRail round-trip, and an unknown id changes nothing', () => {
  const s0 = parse(null);
  const s1 = toggleGroup(s0, 'delivery');
  assert.deepEqual(s1.closed, ['delivery']);
  assert.deepEqual(toggleGroup(s1, 'delivery'), s0);
  assert.equal(toggleGroup(s0, 'nope'), s0);
  assert.equal(toggleGroup(s0, 'top'), s0, 'the unlabelled top group has no toggle');
  assert.equal(toggleGroup(s0, 'projects'), s0, 'the Projects category is gone');
  assert.equal(toggleRail(s0).rail, true);
  assert.deepEqual(toggleRail(toggleRail(s0)), s0);
});

test('a user with no assignment sees an empty nav (My account is the account card, not a nav item)', () => {
  const nav = sidebar(CATALOGUE, { global: {}, projects: {} }, undefined);
  assert.deepEqual(labels(nav), []);
});

test('project screens follow the project assignment over the global one, and need a project', () => {
  // Global Viewer, but only Own in web with no Environments: web hides Environments, api keeps it.
  const effective = { global: all(VIEWS), projects: { web: { 'pipelines.view': 'own' } } };
  const items = (project) => labels(sidebar(CATALOGUE, effective, project));
  assert.equal(items('web').includes('Delivery: Environments'), false);
  assert.equal(items('web').includes('Delivery: Pipelines'), true);
  assert.equal(items('api').includes('Delivery: Environments'), true);
  // Global screens stay on the global assignment.
  assert.equal(items('web').includes('User management: Users'), true);
  // With no project there is no project screen to link to.
  assert.equal(items(undefined).includes('Delivery: Pipelines'), false);
});

test('auth.view or mfa.view reaches Organization preferences, where the sign-in tabs are folded in', () => {
  // Sign-in is no longer a sidebar item; its catalogue screen is owned by Organization preferences
  // through `also` (rebrand). Each Sign-in tab is its own permission now: auth.view (Single sign-on),
  // mfa.view (MFA) or security.view (Security) opens the item; users.view no longer does.
  const cat = [...CATALOGUE, { id: 'auth.view', screen: 'Sign-in', judged: 'global' }, { id: 'mfa.view', screen: 'Sign-in', judged: 'global' }];
  const items = (effective) => sidebar(cat, effective, undefined).groups.flatMap((g) => g.items).map((i) => [i.label, i.href]);
  assert.deepEqual(items({ global: { 'auth.view': 'all' }, projects: {} }), [['Organization preferences', '/organization']]);
  assert.deepEqual(items({ global: { 'mfa.view': 'all' }, projects: {} }), [['Organization preferences', '/organization']]);
  assert.deepEqual(items({ global: { 'users.view': 'all' }, projects: {} }), [['Users', '/user-management/users']]);
});

test('can judges a permission like the server: on the map of the project where there is one, global-only on the global map', () => {
  const cat = [...CATALOGUE, { id: 'runs.cancel', screen: 'Pipelines', judged: 'project' }, { id: 'users.create', screen: 'Users', judged: 'global' }];
  const effective = {
    global: { 'runs.cancel': 'all', 'users.create': 'all' },
    projects: { web: { 'runs.view': 'all', 'users.create': 'all' } },
  };
  assert.equal(can(cat, effective, 'runs.cancel', 'web'), false, "the project's map decides");
  assert.equal(can(cat, effective, 'runs.cancel', 'api'), true, 'no role in api: the global role applies');
  assert.equal(can(cat, effective, 'runs.cancel'), true);
  assert.equal(can(cat, effective, 'users.create', 'web'), true);
  assert.equal(can(cat, { global: {}, projects: { web: { 'users.create': 'all' } } }, 'users.create'), false);
  assert.equal(can(cat, effective, 'no.such'), false);
});

test('Approvals: requests.view shows the requests, only requests.manage the settings, and a role in one project neither', () => {
  const approvals = (effective) => (sidebar(CATALOGUE, effective, 'web').groups.find((g) => g.id === 'approvals')?.items ?? []).map((i) => [i.label, i.href, i.routes]);
  const requests = ['Approval requests', '/approval-requests', ['approval-requests']];
  const settings = ['Approval settings', '/approval-requests/settings', ['approval-settings']];
  assert.deepEqual(approvals({ global: { 'requests.view': 'own' }, projects: {} }), [requests]);
  assert.deepEqual(approvals({ global: all(['requests.view', 'requests.approve']), projects: {} }), [requests]);
  assert.deepEqual(approvals({ global: all(['requests.view', 'requests.manage']), projects: {} }), [requests, settings]);
  assert.deepEqual(approvals({ global: {}, projects: { web: all(['requests.view', 'requests.manage']) } }), []);
});

test('backups.view shows the Backups group last, with Database backups and Audit log backups', () => {
  const cat = [...CATALOGUE, { id: 'backups.view', screen: 'Backups', judged: 'global' }];
  const nav = sidebar(cat, { global: all([...VIEWS, 'backups.view']), projects: {} }, 'web');
  const last = nav.groups.at(-1);
  assert.deepEqual([last.id, last.label], ['backups', 'Backups']);
  assert.deepEqual(last.items.map((i) => [i.label, i.href]), [['Database backups', '/backups/database'], ['Audit log backups', '/backups/audit-log']]);
  assert.equal(nav.groups.some((g) => g.id === 'organization' && g.items.some((i) => i.label === 'Database backups')), false, 'no longer under Organization');
});
