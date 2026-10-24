// SPDX-License-Identifier: Apache-2.0
//
// The shell (docs/web-ui.md sections 1 and 19): session bootstrap, the sidebar, routes.
import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { api, configure } from './lib/api.js';
import { NAV_KEY, can, parse, sidebar, stateValue, stored, toggleGroup, toggleRail } from './lib/nav.js';
import { canonicalProject, landing, redirect } from './lib/router.js';
import { read, write } from './lib/storage.js';
import { SessionContext, navigate, usePoll, useRoute } from './hooks.js';
import { Diagnostics } from './ui/Diagnostics.jsx';
import { Empty } from './ui/Empty.jsx';
import { Glyph } from './ui/Glyph.jsx';
import { PageHeader } from './ui/PageHeader.jsx';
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
import Pools from './screens/Pools.jsx';
import Tokens from './screens/Tokens.jsx';
import Robots from './screens/Robots.jsx';
import Connections from './screens/Connections.jsx';
import Library from './screens/Library.jsx';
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
//            so a new project reaches the sidebar and a changed role the menus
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
  pools: Pools,
  regtokens: Tokens,
  robots: Robots,
  connections: Connections,
  library: Library,
  users: Users,
  roles: Roles,
  projects: Projects,
  audit: Audit,
  guide: Guide,
  guidePage: Guide,
  notfound: NotFound,
};

// Browser storage holds the last project and the sidebar state (lib/nav.js), and may be unavailable.
const LAST = 'ci.lastProject';
const remembered = () => read(LAST);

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
    // A project typed in another case becomes its stored spelling before any screen reads it (R4).
    const spelled = canonicalProject(route.path, session.projects);
    if (!away && spelled !== route.path) away = spelled + location.search + location.hash;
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

// The sidebar turns into a rail only where it is a sidebar: at 901 pixels and wider (R19).
const WIDE = '(min-width: 901px)';
const useWide = () =>
  useSyncExternalStore(
    (changed) => {
      const m = matchMedia(WIDE);
      m.addEventListener('change', changed);
      return () => m.removeEventListener('change', changed);
    },
    () => matchMedia(WIDE).matches,
  );

// A nav link is a 32px row (a 36px icon button in the rail). The page being shown is filled ink.
const ROW =
  'group relative flex min-h-8 items-center gap-2 rounded-ctl border border-transparent font-medium text-ink-2 no-underline hover:bg-panel/60 hover:text-ink aria-[current=page]:bg-ink aria-[current=page]:font-semibold aria-[current=page]:text-on-ink aria-[current=true]:font-semibold aria-[current=true]:text-ink max-sm:min-h-11';
// the current project, which is not a page, is told by its weight and a dot at the row's end
const ROW_OPEN = `${ROW} justify-between px-2.5 py-1 aria-[current=true]:after:size-1.5 aria-[current=true]:after:shrink-0 aria-[current=true]:after:rounded-full aria-[current=true]:after:bg-ink aria-[current=true]:after:content-['']`;
const ROW_RAIL = `${ROW} mx-auto size-9 justify-center p-0`;
const initial = (name) => [...name][0]?.toUpperCase();

function NavLink({ item, rail, route, count }) {
  const isProject = item.project !== undefined;
  const current = isProject ? (item.current ? 'true' : undefined) : item.routes.includes(route.name) ? 'page' : undefined;
  const badge = item.label === 'Dashboard' && count > 0;
  const waiting = badge ? `, ${count} ${count === 1 ? 'approval' : 'approvals'} waiting for your review` : '';
  if (rail) {
    return (
      <li>
        <a href={item.href} aria-current={current} aria-label={item.label + waiting} title={item.label} className={ROW_RAIL}>
          {isProject ? (
            <span aria-hidden="true" className="grid size-6 place-items-center rounded-chip bg-tint text-xs font-bold text-ink group-aria-[current=true]:bg-ink group-aria-[current=true]:text-on-ink">
              {initial(item.label)}
            </span>
          ) : (
            <Glyph name={item.icon} />
          )}
          {badge && (
            <span aria-hidden="true" className="absolute -top-1 -right-1 rounded-chip bg-wait px-1 py-0.5 text-[10px] leading-none font-bold text-on-ink tabular-nums">
              {count}
            </span>
          )}
        </a>
      </li>
    );
  }
  return (
    <li>
      <a href={item.href} aria-current={current} className={ROW_OPEN}>
        <span className="min-w-0 truncate">{item.label}</span>
        {badge && (
          <span className="rounded-chip bg-wait px-1.5 py-[3px] text-[11px] leading-none font-bold text-on-ink tabular-nums">
            <span aria-hidden="true">{count}</span>
            <span className="sr-only">{waiting}</span>
          </span>
        )}
      </a>
    </li>
  );
}

function NavGroup({ group, rail, first, open, onToggle, route, count }) {
  const items = (
    <ul id={`nav-${group.id}`} hidden={!rail && !open} aria-label={group.label ?? undefined} className={`flex flex-col gap-0.5 ${group.scroll ? 'max-h-60 overflow-y-auto' : ''}`}>
      {group.items.map((item) => (
        <NavLink key={item.label} item={item} rail={rail} route={route} count={count} />
      ))}
    </ul>
  );
  if (rail) {
    return (
      <div className="flex flex-col gap-0.5">
        {!first && <div className="mx-2 mb-1 border-t border-rule" />}
        {items}
      </div>
    );
  }
  return (
    <div>
      {group.label && (
        <h2 className="mb-1">
          <button
            type="button"
            aria-expanded={open}
            aria-controls={`nav-${group.id}`}
            onClick={() => onToggle(group.id)}
            className="w-full justify-between border-transparent px-2.5 text-xs font-semibold text-ink-2 hover:border-transparent hover:bg-transparent hover:text-ink max-sm:min-h-11"
          >
            {group.label}
            <span className={`inline-flex transition-transform ${open ? '' : '-rotate-90'}`}>
              <Glyph name="chevron" size={14} />
            </span>
          </button>
        </h2>
      )}
      {items}
    </div>
  );
}

function Shell({ route, session, onSignedOut, children }) {
  const { me, projects, catalogue } = session;
  const [picked, setPicked] = useState(remembered);
  const [navOpen, setNavOpen] = useState(false);
  const [navState, setNavState] = useState(() => parse(read(NAV_KEY)));
  const [signOutError, setSignOutError] = useState(null);
  const mainRef = useRef(null);
  const menuRef = useRef(null);
  const first = useRef(true);
  const wide = useWide();
  const rail = navState.rail && wide;

  // R17: the project in the address, else the remembered one while it is listed, else the first.
  const project = route.params.project ?? stored(projects, picked) ?? projects[0];
  useEffect(() => {
    const p = route.params.project;
    if (!p || !projects.includes(p)) return;
    setPicked(p);
    write(LAST, p);
  }, [route.params.project]);

  useEffect(() => {
    setNavOpen(false);
    if (first.current) return void (first.current = false);
    scrollTo(0, 0);
    mainRef.current?.focus({ preventScroll: true });
  }, [route.path]);
  useEffect(() => {
    if (wide) setNavOpen(false); // the drawer belongs to the phone layout
  }, [wide]);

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

  const change = (next) => {
    setNavState(next);
    write(NAV_KEY, stateValue(next));
  };

  const closeNav = () => {
    setNavOpen(false);
    menuRef.current.focus();
  };

  const nav = sidebar(catalogue, me.effective, project, projects);
  const name = me.displayName || me.username;

  return (
    <div className={`min-h-dvh shell:grid ${rail ? 'shell:grid-cols-[56px_minmax(0,1fr)]' : 'shell:grid-cols-[236px_minmax(0,1fr)]'}`}>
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
        className={`flex-col gap-[18px] overflow-hidden bg-fog py-5 shell:sticky shell:top-0 shell:flex shell:h-dvh ${rail ? 'px-2' : 'px-3.5'} ${navOpen ? 'fixed inset-y-0 left-0 z-50 flex w-[min(300px,86vw)] shadow-float' : 'hidden'}`}
        aria-label="Main"
        onClick={(e) => {
          // A link to the page already open changes no route, so the route effect would not close the drawer.
          if (navOpen && e.target.closest('a[href]')) closeNav();
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && navOpen) closeNav();
        }}
      >
        <div className={`flex shrink-0 items-center gap-2 ${rail ? 'flex-col' : 'justify-between'}`}>
          <a className={`${BRAND} no-underline`} href="/" aria-label={rail ? WORDMARK : undefined} title={rail ? WORDMARK : undefined}>
            <Glyph name="mark" />
            {!rail && WORDMARK}
          </a>
          {navOpen && (
            <button type="button" className="icon" aria-label="Close menu" onClick={closeNav}>
              <Glyph name="close" />
            </button>
          )}
          {wide && (
            <button type="button" className="icon" aria-label={rail ? 'Expand sidebar' : 'Collapse sidebar'} title={rail ? 'Expand sidebar' : 'Collapse sidebar'} onClick={() => change(toggleRail(navState))}>
              <Glyph name={rail ? 'panel-right' : 'panel-left'} />
            </button>
          )}
        </div>
        <div className="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto">
          {nav.groups.map((g, i) => (
            <NavGroup key={g.id} group={g} rail={rail} first={i === 0} open={!navState.closed.includes(g.id)} onToggle={(id) => change(toggleGroup(navState, id))} route={route} count={toDecide} />
          ))}
        </div>
        <div className="flex shrink-0 flex-col gap-3">
          <ul className="flex flex-col gap-0.5">
            {nav.bottom.map((item) => (
              <NavLink key={item.label} item={item} rail={rail} route={route} count={toDecide} />
            ))}
          </ul>
          <div className={`flex items-center gap-2 border-t border-rule pt-3 text-sm ${rail ? 'justify-center' : 'justify-between px-2.5'}`}>
            {!rail && <span className="min-w-0 truncate font-semibold">{name}</span>}
            {rail ? (
              <button type="button" className="icon" aria-label="Sign out" title={`Sign out ${name}`} onClick={signOut}>
                <Glyph name="signout" />
              </button>
            ) : (
              <button type="button" className="text" onClick={signOut}>
                Sign out
              </button>
            )}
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
