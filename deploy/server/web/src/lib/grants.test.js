// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { fitting, grant, heldCount, menus, offered, reach, roleId, setPerms } from './grants.js';

// A slice of GET /api/permissions, in its order.
const e = (id, area, screen, judged, ownable) => ({ id, area, screen, label: id, judged, ownable });
const CATALOGUE = [
  e('dashboard.view', 'Dashboard', 'Dashboard', 'project', true),
  e('pipelines.view', 'Pipelines', 'Pipelines', 'project', true),
  e('pipelines.create', 'Pipelines', 'Pipelines', 'project', true),
  e('runs.view', 'Runs', 'Pipelines', 'project', true),
  e('runs.cancel', 'Runs', 'Pipelines', 'project', true),
  e('runs.stage.start', 'Runs', 'Pipelines', 'project', true),
  e('approvals.view', 'Approvals', 'Pipelines', 'project', true),
  e('approvals.decide', 'Approvals', 'Pipelines', 'project', false),
  e('pools.view', 'Pools', 'Pools and agents', 'global', false),
  e('agents.view', 'Agents', 'Pools and agents', 'global', true),
  e('roles.view', 'Roles', 'Roles', 'global', false),
  e('roles.edit', 'Roles', 'Roles', 'global', false),
  e('guide.view', 'Guide', 'Guide', 'any', false),
];

test('menus groups the catalogue by sidebar menu, screen and area, in sidebar order', () => {
  const tree = menus(CATALOGUE);
  assert.deepEqual(
    tree.map((m) => [m.label, m.screens.map((s) => [s.screen, s.areas.map((a) => [a.area, a.entries.map((x) => x.id)])])]),
    [
      [null, [['Dashboard', [['Dashboard', ['dashboard.view']]]]]],
      [
        'Delivery',
        [
          [
            'Pipelines',
            [
              ['Pipelines', ['pipelines.view', 'pipelines.create']],
              ['Runs', ['runs.view', 'runs.cancel', 'runs.stage.start']],
              ['Approvals', ['approvals.view', 'approvals.decide']],
            ],
          ],
        ],
      ],
      ['Agents', [['Pools and agents', [['Pools', ['pools.view']], ['Agents', ['agents.view']]]]]],
      ['User management', [['Roles', [['Roles', ['roles.view', 'roles.edit']]]]]],
      [null, [['Guide', [['Guide', ['guide.view']]]]]],
    ],
  );
});

test('a screen folded into another sidebar item still appears in the editor, through `also`', () => {
  // Sign-in has no sidebar item of its own (rebrand R1): Organization preferences owns its catalogue
  // screen through `also: ['Sign-in']`. So its auth.* permissions must still appear in the editor,
  // under Organization > Organization preferences.
  const cat = [e('auth.view', 'Providers', 'Sign-in', 'global', false)];
  assert.deepEqual(
    menus(cat).map((m) => [m.label, m.screens.map((s) => s.screen)]),
    [['Organization', ['Organization preferences']]],
  );
  assert.deepEqual(
    reach(cat, { 'auth.view': 'all' }).map((m) => [m.label, m.items.map((i) => i.label)]),
    [['Organization', ['Organization preferences']]],
  );
});

test('ticking an action also grants its view at the same scope; clearing the view clears the actions', () => {
  let g = grant(CATALOGUE, {}, 'runs.cancel', 'own');
  assert.deepEqual(g, { 'runs.cancel': 'own', 'runs.view': 'own' });
  g = grant(CATALOGUE, g, 'runs.stage.start', 'all');
  assert.deepEqual(g, { 'runs.cancel': 'own', 'runs.view': 'all', 'runs.stage.start': 'all' });
  // A view already wider than the action stays as it is.
  assert.deepEqual(grant(CATALOGUE, { 'runs.view': 'all' }, 'runs.cancel', 'own'), { 'runs.view': 'all', 'runs.cancel': 'own' });
  // Clearing runs.view clears every runs.* grant and nothing else.
  assert.deepEqual(grant(CATALOGUE, { ...g, 'pipelines.view': 'own' }, 'runs.view', null), { 'pipelines.view': 'own' });
  // Clearing an action keeps its view.
  assert.deepEqual(grant(CATALOGUE, g, 'runs.cancel', null), { 'runs.view': 'all', 'runs.stage.start': 'all' });
});

test('narrowing a view to Own narrows the ownable actions of its area, and a non-ownable grant is always All', () => {
  const g = { 'approvals.view': 'all', 'approvals.decide': 'all', 'runs.view': 'all', 'runs.cancel': 'all' };
  assert.deepEqual(grant(CATALOGUE, g, 'runs.view', 'own'), { ...g, 'runs.view': 'own', 'runs.cancel': 'own' });
  assert.deepEqual(grant(CATALOGUE, g, 'approvals.view', 'own'), { ...g, 'approvals.view': 'own' });
  assert.deepEqual(grant(CATALOGUE, {}, 'approvals.decide', 'own'), { 'approvals.decide': 'all', 'approvals.view': 'all' });
  assert.deepEqual(grant(CATALOGUE, {}, 'roles.edit', 'all'), { 'roles.edit': 'all', 'roles.view': 'all' });
});

test('reach lists the screens a grant set opens, by menu, marking the screens limited to own items', () => {
  const own = { 'dashboard.view': 'own', 'pipelines.view': 'own', 'runs.view': 'own', 'guide.view': 'all' };
  const flat = (r) => r.flatMap((m) => m.items.map((i) => `${i.label}${i.own ? ' (own)' : ''}`));
  assert.deepEqual(flat(reach(CATALOGUE, own)), ['Dashboard (own)', 'Pipelines (own)', 'Guide']);
  // One view at All among the screen's views is enough for the screen to reach every item. Agent
  // binaries rides its own binaries.view now (rebrand part B), so agents.view alone does not open it.
  assert.deepEqual(flat(reach(CATALOGUE, { 'pools.view': 'all', 'agents.view': 'own', 'roles.view': 'all' })), [
    'Pools and agents',
    'Roles',
  ]);
  assert.deepEqual(
    reach(CATALOGUE, { 'roles.view': 'all' }).map((m) => m.label),
    ['User management'],
  );
});

test('setPerms grants or clears a whole group of permissions, through grant()', () => {
  const ids = ['runs.view', 'runs.cancel', 'runs.stage.start'];
  const on = setPerms(CATALOGUE, {}, ids, true);
  assert.deepEqual(on, { 'runs.view': 'all', 'runs.cancel': 'all', 'runs.stage.start': 'all' });
  assert.equal(heldCount(on, ids), 3);
  // Clearing the group clears the view too, so nothing is left.
  assert.deepEqual(setPerms(CATALOGUE, on, ids, false), {});
  assert.equal(heldCount({ 'runs.view': 'all' }, ids), 1);
});

test('a role for projects only is offered, and sends, no permission judged globally', () => {
  const held = { 'runs.view': 'own', 'pools.view': 'all', 'agents.view': 'own', 'guide.view': 'all' };
  assert.deepEqual(fitting(CATALOGUE, held, 'project'), { 'runs.view': 'own', 'guide.view': 'all' });
  // The screens with nothing left to offer go too.
  assert.deepEqual(menus(offered(CATALOGUE, 'project')).flatMap((m) => m.screens.map((s) => s.screen)), ['Dashboard', 'Pipelines', 'Guide']);
  for (const place of ['global', 'both']) {
    assert.deepEqual(fitting(CATALOGUE, held, place), held);
    assert.deepEqual(offered(CATALOGUE, place), CATALOGUE);
  }
});

test('a role name proposes its id', () => {
  assert.equal(roleId('Contractor'), 'contractor');
  assert.equal(roleId(' Release Manager '), 'release_manager');
  assert.equal(roleId('QA - night shift (2)'), 'qa_night_shift_2');
  assert.equal(roleId('2nd line'), 'nd_line');
  assert.equal(roleId('Ünïcode'), 'n_code');
  assert.equal(roleId('x'.repeat(70)).length, 64);
  assert.equal(roleId('***'), '');
});

test('the backup permissions appear in the editor under Backups > Database backups', () => {
  // Their catalogue screen is Backups, which no sidebar item is named; Database backups owns it
  // through `also`, so a role's backup control is not missing from the editor.
  const cat = [e('backups.view', 'Backups', 'Backups', 'global', false), e('backups.manage', 'Backups', 'Backups', 'global', false), e('backups.restore', 'Backups', 'Backups', 'global', false)];
  assert.deepEqual(
    menus(cat).map((m) => [m.label, m.screens.map((s) => [s.screen, s.areas.map((a) => a.entries.map((x) => x.id))])]),
    [['Backups', [['Database backups', [['backups.view', 'backups.manage', 'backups.restore']]]]]],
  );
});

test('the approval permissions appear in the editor under Approvals, requests.manage on Approval settings', () => {
  const cat = [
    e('requests.view', 'Approval requests', 'Approval requests', 'global', true),
    e('requests.approve', 'Approval requests', 'Approval requests', 'global', false),
    e('requests.manage', 'Approval requests', 'Approval settings', 'global', false),
  ];
  assert.deepEqual(
    menus(cat).map((m) => [m.label, m.screens.map((s) => [s.screen, s.areas.map((a) => a.entries.map((x) => x.id))])]),
    [['Approvals', [['Approval requests', [['requests.view', 'requests.approve']]], ['Approval settings', [['requests.manage']]]]]],
  );
  const reached = (grants) => reach(cat, grants).flatMap((m) => m.items.map((i) => i.label));
  assert.deepEqual(reached({ 'requests.view': 'own' }), ['Approval requests']);
  assert.deepEqual(reached(grant(cat, {}, 'requests.manage', 'all')), ['Approval requests', 'Approval settings']);
});
