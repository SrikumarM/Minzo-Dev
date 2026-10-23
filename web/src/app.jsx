// SPDX-License-Identifier: Apache-2.0
//
// The shell (docs/web-ui.md section 1): session bootstrap, top bar, left navigation, routes.
import { useEffect, useRef, useState } from 'react';
import { api, configure } from './lib/api.js';
import { can } from './lib/roles.js';
import { landing, projectPath, withProject } from './lib/router.js';
import { SessionContext, navigate, usePoll, useRoute } from './hooks.js';
import { Diagnostics } from './ui/Diagnostics.jsx';
import Login, { ChoosePassword } from './screens/Login.jsx';
import Account from './screens/Account.jsx';
import NotFound from './screens/NotFound.jsx';
import Dashboard from './screens/Dashboard.jsx';
import Approvals from './screens/Approvals.jsx';
import Pipelines from './screens/Pipelines.jsx';
import Pipeline from './screens/Pipeline.jsx';
import Run from './screens/Run.jsx';
import Environments from './screens/Environments.jsx';
import Environment from './screens/Environment.jsx';
import Agents from './screens/Agents.jsx';
import RegTokens from './screens/RegTokens.jsx';
import Connections from './screens/Connections.jsx';
import Library from './screens/Library.jsx';
import Tasks from './screens/Tasks.jsx';
import Users from './screens/Users.jsx';
import Audit from './screens/Audit.jsx';
import { everyPage } from './lib/dashboard.js';

export const WORDMARK = 'pipelines';

// Route name to screen. Every screen receives these props:
//   project  the project name from the path, or undefined on a global route
//   id       the numeric id from the path (/runs/{id}, pipelines/{id}, environments/{id}), or undefined
//   query    URLSearchParams of the address
//   session  {me (GET /api/me), roles (GET /api/roles items), projects (names from GET /api/projects),
//            can(perm, project)}: can() uses the project role, else the global role; leave project out
//            on a global screen, and pass the run's own project on /runs/{id} (KTD5)
// useSession() returns the same session object.
const SCREENS = {
  account: Account,
  dashboard: Dashboard,
  approvals: Approvals,
  pipelines: Pipelines,
  pipeline: Pipeline,
  run: Run,
  environments: Environments,
  environment: Environment,
  agents: Agents,
  regtokens: RegTokens,
  connections: Connections,
  library: Library,
  tasks: Tasks,
  users: Users,
  audit: Audit,
  notfound: NotFound,
};

// Navigation entries: rest is a path under /p/{project}, path a global route.
const MAIN = [
  { label: 'Dashboard', rest: '', routes: ['dashboard'] },
  { label: 'Pipelines', rest: '/pipelines', routes: ['pipelines', 'pipeline'] },
  { label: 'Approvals', path: '/approvals', routes: ['approvals'], badge: true },
  { label: 'Environments', rest: '/environments', routes: ['environments', 'environment'] },
  { label: 'Pools and agents', path: '/agents', routes: ['agents'] },
];
const ADMIN = [
  { label: 'Registration tokens', path: '/admin/regtokens', routes: ['regtokens'] },
  { label: 'Connections', rest: '/connections', routes: ['connections'] },
  { label: 'Library', rest: '/library', routes: ['library'] },
  { label: 'Tasks', path: '/tasks', routes: ['tasks'] },
  { label: 'Users and roles', path: '/admin/users', routes: ['users'] },
  { label: 'Audit log', path: '/admin/audit', routes: ['audit'] },
];

// Browser storage holds only the last project, and may be unavailable.
const LAST = 'ci.lastProject';
const remembered = () => {
  try {
    return localStorage.getItem(LAST);
  } catch {
    return null;
  }
};
const remember = (p) => {
  try {
    localStorage.setItem(LAST, p);
  } catch {
    /* storage off: the picker still works for this page */
  }
};

// follow sends same-origin left clicks on plain links through the history API.
function follow(e) {
  const a = e.target.closest?.('a[href]');
  if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  if (a.target || a.hasAttribute('download')) return;
  const url = new URL(a.href);
  if (url.origin !== location.origin || /^\/(api|download)\//.test(url.pathname)) return;
  e.preventDefault();
  document.querySelectorAll(':popover-open').forEach((p) => p.hidePopover());
  navigate(url.pathname + url.search + url.hash);
}

export default function App() {
  const route = useRoute();
  // undefined while loading, null when signed out, else {me, roles, projects}.
  const [session, setSession] = useState(undefined);
  const [bootError, setBootError] = useState(null);

  const load = async () => {
    setBootError(null);
    try {
      const me = await api('/api/me');
      if (me.mustChangePassword) return setSession({ me, roles: [], projects: [] });
      const [roles, projects] = await Promise.all([api('/api/roles'), everyPage('/api/projects')]);
      setSession({ me, roles: roles.items, projects: projects.items.map((p) => p.name) });
    } catch (err) {
      if (err.status === 401) setSession(null);
      else setBootError(err);
    }
  };

  useEffect(() => {
    configure({
      here: () => location.pathname + location.search,
      navigate: (path) => {
        setSession(null);
        navigate(path, { replace: true });
      },
      passwordDue: () => setSession((s) => s && { ...s, me: { ...s.me, mustChangePassword: true } }),
    });
    document.addEventListener('click', follow);
    load();
    return () => document.removeEventListener('click', follow);
  }, []);

  const signedIn = session && !session.me.mustChangePassword;
  const goHome = signedIn && (route.name === 'login' || (route.name === 'home' && session.projects.length > 0));
  useEffect(() => {
    if (goHome) navigate(landing(route.query.get('next'), session.projects, remembered()), { replace: true });
  }, [goHome]);

  if (bootError) {
    return (
      <main className="boot">
        <Diagnostics error={bootError} />
        <button type="button" onClick={load}>
          Retry
        </button>
      </main>
    );
  }
  if (session === undefined || goHome) return <main className="boot muted">Loading</main>;
  if (session === null) return <Login onSignedIn={(user) => (user.mustChangePassword ? setSession({ me: user, roles: [], projects: [] }) : load())} />;
  if (session.me.mustChangePassword) return <ChoosePassword onDone={load} />;

  const value = { ...session, can: (perm, project) => can(session.me, session.roles, perm, project) };
  const Screen = route.name === 'home' ? NoProjects : SCREENS[route.name];
  return (
    <SessionContext.Provider value={value}>
      <Shell route={route} session={value} onSignedOut={() => setSession(null)}>
        <Screen project={route.params.project} id={route.params.id} query={route.query} session={value} />
      </Shell>
    </SessionContext.Provider>
  );
}

function Shell({ route, session, onSignedOut, children }) {
  const { me, projects } = session;
  const [picked, setPicked] = useState(remembered);
  const [navOpen, setNavOpen] = useState(false);
  const [signOutError, setSignOutError] = useState(null);
  const mainRef = useRef(null);
  const menuRef = useRef(null);
  const first = useRef(true);

  const project = route.params.project ?? (projects.includes(picked) ? picked : projects[0]);
  useEffect(() => {
    if (route.params.project) remember(route.params.project);
  }, [route.params.project]);

  useEffect(() => {
    setNavOpen(false);
    if (first.current) return void (first.current = false);
    scrollTo(0, 0);
    mainRef.current?.focus({ preventScroll: true });
  }, [route.path]);

  // KTD5: the badge polls only for a user who holds a role.
  const hasRole = me.roles.length > 0;
  const pending = usePoll(() => (hasRole ? everyPage('/api/approvals?status=pending') : null), hasRole ? 15000 : null, [hasRole]);
  const toDecide = pending.data?.items.filter((a) => a.canApprove).length ?? 0;

  const signOut = async () => {
    setSignOutError(null);
    try {
      await api('/api/auth/logout', { method: 'POST' });
    } catch (err) {
      if (err.status !== 401) return setSignOutError(err);
    }
    onSignedOut();
    navigate('/login', { replace: true });
  };

  const pick = (p) => {
    setPicked(p);
    remember(p);
    navigate(withProject(route.path, p));
  };

  const link = (item) => {
    const href = item.path ?? (project != null ? projectPath(project, item.rest) : null);
    if (href == null) return null;
    const current = item.routes.includes(route.name);
    return (
      <li key={item.label}>
        <a href={href} aria-current={current ? 'page' : undefined}>
          {item.label}
          {item.badge && toDecide > 0 && (
            <span className="badge">
              {toDecide}
              <span className="sr-only"> waiting for your decision</span>
            </span>
          )}
        </a>
      </li>
    );
  };

  return (
    <div className="shell">
      <header className="topbar">
        <button
          ref={menuRef}
          type="button"
          className="menu-button"
          aria-expanded={navOpen}
          aria-controls="nav"
          onClick={() => setNavOpen(!navOpen)}
        >
          {navOpen ? 'Close' : 'Menu'}
        </button>
        <a className="wordmark" href="/">
          {WORDMARK}
        </a>
        {project != null && (
          <select className="picker" aria-label="Project" value={project} onChange={(e) => pick(e.target.value)}>
            {[...new Set([project, ...projects])].map((p) => (
              <option key={p}>{p}</option>
            ))}
          </select>
        )}
        <button type="button" className="user-button" popoverTarget="user-menu">
          {me.displayName || me.username}
        </button>
        <div id="user-menu" className="menu" popover="auto">
          <a href="/account">My account</a>
          <button type="button" onClick={signOut}>
            Sign out
          </button>
          <Diagnostics error={signOutError} />
        </div>
      </header>
      <nav
        id="nav"
        className={navOpen ? 'nav open' : 'nav'}
        aria-label="Main"
        onKeyDown={(e) => {
          if (e.key === 'Escape' && navOpen) {
            setNavOpen(false);
            menuRef.current.focus();
          }
        }}
      >
        <ul>{MAIN.map(link)}</ul>
        <h2 className="nav-group" id="nav-admin">
          Admin
        </h2>
        <ul aria-labelledby="nav-admin">{ADMIN.map(link)}</ul>
        <ul className="nav-account">
          <li>
            <a href="/account" aria-current={route.name === 'account' ? 'page' : undefined}>
              My account
            </a>
          </li>
          <li>
            <button type="button" onClick={signOut}>
              Sign out
            </button>
            <Diagnostics error={signOutError} />
          </li>
        </ul>
      </nav>
      <main ref={mainRef} tabIndex={-1} inert={navOpen || undefined}>
        {children}
      </main>
    </div>
  );
}

function NoProjects() {
  return (
    <>
      <h1>No projects yet</h1>
      <div className="sheet">
        <div className="panel">
          <p>An administrator must give your account a role before you can see a project.</p>
        </div>
      </div>
    </>
  );
}
