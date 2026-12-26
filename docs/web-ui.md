# Web UI

> Status: implemented in milestone M14 (ADR 0021) and redesigned in M14b, which added the Tokens, Roles, Projects and Guide screens (and a Robots screen, folded back into Tokens in M1, ADR 0056), the pipeline and environment tabs and approvals on the run page (ADR 0022). M14d changed the shell and the overlays after review feedback: names that ignore case, Pools and Agents as two tabs, token renewal, one overlay layer with a centred dialog, a Projects category and an icon rail in the sidebar, pipeline folders that can be created on their own, and no Tasks screen (ADR 0025). M14e rebuilt the Pipelines screens and the run page after a reference flow, added stage reruns, retention leases, the detailed job log, the New pipeline page, and a project switcher in place of the sidebar's Projects category (ADR 0026). The API additions still deferred are listed in [section 16](#16-api-additions-this-ui-needs) with their tech-debt ids, and each screen says what it does without them.

The web UI is the React SPA that `minzo-server` serves. This document lists every screen: what it is for, what it shows, which actions it offers, the permission each action needs, and the REST call behind it. It starts with the **Dashboard**, the home screen that shows in one view what is failing, what waits for the user's review and what is deployed where; the all-projects Overview also shows whether the agents can take work. [Section 19](#19-visual-design) is the visual design.

Related: [api/rest.md](api/rest.md), [rbac.md](rbac.md), [environments-and-approvals.md](environments-and-approvals.md), [deployment-strategies.md](deployment-strategies.md), [artifacts-and-redeploy.md](artifacts-and-redeploy.md), [agents.md](agents.md), [git-hosts.md](git-hosts.md), [flowcharts-detailed.md](flowcharts-detailed.md#14a-web-ui-route-map) (route map, screens and API calls, wizard).

A call or field that is still deferred carries its tech-debt id, for example (TD-84). [Section 16](#16-api-additions-this-ui-needs) lists every addition, shipped and deferred.

## Contents

1. [Layout and navigation](#1-layout-and-navigation)
2. [Rules for every screen](#2-rules-for-every-screen)
3. [Dashboard](#3-dashboard)
4. [Login and My account](#4-login-and-my-account)
5. [Pipelines](#5-pipelines)
6. [Run](#6-run)
7. [Approvals on the run page](#7-approvals-on-the-run-page)
8. [Environments](#8-environments)
9. [Pools and agents](#9-pools-and-agents)
10. [Tokens](#10-tokens)
11. [Connections](#11-connections)
12. [Library](#12-library)
13. [Tasks](#13-tasks)
14. [Users, roles and projects](#14-users-roles-and-projects)
15. [Audit log](#15-audit-log)
16. [API additions this UI needs](#16-api-additions-this-ui-needs)
17. [Not in v1](#17-not-in-v1)
18. [Open items](#18-open-items)
19. [Visual design](#19-visual-design)
20. [Guide](#20-guide)
21. [The New pipeline wizard](#21-the-new-pipeline-wizard)
22. [Notifications](#22-notifications)
23. [Retention](#23-retention)
24. [Database backups](#24-database-backups)
25. [Sign-in and two-step sign-in](#25-sign-in-and-two-step-sign-in)

## 1. Layout and navigation

A labelled left sidebar holds the product mark and name and the screens in labelled categories (every item led by its 16px lucide icon, the same icon the rail shows, named once in the nav model `lib/nav.js`; the icons are decorative and the label is the accessible name). Guide and the account are not in the sidebar (rebrand): a top bar across the top of the page carries, at its right, the **Guide** as a book icon that opens the guide in a new tab (for a holder of `guide.view`), a moon or sun that switches the page to dark or light, and a round button of the user's initials that opens the account menu (**My account**, **Sign out**). The Guide is always first and the account button always last; a new icon goes between them. The switch (`ui/ThemeSwitch.jsx`) saves the user's own **Theme** preference at once, the same one as on the Preferences tab, where **Follow the system** stays available; it is hidden where the organization locks the theme. The project is chosen in a switcher at the left of the same bar, not in the sidebar (see **Project switcher** below). The bar is 52px tall and stays in view while the screen scrolls. At 900px and below the sidebar folds away: the top bar shows a **Menu** button, the product mark and name, the Guide, the theme switch and the account button, and the project switcher stands above the page title. **Menu** opens the sidebar as a drawer over the page; Escape, the close button, a click outside it or any navigation closes it, and the rest of the page cannot be reached while it is open. At 901px and wider the whole sidebar can fold to an icon rail.

| Group | Screen | Route | Scope |
|---|---|---|---|
| | Dashboard | `/p/{project}` | Project; its review panel covers every project the user can read |
| | Dashboard, all projects | `/overview` | Every project the user can read ([section 3](#all-projects)) |
| Delivery | Pipelines | `/p/{project}/pipelines` | Project |
| Delivery | Environments | `/p/{project}/environments` | Project |
| Agents | Templates | `/templates`, `/templates/{id}` | Global ([section 12a](#12a-templates)) |
| Agents | Tasks | `/agents/tasks` | Global; shown with `tasks.view` ([section 13](#13-tasks)) |
| Agents | Pools and agents | `/agents`, or `/pools` | Global |
| Agents | Tokens | `/agents/tokens` | Global |
| Agents | Agent binaries | `/agents/binaries`, `/agents/binaries/install`, `/agents/binaries/versions` | Global; shown with `binaries.view` ([section 10](#agent-binaries)). The old `/agents/downloads` paths redirect here |
| Project settings | Connections | `/p/{project}/connections` | Project |
| Project settings | Library | `/p/{project}/library` | Project |
| Project settings | Notifications | `/p/{project}/notifications` | Project |
| Project settings | Retention | `/p/{project}/retention` | Project |
| User management | Users | `/user-management/users` | Global |
| User management | Roles | `/user-management/roles` | Global |
| Approvals | Approval requests | `/approval-requests` (tabs Waiting, Closed) | Global; shown with `requests.view` in a global role. The sidebar counts the requests that wait for a decision of the user. Everybody signed in can open the address for their own requests ([Approval requests](#approval-requests)) |
| Approvals | Approval settings | `/approval-requests/settings` | Global; shown with `requests.manage` in a global role ([Approval settings](#approval-settings)) |
| Organization | Organization preferences | `/organization` (tabs Branding, Appearance defaults, Email, MCP, Single sign-on, MFA, Security, Housekeeping) | Global; shown with `branding.view`, `org.view`, `auth.view`, `mfa.view`, `security.view` or `retentiondefaults.view`. The Branding tab holds the selectable brandings, and each branding carries its own application name and logo. Single sign-on and the sign-in policy, once their own Sign-in item, are folded in here as tabs ([section 25](#25-sign-in-and-two-step-sign-in)); the Housekeeping tab is the data retention defaults, once their own item, shown with `retentiondefaults.view`. The fallback routes `/organization/sign-in`, `/organization/sign-in/two-step`, `/organization/sign-in/policy` and `/organization/retention` still open each on its own |
| Organization | Projects | `/organization/projects` | Global |
| Organization | Audit log | `/organization/audit` | Global |
| Backups | Database backups | `/backups/database` (tabs Overview, Jobs, Destinations) | Global; shown with `backups.view` |
| Backups | Audit log backups | `/backups/audit-log` (tabs Jobs, Destinations) | Global; shown with `backups.view` |
| (top bar) | Guide | `/guide` | Any role |

Two more global pages open in a new tab and are in no menu: `/connections/kinds` ([section 11](#connection-kinds-reference)) and `/shortcuts`, the editor's keys ([section 5](#code-editor)).

My account is no longer a nav item (rebrand): the account menu at the top-right (a round button of the user's initials) opens the **My account** popup, so every signed-in user reaches it whatever their role, beside **Sign out**.

- **Which items show.** An item shows when the user holds that screen's view permission somewhere it applies: the catalogue entry whose screen is the item and whose id ends in `.view` ([rbac.md](rbac.md#permission-matrix)). Agent binaries (`binaries.view`) and the data retention defaults (`retentiondefaults.view`) each carry a view permission of their own (rebrand part B); the retention defaults are the Housekeeping tab of Organization preferences, which owns that catalogue screen through `also` as it owns Sign-in. Approval settings has no view permission: it shows with `requests.manage`. Project items also need a current project. A group with no visible item is hidden. My account is the account menu in the top bar, not a nav item, so it is always reachable. Hiding an item is a convenience: the server checks every call ([Permissions in the UI](#permissions-in-the-ui)).
- **Project switcher.** There is no Projects category (it left the sidebar in M14e); the Projects screen, the list of projects with **New project**, is an item of the Organization menu for a user who holds `projects.view`, so it stays reachable when no project exists. On every project screen, on the run page and on the all-projects Dashboard, a button names the current project, with a glyph and a chevron; its accessible name is "Project: `<name>`" ("Project: all projects" on the all-projects Dashboard). It is at the left of the top bar, and above the page title at 900px and below; the run page keeps it above its title at every width. It opens a panel on the overlay layer ([section 19](#overlay-layer-dialog-rail-and-tabs)) that lists `GET /api/projects` in name order ignoring case: every project for a user with a global role, otherwise the projects where the user holds a role. The current one is ticked. At most 20 show, then "N more, type to filter"; with more than 8 projects a filter box comes first (Enter opens the first match, the arrow keys move between the box and the links, Escape returns to the button). When the user can read more than one project, or may view projects (`projects.view`), the panel ends below a rule with **All projects**, which opens the all-projects Dashboard (`/overview`) and keeps the sidebar as it is; there the row is ticked and the button reads "All projects". A user with one project and no `projects.view` sees the name as plain text. Choosing a project keeps the screen: `/p/A/pipelines` becomes `/p/B/pipelines`. An object of the first project does not exist in the second, so a pipeline or environment page opens that screen's list, and the run page (`/runs/{id}`) and the all-projects Dashboard open the project's Dashboard. Global screens (Templates, Tasks, Agents, Tokens, Users, Roles, Audit log, Guide) show no switcher.
- **Current project.** The project in the address, else the remembered one while it is still listed, else the first listed. A project typed in another case in the address is replaced by its stored spelling before any screen reads it, and a remembered project in another case still lands.
- **Categories.** Each labelled category heading is a button with `aria-expanded` and a chevron that opens and closes its list. Dashboard has no heading and always shows.
- **Icon rail.** At 901px and wider a round button on the sidebar's right line (**Collapse sidebar**, **Expand sidebar**) folds the whole sidebar to a 56px rail and expands it again; it stays on that line in both states. The rail shows, from the top, the mark, which is the home link; its Dashboard icon sits directly below. Then the screens as 40px icon buttons 4px apart and a hairline in place of each category heading. Guide and the account menu are not in the rail; they are in the top bar (see **Layout** above). Each icon keeps its accessible name and carries it as a tooltip: a CSS tooltip to the right of the icon (drawn from `data-tip` by `ui/Tip.jsx`, so no scroller clips it) and the native `title` for touch and screen readers. The list of screens has no scrollbar in the rail, so a 14px fade at an end that has more to scroll to says that it scrolls; the list scrolls with the wheel and with keyboard focus. The whole rail, with every screen of a global Admin, fits a 930px-high window without scrolling. Every category list shows, whatever its open state. The rail applies only where the sidebar is a sidebar: the phone drawer ignores it, and widening the window shows the remembered rail again.
- **Sidebar state.** Which categories are closed and whether the rail is on are kept in the browser as `ci.nav`, and the last project as `ci.lastProject`; a stored `ci.nav` that names the old `projects` category is read and that part ignored. Until the user first moves the sidebar, the rail follows the **sidebar collapsed** preference. The other values the SPA keeps in local storage are `ci.prefs` (a copy of the user's preferences), `ci.identity` (a copy of the branding, so the first paint is right), `ci.pager.<list>` (the rows per page chosen on a list), `mz.editorZoom` (the code editor's text size) and `ci.templates.<id>` (the folders a user closed in each template library's file tree, [section 12a](#12a-templates)); the New pipeline wizard keeps the YAML a user edited in session storage ([section 21](#21-the-new-pipeline-wizard)). When storage is unavailable or holds something unreadable, the page still renders with every category open and the rail off, and the state lasts until the page closes.
- **After login** the user goes back to the page that sent them to Login, when it is a path the SPA knows that starts with a single `/` (not `//` or `/\`), so a crafted link cannot send a fresh session to another site. Otherwise the user lands on the screen their **Landing page** preference names (Dashboard, Pipelines, or the all-projects Dashboard), in their **Default project** while `GET /api/projects` still lists it, else in the remembered project, else in the first listed one. A user with no project lands on "No projects yet" (`/`). A user who holds `projects.create` reads "Create a project to start adding pipelines." and a primary **New project** button that opens the dialog of the Projects screen; creating the project reads the session again and opens that project's Dashboard. Any other user reads "Ask an administrator to give your account a role in a project." The global screens (Templates, Tasks, Agents, Tokens, Users, Roles, Projects, Audit log, Guide) and Sign out work with no project.
- **Dashboard count.** The Dashboard item carries the number of pending approvals the user can decide, across every project they can read, from every page of `GET /api/approvals?decidable=true` every 15 s. It shows only when it is above 0, for a user who holds `approvals.view` somewhere; its accessible name ends ", n approvals waiting for your review" ("approval" when n is 1). The Approval requests item counts the changes the user can approve in the same way, from `GET /api/approval-requests?status=pending`, for a user whose global role holds `requests.approve`; its accessible name ends ", n approval requests waiting for your review".
- **Old links.** The global admin screens left the single `/admin/*` namespace for the menu they sit in (rebrand R1): Tokens under `/agents`, Users and Roles under `/user-management`, everything installation-wide under `/organization`. Every `/admin/*` address redirects to its current one. `/organization/approval-requests` opens `/approval-requests`, since the screen has a menu of its own. `/admin/users/sso` and `/admin/users/mfa`, the Users tabs of ADR 0052, open `/organization/sign-in` and `/organization/sign-in/two-step`. `/approvals`, the M14 inbox, opens the Dashboard of the remembered or first project on its Waiting for your review tab (`?tab=reviews`). `/tasks`, the address of the first Tasks screen, opens the [Tasks](#13-tasks) screen at `/agents/tasks` (until it came back, it opened the Guide). `/p/{project}/templates` and `/p/{project}/templates/{id}`, from before template libraries became global, open `/templates` and `/templates/{id}`.
- A run has a global route, `/runs/{id}`, so links from the Dashboard, the audit log and git host statuses work without a project.
- Completed actions show a toast at the bottom of the window for 5 s. A failed action never shows a toast: its error stays beside the action.

## 2. Rules for every screen

Every screen is built from the same parts: a page header with the title and the screen's primary action; a toolbar with search and filters above each list; tables with right-aligned numeric columns, a few row actions as buttons and the rest in an overflow menu ("More actions for `<object>`"); status chips; create and edit forms in a centred dialog (full screen below 640px); confirmations that name the object; toasts for completed actions; and empty states that say what to do next. A choice of an existing object (pool, environment, project, role, user, connection, pipeline or folder) is a searchable select fed by the API, never a free-text field. The pickers read every page of their list and filter in the browser (TD-96). Every menu, select, multi-select and popover closes on a click outside it, when focus leaves it, on Escape and when the user navigates; a click on its button toggles it, and Escape inside a list in a dialog closes the list and leaves the dialog open. A list is as wide as its field or button and stays inside the window, opening above the field when there is more room there.

### Width

A screen fills the window beside the sidebar; the content area has no maximum width (ADR 0046). Tables, code, the Guide article, the wizard steps and panels use the whole width. Prose keeps a readable line: paragraphs and list items stop at 72 characters, and a page description at 64. A single-purpose form (sign in, change password) keeps the width of its fields. Preferences sets its sections in two columns from 1080px.

### Loading

Five things say that something is under way. Each has one meaning:

| What shows | Where | Meaning |
|---|---|---|
| **Chasing dots** (`ui/Icon.jsx`, `.lamp-spin`) | Every status lamp: runs, stages, jobs, steps, environments, agents | The thing itself is running ([Live durations](#status-labels)) |
| **Growing dots** (`ui/Dots.jsx`) | In a pressed button, and beside a waiting text such as "Loading branches" | This call runs; its words stay. Where several buttons share one action, only the pressed one shows them |
| **Line with a dot** (`ui/PageLine.jsx`) | The top edge of the window | The page just opened has no data yet |
| **Name and growing dots** (`#splash`) | The whole window | The app itself is opening |
| **Upload card** (`ui/UploadCard.jsx`) | The bottom right corner, on every page | Agent files or a task bundle are being uploaded |

- **The line** starts on every change of path that still has a first read open after 150 ms, so a fast page does not flash it. It slows before the end and runs to it when every first read has answered, or after 30 s. `usePoll` counts a query up to its first answer (`lib/pending.js`), so refreshes never start it. Its length is an estimate: the server does not say how much is left.
- **The opening page** shows from the first byte until the session and its projects are read, and again after a right password or code. The server writes the active branding's application name into `index.html` (`web/embed.go`), one element a letter, so it shows before the script has loaded. The letters come in over 0.8 s in ten steps however long the name is; above 18 characters it is drawn smaller; a script that joins its letters, such as Arabic, comes in word by word. Nothing waits for the animation. Until the script runs the page follows the system's theme and the standard colours; the user's theme and the branding's colours come with the script. When the server cannot read the branding, only the dots show.
- **The upload card** (`lib/uploads.js`) has one row a file with its status (Waiting, the percent sent, Checking once every byte is sent, then Uploaded or Imported, Refused, or Failed when the server was not reached). Files go one after another, and files added meanwhile join the same card. With every file in, it closes itself after 8 s. A failure keeps it open with the reason until **Close**, and the other files still go. The browser asks before a reload or a closed tab that would break an upload off, and signing out ends it.
- **Delete popups** that first read what will be removed (pipeline, pool, project, run) open at once with "Checking what will be removed" and the delete button off.
- Under reduced motion the growing dots, the line and the name stand still; the chasing dots go on.

A panel or page that has no data yet shows a skeleton, not the word "Loading": grey blocks in the shape of what is coming (`ui/Skeleton.jsx`). `Panel` draws list rows, or table rows with `shape="table"`; the run page draws its own header, tabs, summary, stage cards and log area until its first poll answers, and the wizard and the change and retention dialogs draw list rows. A light shimmer crosses the blocks. Under `prefers-reduced-motion`, or **Animation: Off** in Preferences, the shimmer stops and the blocks are still. Each skeleton is a status region that a screen reader announces as "Loading" (on the run page, "Loading run 13"); a failed first read replaces it with the error and Retry. The flow `loading.spec.js` checks the skeletons, the dots in a button, the line and the opening page; `downloads.spec.js` checks the upload card.

### Status labels

Every status shows a lamp shape **and** a text label. Colour is never the only signal.

| API value | Label | Colour (light / dark) |
|---|---|---|
| run or stage `queued`; stage or job `pending` | Queued | indigo `#4b5ba6` / `#a5b0f0` |
| run or stage `running` | Running | blue `#1f4fd8` / `#7fa2ff` |
| run or stage waiting, reason `approval` | Pending approval | purple `#7048c6` / `#b49cff` |
| stage waiting, reason `lock` | Waiting for lock | fuchsia `#a21caf` / `#f0abfc` |
| run or stage waiting, reason `manual` | Waiting for manual start | fuchsia |
| run queued, reason `fork` | Waiting for authorization | fuchsia |
| result `Succeeded` | Succeeded | green `#137a52` / `#4cc38a` |
| result `SucceededWithIssues` | Succeeded with issues | ochre `#9a6200` / `#e3b04b` |
| result `Failed` | Failed | red `#c42a40` / `#ff7a8a` |
| result `Canceled` | Canceled | brown `#8a4b2a` / `#d6a37f` |
| result `Skipped` | Skipped | grey `#636f7d` / `#9aa6b4` |
| agent `idle` | Idle | teal `#0f766e` / `#2dd4bf` |
| agent `busy` | Busy | sky `#0369a1` / `#38bdf8` |
| agent `offline` | Offline | orange `#c2410c` / `#fb923c` |
| agent `disabled` | Disabled | slate `#3f4a57` / `#c3cbd5` |
| any value the table lacks | the value itself | warm grey `#776e65` / `#b3aaa1` |

Each lamp has its own colour (`--st-<lamp>` in `app.css`), so states read apart at a glance; a chip puts it on a 12% wash of the same colour. Every status and health badge (`ui/Status.jsx`, `ui/Chip.jsx`, `ui/Icon.jsx`) reads this one table. A job of an agent or a pool is a dispatch, whose status says `finished` where a run says `completed`; both read the result.

The status values are in [api/rest.md](api/rest.md#status-values). A waiting reason replaces Queued or Running while it is set. The UI offers no action for the manual start or the fork authorization: a user with `runs.stage.start` or `runs.authorize` calls [`POST /api/runs/{id}/stages/{name}/start`](api/rest.md#post-apirunsidstagesnamestart) or [`POST /api/runs/{id}/authorize`](api/rest.md#post-apirunsidauthorize).

### Durations: ran and waited

A duration reads in at most two units ("4 min 11 s"). A step, and a run in a list, shows one elapsed time: from its start to its end, or to now while it runs. On the run page the waits are told apart (`lib/runTime.js`), from the timeline and the approvals:

- **A stage card, and a job on it or in the Jobs list, shows only the time it really ran:** from the first step to the last of each dispatch, with parallel jobs counted once. The wait for an agent, and for the agent of a later batch, is left out, and so is a manual approval a server job waits for. Nothing shows until an agent starts.
- **The Summary card shows the total and what it is made of,** in parts that add up to it. Each second belongs to the first part that fits: **Running** (a job ran), **Waiting for an agent** (a started job had none), **Waiting for approval**, then **Other** (between stages, or waiting for an environment lock or a manual start, which the server does not time). A user who may not read approvals sees that wait as Other. Running under a second reads "<1 s"; another part under a second is left out.

Run lists still show the elapsed time: their split waits for `waitedSeconds` on run objects, which the server does not record yet (TD-78).

**Live durations.** While a run, stage, job or step runs, its time counts up once a second in the browser from the server's start time, with no extra API call: every running `Duration` reads one shared 1 s ticker (`lib/clock.js`), so a page with hundreds of steps holds one timer, and the timer runs only while a running duration is on screen. A finished item shows the server's final figure and ticks nothing. "Now" is the browser's clock moved by the skew the server's `Date` header shows (a skew under 1.5 s is the header's whole-second rounding and is ignored), and a duration never reads below 0. Status itself arrives when the run's event stream says the run changed, with a slower poll as the backstop ([Refresh](#refresh)). A running status lamp is three dots that chase each other on a circle, and they keep moving under `prefers-reduced-motion` and the Animation preference (`.lamp-spin`): they are the one live signal, so a running item is never still. The e2e flow `livetime.spec.js` checks the computed animation name and that the lamp's picture changes, with and without reduced motion.

A run that holds at an approval gate for two days did not build for two days. In the lists the split is to show every run duration as two numbers:

- **Waited**: wall-clock time during which at least one stage was `waiting` for approval or waiting for the environment lock, and no job of the run was queued or running. Parallel waiting stages are not added together.
- **Ran**: total time minus waited time.

Example: `4m 11s ran · 17h 2m waited`.

### Times

The API sends UTC ([api/rest.md](api/rest.md#conventions)). The UI shows times in the browser's time zone, relative when under 7 days, in one unit ("12 min ago"), with the absolute time and zone on hover. Dates read day, month, year ("15 Oct 2026").

### Run titles

A run reads "build number • commit message", from `buildNumber` and `sourceMessage`, or the build number alone when the run has no message: a pipeline with `appendCommitMessageToRunName: false`, or a run whose name carried none before M14b.

### Permissions in the UI

1. After login the SPA reads `GET /api/me`, whose `effective` field holds the user's scope for each permission globally and in each project, and `GET /api/permissions`, the catalogue. It keeps no list of its own: which permissions are judged globally comes from the catalogue ([rbac.md](rbac.md#project-scoped-vs-global-roles)).
2. A project-judged permission uses the user's grants in that project when they hold a role there (the server already counts their global roles in), else their global grants; a global-judged one always uses the global grants. On `/runs/{id}` the project is the run's own `project`.
3. A grant at All or Own scope shows the action, except where the server needs All: the force delete of a pipeline needs `runs.delete` at All, and a pool delete that removes agents or registration tokens needs `agents.delete` or `regtokens.revoke` at All, so those dialogs read the scope (`session.scope(perm, project)`, from `lib/nav.js` `scopeOf`) and say what is missing. The server applies Own: an item outside it answers `404`, and an action held only at Own on an item the user does not own answers `403 own_scope` ([rbac.md](rbac.md#scopes-all-and-own)).
4. It hides a button the user cannot use. Hiding is a convenience only. The server checks every call, and the UI shows a `403` the same way as any other error.
5. A role or assignment change reaches the SPA when it reloads the session: on a page load, at sign-in, and after the user edits their own account, a role or a project.

Approval buttons need more than the permission (approver lists, self-approval). The server sends `canApprove` per approval so the UI does not repeat those rules. One server function decides both the field and the approve call, so they cannot disagree. It is `true` only when the approval is pending and rules 1 to 4 of [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve) all hold, including that this user has not decided yet. When it is `false`, `cannotApproveReason` says why: `no_permission`, `not_approver`, `requester`, `already_decided` or `not_pending`.

### Refresh

| Screen | How it refreshes |
|---|---|
| Dashboard, lists, the pipeline page | Poll every 15 s. |
| Agents | Poll every 15 s, and every 3 s while an agent update is pending or running, so its state changes on screen without a reload. An update that waits for an offline agent keeps the 15 s. |
| Run page | The page opens the run's event stream, `GET /api/runs/{id}/events` ([api/rest.md](api/rest.md#get-apirunsidevents-sse)), and reads `GET /api/runs/{id}`, `GET /api/runs/{id}/timeline?attempts=all` (always, so a stage rerun's earlier attempts load even when the run's own attempt is still 1), the run's approvals (`GET /api/approvals?runId=`) and its leases (`GET /api/runs/{id}/leases`) together when it opens, on each `changed` event, and on each reconnect of the stream; the timeline carries no run status. While the stream is open, a poll is only a backstop: every 60 s, or every 10 s while a job waits for an agent, because why it waits changes with other runs. While the stream is down the page polls every 3 s until the run is `completed` (15 s while it is parked on a person), as before. A completed run is read again by the same 60 s backstop, or every 30 s while the stream is down, while the tab is visible, so a rerun, pin or approval change by another user shows without a reload, and at once after the user's own rerun, retain or release. |
| Log pane | A completed dispatch is read one step at a time. Any other dispatch streams over SSE, `GET /api/dispatches/{id}/logs?stream=1`, resumed after the last line received until the log is final or lost ([section 6](#jobs-view-and-log-pane)). |
| Environment Deployments and checks, Guide | Read once when opened, and the checks again after each save. |

All polling stops while the browser tab is hidden and refreshes once when it becomes visible again. The next poll starts only after the previous one has answered.

There are two SSE connections, both on the run page: the log stream, for the 3 s live-log target ([architecture.md](architecture.md#3-non-functional-requirements-and-assumptions)), and the run's events. Every other screen polls ([open item 18.2](#18-open-items)).

The runs tables and the Jobs tabs of agents and pools page with **Load more** and a 10/50/100 **Rows per page** selector of their own, which starts at the viewer's `pageSize` and sets the request `limit`. An environment's deployments page with **Load more**, 50 at a time, and the audit log has numbered pages ([section 15](#15-audit-log)). Every other list reads every page, 200 items at a time. The long ones (agents, connections, environments and their resources, pools and their agents, projects, imported tasks, templates, tokens and users) then page in the browser with a `Pager` ([ui/Pager.jsx](../deploy/server/web/src/ui/Pager.jsx)); the pipelines and the project switcher are not paged. The `Pager` slices the already-filtered rows and shows a footer with the row range, a 10/50/100 **Rows per page** selector and Previous/Next. The selector starts at the viewer's resolved `pageSize` preference and a per-list choice is kept in local storage (`ci.pager.<list>`); it does not change how many rows are fetched.

### Errors

| Response | What the UI does |
|---|---|
| `401` | Go to Login, then back to the same page after sign-in. An open dialog's input is lost. |
| `403 password_change_required` | Show the **Choose a password** form ([section 4](#4-login-and-my-account)). |
| `400`, `403`, `404`, `409` | Show the server's `message` in the dialog that failed, or beside the action or panel, with no Retry. Refusals such as `escalation`, `self_assignment`, `last_admin`, `locked` and `in_use` show the same way, with the server's text. |
| `422` | Show the message. When `diagnostics` are present, list each as `file:line:col  message`. |
| Network error or `5xx` | Show an error with **Retry** inside the panel or table that failed. The rest of the screen keeps working. |

## 3. Dashboard

Route `/p/{project}`. Permission: `dashboard.view`. This is the home screen.

It answers four questions: what is broken, what is waiting for the user's decision, which build runs in which environment, and whether the agents can take work. Each region loads and fails on its own, and polls every 15 s. Under Own scope the sections show the user's own pipelines, runs and approvals ([rbac.md](rbac.md#scopes-all-and-own)).

Three regions stand above the strip and are always on screen, because together they are the
screen's answer to "how is this project", and a reader should not have to open a tab to get it
(design board 02). Everything on them obeys ADR 0060: one
span, the one the toggle names.

### Project header

A 40px monogram of the project's initials, the project's **name** as the screen's one `<h1>` (the
sidebar already says Dashboard, and the name is what tells a reader they are on the right project),
one status chip, a line of what the project holds, a link to its pipelines, and the 7/30-day window
toggle that every figure below follows.

- **The chip** is the loudest thing that needs a person, in the words and the order the Overview's
  alert chips and project rows use (`lib/stats.js` `projectChip`, `alerts`, `health`): failing
  pipelines first, then approvals this user can decide, else "Nothing needs a look" in the idle
  tint. It is never a green that was not earned, a count still on its way reads "Still reading"
  rather than quiet, and a user who can decide no approval anywhere is told nothing about
  approvals they cannot see.
- **The line** counts the pipelines and the environments of the project. The board's line also
  carried a description, a repository and a default branch; a project in this app is an id, a name
  and a time of creation, and a repository and a default branch belong to each pipeline, so those
  three were dropped rather than invented.

### Key figures

Five tiles over the window, each with its value, a line under it, the change against the window
before as a chip, and a sparkline **of that window only**.

| Tile | Value | Note |
|---|---|---|
| Runs | `current.runs` | the window, and how many failed |
| Success rate | `current.successRate` | how many runs it was measured over, or "nothing completed" |
| Median run time | `current.medianSeconds` | the 95th percentile, or "no run finished" |
| Production deploys | `current.deploys` | the window, or "No environment is marked production" |
| Time to fix a failure | `current.timeToFixSeconds` | "median, last n days", or "no failure was fixed" |

A null is never a zero: `successRate: null` means nothing completed, `medianSeconds: null` that no
run finished, `timeToFixSeconds: null` that no failure was fixed, and each reads "No data". The
production figure follows the `production` flag on an environment and not its name, so a project
that has flagged none says so under the nought rather than letting it pose as a measurement.

- **Data:** one call, `GET /api/runs/stats?project={p}&days={7|30}&tz=`, which also feeds the
  Pipeline health tab. Switching the window reloads nothing else; a failure here leaves the rest of
  the screen standing, and a failure after the first answer keeps the figures it already has.

### Delivery path

One card per environment of the project, in promotion order `(position, id)`, the order the
environment list and the deployed grid already agree on. Each card: the environment's name (a link
to its page), a status chip, the build **live** in it with its pipeline, the short commit SHA, who
deployed it and when, how many deployment targets it has, and `production` when the flag is set.

- **The build is a build number, not a version tag.** This app pins no versions to a run and the
  decision not to add them is recorded (TD-126); the board's `v2.15.0-rc4`
  is the one thing in it that is not built.
- **Three answers meet in one card and none of them alone is it.** The environment list knows the
  name, the place, the flag, the target count and the newest deployment *attempt*, which may have
  failed. `deployments/current` knows what is actually live, which is a different run whenever the
  last attempt failed or halted part way. The commit message belongs to the attempt, so it only
  shows where the attempt and the live build are the same run: hanging one run's message under
  another run's build number would state a fact that is not true.
- **The chip**, loudest first: "Waiting for approval", the attempt's own status while it is still
  running or waiting for a lock, "Last deploy failed", "Targets on different builds", "Deployed",
  and "Nothing deployed" in the idle tint for an environment nothing ever reached.
- **The waiting strip**, in the waiting tint, shows only for an approval **this user may decide**,
  naming the run, the stage and the time left, with **Approve** and **Review**. Both are links:
  Approve opens the run page, where the decision is made with its comment box, eligibility reason
  and refusal ([section 7](#7-approvals-on-the-run-page), R85), and Review opens the environment.
  The Dashboard does not decide approvals itself, so there is one decision path, not two.
- **Empty state:** "This project has no environment yet, so nothing deploys anywhere.", or, for a
  user without `environments.view`, "The delivery path shows for a user who may view environments."
- **Data:** every page of `GET /api/environments?project={p}`, `GET /api/projects/{p}/deployments/current`
  and every page of `GET /api/projects/{p}/pipelines` (for the header's count), in parallel, folded
  by `lib/dashboard.js` `deliveryPath`. The target count is the `resources` field the environment
  list already carries, so no `GET /api/environments/{id}/resources` is read per environment here.
  The pending approvals come from the reviews poll the strip already holds, so the cards and the
  Waiting for your review tab never disagree.

### The tab strip

The five sections are a tab strip, one open at a time over the full canvas width. The strip is the
screen's summary line rather than chrome: a tab whose section needs attention carries a bubble with
that count, so the state of the four closed sections is still readable without opening them. A tab
with nothing to flag carries no bubble, and a zero is never drawn.

```
+- Dashboard . project: web ----------------------------------------------------------+
| [WE] web   (!) 3 pipelines failing        [Open pipelines]      [7 days] [30 days]   |
|      9 pipelines, 2 environments                                                     |
| +- Runs ----++- Success --++- Median run++- Production++- Time to fix a failure --+  |
| | 118     ~ || 91.0%    ~ || 7m 05s   ~ || deploys  4 || 1h 25m                 ~ |  |
| +-----------++------------++------------++------------++--------------------------+  |
| Delivery path                                                          Environments  |
| +- staging  (=) Deployed -++- production  (!) Waiting for approval -+                |
| | 20261124.1  web-ci      || 20261123.4  web-deploy                 |                |
| | cd5e0cd fix seat map    || a91f0c2                                |                |
| | by nadia . 2 targets    || by nadia . 4 targets . production      |                |
| |                         || +- web-deploy 20261124.1 waits ------+ |                |
| |                         || | [Approve] [Review]                 | |                |
| +-------------------------++----------------------------------------+                |
+--------------------------------------------------------------------------------------+
| [Recent runs] [Pipeline health] [Waiting for your review (1)] [Failing pipelines (2)] |
|               [What's deployed where]                                                 |
+--------------------------------------------------------------------------------------+
| Failing pipelines                                                                     |
| FAILED orders-api 20261021.4                                                          |
|   Deploy_dev > SetUp: exit code 1                                                     |
|   2 failed runs in a row, the first 10:12                                             |
+--------------------------------------------------------------------------------------+
```

| Tab | Bubble | Tone |
|---|---|---|
| Recent runs | none | — |
| Pipeline health | none | — |
| Waiting for your review | approvals this user can decide | `wait` |
| Failing pipelines | failing pipelines | `bad` |
| What's deployed where | none | — |

Colour is never the only signal: the bubble's presence is the signal, its hue only names the kind,
and the tab's accessible name says it in words ("Failing pipelines, 2 failing"). A section whose count could
not be read shows a dim unknown mark rather than a stale or missing number.

The open section is in the address as `?tab=`, replacing rather than pushing, so a reload or a
pasted link keeps the section and five tab clicks do not fill the back button. The first section is
the bare `/p/{project}`, which is why Pipeline health was added second rather than first: no saved
link moves. A bookmark to `/approvals` redirects to `?tab=reviews` (R81).

A project's Dashboard has no Agents section (since 2026-12-16; an old `?tab=agents` link opens Recent
runs). A pool serves every project, so its agents are not about one of them: they are on the
[all-projects Overview](#all-projects) and on Pools and agents. Whether a deployment target of this
project is offline is on the environment's Resources tab.

Reviews and failing pipelines poll whether or not their tab is open, because their counts
feed the strip, and the key figures and the delivery path poll at screen level because they are
always on screen; recent runs and the deployed grid poll only while open. Pipeline health needs no
poll of its own: it reads the stats answer the key figures already hold.

### Failing pipelines

- **Rule.** A pipeline is failing when the latest finished run on its default branch has result `Failed`. Three kinds of run are skipped when finding that latest run:
  - Redeploy runs (`isRedeploy: true`). A rollback redeploy does not fix the code on the branch.
  - Runs that failed only because a check stopped them (approval rejected, branch control). That is a release decision, not a broken build.
  - `Canceled` runs. `SucceededWithIssues` counts as passing.
- **Each row:** pipeline, build number, the failed stage, job and step with the first error issue from the timeline, how many runs in a row have failed and since when, and who requested the run. The row links to the failed run (`failedRun`), not to `lastRun`, which may be a later redeploy.
- **Order:** newest failure first.
- **Empty state:** "Every pipeline passed its last run on its default branch." The call is not paginated, so no item means no failing pipeline.
- **Data:** `GET /api/projects/{p}/pipelines?failing=true`, which returns only failing pipelines, newest failure first, each with `lastRun`, `failedRun`, `firstError`, `failureStreak` and `failingSince` ([api/rest.md](api/rest.md#failing-pipelines)). The server applies the rule above, so the panel does not page through every pipeline. `firstError` is `{stage, job, step, message}`: the first error issue in plan order. `job` and `step` are empty when a job failed before any step ran, for example `target offline: web-04`. `stage` is empty too for a run that did not compile, whose first error diagnostic is shown. The implicit stage and job of a pipeline without `stages` or `jobs` are left out of the path ("Run unit tests: exit code 1").

### Waiting for your review

- **Shown** to a user who holds `approvals.view` globally or in any project.
- **Each row:** pipeline and build number, linking to the run page, where the decision is made ([section 7](#7-approvals-on-the-run-page)); the environment (or the job of a manual approval), stage and project; the requester and when it was requested; and "Expires in" the time left, in the warning style when less than 1 hour is left. An expired approval skips the stage ([environments-and-approvals.md](environments-and-approvals.md#6-reject-and-timeout)).
- **Scope and order:** every pending approval the user can decide (`canApprove: true`) across the projects they can read, oldest first. The Dashboard sidebar item carries the same count.
- **Empty state:** "No approval waits for your decision."
- **Data:** every page of `GET /api/approvals?decidable=true` ([api/rest.md](api/rest.md#get-apiapprovals)). A page can come back short, so the panel reads until `nextCursor` is null (TD-92).

### What's deployed where

A grid: one row per pipeline that has a deployment job, one column per environment in the project.

- **Rows:** every pipeline with a started deployment job, in pipeline order. A row whose deployments never succeeded shows `-` in each cell.
- **Columns** are ordered by the project's delivery path, `(position, id)`, which `deployments/current` already returns them in ([open item 18.1](#18-open-items)). A project that created its environments out of promotion order reorders the path with `PUT /api/projects/{p}/environments/order`. The pipeline column stays in place while the environment columns scroll; at 640px and below each pipeline stacks its environments.
- **Live build in a cell.** The newest started deployment job of the pipeline to the environment decides how the cell is read:
  - **A job with VM or pool targets** (a `targets` snapshot, `resourceType: virtualMachine` or `pool`; each agent of a pool resource is one target): each target of that job's run runs the build of its newest lifecycle dispatch of this pipeline that ended `Succeeded` or `SucceededWithIssues`. The cell shows the build that most targets run (the newer build on a tie). A target with no such dispatch, or whose resource was deleted, counts in the total but never wins, and the cell adds a warning line, "N targets have no successful deployment".
  - **Any other job** (a pool deployment): the newest run in which every started deployment job targeting the environment ended `Succeeded` or `SucceededWithIssues`. A later stage of the same run that never ran (an approval expired, say) does not undo an earlier stage's deployment.

  The cell shows the build number, short commit SHA, age, and requester. It shows "Redeploy of `<build number>`" when the run was a redeploy.
- **Mixed line under the live build:** "Mixed: n of m targets on `<build>`", with the amber ring-with-check lamp, when the targets of a VM cell run different builds, for any reason: a `rolling` deployment halted after a failed batch, a run was canceled mid-deployment, or a target was added later. It names the newest other build, `n` counts the targets on it and `m` every target of the snapshot. It stays until one run deploys every target ([deployment-strategies.md](deployment-strategies.md)). The line links to that build's run.
- **Lines not in v1** (TD-83). A deployment in flight or a failed attempt shows on the run page and the environment's Deployments tab only:

  | Line | Would show when |
  |---|---|
  | DEPLOYING `<build>` | A deployment job targeting the environment is running. |
  | PENDING APPROVAL `<build>` | A stage that deploys here is `waiting` for approval. |
  | WAITING FOR LOCK `<build>` | A stage that deploys here was approved and waits for the environment lock. |
  | LAST ATTEMPT FAILED `<build>` | A deployment job targeting the environment ran and failed after the live build was deployed. A stage stopped by a rejected approval or a failed check does not set it. |

- **Empty cell:** `-` (nothing live). **Empty grid:** "No pipeline has deployed to an environment yet.", with a link to Pipelines.
- **Click** the build number to open the live run.
- **Data:** `GET /api/projects/{p}/deployments/current` ([api/rest.md](api/rest.md#get-apiprojectspdeploymentscurrent)). It is a separate endpoint because the client cannot rebuild the grid from paginated history: a pipeline last deployed months ago would need every page. The server picks the live build and the mixed line; the SPA only renders them.

### Pipeline health

Three panels over the window the toggle names, all three reading the key figures' stats answer.

- **Pipeline health** table, one row per pipeline that ran in the window: its name and folder, its
  runs as status lamps **oldest left**, its success rate over the window graded at 90 and 80
  (`lib/stats.js` `rateTone`) with how many runs it was measured over, its median, and when it last
  ran. The lamps are the app's own status lamps, each with its own shape and its own hover and
  spoken label, so colour is never the only signal. 100% of one run and 100% of forty are not the
  same claim, which is why the count stands under the rate.
- **Run time:** the median (solid) and the 95th percentile (dashed) per day over the window, from
  `days[].medianSeconds` and `days[].p95Seconds`. A day on which no run finished is a gap in both
  lines, not a fall to zero, and both series are restated as words under the chart.
- **Where runs fail:** up to five bar rows, worst first, from the `failures` field of the same
  answer: the pipeline and stage, how many runs failed there, and the reason the server recorded.
  Each bar is a share of the worst row, the count stands beside it in words, and a failure with no
  recorded reason shows none rather than an empty quotation. The implicit `__default` stage of a
  pipeline without stages is left out of the name.
- **Empty states:** "No pipeline of this project ran in the last n days.", "No run finished in the
  last n days.", "No run failed in the last n days."
- **Data:** `GET /api/runs/stats?project={p}&days={7|30}&tz=`, the same call as the key figures.

### Recent runs

- The last 10 runs in the project, newest first.
- **Each row:** status, run title ([Run titles](#run-titles)), pipeline, branch, reason (`IndividualCI`, `Manual`, `Redeploy`, …), requester, start time and elapsed time, or the queue time before it starts. The ran · waited split waits for `waitedSeconds` (TD-78).
- **Empty state:** "No run has started in this project yet.", with a link to Pipelines for a user with `runs.queue`.
- **Data:** `GET /api/runs?project={p}&limit=10` ([api/rest.md](api/rest.md#get-apiruns)), with pipeline names from the pipeline list.

### All projects

Route `/overview`, opened from **All projects** in the project switcher. It saves opening each project's Dashboard in turn. It polls every 15 s.

Its shape is a project's Dashboard: what needs a look stays on screen, and the sections are one
strip of tabs over one open section. The 7/30-day window toggle sits on the heading's line and
every figure under it follows the window it names (ADR 0060).

- **Alert chips** under the heading: the failing pipelines, the approvals waiting for this user and
  the pool with the most offline agents, each with its lamp. Nothing wrong draws no row, and a
  count the screen could not read makes no chip either way.
- **Figures**, six tiles above the strip, each a label, a number, the change against the window
  before, a sparkline of that window and a line under it: **Runs** (the line says how many failed),
  **Success rate** (Succeeded and Succeeded with issues over those and Failed; canceled and skipped
  runs are in neither), **Median run time** (the line gives the 95th percentile), **In progress**
  (runs in flight now; the line splits running from waiting), **Agents online** (idle plus busy
  agents of all pools, "n of m"; offline agents colour it red and the line counts them) and
  **Waiting for review** (approvals the user can decide, in the waiting colour when above 0). A
  user who may not view agent pools, or approvals, sees a dash and the line "Needs access to
  agents" or "Needs access to approvals". While the first reads run the tiles are skeletons.

| Tab | Bubble | Tone |
|---|---|---|
| Run activity | none | — |
| Waiting for your review | none | — |
| Projects | none | — |
| Recent runs | none | — |
| Agent pools | offline agents of every pool | `warn` |

Only Agent pools bubbles. The chips above the strip already report the failing pipelines and the
waiting approvals of every project, and the same count twice on one screen teaches a reader to read
neither. The bubble rule is otherwise the project Dashboard's: never a zero, never the length of a
list, and a dim unknown mark where a count could not be read. The open section is in the address as
`?tab=`, replaced rather than pushed, and the first section is the bare `/overview`, so the
switcher's **All projects** and the first tab are one page.

- **Run activity**: a stacked bar per local day over the window, oldest first, today last. Each bar
  stacks Succeeded (green), Failed (red) and other runs (grey) and shows its counts in a tooltip on
  hover and keyboard focus; a dashed line marks the busiest day ("Peak n"). Three figures above it
  give the runs of the window, the failed ones and the busiest day, a legend gives the counts, and
  the chart has a spoken summary of every day. Past seven days the label row thins to a weekly date
  tick. It reads the window's `GET /api/runs/stats`, so it counts every run of the window.
- **Waiting for your review**, as on a project's Dashboard, for a user who holds `approvals.view`
  somewhere. It reads the shell's one approvals poll, the same that feeds the sidebar count and the
  chip above.
- **Projects** table, one row per project the user can read: the project's name (a link to its
  Dashboard) and how many pipelines it holds, its **Health** chip, and over the window its
  **Success**, **Runs** and **Median**, then what is **In flight** and its **Latest run**. A
  project with no run in the window has no figures and its cells say so rather than reading nought
  runs at nought per cent. Projects with failed pipelines come first, then those with reviews
  waiting, then by name.
- **Recent runs**: the newest 15 runs across the projects, each with its project and pipeline.
- **Agent pools**, for a user who holds `pools.view`: a row per pool with a bar of its idle, busy,
  offline and disabled agents, "n of m online", and the counts in words. The pool's name links to
  its agents. Without that role the tab stays and its card says so.
- **Data:** `GET /api/runs/stats?days={7|30}&tz=` for every window figure, its sparklines, the bar
  chart and the project rows, in one call cut into the browser's own days; and, for the counters of
  right now, every page of `GET /api/projects/{p}/pipelines` and `GET /api/runs?project={p}&limit=100`
  per project in parallel, `GET /api/approvals?decidable=true`, and every page of `GET /api/pools`
  for a user who holds `pools.view`. Both polls stay at screen level: the chips, the figures and
  the one bubble need them whichever tab is open. A project whose list fails shows dashes. The
  per-project reads grow with the number of projects (TD-141, ADR 0046).

## 4. Login and My account

**Login.** Route `/login`. Permission: none.

- **Form:** username and password. The first admin is created at `/signup` (**First-run setup** below), or with `minzo-server bootstrap-admin` ([README](../README.md#quick-start)).
- **Set up this server.** On load the screen calls `GET /api/setup` once. On `200` - an install with no administrator yet - a panel above the form offers **Create the first administrator**, linking to `/signup`. On the `404` every set-up install answers, nothing changes.
- **Submit:** `POST /api/auth/login`, then `GET /api/me`, `GET /api/permissions`, `GET /api/roles` and the projects, then the return URL or the last project's Dashboard.
- **One-time password.** When the login answer has `mustChangePassword: true` (a new account, a reset or `bootstrap-admin`), the SPA shows a **Choose a password** form before anything else: current password, new password twice, `POST /api/me/password`. After single sign-on (`sessionVia` is `oidc`) the form leaves the current password out. Every other call answers `403 password_change_required` until then. A one-time password that is too old is refused at sign-in with the server's message, which says to ask an administrator for a new one.

| Response | Message |
|---|---|
| `401` | "Username or password does not match. Check both and try again." |
| `401 sso_only` | "Your account has no local password. Use single sign-on above."; with no provider on, it says to ask an administrator |
| `429` | "Too many attempts. Wait one minute and try again." |

- **Sign out** in the account menu calls `POST /api/auth/logout` and returns to Login.

**First-run setup.** Route `/signup`. Permission: none, and the route is only reachable in the sense that anything is: on an install that has an administrator every call it makes answers `404` and the screen says so (ADR 0062). It sits outside the shell and wears the sign-in screen's split card. Two steps, because the operator is copying a token out of a terminal in the first and choosing an account in the second, and a wrong token should be said so before anyone types a password:

1. **Setup token.** One field, **Continue**, `POST /api/setup/verify`. The token stays in component state only: never in browser storage, never in the address, so it is gone with the screen. A wrong token reads "That is not the setup token."
2. **Create the first administrator.** Username (required, the account-name rule), email (optional, with a line saying why it is worth filling in), display name (optional), password twice (required, 12 to 256 characters). **Create administrator and sign in** sends `POST /api/setup`, which creates the account, makes it a global Admin and opens the session, so the SPA goes on to its ordinary signed-in load - including the two-step enrolment screen, when the sign-in policy requires a second factor.

| Response | Message |
|---|---|
| `401 bad_token` | "That is not the setup token. Check the server log, or ask for a new token." |
| `404` | The screen "Already set up": "This server has an administrator, so there is nothing to set up...", with a **Go to sign in** link and no form |
| `409` | "That username is taken. Choose another." |
| `429` | "Too many attempts. Wait one minute and try again." |

`/signup` is refused as a `next` target, the way `/login` is: landing a fresh session back on it would be a loop, not a page. The field rules live in `lib/setup.js` and are unit-tested there; the server checks every one of them again.

**My account.** A full-width popup (`MyAccount` in `screens/Account.jsx`, a `Dialog` at size `full`), not a page (rebrand): opened from the account menu at the top-right bar (every signed-in user) and from the **My account** icon in your own row on Users (admins). Three tabs built on `ui/Tabs.jsx`: **Account** (the default), **Preferences** and **Notifications**. Needs only a signed-in user, so no role change can stop a user from changing their own password. Its inner flows (set up two-step, create or revoke a token, edit a notification) open as their own dialogs stacked over it. The old `/account` address, with or without `?tab=preferences`, redirects to the home route.

- **Password** (only for an account with a local password): current password and the new one twice, `POST /api/me/password`, which signs out the user's other sessions and revokes their API tokens, so a leaked token cannot outlive the password it leaked with; new tokens must be created for scripts afterwards.
- **API tokens:** name, created, expires, last used, and **Revoke** after a confirmation (`GET`, `POST` and `DELETE /api/me/tokens`). **Create token** asks for a name and an expiry in days (1 to 365, default 90). A new token's value is shown once, with a copy button.

- **Preferences tab** (ADR 0045): one form with **Save preferences** (enabled once something changed) and **Discard changes**, over `GET` and `PUT /api/me/preferences`. Own preferences only; a PUT is audited. **Theme**, **Font**, **Text size**, **Landing page** and **Rows per page in lists** each start with **Organization default**. A field the organization locked on Organization preferences > Appearance defaults is read-only and says "Set by your organization". Sections and what each does:
  - *Appearance:* **Theme** (follow the system, light, dark: `data-theme` on the root element, which the tokens in `app.css` key on); **Font** (Geist, Montserrat, System sans); **Animation** (follow the system, On, Off: `data-motion`; On brings the transitions back for a user whose system asks for reduced motion, Off stops them; the dots of a running lamp keep moving either way); **Text size** (Organization default, Very small, Small, Compact, Default, Large): it zooms the whole page the way the browser's zoom does, by CSS `zoom` on the root element at 0.67, 0.75, 0.9, 1 and 1.1, so Small at 100% looks like Default at the browser's 75%; the org admin sets and can lock the default on Organization preferences > Appearance defaults; **sidebar collapsed** (the starting state until the user moves the sidebar).
  - *Time and date:* **Time zone** (the browser's, or any zone the browser knows), **Clock** (automatic is 24-hour, 12-hour, 24-hour), **Times in lists** (relative or exact; the other is the hover), **Date format** (`15 Oct 2026`, `2026-10-15`, `15/10/2026`, `10/15/2026`). The organization sets these four for everyone, so they are read-only here. They apply to `Time`, the log timestamps and the job header; `lib/time.js` reads them from `lib/prefs.js`, and a zone the browser rejects is the browser's zone.
  - *After sign-in and lists:* **Landing page** (Dashboard, Pipelines, Overview of all projects), **Default project** (else the last used), **Rows per page in lists** (Organization default, 10, 50, 100). "Organization default" is the sentinel `0` the server resolves to the organization's `pageSize` default; the resolved number is what every list starts at, and the org admin sets and can lock the default on Organization preferences > Appearance defaults.
  - *Step logs:* wrap long lines, show timestamps (both the starting state of a step's log pane; its menu still toggles), text size (small 11.5 px, normal 12.5 px, large 14.5 px, the CSS variable `--log-size`).

  The SPA keeps a copy as `ci.prefs` in local storage so the theme and motion are right on the first paint; the server's document replaces it when the session loads.
- **Notifications tab** (ADR 0049), "Notifications for runs I queued": a table lists the user's destinations (name and kind, where it sends, the events, status), each with **Send test**, **Edit** and, in its overflow menu, **Delete**. **Add destination** opens the channel dialog of [section 22](#22-notifications) with the kinds Email, Slack, Microsoft Teams, Discord, Google Chat and Telegram (no generic webhook), and three checkboxes under "Send when": "A run I queued failed" (checked at first), "A run I queued succeeded" and "A run I queued is waiting for approval"; at least one must be checked. Data: `/api/me/notifications` ([api/rest.md](api/rest.md#personal-notifications)). Set-up of each app: [notifications.md](notifications.md).

## 5. Pipelines

Route `/p/{project}/pipelines`. Permission: `pipelines.view`. Three tabs, **Recent** (default), **All** and **Runs**; `?tab=all` or `?tab=runs` opens another one. **Runs** shows only with `runs.view`. One search box filters pipelines by name on Recent and All, and a **Starred only** toggle next to it keeps the pipelines the user starred (decided in the browser, from `favourite` on each item). The pipeline list is every page of `GET /api/projects/{p}/pipelines`, polled every 15 s (TD-94); under Own scope it holds only the user's own pipelines.

| Action | Permission | Calls |
|---|---|---|
| **New pipeline** (primary, a button in the header and in the empty state) | `pipelines.create` | Opens the [New pipeline wizard](#21-the-new-pipeline-wizard) at `/p/{project}/pipelines/new`. It replaced the New pipeline dialog in M14e. |
| **New folder** (dialog): a path such as `web/frontend`, up to 8 names, each following the [name rule](#14-users-roles-and-projects). From a folder's overflow menu the path is prefilled with that folder | `pipelines.folders.create` | `POST /api/projects/{p}/folders`. The folder exists before any pipeline uses it, shows in the tree and in the folder select, and survives a reload. A `409` means the path exists in any case. |
| **Rename** (overflow of a folder in the tree; a dialog for the new last name) | `pipelines.move` at All | `PATCH /api/projects/{p}/folders?path=`. Renames the folder's last segment and moves the records and pipelines in it; it needs All scope because it touches pipelines the caller may not own. A `409` means the new path is taken. |
| **New pipeline** (overflow of a folder in the tree) | `pipelines.create` | Opens the [New pipeline wizard](#21-the-new-pipeline-wizard) with `?folder=<path>`, so the Review step starts with that folder. |
| **Delete folder** (overflow of a folder in the tree, with a confirmation that names it) | `pipelines.folders.delete` | `DELETE /api/projects/{p}/folders?path=`. Only an empty record is deleted: a folder with a pipeline or another folder below it answers `409 folder_not_empty`. |

### Recent tab

Pipelines that have runs, newest run first, and every pipeline the user starred. A **Starred** block comes first when any pipeline is starred (newest run first, those without a run after them by name), then a **Recent** block. Each row: the status lamp, the pipeline name with its folder path beneath (hidden on a phone), then the last run: its title as a link ([Run titles](#run-titles)), and under it the trigger line, then on the right when it started and how long it took, one above the other. The trigger line is the trigger's label, the requester's avatar (initials in a circle, in a colour chosen by a fixed rule from the name) and the branch. A pipeline without a run reads "No runs yet". The label comes from the run's `reason`:

| `reason` | Label |
|---|---|
| `IndividualCI` | Individual CI for |
| `BatchedCI` | Batched CI for |
| `Manual` | Manually run by |
| `PullRequest` | Pull request by |
| `Schedule` | Scheduled |
| `ResourceTrigger` | Resource trigger |
| `Redeploy` | Redeploy by |

The requester is `requestedFor` (the host user of a CI run, else the user who queued it). A phone shows the lamp, the name and the time on the first line and the run title on the second, and hides the trigger line. Empty state: "No pipeline has run yet. Open one from All and run it." With **Starred only** on and nothing starred: "No starred pipeline here. Star one from All."

### All tab

A folder tree, sorted by name at each level. Each folder is a button that collapses or expands it; folders start expanded, and every folder opens while a search is typed. The tree joins the pipelines' folders with the project's folder records ([api/rest.md](api/rest.md#get-apiprojectspfolders)): a folder made with **New folder** shows while it is empty, one that exists only because a pipeline uses it shows while the user can see that pipeline, and a search shows only the folders that hold a match. One spelling is kept per folder, so `Web` and `web` are one node, in the spelling stored first. **New folder** sits in the card's header, at the right. Every folder node carries an overflow menu whose items each depend on a permission, so a folder with none shows no menu: **Rename** (`pipelines.move` at All, since it moves the folders of pipelines the caller may not own), **New pipeline** (opens the wizard with this folder preset, `pipelines.create`), **New folder** (a subfolder, its path prefilled with this one, `pipelines.folders.create`) and **Delete folder** (only for a folder with a record of its own, `pipelines.folders.delete`). Each pipeline row: status lamp, name, its last run's title or "No runs yet", a star button and a row menu. A disabled pipeline carries a **Disabled** chip after its name, here and on the Recent tab, and its row menu has no **Run pipeline**.

| Action | Permission | Calls |
|---|---|---|
| **Star** (the star button, a toggle; filled when starred) | `pipelines.view` | `PUT` or `DELETE /api/projects/{p}/pipelines/{id}/favourite` ([api/rest.md](api/rest.md#put-and-delete-apiprojectsppipelinesidfavourite)). The star changes at once and goes back, with a toast, when the server refuses; the answer for more than 200 stars is "You can star up to 200 pipelines. Unstar one first." |
| **Run pipeline** (row menu) | `runs.queue` | Opens the queue dialog |
| **Edit** (row menu) | `pipelines.edit` | Opens the YAML editor, as on the pipeline page |
| **Move to folder** (row menu) | `pipelines.move` | The move dialog, `PATCH /api/projects/{p}/pipelines/{id}` |
| **Delete** (row menu) | `pipelines.delete` | The plain confirmation or the danger dialog, as on the pipeline page |

A star belongs to the user and follows the pipeline into any folder. It is a personal preference: it needs only `pipelines.view`, and no audit row is written.

### Runs tab

- **Filter bar** (a card above the table): a text filter for a pipeline name or run number, then pickers for **State** (Any state, Queued, Running, Waiting, Succeeded, Failed, Canceled), **Repository**, **Requested for** and **Branch**, and a button that clears them all (enabled only while a filter is set). The text filter matches a pipeline or run name as a substring and a build number or run number exactly. The pickers' values come from the project's facets. The filters apply 300 ms after the last change, and they are kept in the address (`?tab=runs&q=&state=&repository=&requestedFor=&branch=`, replacing the history entry), so a reload, a shared link and Back bring them back. On a phone the bar is behind a **Filters** button, with the number of filters set, and opens in a dialog. A filter that matches nothing reads "No run matches the filters."
- **Table** "All pipeline runs": every run in the project that matches, newest first, with **Load more** and a 10/50/100 **Rows per page** selector that starts at the user's preference. Each row: the status lamp, the run's title ("#number • commit message") as a link, the trigger line (trigger label, requester avatar and name, branch, a commit glyph with the 8-character sha, and a pin glyph named "Retained" when the run holds a pin), the pipeline's name, the stage strip (a mark for each stage in stage order, each named "stage: status" for screen readers), when it started and how long it took, and a row menu. On a phone the pipeline and the strip are hidden.
- **Row menu** ("More actions for run `<build number>`"): **Cancel** (a run that is not completed and not already asked to cancel; `runs.cancel`; `POST /api/runs/{id}/cancel` at once, without a confirmation, then the toast "Canceling `<build number>`"; an error shows as a toast too, and the list is read again), **Retain** (a completed run; `runs.retain`), **Release my pin** (a retained run; `runs.retain`; it finds the user's own pin and says so when there is none), **View retention leases** (opens the leases dialog, [section 6](#retention-banner-and-leases)), **Delete** (`runs.delete`; the [run delete dialog](#run-delete); the list then reads again) and **Open**. A rerun is not on the row; it is on the run page's stage cards.
- **Data:** `GET /api/runs?project={p}&limit={rows per page}` with `q`, `state`, `repository`, `requestedFor` and `branch` ([api/rest.md](api/rest.md#get-apiruns)), `GET /api/runs/facets?project={p}` for the pickers, and for **Release my pin** `GET /api/runs/{id}/leases` to find the user's pin (the run item only says that the run holds one) and `DELETE` of it.
- **Not built:** a Tags filter. Runs have no tag model (TD-126). The text filter reads the newest 5,000 runs that the other filters leave, so an older match is not found (TD-127).

### Pipeline page

Route `/p/{project}/pipelines/{id}`.

- **Header:** a back arrow to Pipelines, the name (with a **Disabled** chip while the pipeline is disabled), and "Folder `<path>`" or "No folder". The **!** button beside the name opens the facts: repository, default branch, connection, YAML path, and the status check name `minzo/<statusName>` ([git-hosts.md](git-hosts.md#51-what-is-reported)).
- **Data:** the pipeline comes from the project's pipeline list, because there is no single-pipeline `GET` (TD-84). Each tab polls every 15 s.

| Action | Permission | Calls |
|---|---|---|
| **Edit** (beside Run pipeline) | `pipelines.edit` | Opens the YAML editor ([below](#pipeline-yaml-editor)) |
| **Run pipeline** (primary) | `runs.queue` | Opens the queue dialog below. Disabled, with the tooltip "The pipeline is disabled. Resume it to run it.", while the pipeline is disabled |
| **Star** or **Unstar** (overflow) | `pipelines.view` | `PUT` or `DELETE .../favourite`, as on All |
| **Move to folder** (overflow): the folder select, or a new path | `pipelines.move` | `PATCH /api/projects/{p}/pipelines/{id}` with `{folder}` ([api/rest.md](api/rest.md#patch-apiprojectsppipelinesid)), audited as `pipeline.update` |
| **Disable** or **Resume** (overflow) | `pipelines.edit` | **Disable** asks first, "Disable pipeline `<name>`?": while it is disabled its triggers (pushes, pull requests, schedules, pipeline completions) are ignored and no run can be queued, runs already queued or running go on, and **Resume** does not replay the triggers it missed. Then `POST .../disable`. **Resume** calls `POST .../resume` at once and toasts that missed triggers are not replayed; a schedule fires at its next time. Both are audited (`pipeline.disable`, `pipeline.resume`). While a pipeline is disabled, a push to a pull request gets no run and no status, so a required check stays pending until the pipeline is resumed and a new push arrives |
| **Delete** (overflow) | `pipelines.delete` | Reads `GET .../delete-preview` first ([api/rest.md](api/rest.md#delete-apiprojectsppipelinesid)). A pipeline without runs gets the plain confirmation, "Delete pipeline `<name>`?", then `DELETE /api/projects/{p}/pipelines/{id}`. A pipeline with runs gets the danger dialog "Delete pipeline and all its history" ([Danger delete](#danger-delete)): what goes for good, each line only when its count is not zero (N runs with their logs and test results; N artifacts and their size; the deployment history in the environments it deployed to, which then show no deployment from this pipeline; N retained runs that lose their pins; the downstream pipelines that can no longer redeploy runs that used its artifacts), "This cannot be undone.", and **Type `<name>` to confirm**; **Delete pipeline and history** sends `DELETE ...?force=true` with `{confirm}`. Unfinished runs, runs of other pipelines that still read its artifacts (unfinished, or redeploy sources) and a run that has just finished block it: the dialog says what to do for each, and the button stays disabled. The force delete also needs `runs.delete` at All scope in the project ([rbac.md](rbac.md)); without it the dialog only says "`<name>` has N runs; deleting it with its history needs runs.delete for every run of the project" and offers Close. A preview that fails shows its error in a dialog with only Close. Audited as `pipeline.delete`; the page then opens Pipelines |

Three tabs, shown only with `runs.view`, which their routes need.

| Tab | Shows | Data |
|---|---|---|
| **Runs** (default) | The runs table of the Runs tab, for this pipeline, with its rows' menu. The filter bar is behind a filter button at the right (a phone has its Filters button) and holds the text filter and **State**, **Requested for** and **Branch**. A filter that is set keeps the bar open | `GET /api/runs?project={p}&pipelineId={id}&limit={rows per page}` with the filters |
| **Stages** | One row per stage name: its latest result, the run that last ran it with that run's requester and branch, its start time and elapsed time, from the pipeline's latest 50 runs. A stage none of them ran shows "Not run in the last 50 runs". | [`GET .../pipelines/{id}/stages`](api/rest.md#get-apiprojectsppipelinesidstages) (TD-97) |
| **Branches** | Each branch that has runs with its latest run: result, title, requester, when and duration, newest first | [`GET .../pipelines/{id}/branches`](api/rest.md#get-apiprojectsppipelinesidbranches) |

A run row's **Cancel**, **Retain**, **Release my pin** and **View retention leases** are as on the Runs tab. The name, YAML path and default branch are changed in the editor's **Settings** ([below](#pipeline-yaml-editor)). The connection, repository and status name cannot change (TD-79).

### Pipeline YAML editor

Route `/p/{project}/pipelines/{id}/edit`, opened by **Edit**. It shows the pipeline's YAML file at the head of a branch and commits a change to the repository, as the user, through the connection's token.

- **Header:** a back arrow to the pipeline page, the name, the repository and the YAML path, then **Settings**, **Retention** (with `retention.view`; the pipeline's own policy, [section 23](#23-retention)), **Task assistant**, **Outline**, **Format**, **Validate**, **Discard edits**, **Save draft** and **Save** (primary). An **Edit** / **Visualize** tab pair sits above the editor; Visualize draws the compiled stage and job graph in columns by dependency depth, with arrows from each stage to the stages that depend on it. While the text does not compile it keeps the last graph that did, and says so.
- **Task assistant** (with `pipelines.edit` and `tasks.view`) opens a side panel of every task, grouped by category, with a search box. A click puts a `- task:` step with the task's required inputs at the cursor.
- **Outline** opens a side panel beside the editor listing the stages, jobs and steps of the current text (following unsaved edits); clicking one jumps the editor to its line. It shares the side column with the Task assistant, so opening one closes the other.
- **Branch** select, fed by the repository's branches (the default branch first). Edits stay when the branch changes: Save writes them to the branch now chosen. A branch without the file says "`<path>` is not on `<branch>` yet. Save creates it."
- **Editor:** the code editor ([Code editor](#code-editor)) with the file as the server read it (`GET .../yaml`). **Discard edits** shows once the text differs or a draft is saved, and asks first. Leaving the page with edits that are in no draft asks first: by a link, by Back, and by closing the tab.
- **Save draft** keeps the edits in the server without committing them (`PUT .../draft`). A draft belongs to its user, one per pipeline, and nobody else sees it. The editor opens with it, on its branch, under the line "Your draft, saved `<time>`. Not committed yet, and only you see it." **Commit** and **Discard edits** remove it. When somebody else changed the file after the draft was started, a warning says so above the editor and again in the **Save** dialog, because the commit replaces their change.
- **Format** (or `Shift+Alt+F`) re-prints the text at two-space indentation, keeping comments, key order and `${{ }}` expressions; text the YAML parser rejects is not changed and a toast says why. One undo reverts it.
- **Live check.** About a second after typing stops the editor checks the text the same way **Validate** does and marks the problems on their lines, for a user whose role allows the check. **Validate** stays for everybody else.
- **Validate** posts the text with the connection to `POST .../pipeline-checks` and shows "The YAML compiles." or the diagnostics, as the wizard does; the diagnostics of the pipeline file are also marked on their lines in the editor.
- **Save** is enabled once the text differs. It opens a dialog "Save `<path>`" with **Commit message** (default "Update `<path>`") and the line "Commits to `<branch>` of `<repo>` as you. A push to the branch starts the runs its triggers ask for." **Commit** calls `PUT .../yaml` with the commit the file was read at ([api/rest.md](api/rest.md#put-apiprojectsppipelinesidyaml)), toasts "Committed `<sha>` to `<branch>`" and reads the file again. A branch with newer commits (`409`), a protected branch or a token without write access (`502`) shows the server's message in the dialog; nothing is committed.
- **Settings** opens the dialog "Settings of `<name>`": **Name**, **YAML path** and **Default branch**, sent to `PATCH .../settings` ([api/rest.md](api/rest.md#patch-apiprojectsppipelinesidsettings)) and audited as `pipeline.update`. The connection, repository and status name do not change (TD-79).
- **Without `pipelines.edit`** the file is read-only and there is no Settings or Save. The branch list comes from the wizard's check route, so a user without `pipelines.create` sees only the branch in use.

### Code editor

The pipeline YAML editor and the Templates file editor share one code editor (CodeMirror 6 with its YAML language, ADR 0027), labelled "YAML of `<path>`":

- Syntax colours for keys, strings, numbers, literals, comments and directives, from the `--code-*` tokens of each theme; line numbers, the active line, folding, bracket matching and highlighting of the selected word elsewhere.
- **Find and replace** (`Ctrl+F`, or `Ctrl+H` with the replace row open): a small panel at the top right, over the text. It shows the count ("2 of 5", "5 found" while no match is selected, "No matches"), and has **Match case**, **Whole word** and **Regular expression** in the field, then **Previous match** (`Shift+Enter`), **Next match** (`Enter`), **Select all matches** (`Alt+Enter`) and close (`Esc`). The arrow at its left opens **Replace this match** (`Enter`) and **Replace all**; a read-only editor has no replace. In an editor narrower than 560px the panel takes a strip above the text instead of covering it.
- Multiple cursors, undo and redo.
- The keys are Notepad++'s where editors differ. `Enter` starts the next line where the current one starts, with no guess from the YAML nesting. `Tab` puts spaces at the cursor up to the next stop of two, or indents a selection; `Shift+Tab` outdents. `Ctrl+D` duplicates, `Ctrl+L` deletes the line, `Ctrl+Shift+Up` and `Down` move it, `Ctrl+Q` toggles a comment, `Ctrl+K` and `Ctrl+Shift+K` comment and uncomment, `Alt+0` and `Shift+Alt+0` fold and unfold all. **Keyboard shortcuts** above the editor opens the list of every key, `/shortcuts`, in a new tab.
- Column selection with `Alt+Shift` and the arrow keys, a drag or a click, for typing on several lines at once. **Show whitespace** draws spaces and tabs, and guides mark each indent level.
- **Text size:** the minus, size and plus controls at the top left, `Ctrl` with `+`, `-` or `0`, or `Ctrl` and the mouse wheel, from 9 to 24px. The browser remembers it. A status bar under the text shows the line, the column, the number of cursors and how much is selected.
- Lint marks in the gutter and under the text: the YAML parser's errors and warnings as the text changes, and the server's diagnostics after **Validate**.
- In the pipeline editor (not the Templates editor), schema-aware completion of keys, step kinds, task names and a task's inputs, from [GET /api/pipeline-schema](api/rest.md#get-apipipeline-schema) and [GET /api/tasks](api/rest.md#get-apitasks); hovering a key shows its one-line doc or, when the key is refused there, why, and hovering a task input or a template's parameter shows its type, whether it is required, its default and its allowed values.
- **Template parameters** (pipeline editor): press Enter after `parameters:` under a `- template:` line or in `extends`, and a list opens with **Fill in all parameters** (the optional ones with their defaults, the required ones blank, `Tab` goes to the next blank), **Fill in required parameters**, and each parameter by name. Parameters already there are left out. `Ctrl+Space` opens the list again, also next to `template:`. The parameters come from the [check](api/rest.md#post-apiprojectsppipeline-checks) that runs a moment after typing stops, so they need `pipelines.edit` or `pipelines.create` and a template the check can read; a template in the pipeline's own repository is not read. A default that holds `${{ }}` is not filled in: the template evaluates it.
- `Shift+Alt+F` formats, `Ctrl+S` opens the save dialog when there is something to save. Read-only without the edit permission.
- **Full screen:** an icon button above the editor (top right, beside the **Show whitespace** and **Keyboard shortcuts** icons) lifts it to cover the whole viewport for a roomier edit, as the AWS Lambda editor does; the same toggle, or `Esc`, returns it to the page. The Save and Discard dialogs still open over it.
- It lives in an open shadow root, where it styles itself with constructed style sheets, so the Content-Security-Policy stays `style-src 'self'`.

### Queue dialog

A dialog, "Run `<pipeline>`".

1. **Branch.** A picker of the repository's live branches, from [`GET /api/projects/{p}/pipelines/{id}/ref-branches`](api/rest.md#get-apiprojectsppipelinesidref-branches), defaulting to the pipeline's default branch. When that host list cannot be read the control falls back to a free-text field that takes a short name or a full `refs/heads/` ref.
2. **Runtime parameters.** The form loads the parameters that the root file declares at the head of that branch from [`GET /api/projects/{p}/pipelines/{id}/parameters?branch=`](api/rest.md#get-apiprojectsppipelinesidparameters), when the dialog opens and again when the branch changes, never per keystroke, because each load fetches from the git host. The call needs `runs.queue`. A `422` lists its diagnostics under the branch. One field per parameter, labelled with `displayName`:

   | Parameter | Field |
   |---|---|
   | Has `values` | Select list |
   | `string` | Text field |
   | `number` | Number field |
   | `boolean` | Checkbox |
   | `stringList` | List of text values |
   | `object` and the step, job, deployment and stage types | YAML text area. Only the server validates it. |

   A parameter with no `default` is required ([yaml-reference.md](yaml-reference.md)). The field is not marked `required` in HTML, so an empty one reaches the server, whose `422` names it. An empty field is left out of the request, so the server applies the default.

3. **Variables.** Name and value rows. The dialog says: "A variable with the same name in the YAML wins over this value." ([variables.md](variables.md#queue-time-and-pipeline-settings-variables))
4. **Queue run** calls `POST /api/projects/{p}/pipelines/{id}/runs`.
   - `201`: go to the run page.
   - `422`: list the diagnostics in the dialog and keep the user's input.

## 6. Run

Route `/runs/{id}`. Permission: `runs.view` in the run's project; under Own scope, a run the user requested or of a pipeline they own. Data, read together when the page opens and each time the run's event stream says it changed, with a slower poll as the backstop ([Refresh](#refresh)): `GET /api/runs/{id}` (run, pinned resources, repositories, plan), `GET /api/runs/{id}/timeline?attempts=all` (always, so an earlier stage attempt's jobs and logs stay reachable even when only a stage, not the whole run, was rerun), `GET /api/runs/{id}/leases` and, for a user with `approvals.view`, every page of `GET /api/approvals?runId={id}`.

### Header

When the run has pending approvals, a banner sits above the header ([section 7](#7-approvals-on-the-run-page)). Above the title stands the project switcher ([section 1](#1-layout-and-navigation)). The header starts with a back arrow, "Back to `<pipeline>`", to the pipeline's page, then shows the status lamp, the title "#number • commit message" ([Run titles](#run-titles)), the pipeline's name as a link, the status, **Attempt N** when the run was rerun (`attempt` above 1; the Summary card's duration then times that attempt, from `attemptStartedAt`), and for a redeploy "Redeploy of `<run title>`" as a link to the source run. At the right sit **Run new** and an overflow menu, "More actions for this run".

| Action | Shown when | Permission | Calls |
|---|---|---|---|
| **Run new** (primary) | The pipeline is known | `runs.queue` | The queue dialog, filled with this run's branch and the parameters the branch still declares. Disabled, with the tooltip "The pipeline is disabled. Resume it to run it.", while the pipeline is disabled |
| **Cancel** (overflow) | The run is not final | `runs.cancel` | `POST /api/runs/{id}/cancel` |
| **Edit pipeline** (overflow) | Always | `pipelines.edit` | Opens the run's pipeline in the YAML editor (`/p/{project}/pipelines/{id}/edit`). The run page has no Redeploy: repeat a deploy with **Rerun** on its stage card (same run, new attempt) ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#part-2-deploying-an-earlier-build-again)) |
| **Retain** (overflow) | The run is completed and the user holds no pin on it | `runs.retain` | `POST /api/runs/{id}/leases`, toast "Run retained" |
| **Release my pin** (overflow) | The user holds a pin they may release | `runs.retain` | `DELETE /api/runs/{id}/leases/{leaseId}`, toast "Pin released" |
| **Delete** (overflow) | Always | `runs.delete` | The [run delete dialog](#run-delete); after the delete the page opens the pipeline's page |

<a id="run-delete"></a>**Run delete dialog.** It reads `GET /api/runs/{id}/delete-preview` first, then shows the danger dialog "Delete run #`<number>`" ([Danger delete](#danger-delete), with no name to type). It lists what is lost: the run's logs, test results and N artifacts with their size; the environments that lose this deployment from their history, and, where it is the current deployment, that the environment shows the previous one; and the downstream runs that can no longer rerun with its artifacts. Then "This cannot be undone." An unfinished run (cancel it or wait), a pin (release it first; View retention leases shows who holds it), redeploy runs made from it (delete those first), runs of other pipelines that still read its artifacts (wait, or delete their redeploy runs first) and a run that has just finished (try again in a moment) block it with a warning box, and the red **Delete run** button stays disabled. **Delete run** calls `DELETE /api/runs/{id}` and toasts "Run #`<number>` deleted". The number is never used again.

Cancel acts at once, without a confirmation dialog. A `409` shows under the header. The permission is judged in the run's own `project`. A rerun is not in the header: it is on the stage cards ([Stage cards](#stage-cards-and-rerun)).

### Retention banner and leases

Under the header, when the run is kept by at least one lease, an info bar shows the first lease by priority ([api/rest.md](api/rest.md#get-apirunsidleases)): for example "Retained by Alice Developer", "Deployed to production", or "One of the 10 newest successful runs of orders-api". With more than one lease it ends ", and N other leases". **View retention leases** opens a dialog that lists every lease with its label, its kind (Pin, Environment, Kept release, Redeploy, Resource or Recent runs), for a pin who made it and when, and its note, and for a lease held by another run a link, "Open run #N". A pin the user may release has a **Release** button. A finished run that the user holds no pin on, with `runs.retain`, shows a note field ("Optional, up to 200 characters. Say why the run is kept.") and **Retain**. The dialog ends with the sentence "Artifacts are pruned N days after a run unless a lease holds it" (N is `retentionDays` from the leases route), and a run with no lease reads "No lease holds this run. Its artifacts follow the pruning period." The same dialog opens from the row menus of the pipeline lists. The rules behind the leases are in [artifacts-and-redeploy.md](artifacts-and-redeploy.md#retention-leases).

### Tabs

Three tabs, **Summary** (default), **Tests** (since the fifth Tier 2 batch, [below](#tests)) and **Environments**. Work items have no tab ([section 17](#17-not-in-v1)).

**Environments** is a table of the run's deployment jobs, in timeline order: the environment (a link when the user holds `environments.view`), stage, job, result, agent or targets, when it started and how long it took. A **Current** chip marks a successful deployment that is the environment's newest of this pipeline (from `GET /api/projects/{p}/deployments/current`). A run with no deployment job reads "This run has no deployment job, so it deployed to no environment." Below 640px each row stacks its cells under their column names.

### Summary

- **Summary card.** The trigger's label with the requester's avatar and name ("Manually run by `<avatar>` `<name>`", from `reason` and `requestedFor`), then when the run was queued or started, how long it took in total, and the branch with the short sha, and under them where that time went: Running, Waiting for an agent, Waiting for approval and Other ([Durations](#durations-ran-and-waited)). Two buttons: **View change** opens a dialog with the commit's subject and body, author, short sha with a copy button, parent, and up to 200 changed files with the number the commit changed (from `GET /api/runs/{id}/change`, read from the server's mirror; when the mirror no longer holds the commit the dialog says so calmly and the run is not affected), and **Parameters** opens a dialog with the parameters the run was queued with ("This run was queued without parameters." when there are none; queue-time variables are never shown). Under them two cells: **Repositories** (the count, the first two names and "+N", and a link "See Resources card for details" that scrolls to the Repositories table) and **Related**, "N published", which opens a dialog of the run's artifacts (name, stage, size, SHA-256 and a "Pruned" tag), or "Nothing published". Each artifact that is not pruned has a **Download** link (aria-label "Download <name>"): it points at `GET /api/runs/{id}/artifacts/{name}/download`, which redirects to a presigned URL of the bucket, so the browser downloads straight from the bucket and saves a single file under its own name (`dev-build.zip`) and a folder as `<name>.tar.gz`. The route needs `runs.view`, which opening the run already took.
- **Errors:** compile diagnostics as `file:line:col message`, and every error issue in the timeline as `stage > job > step: message`, without the implicit stage and job names of a pipeline that declares none. An issue carries no log position (its `lineNumber` is a line of a source file), so its link opens the step's log at the first `##[error]` line that contains the issue message, else at the step's first `##[error]` line, else at its last line. An issue on a job instance, which no step reported, has no link.
- **Stages** and **Jobs**, two sub-tabs of one card: the stage cards and the jobs view, below. A link with a `#step=` anchor or a `?stage=` name opens Jobs. A reload keeps the tab, the sub-tab and the step the user opened (`usePageState` in `hooks.js`, in the browser's history entry); leaving the run page forgets them.
- **Repositories:** a table with the columns Resource name (the alias, `self` first), Repository (the path, with the connection's name under it), Branch/Tag, Version (the sha, 10 characters, with a copy button; the full sha on hover) and Related ("None" for a repository, or for a pipeline resource the run it was resolved from). Pipeline resources are in the same table. Below 640px each row stacks its cells under their column names.
- **Git status:** shown when the run reports status, from `gitStatus` on [`GET /api/runs/{id}`](api/rest.md#get-apirunsid). One line: the check name `minzo/<statusName>`, the state last posted, and the delivery state: delivered, pending, or failed with the host's error. See [git-hosts.md](git-hosts.md#5-status-reporting). The page reads the run again every 30 to 60 s once it is final, so a delivery after the run ends shows at the next read (open item 18.5).

### Tests

The test runs and coverage summaries that the run's steps published with `TestResultsPublish@1`, `CoveragePublish@1`, `TestPlatformRun@1` or the build tasks' test publishing, from [`GET /api/runs/{id}/tests`](api/rest.md#get-apirunsidtests), read every 3 s until the run is final and then once. Permission: the run page's, `runs.view`, as for the logs.

- **Test summary:** Total tests, Passed, Failed (in the bad colour when above 0), Skipped, Pass rate (passed out of passed and failed, one decimal, never rounded up to 100%; "-" when no test ran) and Run time, summed over every test run of every attempt.
- **Test runs:** a table of the test runs, the failed ones first: a Failed or Passed chip and the title, with the format, platform, configuration and the artifact that holds the result files under it; the job ("Stage > job (leg)", and ", attempt N" after a rerun); passed, failed and skipped counts; duration. A failed run has a **Show N failed tests** button (`aria-expanded`) that opens a row below it with its failed cases, read from [`GET /api/runs/{id}/tests/{testRunId}`](api/rest.md#get-apirunsidteststestrunid). Each case is a disclosure (`<details>`) whose summary is the test's name, class and duration, and which opens to its message and stack trace. When the run kept fewer cases than failed, a line reads "Showing the first N of M failed tests." (TD-161).
- **Code coverage:** a table of the coverage summaries per job: format, lines and branches as a percentage with "covered of total" under it, and the number of reports with the artifact that holds them. No HTML report is built (TD-159).
- A run with neither reads "No step of this run published test results or coverage. TestResultsPublish@1, CoveragePublish@1 and TestPlatformRun@1 publish them here." While the run is not final it reads "No test results yet. They show here as the steps that publish them finish."
- A run with more than 1,000 test runs says that only the first 1,000 are shown. Results go with the job's logs when log retention purges them.

### Stage cards and rerun

Drawn from the plan's stages and their dependencies: cards left to right in `dependsOn` columns, each 250px wide, joined by a 3px line from each dependency's card: blue into the running stage, red into a stage that failed, green into any other stage that was reached, and dashed grey into one that was not. Below 640px the columns stack and the line runs down the left edge ([section 19](#19-visual-design)). Every card starts collapsed. A card shows:

- the stage's lamp and name, and a chevron button that expands it ("Expand stage", "Collapse stage"). The name is a button (aria-label "Open jobs of stage <name>") that switches to the Jobs tab with the stage's first job selected and its log open, as a job in the expanded list does; a stage with no job to open shows the name as text;
- its progress line, "n jobs completed", "n of m jobs completed", "Failed", "Canceled", "Skipped" or "Waiting for approval", "Waiting for lock", "Waiting for manual start", or "Waiting for an agent" while no running job of the stage has one, with the time its jobs really ran ([Durations](#durations-ran-and-waited));
- while it waits, a "Waiting" badge with "n check(s) in progress", where n counts its pending approvals and a wait for the environment lock, and a **Review approval** link for an approval the user can decide;
- **Attempt n of m**, once the stage ran more than once;
- "1 artifact" or "n artifacts" that its jobs published;
- "n checks passed", once a job of the stage started and the stage's environments hold checks (`checks` on the timeline: the checks configured now);
- "n of m approved" when the stage had approvals;
- for a skipped stage, a reason only when the timeline carries one: the first issue of the stage's job instances, for example "approval expired" ([open item 18.4](#18-open-items)).

An expanded card lists its jobs, each with status, label and duration; a job opens its log in the Jobs view. A stage that waits for a manual start shows "Waiting for manual start", with no action ([section 2](#status-labels)). A stage that ran more than once shows "Attempt n of m" and describes its newest attempt; to read an earlier attempt's jobs and logs, use the attempt dropdown in the Jobs view ([Jobs view](#jobs-view-and-log-pane)). `/runs/{id}?stage=<name>`, the link of a lamp in a runs list's stage strip, opens the Jobs view with that stage's first job selected; in the Stages view its card is expanded, outlined in ink, and scrolled into view. The card's "n of m approved" and "n checks in progress" count the approvals asked for the attempt it shows (`stageAttempt`).

Under the jobs an expanded card shows the rerun buttons, by this rule:

| Stage | Buttons |
|---|---|
| Passed (`Succeeded`, `SucceededWithIssues`), and another stage depends on it | **Rerun just this stage**, with an arrow that opens **Rerun all jobs** |
| Passed, and no stage depends on it (the last stage) | **Rerun Stage** |
| `Failed` or `Canceled` | **Rerun failed jobs** (only when a job failed or was canceled) and **Rerun all jobs** |
| `Skipped`, not finished, or an earlier attempt | None |

A stage whose inputs retention removed (`rerunBlocked` in the timeline: a stage it reads from lost its logs, variables or artifacts) shows the same buttons disabled, with the reason as their tooltip, and no arrow menu; the server refuses such a rerun with `409 inputs_gone` (TD-118).

The buttons need `runs.rerun`, a completed run and a completed stage ([api/rest.md](api/rest.md#post-apirunsidstagesnamererun)). A button opens a confirmation, "`<button>`?": it says what runs again ("Run this stage again with all of its jobs.", "Run every job of this stage again.", or "Run the failed jobs of this stage again. Jobs that succeeded keep their result."), that "The run reopens as a new attempt, and the earlier attempt stays in its history", and, for a stage that deploys, "Approval and lock checks of the environment run again. It deploys to `<environment>`." ([environments-and-approvals.md](environments-and-approvals.md#reruns)). The dialog's button, which repeats the name of the button that opened it, calls `POST /api/runs/{id}/stages/{name}/rerun` with `stage`, `failed` or `all`. On `202` a toast says "Rerunning `<stage>` as attempt n", the run reopens, and the page reads it again at once. A refusal (`409`, such as `rerun_in_progress` or `no_failed_jobs`) closes the dialog and shows the server's message as a toast, because the run has most likely moved on; a network or server error keeps the dialog for a retry. Skipped stages that depend on the rerun stage get a new attempt with it, so the run carries on.

### Jobs view and log pane

The **Jobs** sub-tab is a workbench of two panes: the list on the left, the dark log pane on the right. The bar between them changes their widths: drag it, or focus it and press the left and right arrow keys; a double click puts the first width back. Neither pane can be dragged away, and the browser keeps the width (`ci.jobsWidth` in local storage). The detailed job log it shows is written by the agent ([logging-commands.md](logging-commands.md#standard-step-output)).

**List.** A back arrow to the stage cards, the title "Jobs in run #`<build number>`" with the pipeline's name under it, then each stage's jobs (a stage line with its lamp when the run has more than one stage). A job row has a chevron that expands it and opens its steps: lamp, name and duration. A job whose dispatch no agent has claimed yet shows the queued lamp, not the running one. A job's duration is the time its agents ran it, so time spent waiting for an agent is not in it ([Durations](#durations-ran-and-waited)); a step that took under a second reads "<1 s". The `Initialize job` and `Finalize job` steps, and a container job's `Initialize containers` step, are shown muted. A job with several dispatches (a deployment with batches or outcome hooks) keeps its dispatch grid: one block per batch with one row per target and its dispatches ([deployment-strategies.md](deployment-strategies.md)); batches skipped by the halt rule show as skipped. A stage that ran more than once shows an attempt dropdown ("Attempt n, `<status>`") in its stage line; picking an attempt lists that attempt's jobs and opens its first log, since every attempt keeps its own dispatches and logs (`withAttempt` in `lib/run.js`, ADR 0026). The arrow keys move between the rows, and **Enter** opens the focused row. While the run is not final, the list follows the timeline as the page reads it again ([Refresh](#refresh)) and the open dispatch's stream.

**Pane for a job.** The header lamp and name, then numbered lines for the job's header, from the claim's snapshot ([api/rest.md](api/rest.md#get-apirunsidtimeline)): Pool, Image, Agent, OS, Started, Duration and **Waited for an agent** (from the dispatch's queue time to its first step), leaving out what is unknown. While the dispatch is queued, the pane opens with why it waits, from the timeline's `wait` ([api/rest.md](api/rest.md#get-apirunsidtimeline)): the pinned agent it waits for, a pool with no enabled or no online agent, all online agents busy, or no idle agent that meets the job's demands; then one line per busy agent with what it runs ("vm-1 is running lg-sip-web #20261209.7", or "a job of another project" for a run the user's project does not own) and the number of jobs ahead in the queue; then the job's issues (a step's issue links to its step) and "N artifacts produced", which goes back to the stage cards.

**Pane for a step.** The header has the step's lamp and name, a search button, **View raw log**, **View task inputs** and a "Log actions" menu. Below it come the step's errors and warnings, then its lines with their line numbers in a gutter, in the code face; `##[command]` lines are blue, `##[warning]` and `##[error]` lines are marked, a tool's own output that reads as an error or a warning (`error NU1903:`, `warning CS0168:`, `Error:`, `fatal:`, an upper-case `ERROR` or `WARN`, `npm ERR!`, `Failed to ...`) is marked more lightly in the same colour, section and group lines are bold, and a line the agent wrote at the line cap ("the log ends here") is dim and italic ([section 19](#rail-tooltips-stage-cards-and-the-log-pane)). Lines are only ever read as text. Terminal colour and control codes (ANSI CSI and OSC sequences, such as a test runner's colours) are removed before a line is shown or searched; **View raw log** keeps the bytes as written.

- **Groups.** `##[group]` and `##[endgroup]` fold the lines between them, nested to 4 deep, with a disclosure arrow on the header and the number of lines when it is closed. A group with more than 15 lines starts closed, every group of the `Initialize job` step starts closed, and a running step keeps its newest group open ([logging-commands.md](logging-commands.md#groups)). **Expand all groups** and **Collapse all groups** are in the menu. Search and a link to a line open the groups around the line.
- **Search.** The search button (or `/` while the pane is on screen and no field or dialog has the keys) opens a bar with the count ("2 of 5"), **Previous match**, **Next match** and close; **Enter** goes to the next hit, **Shift+Enter** to the previous, **Escape** closes the bar. Hits are marked in the lines. While every line of the step is loaded, the search runs in the browser; for a step whose lines are only partly loaded it asks the server, `GET /api/dispatches/{id}/logs?step=N&q=text` (the first 200 hits), and loads lines as it goes to a hit.
- **View raw log** opens the step as text in a new tab (a link with `target="_blank"` and `rel="noopener"`), so a `401` or `404` answer never replaces the page: `GET /api/dispatches/{id}/logs?format=raw&step=N`, with `&ts=1` when timestamps are shown. **Download log** in the menu is the same file.
- **View task inputs** opens a dialog with the step's resolved inputs as a table, "Secret values show as ***." It is disabled for a step with none, such as the standard steps and a step run by an older agent.
- **Menu:** **Copy link** (to the step), **Show timestamps** or **Hide timestamps** (the time of each line), **Wrap lines** or **Do not wrap lines**, **Expand all groups**, **Collapse all groups**, **Download log**. Timestamps, wrapping and the groups hold for every step of the run, and a group opened or closed by hand stays so in its step. All of it lasts until the user leaves the run page, also over a reload.
- **Anchors.** `#step=3&line=20` opens step 3 and scrolls to line 20, marked; the line numbers are buttons that copy the link to their line (`#step=3&line=20`, with `&dispatch=N` added when the run has more than one dispatch). A link with an anchor opens the Jobs view. The line buttons are out of the tab order, except the marked line's; the menu's **Copy link** is the keyboard's way (TD-138).
- **Following.** The pane stays at the end while the reader is at the end and the step runs. Scrolling up lets go, and **Jump to latest** takes the pane back.

**Reading the log.** A dispatch that was completed when the view opened is read one step at a time, `GET /api/dispatches/{id}/logs?step=N&limit=1000`, with **Load more lines** for the next page. Any other dispatch streams over SSE, `GET /api/dispatches/{id}/logs?stream=1` ([api/rest.md](api/rest.md#get-apidispatchesidlogsstream1-sse)), every step at once, and the stream's `step` events update the list.

- **Dropped stream.** When the connection drops, for example at the stream's 5-minute lifetime or while the server restarts, the browser's own reconnect resumes with `Last-Event-ID`. When the browser gives up, because the stream answered anything but `200` (a `503`, a `404`), the viewer calls `GET /api/me` (a `401` goes to Login), then `GET /api/dispatches/{id}/logs?limit=1`. Unless that call finds the log lost (below), the viewer waits 5 s and opens a new stream with `?after=<last id>`. No line shows twice and none is skipped. "Reconnecting" shows while it waits.
- **Lost log.** When that `?limit=1` call answers `404`, or `403` with any code but `password_change_required`, the log is gone, for example because the dispatch was deleted. The viewer stops asking and shows "This log is not available" above any lines already received, in place of the empty-log line. A `403 password_change_required` shows the **Choose a password** form and the viewer keeps retrying.
- **Long logs.** While streaming, the viewer keeps the newest 10,000 lines of a step and, once it drops any, says "Showing the newest 10,000 lines" (TD-90). A finished step read page by page keeps the newest 10,000 loaded lines in the same way and says that earlier lines were dropped.
- **Empty log:** "Waiting for output" while the dispatch runs, "This step produced no output" when it is final, and "This step did not run" when the step was skipped.
- Lines arrive already masked. The UI never unmasks them, and shows each as text, never as HTML.

**Keys.** In the list, the arrow keys and **Enter**; in the pane, `/` opens search and **Escape** closes it; in a menu or dialog, the keys of [section 2](#2-rules-for-every-screen).

**At 360px** the list and the pane are two screens. The list fills the width; choosing a step opens the pane full screen, with a back button ("Back to jobs") in its header; **View raw log** is hidden (**Download log** in the menu is the same file) and **View task inputs** is in the menu only; the line gutter is 3 digits wide at least and long lines wrap.

## 7. Approvals on the run page

There is no Approvals menu or inbox: since M14b approvals are decided on the run they hold up. An old `/approvals` link opens the Dashboard, whose [Waiting for your review](#waiting-for-your-review) panel lists every approval the user can decide and links to its run. Permission to view: `approvals.view` in the run's project (Own: the user requested the run, or is named in the approval's approver list or holds a role it names). Permission to decide: `approvals.decide` plus the approval rules ([environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve)). The whole flow is in [environments-and-approvals.md](environments-and-approvals.md#7-the-approve-ui-flow).

- **Banner.** When the run has pending approvals the user can see, a banner at the top of the run page says "n approval(s) need(s) your review before this run can continue to `<environment>`" when at least one has `canApprove: true`, with a **Review** button; otherwise "Waiting for n approval(s) before `<environment>`", with no button. Several environments are joined with "and"; a manual approval names its stage.
- **Review panel.** **Review** opens a side panel, "Waiting for review". It groups the run's pending approvals by environment (a manual approval by its job). Each shows "Approval", the environment as a link to its page, "Waiting for approval" with the progress "n of m", the stage and the expiry, and the check's instructions. When the user can decide it, a comment box ("Optional to approve, needed to reject. The audit log keeps it."), **Reject** and **Approve** follow; otherwise `cannotApproveReason` becomes a sentence:

  | `cannotApproveReason` | Sentence |
  |---|---|
  | `requester` | You requested this run. |
  | `no_permission` | You do not have permission to approve releases in this project. |
  | `not_approver` | You are not one of the approvers for this approval. |
  | `already_decided` | You already decided on this approval. |
  | `not_pending` | This approval is no longer pending. |

- **Decided.** Below the pending ones the panel lists this run's decided approvals (approved, rejected, expired, canceled), each with every decision's user, time and comment.
- **After a decision** a toast confirms it. A refused decision (`403`, `404` or `409`, for example because another approver decided first) keeps the panel open with the server's message. Either way the run polls again at once.
- **Reruns.** A rerun of a stage that deploys asks for approval again ([environments-and-approvals.md](environments-and-approvals.md#reruns)). The panel lists the approvals of every attempt of the run's stages, and the stage cards count them. It does not show the attempt number of an approval, although `GET /api/approvals` carries it as `stageAttempt`.
- **Data:** `GET /api/approvals?runId={id}` for every status with `decisions` ([api/rest.md](api/rest.md#get-apiapprovals)); `POST /api/approvals/{id}/approve` and `/reject` with `{comment}`.

## 8. Environments

### List

Route `/p/{project}/environments`. Permission: `environments.view`.

- **Table:** name (opening the environment page); last deployment, as the latest deployment's result lamp and label with "`<build number>` on `<pipeline>`", or "Never deployed"; when it was deployed; and the number of resources. A search box filters by name. A caller with `environments.delete` also gets a per-row overflow menu with **Delete**.
- **Data:** every page of `GET /api/environments?project={p}`, whose items carry `lastDeployment` ([api/rest.md](api/rest.md#get-apienvironments)), polled every 15 s (TD-95).

| Action | Permission | Calls |
|---|---|---|
| **New environment** (dialog: name) | `environments.create` | `POST /api/environments`. A `409` means the name exists in the project, in any case. |
| **Delete** (row overflow) | `environments.delete` | `DELETE /api/environments/{id}`. An environment with resources opens the danger dialog that asks for its name and sends `?force=true` to detach them; an empty one gets a plain confirm. The server refuses an environment with a live deployment or approval history, whose `409` message the dialog shows ([api/rest.md](api/rest.md#delete-apienvironmentsid)). |

### Environment page

Route `/p/{project}/environments/{id}`. A back arrow to the list, the environment's name and the tabs **Deployments** (default), **Approvals and checks** and **Resources**, plus **Settings** for a caller with `environments.edit`.

**Deployments.** Two sections. **Current version** has one row per pipeline that has deployed here: the live build (linking to the run, with "Redeploy of" for a redeploy and the "Mixed" line of a VM environment), the commit and branch, the artifacts, who approved, and when it finished. The page has no **Roll back** since 2026-12-09 (ADR 0039): to go back to an earlier version, open its run and rerun the deploy stage ([Stage cards](#stage-cards-and-rerun)). **Timeline** lists every deployment job that targeted this environment, newest first, 50 at a time with **Load more**: result, run (build number with the commit message, linking to the run; "Redeploy of run N" for a redeploy), pipeline, stage and job, requester, who approved, commit, artifacts, when it started and its duration. A rerun of a stage that deploys adds a deployment, so a run can appear more than once; the row does not show its attempt number, although the API carries `attempt`. Under Own scope both sections list only the user's own runs. Empty states: "Nothing is live in `<environment>` yet..." and "No deployments yet. A run deploys here when one of its deployment jobs names `<environment>`." Data: [`GET /api/environments/{id}/current`](api/rest.md#get-apienvironmentsidcurrent) and [`GET /api/environments/{id}/deployments`](api/rest.md#get-apienvironmentsiddeployments) (ADR 0038).

**Approvals and checks.** Data: `GET /api/environments/{id}/checks`. A "Check execution order" table:

| Column | Shows |
|---|---|
| Order | 1, 2, … in the order the checks run |
| Display name | Approval, Branch control, Required template or Exclusive lock |
| Type | "Approval" for an approval, "Check" for the others |
| Timeout | An approval's timeout; a dash otherwise |
| Details | An approval: the initials of each approver user and role, at most four, then "+N", with the full names for screen readers. Branch control: the allowed branches. Required template: the repository and paths. Exclusive lock: nothing. |

- **Add new** (`environments.checks.edit`) offers each kind the environment does not have yet, because one check per kind is the rule. Each row has **Edit**, and **Move up**, **Move down** and **Delete** in its overflow menu. Users without the permission see the table read-only. This includes Release Managers: the people who pass a gate cannot move it ([rbac.md](rbac.md#permission-matrix)). Under Own scope the edits apply to environments the user created.
- **Editor:** a dialog per kind, with the fields from [environments-and-approvals.md](environments-and-approvals.md#3-checks):

  | Kind | Fields |
  |---|---|
  | `branch_control` | Allowed branches, one per line, and **Browse branches** under it |
  | `required_template` | Repository, paths, refs |
  | `approval` | Approver roles and approver users (searchable multi-selects of the roles and users), minimum approvals, "The person who requested the run may approve it", timeout in minutes, instructions |
  | `exclusive_lock` | None. Its config is `{}`. |

- **Browse branches** (`branch_control`) finds correct ref names instead of remembering them: it opens a connection picker, then the repositories of the chosen connection ([`GET /api/environments/{id}/repositories`](api/rest.md#get-apienvironmentsidrepositories)), then that repository's branches as checkboxes ([`POST /api/environments/{id}/branches`](api/rest.md#post-apienvironmentsidbranches)), and **Add selected** writes them into the textarea as `refs/heads/<name>`. Nothing loads until Browse branches is pressed, and each list is read only when the user chooses the thing above it, since both reach the git host. The textarea stays the source of truth and the stored config does not change: the check is per environment, while a repository belongs to a pipeline, so the picker binds the check to nothing and a glob such as `refs/heads/release/*` is typed. A branch already in the list is checked and cannot be picked again, the focus returns to the textarea after a pick is added, and a failed call keeps a **Retry** of its own beside the typed list, which it never touches. Only a connection of a kind with a repository list API can be browsed; where the project has none, the picker says so and the textarea is the whole editor.
- **Every save posts the whole ordered list:** `POST /api/environments/{id}/checks`. A `422` shows the message in the dialog, without the server's `check N (kind):` prefix; an unknown approver role is one.

**Resources.** Data: `GET /api/environments/{id}/resources`, polled every 15 s. A row is an agent or a pool. Each row has **History**, for every viewer, which opens a dialog with the deployments that reached that resource (its lifecycle dispatches, newest first, with result, run, who approved, commit and duration; [`GET /api/environments/{id}/resources/{resourceId}/deployments`](api/rest.md#get-apienvironmentsidresourcesresourceiddeployments)), and, with `environments.resources.edit`, **Remove** and, on an agent's row only, **Edit tags**.

- Table: name, resource type (**Virtual machine** for an agent, **Pool** for a pool; in YAML `resourceType: virtualMachine` and `pool`), agent status, enabled, tags. A pool row shows "N agents, M online" ("No agents" when empty) in place of the status and enabled cells.
- An agent joins by registering with `--environment` ([agents.md](agents.md)); a whole pool joins with **Add pool**. The empty state names both ways.
- **Pool agents.** A pool row's name opens the dialog "Agents of `<pool>`": each agent's name, status, enabled flag and tags, by name, from [`GET /api/environments/{id}/resources/{resourceId}/agents`](api/rest.md#get-apienvironmentsidresourcesresourceidagents). It is read only: a line above the table says that tags are set on each agent's machine, when it registers.

| Action | Permission | Calls |
|---|---|---|
| **Add pool** (dialog: one or more pools not yet a resource here; each becomes a resource with its own row and history). The dialog says that fork runs can no longer use these pools' agents, and, when every pool is here already, says that instead of an empty list. | `environments.resources.edit` and `environments.pools.add` | `POST /api/environments/{id}/resources` with `{poolId}`, once per pool. A `409` means the pool is already here, its name is taken or its agents are resources here: the pools before it are added, and it and those after it stay picked. |
| **Edit tags** (on an agent's row; they apply to `virtualMachine` targets in this environment) | `environments.resources.edit` | `PATCH /api/environments/{id}/resources/{resourceId}` |
| **Remove** (overflow). The confirmation says the agent stays in its pool; for a pool row, that the agents stay in the pool and keep their tags. | `environments.resources.edit` | `DELETE /api/environments/{id}/resources/{resourceId}` |

**Settings** (shown with `environments.edit`). A **Retention** panel with one field, **Keep releases**: how many of the newest passing releases to this environment keep their run history and artifacts past the time limit (ADR 0061). Empty inherits the production default (the project or global **Production environments keep**, else 1); `0` keeps nothing beyond the other leases. Saving sends [`PATCH /api/environments/{id}`](api/rest.md#patch-apienvironmentsid) with `keepReleases` (a number, or `null` to inherit). The environment's keep count comes from the project environments list, which the page already reads.

## 9. Pools and agents

Two pages share one strip of two links above them and one sidebar item, **Pools and agents**, which is current on either page. **Agents** at `/agents` is the default, or `/agents?pool=<name>` for one pool; **Pools** is at `/pools`. A tab shows only when its view permission is held (`agents.view`, `pools.view`), and the sidebar item opens `/pools` for a user who cannot view agents. A direct visit without the permission shows the server's refusal as before.

**Pools** (`/pools`). Data: `GET /api/pools`. A pool's name opens its dialog with two tabs: **Info** (the description and the agents by status) and **Jobs** (below, with an Agent column). **Jobs** and **Show agents** need `agents.view`, which their routes need, and are left out without it.

- Table: name, with a copy button, and its description, then the agents of the pool by status ("3 idle", "1 offline", each with its lamp; "No agents" when empty), and the projects that can use it ("All projects", their names, or "No project"). **Show agents** is a plain link to `/agents?pool=<name>`, so a middle click opens it in a new tab.
- **New pool** (`pools.create`, dialog: name and description): `POST /api/pools`. A pool cannot be renamed. A name that differs from another pool's only by case is refused (`409`).
- **Settings** (`pools.create`, the row menu "More actions for pool `<name>`"): **Projects that can use it**, All projects or a list, and **Allow normal jobs on agents that belong to an environment**, off by default, sent with `PATCH /api/pools/{id}`. The pool's dialog shows both on **Info**.
- **Update all agents** (`agents.update`, the same menu) asks every agent of the pool to update ([Agent binaries](#agent-binaries), Update dialogs).
- **Delete** (`pools.delete`, the same menu): reads `GET /api/pools/{id}/delete-preview` first. A pool with no agent, no live registration token that names it (not revoked, not expired) and no queued or running job gets the plain confirmation "Delete pool `<name>`?", which names the tokens whose only pool it is (they go with it) and says that pipelines naming it fail their jobs with "pool '`<name>`' does not exist", then `DELETE /api/pools/{id}`. A pool in use gets the danger dialog "Delete pool `<name>` and its agents" ([Danger delete](#danger-delete)): N agents are deleted and their credentials stop working; their deployment targets ("platform/production: a1, a2") are removed from their environments; the live tokens that name it lose the pool; the ones whose only pool it is are deleted (one that still owns an agent in another pool is revoked instead); pipelines that name the pool fail their jobs. **Type `<name>` to confirm** enables **Delete pool and agents**, which sends `DELETE /api/pools/{id}?force=true` with `{confirm}`. Queued or running jobs in the pool block either delete. So does being a resource of an environment: the server refuses the delete, plain or forced, with a `409` that names those environments, and the dialog shows it; remove the pool from them on each environment's Resources tab first. So does a permission the delete needs at All scope that the user lacks: `agents.delete` when it has agents, `regtokens.revoke` when tokens go with it; the dialog names it in place of the field. A preview that fails shows its error in a dialog with only Close. Audited as `pool.delete`.

**Agents** (`/agents`). Data: `GET /api/agents`, filtered by `pool` and `status`. Under Own scope only the agents registered by a registration token the user created.

- **Toolbar:** search by name, hostname or IP address, a pool select, and status tabs (All, Idle, Busy, Offline, Disabled).
- **Table:** name with hostname, IP address (`Agent.IPAddress`, when the agent reports it), OS and architecture under it, status, pool, agent version, an **Update** column (a chip, Available, Pending, Updating, Rolling back or Failed, or "Current"; a finished update shows Current until a newer version is there; and with `agents.update` an **Update** button on an agent with a newer build available and no update pending or running, which asks at once, like the overflow item, without a dialog), last heartbeat (relative), environments with tags; one reached through a pool resource reads "via pool `<name>`" after its tags.
- **Status** is one of:
  - **Idle:** online, no current dispatch.
  - **Busy:** online with `currentDispatchId`.
  - **Offline:** no heartbeat for 45 s ([agents.md](agents.md)).
  - **Disabled.**
- **Empty:** the toolbar, pool select and status tabs stay in place even when the pool (or the whole fleet) has no agent, so the filters read the same whether agents exist or not. The inline empty line then reads "No agents match this search and these filters." under any active search or filter, else "No agents. An agent appears here when it registers with a registration token." beside a **Tokens** link.

**Agent detail** opens in a dialog from the agent's name, with two tabs. Its status line shows the agent's version and its update state: an **Update agent** button (with `agents.update`) when a newer build is published, "Update pending..." while one is asked for, the last error when it failed, else "Current". The button asks for confirmation, then calls `POST /api/agents/{id}/update`.

- **Info:** the system capabilities (read-only) and the user capabilities, with Save capabilities under `agents.edit`.
- **Jobs:** the jobs the agent ran or runs, newest first, from `GET /api/agents/{id}/jobs`, with **Load more** and a 10/50/100 **Rows per page** selector that starts at the user's preference, read again every 10 s. Columns: status (the status lamp), the job's name with the run's build number and pipeline under it, project, queued (relative time), waited (claimed minus queued, `<1s` when tiny, live while the job still queues) and duration (live while it runs). The job's name opens the run on that job's log (`/runs/{id}#step=1&dispatch={dispatchId}`). The pool's Jobs tab is the same table with an **Agent** column, from `GET /api/pools/{id}/jobs`. Only jobs of projects where the viewer holds `runs.view` are listed.

| Action | Permission | Calls |
|---|---|---|
| **Enable agent** or **Disable agent** (overflow) | `agents.edit` | `PATCH /api/agents/{id}` with `enabled` |
| Edit user capabilities (in the detail, one `name=value` per line) | `agents.edit` | `PATCH /api/agents/{id}` with `userCapabilities` |
| **Update agent** (overflow), or **Update all agents** on a pool | `agents.update` | Requests the server's current checksum-verified Minzo Dev build; status is pending, updating, done or failed |
| **Delete agent** (overflow). The confirmation says this also removes its environment resources and stops its secret working. | `agents.delete` | `DELETE /api/agents/{id}` |

## 10. Tokens

Route `/agents/tokens`. Permission: `regtokens.view`. One screen for every registration token, the ones an autoscaler uses included: there is no separate Robots screen since ADR 0056. Each token expires within 365 days.

The screen creates `mz_` values that register agents with `minzo-client configure --token` ([agents.md](agents.md)). A value shows once after a create or a rotate, with **Copy**; closing the dialog discards it. Allowed pools are a searchable multi-select fed by the pools list (at least one), and allowed environments a searchable multi-select of `project/environment` entries fed by the environments list; neither takes typed text. See [runbooks/rotate-registration-token-and-agent-secret.md](runbooks/rotate-registration-token-and-agent-secret.md).

- **Table:** name as a button that opens the detail (with "Auto-create", "Hold until enabled" and "Only its own agents" beneath when set), state (Active, Expired, Used up or Revoked, with **Expiring soon** beside it in `warn` when the expiry is under 14 days away), allowed pools, allowed environments, uses of max uses, last used, expiry. A search box and a state filter whose options are All states, Active, Expiring soon, Expired, Used up and Revoked. "Expiring soon" is a flag, not a state: a token carrying it is still Active, and the Active filter still shows it. Data: `GET /api/regtokens` ([api/rest.md](api/rest.md#registration-tokens)).
- **Detail** (a dialog from the name): allowed pools and environments, auto-create, hold until enabled, only its own agents, uses, last used, expiry, created by, created, rotated and revoked times, and the agents it registered (name, status, pool, registered) from `GET /api/agents?registeredBy={id}`.

| Action | Permission | Calls |
|---|---|---|
| **Create token** (dialog): name, auto-create (with new pool names the first agent may create), allowed pools, allowed environments, hold until enabled, only its own agents, max uses (empty for unlimited), expires in days (1 to 365, default 365) | `regtokens.create` | `POST /api/regtokens` |
| **Edit token** (overflow): the create dialog's fields without auto-create and without the expiry, filled in. The value and the expiry stay; agents it already registered keep their pool. | `regtokens.create`, from a signed-in session | `PUT /api/regtokens/{id}` |
| **Extend expiry** (overflow, in a dialog) | `regtokens.renew`, held by every role that holds `regtokens.revoke` at the same scope, so at Own a creator extends their own tokens | `POST /api/regtokens/{id}/renew` with `days` |
| **Rotate value** (overflow, with a confirmation). The confirmation says the old value stops at once, the new one expires in 365 days, and registered agents keep working. | `regtokens.rotate`, from a signed-in session | `POST /api/regtokens/{id}/rotate`; the new value shows once |
| **Revoke token** (overflow, with a confirmation). It cannot be brought back. | `regtokens.revoke` | `POST /api/regtokens/{id}/revoke` |
| **Delete token** (overflow, with a confirmation; on a revoked token only). It leaves the list for good and its audit entries stay. | `regtokens.revoke` | `DELETE /api/regtokens/{id}` |

An action held only at Own scope shows on the tokens the user created (the server judges the creator).

A revoked token's overflow menu holds only Delete token (with `regtokens.revoke`): nothing can be edited, extended, rotated or revoked on it. Delete is refused while an agent the token registered is still on the server, since the token names that agent's owner.

**Extend expiry** shows for a user who holds `regtokens.renew` when the token is not revoked, whether it is Active, Expired or Used up. It opens a small dialog, "Extend the expiry of `<name>`", that says the value does not change. **Renew for** is four segments, 7, 30, 90 and 365 days, with 30 selected; a segment that would not move the expiry later than it is now is unavailable, and when none is left Renew is disabled and the dialog says why. Under the segments the dialog shows the current expiry ("Expires on", or "Expired on") and the new date ("Renewed until"); for a token that has used all its registrations it adds that renewing changes the date only, so the token stays used up (TD-116). **Renew** sets the expiry to now plus the chosen days and changes nothing else: the row shows its new state and the toast names the date ("`<name>` renewed until 24 Nov 2026"). A `409`, a revoke that won the race, stays in the dialog and refreshes the list.

### Agent binaries

Routes `/agents/binaries`, `/agents/binaries/install` and `/agents/binaries/versions` (the old `/agents/downloads` paths redirect here), the last item of the Agents group. Permission: `binaries.view`, with `binaries.manage` for the upload and delete actions (its own catalogue entries since rebrand part B, split off `agents.view`/`agents.versions`, ADR 0041). Three `LinkTabs`, **Packages**, **Quick install** and **Versions**. Data: `GET /api/agent-packages` and `GET /api/agent-versions` ([api/rest.md](api/rest.md#get-apiagent-packages)).

- **Table:** one row per agent binary the server holds: name (a binary's is the short `minzo-client` or `minzo-client.exe`, which its links use too; Agent binary or Linux package beneath), platform ("Linux x64", "Windows"), version, size, the first 12 characters of the SHA-256 with a copy icon that copies all 64, **Download link** (`/download/<name>`, with a copy icon that copies the whole address), and a **Download** button (a plain `<a download>`). The install scripts (`install-agent.sh`, `install-agent.ps1`) are not listed here; the commands on the Quick install tab fetch them. A file the server does not hold is not listed; with no packages the page reads "The server has no agent packages."
- **Quick install tab:** the documented install flow for Linux (`install-agent.sh <server url>` as root) and Windows (`install-agent.ps1 -Url <server url>` in an elevated PowerShell), each in a block with **Copy**. The command passes only the server URL; the script then prompts for the pool and a registration token (read hidden), so neither is on the command line or in shell history. The server URL is the API's `serverUrl` (`MZ_PUBLIC_URL`), else the page's origin; a link opens Tokens. The tab (and its sidebar route) appears only when the server offers at least one agent binary or package to install; with install scripts alone, or nothing, it is hidden, since its commands fetch a binary the server would not have. Opened directly in that state, it says so and links to Versions.
- **Versions tab** (ADR 0058): one row per uploaded version, highest version first whatever was uploaded last (`newestFirst`), with its version, the files it holds (each by its short name, `minzo-client` or `minzo-client.exe`, and its platform, with its own **Delete** icon button, `binaries.manage`, that removes just that one platform's file; the version row goes once its last file is deleted), what the fleet does with it (`n running`, plus a **running** chip for `n updating` and a **failed** chip for `n failed`), and who uploaded it and when. A binary cannot be deleted while an agent of its own os/arch reports or has requested that version; a script or package is never held back. A line above the table says that the install scripts and the fleet update offer use the default version, or the newest when none is set. The default version carries a **Default** chip, and each row has **Set as default**, or **Clear default** on the default row (`binaries.manage`, `PUT /api/agent-versions/default`; a toast confirms which version installs now get). The unversioned download names, the Packages tab and the fleet update offer then use the default; a platform it has no file for gets the newest, and deleting the default version clears it. With exactly one version the page notes that there is nothing to roll back to. With none it reads "No agent version has been uploaded."
- **Upload version** (dialog; `binaries.manage`): a drop zone (`ui/DropZone.jsx`, shared with the secure file dialogs) with `onDragOver`/`onDrop` **and a Browse… button over a hidden `<input type="file" multiple>`**, so the upload is reachable by keyboard and announced to a screen reader rather than being drop-only. Names are parsed in the browser with the same five anchored patterns and version grammar the server uses (`lib/agentVersions.js`), so a bad name never leaves the page; the size is checked against 256 MiB for the same reason. A table of the chosen files shows each one's parsed version, size and status (`Ready`, or why its name is refused). **Upload** closes the dialog and hands the files to the [upload card](#loading). Each file is posted separately to `POST /api/agent-versions/{name}` with the file as the body, so one file's `409`, `413` or `422` is reported against its row in the card and the others still go. The list reloads as each file is in. The help text states that the version in the name is trusted until an agent checks it, that the first agent to update is what verifies a binary, and that nothing verifies the install scripts or the `.tar.gz` at all.
- **Update dialogs.** On Agents and Pools, **Update agent** / **Update all agents** gain a **Version** `Select` once more than one version is uploaded, defaulting to the version this server installs (the default version, else the newest), and the title becomes "Update or roll back...". The agent dialog offers only versions holding a binary for that agent's platform and says so when the chosen version is older. A version with failures shows its count in the option. The Agents table's update chip reads **Rolling back** instead of Updating while an agent is being moved to an older version.

## 11. Connections

Route `/p/{project}/connections`. Permission: `connections.view`.

- **Table:** name with its URL, kind, trigger mode, webhook URL with a copy icon, poll health, status health. A webhook-mode connection that no host has called shows a red "!" beside its trigger mode; a click on it opens "No webhook received" with the advice to choose `poll`. A search box filters by name or URL. Data: every page of `GET /api/connections`, kept to this project's.
- **Create and edit** (dialog; `connections.create`, and `connections.edit` for the row's **Edit**): `POST /api/connections` and `PATCH /api/connections/{id}`. The form has kind, name, URL, the auth fields for that kind, and the webhook secret. The kind choices, their labels and the note under the choice all come from [`GET /api/connection-kinds`](api/rest.md#get-apiconnection-kinds), grouped into **Git repositories** and **Other services** by its `git` flag, so the SPA holds no kind label and no host name and a kind added to the server needs no change here; a kind whose credential fields this form does not know yet is not offered. Under the choice, **Which kind do I need? (opens in a new tab)** opens the [connection kinds reference](#connection-kinds-reference) in a new tab, because the form may already hold typed credentials that leaving the page would discard. On `github`, `gitlab` and `ms-git-repos`, a **Test connection** button under the credentials calls `POST /api/connections/test` with the typed URL and credentials before anything is saved, and shows whether the host accepted them; it appears once credentials are typed and clears when they change, and only for a holder of `connections.create`, which the test route needs, also in the edit dialog. The field shapes are in [api/rest.md](api/rest.md#apiconnections). Each row carries two icon buttons: **Edit** (a pencil, `connections.edit`) opens the dialog, and **Delete** (a trash bin, `connections.delete`; `DELETE /api/connections/{id}`) asks for confirmation first. A connection that a pipeline uses is refused with `409`, and the dialog shows the message.
- **Generic headers.** A `generic` connection's form adds **Headers (optional)**, one `Name: value` per line, such as `X-Api-Key: abc123`, for a service that checks a header of its own. Its authentication picker adds **Headers only** for a service that takes nothing else; then the box is required. The headers are sealed with the rest of `auth`, so they too are changed with **Replace**. `HttpRequest@1` sends them on every call, on the server and on the agent, and each replaces a step header of the same name; every value is masked in logs ([api/rest.md](api/rest.md#apiconnections)).
- **Cloud accounts.** A `cloud` connection has no URL. Its form asks for a **Provider**, which cannot change later, an optional **Default region** (a task's `region` input wins over it), and either the provider's credential fields or **Use the agent's own cloud identity (instance role or managed identity)**, which stores no credentials.
- **Write-only secrets.** `auth` and `webhookSecret` are never returned. The edit form shows "Set" with a **Replace** button and never a value. The API does not say whether a secret is set, so the form shows "Set" for every existing connection. Changing the URL without replacing the credentials warns: "A new URL needs new credentials. Replace them too."

Git kinds (`github`, `gitlab`, `ms-git-repos`, `generic-git`) add these fields ([api/rest.md](api/rest.md#apiconnections)):

| Field | Shown when | Notes |
|---|---|---|
| `triggerMode` | Always | `webhook` (default), `poll` or `both`. The hint says what each one does, and that `poll` is for a host that cannot reach this server. ([git-hosts.md](git-hosts.md#2-trigger-modes)) |
| `pollIntervalSeconds` | `triggerMode` is `poll` or `both` | Default 60, minimum 30 ([git-hosts.md](git-hosts.md#35-interval-and-rate-limits)). |
| Webhook secret | `triggerMode` is `webhook` or `both` | Without it the connection accepts no delivery, so the form warns when it is empty. |
| `reportStatus` | Kind is not `generic-git` | On by default. Hidden for `generic-git`, which has no status API. Switching it off shows a hint: "Remove the check from branch protection, or pending checks block merges." ([git-hosts.md](git-hosts.md#55-switching-reporting-off)) |

- **Webhook URL** shows only when `triggerMode` is `webhook` or `both`. In `poll` mode the host must have no webhook for the connection.
- **Switching from `webhook` to `poll` or `both`** shows: "The first poll records the current branches and pull requests and starts no runs." Switching to `poll` also shows: "Pushes before the first poll are not built. Switch to both first." ([git-hosts.md](git-hosts.md#33-baseline-on-the-first-poll))
- **Poll health** comes from `pollState`: a green lamp with the time of the last poll, or "Not polled yet".
- **Status health** comes from `statusState`: "Delivering" while the host accepts the posts.
- After a failure either column shows a red "!" instead; a click on it opens the whole error ("Poll failed", "Status post failed"). [git-hosts.md](git-hosts.md#9-failure-modes) lists the causes and fixes.
- Host setup (tokens, required checks, DMZ proxy) is in [git-hosts.md](git-hosts.md#7-host-setup).

### Connection kinds reference

Route `/connections/kinds`. Permission: any signed-in user; the page holds no project's data and is not a sidebar item. The dialog's **Which kind do I need?** link opens it in a new tab. It lists every kind in the dialog's two groups, each with its label, its stored kind (the name the YAML and the API use), the line the picker shows and the longer note, and a search box over all of that. Data: [`GET /api/connection-kinds`](api/rest.md#get-apiconnection-kinds), read once. It writes down no kind of its own, so a kind added to the server appears here with no change to the SPA; it is not a Guide page, because Guide pages are built from markdown the server embeds.

## 12. Library

Route `/p/{project}/library`. Two tabs, **Variable groups** (default) and **Secure files**; each shows only with its view permission, so a user who holds one of the two opens on that one. Under Own scope a user sees and edits the groups they created and the files they uploaded.

**Variable groups** (`/api/variable-groups`; view `variablegroups.view`): each group with a name and value table, and a search over group and variable names.

- A secret variable shows "Secret" and never its value.
- **New variable group** (`variablegroups.create`) and **Edit variables** (`variablegroups.edit`) open a wide dialog of name, value and secret rows. The user can replace a secret value or switch a variable between plain and secret.
- **Delete** (overflow, `variablegroups.delete`) asks for confirmation.

**Secure files** (`/api/secure-files`; view `securefiles.view`):

- Table: name, size, uploaded by, upload time. The name opens the file's page.
- **Upload file** (`securefiles.upload`) opens a dialog with a drop area: drag a file onto it, or click **Browse…** to pick one. It shows the chosen file's name and size, says so before sending when the file is over 1 MiB, and keeps **OK** off until a file that fits is chosen. **Name** is optional and defaults to the file's own name.
- The overflow menu holds **Edit** (`securefiles.edit`, opens the file's page) and **Delete** (`securefiles.delete`, asks for confirmation). Delete is refused while a stage waits for the file's approval. A permission held only at Own scope shows its item on the files the user uploaded.

**Secure file page** (`/p/{project}/library/files/{id}`, ADR 0076): a back arrow to the Secure files tab, the file's name, and three tabs. Controls show only to a user who holds their permission; at Own scope, only on a file they uploaded.

- **Secure file** (`securefiles.edit` to change): the name, a **Properties** table of name and value rows with **+ Add** and **Remove**, and **Save**. A rename warns that pipelines naming the old name stop finding the file. **Replace file** opens the same drop dialog and stores new content under the same name, checks and permissions. Under it: size, uploader and upload time.
- **Pipeline permissions** (`securefiles.edit`): **Open access** lets every pipeline of the project use the file, as a new file does. Turned off, only the listed pipelines may; **Permit a pipeline** adds one from the project's pipelines and each row has **Remove**. Each change saves at once. With no pipeline listed: "No permitted pipelines."
- **Approvals and checks** (`securefiles.checks.edit`): the environment's checks editor, limited to **Approval** and **Branch control**, without the branch picker. With no checks: "Add your first check."
- The approvals inbox, a run's Review panel, the stage waiting text and approval emails name "secure file {name}" where an environment approval names the environment.

## 12a. Templates

Routes `/templates` and `/templates/{id}` ([templates.md](templates.md), [api/rest.md](api/rest.md#template-libraries)). Libraries are global, like pools (ADR 0031): the screen sits beside Pools and agents, shows no project switcher, and `templates.view` is judged on the global roles; under Own scope a user sees the libraries they created.

**List:** a table of every library: name with its description, **Applies to** ("All projects", the projects as chips, or "No project"), the newest version (number and the first 8 characters of its id), when it changed, and the git repository it last synced with. **New template** (`templates.create`) opens the dialog "New template library", which asks for a name, a description and **Applies to**: an **All projects** switch, otherwise a multi-select of the projects the user can see, filtered as they type. It opens the new library. Each row has a menu, "More actions for library `<name>`": **Copy library name**, **Edit where it applies** (`templates.edit`, the same **Applies to** control in a dialog, saved with `PATCH`) and **Delete library** (`templates.delete`, after a confirmation). Both dialogs judge **Applies to** as the server does: the multi-select offers the projects the library applies to already and those where the user holds `pipelines.edit`, and **All projects** can be switched on only with `pipelines.edit` and `templates.create` (new) or `templates.edit` (edit) at All on the global role. A library that applies to every project already can be narrowed to any projects.

**Library page:** a back arrow to the list, the name, the description, where it applies, the newest version and the last sync; **Sync**, **Save draft** and **Save** (primary) with `templates.edit`. **Sync** also needs `pipelines.edit` in a project, and its dialog lists only those projects. **Use in a pipeline** opens the YAML of a `type: library` resource, pinned to the newest tag when there is one. Three tabs:

- **Files** (default): an explorer tree at the left (264px; above the editor below 720px) and the code editor at the right. The tree builds folders from the `/` segments of the paths: folders first, then files, each by name without regard to case. Each row is 28px (44px on phones) in the mono face, indented 12px per level with hairline guides, with a chevron that turns when its folder opens, a folder or file icon and the name; the selected row is tinted with an ink bar at its left. A pending file is marked "new" or "edited" and a folder that holds one shows a dot ("has changes" for screen readers); deleted files are listed under the tree, struck through. The toolbar above the tree has **New file** and **New folder** (inside the selected folder; the path field starts with it), **Rename** (a file, or a folder: every path under it moves, refused when a path it moves onto exists) and **Delete** (a file, or a folder with every file under it, after a confirmation). A new folder exists only in the browser until a file is saved in it; while one is empty the tree says it is not saved. The tree follows the WAI-ARIA tree pattern: `role="tree"` with `treeitem` rows that carry `aria-level`, `aria-expanded` on folders and `aria-selected`; one row is in the tab order; Up and Down move, Right opens a folder or enters it, Left closes it or goes to its folder, Home and End go to the ends, Enter opens a file or toggles a folder, `F2` renames and `Delete` deletes. A click opens a file or toggles a folder. The folders a user closed in each library are kept in local storage as `ci.templates.<id>`; every other folder, including a new one, is open. A path that is a file and the folder of another path is refused in the path field, as git keeps a path as one or the other. Nothing reaches the server until **Save** (or `Ctrl+S`), which lists the changes, asks for a **Message** and adds one version with every change on top of the version that was read. A newer version saved meanwhile is `409` in the dialog. **Save draft** keeps the pending changes in the server without making a version (`PUT /api/templates/{id}/draft`); as in the [pipeline editor](#pipeline-yaml-editor), it is the user's own, the Files tab opens with it, and a warning names the files somebody else changed since. Saving a version removes it. Empty folders are not in a draft. **Discard edits** drops the working copy, the draft (after a confirmation) and the empty folders; leaving with edits that are in no draft asks first.
- **History:** every version, newest first, with its number, id, tags, message, author and time. **Changes** shows each file the version added, deleted or changed against the version before it, as a line diff. **Restore** (not on the newest version, and not while there are edits not saved as a version, a draft included) adds the files of that version as a new version after a confirmation.
- **Tags:** each tag with its version and the `ref` that pins it. **Add tag** names a version (an existing tag moves); **Delete** asks first. Adding a tag and pushing to git leave unsaved edits as they are.

**Sync dialog:** **Push the newest version to git** or **Pull from git as a new version**; **Project of the connection** (a library has no project; the projects the user can see), **Connection** (that project's git connections the user can view), **Project** and **Repository**, two pickers over every repository of the connection (`?all=true`), grouped by the path before the last `/`, when the user may list them; otherwise, or when the list was cut at 2000, a typed **Repository** path, **Branch** (one of the repository's branches) and **Folder**, filled from the last sync with its project, and for a push an optional **Commit message**. Once the connection, repository and branch are set, the dialog asks the server for the branch's folders that hold YAML files ([POST /api/templates/{id}/folders](api/rest.md#post-apitemplatesidfolders)), again 400 ms after the branch stops changing. For a pull, **Folder** is a picker of those folders, each with its file count and "(repository root)" for the root, preselecting the last sync's folder when it is listed; until the list loads it is a greyed field with "Loading the folders on this branch...", and a branch without YAML says "No .yml or .yaml files on this branch". For a push, **Folder** is a text field that suggests the listed folders and takes a new one. Push is off for a library without versions, and Pull while there are unsaved edits or no folder is chosen. The toast says what happened, including "already holds version N" and "nothing to pull".

## 13. Tasks

Route `/agents/tasks`, the **Tasks** item of the Agents menu, after Templates. Permission: `tasks.view`, judged on the global roles. The screen is global, like Templates, and shows no project switcher. Data: `GET /api/tasks` ([api/rest.md](api/rest.md#apitasks)).

The screen lists only the imported plugin tasks ([plugin-sdk.md](plugin-sdk.md)), one row for each major at its highest imported version, the version a pipeline's `Name@major` runs. The built-in tasks are not listed here: each has its page in the [Guide](#20-guide).

- **Header:** the title, a line that says the built-in tasks are in the Guide, with a link to it, and **Import task**.
- **List:** a search box ("Search tasks") over the name, the friendly name, the category and the purpose, with the count of matches, and a table with the columns **Task** (`Name@major`, with the friendly name under it), **Category**, **Purpose** and **Version**. The table pages in the browser with the `Pager` ([section 2](#2-rules-for-every-screen)).
- **Empty state:** with no plugin task imported, "No task is imported yet."; a holder of `tasks.import` also reads that a bundle is a zip with `task.yaml` at its root. A search that finds nothing says "No task matches this search."
- **Import task:** a button in the page header for holders of `tasks.import` (Admin). It opens a dialog with one file field, **Bundles**, that takes several zips at once, each with `task.yaml` at its root and at most 100 MiB. The dialog closes, and the [upload card](#loading) posts each zip on its own to `POST /api/tasks/import` ([api/rest.md](api/rest.md#post-apitasksimport)), one upload each. A refused zip keeps the server's message in the card, such as the rule the bundle breaks or `409 exists`, and does not stop the others. One import shows "Task <name> <version> imported". The list reloads each time the server takes a bundle.
- **Delete:** a trash button at the end of each row for holders of `tasks.delete` (since 2026-12-26), labelled "Delete `Name@major`". It opens a confirmation dialog with two choices: **Only version X.Y.Z**, which says the version that then runs for `Name@major` (the next one in the item's `versions`) or that `Name@major` is gone and its pipelines stop compiling; and **Every version of Name**, which deletes every major and frees the name. The submit reads **Delete version** or **Delete every version** and calls `DELETE /api/tasks/{id}/versions/{version}` or `DELETE /api/tasks/{id}` ([api/rest.md](api/rest.md#delete-apitasksidversionsversion)). A run that has not finished and uses the version makes the server refuse with `409 in_use`, and the dialog shows its message, which names the run. When the delete waits for approval, the dialog says so, as every critical change does. Closing the dialog reloads the list. A deleted version can be imported again.
- A plugin task still has no Guide page with its inputs (TD-220); authors read the bundle's `task.yaml`.

`/tasks` redirects here ([section 1](#1-layout-and-navigation)). `GET /api/tasks`, `POST /api/tasks/import`, `tasks.view` and `tasks.import` work as before, so scripts keep working; the delete added `tasks.delete`, two session-only routes and the `id` and full `versions` of a plugin item.

## 14. Users, roles and projects

The rules behind these screens (scopes, the no-escalation rule, the last-Admin guard) are in [rbac.md](rbac.md#guards). A refused change shows the server's message in the dialog.

### Users

Route `/user-management/users`. Permission: `users.view`; under Own scope only the user's own account. Data: `GET /api/users` and `GET /api/roles`.

The screen has no tabs (ADR 0057). Two-step sign-in and single sign-on are tabs of Organization > Organization preferences ([section 25](#25-sign-in-and-two-step-sign-in)); the tab addresses of ADR 0052, `/admin/users/mfa` and `/admin/users/sso`, redirect there.

- **Table:** user (username, display name and email), roles (a chip per role, "`<role>`, global" or "`<role>` in `<project>`"), state (Active, Must change password or Disabled). Under the state, a one-time password shows when it expires; once it has, the state is Active again and the line says when it expired. A caller with `users.edit` or `users.resetpassword` gets three more columns: sign-in (Local, SSO, or both, with two-step on or off under it), presence (Online when the user used a session in the last five minutes, else Offline) and last login ("Today, 14:05", "Yesterday, 17:31", "5 days ago", a date from a week on, or Never, with the full time on hover) with its type under it, Single sign-on or Local password. A search box filters by username, display name or email.
- **Row actions.** Icon buttons in the row: **Edit**, **Disable** or **Enable**, and **Delete**. A three-dots menu (`ui/OverflowMenu.jsx`) holds the rest, each item named for the user it acts on: Reset the password (only for a user with a local password), Resync two-step sign-in, API tokens and Reset two-step sign-in (the two-step items only when the user has a second factor enrolled, on the admin `mfa-resync` and `mfa-reset` routes the MFA tab also uses). On your own row the admin actions the server refuses on self (the password, token and two-step routes) are gone, and a **My account** icon opens the **My account** popup, which is where you manage your own account; a global Admin additionally gets **Disable my account** and **Delete my account**. Both sign you out at once. Two admins get a warning that says why instead: the installation's first administrator, whose account only another admin can disable or delete (`409 own_account`), and the only enabled global Admin (`409 last_admin`), so the installation never loses its last administrator. Each action shows only with its catalogue permission.

**Sign-in options** ([ADR 0070](adr/0070-sign-in-methods-per-user.md)). Two checkboxes in the user dialog, **Single sign-on (SSO)** and **Local password**, each with a line saying what it does. A new user starts with SSO alone when a provider is enabled, else with Local alone. Lines in the warning colour say when both are off, when no enabled provider links by email (so SSO cannot find the account yet), when Local goes off for the only active administrator who has it, and when saving signs you out.

| Action | Permission | Calls |
|---|---|---|
| **New user** (dialog): username, display name, email, sign-in options, roles | `users.create`, from a signed-in session | `POST /api/users`. With **Local password** on, the one-time password is shown once, to hand to the user, with the time until which it works. |
| **Edit** (dialog): display name, email, sign-in options (`users.resetpassword` too, else the boxes are disabled), and **Roles**, under the text "Roles add up. Global roles count in every project. Each field lists the roles that can be used there.": **Global roles** (a multi-select with a chip per role) and one row per project with **Project** and **Roles in `<project>`** (a multi-select too); **Add a project** adds a row. A role for projects only is not offered under **Global roles**, nor a global one in a project; a role the user already holds always shows | `users.edit`, plus cover of every role assigned or removed | `PATCH /api/users/{id}` with only the fields that changed. Turning **Local password** on shows a one-time password as above. |
| **Reset password** | `users.resetpassword` | `POST /api/users/{id}/password-reset` shows a new one-time password and signs the user out everywhere |
| **API tokens**: list and revoke | `users.tokens` | `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` |
| **Disable** or **Enable** | `users.disable` | `POST /api/users/{id}/disable` or `/enable` ([api/rest.md](api/rest.md#apiusers)) |
| **Delete** (danger dialog: type the username to confirm); on your own row as a global Admin | `users.disable`, plus cover of every role the user holds | `DELETE /api/users/{id}?force=true` with `{confirm}`. The account leaves the list and cannot sign in; its runs, approvals and audit entries keep its name |

Two-step sign-in of each user is on Organization preferences > **MFA** ([section 25](#25-sign-in-and-two-step-sign-in)), which needs `mfa.view`; a resync or a reset needs `mfa.manage`.

A user who does not hold Admin cannot change their own roles (`403 self_assignment`), and no change may leave the platform without an enabled global Admin (`409 last_admin`).

### Roles

Route `/user-management/roles`. Permission: `roles.view`. Data: `GET /api/roles` with grants and holders ([api/rest.md](api/rest.md#apiroles)) and the catalogue from `GET /api/permissions`.

- **Table:** role (name, id and description), **Can be used** (a chip for each place it can be given: Global, Project or both), number of permissions ("All" for Admin), number of users. A search box filters by name, id or description.
- **Admin** shows "Locked" and the reason: "Admin holds every permission, including those later releases add. It cannot be edited or deleted, so no role change can lock everyone out." It can be cloned.
- **Role editor** (a wide dialog; read-only as **View** without `roles.edit`): name, id (on create only, following the name until typed; approval checks name a role by its id, so it cannot change), description, **Can be used** (below), a **Reaches** summary of the sidebar screens the role opens (marked "own items" where every view on a screen is Own), and the permission matrix — the catalogue grouped by sidebar menu, screen and area, each feature a checkbox in a two-column grid. A ticked ownable permission gets a scope select, "All items" or "Own items". Ticking an action also grants its area's view; clearing the view clears the area. A **Grant all / Clear** toggle sits on the whole role, on each menu, and on each screen (with a held/total count), so a whole menu or screen is granted or cleared in one click.
- **Can be used** (radio buttons in the role editor): **Global only**, **Project only** or **Both**, the choice of a new role; a clone copies it. With **Project only** the permissions judged globally, and the screens with no other, are hidden and not sent; a line says how many ticked ones are left out, and choosing another place before saving brings them back. With **Both** such a permission carries the label "Global only", because it does nothing in a project. The server refuses a narrower choice while someone holds the role elsewhere (`409 in_use`), and its message lists them.

| Action | Permission | Calls |
|---|---|---|
| **New role** | `roles.create` | `POST /api/roles` |
| **Clone** (an icon button in the row): a new role named "`<name>` copy" with the same description, grants and **Can be used** | `roles.create` | `POST /api/roles` |
| **Edit** (an icon button in the row) | `roles.edit` | `PATCH /api/roles/{id}` |
| **Delete** (an icon button in the row; not on Admin). Refused while a user holds the role or an approval check names it. | `roles.delete` | `DELETE /api/roles/{id}` |

The grants of a new or changed role must be ones the user holds at the same or wider scope (`403 escalation`).

### Projects

Route `/organization/projects`. Permission: `projects.view`. Data: `GET /api/projects`.

- **Table:** name, linking to the project's Dashboard, and when it was created.
- **New project** (`projects.create`, dialog: name): `POST /api/projects`. A name cannot change. The name hint says names ignore case, and a name that differs from another only by case is refused (`409`, "names ignore case").
- **Delete project** (`projects.delete`, in each row's overflow menu): `GET /api/projects/{id}/delete-preview`, then `DELETE /api/projects/{id}?force=true`. The dialog is the danger delete ([ui/DangerDelete.jsx](../deploy/server/web/src/ui/DangerDelete.jsx)) used by pipeline and pool delete, and it always asks for the project's name — there is no plain confirmation even for an empty project. It lists what the delete destroys for good: every pipeline with all its runs, logs, test results, artifacts, caches and deployment history; every environment with its approval checks and locks, naming the deployment targets the attached agents lose (a pool resource marked "(pool)"); every connection with its repositories and sealed credentials; every variable group and secure file with their secrets; every pipeline folder; the project's notification channels with their subscriptions (personal channels, which have no project, are untouched); every user's roles in the project, naming those who hold no role anywhere else and so lose all access; the template libraries that stop applying to it and those that lose a git sync reading one of its connections; and the SSO group mappings that name it. The project also leaves the environment targets of every registration token, so a project later created with the same name does not inherit those grants. The audit log keeps the history. Three things disable the button with a warning instead of the name field: an unfinished run, a run of another project that still reads its artifacts, and a run that has just finished. So does a missing permission: a forced delete needs, at All, the permission guarding each kind of child the project holds, project-judged ones in that project ([rbac.md](rbac.md)), and the warning names the ones the caller lacks. After a successful delete the table and the project switcher are both read again, so the project is gone without a manual refresh.
- **Names.** A project, pool, environment or pipeline folder segment is 1 to 64 characters from `A-Za-z0-9._-`, starting with a letter or digit. It keeps the case typed, and is unique and found without regard to case: `Web` and `web` are one name, and a path, a query, a registration or a plan that spells it either way reaches the same object, which is shown in its stored spelling. A role's id is the exception: it is folded to lower case, and the role's name carries the display case. Every name field's hint says names ignore case.

### Approval requests

Route `/approval-requests` ([screens/ApprovalRequests.jsx](../deploy/server/web/src/screens/ApprovalRequests.jsx)), in the sidebar menu **Approvals**. Any signed-in user can open it and follow, withdraw and read the one-time secret of their own requests; the requests of other people need `requests.view` at All. `requests.view` and `requests.approve` count only in a global role, so a user with roles in projects alone has no sidebar item and comes here from the link shown after the change. Data: `GET /api/approval-requests` ([api/rest.md](api/rest.md#approval-requests)).

A change is sent here when other people must approve it ([ADR 0071](adr/0071-approval-of-critical-changes.md)). From the start these are adding a user, deleting one, changing roles, and deleting a project, pipeline, environment or pool. A confirmation popup says before the click that other people must approve, or, when nobody else can, that the change **happens at once** ([ui/ApprovalNotice.jsx](../deploy/server/web/src/ui/ApprovalNotice.jsx)). After it, the popup or form shows **Sent for approval** with a link to this screen, for every user ([ui/SentForApproval.jsx](../deploy/server/web/src/ui/SentForApproval.jsx)).

| Tab | What it shows |
|---|---|
| **Waiting** | One row per request: what it would do with the old and new values, who asked and when, what goes with a delete, how many approvals are missing, when it expires, and the decisions so far. **Approve** and **Reject** (`requests.approve` in a global role; a rejection needs a comment), or **Withdraw request** on your own. Before the last approval the dialog says that the change happens at once |
| **Closed** | The history: Done, Rejected, Withdrawn or Expired. The person who asked finds **Show one-time password** or **Show token** here when the change made one; it works once |

Nobody approves their own request. No message is sent to the approvers; the sidebar count is refreshed every 15 seconds.

### Approval settings

Route `/approval-requests/settings` (`ApprovalSettings` in the same file), in the sidebar menu **Approvals**. Permission: `requests.manage` in a global role; somebody who opens the address without it reads that they do not have permission, and no form. Data: `GET` and `PUT /api/approval-requests/settings`.

The form sets the approvals needed (off, 1, 2 or 3) and the changes that need them, in the groups People and access, Deletes and Other changes. Somebody who is the only approver reads here that their own changes happen at once, and the form says so while the settings themselves can be changed without approval.

### Organization preferences

Route `/organization`. One screen of tabs; a tab shows only when the user holds its permission.

| Tab | View, change | What it sets |
|---|---|---|
| **Branding** | `branding.view`, `branding.manage` | The looks to choose from, each with its own name, application name, logo, brand and accent colour, font and corner radius. The application name has at most 20 characters and no two spaces or symbols in a row, because new agents are named after it. A switch makes one **Active** for everybody at once, another makes one the **Default**. **Create branding**, **Edit** and **Delete** manage them; the built-in look cannot be deleted. `/api/org/brandings`, `/api/org/active-branding`, `/api/org/default-branding` |
| **Appearance defaults** | `org.view`, `org.settings.manage` | Default theme, font, text size, first landing page and rows per page, each with "Users may change this on their own account". **Regional** (timezone, time format, date format, timestamps) is the same for everybody and no user can change it. **Save defaults**, `/api/org/settings` |
| **Email** | `org.view`, `org.settings.manage` | The mail server for notification emails: SMTP host (empty turns email off), port, encryption (STARTTLS, TLS or None), from address, username and a password that is never shown again. **Save email settings** applies at once. **Send test** sends one message with the saved settings. `/api/org/smtp`, `/api/org/smtp/test` |
| **MCP** | `org.view`, `org.settings.manage` | One switch, "Serve the MCP endpoint". Off, `POST /api/mcp` answers `404`. `/api/org/mcp` |
| **Single sign-on**, **MFA**, **Security** | `auth.view`, `mfa.view`, `security.view`; `auth.manage`, `mfa.manage`, `security.manage` | [Section 25](#25-sign-in-and-two-step-sign-in) |
| **Housekeeping** | `retentiondefaults.view`, `retentiondefaults.edit` | The global retention policy ([section 23](#23-retention)) |

## 15. Audit log

Route `/organization/audit`, or `/organization/audit?row=<id>` to open the page that holds one row. Permission: `audit.view`; under Own scope only the rows whose actor is the user. Data: `GET /api/audit` ([api/rest.md](api/rest.md#audit-log)) in **numbered pages** ([ui/PageNav.jsx](../deploy/server/web/src/ui/PageNav.jsx)): a 10/50/100 **Rows** selector (the viewer's resolved `pageSize` by default) sets the page size, and Previous / 1 2 3 … N / Next under the table step through the pages. The page count comes from the server's `total`, capped at 10,000 (shown as "10,000+ events"). The view pins a stability **anchor** — the newest id when paging began — so a later page does not shift as new events arrive; when newer rows do arrive the server reports how many, and a **Show newest** link re-pins to the top. Opening at a row lands on that row's page.

- **Chain state** in the header, from `GET /api/audit/chain` every 15 s ([security.md](security.md#audit-log-integrity)):
  - **Nothing altered:** how many entries the last check covered and when it ran; the head (sequence, hash, when it was sealed) is in the hover title.
  - **Altered:** the kind and sequence of the first break, a link "Show the first broken row", which opens the list at that row and marks it "First break", and when it was checked (TD-98).
  - **Not yet checked:** no check has run on this log.
  - Entries that are not sealed yet, when there are any: how many and since when.
- **Check again** (`audit.verify`; "Check now" before the first one) runs `POST /api/audit/verify` and shows the new state.
- **Table** ([screens/audit/Events.jsx](../deploy/server/web/src/screens/audit/Events.jsx)), one row per event:
  - **Time**, with the zone in the hover title, and **Who**: the display name with the username under it. An event nobody signed in did reads "Not signed in", "Build agent" or "Minzo server".
  - **What happened**: a sentence such as "Changed pipeline **web-ci**" (an event the build does not know reads as its code), in red when it failed or was refused, and under it the first changed field, "Name: build to build-all, and 2 more". Selecting it opens the row in place (`aria-expanded`); several can be open.
  - **Address**, which filters the list to that address, and **Browser or program**, named from the User-Agent. On a phone both show only in an open row.
  - **JSON**: an eye that opens the event as the API sent it in a dialog, with a copy icon and the dialog's X.
- **An open row** ([screens/audit/Details.jsx](../deploy/server/web/src/screens/audit/Details.jsx)) shows the parts its event carries. Secret values are already redacted ([rbac.md](rbac.md#audit-log)):
  - **About** the person, with `users.view`: the email, the roles, the account state, when it was added, and, for a viewer who may edit users or reset passwords, two-step sign-in and the last sign-in. It is the account as it is now, not as it was at the event.
  - **What changed**, when the data holds an `old` and `new` (or `before` and `after`) pair: each field that differs with its value before and after, "(not set)" before one that was added and "(removed)" after one that is gone; nested objects compare field by field, lists as whole values, and an environment's checks check by check. Events written before 2026-12-16 hold fewer of these pairs.
  - **Where it came from**: the addresses the sender reported, the address the server trusts (blue), the proxies after it, and the server.
  - **Details**: the rest of the data, how the person signed in, the action's code, the browser, the time and the event id. A run links to its page.
- **Filters:** **Only changes** and **Only failed and refused** are switches; one of them is on at a time. **More filters** opens a popover with Who (a select with `users.view`, else a text field), Action, Target type, Target id, From and To, and the quick ranges Last hour, Last 24 hours, Last 7 days and Last 30 days (each sets From to that long ago and clears To); they apply together with **Show events** or as the popover closes. Below, a row of chips shows each of these and the address with an × to remove it, and **Clear filters** removes everything. The server applies them all (`only`, `actor`, `action`, `targetType`, `targetId`, `address`, `since`, `until` of [`GET /api/audit`](api/rest.md#audit-log)). The four text fields **match a case-insensitive substring** (contains, not exact), so `approval` finds every `approval.*` action and a target id fragment finds its rows; `%` and `_` in the value are literal. The fields are independent: a target id needs no target type. From and To are the browser's zone.
- **Search** (the `q` field of [`GET /api/audit`](api/rest.md#audit-log)) is applied by the server across every page, not only the loaded one: every word must appear in the actor (username or display name), action (its code, such as `pipeline.update`), target type, target id or address, ignoring case. It is debounced and resets to page 1. It does not search the rest of the event `data`. The line above the table counts the events that match and how many of them failed or were refused.
- **Export CSV** reads every page of the current server filter and search, 200 rows at a time over the cursor (button text "Exporting n events" while it runs), de-duplicates them, and saves `audit-YYYYMMDD-HHMM.csv`: a header line `id,time,actor,action,targetType,targetId,data,actorName`, the time as the API sent it (UTC), the data as JSON, UTF-8 with a byte order mark. A cell that starts with `=`, `+`, `-` or `@` gets a leading quote so a spreadsheet does not run it. The export stops at the newest 20,000 rows and says so. No server change was needed (ADR 0046).
- **Load backup** (header, shown with `backups.view`; the server also needs `audit.view` over every row) opens a dialog: **Backup** is "A stored backup", a list from `GET /api/audit/exports` (newest first: written time, job, entries `from` to `to`, size), or "A file from this computer" (a `.minzo-audit` file), then **Private key file**. **Load backup** sends `POST /api/audit/exports/{id}/load` or `POST /api/audit/exports/upload`. The live log is then replaced by a read-only view: a warning banner "Viewing an audit log backup, not the live log." with the file name, its entries, when it was written and a chip "Chain intact" or "Chain broken: <kind> at <seq>" (the check covers the file on its own), and an X, **Close backup**. Below, a search box (every word in actor, action, target or address, any case), the event count, **Rows**, the same table, with each entry's sequence in its details, and pages, all in the browser. Nothing is imported; closing drops the rows.

## 16. API additions this UI needs

The endpoints and fields this UI asked for, and what M14, M14b, M14d and M14e shipped. [api/rest.md](api/rest.md) documents each shipped shape; a deferred part names its TD id.

| # | Endpoint or field | Used by | In v1 |
|---|---|---|---|
| A1 | `GET /api/projects` | Project switcher, Projects | Shipped in M4 |
| A2 | On `GET /api/projects/{p}/pipelines`, per pipeline: `lastRun` (run summary), `firstError` (`{stage, job, step, message}`), `failureStreak`, `failingSince`; and a `failing=true` filter that applies the [failing rule](#failing-pipelines) | Pipelines; Failing pipelines | Shipped in M14 ([shapes](api/rest.md#failing-pipelines)). `lastRun` is on every item; `firstError`, `failureStreak` and `failingSince` only on `failing=true` items, which also carry `failedRun`, the failed run the row opens. The failing list is not paginated. `folder` was added in M14b |
| A3 | `GET /api/runs?project=&pipelineId=&branch=&result=&reason=&requestedBy=&limit=&cursor=`, each item with a stage summary (name, status, result) | Runs tab; pipeline page; Recent runs | Shipped in M14 with `project` (required), `pipelineId`, `limit` and `cursor`; items add `startedAt` and `finishedAt` ([shape](api/rest.md#get-apiruns)). The stage summary, `stages`, shipped in M14b. The filters `q`, `state`, `repository`, `requestedFor`, `branch` and `pinned`, `requestedFor`, `attempt` and `pinned` on each item, and `GET /api/runs/facets` shipped in M14e and resolve TD-76. A filter by result, reason or tag is not built (TD-126) |
| A4 | `project`, `sourceMessage` (first line of the head commit message) and `waitedSeconds` ([definition](#durations-ran-and-waited)) on run objects | Every run list; run header; permissions on `/runs/{id}` | `project` shipped in M14, on every run answer. `sourceMessage` shipped in M14b. `waitedSeconds`: TD-78 |
| A5 | `GET /api/projects/{p}/pipelines/{id}/parameters?branch=`: the root parameters at that branch | Queue dialog | Shipped in M14 ([shape](api/rest.md#get-apiprojectsppipelinesidparameters)). It reads the root file's declarations without a compile, needs `runs.queue`, and answers `{branch, sha, parameters}` |
| A6 | `PATCH /api/projects/{p}/pipelines/{id}`, including `statusName` | Pipeline Move and edit | Shipped in M14b for `folder` ([shape](api/rest.md#patch-apiprojectsppipelinesid)); the name, YAML path and default branch shipped later as `PATCH .../settings` ([shape](api/rest.md#patch-apiprojectsppipelinesidsettings)). The connection, repository and status name: TD-79 |
| A7 | `GET /api/runs/{id}/artifacts/{name}/download`, a redirect to a presigned GET URL | Run summary | Shipped ([shape](api/rest.md#get-apirunsidartifactsnamedownload), TD-80 resolved) |
| A8 | On `GET /api/approvals`: `project` and `runId` filters, and `GET /api/approvals/{id}`; per item `project`, `canApprove` and `cannotApproveReason` ([rules](#permissions-in-the-ui)) | Waiting for your review; run page | `project` shipped in M10; `canApprove` and `cannotApproveReason` in M14, on list items and on the approve and reject answers. `runId` (with `decisions`) and `decidable=true` shipped in M14b ([shape](api/rest.md#get-apiapprovals)). The `project` filter and the single-approval route: TD-81 |
| A9 | `GET /api/environments/{id}/deployments` | Environment Deployments tab | Shipped in M14b ([shape](api/rest.md#get-apienvironmentsiddeployments)); since the deployment history it also carries the commit, redeploy source, approvers and artifacts (ADR 0038) |
| A10 | `project` filter, `lastDeployment` and a checks count on `GET /api/environments` | Environments list | `project` and `lastDeployment` shipped in M14b ([shape](api/rest.md#get-apienvironments)); the read-time grouping is TD-95. The checks count left the design: the Approvals and checks tab shows the checks |
| A11 | `GET /api/projects/{p}/deployments/current`: per pipeline and environment, the live run ([rule](#whats-deployed-where)), the build of each target for VM environments, runs deploying, pending approval or waiting for the lock, and the last failed attempt | What's deployed where | Shipped in M14 with the live run and the mixed line ([shape](api/rest.md#get-apiprojectspdeploymentscurrent)). The other lines: TD-83 |
| A12 | Idle, busy, offline and disabled counts on `GET /api/pools` | Overview; Pools | Shipped in M5 |
| A13 | `pool` and `status` filters on `GET /api/agents` | Agents | Shipped in M5; `registeredBy` in M14b, for a token's detail |
| | A single-pipeline `GET /api/projects/{p}/pipelines/{id}` | Pipeline page | TD-84: the page reads the list |
| | `GET /api/tasks` | Tasks; the pipeline editor | Shipped in M14 as `{name, versions, builtIn, inputs}` items, with no `id`; `inputs` left in M14b, for the Guide ([shape](api/rest.md#apitasks)). Plugin task items, with `plugin`, `version`, `friendlyName`, `description` and `category`, shipped after v1 with plugin tasks |
| | `POST /api/tasks/import` | Tasks: Import task | Shipped after v1 with plugin tasks ([shape](api/rest.md#post-apitasksimport)) |
| | `GET /api/dispatches/{id}/logs?stream=1` | Log viewer | Shipped in M14; the event format is settled ([shape](api/rest.md#get-apidispatchesidlogsstream1-sse)) |
| | `GET /api/permissions` and `effective` on `GET /api/me` | Sidebar; every permission check | Shipped in M14b ([shape](api/rest.md#get-apipermissions)) |
| | `GET`, `POST`, `PATCH` and `DELETE /api/roles`; `POST /api/users/{id}/disable` and `/enable` | Roles; Users | Shipped in M14b ([shape](api/rest.md#apiroles)) |
| | A token's edit, rotate and revoke | Tokens | Shipped in M14b as `/api/robots`, moved onto `/api/regtokens` in M1 ([shape](api/rest.md#registration-tokens)) |
| | `GET /api/audit/chain`, `POST /api/audit/verify` | Audit log header | Shipped in M14b ([shape](api/rest.md#get-apiauditchain)) |
| | `GET /api/projects/{p}/folders`, `POST` and `DELETE` of the same route | Pipelines: the folder tree, New folder, the folder select | Shipped in M14d ([shape](api/rest.md#get-apiprojectspfolders)) |
| | `POST /api/regtokens/{id}/renew` | Tokens: Renew | Shipped in M14d ([shape](api/rest.md#registration-tokens)) |
| | Names that keep their case and match without it, on every route that takes a project, pool, environment or folder | Every name field and path | Shipped in M14d ([rule](api/rest.md#post-apiprojects)) |
| | `GET /api/guide`, `GET /api/guide/{page}`, `GET /api/guide/charts/{file}` | Guide | Shipped in M14b ([shape](api/rest.md#guide)); the sections and the charts on 2026-12-23 |
| | `POST /api/runs/{id}/stages/{name}/rerun`, and `attempt`, `supersededAt`, `checks`, `carried` on the timeline (`?attempts=all`) | Stage cards, attempts | Shipped in M14e ([shape](api/rest.md#post-apirunsidstagesnamererun)) |
| | `GET`, `POST` and `DELETE /api/runs/{id}/leases` | Retention banner and dialog, row menus | Shipped in M14e ([shape](api/rest.md#get-apirunsidleases)) |
| | `GET /api/runs/{id}/change`; `repositories` on `GET /api/runs/{id}` | View change; Repositories table | Shipped in M14e ([shape](api/rest.md#get-apirunsidchange)) |
| | `PUT` and `DELETE /api/projects/{p}/pipelines/{id}/favourite`; `favourite` and `?favourite=true` on the pipelines list | Stars on Recent, All and the pipeline page | Shipped in M14e ([shape](api/rest.md#put-and-delete-apiprojectsppipelinesidfavourite)) |
| | `step`, `q`, `format=raw` and `ts` on `GET /api/dispatches/{id}/logs`; `kind`, `inputs`, `header` and `artifacts` on the timeline | Jobs view and log pane | Shipped in M14e ([shape](api/rest.md#get-apidispatchesidlogs)) |
| | `GET /api/connection-kinds`, `GET /api/starters`, `GET /api/starters/{id}`, `GET /api/connections/{id}/repositories`, `POST /api/projects/{p}/pipeline-checks` | New pipeline wizard | Shipped in M14e ([shape](api/rest.md#new-pipeline-wizard)) |
| | `GET /api/projects/{p}/pipelines/{id}/stages` and `/branches` | Pipeline page tabs | Shipped in M14b ([shape](api/rest.md#get-apiprojectsppipelinesidstages)) |
| | `GET /api/runs/{id}/tests` and `GET /api/runs/{id}/tests/{testRunId}` | Run page Tests tab | Shipped after v1, in the fifth Tier 2 batch ([shape](api/rest.md#get-apirunsidtests)) |

The connection, variable group and secure file shapes were settled in M6 and M11.

## 17. Not in v1

- **A rerun that follows the stage.** Rerun is built since M14e: failed jobs, all jobs or a single stage of a finished run, as a new attempt in the same run ([section 6](#stage-cards-and-rerun)). Not built: a rerun that also reruns the stages after it that already ran, a second rerun while one runs, a rerun of a single job, and a rerun or manual start of a `Skipped` stage (TD-117). A user reruns each stage by hand, or queues a new run with **Run new**.
- **Run tags.** Runs have no tag model, so the Runs filter has no Tags (TD-126).
- **Committing a starter from the New pipeline page.** The server never writes to a repository (TD-130).
- Test history across runs, trends and flaky-test marks. The **Tests** tab shows one run's results only (TD-161).
- Links to work items.
- Choosing or rearranging Dashboard panels.
- Notifying the users named by `notifyUsers` and `emailRecipients` (TD-245). Project channels send email and webhook notifications ([section 22](#22-notifications)).
- Pipeline folders left this list in M14b ([section 5](#5-pipelines)).

## 18. Open items

All five were settled in M14 (ADR 0021).

- **18.1 Environment order.** Settled on 2026-11-23: an environment carries a `position` (migration 0039), `deployments/current` returns the environments in `(position, id)` order, and `PUT /api/projects/{p}/environments/order` renumbers the path. Grid columns follow the order the route gives them; no screen edits the path yet.
- **18.2 Polling or a run-page stream.** Settled: lists poll every 15 s. The run page listens to the run's event stream, `GET /api/runs/{id}/events`, and polls slowly as the backstop ([Refresh](#refresh)); the log viewer has a stream of its own. Polling waits for the previous answer and stops while the tab is hidden.
- **18.3 `SucceededWithIssues` on the Dashboard.** Settled: it passes. It does not count as failing, and a deployment that ended with it counts as deployed.
- **18.4 Skipped by a condition or by an expired approval.** Settled: no new skip-reason field. The stage graph shows "Skipped", and adds a reason only when the timeline carries one, as an issue on the stage's job instances (an expired approval or a stopping check writes one; a false condition does not).
- **18.5 `gitStatus` after a final run.** Settled: the run page reads a final run again slowly, so a late delivery state shows at the next read.

## 19. Visual design

This section describes the look of the SPA as built in milestone M14c, the overlay layer, dialog, sidebar rail and tabs that milestone M14d added ([Overlay layer, dialog, rail and tabs](#overlay-layer-dialog-rail-and-tabs)), and what milestone M14e added to the rail, the run page and the log pane ([Rail, tooltips, stage cards and the log pane](#rail-tooltips-stage-cards-and-the-log-pane)). The look follows a reference prototype the project's owner supplied (a plain HTML and CSS sketch of an operations console), worked through the frontend-design process: a token plan, a review against the generic defaults, then the build and a screenshot review of every screen at 1280px and 360px in both themes. `web/src/app.css` declares the tokens once and styles the native controls; the components in `web/src/ui/` own every other shared part; screens add layout utilities only. The platform has no brand kit of its own and is not affiliated with any company ([TRADEMARKS.md](TRADEMARKS.md)), so this section is the brand kit. The toolchain, the typefaces and the icon set are recorded in ADR 0024. It is numbered last so that every earlier section keeps its number.

### Brief

- **Audience:** CI/CD engineers who queue runs and read failures; release approvers who decide what reaches production, often from a phone; platform admins who manage roles and tokens.
- **Primary job:** see what failed, what waits for a decision and what is deployed where, then act in one or two clicks.
- **Setting:** opened many times a day on office monitors, and on phones in daylight or a dark room, on networks that may have no internet access. Nothing loads from another origin: the typefaces ship with the bundle.

### Idea

One bold thing, the stage rail of a run; everything else stays quiet. Each section of a screen is one card with ruled rows in it. Every row is led by its lamp, so the lamps form one column down the left edge. Headings are bold and compact, so a screen reads from its title at a glance. The product mark is a line through three stations ending at a lit one, the rail in miniature.

### Colour

Eleven frame tones and seven signals. The signals mean one thing each: `live` is running, and where you are in the navigation and the tabs, and `wait` is a decision or a lock a person waits on. Light and dark are two value sets of the same tokens: the dark set replaces the light one under `prefers-color-scheme: dark`, or when the user's **Theme** asks for it (`data-theme` on the root), so no component carries a dark variant of its own.

| Token | Light | Dark | Role |
|---|---|---|---|
| `--fog` | `#ffffff` | `#121a2c` | The sidebar and the sign-in page |
| `--paper` | `#f5f6f8` | `#0a0f1c` | The canvas every screen sits on, and the top bar |
| `--panel` | `#ffffff` | `#121a2c` | Cards, dialogs, menus, popovers, fields, the jobs pane |
| `--ink` | `#0f1a2e` | `#e7ecf5` | Text |
| `--ink-2` | `#4f5d73` | `#a8b4ca` | Secondary text: second lines, meta, table headers |
| `--ink-3` | `#5d697e` | `#94a1ba` | Sidebar group labels and the quietest labels |
| `--brand` | `#1b2a4a` | `#e7ecf5` | The one brand fill: the primary button, the toasts, the monogram. A branding's **Brand colour** sets it |
| `--rule` | `#e2e6eb` | `#232f49` | Row rules, card and dialog edges (decorative) |
| `--edge` | `#cfd6de` | `#33415f` | Edges of fields and secondary buttons |
| `--tint` | `#f0f2f5` | `#182239` | Row hover, quiet chips, the open jobs-tree row |
| `--accent` | `#1f4fd8` | `#7fa2ff` | Where you are: the 3px bar on the current sidebar row and the selected tab's 2px underline. A branding's **Accent colour** sets it; it never carries text, so a light accent stays readable |
| `--live` | `#1f4fd8` | `#7fa2ff` | Running, the running stretch of the rail, the focus ring, the text of the current sidebar item and the selected tab |
| `--ok` | `#137a52` | `#4cc38a` | Succeeded, idle agents, approved, active tokens, the reached rail |
| `--bad` | `#c42a40` | `#ff7a8a` | Failed, rejected, offline, errors, destructive buttons |
| `--wait` | `#7048c6` | `#b49cff` | Waiting for approval, a manual start or a lock; the Dashboard count |
| `--warn` | `#9a6200` | `#e3b04b` | Succeeded with issues; cautions such as a token that expires soon |
| `--pin` | `#c2610c` | `#f5a524` | The pin glyph of a retained run |
| `--idle` | `#636f7d` | `#9aa6b4` | Queued, canceled, skipped, disabled |

Each signal has a tint for chips and banners: `--live-tint` `#e7edfc` / `#1b2a52`, `--ok-tint` `#e3f3ea` / `#123326`, `--bad-tint` `#fbe8eb` / `#3d1c25`, `--wait-tint` `#e9e1f7` / `#2c2347`, `--warn-tint` `#fbf1dd` / `#3a2c10`. The log pane has its own ground and text: `--log` `#1b2a4a` / `#0a0f1a`, `--log-ink` `#dfe6f3`, and `--log-dim` `#97a6cb` / `#93a3c6` for line numbers (at least 4.5:1 on a tinted error or warning row). `--on-ink` (`#ffffff` / `#0a0f1c`) is text on a brand or signal fill. The scrim is navy at 50%, or black at 60% in dark.

The reference's `ok` (`#17855a`), `bad` (`#cf2f45`) and `idle` (`#6f7c8a`) are one step darker here and its signal tints one step lighter, so that every signal word meets WCAG 2.2 AA. Measured with the WCAG formula:

| Foreground | Light: paper / panel / own tint | Dark: paper / panel / own tint |
|---|---|---|
| Ink | 16.0 / 17.3 / - | 16.1 / 14.6 / - |
| Ink-2 | 6.1 / 6.6 / - | 9.1 / 8.3 / - |
| Ink-3 | 5.1 / 5.5 / - | 7.3 / 6.6 / - |
| Live | 6.1 / 6.6 / 5.6 | 7.7 / 7.0 / 5.6 |
| Ok | 4.9 / 5.3 / 4.6 | 8.6 / 7.8 / 6.2 |
| Bad | 5.1 / 5.5 / 4.7 | 7.6 / 6.9 / 6.0 |
| Wait | 5.6 / 6.1 / 4.8 | 8.3 / 7.5 / 6.3 |
| Warn | 4.7 / 5.0 / 4.5 | 9.6 / 8.7 / 6.8 |
| Idle (own tint: `--tint`) | 4.7 / 5.1 / 4.5 | 7.7 / 7.0 / 6.3 |
| Pin, a non-text glyph (3:1) | 3.8 / 4.1 / - | 9.3 / 8.5 / - |
| Edge, a non-text edge, under the 3:1 a field's border needs: paper / panel / fog | 1.3 / 1.4 / 1.4 | 1.8 / 1.7 / 1.7 |
| Log text, then line numbers, on the log ground | 11.3, 5.8 | 15.2, 7.5 |

**Lamps** (`ui/Icon.jsx`) carry status by shape as well as colour: a filled disc with a knocked-out check for Succeeded and idle agents, with "!" for Succeeded with issues, with a cross for Failed and offline agents, and with two bars for Pending approval; a ring with two bars for the other waits, with a slash for Canceled, and with a dash for Skipped and disabled agents; a dashed ring for Queued; and three dots chasing each other on a circle for Running and busy agents, which keep moving under reduced motion. Below 20px the dots are thicker and keep a fixed distance, so they stay three dots. Every lamp sits beside its word ([section 2](#status-labels)), so colour is never the only signal.

### Type

Two faces, both bundled from their `@fontsource-variable` packages under OFL-1.1, so they render the same on every system and in the screenshots. Geist is the text and heading face. Geist Mono is for what is read character by character: build numbers, SHAs, token prefixes, paths, log lines and variable names. A branding, or the user's **Font** preference, can replace Geist with Montserrat, which is bundled too, or with the system's sans face.

| Role | Face | Size / line height | Weight | Use |
|---|---|---|---|---|
| Page title | Geist | 19 to 23 (fluid) / 1.2 | 700 | The one h1 per screen, including the run title |
| Figure | Geist | 19 to 22 (fluid) / 1.2 | 700 | The number of a key figure tile |
| Dialog title | Geist | 17 / 23 | 800 | Dialog titles |
| Section | Geist | 15 / 21 | 700 | Section headings over a list |
| Body | Geist | 14 / 1.45 | 400; 600 for names | Rows, navigation; buttons and fields are 13 |
| Small | Geist | 13 and 12 | 400; 600 for labels and chips | Second lines, meta, table headers, hints, chips |
| Code | Geist Mono | 12.5 / 20 | 400; 600 for build numbers | Logs, SHAs, build numbers, paths |

Figures are tabular wherever they align or update. Copy is sentence case, apart from the sidebar's group labels and one line on the sign-in page, which are set in capitals.

### Layout

**Shell.** A 248px sidebar on fog holds, from the top: the mark and the wordmark ("Minzo Dev", or the branding's own logo and application name) with the round button that folds it to a rail on its right line, then the categories of [section 1](#1-layout-and-navigation) as items with an icon under 11px semibold capital group labels in ink-3 that are disclosure buttons with a chevron. The current page has live text on the live tint with a 3px accent bar at its left, and the Dashboard item carries the only count, in a wait-coloured badge. Guide and the account menu (the user's initials, opening My account and **Sign out**) are not in the sidebar; they sit at the right of a 52px top bar over the screen (rebrand), with the project switcher at its left. The sidebar stays in view while the screen scrolls. The screen sits on paper with a 20px top padding and a 16 to 44px side gutter, and has no maximum width ([Width](#width)). At 900px and below the sidebar folds behind a **Menu** button in a 52px top bar and opens as a full-height drawer over a scrim.

**Page head.** The project switcher, a small semibold ink-2 button with the project's name and a chevron, is in the top bar; on a phone and on the run page it stands above the h1 ([section 1](#1-layout-and-navigation)). The h1, a line about the data in ink-2 under it, and the screen's actions at the right. Item pages (a pipeline, an environment) lead with a 38px round back link. The run page and the pipeline page follow the title with a line of facts: separate phrases with the values in ink, never joined by middle dots. The "•" in a run title stays, because it is the run's documented title ([Run titles](#run-titles)).

**Lists.** Every list sits in a card: the panel surface, a 1px rule-coloured edge, a 10px radius and a slight shadow, which the dark theme drops. Rows are ruled in `--rule`, highlight on hover and are led by their lamp; the object's name is in 600 ink and is the row's link, and a second line in ink-2 carries its context. Times and durations are right-aligned in tabular figures. Table headers are 12px ink-2, with no band and no zebra stripes. A table that does not fit scrolls inside its own frame, at most 70% of the window high with its header always in view, so the page never scrolls sideways. Approvals and failing pipelines are stacked items: a bold title, a meta line, an instruction quote behind a 3px rule, and the error line in the code face.

**Tabs** are pill buttons; the pressed one has live text on the live tint with a 2px accent underline. Tabs that are separate addresses, such as Agents and Pools, are links in the same pills, and the current one has `aria-current="page"` and the same look. **Buttons:** the one primary action per view is filled in the brand colour, and the others are outlined in `--edge`. A destructive action is outlined in red and confirmed by name. Button text names the action, with no arrow. Buttons and fields are 30px tall, and 44px below 640px.

**Run page.** When an approval waits, the review banner sits above the header on the wait tint, with its **Review** button. The header leads with a 30px lamp, the run's title and a line of facts, and carries **Run new** and an overflow menu. A retention banner, an info bar on the panel surface, sits under it. The Summary card is a bordered panel with the trigger line in 17px, the branch and sha, **View change** and **Parameters**, and the Repositories and Related cells. The stage cards stand in `dependsOn` columns on a plain canvas, each a bordered 250px card with a 22px lamp, its facts in ink-2, one per line, and a chevron that expands it; a 3px line joins each dependency's card to the stage's, green into a stage that was reached, blue into the running stage, red into a stage that failed, dashed rule-grey into a stage not reached, with a dot where it meets a card and no arrowheads. Below 640px the cards stack and the line runs down the left edge. The **Jobs** sub-tab is a workbench: the list on the panel surface beside the log pane, which is set in the code face on the dark log ground.

**Dialogs** (every create and edit form, the queue dialog, the review panel and every confirmation) open centred over a scrim; see [Overlay layer, dialog, rail and tabs](#overlay-layer-dialog-rail-and-tabs). Toasts are filled in the brand colour, at the bottom right.

**Sign-in** is one split card centred on fog: the mark, the wordmark and the form at the left, and a dark panel that says what the product is at the right. At 900px and below the dark panel drops under the form.

Radii step down with the size of the thing: 10px for cards, dialogs and the jobs workbench, 6px for controls, 3px for chips. A branding can set another corner radius. Floating things (dialogs, menus, popovers, toasts) carry a large shadow, and a card a slight one.

### Overlay layer, dialog, rail and tabs

M14d put every menu, list and modal on one layer, so that nothing is clipped by a dialog body or a scrolling table. This is what was built.

- **Popover** (`ui/Popover.jsx`) is the one floating panel under every overflow menu and every select. It is a manual popover (`popover="manual"`), so it lives in the browser's top layer: no dialog body or table frame clips it, and it sits above an open modal dialog. The parent owns open and closed. The panel closes on a pointer-down outside it and its trigger, when focus moves outside both, on Escape and when the user navigates (`useDismiss` in `hooks.js`; the shell hides open panels before it navigates). The trigger counts as inside, so a click on it toggles. The panel is on the panel surface with a 1px edge border, the float shadow and the control radius, scrolls past its height limit (256px unless the part sets another) and fades in over 120 ms.
- **Placement** (`lib/place.js`, a pure function) puts the panel below its anchor when it fits, else above when there is more room there, else below with its height cut so the list scrolls. A select's list is as wide as its field, a menu's is at least 176px wide and ends at the button's right edge, and the left edge is kept 8px inside the window, so a list stays inside the viewport at 1280 and at 360 pixels. The position is written with CSSOM property sets, which the CSP allows, and follows resize, scroll and size changes. Under a Text size other than Default the root carries CSS `zoom`, so `getBoundingClientRect` answers in screen pixels while `top` and `left` are read in zoomed CSS pixels: `cssRect()` and `cssViewport()` in `lib/place.js` divide by the element's `currentCSSZoom`, and the tooltips and the graph edges read rects the same way, so a panel opens at its anchor at every size. A menu may name another `anchor` than its button, as the split **Rerun** button does, so the list opens under the whole control. Full-height and full-width sizes divide their viewport units by `--zoom` for the same reason.
- **Dialog** (`ui/Dialog.jsx`) is the only modal. It is a native `dialog` opened with `showModal`, so the page behind it is inert, and it is centred by the dialog's own auto margins. It has four sizes by purpose, each capped at the window width less 32px: `sm` 440px for confirmations and short questions (Renew, Rotate, Delete), `md` 560px, the default, for forms, and `lg` 720px for the role editor and the variable group editor; `full` 960px for My account, which opens maximized. A form (`md`, `lg`, `full`) can be resized by the grip in its corner. Below 640px a form fills the screen and a confirmation (`sm`) stays a centred card. The classes that make this live in `Dialog.jsx`; `app.css` holds only the scrim. The header holds the title, a **Maximize** icon button and a **Close** icon button. Maximize fills the window less a 24px margin and turns into **Normal size**, which goes back to the size before; it is hidden below 640px. The body scrolls. A form also has a footer, with the primary action and Cancel, that stays in place; a dialog that only shows something (a value shown once, a detail) has no footer. It fades in with a 4px rise over 160 ms, and not at all under reduced motion. Focus goes to the first field and is trapped, and returns to the opener, or to the main region when the opener is gone. The native `cancel` event is kept: Escape closes the dialog through it unless a call is running, so a value that is shown once is not lost to a stray key. `Dialog` does not use `useDismiss`; an open list inside it stops Escape in the capture phase, so the first Escape closes the list and a second closes the dialog.
- **Sidebar** rows are 32px (44px below 640px). The current page has live text on the live tint, the accent bar and `aria-current="page"`. Category headings are 11px semibold capitals in ink-3, buttons with a chevron that turns when the category is closed. The rail is 56px wide with 40px icon buttons 4px apart ([Rail, tooltips, stage cards and the log pane](#rail-tooltips-stage-cards-and-the-log-pane)). The current project is shown by the project switcher, a button whose popover lists the projects with the current one ticked and `aria-current="true"`. Whether the rail applies is decided in script with `matchMedia('(min-width: 901px)')`, the width at which the shell's grid appears, so the drawer layout never shows a rail.
- **Link tabs** (`LinkTabs` in `ui/Tabs.jsx`) are the existing pills as links inside a `nav` named for the pages, 32px tall (44px below 640px), the current one `aria-current="page"`, with live text on the live tint and a 2px accent underline.
- **Project switcher** (`ui/ProjectSwitch.jsx`) is a button and a popover on the same layer: the popover sizes to the project names (at least 240px, the viewport width at most) and the names are shown in full, not truncated, a filter box above 8 projects, rows of 32px (44px below 640px), the current one ticked, and **All projects** below a rule, which opens `/overview`.
- <a id="danger-delete"></a>**Danger delete** (`ui/DangerDelete.jsx`) is the `sm` dialog of a delete that destroys more than the object: a pipeline with its run history, a pool with its agents, a run with its logs and artifacts. It lists what goes for good, says "This cannot be undone." in the bad colour, and, for a pipeline or a pool, holds one field, **Type `<name>` to confirm**, which takes focus; the red button is enabled only when the field equals the name exactly, case included, and Enter submits it then. A run's delete has no field. A blocker (unfinished runs, queued jobs) shows in a warning box with `role="alert"` in place of the field, and the button stays disabled. The call is `DELETE <path>?force=true` with `{confirm: <name>}`, or a plain `DELETE <path>` for a run; a refusal shows in the dialog.
- **Folder tree** rows are a disclosure button with a folder glyph and an overflow menu at the row's end holding the items the caller may use (**Rename**, **New pipeline**, **New folder**, and **Delete folder** for a folder with a record); the delete and the rename each open a dialog that names the folder.
- **Renew** is a small dialog: four segments with visually hidden radio buttons, each a bold number over "days", the chosen one filled in the brand colour and an unavailable one dimmed; one pair of lines for the current and new date; one line for a used-up token and one for unavailable segments.
- **New folder** is a form dialog with one path field whose hint names the rules.

### Rail, tooltips, stage cards and the log pane

M14e changed the rail, added tooltips and gave the run page its own parts. This is what was built.

- **Rail.** The group list scrolls with no scrollbar in the rail (`scrollbar-width: none`, and the WebKit bar hidden), and a 14px fade at the top or bottom edge, drawn with a CSS mask, shows only where there is more to scroll to; the wide sidebar keeps a thin bar. A category is a 1px hairline with 6px margin above its icons, with no toggle. Items are 40px icon buttons 4px apart. The user's button is not in the rail but in the top bar: a 36px round button with the initials, which opens a menu on the popover layer.
- **Tooltips.** `ui/Tip.jsx` gives an icon-only control a `data-tip` attribute and its `title`. The tip is a `::after` of the control, shown on hover and keyboard focus except while the control's own menu is open, `position: fixed` to the right of the control and centred on it, ink on paper, 12px, above the drawer and the toasts (`z-index` 70). Its position is written as two custom properties (`--tip-x`, `--tip-y`) with CSSOM when the pointer or focus arrives, which the CSP allows; that is the only script. No scroller clips it.
- **Log pane tokens.** The pane is dark in both themes. Besides `--log`, `--log-ink` and `--log-dim` ([Colour](#colour)) it has `--log-cmd` (`#8fc2ff`, a `##[command]` line, 7:1 on both grounds), `--log-hit` (`#f2cf5b`, a search hit) and `--log-hit-now` (`#ff9d4d`, the hit the reader is on), each one value in both themes. The lamps on the pane take the dark theme's signal colours in either theme (`.log-lamps`). An error or warning line has a 3px bar and a faint tint; a section or group line is bold; the line-cap marker is dim and italic.
- **Log lines.** Line numbers sit in a gutter at least 3 digits wide, in tabular figures, and are copy-link buttons. A group header has a disclosure arrow that turns when it opens and, when closed, the number of lines inside.
- **Stage cards** are bordered cards, not ruled rows, because they sit in a graph; their expanded part holds the jobs and the rerun buttons, in the page's usual button styles (a split button for **Rerun just this stage**).

### Principles
### Review against the generic defaults

| Default | Used? | Decision |
|---|---|---|
| The shadcn look: Inter, zinc greys, one radius, an icon on every button | No | Geist, a navy palette on a light canvas, radii that step down; Lucide icons on the sidebar's items, icon buttons, search fields and facts |
| SaaS card kit: identical rounded cards with soft shadows | Partly | Each section is one card with ruled rows in it, with a hairline edge and a slight shadow |
| All-caps eyebrows above headings | Partly | Only the sidebar's group labels and one line on the sign-in page; a screen's headings stand alone |
| Meta strings joined with middle dots | No | Facts are separate phrases; the run title's "•" is kept as documented |
| Monospace for small data labels | Partly, from the reference | Mono only for what is read character by character: build numbers, SHAs, paths, logs |
| A top bar with search, a bell and an avatar | Partly | The top bar holds the project switcher, the Guide and the account button; search belongs to each list |
| KPI tiles and sparklines | Partly | The Dashboard and the Overview open with key figures over a named window; the items themselves follow |
| The reference's product name | No | The product name stays our own ("Minzo Dev", ADR 0032), and the reference's mark is redrawn as the house mark |

Not ported from the reference, because the API has no data for them or they would change a documented behaviour: stage pass-rate bars on the pipeline page, the per-run duration chart, a pool page with its own tabs (Pools and Agents are two pages under one strip of links), Active and Disabled tabs on Users, the roles list-and-editor split view, approve and reject on the Dashboard (decisions stay on the run page, [section 7](#7-approvals-on-the-run-page)), and expandable environment rows.

## 20. Guide

Routes `/guide` and `/guide/{page}`. Permission: `guide.view`, judged over every role the user holds; the Guide needs no project and is read-only. Since 2026-12-23 it holds the whole documentation, every page of `docs/` but the migration guides, the decision records and the plans, so there is no separate documentation site.

- **Page tree:** at the left of the home and of every page, where the content is 900px or wider at the chosen Text size: **Guide home**, then the documentation sections in order (Get started, Writing pipelines, Deploy, Operate, Runbooks, APIs, Architecture, Contribute) with their pages, then **Tasks**, one fold per category with its count. The page in view is marked, and a task's category is open. The tree stays in view while the page scrolls and scrolls on its own when it is longer than the window. Where there is less room it is a **Guide pages** fold above a page's text, which closes when a link in it is followed.
- **Home:** the documentation pages, grouped by section, as cards; then the page of every task the server has a manifest for, from [tasks/](tasks/README.md), grouped by category in the README's order, each group with its count. A task not in this build, and its page, is left out. Each task row shows the name and the purpose, and a click anywhere on it opens the task's page. One search (the `/` key goes to it) covers the documentation pages' titles and the tasks' names and purposes and marks what it found; **Enter** opens the first result. The buttons **All**, **Documentation** and one per task category, each with its number of matches, narrow the list. The search and the category are kept in the address (`?q=&category=`), so **Back** returns to the same list.
- **Plugin tasks:** the Guide lists only the built-in tasks. The imported plugin tasks are listed, and imported, on the [Tasks](#13-tasks) screen; a plugin task has no Guide page yet (TD-220).
- **Page:** the page's title with a **Back** button (arrow-left, aria-label "Back to the Guide") to its left, a link back to the Guide, and for a task its category, which opens the home with that category, or for a documentation page its section. Where the text beside the page tree is 1040px or wider (about a 1700px window at the default Text size), measured at the chosen Text size, **On this page** stays to the right of the text: it lists the page's sections, marks the one in view and shows that section's own headings; where there is less room it is a fold above the text. Every code block has a **Copy code** button, and a heading shows a button that copies the link to it on hover or focus. The foot leads to the previous and the next page of the same category, or, for a documentation page, of the page tree, from one section on into the next. A table grows with the page, with no scroll box of its own. Headings, paragraphs, lists, tables, inline code, emphasis, links and code blocks render as React elements; any markup in a page shows as text, except the empty `<a id="…"></a>` a page uses as a link target. A Mermaid chart shows as an image of the theme in view, drawn when the server was built ([development.md](development.md#build-and-test)), because the CSP refuses the inline styles a chart drawn in the page needs. It is scaled to the text, with **Open the chart at full size** under it, which opens the SVG in a new tab, and its source in a **Chart source** fold. A chart that does not load shows its source instead. A link to another Guide page opens it in the Guide, and a link to the same page scrolls to the heading. A link to a page outside the Guide renders as plain text. **Back** goes to the Guide home, with the search and the category last used there, however many sections or pages were visited since; the browser's own Back still steps through them.
- **Data:** `GET /api/guide` (the task list with each task's category, tier, purpose and availability, the references and the page tree's sections), read once for the tree, the home and the page's foot; `GET /api/guide/{page}` (one page as a tree of blocks), read once; and `GET /api/guide/charts/{file}` for each chart image ([api/rest.md](api/rest.md#guide)). The server embeds the pages when it is built, so a changed page reaches the Guide with the next server build, and nothing under `docs/migration/` is included (ADR 0022).

## 21. The New pipeline wizard

Route `/p/{project}/pipelines/new` (route name `pipelines-new`). Permission: `pipelines.create` in the project. The page replaced the New pipeline dialog in M14e: the **New pipeline** button on Pipelines (in the header and in the empty state) opens it, and the sidebar item Pipelines stays current while it is open. A user without `pipelines.create` sees no button, and the route answers "You do not have permission to create pipelines in `<project>`. Ask an administrator for a role that allows it." The design is in ADR 0026.

The page is four steps. A step bar of four underlined bars sits at the top (a tick on a finished step, the active bar in the brand colour; a finished step's bar goes back to it), then the small label and the step's title as the heading, which takes focus when the step changes. The server never writes to a repository: the wizard shows the YAML, the user commits it, and the wizard checks the file the host holds.

| Step | Title | What it does |
|---|---|---|
| 1 Connect | "Where is your code?" | Lists the project's git connections, from `GET /api/connections?project=` kept to the git kinds. Each row has a branch glyph, the connection's name, a small **YAML** chip and one line, the kind's label and the host of the URL (`GET /api/connection-kinds` gives the labels, so the SPA knows no host names). A row goes to step 2. Above the list, at its right, one **Add new connection** link opens the project's Connections screen (`connections.create`; hidden without it), which is where a connection of any kind is made. With no connection: "No git connection in `<project>` yet", with the same link as the action or, without the right, "Ask an admin to add one." |
| 2 Select | "Select a repository" | A filter bar over the connection's repositories: a keywords box, a select to switch connection and a button that clears the filter. The list is `GET /api/connections/{id}/repositories?all=true`, every repository in one call when the step opens or the connection changes; the keywords box filters it in the browser, by path or description in any letter case, as it is typed. When the server cut the list at 2000 (`truncated`), a line says "Only the first N repositories are listed." with **Type a repository path**, which opens the typed form. The repositories are grouped by namespace (the path before the last `/`) in a tree: each folder is a button with `aria-expanded`, a folder glyph and the count, and **Expand all** and **Collapse all** sit above it with a line "N folders, M repositories". Repositories with no namespace come first. A folder starts open while a filter is typed or when there is only one. Each row shows the repository name and, under it, its default branch and description; a click goes to step 3 with `repo` and `branch` set |
| 3 Configure | "Configure your pipeline" | The repository and a **Branch** select fed by the repository's branches (the chosen one always among them), then the starters from `GET /api/starters` in the server's order: an icon, a title and one line each, 8 shown with **Show more** for the rest. A starter goes to step 4. **Existing YAML file** opens a panel instead: a path field that takes any file name, a list "YAML files on `<branch>`" of every `.yml` and `.yaml` file on the branch (`candidates` from a check, at most 500, with "the first 500" when `candidatesTruncated`; over 8 files a filter box narrows the list by path; a click picks the file and checks it; "Listing the YAML files on `<branch>`" shows while the first check runs, and when the check fails the typed path is the way in), **Check**, **Continue** (enabled when the file exists on the branch) and, when it is missing or does not compile, its diagnostics. When the path in the field is not on the branch, the check made as the panel opens puts in a listed file whose name holds "pipeline", else the first listed |
| 4 Review | "Review your pipeline YAML" | On the left the YAML, read-only with line numbers, with **Copy YAML**, **Download**, **Edit**, **Check YAML** and, once edited, **Discard edits**. On the right the form: **Name** (one to 100 characters, names ignore case), the **Folder** picker, **YAML path** and **Branch**, a status line, **Check again**, and the buttons **Save** and **Save and run** |

**Query state.** The address holds the state, so Back and reload work: `?step=connect|select|configure|review`, `&connection=<name>`, `&repo=`, `&branch=`, `&template=<starter id>`, `&path=` and `&folder=`, the folder the Review step starts with. A step that asks for more than is chosen goes to the furthest step the state allows, and a `connection` that is not one of the project's git connections is dropped. A new connection clears the repository, branch, template and path; a new repository clears the branch, template and path; a new template clears the path; a new branch keeps the template. The edited YAML is not in the address: it is kept in session storage under `ci.wizard.<project>.<template>.<path>`, in the browser only, and lasts until the tab closes. When storage is blocked the edit lasts until the page closes.

**A typed path instead of the list.** When the connection kind has no list (`generic-git`, `listable: false`) or a list call fails for a reason other than a rate limit, step 2 swaps the filter bar for a **Repository path** field with **Check**. A `429` is not a failure of the list: step 2 keeps the list it has, shows "The git host is limiting calls. Try again in a minute." with a **Retry** button, and does not switch to the typed path. Check calls `POST /api/projects/{p}/pipeline-checks` with the connection and the path; the answer holds the default branch and up to 50 branches, so a typo is caught here, and a branch select appears with the default selected. A repository the host cannot read is a message beside the field. The demo seed's connections point at a closed port, so a seeded server shows this field.

**Starters and the YAML.** A starter's text comes from `GET /api/starters/{id}`; every starter names the pool `linux`, which the user renames before committing. The Review step offers it as a file to commit as `pipeline.yml`. **Edit** turns the view into a text area; **Check YAML** posts the text with the connection (`{yaml, connection}`), so repository resources of that connection and their templates are read as a run reads them, and shows "The YAML compiles." or the diagnostics. An existing file's text comes from the file check, and a file over 256 KiB is cut with a note.

**The status line and checks.** One line says what the server saw at the branch head:

| State | Starter | Existing file |
|---|---|---|
| Not checked | "Commit this file to `<repo>@<branch>` as `<path>`, then Save. The server never writes to your repository." | "Check again to read `<path>` from `<repo>@<branch>`." |
| Missing | "`<path>` is not in `<repo>@<branch>` yet. Commit it, then check again." | "`<path>` is not in `<repo>@<branch>`." |
| Compiles | "The file exists and compiles." | "Found at `<path>`, compiles." |
| Does not compile | "The file exists but does not compile." The diagnostics follow | "Found at `<path>`, but it does not compile." |

**Check again** calls `POST /api/projects/{p}/pipeline-checks` with the connection, repository, branch and path ([api/rest.md](api/rest.md#post-apiprojectsppipeline-checks)). An existing file is checked when the step opens. A check belongs to one connection, repository, branch and path: changing the branch or the path makes it stale.

**Save and Save and run.**

- **Save** is always allowed (one to 100 characters in the name is the only rule). It calls `POST /api/projects/{p}/pipelines` with the name, connection, repository, default branch, YAML path and folder, and opens the pipeline's page. Registration accepts a missing or broken file and records `rulesError`. A `409` for a name in use shows under the name field.
- **Save and run** needs `runs.queue` (the button is hidden without it) and a check made for the current branch and path that says `ok`: the file exists and compiles at the branch head. A stale check does not count. It saves, then queues a run of the branch (`POST /api/projects/{p}/pipelines/{id}/runs`) and opens the run page. When the queue call fails after the save, a toast says "Saved `<name>`, but its run was not queued." with the server's message, and the pipeline's page opens. While it is not allowed the page says "Save and run needs the file to exist and compile at the head of the branch. Commit it, then check again."

**A new connection.** **Add new connection** opens the Connections screen as usual; the user adds the connection there and returns to the wizard by hand.

**Phones.** At 360px the step labels shrink, each list row is a full-width button at least 44px tall, and the Review form sits under the YAML; on a wide window it sits beside it.

## 22. Notifications

Route `/p/{project}/notifications` (route name `notifications`). Sidebar: **Project settings**, after Library. Permission: `notifications.view`; the controls below need `notifications.edit` and are hidden without it. The server checks every call. Design and delivery rules: ADR 0036; routes: [api/rest.md](api/rest.md#notifications). The screen uses the existing components only (`PageHeader`, `Panel`, `Table`, `Chip`, `Dialog`, `Confirm`, `OverflowMenu`, `Field`) and adds no pattern.

The header reads "Notifications" with the line "Tell people when something in `<project>` needs them: by email, in Slack, Teams, Discord, Google Chat or Telegram, or in any system that takes a webhook." and, with `notifications.edit`, a primary button. Two tabs follow, **Channels** and **Subscriptions**, both refreshed every 15 s; the button is **New channel** on the first and **New subscription** on the second.

**Channels.** Data: `GET /api/projects/{p}/notifications/channels`. Columns: name with its kind below it ("Email", "Slack", "Microsoft Teams", "Discord", "Google Chat", "Telegram" or "Webhook (JSON)"), **Sends to**, **Status**, and the row actions.

- **Sends to** lists an email channel's recipients. A Telegram channel reads "Chat `<id>`, bot token: Set"; every other kind reads "Webhook URL: Set". The URL and the token are write-only and never reach the page.
- **Status** holds a chip (**Active**, or **Disabled**), then what became of the newest message: "Nothing sent yet", "Last message sent" with its time, or "Last message failed" in the error colour with the reason below it in monospace. "n waiting to be sent" shows while a message is queued or waiting for a retry.
- **Send test** sends one test message through the channel now (`POST …/channels/{id}/test`). While it runs the row says "Sending a test message..."; then it keeps the result under the status, as a live region: "Test message sent." or the receiver's reason, such as "the webhook answered 400: invalid_payload". The result stays until the page is left.
- **Edit** opens the channel dialog; the overflow menu holds **Delete**, after a confirmation that says its subscriptions and waiting messages go with it.
- With no channel the section says "`<project>` has no channels yet. Add one, then subscribe it to the events it should hear about." and offers **New channel**. When an email channel exists and the server has no mail settings (`emailConfigured` is false), a warning above the table says so and that an administrator sets email up on Organization preferences > Email.

**Channel dialog.** New channel: **Kind** (Email, Slack, Microsoft Teams, Discord, Google Chat, Telegram, Webhook (JSON); Slack first), **Name** (1 to 100 characters), then the kind's fields: for email **Recipients** (one address per line, up to 20); for Telegram **Bot token** (a password field) and **Chat id**, whose hint says how to read it from `getUpdates`; for every other kind **Webhook URL** (a password field). The hint of the URL says where the app creates it, for example "In Discord, Server Settings › Integrations › Webhooks › New Webhook › Copy Webhook URL.", and that it works like a password: stored encrypted and never shown again. Then **Send to this channel** (on by default; off disables the channel without deleting it). The edit form cannot change the kind, and shows the stored URL or bot token as "Set" with a **Replace** button, never a value; it is sent only when replaced. A chat kind's URL must be on that app's host ([notifications.md](notifications.md#keeping-the-urls-and-tokens-secret)).

**Subscriptions.** Data: `GET …/subscriptions`. Columns: **Channel**, **Applies to** ("All of `<project>`" or "Pipeline `<name>`") and **Events**, as one small tag for each. **New subscription** (disabled with the title "Add a channel first" while there is no channel) opens a dialog of **Channel**, **Applies to** (the whole project, or one pipeline of it) and **Events**: five checkboxes, each with a line saying what sends it. **Run failed** is checked at first; **Run succeeded** is off by default. **Agent offline** applies to the whole project, so it is hidden while a pipeline is chosen. **Create subscription** is disabled with no event checked. **Edit** changes the events only; to move a subscription to another scope, delete it and make a new one. An empty section says "Nothing is sent yet. A subscription picks the events a channel hears about, for the whole project or for one pipeline."

Accessibility: every control has a visible label; the row buttons carry the channel's name in their accessible names ("Send a test message to `<name>`", "Edit `<name>`"); dialogs are the shared `Dialog` and `Confirm` (focus trap, Escape, focus returns to the opener); the test result and the mail warning are `role="status"`.

## 23. Retention

Added 2026-11-01 (ADR 0037). Three places edit one policy, with one shared form (`PolicyPanel` in `screens/Retention.jsx`) built from existing parts only: the `Panel`, `Field`, `Table` and `Diagnostics` components and the tokens of section 19.

**Pattern: policy form.** Four labelled text fields, in three columns from 1080px, two from 640px and one below that: **Keep the newest runs** (runs per pipeline), **Keep runs for** (days after they finish), **Keep cache entries for** (days after they are saved) and **Cache size limit** (MB per pipeline). The project and global forms add a fifth, **Production environments keep** (newest passing releases per production environment, ADR 0061), not shown on the pipeline form. An empty field inherits, and its placeholder says what it inherits ("Inherits 30", "Inherits no limit"; the production field shows "Inherits 1", and `0` there means off, not no limit); `0` on the other fields means no limit. Under the fields a status line states in a sentence what the form would do (for example "A finished run is deleted only when it is beyond the newest 20 runs of its pipeline and finished more than 30 days ago.", or "Every finished run is kept."), or names the first invalid field. A second line lists what is always kept: pins, an environment's current deployment and its newest kept releases, redeploy sources, runs another run uses, unfinished runs and the newest successful run of a pipeline. Buttons: **Save policy** (`retention.edit`; hidden without it, and the fields are then read-only), **Preview deletions** (`retention.view`; on the global default policy `retentiondefaults.edit`, which its preview route needs) and, on a project or pipeline that has an override, **Remove override** (a save with every field empty; toast "Override removed"). A saved policy toasts "Retention policy saved".

**Dry run.** **Preview deletions** posts the four shared fields as they are, saved or not, to the level's `…/preview` route ([api/rest.md](api/rest.md#retention)) and shows a result line ("This policy deletes 12 runs now, freeing 46.0 MB of artifacts." or "This policy deletes no run now.") and a table of the oldest 100 runs: pipeline, run (a link to the run page), result, finish time and artifact size, with "Showing the oldest 100 of N." below it. Editing a field clears the result, so a result always matches the form. Nothing is deleted by the preview; the leader's next pass deletes what the saved policy lists.

**Project screen** (`/p/{project}/retention`, route `retention`, sidebar group Project settings; shown with `retention.view`). The header reads "Retention". Two tabs: **Policy** (the default) is the policy form with the project's override; **Storage** shows four figures (artifacts, cache, logs and runs) and a table of the same by pipeline, each pipeline a link to its page. Logs are marked "estimated": the server counts stored lines and sizes each at 100 bytes, and a note under the table says so.

**Pipeline override.** The **Retention** button of the pipeline's YAML editor (shown with `retention.view`) opens the dialog "Retention of `<name>`": the same form with the pipeline's override, inheriting from the project; the dry run covers that pipeline only.

**Global default** (the **Housekeeping** tab of Organization preferences, shown to `retentiondefaults.view`; editing needs `retentiondefaults.edit`). It is also reachable on its own at `/organization/retention` (route `retention-default`), the fallback that keeps the Organization preferences sidebar item current. **Default policy** is the form (without Remove override). **Log retention** is an editable field, "Purge log lines after N days" with **Save log retention** (`PUT /api/retention/logs`, `retentiondefaults.edit`): it sets how long the log lines of a finished run are kept even when the run itself is kept, overriding `MZ_LOG_RETENTION_DAYS`; 0 keeps them for ever; until set, it follows the env var. **Artifact retention** is two editable fields with **Save artifact retention** (`PUT /api/retention/artifacts`, `retentiondefaults.edit`): "Prune artifacts after N days" (0 keeps them for ever) and "Newest successful runs that keep artifacts" per pipeline; these are admin settings with a built-in default (30 days, 10 runs), no env var. The global dry run covers every project.

## 24. Database backups

Since 2026-12-09 the **Backups** sidebar menu holds two items: **Database backups**, described here, and **Audit log backups** (`/backups/audit-log`, routes `audit-backups` and `audit-backup-destinations`). Audit log backups uses the same Jobs and Destinations screens, filtered to audit jobs (`kind: audit`): its job form has no keep count (every file is kept), its history has an **Entries** column (`auditFromSeq` to `auditToSeq`), shows "No new entries" for a run that found nothing, and has no Restore. Its files are opened with Load backup on the Audit log ([section 15](#15-audit-log)). The Destinations tab lists the same destinations on both screens. The backup permissions (`backups.view`, `backups.manage`, `backups.restore`) govern both screens; the role editor lists them under Backups › Database backups. The old `/organization/backups` and `/organization/audit-backups` addresses redirect to `/backups/database` and `/backups/audit-log`.

Added 2026-11-05 (ADR 0047, operator guide [backup-and-restore.md](backup-and-restore.md)); one screen since 2026-11-10 (ADR 0049). **Database backups** is an item of the **Backups** menu (`/backups/database`), shown with `backups.view`, in `screens/Backups.jsx`. Every tab has the header "Database backups" and the `LinkTabs` pills **Overview**, **Jobs** and **Destinations**. Each tab is its own address, so `/backups/database/jobs` and `/backups/database/destinations` open their tab, and the sidebar item stays current on all three.

**Overview** (`/backups/database`, route `backups`). Data: `GET /api/backups/database` every 60 s and `GET /api/backups/jobs` every 30 s. At the top, three facts: the database name, its size (the large number) and the PostgreSQL version. Below, the **Table sizes** table: every table of the server's schema, largest first, with total, data, indexes and estimated rows, a thin brand-coloured bar under each name for its share of all the tables (the one visual of the screen), and a closing row "All `<n>` tables" with the sums. Then the **Backup jobs** panel: each job's last backup (status chip and time), its size, and the next run ("Disabled", or "Not within a year"). With no job it says so and links to **Jobs**.

**Design plan.** Nothing new is introduced: the tokens of section 19, and the Tokens and Notifications pattern of a page header with the create button, one `Table`, forms in a `md` `Dialog`, and row actions as icon buttons. Status uses `Chip` with the existing lamps (Queued, Running, Succeeded, Failed; Enabled and Disabled for a job). Schedules show as the cron in `code`, under a column headed "Schedule (UTC)", because jobs run in UTC. The one loud moment is the restore, a danger dialog. It has the warning box (`warn-tint`), says what is lost, names the key fingerprint the file must match, waits for the database name to be typed, and adds the master key acknowledgement only when the server asks for it. Copy names actions by what happens: **Add destination**, **Test**, **Run now**, **Restore database**.

**Destinations** (`/backups/database/destinations`, route `backup-destinations`). The table lists name, type (**S3 bucket** or **Local folder**, ADR 0050), location (the bucket or the folder), prefix, region and endpoint ("Default" when empty, a dash for a local folder), and the number of jobs. With `backups.manage`, **Add destination** opens the form: name and a **Type** select, then only that type's fields. S3 bucket: bucket, prefix, region, endpoint; the hints say the artifact bucket is refused and that empty uses the artifact store's settings. Local folder: a warning box that the backup sits on the database's host and should be copied elsewhere, and **Folder**, a path under `MZ_BACKUP_DIR`. The job form names each destination with its bucket or folder. The row's icon buttons are **Test** (a toast says whether the probe object was written and deleted, or the store's error), **Edit** and **Delete**. Delete is refused while a job uses the destination. No credential field exists.

**Jobs** (`/backups/database/jobs`, route `backup-jobs`). The table lists name (a button that opens the history), destination, schedule, keep, state and the last backup's status and time ("Never run" before the first). **Add backup job** is disabled until a destination exists. The form has name, destination, schedule (default `0 2 * * *`), keep the newest backups (default 7), **Run on the schedule**, and the public key. The row's icon buttons are **History**, **Run now** (toast "Backup of <job> queued"), **Edit** and **Delete**.

**History** is a `lg` dialog. It shows the key fingerprint and destination, a **Run now** button, and a table polled every 5 s: started, duration, size, object key (or the error of a failed run), and status, with a "Safety" note on the safety backup a live restore took. With `backups.restore` and every permission at All on the global role, as the Admin role holds them, a succeeded row has **Restore**: the restored users and roles replace today's, so the server refuses anyone else with `403 escalation`.

**Restore** asks for the private key file and the typed database name. **Restore database** stays disabled until both are given. The server's refusals (wrong key, missing object, newer schema, and a 409 `not_verifiable` for a backup this server cannot check it wrote, which is restored with `minzo-server restore` on the host instead) show in the dialog. Once accepted, the dialog says the server is restoring and restarting.

**Maintenance banner.** While a restore runs, every API call answers `503 maintenance`. `lib/api.js` raises the window event `minzo:maintenance`, and the shell shows a warning line above the page, "The database is being restored from a backup. Minzo Dev restarts when it is done; reload the page in a few minutes." The line goes away with the next successful call.

## 25. Sign-in and two-step sign-in

Added 2026-11-06 (ADR 0048, set-up guide [sso.md](sso.md)).

**Design plan.** Nothing new is introduced: the tokens of section 19, the Backups pattern for the admin screen, and the sign-in page's card for the extra steps. The one decision is order on the sign-in page: when a provider is enabled its buttons come first, because that is how most people sign in then, and the password form follows under a hairline rule reading "or with a local account". The QR code is drawn in the browser as one SVG path (`lib/qr.js`, `ui/QrCode.jsx`), black on white in both themes so cameras read it, with the key in monospace beside it for typing. Copy names the feature "two-step sign-in" and the actions **Set up**, **Turn on**, **Turn off**, **Verify code**, **Reset two-step sign-in**.

**Sign in** (`/login`). Provider buttons ("Sign in with Corp", or the provider's label) start `POST /api/auth/oidc/{id}/start` and go to the provider. A `?sso_error=` code shows as a plain sentence above the form. A refused sign-in says "Username or password does not match. Check both and try again.", except for an account with single sign-on only: that one is told to use the provider button. A right password for a user with a second factor turns the panel into **Enter your code**: one field that takes the 6-digit code or a recovery code, **Verify code**, and, once the five-minute token has expired, **Back to sign in**.

**Set up two-step sign-in** is a page outside the shell, like Choose a password, shown when `/api/me` answers `mfaEnrolmentRequired` or any call answers `403 mfa_enrolment_required`.

**My account** gets a **Two-step sign-in** panel between Password and API tokens. Off: a line saying what it adds, and **Set up**, which opens a dialog: the QR code, the key with Copy, the code field and **Turn on**; then the ten recovery codes in a two-column monospace list with Copy and **I saved the codes**. On: how many recovery codes are left, and **Turn off** (asks for a code) unless an admin requires it. An account without a password says its provider asks for the second step.

**Sign-in** (folded into Organization > Organization preferences as its **Single sign-on** (`auth.view`), **MFA** (`mfa.view`) and **Security** (`security.view`) tabs, ADR 0057). The same screens still answer three fallback routes, all headed "Single sign-on": **Providers** (`/organization/sign-in`, route `sign-in`), **Two-step** (`/organization/sign-in/two-step`, route `sign-in-two-step`) and **Policy** (`/organization/sign-in/policy`, route `sign-in-policy`), with the same permissions. A holder of some of them sees the tabs they can read. `/admin/users/sso` and `/admin/users/mfa` redirect here.

**Single sign-on tab.** **Add provider** for `auth.manage`. First the redirect URI to register, with Copy. The table lists name, protocol, address (the issuer, or the userinfo URL of an OAuth 2.0 provider), client ID, how users are found ("Created on first sign-in", "Linked by email", "N group mappings") and an Enabled or Disabled chip; the row's icon buttons are **Test** (a toast with the result), **Edit** and **Delete**. The provider form is a `lg` dialog: name, **Protocol** (OpenID Connect or OAuth 2.0; it cannot change later), then the issuer URL, or for OAuth 2.0 the authorization, token and userinfo URLs and how the client signs in to the token URL; client ID, client secret (never shown; empty on edit keeps it), scopes, button label, for OAuth 2.0 the names of the userinfo fields (account id, email, display name, username) and whether its email counts as verified, allowed email domains, four checkboxes, and **Group mappings**: the group claim and rows of group, role and project (or Global) with **Add mapping** and **Remove**, where the role list holds the roles that can be used in the chosen place and a role that no longer fits after a change of place must be chosen again; every mapping whose group the token names gives its role.

**MFA tab** (Two-step on the fallback route). First the **MFA requirement** panel: the checkbox "Require two-step sign-in for local accounts" with its own **Save** (`mfa.manage`). Below it a search box and one row per user, from `GET /api/mfa/users`: two-step sign-in On or Off, when it was set up, the recovery codes left, and for `mfa.manage` the icon buttons **Resync** (the two-code dialog) and **Reset** (turns it off and ends the user's sessions). Your own row shows "On My account" instead: the admin paths refuse your own factor (`409 own_account`).

**Security tab** (Policy on the fallback route). Three panels, each saved on its own (`security.manage`). Each number's hint names its unit and the range the server accepts, and a value outside it is refused in the form and again by `PUT /api/auth/settings`.

- **Password policy:** the shortest (12 to 128 characters) and longest (16 to 256) password allowed, the fewest distinct characters (1 to 64; 1 turns the check off), how long a one-time password works (1 to 720 hours), and four checkboxes that require an uppercase letter, a lowercase letter, a digit and a symbol.
- **Session policy:** sign out after no use for (5 to 10080 minutes), sign out after sign-in however active (1 to 720 hours), lock an account after failed sign-ins (0 to 100; 0 turns the lockout off), keep it locked for (1 to 10080 minutes), and the three sign-in attempts a minute: from one address (1 to 100), for one user from one address (1 to 100) and for one user from anywhere (1 to 1000).
- **API policy:** a new token expires after (1 to 365 days) and the longest token lifetime (1 to 365 days).

No session or token can be set to "never" (ADR 0057). The password minimum, the idle timeout, the token lifetimes and the login limits are read by the server from a 5-second cache, so a saved change takes effect within 5 seconds on every replica; the absolute session lifetime and the two switches are read when they are used and take effect at once.

**Resync and reset** (added 2026-11-11, ADR 0051). Nothing new is introduced: the existing Dialog, Field and button styles. A resync always asks for two fields, "Code shown now" and "Next code" (with the hint to wait for a new code).

- **My account**, when on: **Resync**, **Reset** and, unless required, **Turn off**. **Resync** opens "Resync your authenticator app"; success toasts "Authenticator app resynced". **Reset** opens the danger dialog "Reset two-step sign-in?" with Current password and "Code from the app, or a recovery code"; success toasts "Two-step sign-in reset. Set it up again on the new device.", or, when required, reloads into Set up two-step sign-in.
- **Enter your code**, after a refused code: a **Resync** button beside **Verify code**. It turns the panel into **Resync your app** with the two fields and **Resync and sign in**.
- **Users**: **Resync two-step sign-in** beside the reset, shown with `mfa.manage` when the user has it on; both items are hidden on your own row. The reset's text says the user's sessions end.
