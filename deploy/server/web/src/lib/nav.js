// SPDX-License-Identifier: Apache-2.0
//
// The sidebar of plan R10 and R16 to R19 and the permission check behind every hidden action (R11,
// R12). Both read the permission catalogue (GET /api/permissions) and the caller's effective grants
// (GET /api/me effective), so the SPA keeps no list of its own. Pure: node --test loads it.

// Menus in R10 order, each with a stable id that keys its stored open state (KTD5). A screen is the
// catalogue's screen name, which is also its label; rest is a path under /p/{project}, path a global
// route; routes are the route names that mark it current.
const GROUPS = [
  { id: 'top', label: null, items: [{ screen: 'Dashboard', icon: 'dashboard', rest: '', routes: ['dashboard'] }] },
  {
    id: 'delivery',
    label: 'Delivery',
    items: [
      { screen: 'Pipelines', icon: 'pipelines', rest: '/pipelines', routes: ['pipelines', 'pipelines-new', 'pipeline', 'pipeline-edit'] },
      { screen: 'Environments', icon: 'environments', rest: '/environments', routes: ['environments', 'environment'] },
    ],
  },
  {
    id: 'agents',
    label: 'Agents',
    items: [
      // Template libraries are global, like pools (ADR 0031).
      { screen: 'Templates', icon: 'templates', path: '/templates', routes: ['templates', 'template'] },
      { screen: 'Tasks', icon: 'tasks', path: '/agents/tasks', routes: ['tasks'] },
      // Pools and agents opens the pools tab for a caller who cannot view agents (R7).
      { screen: 'Pools and agents', icon: 'agents', path: '/agents', without: ['agents.view', '/pools'], routes: ['agents', 'pools'] },
      { screen: 'Tokens', icon: 'tokens', path: '/agents/tokens', routes: ['regtokens'] },
      // Agent packages, install commands and uploaded agent versions (ADR 0041, ADR 0058); its own
      // binaries.view/binaries.manage, split off agents.view so a role can grant it without exposing
      // the agent fleet (rebrand part B).
      { screen: 'Agent binaries', perm: 'binaries.view', icon: 'downloads', path: '/agents/binaries', routes: ['binaries', 'binaries-versions', 'binaries-install'] },
    ],
  },
  {
    id: 'settings',
    label: 'Project settings',
    items: [
      { screen: 'Connections', icon: 'connections', rest: '/connections', routes: ['connections'] },
      { screen: 'Library', icon: 'library', rest: '/library', routes: ['library', 'secure-file'] },
      { screen: 'Notifications', icon: 'notifications', rest: '/notifications', routes: ['notifications'] },
      { screen: 'Retention', icon: 'retention', rest: '/retention', routes: ['retention'] },
    ],
  },
  {
    // The people who can sign in and what they may do (rebrand R1). Users and Roles leave the old
    // Administration menu for a menu of their own.
    id: 'user-management',
    label: 'User management',
    items: [
      { screen: 'Users', icon: 'users', path: '/user-management/users', routes: ['users'] },
      { screen: 'Roles', icon: 'roles', path: '/user-management/roles', routes: ['roles'] },
    ],
  },
  {
    // The changes that wait for other people's approval, and which changes those are (ADR 0071).
    id: 'approvals',
    label: 'Approvals',
    items: [
      { screen: 'Approval requests', icon: 'requests', path: '/approval-requests', routes: ['approval-requests'] },
      { screen: 'Approval settings', perm: 'requests.manage', icon: 'approval-settings', path: '/approval-requests/settings', routes: ['approval-settings'] },
    ],
  },
  {
    // Everything that governs the whole installation (rebrand R1). A later stage adds the
    // Organization preferences screen (identity, branding, defaults) at the top of this menu.
    id: 'organization',
    label: 'Organization',
    items: [
      // Organization preferences (rebrand R2–R4): appearance and regional defaults (org.view) and
      // brandings (branding.view), and—folded in as tabs, no longer sidebar items of their own—the
      // single sign-on providers (auth.view), each user's two-step (mfa.view), the sign-in policy
      // (security.view) and the data retention defaults as a Housekeeping tab (retentiondefaults.view).
      // `also` lists the extra catalogue screens this one item owns (Sign-in holds auth/security/mfa),
      // so those permissions stay grantable in the role editor and any of their views opens the item.
      // The sign-in and retention routes stay mounted as a fallback and keep this item current.
      { screen: 'Organization preferences', also: ['Sign-in', 'Retention defaults'], icon: 'organization', path: '/organization', routes: ['organization', 'sign-in', 'sign-in-two-step', 'sign-in-policy', 'retention-default'] },
      // Projects (list and New project) is reachable with no project at all, which the switcher is not.
      { screen: 'Projects', icon: 'projects', path: '/organization/projects', routes: ['projects'] },
      { screen: 'Audit log', icon: 'audit', path: '/organization/audit', routes: ['audit'] },
    ],
  },
  {
    // Backups (2026-12-09): the database backups (ADR 0047, ADR 0049; tabs Overview, Jobs and
    // Destinations) and the incremental audit log backups (tabs Jobs and Destinations), both for a
    // holder of backups.view. The destinations are shared; each screen shows them under its own tabs.
    id: 'backups',
    label: 'Backups',
    items: [
      // `also: ['Backups']`: the catalogue's backup permissions sit on screen Backups, so the role
      // editor lists them under this item. They govern both backup screens.
      { screen: 'Database backups', also: ['Backups'], icon: 'backups', path: '/backups/database', perm: 'backups.view', routes: ['backups', 'backup-jobs', 'backup-destinations'] },
      { screen: 'Audit log backups', icon: 'audit', path: '/backups/audit-log', perm: 'backups.view', routes: ['audit-backups', 'audit-backup-destinations'] },
    ],
  },
];
const GUIDE = { screen: 'Guide', icon: 'guide', path: '/guide', routes: ['guide', 'guidePage'] };

// A caller with more projects than this gets a filter in the project switcher (R16).
export const MAX_PROJECTS = 8;
// The switcher lists at most this many projects at once; the rest are found by typing.
export const SWITCH_LIMIT = 20;

// grants is the caller's scope map that judges a permission: a project-judged one on project's map,
// which the server fills with the global roles and the ones there, else the global map; global-only and
// any-assignment ones on the global map, which the server already fills by those rules.
const grants = (effective, judged, project) =>
  (judged === 'project' && project != null && effective.projects[project]) || effective.global;

// scopeOf is the scope the caller holds perm at in project: 'own', 'all' or undefined (not held).
export function scopeOf(catalogue, effective, perm, project) {
  const entry = catalogue.find((e) => e.id === perm);
  return entry ? grants(effective, entry.judged, project)[perm] : undefined;
}

// can tells whether the caller holds perm, at Own or All scope, in project (leave it out on a
// global screen; pass the item's own project on /runs/{id}).
export const can = (catalogue, effective, perm, project) => Boolean(scopeOf(catalogue, effective, perm, project));

// holdsAdmin tells whether the caller holds every catalogue permission at All on their global role,
// as the Admin role does: what a restore needs, since it brings back the users and roles of its day.
export const holdsAdmin = (catalogue, effective) => catalogue.length > 0 && catalogue.every((e) => effective.global[e.id] === 'all');

// canOn judges a scope on one item as the server's allowed does: All acts on any item, Own only on
// one the caller owns. owner is the item's username, '' once that user is gone.
export const canOn = (scope, owner, username) => scope === 'all' || (scope === 'own' && Boolean(owner) && owner === username);

// stored is the listed project that name matches without regard to case, else undefined: names
// ignore case (R3), so a remembered or typed spelling still finds its project.
export const stored = (projects, name) => (name ? projects.find((p) => p.toLowerCase() === String(name).toLowerCase()) : undefined);

const shows = (catalogue, effective, { screen, also, rest, perm }, project) =>
  (rest === undefined || project != null) &&
  (perm
    ? can(catalogue, effective, perm, project)
    : catalogue.some((e) => [screen, ...(also ?? [])].includes(e.screen) && e.id.endsWith('.view') && can(catalogue, effective, e.id, project)));

const byName = (a, b) => a.toLowerCase().localeCompare(b.toLowerCase()) || (a < b ? -1 : a > b ? 1 : 0);

// sidebar is {groups: [{id, label, items}], bottom: [items]}, each item {label, icon, href, routes}.
// A screen shows when the caller holds one of its .view permissions where it applies, a project
// screen only with a project to link to; a group with no item is left out (R11). project is the
// current project. A project is chosen in the context bar (switchList); the Projects screen is in Administration.
export function sidebar(catalogue, effective, project) {
  const ok = (i) => shows(catalogue, effective, i, project);
  const item = (i) => {
    const swapped = i.without && !can(catalogue, effective, i.without[0], project);
    return { screen: i.screen, also: i.also, label: i.screen, icon: i.icon, href: swapped ? i.without[1] : (i.path ?? '/p/' + encodeURIComponent(project) + i.rest), routes: i.routes };
  };
  const groups = GROUPS.map(({ id, label, items }) => ({ id, label, items: items.filter(ok).map(item) })).filter((g) => g.items.length);
  return { groups, bottom: ok(GUIDE) ? [item(GUIDE)] : [] };
}

// switchList is what the project switcher shows: {items, more}. Projects are in name order without
// regard to case and the ones containing query (any case) only; at most SWITCH_LIMIT show, the
// current project always among them, and more counts the ones left out.
export function switchList(projects, current, query = '') {
  const q = query.trim().toLowerCase();
  const found = [...projects].sort(byName).filter((p) => p.toLowerCase().includes(q));
  const keep = new Set(found.slice(0, SWITCH_LIMIT));
  if (found.includes(current) && !keep.has(current)) {
    keep.delete(found[SWITCH_LIMIT - 1]);
    keep.add(current);
  }
  return { items: found.filter((p) => keep.has(p)), more: found.length - keep.size };
}

// Stored sidebar state (KTD5): which categories are closed and whether the sidebar is a rail. It
// lives in browser storage as {v, rail, closed}; parse reads whatever was stored and keeps only
// what it understands, so a bad value is the default of everything open and no rail.
const TOGGLES = GROUPS.filter((g) => g.label).map((g) => g.id);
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
