// SPDX-License-Identifier: Apache-2.0
//
// The sidebar of plan R10 and R16 to R19 and the permission check behind every hidden action (R11,
// R12). Both read the permission catalogue (GET /api/permissions) and the caller's effective grants
// (GET /api/me effective), so the SPA keeps no list of its own. Pure: node --test loads it.

// Menus in R10 order, each with a stable id that keys its stored open state (KTD5). A screen is the
// catalogue's screen name, which is also its label; rest is a path under /p/{project}, path a global
// route; routes are the route names that mark it current. The Projects group is built from the
// caller's projects, not from this table.
const GROUPS = [
  { id: 'top', label: null, items: [{ screen: 'Dashboard', icon: 'dashboard', rest: '', routes: ['dashboard'] }] },
  {
    id: 'delivery',
    label: 'Delivery',
    items: [
      { screen: 'Pipelines', icon: 'pipelines', rest: '/pipelines', routes: ['pipelines', 'pipeline'] },
      { screen: 'Environments', icon: 'environments', rest: '/environments', routes: ['environments', 'environment'] },
    ],
  },
  {
    id: 'agents',
    label: 'Agents',
    items: [
      // Pools and agents opens the pools tab for a caller who cannot view agents (R7).
      { screen: 'Pools and agents', icon: 'agents', path: '/agents', without: ['agents.view', '/pools'], routes: ['agents', 'pools'] },
      { screen: 'Tokens', icon: 'tokens', path: '/admin/regtokens', routes: ['regtokens'] },
      { screen: 'Robots', icon: 'robots', path: '/admin/robots', routes: ['robots'] },
    ],
  },
  {
    id: 'settings',
    label: 'Project settings',
    items: [
      { screen: 'Connections', icon: 'connections', rest: '/connections', routes: ['connections'] },
      { screen: 'Library', icon: 'library', rest: '/library', routes: ['library'] },
    ],
  },
  {
    id: 'admin',
    label: 'Administration',
    items: [
      { screen: 'Users', icon: 'users', path: '/admin/users', routes: ['users'] },
      { screen: 'Roles', icon: 'roles', path: '/admin/roles', routes: ['roles'] },
      { screen: 'Audit log', icon: 'audit', path: '/admin/audit', routes: ['audit'] },
    ],
  },
];
const GUIDE = { screen: 'Guide', icon: 'guide', path: '/guide', routes: ['guide', 'guidePage'] };
const ACCOUNT = { label: 'My account', icon: 'account', href: '/account', routes: ['account'] };

// The Projects group's own screen: the manage list, reached by the "All projects" link.
const ALL_PROJECTS = { screen: 'Projects', icon: 'projects', path: '/admin/projects', routes: ['projects'] };
// A caller with more projects than this sees the current one and the first others (R16).
export const MAX_PROJECTS = 8;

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

// stored is the listed project that name matches without regard to case, else undefined: names
// ignore case (R3), so a remembered or typed spelling still finds its project.
export const stored = (projects, name) => (name ? projects.find((p) => p.toLowerCase() === String(name).toLowerCase()) : undefined);

const shows = (catalogue, effective, { screen, rest }, project) =>
  (rest === undefined || project != null) &&
  catalogue.some((e) => e.screen === screen && e.id.endsWith('.view') && can(catalogue, effective, e.id, project));

const byName = (a, b) => a.toLowerCase().localeCompare(b.toLowerCase()) || (a < b ? -1 : a > b ? 1 : 0);

// sidebar is {groups: [{id, label, items, scroll}], bottom: [items]}, each item {label, icon, href,
// routes} and, for a listed project, {project, current}. A screen shows when the caller holds one of
// its .view permissions where it applies, a project screen only with a project to link to; a group
// with no item is left out (R11). project is the current project, projects the ones the caller may
// list: the Projects group comes first (R16).
export function sidebar(catalogue, effective, project, projects = []) {
  const ok = (i) => shows(catalogue, effective, i, project);
  const item = (i) => {
    const swapped = i.without && !can(catalogue, effective, i.without[0], project);
    return { label: i.screen, icon: i.icon, href: swapped ? i.without[1] : (i.path ?? '/p/' + encodeURIComponent(project) + i.rest), routes: i.routes };
  };
  const groups = GROUPS.map(({ id, label, items }) => ({ id, label, items: items.filter(ok).map(item) })).filter((g) => g.items.length);
  return { groups: [...projectsGroup(catalogue, effective, project, projects), ...groups], bottom: [...(ok(GUIDE) ? [item(GUIDE)] : []), ACCOUNT] };
}

// projectsGroup is the Projects category as a list of one group, or none. A caller who may view
// projects sees at most MAX_PROJECTS of them (the current one and the first others in name order)
// and then "All projects", with the total once the list is cut; one who may not sees every project
// in a scrolling list.
function projectsGroup(catalogue, effective, project, projects) {
  const manage = shows(catalogue, effective, ALL_PROJECTS, project);
  const sorted = [...projects].sort(byName);
  const keep = new Set(sorted.includes(project) ? [project] : []);
  if (manage) for (const p of sorted) if (keep.size < MAX_PROJECTS) keep.add(p);
  const listed = manage ? sorted.filter((p) => keep.has(p)) : sorted;
  const items = listed.map((p) => ({ label: p, icon: 'projects', href: '/p/' + encodeURIComponent(p), routes: [], project: p, current: p === project }));
  if (manage) {
    const label = sorted.length > MAX_PROJECTS ? `All projects (${sorted.length})` : 'All projects';
    items.push({ label, icon: ALL_PROJECTS.icon, href: ALL_PROJECTS.path, routes: ALL_PROJECTS.routes });
  }
  return items.length ? [{ id: 'projects', label: 'Projects', items, scroll: !manage }] : [];
}

// Stored sidebar state (KTD5): which categories are closed and whether the sidebar is a rail. It
// lives in browser storage as {v, rail, closed}; parse reads whatever was stored and keeps only
// what it understands, so a bad value is the default of everything open and no rail.
const TOGGLES = ['projects', 'delivery', 'agents', 'settings', 'admin'];
export const NAV_KEY = 'ci.nav';

export function parse(raw) {
  let o = raw;
  if (typeof o === 'string') {
    try {
      o = JSON.parse(o);
    } catch {
      o = null;
    }
  }
  const closed = o && Array.isArray(o.closed) ? o.closed.filter((id) => TOGGLES.includes(id)) : [];
  return { rail: Boolean(o && o.rail === true), closed: [...new Set(closed)] };
}

export function toggleGroup(state, id) {
  if (!TOGGLES.includes(id)) return state;
  return { ...state, closed: state.closed.includes(id) ? state.closed.filter((c) => c !== id) : [...state.closed, id] };
}

export const toggleRail = (state) => ({ ...state, rail: !state.rail });

export const stateValue = (state) => ({ v: 1, rail: state.rail, closed: state.closed });
