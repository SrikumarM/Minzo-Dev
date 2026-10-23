// SPDX-License-Identifier: Apache-2.0
//
// The shell (docs/web-ui.md sections 1 and 19): session bootstrap, the sidebar, routes.
import { useEffect, useRef, useState } from 'react';
import { api, configure } from './lib/api.js';
import { can, sidebar } from './lib/nav.js';
import { landing, projectPath, redirect, withProject } from './lib/router.js';
import { SessionContext, navigate, usePoll, useRoute } from './hooks.js';
import { Diagnostics } from './ui/Diagnostics.jsx';
import { Empty } from './ui/Empty.jsx';
import { Glyph } from './ui/Glyph.jsx';
import { PageHeader } from './ui/PageHeader.jsx';
import { Select } from './ui/Select.jsx';
import { Toasts } from './ui/Toast.jsx';
import Login, { ChoosePassword } from './screens/Login.jsx';
import Account from './screens/Account.jsx';
import NotFound from './screens/NotFound.jsx';
import Dashboard from './screens/Dashboard.jsx';
import Pipelines from './screens/Pipelines.jsx';
import Pipeline from './screens/Pipeline.jsx';
import Run from './screens/Run.jsx';
import Environments from './screens/Environments.jsx';
import Environment from './screens/Environment.jsx';
import Agents from './screens/Agents.jsx';
import Tokens from './screens/Tokens.jsx';
import Robots from './screens/Robots.jsx';
import Connections from './screens/Connections.jsx';
import Library from './screens/Library.jsx';
import Tasks from './screens/Tasks.jsx';
import Users from './screens/Users.jsx';
import Roles from './screens/Roles.jsx';
import Projects from './screens/Projects.jsx';
import Audit from './screens/Audit.jsx';
import Guide from './screens/Guide.jsx';
import { everyPage } from './lib/dashboard.js';

export const WORDMARK = 'pipelines';
// BRAND sets the wordmark heavy and wide beside the mark, in the sidebar and on the sign-in page.
export const BRAND = 'flex items-center gap-2.5 px-1.5 text-base font-extrabold tracking-[-0.01em] text-ink font-stretch-[118%]';

// Route name to screen. Every screen receives these props:
//   project  the project name from the path, or undefined on a global route
//   id       the numeric id from the path (/runs/{id}, pipelines/{id}, environments/{id}), or undefined
//   page     the Guide page from /guide/{page}, or undefined
//   query    URLSearchParams of the address
//   session  {me (GET /api/me, with effective), roles (GET /api/roles items), projects (names from
//            GET /api/projects), catalogue (GET /api/permissions items), can(perm, project),
//            reload()}: can() judges perm like the server (lib/nav.js); leave project out on a global
//            screen, and pass the run's own project on /runs/{id}; reload() reads the session again,
//            so a new project reaches the switcher and a changed role the sidebar
// useSession() returns the same session object.
const SCREENS = {
  account: Account,
  dashboard: Dashboard,
  pipelines: Pipelines,
  pipeline: Pipeline,
  run: Run,
  environments: Environments,
  environment: Environment,
  agents: Agents,
  regtokens: Tokens,
  robots: Robots,
  connections: Connections,
  library: Library,
  tasks: Tasks,
  users: Users,
  roles: Roles,
  projects: Projects,
  audit: Audit,
  guide: Guide,
  guidePage: Guide,
  notfound: NotFound,
};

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
  // undefined while loading, null when signed out, else {me, roles, projects, catalogue}.
  const [session, setSession] = useState(undefined);
  const [bootError, setBootError] = useState(null);

  const load = async () => {
    setBootError(null);
    try {
      const me = await api('/api/me');
      if (me.mustChangePassword) return setSession({ me, roles: [], projects: [], catalogue: [] });
      const [roles, projects, catalogue] = await Promise.all([api('/api/roles'), everyPage('/api/projects'), api('/api/permissions')]);
      setSession({ me, roles: roles.items, projects: projects.items.map((p) => p.name), catalogue: catalogue.items });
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
  // Where a fresh session or a moved path goes: sign-in lands on next or the last project, and
  // /approvals opens the Dashboard (R81).
  let away = null;
  if (signedIn && (route.name === 'login' || (route.name === 'home' && session.projects.length > 0))) {
    away = landing(route.query.get('next'), session.projects, remembered());
  } else if (signedIn) {
    away = redirect(route.path, session.projects, remembered());
  }
  useEffect(() => {
    if (away) navigate(away, { replace: true });
  }, [away]);

  if (bootError) {
    return (
      <main className="mx-auto max-w-[520px] px-4 py-16">
        <Diagnostics error={bootError} />
        <button type="button" onClick={load}>
          Retry
        </button>
      </main>
    );
  }
  if (session === undefined || away) return <main className="px-4 py-16 text-center text-ink-2">Loading</main>;
  if (session === null) {
    return <Login onSignedIn={(user) => (user.mustChangePassword ? setSession({ me: user, roles: [], projects: [], catalogue: [] }) : load())} />;
  }
  if (session.me.mustChangePassword) return <ChoosePassword onDone={load} />;

  const value = { ...session, reload: load, can: (perm, project) => can(session.catalogue, session.me.effective, perm, project) };
  const Screen = route.name === 'home' ? NoProjects : SCREENS[route.name];
  return (
    <SessionContext.Provider value={value}>
      <Toasts>
        <Shell route={route} session={value} onSignedOut={() => setSession(null)}>
          <Screen project={route.params.project} id={route.params.id} page={route.params.page} query={route.query} session={value} />
        </Shell>
      </Toasts>
    </SessionContext.Provider>
  );
}

function Shell({ route, session, onSignedOut, children }) {
  const { me, projects, catalogue } = session;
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

  // R85: the Dashboard item counts the approvals the user can decide, in every project, for a
  // user who may view approvals anywhere.
  const { global, projects: inProjects } = me.effective;
  const seesApprovals = [global, ...Object.values(inProjects)].some((g) => g['approvals.view']);
  const pending = usePoll(() => (seesApprovals ? everyPage('/api/approvals?decidable=true') : null), seesApprovals ? 15000 : null, [seesApprovals]);
  const toDecide = pending.data?.items.length ?? 0;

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

  const closeNav = () => {
    setNavOpen(false);
    menuRef.current.focus();
  };

  const nav = sidebar(catalogue, me.effective, project);
  const link = (item) => (
    <li key={item.label}>
      <a
        href={item.href}
        aria-current={item.routes.includes(route.name) ? 'page' : undefined}
        className="flex min-h-8 items-center justify-between gap-2 rounded-ctl px-2.5 py-1 font-medium text-ink-2 no-underline hover:bg-panel/60 hover:text-ink aria-[current=page]:bg-ink aria-[current=page]:font-semibold aria-[current=page]:text-on-ink max-sm:min-h-11"
      >
        {item.label}
        {item.label === 'Dashboard' && toDecide > 0 && (
          <span className="rounded-chip bg-wait px-1.5 py-[3px] text-[11px] leading-none font-bold text-on-ink tabular-nums">
            <span aria-hidden="true">{toDecide}</span>
            <span className="sr-only">
              , {toDecide} {toDecide === 1 ? 'approval' : 'approvals'} waiting for your review
            </span>
          </span>
        )}
      </a>
    </li>
  );
  const name = me.displayName || me.username;

  return (
    <div className="min-h-dvh shell:grid shell:grid-cols-[236px_minmax(0,1fr)]">
      <header className="sticky top-0 z-30 flex h-12 items-center gap-2 border-b border-rule bg-fog px-2 shell:hidden">
        <button ref={menuRef} type="button" className="icon" aria-label="Menu" aria-expanded={navOpen} aria-controls="nav" onClick={() => setNavOpen(true)}>
          <Glyph name="menu" />
        </button>
        {/* not a link: Tab from Menu goes straight into the opened sidebar, which has the home link */}
        <span className={BRAND}>
          <Glyph name="mark" />
          {WORDMARK}
        </span>
      </header>
      {navOpen && <div className="fixed inset-0 z-40 bg-scrim shell:hidden" onClick={closeNav} />}
      <nav
        id="nav"
        className={`flex-col gap-[18px] overflow-hidden bg-fog px-3.5 py-5 shell:sticky shell:top-0 shell:flex shell:h-dvh ${navOpen ? 'fixed inset-y-0 left-0 z-50 flex w-[min(300px,86vw)] shadow-float' : 'hidden'}`}
        aria-label="Main"
        onKeyDown={(e) => {
          if (e.key === 'Escape' && navOpen) closeNav();
        }}
      >
        <div className="flex shrink-0 items-center justify-between gap-2">
          <a className={`${BRAND} no-underline`} href="/">
            <Glyph name="mark" />
            {WORDMARK}
          </a>
          {navOpen && (
            <button type="button" className="icon" aria-label="Close menu" onClick={closeNav}>
              <Glyph name="close" />
            </button>
          )}
        </div>
        <div className="flex min-h-0 flex-1 flex-col gap-[18px] overflow-y-auto">
          {project != null && <Select label="Project" hideLabel value={project} onChange={pick} options={[...new Set([project, ...projects])].map((p) => ({ value: p, label: p }))} />}
          <div className="flex flex-col gap-3.5">
            {nav.groups.map((g) => (
              <div key={g.label ?? 'top'}>
                {g.label && (
                  <h2 id={`nav-${g.label}`} className="mb-1 px-2.5 text-xs font-semibold text-ink-2">
                    {g.label}
                  </h2>
                )}
                <ul className="flex flex-col gap-0.5" aria-labelledby={g.label ? `nav-${g.label}` : undefined}>
                  {g.items.map(link)}
                </ul>
              </div>
            ))}
          </div>
        </div>
        <div className="flex shrink-0 flex-col gap-3">
          <ul className="flex flex-col gap-0.5">{nav.bottom.map(link)}</ul>
          <div className="flex items-center justify-between gap-2 border-t border-rule px-2.5 pt-3 text-sm">
            <span className="min-w-0 truncate font-semibold">{name}</span>
            <button type="button" className="text" onClick={signOut}>
              Sign out
            </button>
          </div>
          <Diagnostics error={signOutError} />
        </div>
      </nav>
      <main ref={mainRef} tabIndex={-1} inert={navOpen || undefined} className="mx-auto w-full max-w-[1380px] min-w-0 px-4 pt-7 pb-16 sm:px-[clamp(16px,3.2vw,44px)]">
        {children}
      </main>
    </div>
  );
}

function NoProjects() {
  return (
    <>
      <PageHeader title="No projects yet" />
      <Empty>An administrator must give your account a role before you can see a project.</Empty>
    </>
  );
}
