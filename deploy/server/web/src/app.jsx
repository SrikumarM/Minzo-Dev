// SPDX-License-Identifier: Apache-2.0
//
// The shell (docs/web-ui.md sections 1 and 19): session bootstrap, the sidebar, routes.
import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { api, configure } from './lib/api.js';
import { NAV_KEY, can, canOn, holdsAdmin, parse, scopeOf, sidebar, stateValue, stored, toggleGroup, toggleRail } from './lib/nav.js';
import { canonicalProject, landing, redirect } from './lib/router.js';
import { use as applyPrefs } from './lib/prefs.js';
import { read, write } from './lib/storage.js';
import { clearUploads } from './lib/uploads.js';
import { ApprovalsContext, SessionContext, navigate, usePoll, useRoute } from './hooks.js';
import { Diagnostics } from './ui/Diagnostics.jsx';
import { Empty } from './ui/Empty.jsx';
import { Glyph } from './ui/Glyph.jsx';
import { PageHeader } from './ui/PageHeader.jsx';
import { PageLine } from './ui/PageLine.jsx';
import { Popover } from './ui/Popover.jsx';
import { ProjectSwitch } from './ui/ProjectSwitch.jsx';
import { useSplash } from './ui/splash.js';
import { ThemeSwitch } from './ui/ThemeSwitch.jsx';
import { Tip } from './ui/Tip.jsx';
import { Toasts } from './ui/Toast.jsx';
import { UploadCard } from './ui/UploadCard.jsx';
import Login, { ChoosePassword, SetUpTwoStep } from './screens/Login.jsx';
import Signup from './screens/Signup.jsx';
import { MyAccount } from './screens/Account.jsx';
import NotFound from './screens/NotFound.jsx';
import Dashboard from './screens/Dashboard.jsx';
import ApprovalRequests, { ApprovalSettings } from './screens/ApprovalRequests.jsx';
import Overview from './screens/Overview.jsx';
import Pipelines from './screens/Pipelines.jsx';
import Pipeline from './screens/Pipeline.jsx';
import PipelineEdit from './screens/PipelineEdit.jsx';
import Templates from './screens/Templates.jsx';
import TemplateLibrary from './screens/TemplateLibrary.jsx';
import NewPipeline from './screens/NewPipeline.jsx';
import Run from './screens/Run.jsx';
import Environments from './screens/Environments.jsx';
import Environment from './screens/Environment.jsx';
import Agents from './screens/Agents.jsx';
import Pools from './screens/Pools.jsx';
import Tokens from './screens/Tokens.jsx';
import Tasks from './screens/Tasks.jsx';
import Downloads, { AgentVersions, QuickInstall } from './screens/Downloads.jsx';
import Connections from './screens/Connections.jsx';
import ConnectionKinds from './screens/ConnectionKinds.jsx';
import Shortcuts from './screens/Shortcuts.jsx';
import Library from './screens/Library.jsx';
import SecureFile from './screens/SecureFile.jsx';
import Notifications from './screens/Notifications.jsx';
import Retention, { RetentionDefault } from './screens/Retention.jsx';
import BackupJobs, { AuditBackupDestinations, AuditBackupJobs, BackupDestinations, BackupOverview } from './screens/Backups.jsx';
import SignIn, { SignInPolicy, SignInTwoStep } from './screens/SignIn.jsx';
import Users from './screens/Users.jsx';
import OrgPreferences from './screens/OrgPreferences.jsx';
import Roles from './screens/Roles.jsx';
import Projects, { NewProject } from './screens/Projects.jsx';
import Audit from './screens/Audit.jsx';
import Guide from './screens/Guide.jsx';
import { everyPage, seesApprovals } from './lib/dashboard.js';
import { decides } from './lib/requests.js';
import { useIdentity } from './lib/identity.js';

// BRAND sets the wordmark beside the mark, in the sidebar and on the sign-in page: bold at the
// size boards 03 and 17 draw it, with no extra width (design/dashboard boards 03, 17).
export const BRAND = 'flex items-center gap-2.5 px-2 text-base font-bold tracking-[-0.01em] text-ink';

// Route name to screen. Every screen receives these props:
//   project  the project name from the path, or undefined on a global route
//   id       the numeric id from the path (/runs/{id}, pipelines/{id}, environments/{id}, templates/{id}), or undefined
//   page     the Guide page from /guide/{page}, or undefined
//   query    URLSearchParams of the address
//   session  {me (GET /api/me, with effective), roles (GET /api/roles items), projects (names from
//            GET /api/projects), catalogue (GET /api/permissions items), can(perm, project),
//            scope(perm, project) ('own', 'all' or undefined), reload()}: can() judges perm like the server (lib/nav.js); leave project out on a global
//            screen, and pass the run's own project on /runs/{id}; reload() reads the session again,
//            so a new project reaches the sidebar and a changed role the menus
// useSession() returns the same session object.
const SCREENS = {
  overview: Overview,
  dashboard: Dashboard,
  pipelines: Pipelines,
  'pipelines-new': NewPipelineGate,
  pipeline: Pipeline,
  'pipeline-edit': PipelineEdit,
  run: Run,
  templates: Templates,
  template: TemplateLibrary,
  environments: Environments,
  environment: Environment,
  agents: Agents,
  pools: Pools,
  regtokens: Tokens,
  tasks: Tasks,
  binaries: Downloads,
  'binaries-versions': AgentVersions,
  'binaries-install': QuickInstall,
  connections: Connections,
  'connection-kinds': ConnectionKinds,
  shortcuts: Shortcuts,
  library: Library,
  'secure-file': SecureFile,
  notifications: Notifications,
  retention: Retention,
  'retention-default': RetentionDefault,
  backups: BackupOverview,
  'backup-destinations': BackupDestinations,
  'backup-jobs': BackupJobs,
  'audit-backups': AuditBackupJobs,
  'audit-backup-destinations': AuditBackupDestinations,
  users: Users,
  organization: OrgPreferences,
  'sign-in': SignIn,
  'sign-in-two-step': SignInTwoStep,
  'sign-in-policy': SignInPolicy,
  roles: Roles,
  projects: Projects,
  audit: Audit,
  'approval-requests': ApprovalRequests,
  'approval-settings': ApprovalSettings,
  guide: Guide,
  guidePage: Guide,
  notfound: NotFound,
};

// The query value a screen reads only when it opens, so a link with another one opens it again.
const OPENS = { audit: 'row', agents: 'pool' };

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
      if (me.mustChangePassword || me.mfaEnrolmentRequired) return setSession({ me, roles: [], projects: [], catalogue: [] });
      const [roles, projects, catalogue, saved] = await Promise.all([api('/api/roles'), everyPage('/api/projects'), api('/api/permissions'), api('/api/me/preferences').catch(() => null)]);
      // A server without the route, or a failed read, leaves the defaults rather than blocking the page.
      const prefs = applyPrefs(saved);
      setSession({ me, roles: roles.items, projects: projects.items.map((p) => p.name), catalogue: catalogue.items, prefs, themeLocked: Boolean(saved?.locked?.theme) });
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
      mfaDue: () => setSession((s) => s && { ...s, me: { ...s.me, mfaEnrolmentRequired: true } }),
    });
    document.addEventListener('click', follow);
    load();
    return () => document.removeEventListener('click', follow);
  }, []);

  // uploads end with the session that started them
  useEffect(() => {
    if (session === null) clearUploads();
  }, [session]);

  const signedIn = session && !session.me.mustChangePassword && !session.me.mfaEnrolmentRequired;
  // Where a fresh session or a moved path goes: sign-in lands on next or the last project, and
  // /approvals opens the Dashboard (R81).
  let away = null;
  if (signedIn && (route.name === 'login' || route.name === 'signup' || (route.name === 'home' && session.projects.length > 0))) {
    away = landing(route.query.get('next'), session.projects, remembered(), session.prefs);
  } else if (signedIn) {
    away = redirect(route.path, session.projects, remembered());
    // A relocated address keeps its query and hash (e.g. /admin/audit?row=5 → /organization/audit?row=5);
    // the /approvals redirect builds its own ?tab=reviews, so leave a result that already has a query.
    if (away && !away.includes('?') && away !== '/') away += location.search + location.hash;
    // A project typed in another case becomes its stored spelling before any screen reads it (R4).
    const spelled = canonicalProject(route.path, session.projects);
    if (!away && spelled !== route.path) away = spelled + location.search + location.hash;
  }
  useEffect(() => {
    if (away) navigate(away, { replace: true });
  }, [away]);
  // The first-run setup screen is the one page that needs no session, and must show before /api/me
  // has even answered: on a fresh install it answers 401 (ADR 0062).
  const signup = !session && route.name === 'signup';
  const loading = !bootError && !signup && session === undefined;
  useSplash(loading, !!away);
  // enter opens the app after a sign-in step: the splash shows until the projects are loaded.
  const enter = () => {
    setSession(undefined);
    return load();
  };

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
  if (signup) return <Signup onCreated={load} />;
  if (loading || away) return null;
  if (session === null) {
    return <Login onSignedIn={(user) => (user.mustChangePassword ? setSession({ me: user, roles: [], projects: [], catalogue: [] }) : enter())} />;
  }
  if (session.me.mustChangePassword) return <ChoosePassword me={session.me} onDone={enter} />;
  if (session.me.mfaEnrolmentRequired) return <SetUpTwoStep onDone={enter} />;

  const value = {
    ...session,
    reload: load,
    can: (perm, project) => can(session.catalogue, session.me.effective, perm, project),
    scope: (perm, project) => scopeOf(session.catalogue, session.me.effective, perm, project),
    holdsAdmin: () => holdsAdmin(session.catalogue, session.me.effective),
    canOn: (perm, project, owner) => canOn(scopeOf(session.catalogue, session.me.effective, perm, project), owner, session.me.username),
  };
  const Screen = route.name === 'home' ? NoProjects : SCREENS[route.name];
  return (
    <SessionContext.Provider value={value}>
      <Toasts corner={<UploadCard />}>
        <Shell route={route} session={value} onSignedOut={() => setSession(null)}>
          <Screen key={route.query.get(OPENS[route.name])} project={route.params.project} id={route.params.id} page={route.params.page} query={route.query} session={value} />
        </Shell>
      </Toasts>
    </SessionContext.Provider>
  );
}

// The sidebar turns into a rail only where it is a sidebar: at 901 pixels and wider (R19). The
// subscribe and snapshot are module-scope constants, not fresh closures each render, so
// useSyncExternalStore does not resubscribe matchMedia on every render (M6).
const WIDE = '(min-width: 901px)';
const wideSubscribe = (changed) => {
  const m = matchMedia(WIDE);
  m.addEventListener('change', changed);
  return () => m.removeEventListener('change', changed);
};
const wideSnapshot = () => matchMedia(WIDE).matches;
const useWide = () => useSyncExternalStore(wideSubscribe, wideSnapshot);

// A nav link is a 36px row; in the rail it is a 40px icon button (M14e). The page being shown
// carries the live tint, not a filled slab (design/dashboard boards 03 and 04), and the branding's
// accent as a 3px bar on its left edge.
const ROW =
  'group relative flex min-h-8 items-center gap-2.5 rounded-ctl border border-transparent font-medium text-ink-2 no-underline hover:bg-tint hover:text-ink aria-[current=page]:bg-live-tint aria-[current=page]:font-semibold aria-[current=page]:text-live aria-[current=page]:before:absolute aria-[current=page]:before:inset-y-1.5 aria-[current=page]:before:left-0 aria-[current=page]:before:w-[3px] aria-[current=page]:before:rounded-full aria-[current=page]:before:bg-accent max-sm:min-h-11';
const ROW_OPEN = `${ROW} justify-between px-2.5 py-1`;
const ROW_RAIL = `${ROW} mx-auto size-10 justify-center p-0`;

// Mark is the product mark beside the wordmark: the uploaded logo when the organization set one
// (rebrand R3), else the house-drawn Minzo mark.
function Mark({ logoUrl }) {
  if (logoUrl) return <img src={logoUrl} alt="" className="size-[22px] rounded-[5px] object-cover" />;
  return <Glyph name="mark" />;
}

// the initials of a name: the first letters of its first and last word, or the first two of a single word
const initials = (name) => {
  const words = name.trim().split(/\s+/);
  return (words.length > 1 ? [...words[0]][0] + [...words.at(-1)][0] : [...words[0]].slice(0, 2).join('')).toUpperCase();
};

// counts is what waits for the user, by the label of the item that opens it.
function NavLink({ item, rail, route, counts }) {
  const current = item.routes.includes(route.name) ? 'page' : undefined;
  const count = counts[item.label];
  const badge = count > 0;
  const noun = item.label === 'Dashboard' ? 'approval' : 'approval request';
  const waiting = badge ? `, ${count} ${count === 1 ? noun : `${noun}s`} waiting for your review` : '';
  if (rail) {
    return (
      <li>
        <Tip label={item.label}>
          <a href={item.href} aria-current={current} aria-label={item.label + waiting} className={ROW_RAIL}>
            <Glyph name={item.icon} size={18} />
            {badge && (
              <span aria-hidden="true" className="absolute -top-1 -right-1 rounded-chip bg-wait px-1 py-0.5 text-[10px] leading-none font-bold text-on-ink tabular-nums">
                {count}
              </span>
            )}
          </a>
        </Tip>
      </li>
    );
  }
  return (
    <li>
      <a href={item.href} aria-current={current} className={ROW_OPEN}>
        <span className="flex min-w-0 items-center gap-2.5">
          <Glyph name={item.icon} size={18} />
          <span className="min-w-0 truncate">{item.label}</span>
        </span>
        {badge && (
          <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-wait-tint px-1.5 text-xs leading-none font-semibold text-wait tabular-nums">
            <span aria-hidden="true">{count}</span>
            <span className="sr-only">{waiting}</span>
          </span>
        )}
      </a>
    </li>
  );
}

// In the rail a category is a hairline above its icons; its toggle has nothing to fold.
function NavGroup({ group, rail, first, open, onToggle, route, counts }) {
  const items = (
    <ul id={`nav-${group.id}`} hidden={!rail && !open} aria-label={group.label ?? undefined} className={`flex flex-col ${rail ? 'gap-1' : 'gap-0.5'}`}>
      {group.items.map((item) => (
        <NavLink key={item.label} item={item} rail={rail} route={route} counts={counts} />
      ))}
    </ul>
  );
  if (rail) {
    return (
      <>
        {!first && <div className="mx-2 my-1.5 border-t border-rule" />}
        {items}
      </>
    );
  }
  return (
    <div className="flex flex-col gap-0.5">
      {group.label && (
        <h2>
          <button
            type="button"
            aria-expanded={open}
            aria-controls={`nav-${group.id}`}
            onClick={() => onToggle(group.id)}
            className="w-full min-h-0 justify-between border-transparent px-2.5 pb-1.5 text-[11px] leading-5 font-semibold tracking-[0.06em] text-ink-3 uppercase hover:border-transparent hover:bg-transparent hover:text-ink max-sm:min-h-11"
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
  const { appName, logoUrl } = useIdentity();
  const [picked, setPicked] = useState(remembered);
  const [navOpen, setNavOpen] = useState(false);
  // A user who never moved the sidebar gets the starting state they chose in Preferences.
  const [navState, setNavState] = useState(() => {
    const kept = read(NAV_KEY);
    return kept ? parse(kept) : { ...parse(null), rail: session.prefs.sidebarCollapsed };
  });
  const [signOutError, setSignOutError] = useState(null);
  const [myAccount, setMyAccount] = useState(false);
  const [edges, setEdges] = useState({ top: false, bottom: false });
  const mainRef = useRef(null);
  const [maintenance, setMaintenance] = useState(false);
  useEffect(() => {
    const on = (e) => setMaintenance(e.detail);
    window.addEventListener('minzo:maintenance', on);
    return () => window.removeEventListener('minzo:maintenance', on);
  }, []);
  const menuRef = useRef(null);
  const scroller = useRef(null);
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

  // The rail's scroller has no scrollbar, so a fade at each end that has more to scroll to says it
  // scrolls (M14e A1). Measured after every render and when the box is resized.
  const measure = () => {
    const el = scroller.current;
    if (!el) return; // a resize observed just as the shell unmounts
    const next = { top: el.scrollTop > 1, bottom: el.scrollTop + el.clientHeight < el.scrollHeight - 1 };
    setEdges((e) => (e.top === next.top && e.bottom === next.bottom ? e : next));
  };
  useEffect(measure);
  useEffect(() => {
    const watch = new ResizeObserver(measure);
    watch.observe(scroller.current);
    return () => watch.disconnect();
  }, []);

  // R85: the Dashboard item counts the approvals the user can decide, in every project, for a user
  // who may view approvals anywhere. This is the one shared approvals poll (P5): the Dashboard and
  // the Overview read it through ApprovalsContext rather than each polling the same route.
  const canReview = seesApprovals(me.effective);
  const approvals = usePoll((signal) => (canReview ? everyPage('/api/approvals?decidable=true', signal).then((d) => d.items) : null), canReview ? 15000 : null, [canReview]);
  const toDecide = approvals.data?.length ?? 0;
  // The Approval requests item counts the same way the changes the user can decide (ADR 0071).
  const canDecide = decides(me.effective);
  const requests = usePoll((signal) => (canDecide ? everyPage('/api/approval-requests?status=pending', signal).then((d) => d.items.filter((r) => r.canApprove).length) : null), canDecide ? 15000 : null, [canDecide]);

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

  const nav = sidebar(catalogue, me.effective, project);
  const name = me.displayName || me.username;
  const fade = rail && (edges.top || edges.bottom);

  return (
    <ApprovalsContext.Provider value={approvals}>
    <PageLine path={route.path} />
    <div className={`min-h-[calc(100dvh/var(--zoom))] shell:grid ${rail ? 'shell:grid-cols-[56px_minmax(0,1fr)]' : 'shell:grid-cols-[248px_minmax(0,1fr)]'}`}>
      {/* the phone's top bar: board 04's height, rule and canvas background, at the page's own gutter */}
      <header className="sticky top-0 z-30 flex h-[52px] items-center gap-3 border-b border-rule bg-paper px-4 shell:hidden">
        <button ref={menuRef} type="button" className="icon" aria-label="Menu" aria-expanded={navOpen} aria-controls="nav" onClick={() => setNavOpen(true)}>
          <Glyph name="menu" />
        </button>
        {/* not a link: Tab from Menu goes straight into the opened sidebar, which has the home link */}
        <span className={BRAND}>
          <Mark logoUrl={logoUrl} />
          {appName}
        </span>
        <RightControls className="ml-auto" inert={navOpen || undefined} guide={session.can('guide.view')} name={name} themeLocked={session.themeLocked} onAccount={() => setMyAccount(true)} onSignOut={signOut} signOutError={signOutError} />
      </header>
      {navOpen && <div className="fixed inset-0 z-40 bg-scrim shell:hidden" onClick={closeNav} />}
      <nav
        id="nav"
        className={`flex-col overflow-hidden bg-fog shell:sticky shell:top-0 shell:z-30 shell:flex shell:h-[calc(100dvh/var(--zoom))] shell:border-r shell:border-rule ${rail ? 'gap-2 py-3 pr-[7px] pl-2' : 'gap-3 px-3.5 py-4'} ${navOpen ? 'fixed inset-y-0 left-0 z-50 flex w-[min(300px,calc(86vw/var(--zoom)))] shadow-float' : 'hidden'}`}
        aria-label="Main"
        onClick={(e) => {
          // A link to the page already open changes no route, so the route effect would not close the drawer.
          if (navOpen && e.target.closest('a[href]')) closeNav();
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && navOpen) closeNav();
        }}
      >
        <div className={`flex shrink-0 items-center ${rail ? 'justify-center' : 'min-h-[30px] justify-between gap-2'}`}>
          {rail ? (
            <Tip label={appName}>
              <a className="grid size-10 place-items-center rounded-ctl text-ink no-underline" href="/" aria-label={appName}>
                <Mark logoUrl={logoUrl} />
              </a>
            </Tip>
          ) : (
            <a className={`${BRAND} no-underline`} href="/">
              <Mark logoUrl={logoUrl} />
              {appName}
            </a>
          )}
          {navOpen && (
            <button type="button" className="icon" aria-label="Close menu" onClick={closeNav}>
              <Glyph name="close" />
            </button>
          )}
        </div>
        {/* One round button on the sidebar's right line folds it and opens it again. Fixed, because the
            sidebar clips what it holds; the sidebar is above the top bar so the outer half shows. */}
        {wide && (
          <Tip label={rail ? 'Expand sidebar' : 'Collapse sidebar'}>
            <button
              type="button"
              className={`icon fixed top-[18px] size-7 min-h-7 -translate-x-1/2 rounded-full border-edge bg-panel shadow-card hover:bg-tint ${rail ? 'left-14' : 'left-[248px]'}`}
              aria-label={rail ? 'Expand sidebar' : 'Collapse sidebar'}
              onClick={() => change(toggleRail(navState))}
            >
              <Glyph name={rail ? 'panel-right' : 'panel-left'} />
            </button>
          </Tip>
        )}
        <div
          ref={scroller}
          onScroll={measure}
          data-rail={rail || undefined}
          data-top={(fade && edges.top) || undefined}
          data-bottom={(fade && edges.bottom) || undefined}
          className={`nav-scroll flex min-h-0 flex-1 flex-col overflow-y-auto ${rail ? '' : 'gap-4'} ${fade ? 'fade-y' : ''}`}
        >
          {nav.groups.map((g, i) => (
            <NavGroup key={g.id} group={g} rail={rail} first={i === 0} open={!navState.closed.includes(g.id)} onToggle={(id) => change(toggleGroup(navState, id))} route={route} counts={{ Dashboard: toDecide, 'Approval requests': requests.data ?? 0 }} />
          ))}
        </div>
      </nav>
      <div className="flex min-w-0 flex-col">
        {/* the desktop top bar: the project switcher at the left, the Guide, the theme switch and the
            account menu at the right (rebrand); the phone carries the controls in its own top bar and the switcher in main */}
        <header className="sticky top-0 z-20 hidden h-[52px] shrink-0 items-center justify-between gap-3 border-b border-rule bg-paper px-4 shell:flex sm:px-[clamp(16px,3.2vw,44px)]">
          {route.params.project || route.name === 'overview' ? <div className="flex min-w-0"><ProjectSwitch project={route.params.project ?? null} /></div> : <span />}
          <RightControls guide={session.can('guide.view')} name={name} themeLocked={session.themeLocked} onAccount={() => setMyAccount(true)} onSignOut={signOut} signOutError={signOutError} />
        </header>
        <main ref={mainRef} tabIndex={-1} inert={navOpen || undefined} className="w-full min-w-0 px-4 pt-5 pb-16 sm:px-[clamp(16px,3.2vw,44px)]">
        {maintenance && (
          <p role="status" className="mb-4 rounded-ctl bg-warn-tint px-3.5 py-[11px] font-semibold text-warn">
            The database is being restored from a backup. Minzo Dev restarts when it is done; reload the page in a few minutes.
          </p>
        )}
        {(route.params.project || route.name === 'overview') && (
          <div className="shell:hidden">
            <ProjectSwitch project={route.params.project ?? null} />
          </div>
        )}
        {children}
      </main>
      </div>
      {myAccount && <MyAccount session={session} onClose={() => setMyAccount(false)} />}
    </div>
    </ApprovalsContext.Provider>
  );
}

// RightControls is the top-right of every top bar (rebrand): the Guide, as a book icon that opens the
// guide in a new tab, the theme switch (not where the organization locks the theme), and the account
// menu, a round button of the user's initials that opens My account or signs out. The Guide is always
// first and the account menu always last: a new icon goes between them. It keeps its own open state
// and anchor, so a bar can render its own instance. guide is false for a caller without guide.view,
// whom /api/guide refuses: the icon is left out.
const ROUND ='grid size-9 min-h-9 place-items-center rounded-full border-transparent p-0 hover:border-transparent';
const ROUND_ICON = `${ROUND} bg-tint text-ink hover:bg-fog`;
function RightControls({ guide = true, name, themeLocked, onAccount, onSignOut, signOutError, className = '', inert }) {
  const [open, setOpen] = useState(false);
  const ref = useRef(null);
  return (
    <div inert={inert} className={`flex items-center gap-3 ${className}`}>
      {guide && (
        <Tip label="Guide">
          <a
            href="/guide"
            target="_blank"
            rel="noopener"
            aria-label="Guide"
            className={`${ROUND_ICON} no-underline`}
          >
            <Glyph name="guide" />
          </a>
        </Tip>
      )}
      {!themeLocked && <ThemeSwitch className={ROUND_ICON} />}
      <button
        ref={ref}
        type="button"
        aria-label={`Account menu, ${name}`}
        aria-haspopup="true"
        aria-expanded={open}
        className={`${ROUND} bg-live-tint text-xs font-bold text-live hover:brightness-95`}
        onClick={() => setOpen(!open)}
      >
        {initials(name)}
      </button>
      <Popover open={open} anchor={ref} onClose={() => setOpen(false)} align="end" aria-label="Account" className="w-56 p-3">
        <p className="truncate font-semibold">{name}</p>
        <button
          type="button"
          className="mt-2 w-full justify-start"
          onClick={() => {
            setOpen(false);
            onAccount();
          }}
        >
          <Glyph name="account" />
          My account
        </button>
        <button type="button" className="mt-1 w-full" onClick={onSignOut}>
          <Glyph name="signout" />
          Sign out
        </button>
        <Diagnostics error={signOutError} />
      </Popover>
    </div>
  );
}

// The wizard needs pipelines.create in its project; without it the page says so (M14e).
function NewPipelineGate(props) {
  if (props.session.can('pipelines.create', props.project)) return <NewPipeline {...props} />;
  return (
    <>
      <PageHeader title="New pipeline" />
      <Empty>You do not have permission to create pipelines in {props.project}. Ask an administrator for a role that allows it.</Empty>
    </>
  );
}

// The landing page of a user with no project. Creating the first one reads the session again, and the
// shell then sends the home route to that project's Dashboard.
function NoProjects({ session }) {
  const [creating, setCreating] = useState(false);
  const mayCreate = session.can('projects.create');
  return (
    <>
      <PageHeader title="No projects yet" />
      <Empty
        action={
          mayCreate && (
            <button type="button" className="primary" onClick={() => setCreating(true)}>
              New project
            </button>
          )
        }
      >
        {mayCreate ? 'Create a project to start adding pipelines.' : 'Ask an administrator to give your account a role in a project.'}
      </Empty>
      {creating && <NewProject onClose={(name) => (name ? session.reload() : setCreating(false))} />}
    </>
  );
}
