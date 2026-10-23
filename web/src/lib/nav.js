// SPDX-License-Identifier: Apache-2.0
//
// The sidebar of plan R10 and the permission check behind every hidden action (R11, R12). Both
// read the permission catalogue (GET /api/permissions) and the caller's effective grants
// (GET /api/me effective), so the SPA keeps no list of its own. Pure: node --test loads it.

// Menus in R10 order. A screen is the catalogue's screen name, which is also its label; rest is a
// path under /p/{project}, path a global route; routes are the route names that mark it current.
const GROUPS = [
  { label: null, items: [{ screen: 'Dashboard', icon: 'dashboard', rest: '', routes: ['dashboard'] }] },
  {
    label: 'Delivery',
    items: [
      { screen: 'Pipelines', icon: 'pipelines', rest: '/pipelines', routes: ['pipelines', 'pipeline'] },
      { screen: 'Environments', icon: 'environments', rest: '/environments', routes: ['environments', 'environment'] },
    ],
  },
  {
    label: 'Agents',
    items: [
      { screen: 'Pools and agents', icon: 'agents', path: '/agents', routes: ['agents'] },
      { screen: 'Tokens', icon: 'tokens', path: '/admin/regtokens', routes: ['regtokens'] },
      { screen: 'Robots', icon: 'robots', path: '/admin/robots', routes: ['robots'] },
    ],
  },
  {
    label: 'Project settings',
    items: [
      { screen: 'Connections', icon: 'connections', rest: '/connections', routes: ['connections'] },
      { screen: 'Library', icon: 'library', rest: '/library', routes: ['library'] },
    ],
  },
  {
    label: 'Administration',
    items: [
      { screen: 'Users', icon: 'users', path: '/admin/users', routes: ['users'] },
      { screen: 'Roles', icon: 'roles', path: '/admin/roles', routes: ['roles'] },
      { screen: 'Projects', icon: 'projects', path: '/admin/projects', routes: ['projects'] },
      { screen: 'Audit log', icon: 'audit', path: '/admin/audit', routes: ['audit'] },
      { screen: 'Tasks', icon: 'tasks', path: '/tasks', routes: ['tasks'] },
    ],
  },
];
const GUIDE = { screen: 'Guide', icon: 'guide', path: '/guide', routes: ['guide', 'guidePage'] };
const ACCOUNT = { label: 'My account', icon: 'account', href: '/account', routes: ['account'] };

// grants is the caller's scope map that judges a permission: a project-judged one on the role in
// project, else the global role (the docs/rbac.md override rule); global-only and any-assignment
// ones on the global map, which the server already fills by those rules.
const grants = (effective, judged, project) =>
  (judged === 'project' && project != null && effective.projects[project]) || effective.global;

// can tells whether the caller holds perm, at Own or All scope, in project (leave it out on a
// global screen; pass the item's own project on /runs/{id}).
export function can(catalogue, effective, perm, project) {
  const entry = catalogue.find((e) => e.id === perm);
  return Boolean(entry && grants(effective, entry.judged, project)[perm]);
}

// sidebar is {groups: [{label, items}], bottom: [items]}, each item {label, icon, href, routes}.
// A screen shows when the caller holds one of its .view permissions where it applies, a project
// screen only with a project to link to; a group with no item is left out (R11).
export function sidebar(catalogue, effective, project) {
  const shows = ({ screen, rest }) =>
    (rest === undefined || project != null) &&
    catalogue.some((e) => e.screen === screen && e.id.endsWith('.view') && can(catalogue, effective, e.id, project));
  const item = (i) => ({
    label: i.screen,
    icon: i.icon,
    href: i.path ?? '/p/' + encodeURIComponent(project) + i.rest,
    routes: i.routes,
  });
  const groups = GROUPS.map((g) => ({ label: g.label, items: g.items.filter(shows).map(item) })).filter((g) => g.items.length);
  return { groups, bottom: [...(shows(GUIDE) ? [item(GUIDE)] : []), ACCOUNT] };
}
