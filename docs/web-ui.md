# Web UI

> Status: implemented in milestone M14 ([ADR 0021](adr/0021-web-ui-spa-embed-and-live-logs.md)) and redesigned in M14b, which added the Tokens, Robots, Roles, Projects and Guide screens, the pipeline and environment tabs and approvals on the run page ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)). M14d changed the shell and the overlays after review feedback: names that ignore case, Pools and Agents as two tabs, token renewal, one overlay layer with a centred dialog, a Projects category and an icon rail in the sidebar, pipeline folders that can be created on their own, and no Tasks screen ([ADR 0025](adr/0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md)). The API additions still deferred are listed in [section 16](#16-api-additions-this-ui-needs) with their tech-debt ids, and each screen says what it does without them.

The web UI is the React SPA that `ci-server` serves. This document lists every screen: what it is for, what it shows, which actions it offers, the permission each action needs, and the REST call behind it. It starts with the **Dashboard**, the home screen that shows in one view what is failing, what waits for the user's review, what is deployed where, and whether the agents can take work. [Section 19](#19-visual-design) is the visual design.

Related: [api/rest.md](api/rest.md), [rbac.md](rbac.md), [environments-and-approvals.md](environments-and-approvals.md), [deployment-strategies.md](deployment-strategies.md), [artifacts-and-redeploy.md](artifacts-and-redeploy.md), [agents.md](agents.md), [git-hosts.md](git-hosts.md), [roadmap.md](roadmap.md#m14-web-ui-react-spa).

A call or field that is still deferred carries its tech-debt id, for example ([TD-84](tech-debt.md#register)). [Section 16](#16-api-additions-this-ui-needs) lists every addition, shipped and deferred.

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
10. [Tokens and robots](#10-tokens-and-robots)
11. [Connections](#11-connections)
12. [Library](#12-library)
13. [Tasks (removed)](#13-tasks-removed)
14. [Users, roles and projects](#14-users-roles-and-projects)
15. [Audit log](#15-audit-log)
16. [API additions this UI needs](#16-api-additions-this-ui-needs)
17. [Not in v1](#17-not-in-v1)
18. [Open items](#18-open-items)
19. [Visual design](#19-visual-design)
20. [Guide](#20-guide)

## 1. Layout and navigation

A labelled left sidebar holds the product mark and name, the screens in labelled categories, and at the bottom the Guide, My account and the user row with **Sign out**. The first category lists the user's projects, so the sidebar is where a project is chosen; there is no project select. At 900px and below the sidebar folds away: a top bar shows a **Menu** button, which opens the sidebar as a drawer over the page; Escape, the close button, a click outside it or any navigation closes it, and the rest of the page cannot be reached while it is open. At 901px and wider the whole sidebar can fold to an icon rail.

| Group | Screen | Route | Scope |
|---|---|---|---|
| Projects | One link per project the user can list | `/p/{project}` (its Dashboard) | Project |
| Projects | All projects | `/admin/projects` | Global |
| | Dashboard | `/p/{project}` | Project; its review panel covers every project the user can read |
| Delivery | Pipelines | `/p/{project}/pipelines` | Project |
| Delivery | Environments | `/p/{project}/environments` | Project |
| Agents | Pools and agents | `/agents`, or `/pools` | Global |
| Agents | Tokens | `/admin/regtokens` | Global |
| Agents | Robots | `/admin/robots` | Global |
| Project settings | Connections | `/p/{project}/connections` | Project |
| Project settings | Library | `/p/{project}/library` | Project |
| Administration | Users | `/admin/users` | Global |
| Administration | Roles | `/admin/roles` | Global |
| Administration | Audit log | `/admin/audit` | Global |
| (bottom) | Guide | `/guide` | Any role |
| (bottom) | My account | `/account` | Signed-in user |

- **Which items show.** An item shows when the user holds that screen's view permission somewhere it applies: the catalogue entry whose screen is the item and whose id ends in `.view` ([rbac.md](rbac.md#permission-matrix)). Project items also need a current project. A group with no visible item is hidden. My account always shows. Hiding an item is a convenience: the server checks every call ([Permissions in the UI](#permissions-in-the-ui)).
- **Projects.** The group lists `GET /api/projects` as links, in name order ignoring case: every project for a user with a global role, otherwise the projects where the user holds a role. Each link opens that project's Dashboard. The current project is told by its semibold name, a dot at the row's end and `aria-current="true"`; it is not filled like the current page, because the Dashboard it opens is the current page. When the user may view projects (`projects.view`), the list ends with **All projects**, the manage screen; with more than 8 projects it shows the current one, the first 7 others and **All projects (N)**. A user who may not view projects sees every project in a list that scrolls, and no **All projects** link. The current project is the one in the address, else the remembered one while it is still listed, else the first listed. A project typed in another case in the address is replaced by its stored spelling before any screen reads it, and a remembered project in another case still lands. A project page shows the project's name above its title, as a small link to its Dashboard.
- **Categories.** Each labelled category heading is a button with `aria-expanded` and a chevron that opens and closes its list. Dashboard has no heading and always shows.
- **Icon rail.** At 901px and wider a button at the top of the sidebar folds the whole sidebar to a 56px rail and expands it again. The rail shows the mark, 36px icon buttons that keep each item's accessible name and carry it as a native tooltip, a thin rule in place of each category heading, and Sign out as an icon button; every category list shows, whatever its open state. A project is a letter square named by its project (two projects with one initial are told apart by the name), the current one filled. The rail applies only where the sidebar is a sidebar: the phone drawer ignores it, and widening the window shows the remembered rail again.
- **Sidebar state.** Which categories are closed and whether the rail is on are kept in the browser as `ci.nav`, and the last project as `ci.lastProject`; these are the only values the SPA keeps in browser storage. When storage is unavailable or holds something unreadable, the page still renders with every category open and the rail off, and the state lasts until the page closes.
- **After login** the user goes back to the page that sent them to Login, when it is a path the SPA knows that starts with a single `/` (not `//` or `/\`), so a crafted link cannot send a fresh session to another site. Otherwise the user lands on the remembered project's Dashboard while `GET /api/projects` still lists it, else on the first listed project's. A user with no project sees "No projects yet", which says an administrator must give the account a role; My account and Sign out still work.
- **Dashboard count.** The Dashboard item carries the number of pending approvals the user can decide, across every project they can read, from every page of `GET /api/approvals?decidable=true` every 15 s. It shows only when it is above 0, for a user who holds `approvals.view` somewhere; its accessible name ends ", n approvals waiting for your review" ("approval" when n is 1).
- **Old links.** `/approvals`, the M14 inbox, opens the Dashboard of the remembered or first project. `/tasks`, the Tasks screen removed in M14d, opens the Guide.
- A run has a global route, `/runs/{id}`, so links from the Dashboard, the audit log and git host statuses work without a project.
- Completed actions show a toast at the bottom of the window for 5 s. A failed action never shows a toast: its error stays beside the action.

## 2. Rules for every screen

Every screen is built from the same parts: a page header with the title and the screen's primary action; a toolbar with search and filters above each list; tables with right-aligned numeric columns and at most one row action plus an overflow menu ("More actions for `<object>`"); status chips; create and edit forms in a centred dialog (full screen below 640px); confirmations that name the object; toasts for completed actions; and empty states that say what to do next. A choice of an existing object (pool, environment, project, role, user, connection, pipeline or folder) is a searchable select fed by the API, never a free-text field. The pickers read every page of their list and filter in the browser ([TD-96](tech-debt.md#register)). Every menu, select, multi-select and popover closes on a click outside it, when focus leaves it, on Escape and when the user navigates; a click on its button toggles it, and Escape inside a list in a dialog closes the list and leaves the dialog open. A list is as wide as its field or button and stays inside the window, opening above the field when there is more room there.

### Status labels

Every status shows a lamp shape **and** a text label. Colour is never the only signal.

| API value | Label |
|---|---|
| run or stage `queued`; stage or job `pending` | Queued |
| run or stage `running` | Running |
| run or stage waiting, reason `approval` | Pending approval |
| stage waiting, reason `lock` | Waiting for lock |
| run or stage waiting, reason `manual` | Waiting for manual start |
| run queued, reason `fork` | Waiting for authorization |
| result `Succeeded` | Succeeded |
| result `SucceededWithIssues` | Succeeded with issues |
| result `Failed` | Failed |
| result `Canceled` | Canceled |
| result `Skipped` | Skipped |
| agent `idle`, `busy`, `offline`, `disabled` | Idle, Busy, Offline, Disabled |

The status values are in [api/rest.md](api/rest.md#status-values). A waiting reason replaces Queued or Running while it is set. The UI offers no action for the manual start or the fork authorization: a user with `runs.stage.start` or `runs.authorize` calls [`POST /api/runs/{id}/stages/{name}/start`](api/rest.md#post-apirunsidstagesnamestart) or [`POST /api/runs/{id}/authorize`](api/rest.md#post-apirunsidauthorize).

### Durations: ran and waited

In v1 a run, stage or step shows one elapsed time: from its start to its end, or to now while it runs, in at most two units ("4 min 11 s"). The ran and waited split below waits for `waitedSeconds` on run objects, which the server does not record yet ([TD-78](tech-debt.md#register)).

A run that holds at an approval gate for two days did not build for two days. The split shows every run duration as two numbers:

- **Waited**: wall-clock time during which at least one stage was `waiting` for approval or waiting for the environment lock, and no job of the run was queued or running. Parallel waiting stages are not added together.
- **Ran**: total time minus waited time.

Example: `4m 11s ran · 17h 2m waited`.

### Times

The API sends UTC ([api/rest.md](api/rest.md#conventions)). The UI shows times in the browser's time zone, relative when under 7 days, in one unit ("12 min ago"), with the absolute time and zone on hover. Dates read day, month, year ("15 Oct 2026").

### Run titles

A run reads "build number • commit message", from `buildNumber` and `sourceMessage`, or the build number alone when the run has no message: a pipeline with `appendCommitMessageToRunName: false`, or a run whose name carried none before M14b.

### Permissions in the UI

1. After login the SPA reads `GET /api/me`, whose `effective` field holds the user's scope for each permission globally and in each project, and `GET /api/permissions`, the catalogue. It keeps no list of its own: which permissions are judged globally comes from the catalogue ([rbac.md](rbac.md#project-scoped-vs-global-roles)).
2. A project-judged permission uses the user's grants in that project when they hold a role there, else their global grants; a global-judged one always uses the global grants. On `/runs/{id}` the project is the run's own `project`.
3. A grant at All or Own scope shows the action. The server applies Own: an item outside it answers `404`, and an action held only at Own on an item the user does not own answers `403 own_scope` ([rbac.md](rbac.md#scopes-all-and-own)).
4. It hides a button the user cannot use. Hiding is a convenience only. The server checks every call, and the UI shows a `403` the same way as any other error.
5. A role or assignment change reaches the SPA when it reloads the session: on a page load, at sign-in, and after the user edits their own account, a role or a project.

Approval buttons need more than the permission (approver lists, self-approval). The server sends `canApprove` per approval so the UI does not repeat those rules. One server function decides both the field and the approve call, so they cannot disagree. It is `true` only when the approval is pending and rules 1 to 4 of [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve) all hold, including that this user has not decided yet. When it is `false`, `cannotApproveReason` says why: `no_permission`, `not_approver`, `requester`, `already_decided` or `not_pending`.

### Refresh

| Screen | How it refreshes |
|---|---|
| Dashboard, lists, the pipeline page | Poll every 15 s. |
| Run page | Poll `GET /api/runs/{id}`, `GET /api/runs/{id}/timeline` and the run's approvals (`GET /api/approvals?runId=`) together every 5 s until the run is `completed`; the timeline carries no run status. |
| Log viewer | SSE stream, `GET /api/dispatches/{id}/logs?stream=1`, resumed after the last line received until the log is final or lost ([section 6](#log-viewer)). |
| Environment Deployments and checks, Guide | Read once when opened, and the checks again after each save. |

All polling stops while the browser tab is hidden and refreshes once when it becomes visible again. The next poll starts only after the previous one has answered.

Only the log stream needs the 3 s live-log target ([architecture.md](architecture.md#3-non-functional-requirements-and-assumptions)), so it is the only SSE connection. The run page polls ([open item 18.2](#18-open-items)).

Run history, environment deployments and the audit log page with **Load more**. Every other list, the sidebar's project list included, reads every page, 200 items at a time.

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

It answers four questions: what is broken, what is waiting for the user's decision, which build runs in which environment, and whether the agents can take work. Each panel loads and fails on its own, and polls every 15 s. Under Own scope the panels show the user's own pipelines, runs and approvals ([rbac.md](rbac.md#scopes-all-and-own)).

```
┌─ Dashboard · project: platform ──────────────────────────────────────────────────────┐
│ Failing pipelines (2)                     │ Waiting for your review (1)              │
│ FAILED orders-api 20261021.4              │ dotnet-iis-app 20261020.3                │
│   Deploy_dev > SetUp: exit code 1         │   Environment production, stage Deploy,  │
│   2 failed runs in a row, the first 10:12 │   project platform, requested by dev.tan │
│                                           │   Expires in 6 h 58 min                  │
├───────────────────────────────────────────┴──────────────────────────────────────────┤
│ What's deployed where                                                                │
│ Pipeline         │ staging                       │ production                        │
│ dotnet-iis-app   │ 20261020.3 · 2 h ago          │ 20261018.1 · 3 d ago              │
│ orders-api       │ 20261019.2 · 2 d ago          │ 20261019.2 · 2 d ago              │
├───────────────────────────────────────────┬──────────────────────────────────────────┤
│ Agents                                    │ Recent runs                              │
│ windows-iis-prod  10 idle · 1 busy · 1 off│ OK     20261021.2 • Fix login  library-ci│
│ OFFLINE TARGET web-04 (production)        │ FAILED 20261021.4 • Bump deps  orders-api│
└───────────────────────────────────────────┴──────────────────────────────────────────┘
```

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
- **Data:** every page of `GET /api/approvals?decidable=true` ([api/rest.md](api/rest.md#get-apiapprovals)). A page can come back short, so the panel reads until `nextCursor` is null ([TD-92](tech-debt.md#register)).

### What's deployed where

A grid: one row per pipeline that has a deployment job, one column per environment in the project.

- **Rows:** every pipeline with a started deployment job, in pipeline order. A row whose deployments never succeeded shows `-` in each cell.
- **Columns** are ordered by environment id, which is creation order ([open item 18.1](#18-open-items)). Create environments in promotion order (`dev`, `staging`, `production`). The pipeline column stays in place while the environment columns scroll; at 640px and below each pipeline stacks its environments.
- **Live build in a cell.** The newest started deployment job of the pipeline to the environment decides how the cell is read:
  - **A job with VM targets** (a `targets` snapshot, `resourceType: virtualMachine`): each target of that job's run runs the build of its newest lifecycle dispatch of this pipeline that ended `Succeeded` or `SucceededWithIssues`. The cell shows the build that most targets run (the newer build on a tie). A target with no such dispatch, or whose resource was deleted, counts in the total but never wins.
  - **Any other job** (a pool deployment): the newest run in which every started deployment job targeting the environment ended `Succeeded` or `SucceededWithIssues`. A later stage of the same run that never ran (an approval expired, say) does not undo an earlier stage's deployment.

  The cell shows the build number, short commit SHA, age, and requester. It shows "Redeploy of `<build number>`" when the run was a redeploy.
- **Mixed line under the live build:** "Mixed: n of m targets on `<build>`", with the amber ring-with-check lamp, when the targets of a VM cell run different builds, for any reason: a `rolling` deployment halted after a failed batch, a run was canceled mid-deployment, or a target was added later. It names the newest other build, `n` counts the targets on it and `m` every target of the snapshot. It stays until one run deploys every target ([deployment-strategies.md](deployment-strategies.md)). The line links to that build's run.
- **Lines not in v1** ([TD-83](tech-debt.md#register)). A deployment in flight or a failed attempt shows on the run page and the environment's Deployments tab only:

  | Line | Would show when |
  |---|---|
  | DEPLOYING `<build>` | A deployment job targeting the environment is running. |
  | PENDING APPROVAL `<build>` | A stage that deploys here is `waiting` for approval. |
  | WAITING FOR LOCK `<build>` | A stage that deploys here was approved and waits for the environment lock. |
  | LAST ATTEMPT FAILED `<build>` | A deployment job targeting the environment ran and failed after the live build was deployed. A stage stopped by a rejected approval or a failed check does not set it. |

- **Empty cell:** `-` (nothing live). **Empty grid:** "No pipeline has deployed to an environment yet.", with a link to Pipelines.
- **Click** the build number to open the live run.
- **Data:** `GET /api/projects/{p}/deployments/current` ([api/rest.md](api/rest.md#get-apiprojectspdeploymentscurrent)). It is a separate endpoint because the client cannot rebuild the grid from paginated history: a pipeline last deployed months ago would need every page. The server picks the live build and the mixed line; the SPA only renders them.

### Agents

- **Agents by pool:** idle, busy, offline and disabled counts per pool, each pool linking to Pools and agents filtered to it. Shown only to a user with `pools.view`, which is judged globally.
- **Offline deployment targets.** Every agent that is enabled, offline, and a resource in one of this project's environments is listed by name with those environments. A deployment to that environment fails with `target offline: <name>` before batch 1 ([deployment-strategies.md](deployment-strategies.md#2-target-selection)), so the problem must show before a release is attempted.
- **Data:** counts per pool on `GET /api/pools`. Offline targets come from `GET /api/environments/{id}/resources` for each of the project's environments, filtered to `enabled` and `agentStatus: offline`. The agent list is not used for this, because environment names repeat across projects.

### Recent runs

- The last 10 runs in the project, newest first.
- **Each row:** status, run title ([Run titles](#run-titles)), pipeline, branch, reason (`IndividualCI`, `Manual`, `Redeploy`, …), requester, start time and elapsed time, or the queue time before it starts. The ran · waited split waits for `waitedSeconds` ([TD-78](tech-debt.md#register)).
- **Empty state:** "No run has started in this project yet.", with a link to Pipelines for a user with `runs.queue`.
- **Data:** `GET /api/runs?project={p}&limit=10` ([api/rest.md](api/rest.md#get-apiruns)), with pipeline names from the pipeline list.

## 4. Login and My account

**Login.** Route `/login`. Permission: none.

- **Form:** username and password. The first admin is created with `ci-server bootstrap-admin` ([README](../README.md#5-minute-quick-start-target-ux)).
- **Submit:** `POST /api/auth/login`, then `GET /api/me`, `GET /api/permissions`, `GET /api/roles` and the projects, then the return URL or the last project's Dashboard.
- **One-time password.** When the login answer has `mustChangePassword: true` (a new account, a reset or `bootstrap-admin`), the SPA shows a **Choose a password** form before anything else: current password, new password twice, `POST /api/me/password`. Every other call answers `403 password_change_required` until then.

| Response | Message |
|---|---|
| `401` | "Wrong username or password." |
| `429` | "Too many attempts. Wait one minute and try again." |

- **Sign out** in the user row calls `POST /api/auth/logout` and returns to Login.

**My account.** Route `/account`. Needs only a signed-in user, so no role change can stop a user from changing their own password.

- **Password:** current password and the new one twice, `POST /api/me/password`, which signs out the user's other sessions; their API tokens keep working.
- **API tokens:** name, created, expires, last used, and **Revoke** after a confirmation (`GET`, `POST` and `DELETE /api/me/tokens`). **Create token** asks for a name and an expiry in days (1 to 365, default 90). A new token's value is shown once, with a copy button.

## 5. Pipelines

Route `/p/{project}/pipelines`. Permission: `pipelines.view`. Three tabs, **Recent** (default), **All** and **Runs**; `?tab=all` or `?tab=runs` opens another one. One search box filters pipelines by name on Recent and All. The pipeline list is every page of `GET /api/projects/{p}/pipelines`, polled every 15 s ([TD-94](tech-debt.md#register)); under Own scope it holds only the user's own pipelines.

| Action | Permission | Calls |
|---|---|---|
| **New pipeline** (dialog): name, connection (a select of the project's git connections), repository, default branch (`main`), YAML path (`pipeline.yml`), folder (a select of the existing folders, or a new path such as `web/frontend`, which wins over the select) | `pipelines.create` | `POST /api/projects/{p}/pipelines`, then the new pipeline's page. A `422` shows the compile diagnostics. |
| **New folder** (dialog): a path such as `web/frontend`, up to 8 names, each following the [name rule](#14-users-roles-and-projects) | `pipelines.folders.create` | `POST /api/projects/{p}/folders`. The folder exists before any pipeline uses it, shows in the tree and in the folder select, and survives a reload. A `409` means the path exists in any case. |
| **Delete folder** (overflow of a folder in the tree, with a confirmation that names it) | `pipelines.folders.delete` | `DELETE /api/projects/{p}/folders?path=`. Only an empty record is deleted: a folder with a pipeline or another folder below it answers `409 folder_not_empty`. |

### Recent tab

Pipelines that have runs, newest run first. Each row: status lamp, the pipeline name with its folder path beneath, the last run as its title ([Run titles](#run-titles)) with its reason, requester and branch, then on the right when it started and its duration. Empty state: "No pipeline has run yet. Open one from All and run it."

### All tab

A folder tree, sorted by name at each level. Each folder is a button that collapses or expands it; folders start expanded, and every folder opens while a search is typed. The tree joins the pipelines' folders with the project's folder records ([api/rest.md](api/rest.md#get-apiprojectspfolders)): a folder made with **New folder** shows while it is empty, one that exists only because a pipeline uses it shows while the user can see that pipeline, and a search shows only the folders that hold a match. One spelling is kept per folder, so `Web` and `web` are one node, in the spelling stored first. A folder that has a record carries an overflow menu with **Delete folder** for a user who holds `pipelines.folders.delete`; one that exists only through its pipelines has no menu. Each pipeline row: status lamp, name, and its last run's title, or "No runs yet".

### Runs tab

- **Table:** every run in the project, newest first, 50 at a time with **Load more**. Run title, reason, requester, branch and short SHA; pipeline; a row of stage status marks in stage order, each named "stage: status" for screen readers; start time (or queue time); elapsed time.
- **Filter:** a pipeline select.
- **Data:** `GET /api/runs?project={p}&pipelineId=&limit=50` ([api/rest.md](api/rest.md#get-apiruns)), whose items carry `stages`.
- **Not in v1:** filters by branch, result, reason and requester ([TD-76](tech-debt.md#register)).

### Pipeline page

Route `/p/{project}/pipelines/{id}`.

- **Header:** a back arrow to Pipelines, the name, "Folder `<path>`" or "No folder", and the facts: connection, repository and default branch, YAML path, and the status check name `ci/<statusName>` ([git-hosts.md](git-hosts.md#51-what-is-reported)).
- **Data:** the pipeline comes from the project's pipeline list, because there is no single-pipeline `GET` ([TD-84](tech-debt.md#register)). Each tab polls every 15 s.

| Action | Permission | Calls |
|---|---|---|
| **Run pipeline** (primary) | `runs.queue` | Opens the queue dialog below |
| **Move** (dialog): the folder select, or a new path | `pipelines.move` | `PATCH /api/projects/{p}/pipelines/{id}` with `{folder}` ([api/rest.md](api/rest.md#patch-apiprojectsppipelinesid)), audited as `pipeline.update` |

Four tabs:

| Tab | Shows | Data |
|---|---|---|
| **Runs** (default) | The Runs table above, for this pipeline | `GET /api/runs?project={p}&pipelineId={id}&limit=50` |
| **Stages** | One row per stage name: its latest result, the run that last ran it with that run's requester and branch, its start time and elapsed time, from the pipeline's latest 50 runs. A stage none of them ran shows "Not run in the last 50 runs". | [`GET .../pipelines/{id}/stages`](api/rest.md#get-apiprojectsppipelinesidstages) ([TD-97](tech-debt.md#register)) |
| **Branches** | Each branch that has runs with its latest run: result, title, requester, when and duration, newest first | [`GET .../pipelines/{id}/branches`](api/rest.md#get-apiprojectsppipelinesidbranches) |
| **Analytics** | Pass rate (Succeeded and Succeeded with issues over completed runs) and average duration of the latest 50 completed runs, each with the number of runs it covers | [`GET .../pipelines/{id}/analytics`](api/rest.md#get-apiprojectsppipelinesidanalytics) |

**Edit** is not in v1 ([TD-79](tech-debt.md#register)): the `PATCH` route changes only the folder. When Edit ships, it edits the connection, repository, default branch, YAML path, status name and pipeline-settings variables, and the status name field carries a hint: "Changing this renames the required check on the git host. Update branch protection at the same time, or pull requests wait for the old name."

### Queue dialog

A dialog, "Run `<pipeline>`".

1. **Branch.** Defaults to the pipeline's default branch. A short name or a full `refs/heads/` ref.
2. **Runtime parameters.** The form loads the parameters that the root file declares at the head of that branch from [`GET /api/projects/{p}/pipelines/{id}/parameters?branch=`](api/rest.md#get-apiprojectsppipelinesidparameters), when the dialog opens and again when the user leaves the branch field or presses Enter, never per keystroke, because each load fetches from the git host. The call needs `runs.queue`. A `422` lists its diagnostics under the branch. One field per parameter, labelled with `displayName`:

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

Route `/runs/{id}`. Permission: `runs.view` in the run's project; under Own scope, a run the user requested or of a pipeline they own. Data: `GET /api/runs/{id}` (run, pinned resources, plan), `GET /api/runs/{id}/timeline` and, for a user with `approvals.view`, every page of `GET /api/approvals?runId={id}`.

### Header

When the run has pending approvals, a banner sits above the header ([section 7](#7-approvals-on-the-run-page)). The header shows status, build number, the commit message, pipeline (link), reason, requester, branch, short SHA, start time and elapsed time. A redeploy shows "Redeploy of `<run title>`" with a link to the source run. The ran · waited split waits for `waitedSeconds` ([TD-78](tech-debt.md#register)).

| Action | Shown when | Permission | Calls |
|---|---|---|---|
| **Cancel** | The run is not final | `runs.cancel` | `POST /api/runs/{id}/cancel` |
| **Redeploy** | Result is `Succeeded`, the run is not a redeploy or a pull request run, and none of its own artifacts has `pruned: true` ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#part-2-redeploy)) | `runs.redeploy` | `POST /api/runs/{id}/redeploy`, then go to the new run. A refusal the page cannot see (a pruned artifact of a pinned pipeline-resource run, no artifacts anywhere, an old Plan version) comes back as `409` and shows the server's reason. |
| **Run new** | Always | `runs.queue` | The queue dialog, filled with this run's branch and the parameters the branch still declares |

Cancel and Redeploy act at once, without a confirmation dialog. A `409` shows next to the actions. The permission is judged in the run's own `project`. There is no rerun of failed jobs or of a stage ([section 17](#17-not-in-v1)).

### Stage graph

Drawn from the plan's stages and their dependencies: stages left to right in `dependsOn` columns, each led by its lamp, joined by a track: blue into the running stage, red into a stage that failed, green into any other stage that was reached, and dashed grey into one that was not; below 640px the columns stack and the track runs down the left edge ([section 19](#19-visual-design)). Each card shows:

- the stage name and its status label, or a "Waiting" badge with "n check(s) in progress" while the stage waits, where n counts its pending approvals and a wait for the environment lock;
- "n of m jobs completed", or "Failed";
- its elapsed time, its artifact count ("1 artifact", "n artifacts"), and "n of m approved" when the stage had approvals;
- "Skipped", plus a reason only when the timeline carries one: the first issue of the stage's job instances, for example "approval expired" ([open item 18.4](#18-open-items));
- a **Jobs** toggle that expands the card to list its jobs with status and duration; a job opens its log.

A stage waiting for a manual start shows the label "Waiting for manual start", with no action ([section 2](#status-labels)). Cards carry no rerun control.

### Summary and Jobs tabs

**Summary** (default):

- **Errors:** compile diagnostics as `file:line:col message`, and every error issue in the timeline as `stage > job > step: message`, without the implicit stage and job names of a pipeline that declares none. An issue carries no log position (its `lineNumber` is a line of a source file), so its link opens the step's log at the first `##[error]` line that contains the issue message, else at the step's first `##[error]` line, else at its last line. An issue on a job instance, which no step reported, has no link.
- **Repositories:** each repository resource with its ref (branch or tag) and short commit, the full SHA on hover. **Pipeline resources:** the pinned run of each.
- **Parameters** the run was queued with.
- **Artifacts:** name, size, SHA-256, and a "Pruned" tag. No download from the browser in v1 ([TD-80](tech-debt.md#register)).
- **Git status:** shown when the run reports status, from `gitStatus` on [`GET /api/runs/{id}`](api/rest.md#get-apirunsid). One line: the check name `ci/<statusName>`, the state last posted, and the delivery state: delivered, pending, or failed with the host's error. See [git-hosts.md](git-hosts.md#5-status-reporting). The page stops polling once the run is final, so a delivery after that shows on the next reload ([TD-85](tech-debt.md#register), open item 18.5).

**Jobs:** a tree of stage, job, dispatch and step records, each with status and duration. Selecting a step opens its log. Before the user picks one, the log opens the running dispatch at its running step, else the first failed step. A deployment job with VM resources shows its dispatch grid:

- One row per batch. One cell per target: resource name, agent, hook, status.
- Batches skipped by the halt rule still show, as `skipped` ([deployment-strategies.md](deployment-strategies.md)).
- `on.failure` and `on.success` dispatches show under their target.

### Log viewer

The viewer shows one dispatch and scrolls to the selected step.

- **Finished dispatch** (timeline status `completed`): `GET /api/dispatches/{id}/logs`, 1,000 lines a page with **Load more lines**. To reach an error's line it pages until it finds it.
- **Any other dispatch:** the SSE stream, `GET /api/dispatches/{id}/logs?stream=1` ([api/rest.md](api/rest.md#get-apidispatchesidlogsstream1-sse)), with **Follow** on by default. Scrolling up turns Follow off. The viewer closes the stream on `end`.
- **Dropped stream.** When the connection drops, for example at the stream's 5-minute lifetime or while the server restarts, the browser's own reconnect resumes with `Last-Event-ID`. When the browser gives up, because the stream answered anything but `200` (a `503`, a `404`), the viewer calls `GET /api/me` (a `401` goes to Login), then `GET /api/dispatches/{id}/logs?limit=1`. Unless that call finds the log lost (below), the viewer waits 5 s and opens a new stream with `?after=<last id>`. No line shows twice and none is skipped. "Reconnecting" shows while it waits.
- **Lost log.** When that `?limit=1` call answers `404`, or `403` with any code but `password_change_required`, the log is gone, for example because the dispatch was deleted. The viewer stops asking and shows "This log is not available" above any lines already received, in place of the empty-log line, and hides Follow. A `403 password_change_required` shows the **Choose a password** form and the viewer keeps retrying.
- **Long logs.** While streaming, the viewer keeps the newest 10,000 lines and, once it drops any, says "Showing the newest 10,000 lines" ([TD-90](tech-debt.md#register)).
- **Empty log:** "Waiting for output" while the dispatch runs, "This step produced no output" when it is final, and "This step did not run" when the step was skipped.
- **Formatting:** `##[section]`, `##[error]` and `##[warning]` lines are styled and their prefix is hidden ([logging-commands.md](logging-commands.md)).
- Lines arrive already masked. The UI never unmasks them, and shows each as text, never as HTML.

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
- **Data:** `GET /api/approvals?runId={id}` for every status with `decisions` ([api/rest.md](api/rest.md#get-apiapprovals)); `POST /api/approvals/{id}/approve` and `/reject` with `{comment}`.

## 8. Environments

### List

Route `/p/{project}/environments`. Permission: `environments.view`.

- **Table:** name (opening the environment page); last deployment, as the latest deployment's result lamp and label with "`<build number>` on `<pipeline>`", or "Never deployed"; when it was deployed; and the number of resources. A search box filters by name.
- **Data:** every page of `GET /api/environments?project={p}`, whose items carry `lastDeployment` ([api/rest.md](api/rest.md#get-apienvironments)), polled every 15 s ([TD-95](tech-debt.md#register)).

| Action | Permission | Calls |
|---|---|---|
| **New environment** (dialog: name) | `environments.create` | `POST /api/environments`. A `409` means the name exists in the project, in any case. |

### Environment page

Route `/p/{project}/environments/{id}`. A back arrow to the list, the environment's name and three tabs: **Deployments** (default), **Approvals and checks** and **Resources**.

**Deployments.** Every deployment job that targeted this environment, newest first, 50 at a time with **Load more**: result, run (build number with the commit message, linking to the run), pipeline, stage and job, requester, when it started and its duration. Under Own scope it lists only the user's own runs. Empty state: "No deployments yet. A run deploys here when one of its deployment jobs names `<environment>`." Data: [`GET /api/environments/{id}/deployments`](api/rest.md#get-apienvironmentsiddeployments).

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
  | `branch_control` | Allowed branches, one per line |
  | `required_template` | Repository, paths, refs |
  | `approval` | Approver roles and approver users (searchable multi-selects of the roles and users), minimum approvals, "The person who requested the run may approve it", timeout in minutes, instructions |
  | `exclusive_lock` | None. Its config is `{}`. |

- **Every save posts the whole ordered list:** `POST /api/environments/{id}/checks`. A `422` shows the message in the dialog, without the server's `check N (kind):` prefix; an unknown approver role is one.

**Resources.** Data: `GET /api/environments/{id}/resources`, polled every 15 s.

- Table: name, agent status, enabled, tags.
- Resources are added by registering an agent with `--environment` ([agents.md](agents.md)); there is no Add resource. The empty state says so and links to Tokens.

| Action | Permission | Calls |
|---|---|---|
| **Edit tags** | `environments.resources.edit` | `PATCH /api/environments/{id}/resources/{resourceId}` |
| **Remove** (overflow). The confirmation says the agent stays in its pool. | `environments.resources.edit` | `DELETE /api/environments/{id}/resources/{resourceId}` |

## 9. Pools and agents

Two pages share one strip of two links above them and one sidebar item, **Pools and agents**, which is current on either page. **Agents** at `/agents` is the default, or `/agents?pool=<name>` for one pool; **Pools** is at `/pools`. A tab shows only when its view permission is held (`agents.view`, `pools.view`), and the sidebar item opens `/pools` for a user who cannot view agents. A direct visit without the permission shows the server's refusal as before.

**Pools** (`/pools`). Data: `GET /api/pools`.

- Table: name with its description, then the agents of the pool by status ("3 idle", "1 offline", each with its lamp; "No agents" when empty). **Show agents** is a plain link to `/agents?pool=<name>`, so a middle click opens it in a new tab.
- **New pool** (`pools.create`, dialog: name and description): `POST /api/pools`. A pool cannot be renamed. A name that differs from another pool's only by case is refused (`409`).

**Agents** (`/agents`). Data: `GET /api/agents`, filtered by `pool` and `status`. Under Own scope only the agents registered by a token or robot the user created.

- **Toolbar:** search by name or hostname, a pool select, and status tabs (All, Idle, Busy, Offline, Disabled).
- **Table:** name with hostname, OS and architecture under it, status, pool, agent version, last heartbeat (relative), environments with tags.
- **Status** is one of:
  - **Idle:** online, no current dispatch.
  - **Busy:** online with `currentDispatchId`.
  - **Offline:** no heartbeat for 45 s ([agents.md](agents.md)).
  - **Disabled.**

**Agent detail** opens in a dialog from the agent's name and shows the system capabilities (read-only) and the user capabilities.

| Action | Permission | Calls |
|---|---|---|
| **Enable agent** or **Disable agent** (overflow) | `agents.edit` | `PATCH /api/agents/{id}` with `enabled` |
| Edit user capabilities (in the detail, one `name=value` per line) | `agents.edit` | `PATCH /api/agents/{id}` with `userCapabilities` |
| **Delete agent** (overflow). The confirmation says this also removes its environment resources and stops its secret working. | `agents.delete` | `DELETE /api/agents/{id}` |

## 10. Tokens and robots

Both screens create `rt_` values that register agents with `ci-agent configure --token` ([agents.md](agents.md)). A value shows once after create (and after a robot's rotate), with **Copy**; closing the dialog discards it. Allowed pools are a searchable multi-select fed by the pools list (at least one), and allowed environments a searchable multi-select of `project/environment` entries fed by the environments list; neither takes typed text. See [runbooks/rotate-registration-token-and-agent-secret.md](runbooks/rotate-registration-token-and-agent-secret.md).

### Tokens

Route `/admin/regtokens`. Permission: `regtokens.view`. Registration tokens expire within 365 days.

- **Table:** name (with "Auto-create" and "Hold until enabled" beneath when set), state (Active, Expired, Used up or Revoked), allowed pools, allowed environments, uses of max uses, expiry. A search box and a state filter. Data: `GET /api/regtokens` ([api/rest.md](api/rest.md#registration-tokens)).

| Action | Permission | Calls |
|---|---|---|
| **Create token** (dialog): name, auto-create (with new pool names the first agent may create), allowed pools, allowed environments, hold until enabled, max uses (empty for unlimited), expires in days (1 to 365, default 7) | `regtokens.create` | `POST /api/regtokens` |
| **Renew token** (overflow, in a dialog) | `regtokens.renew`, held by every role that holds `regtokens.revoke` at the same scope, so at Own a creator renews their own tokens | `POST /api/regtokens/{id}/renew` with `days` |
| **Revoke token** (overflow, with a confirmation) | `regtokens.revoke` | `POST /api/regtokens/{id}/revoke` |

**Renew** shows in a token's overflow menu for a user who holds `regtokens.renew` when the token is not revoked, whether it is Active, Expired or Used up. It opens a small dialog, "Renew token `<name>`", that says the value does not change. **Renew for** is four segments, 7, 30, 90 and 365 days, with 30 selected; a segment that would not move the expiry later than it is now is unavailable, and when none is left Renew is disabled and the dialog says why. Under the segments the dialog shows the current expiry ("Expires on", or "Expired on") and the new date ("Renewed until"); for a token that has used all its registrations it adds that renewing changes the date only, so the token stays used up ([TD-116](tech-debt.md#register)). **Renew** sets the expiry to now plus the chosen days and changes nothing else: the row shows its new state and the toast names the date ("`<name>` renewed until 24 Nov 2026"). A `409`, a revoke that won the race, stays in the dialog and refreshes the list. A robot has no Renew, because it never expires.

### Robots

Route `/admin/robots`. Permission: `robots.view`. A robot is a registration token for an autoscaler: it never expires and never creates pools ([security.md](security.md#threat-model)).

- **Warning,** on the screen and in the create dialog: "A robot token never expires: anyone holding it can register agents into its pools until it is revoked or rotated. Keep it in the autoscaler's secret store, not in a VM image."
- **Table:** name, state (Active or Revoked), allowed pools, allowed environments, uses, last used, and "Never expires". Data: `GET /api/robots` ([api/rest.md](api/rest.md#robots)).
- **Detail** (a dialog from the name): allowed pools and environments, hold until enabled, uses, last used, created by, created, rotated and revoked times, and the agents it registered (name, status, pool, registered) from `GET /api/agents?registeredBy={id}`.

| Action | Permission | Calls |
|---|---|---|
| **Create robot** (dialog): name, allowed pools, allowed environments, hold until enabled, max uses. No auto-create and no expiry. | `robots.create`, from a signed-in session | `POST /api/robots` |
| **Rotate value** (overflow). The confirmation says the old value stops at once and registered agents keep working. | `robots.rotate`, from a signed-in session | `POST /api/robots/{id}/rotate`; the new value shows once |
| **Revoke robot** (overflow). It cannot be brought back. | `robots.revoke` | `POST /api/robots/{id}/revoke` |

## 11. Connections

Route `/p/{project}/connections`. Permission: `connections.view`.

- **Table:** name with its URL, kind, trigger mode, webhook URL with **Copy**, poll health, status health. A search box filters by name or URL. Data: every page of `GET /api/connections`, kept to this project's.
- **Create and edit** (dialog; `connections.create`, and `connections.edit` for the row's **Edit**): `POST /api/connections` and `PATCH /api/connections/{id}`. The form has kind, name, URL, the auth fields for that kind, and the webhook secret. The field shapes are in [api/rest.md](api/rest.md#apiconnections). The UI has no delete; `DELETE /api/connections/{id}` needs `connections.delete`.
- **Write-only secrets.** `auth` and `webhookSecret` are never returned. The edit form shows "Set" with a **Replace** button and never a value. The API does not say whether a secret is set, so the form shows "Set" for every existing connection. Changing the URL without replacing the credentials warns: "A new URL needs new credentials. Replace them too."

Git kinds (`github`, `gitlab`, `ms-git-repos`, `generic-git`) add these fields ([api/rest.md](api/rest.md#apiconnections)):

| Field | Shown when | Notes |
|---|---|---|
| `triggerMode` | Always | `webhook` (default), `poll` or `both`. Hint: "Use poll only when the git host cannot reach this server." ([git-hosts.md](git-hosts.md#2-trigger-modes)) |
| `pollIntervalSeconds` | `triggerMode` is `poll` or `both` | Default 60, minimum 30 ([git-hosts.md](git-hosts.md#35-interval-and-rate-limits)). |
| Webhook secret | `triggerMode` is `webhook` or `both` | Without it the connection accepts no delivery, so the form warns when it is empty. |
| `reportStatus` | Kind is not `generic-git` | On by default. Hidden for `generic-git`, which has no status API. Switching it off shows a hint: "Remove the check from branch protection, or pending checks block merges." ([git-hosts.md](git-hosts.md#55-switching-reporting-off)) |

- **Webhook URL** shows only when `triggerMode` is `webhook` or `both`. In `poll` mode the host must have no webhook for the connection.
- **Switching from `webhook` to `poll` or `both`** shows: "The first poll records the current branches and pull requests and starts no runs." Switching to `poll` also shows: "Pushes before the first poll are not built. Switch to both first." ([git-hosts.md](git-hosts.md#33-baseline-on-the-first-poll))
- **Poll health** comes from `pollState`: the last poll, and its error when it failed.
- **Status health** comes from `statusState`: the last delivery, and its error when the host rejected a post.
- A row with a poll or status error shows the error with a warning label. [git-hosts.md](git-hosts.md#9-failure-modes) lists the causes and fixes.
- Host setup (tokens, required checks, DMZ proxy) is in [git-hosts.md](git-hosts.md#7-host-setup).

## 12. Library

Route `/p/{project}/library`. Two tabs, **Variable groups** (default) and **Secure files**. Under Own scope a user sees and edits the groups they created and the files they uploaded.

**Variable groups** (`/api/variable-groups`; view `variablegroups.view`): each group with a name and value table, and a search over group and variable names.

- A secret variable shows "Secret" and never its value.
- **New variable group** (`variablegroups.create`) and **Edit variables** (`variablegroups.edit`) open a wide dialog of name, value and secret rows. The user can replace a secret value or switch a variable between plain and secret.
- **Delete** (overflow, `variablegroups.delete`) asks for confirmation.

**Secure files** (`/api/secure-files`; view `securefiles.view`):

- Table: name, size, uploaded by, upload time.
- **Upload file** (`securefiles.upload`) sends `multipart/form-data`, at most 1 MiB. **Delete** (overflow, `securefiles.delete`) asks for confirmation.

## 13. Tasks (removed)

M14d removed the Tasks screen, its sidebar item and its route. `/tasks` opens the [Guide](#20-guide), whose home already lists every task with its tier, purpose and availability, and each task's page holds its inputs and examples. The API stays: `GET /api/tasks` ([api/rest.md](api/rest.md#apitasks)) and the permissions `tasks.view` and `tasks.import` are unchanged, so scripts keep working.

**No import button.** The plugin SDK is post-v1 ([roadmap.md](roadmap.md#post-v1-deferred-2026-10-21)). When it ships, import stays a CLI command (`ci-server task import`). `tasks.import` guards no screen action until then.

## 14. Users, roles and projects

The rules behind these screens (scopes, the no-escalation rule, the last-Admin guard) are in [rbac.md](rbac.md#guards). A refused change shows the server's message in the dialog.

### Users

Route `/admin/users`. Permission: `users.view`; under Own scope only the user's own account. Data: `GET /api/users` and `GET /api/roles`.

- **Table:** user (username, display name and email), roles ("`<role>`, global" or "`<role>` in `<project>`"), state (Active, Must change password or Disabled). A search box filters by username, display name or email.

| Action | Permission | Calls |
|---|---|---|
| **New user** (dialog): username, display name, email, roles | `users.create`, from a signed-in session | `POST /api/users`. The one-time password is shown once, to hand to the user. |
| **Edit** (dialog): display name, email, and roles: a global role select and project rows (a project select and a role select), at most one global role and one per project | `users.edit`, plus cover of every role assigned or removed | `PATCH /api/users/{id}` |
| **Reset password** (overflow) | `users.resetpassword` | `POST /api/users/{id}/password-reset` shows a new one-time password and signs the user out everywhere |
| **API tokens** (overflow): list and revoke | `users.tokens` | `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` |
| **Disable** or **Enable** (overflow) | `users.disable` | `POST /api/users/{id}/disable` or `/enable` ([api/rest.md](api/rest.md#apiusers)) |

A user who does not hold Admin cannot change their own roles (`403 self_assignment`), and no change may leave the platform without an enabled global Admin (`409 last_admin`).

### Roles

Route `/admin/roles`. Permission: `roles.view`. Data: `GET /api/roles` with grants and holders ([api/rest.md](api/rest.md#apiroles)) and the catalogue from `GET /api/permissions`.

- **Table:** role (name, id and description), number of permissions ("All" for Admin), number of users. A search box filters by name, id or description.
- **Admin** shows "Locked" and the reason: "Admin holds every permission, including those later releases add. It cannot be edited or deleted, so no role change can lock everyone out." It can be cloned.
- **Role editor** (a wide dialog; read-only as **View** without `roles.edit`): name, id (on create only, following the name until typed; approval checks name a role by its id, so it cannot change), description, a **Reaches** summary of the sidebar screens the role opens (marked "own items" where every view on a screen is Own), and the catalogue grouped by sidebar menu, screen and area with a checkbox per permission. A ticked ownable permission gets a scope select, "All items" or "Own items". Ticking an action also grants its area's view; clearing the view clears the area.

| Action | Permission | Calls |
|---|---|---|
| **New role** | `roles.create` | `POST /api/roles` |
| **Clone** (overflow): a new role named "`<name>` copy" with the same description and grants | `roles.create` | `POST /api/roles` |
| **Edit** | `roles.edit` | `PATCH /api/roles/{id}` |
| **Delete** (overflow; not on Admin). Refused while a user holds the role or an approval check names it. | `roles.delete` | `DELETE /api/roles/{id}` |

The grants of a new or changed role must be ones the user holds at the same or wider scope (`403 escalation`).

### Projects

Route `/admin/projects`. Permission: `projects.view`. Data: `GET /api/projects`.

- **Table:** name, linking to the project's Dashboard, and when it was created.
- **New project** (`projects.create`, dialog: name): `POST /api/projects`. A name cannot change. The name hint says names ignore case, and a name that differs from another only by case is refused (`409`, "names ignore case").
- **Names.** A project, pool, environment or pipeline folder segment is 1 to 64 characters from `A-Za-z0-9._-`, starting with a letter or digit. It keeps the case typed, and is unique and found without regard to case: `Web` and `web` are one name, and a path, a query, a registration or a plan that spells it either way reaches the same object, which is shown in its stored spelling. A role's id is the exception: it is folded to lower case, and the role's name carries the display case. Every name field's hint says names ignore case.

## 15. Audit log

Route `/admin/audit`, or `/admin/audit?row=<id>` to open the list at one row. Permission: `audit.view`; under Own scope only the rows whose actor is the user. Data: `GET /api/audit` ([api/rest.md](api/rest.md#audit-log)), 100 rows at a time with **Load more**.

- **Chain state** in the header, from `GET /api/audit/chain` every 15 s ([security.md](security.md#audit-log-integrity)):
  - **Verified:** the count of sealed rows, the head (sequence, the start of its hash, when it was sealed) and when it was checked.
  - **Broken:** the kind and sequence of the first break, a link "Show the first broken row", which opens the list at that row and marks it "First break", and when it was checked ([TD-98](tech-debt.md#register)).
  - **Not yet checked:** "No verify has run on this chain yet."
  - Unsealed rows, when there are any: how many wait for the sealer and since when.
- **Verify** (`audit.verify`) runs `POST /api/audit/verify` and shows the new state.
- **Table:** time, actor (or "system"), action, target. **Show data** expands a row's `data` as JSON; secret values are already redacted ([rbac.md](rbac.md#audit-log)).
- **Filters:** a search over the loaded rows, an actor select (with `users.view`), and a **Filters** dialog for action, target type and id, and time range. The API matches one action name; an action area (for example `approval.*`) is filtered in the SPA from the loaded pages.
- A target that is a run links to its page.

## 16. API additions this UI needs

The endpoints and fields this UI asked for, and what M14, M14b and M14d shipped. [api/rest.md](api/rest.md) documents each shipped shape; a deferred part names its row in [tech-debt.md](tech-debt.md#register).

| # | Endpoint or field | Used by | In v1 |
|---|---|---|---|
| A1 | `GET /api/projects` | Sidebar Projects category, Projects | Shipped in M4 |
| A2 | On `GET /api/projects/{p}/pipelines`, per pipeline: `lastRun` (run summary), `firstError` (`{stage, job, step, message}`), `failureStreak`, `failingSince`; and a `failing=true` filter that applies the [failing rule](#failing-pipelines) | Pipelines; Failing pipelines | Shipped in M14 ([shapes](api/rest.md#failing-pipelines)). `lastRun` is on every item; `firstError`, `failureStreak` and `failingSince` only on `failing=true` items, which also carry `failedRun`, the failed run the row opens. The failing list is not paginated. `folder` was added in M14b |
| A3 | `GET /api/runs?project=&pipelineId=&branch=&result=&reason=&requestedBy=&limit=&cursor=`, each item with a stage summary (name, status, result) | Runs tab; pipeline page; Recent runs | Shipped in M14 with `project` (required), `pipelineId`, `limit` and `cursor`; items add `startedAt` and `finishedAt` ([shape](api/rest.md#get-apiruns)). The stage summary, `stages`, shipped in M14b. The other filters: [TD-76](tech-debt.md#register) |
| A4 | `project`, `sourceMessage` (first line of the head commit message) and `waitedSeconds` ([definition](#durations-ran-and-waited)) on run objects | Every run list; run header; permissions on `/runs/{id}` | `project` shipped in M14, on every run answer. `sourceMessage` shipped in M14b. `waitedSeconds`: [TD-78](tech-debt.md#register) |
| A5 | `GET /api/projects/{p}/pipelines/{id}/parameters?branch=`: the root parameters at that branch | Queue dialog | Shipped in M14 ([shape](api/rest.md#get-apiprojectsppipelinesidparameters)). It reads the root file's declarations without a compile, needs `runs.queue`, and answers `{branch, sha, parameters}` |
| A6 | `PATCH /api/projects/{p}/pipelines/{id}`, including `statusName` | Pipeline Move and edit | Shipped in M14b for `folder` only ([shape](api/rest.md#patch-apiprojectsppipelinesid)). The other fields: [TD-79](tech-debt.md#register) |
| A7 | `GET /api/runs/{id}/artifacts/{name}/download`, a redirect to a presigned GET URL | Run summary | [TD-80](tech-debt.md#register) |
| A8 | On `GET /api/approvals`: `project` and `runId` filters, and `GET /api/approvals/{id}`; per item `project`, `canApprove` and `cannotApproveReason` ([rules](#permissions-in-the-ui)) | Waiting for your review; run page | `project` shipped in M10; `canApprove` and `cannotApproveReason` in M14, on list items and on the approve and reject answers. `runId` (with `decisions`) and `decidable=true` shipped in M14b ([shape](api/rest.md#get-apiapprovals)). The `project` filter and the single-approval route: [TD-81](tech-debt.md#register) |
| A9 | `GET /api/environments/{id}/deployments` | Environment Deployments tab | Shipped in M14b ([shape](api/rest.md#get-apienvironmentsiddeployments)) |
| A10 | `project` filter, `lastDeployment` and a checks count on `GET /api/environments` | Environments list | `project` and `lastDeployment` shipped in M14b ([shape](api/rest.md#get-apienvironments)); the read-time grouping is [TD-95](tech-debt.md#register). The checks count left the design: the Approvals and checks tab shows the checks |
| A11 | `GET /api/projects/{p}/deployments/current`: per pipeline and environment, the live run ([rule](#whats-deployed-where)), the build of each target for VM environments, runs deploying, pending approval or waiting for the lock, and the last failed attempt | What's deployed where | Shipped in M14 with the live run and the mixed line ([shape](api/rest.md#get-apiprojectspdeploymentscurrent)). The other lines: [TD-83](tech-debt.md#register) |
| A12 | Idle, busy, offline and disabled counts on `GET /api/pools` | Agents panel; Pools | Shipped in M5 |
| A13 | `pool` and `status` filters on `GET /api/agents` | Agents | Shipped in M5; `registeredBy` in M14b, for the robot detail |
| | A single-pipeline `GET /api/projects/{p}/pipelines/{id}` | Pipeline page | [TD-84](tech-debt.md#register): the page reads the list |
| | `GET /api/tasks` | The Guide (the Tasks screen was removed in M14d) | Shipped in M14 as `{name, versions, builtIn, inputs}` items, with no `id`; `inputs` left in M14b, for the Guide ([shape](api/rest.md#apitasks)) |
| | `GET /api/dispatches/{id}/logs?stream=1` | Log viewer | Shipped in M14; the event format is settled ([shape](api/rest.md#get-apidispatchesidlogsstream1-sse)) |
| | `GET /api/permissions` and `effective` on `GET /api/me` | Sidebar; every permission check | Shipped in M14b ([shape](api/rest.md#get-apipermissions)) |
| | `GET`, `POST`, `PATCH` and `DELETE /api/roles`; `POST /api/users/{id}/disable` and `/enable` | Roles; Users | Shipped in M14b ([shape](api/rest.md#apiroles)) |
| | `/api/robots`, with rotate and revoke | Robots | Shipped in M14b ([shape](api/rest.md#robots)) |
| | `GET /api/audit/chain`, `POST /api/audit/verify` | Audit log header | Shipped in M14b ([shape](api/rest.md#get-apiauditchain)) |
| | `GET /api/projects/{p}/folders`, `POST` and `DELETE` of the same route | Pipelines: the folder tree, New folder, the folder select | Shipped in M14d ([shape](api/rest.md#get-apiprojectspfolders)) |
| | `POST /api/regtokens/{id}/renew` | Tokens: Renew | Shipped in M14d ([shape](api/rest.md#registration-tokens)) |
| | Names that keep their case and match without it, on every route that takes a project, pool, environment or folder | Every name field and path | Shipped in M14d ([rule](api/rest.md#post-apiprojects)) |
| | `GET /api/guide`, `GET /api/guide/{page}` | Guide | Shipped in M14b ([shape](api/rest.md#guide)) |
| | `GET /api/projects/{p}/pipelines/{id}/stages`, `/branches` and `/analytics` | Pipeline page tabs | Shipped in M14b ([shape](api/rest.md#get-apiprojectsppipelinesidstages)) |

The connection, variable group and secure file shapes were settled in M6 and M11.

## 17. Not in v1

- **Rerun** failed jobs, all jobs or a single stage of an existing run, or starting a skipped stage by hand. A rerun needs run, stage and job attempts that the scheduler does not have: a completed run would reopen, its posted git status and deployment records would change, its artifact names would collide, and its approval gates would need a second pass. Stage cards carry no rerun control; queue a new run with **Run new**, or **Redeploy** ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)).
- Test results and coverage tabs. How `CoveragePublish@1` results are stored is TBD ([tasks/CoveragePublish.md](tasks/CoveragePublish.md)).
- Links to work items.
- Choosing or rearranging Dashboard panels.
- Email and webhook notifications. The Dashboard's review panel and the count on its sidebar item are the only notification ([tech-debt.md](tech-debt.md), TD-11).
- Pipeline folders left this list in M14b ([section 5](#5-pipelines)).

## 18. Open items

All five were settled in M14 ([ADR 0021](adr/0021-web-ui-spa-embed-and-live-logs.md)).

- **18.1 Environment order.** Settled: no order field. Grid columns follow environment id, which is creation order, and `deployments/current` returns the environments in that order.
- **18.2 Polling or a run-page stream.** Settled: polling stays (15 s lists, 5 s run page), and the run page has no SSE stream. Only the log viewer streams. Polling waits for the previous answer and stops while the tab is hidden.
- **18.3 `SucceededWithIssues` on the Dashboard.** Settled: it passes. It does not count as failing, and a deployment that ended with it counts as deployed.
- **18.4 Skipped by a condition or by an expired approval.** Settled: no new skip-reason field. The stage graph shows "Skipped", and adds a reason only when the timeline carries one, as an issue on the stage's job instances (an expired approval or a stopping check writes one; a false condition does not).
- **18.5 `gitStatus` after a final run.** Settled: not refreshed. The run page stops polling at final, and a reload shows the latest delivery state ([TD-85](tech-debt.md#register)).

## 19. Visual design

This section describes the look of the SPA as built in milestone M14c, and the overlay layer, dialog, sidebar rail and tabs that milestone M14d added ([Overlay layer, dialog, rail and tabs](#overlay-layer-dialog-rail-and-tabs)). The look follows a reference prototype the project's owner supplied (a plain HTML and CSS sketch of an operations console), worked through the frontend-design process: a token plan, a review against the generic defaults, then the build and a screenshot review of every screen at 1280px and 360px in both themes. `web/src/app.css` declares the tokens once and styles the native controls; the components in `web/src/ui/` own every other shared part; screens add layout utilities only. The platform has no brand kit of its own and is not affiliated with any company ([TRADEMARKS.md](TRADEMARKS.md)), so this section is the brand kit. The toolchain, the typefaces and the icon set are recorded in [ADR 0024](adr/0024-web-ui-vite-tailwind-lucide-bundled-font-and-build-only-licences.md). It is numbered last so that every earlier section keeps its number.

### Brief

- **Audience:** CI/CD engineers who queue runs and read failures; release approvers who decide what reaches production, often from a phone; platform admins who manage roles, tokens and robots.
- **Primary job:** see what failed, what waits for a decision and what is deployed where, then act in one or two clicks.
- **Setting:** opened many times a day on office monitors, and on phones in daylight or a dark room, on networks that may have no internet access. Nothing loads from another origin: the typefaces ship with the bundle.

### Idea

One bold thing, the stage rail of a run; everything else stays quiet. Lists are ruled rows on the canvas under a heavy ink rule, never a grid of cards. Every row is led by its lamp, so the lamps form one column down the left edge. Headings are set heavy and wide, so a screen reads from its title at a glance. The product mark is a line through three stations ending at a lit one, the rail in miniature.

### Colour

Eight frame tones and six signals. The signals mean one thing each: `live` is running and only running, and `wait` is a decision or a lock a person waits on. Light and dark are two value sets of the same tokens: the dark set replaces the light one under `prefers-color-scheme: dark`, so no component carries a dark variant of its own.

| Token | Light | Dark | Role |
|---|---|---|---|
| `--fog` | `#dde3e9` | `#141c2e` | The sidebar, the sign-in page and the phone top bar |
| `--paper` | `#f7f9fa` | `#0d1424` | The canvas every screen sits on |
| `--panel` | `#ffffff` | `#172036` | Dialogs, menus, popovers, fields, the jobs pane |
| `--ink` | `#1b2a4a` | `#e6ebf4` | Text, the primary button fill, the active sidebar item, the pressed tab, the 2px rule over every list |
| `--ink-2` | `#4a5a78` | `#a9b5cb` | Secondary text: second lines, meta, table headers, group labels |
| `--rule` | `#cad2da` | `#2c3852` | Row rules and dialog edges (decorative) |
| `--edge` | `#6a778a` | `#66769a` | Edges of fields and secondary buttons |
| `--tint` | `#edf1f4` | `#1c2740` | Row hover, quiet chips, the open jobs-tree row |
| `--live` | `#1f4fd8` | `#7fa2ff` | Running, the running stretch of the rail, the focus ring |
| `--ok` | `#137a52` | `#4cc38a` | Succeeded, idle agents, approved, active tokens, the reached rail |
| `--bad` | `#c42a40` | `#ff7a8a` | Failed, rejected, offline, errors, destructive buttons |
| `--wait` | `#7048c6` | `#b49cff` | Waiting for approval, a manual start or a lock; the Dashboard count |
| `--warn` | `#9a6200` | `#e3b04b` | Succeeded with issues; cautions such as a robot's broad grant |
| `--idle` | `#636f7d` | `#9aa6b4` | Queued, canceled, skipped, disabled |

Each signal has a tint for chips and banners: `--live-tint` `#e2e9fb` / `#1b2a52`, `--ok-tint` `#e3f3ea` / `#133325`, `--bad-tint` `#fbe8eb` / `#3d1c25`, `--wait-tint` `#e9e1f7` / `#2c2347`, `--warn-tint` `#fbf1dd` / `#3a2c10`. The log pane has its own ground and text: `--log` `#1b2a4a` / `#0a0f1a`, `--log-ink` `#dfe6f3`, and `--log-dim` `#97a6cb` / `#93a3c6` for line numbers (at least 4.5:1 on a tinted error or warning row). `--on-ink` (`#ffffff` / `#0d1424`) is text on an ink or signal fill. The scrim is ink at 50%, or black at 60% in dark.

The reference's `ok` (`#17855a`), `bad` (`#cf2f45`) and `idle` (`#6f7c8a`) are one step darker here and its signal tints one step lighter, so that every signal word meets WCAG 2.2 AA; the other reference values are kept. Measured with the WCAG formula:

| Foreground | Light: paper / panel / own tint | Dark: paper / panel / own tint |
|---|---|---|
| Ink | 13.5 / 14.2 / - | 15.4 / 13.5 / - |
| Ink-2 | 6.6 / 6.9 / - | 8.9 / 7.8 / - |
| Live | 6.3 / 6.6 / 5.5 | 7.5 / 6.6 / 5.7 |
| Ok | 5.1 / 5.3 / 4.7 | 8.3 / 7.3 / 6.2 |
| Bad | 5.3 / 5.6 / 4.8 | 7.4 / 6.5 / 6.0 |
| Wait | 5.8 / 6.1 / 4.8 | 8.0 / 7.1 / 6.4 |
| Warn | 4.8 / 5.1 / 4.5 | 9.3 / 8.2 / 6.8 |
| Idle (own tint: `--tint`) | 4.8 / 5.1 / 4.5 | 7.4 / 6.5 / 6.0 |
| Edge, a non-text edge (3:1): paper / panel / fog | 4.3 / 4.6 / 3.5 | 4.0 / 3.6 / 3.7 |
| Log text, then line numbers, on the log ground | 11.3, 5.1 | 15.3, 5.8 |

**Lamps** (`ui/Icon.jsx`) carry status by shape as well as colour: a filled disc with a knocked-out check for Succeeded and idle agents, with "!" for Succeeded with issues, with a cross for Failed and offline agents, and with two bars for Pending approval; a ring with two bars for the other waits, with a slash for Canceled, and with a dash for Skipped and disabled agents; a dashed ring for Queued; and a spinning arc for Running and busy agents, which stands still under reduced motion. Every lamp sits beside its word ([section 2](#status-labels)), so colour is never the only signal.

### Type

Two faces, both bundled from their `@fontsource-variable` packages under OFL-1.1 (named in `NOTICE`), so they render the same on every system and in the screenshots. Archivo, with its width axis, carries the identity: headings are set heavy and wide. JetBrains Mono is for what is read character by character: build numbers, SHAs, token prefixes, paths, log lines and variable names.

| Role | Face | Size / line height | Weight, width | Use |
|---|---|---|---|---|
| Page title | Archivo | 24 to 34 (fluid) / 1.12 | 800, 116% | The one h1 per screen, including the run title |
| Dialog title | Archivo | 19 / 26 | 800, 112% | Dialog titles |
| Section | Archivo | 17 / 24 | 700, 112% | Section headings over a list |
| Body | Archivo | 14 / 21 | 400; 600 for names and buttons | Rows, fields, navigation |
| Small | Archivo | 13 and 12 | 400; 600 for labels and chips | Second lines, meta, table headers, hints, chips |
| Code | JetBrains Mono | 12.5 / 20 | 400; 600 for build numbers | Logs, SHAs, build numbers, paths |

Figures are tabular wherever they align or update. Copy is sentence case everywhere, with no all-caps labels.

### Layout

**Shell.** A 236px sidebar on fog holds, from the top: the mark and the wordmark "pipelines" (800, 118% wide) with the button that folds it to a rail, then the categories of [section 1](#1-layout-and-navigation), the first of them the user's projects, as text items under 12px semibold group labels in ink-2 that are disclosure buttons with a chevron. The current page is filled ink with paper text, and the Dashboard item carries the only count, in a wait-coloured badge. Guide, My account and the user row with **Sign out** sit at the bottom. The sidebar stays in view while the screen scrolls. The screen sits on paper with a 28px top padding and a 16 to 44px side gutter, at most 1380px wide. At 900px and below the sidebar folds behind a **Menu** button in a 48px fog top bar and opens as a full-height drawer over a scrim.

**Page head.** On a project page the project's name stands above the h1 as a small semibold ink-2 link to its Dashboard. The h1, a line about the data in ink-2 under it, and the screen's actions at the right. Item pages (a pipeline, an environment) lead with a 38px round back link. The run page and the pipeline page follow the title with a line of facts: separate phrases with the values in ink, never joined by middle dots. The "•" in a run title stays, because it is the run's documented title ([Run titles](#run-titles)).

**Lists.** Every list sits on the canvas under a 2px ink rule, never inside a card. Rows are ruled in `--rule`, highlight on hover and are led by their lamp; the object's name is in 600 ink and is the row's link, and a second line in ink-2 carries its context. Times and durations are right-aligned in tabular figures. Table headers are 12px ink-2, with no band and no zebra stripes. A table that does not fit scrolls inside its own frame, so the page never scrolls sideways. Approvals and failing pipelines are stacked items: a bold title, a meta line, an instruction quote behind a 3px rule, and the error line in the code face.

**Tabs** are pill buttons; the pressed one is filled ink. Tabs that are separate addresses, such as Agents and Pools, are links in the same pills, and the current one has `aria-current="page"` and is filled ink. **Buttons:** the one primary action per view is filled ink, and the others are outlined in `--edge`. A destructive action is outlined in red and confirmed by name. Button text names the action, with no arrow. Controls are 34 to 36px tall, and 44px below 640px.

**Run page.** When an approval waits, the review banner sits above the header on the wait tint, with its **Review** button. Under the head comes the stage rail: each stage is a 26px lamp on a 4px rounded track, with the stage name in bold under it and its facts in ink-2, one per line. The track is green into a stage that was reached, blue into the running stage, red into a stage that failed, and dashed rule-grey into a stage not reached. It has no arrowheads, because it reads left to right. Stages stand in `dependsOn` columns; below 640px they stack and the track runs down the left edge. The **Jobs** tab is a workbench: the jobs tree on panel beside the log pane, which is set in the code face on the dark log ground, with line numbers dimmed and error and warning lines marked by a 3px bar and a faint tint.

**Dialogs** (every create and edit form, the queue dialog, the review panel and every confirmation) open centred over a scrim; see [Overlay layer, dialog, rail and tabs](#overlay-layer-dialog-rail-and-tabs). Toasts are ink with paper text at the bottom right.

**Sign-in** is the one centred column: the mark and wordmark over the form, on a panel with a 10px radius, on fog.

Radii step down with the size of the thing: 10px for dialogs and the jobs workbench, 6px for controls, 3px for chips. Only floating things (dialogs, menus, popovers, toasts) carry a shadow.

### Overlay layer, dialog, rail and tabs

M14d put every menu, list and modal on one layer, so that nothing is clipped by a dialog body or a scrolling table. This is what was built.

- **Popover** (`ui/Popover.jsx`) is the one floating panel under every overflow menu and every select. It is a manual popover (`popover="manual"`), so it lives in the browser's top layer: no dialog body or table frame clips it, and it sits above an open modal dialog. The parent owns open and closed. The panel closes on a pointer-down outside it and its trigger, when focus moves outside both, on Escape and when the user navigates (`useDismiss` in `hooks.js`; the shell hides open panels before it navigates). The trigger counts as inside, so a click on it toggles. The panel is on the panel surface with a 1px edge border, the float shadow and the control radius, scrolls past its height limit (256px unless the part sets another) and fades in over 120 ms.
- **Placement** (`lib/place.js`, a pure function) puts the panel below its anchor when it fits, else above when there is more room there, else below with its height cut so the list scrolls. A select's list is as wide as its field, a menu's is at least 176px wide and ends at the button's right edge, and the left edge is kept 8px inside the window, so a list stays inside the viewport at 1280 and at 360 pixels. The position is written with CSSOM property sets, which the CSP allows, and follows resize, scroll and size changes.
- **Dialog** (`ui/Dialog.jsx`) is the only modal. It is a native `dialog` opened with `showModal`, so the page behind it is inert, and it is centred by the dialog's own auto margins. It has three widths by purpose, each capped at the window width less 32px: `sm` 440px for confirmations and short questions (Renew, Rotate, Delete), `md` 560px, the default, for forms, and `lg` 720px for the role editor and the variable group editor. Below 640px a form (`md`, `lg`) fills the screen and a confirmation (`sm`) stays a centred card. The classes that make this live in `Dialog.jsx`; `app.css` holds only the scrim. The header holds the title and, on a form, a Close icon button; a dialog that has only Close (a value shown once, a detail) keeps that button in its footer. The body scrolls and the footer, with the primary action and Cancel, stays in place. It fades in with a 4px rise over 160 ms, and not at all under reduced motion. Focus goes to the first field and is trapped, and returns to the opener, or to the main region when the opener is gone. The native `cancel` event is kept: Escape closes the dialog through it unless a call is running, so a value that is shown once is not lost to a stray key. `Dialog` does not use `useDismiss`; an open list inside it stops Escape in the capture phase, so the first Escape closes the list and a second closes the dialog.
- **Sidebar** rows are 32px (44px below 640px). The current page is filled ink with paper text and `aria-current="page"`. The current project, which is not a page, is semibold with a dot at the row's end and `aria-current="true"`; in the rail its letter square is filled instead. Category headings are 12px semibold ink-2 buttons with a chevron that turns when the category is closed. The rail is 56px wide with 36px icon buttons. Whether the rail applies is decided in script with `matchMedia('(min-width: 901px)')`, the width at which the shell's grid appears, so the drawer layout never shows a rail.
- **Link tabs** (`LinkTabs` in `ui/Tabs.jsx`) are the existing pills as links inside a `nav` named for the pages, 32px tall (44px below 640px), the current one `aria-current="page"` and filled ink.
- **Folder tree** rows are a disclosure button with a folder glyph; a folder that has a record has an overflow menu with **Delete folder** at the row's end, and the delete asks for a confirmation that names the folder.
- **Renew** is a small dialog: four segments with visually hidden radio buttons, each a bold number over "days", the chosen one filled ink and an unavailable one dimmed; one pair of lines for the current and new date; one line for a used-up token and one for unavailable segments.
- **New folder** is a form dialog with one path field whose hint names the rules.

### Principles

1. **One bold thing.** The stage rail is the one drawn element; nothing else on any screen competes with it.
2. **Ruled rows, not cards.** Lists sit on the canvas under one heavy rule; structure comes from rules and alignment.
3. **The lamp is the status.** Every status is a lamp with its word, in its signal colour. Red appears only where something failed.
4. **Loud titles, quiet frame.** Headings are heavy and wide; the sidebar, rules and headers stay fog, rule and ink-2.
5. **One primary action per view,** filled ink; everything else is outlined.
6. **Motion answers a person.** A dialog rises 4px and fades in over 160 ms, a menu or list fades in over 120 ms and a toast rises in 180 ms; the running lamp spins. Reduced motion turns all of it off.

### Review against the generic defaults

| Default | Used? | Decision |
|---|---|---|
| The shadcn look: Inter, zinc greys, one radius, an icon on every button | No | Archivo set heavy and wide, the reference's navy-and-fog palette, radii that step down, text-only navigation; Lucide icons only on icon buttons, search fields and facts |
| SaaS card kit: identical rounded cards with soft shadows | No | Lists are ruled rows on the canvas; only floating things have a shadow |
| All-caps eyebrows above headings | No | Group labels are 12px sentence case; headings stand alone |
| Meta strings joined with middle dots | No | Facts are separate phrases; the run title's "•" is kept as documented |
| Monospace for small data labels | Partly, from the reference | Mono only for what is read character by character: build numbers, SHAs, paths, logs |
| A top bar with search, a bell and an avatar | No | No top bar on a desktop; search belongs to each list |
| KPI tiles and sparklines | No | The Dashboard answers with the items themselves |
| The reference's product name | No | The product name stays "pipelines", and the reference's mark is redrawn as the house mark |

Not ported from the reference, because the API has no data for them or they would change a documented behaviour: per-row stage chains and stage pass-rate bars on the pipeline page, the per-run duration chart, the four-step new-pipeline wizard (the create form stays a dialog), a pool page with its own tabs (Pools and Agents are two pages under one strip of links), Active and Disabled tabs on Users, the roles list-and-editor split view, approve and reject on the Dashboard (decisions stay on the run page, [section 7](#7-approvals-on-the-run-page)), and expandable environment rows.

## 20. Guide

Routes `/guide` and `/guide/{page}`. Permission: `guide.view`, judged over every role the user holds; the Guide needs no project and is read-only.

- **Home:** "Writing pipelines", the four authoring references ([yaml-reference.md](yaml-reference.md), [expressions.md](expressions.md), [variables.md](variables.md), [logging-commands.md](logging-commands.md)), then every task page of [tasks/](tasks/README.md), grouped by category in the README's order, each group with its count. Each task row: name (linking to its page), tier, purpose and status: "Available" when the server has the task's manifest, otherwise "Not in v1:" with the README's tier meaning. A search over name and purpose, a tier filter and an availability filter narrow the list.
- **Page:** the page's title, a link back to the Guide, and for a task its category, tier and status. Headings, paragraphs, lists, tables, inline code, emphasis, links and code blocks render as React elements; any markup in a page shows as text. A link to another Guide page opens it in the Guide, and a link to the same page scrolls to the heading. A link to a page outside the Guide, such as a tech-debt row, renders as plain text.
- **Data:** `GET /api/guide` (the task list with each task's category, tier, purpose and availability, and the references) and `GET /api/guide/{page}` (one page as a tree of blocks), each read once ([api/rest.md](api/rest.md#guide)). The server embeds the pages when it is built, so a changed page reaches the Guide with the next server build, and nothing under `docs/migration/` is included ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)).
