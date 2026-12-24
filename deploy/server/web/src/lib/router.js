// SPDX-License-Identifier: Apache-2.0
//
// The SPA's routes (docs/web-ui.md section 1, plus sign-in and the item pages) and the
// rules for where a fresh session may land (KTD5). Pure: no DOM, so node --test loads it.
import { stored } from './nav.js';

const ROUTES = {
  home: '/',
  login: '/login',
  signup: '/signup',
  overview: '/overview',
  dashboard: '/p/:project',
  pipelines: '/p/:project/pipelines',
  'pipelines-new': '/p/:project/pipelines/new',
  pipeline: '/p/:project/pipelines/:id',
  'pipeline-edit': '/p/:project/pipelines/:id/edit',
  environments: '/p/:project/environments',
  environment: '/p/:project/environments/:id',
  connections: '/p/:project/connections',
  library: '/p/:project/library',
  'secure-file': '/p/:project/library/files/:id',
  notifications: '/p/:project/notifications',
  retention: '/p/:project/retention',
  approvals: '/approvals',
  agents: '/agents',
  binaries: '/agents/binaries',
  'binaries-versions': '/agents/binaries/versions',
  'binaries-install': '/agents/binaries/install',
  pools: '/pools',
  templates: '/templates',
  template: '/templates/:id',
  // Global admin screens live under the menu they sit in (rebrand R1): Tokens in Agents, Users and
  // Roles in User management, everything installation-wide in Organization. The old /admin/* paths
  // redirect (moved, below). The API routes are unchanged: /api/regtokens and the rest keep their names.
  regtokens: '/agents/tokens',
  tasks: '/agents/tasks',
  users: '/user-management/users',
  organization: '/organization',
  'sign-in': '/organization/sign-in',
  'sign-in-two-step': '/organization/sign-in/two-step',
  'sign-in-policy': '/organization/sign-in/policy',
  audit: '/organization/audit',
  'approval-requests': '/approval-requests',
  'approval-settings': '/approval-requests/settings',
  roles: '/user-management/roles',
  projects: '/organization/projects',
  'retention-default': '/organization/retention',
  backups: '/backups/database',
  'backup-destinations': '/backups/database/destinations',
  'backup-jobs': '/backups/database/jobs',
  'audit-backups': '/backups/audit-log',
  'audit-backup-destinations': '/backups/audit-log/destinations',
  guide: '/guide',
  guidePage: '/guide/:page',
  // The kinds reference the Connections dialog opens in a new tab: a reference, so it is global
  // and carries no project.
  'connection-kinds': '/connections/kinds',
  // The editor's keyboard-shortcuts reference, opened in a new tab from the YAML editor; global.
  shortcuts: '/shortcuts',
  run: '/runs/:id',
};

// match returns the route name and its params ({project, id, page}) for a pathname, or notfound.
export function match(path) {
  const segs = path.split('/').slice(1);
  for (const [name, pattern] of Object.entries(ROUTES)) {
    const want = pattern.split('/').slice(1);
    if (want.length !== segs.length) continue;
    const params = {};
    const ok = want.every((w, i) => {
      if (w === ':id') return /^\d+$/.test(segs[i]) && (params.id = Number(segs[i])) >= 0;
      if (w !== ':project' && w !== ':page') return w === segs[i];
      const key = w.slice(1);
      try {
        params[key] = decodeURIComponent(segs[i]);
      } catch {
        return false;
      }
      return params[key] !== '';
    });
    if (ok) return { name, params };
  }
  return { name: 'notfound', params: {} };
}

// safeNext returns next when it is a path on this site that the router knows, else null, so a
// crafted sign-in link cannot send a fresh session to another site. The sign-in and first-run setup
// screens are refused as well: landing a fresh session back on either is a loop, not a page.
export function safeNext(next) {
  if (typeof next !== 'string' || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) return null;
  const name = match(next.split(/[?#]/)[0]).name;
  return name === 'notfound' || name === 'login' || name === 'signup' ? null : next;
}

export const projectPath = (project, rest = '') => '/p/' + encodeURIComponent(project) + rest;

// switchPath is the address that shows the same screen in another project: /p/A/pipelines becomes
// /p/B/pipelines. An object of the first project (pipeline 5, environment 3) does not exist in the
// second, so its list opens; a path with no project (a run) opens the Dashboard.
export function switchPath(path, project) {
  const m = match(path);
  if (m.params.project === undefined) return projectPath(project);
  const rest = path.split('/').slice(3);
  if (m.params.id !== undefined) rest.splice(rest.indexOf(String(m.params.id))); // an item page, and what follows it
  const at = () => projectPath(project, rest.length ? '/' + rest.join('/') : '');
  while (rest.length && match(at()).name === 'notfound') rest.pop(); // /library/files/5 opens the Library
  return at();
}

// landing is where a fresh session goes: next, else the user's landing page (Preferences) in their
// default project, else the last project used, else the first. prefs is optional.
export function landing(next, projects, last, prefs) {
  const p = stored(projects, prefs?.defaultProject) ?? stored(projects, last) ?? projects[0];
  if (!p) return safeNext(next) ?? '/';
  const page = { pipelines: '/pipelines', overview: null }[prefs?.landingPage];
  return safeNext(next) ?? (prefs?.landingPage === 'overview' ? '/overview' : projectPath(p, page ?? ''));
}

// MOVED maps a retired address to its current one (path only, no query): the global admin screens
// left the single /admin/* namespace for the menu they sit in (rebrand R1), and the two Users tab
// addresses ADR 0052 gave Sign-in open its folded-in tabs under Organization preferences (ADR 0057).
// My account became a popup (rebrand), so its old page and ?tab=preferences link open the home route.
const MOVED = {
  '/account': '/',
  '/admin/regtokens': '/agents/tokens',
  '/admin/users': '/user-management/users',
  '/admin/roles': '/user-management/roles',
  '/admin/organization': '/organization',
  '/admin/sign-in': '/organization/sign-in',
  '/admin/sign-in/two-step': '/organization/sign-in/two-step',
  '/admin/sign-in/policy': '/organization/sign-in/policy',
  '/admin/retention': '/organization/retention',
  '/admin/backups': '/backups/database',
  '/admin/backups/jobs': '/backups/database/jobs',
  '/admin/backups/destinations': '/backups/database/destinations',
  // Backups left Organization for a menu of its own (2026-12-09).
  '/organization/backups': '/backups/database',
  '/organization/backups/jobs': '/backups/database/jobs',
  '/organization/backups/destinations': '/backups/database/destinations',
  '/organization/audit-backups': '/backups/audit-log',
  '/organization/audit-backups/destinations': '/backups/audit-log/destinations',
  '/backups': '/backups/database',
  // Approval requests left Organization for a menu of its own.
  '/organization/approval-requests': '/approval-requests',
  '/admin/projects': '/organization/projects',
  '/admin/audit': '/organization/audit',
  '/admin/users/sso': '/organization/sign-in',
  '/admin/users/mfa': '/organization/sign-in/two-step',
  // The agent binaries screen was "Downloads" at /agents/downloads (rebrand); keep the old links working.
  '/agents/downloads': '/agents/binaries',
  '/agents/downloads/versions': '/agents/binaries/versions',
};

// redirect is where a moved path goes, else null: a retired address goes to its current one (MOVED),
// the Approvals inbox became the Dashboard's reviews tab, so /approvals opens the Dashboard of the
// last project on that tab (plan R81, KTD6), the old Tasks address opens the imported
// tasks under Agents, and the project Templates screens open the global ones, where a library
// keeps its id (ADR 0031).
export function redirect(path, projects, last) {
  if (path === '/tasks') return '/agents/tasks';
  if (MOVED[path]) return MOVED[path];
  const old = path.match(/^\/p\/[^/]+(\/templates(?:\/\d+)?)$/);
  if (old) return old[1];
  if (match(path).name !== 'approvals') return null;
  // The Dashboard shows one section at a time, so the bookmark names the one it came for; a caller
  // with no project at all lands nowhere to name.
  const to = landing(null, projects, last);
  return to === '/' ? to : to + '?tab=reviews';
}

// canonicalProject is path with its project spelled as the project is stored, when the path names
// it in another case (names ignore case, R3); any other path is returned as it is.
export function canonicalProject(path, projects) {
  const project = match(path).params.project;
  const real = stored(projects, project);
  if (!real || real === project) return path;
  const segs = path.split('/');
  segs[2] = encodeURIComponent(real);
  return segs.join('/');
}
