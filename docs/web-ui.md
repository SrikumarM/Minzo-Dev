# Web UI

> Status: implemented in milestone M14 ([ADR 0021](adr/0021-web-ui-spa-embed-and-live-logs.md)) and redesigned in M14b, which added the Tokens, Robots, Roles, Projects and Guide screens, the pipeline and environment tabs and approvals on the run page ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)). The API additions still deferred are listed in [section 16](#16-api-additions-this-ui-needs) with their tech-debt ids, and each screen says what it does without them.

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
13. [Tasks](#13-tasks)
14. [Users, roles and projects](#14-users-roles-and-projects)
15. [Audit log](#15-audit-log)
16. [API additions this UI needs](#16-api-additions-this-ui-needs)
17. [Not in v1](#17-not-in-v1)
18. [Open items](#18-open-items)
19. [Visual design](#19-visual-design)
20. [Guide](#20-guide)

## 1. Layout and navigation

A labelled left sidebar holds the product mark and name, the project switcher, the screens, and at the bottom the Guide, My account and the user row with **Sign out**. At 900px and below the sidebar folds away: a top bar shows a **Menu** button, which opens the sidebar as a sheet over the page; Escape, the close button, a click outside it or any navigation closes it, and the rest of the page cannot be reached while it is open.

| Group | Screen | Route | Scope |
|---|---|---|---|
| | Dashboard | `/p/{project}` | Project; its review panel covers every project the user can read |
| Delivery | Pipelines | `/p/{project}/pipelines` | Project |
| Delivery | Environments | `/p/{project}/environments` | Project |
| Agents | Pools and agents | `/agents` | Global |
| Agents | Tokens | `/admin/regtokens` | Global |
| Agents | Robots | `/admin/robots` | Global |
| Project settings | Connections | `/p/{project}/connections` | Project |
| Project settings | Library | `/p/{project}/library` | Project |
| Administration | Users | `/admin/users` | Global |
| Administration | Roles | `/admin/roles` | Global |
| Administration | Projects | `/admin/projects` | Global |
| Administration | Audit log | `/admin/audit` | Global |
| Administration | Tasks | `/tasks` | Global |
| (bottom) | Guide | `/guide` | Any role |
| (bottom) | My account | `/account` | Signed-in user |

- **Which items show.** An item shows when the user holds that screen's view permission somewhere it applies: the catalogue entry whose screen is the item and whose id ends in `.view` ([rbac.md](rbac.md#permission-matrix)). Project items also need a current project. A group with no visible item is hidden. My account always shows. Hiding an item is a convenience: the server checks every call ([Permissions in the UI](#permissions-in-the-ui)).
- **Project switcher.** A searchable select under the product name lists `GET /api/projects`: every project for a user with a global role, otherwise the projects where the user holds a role. Picking a project opens the same screen in it; an item page (a pipeline or an environment) opens that screen's list. The browser remembers the last project as `ci.lastProject`, the only value the SPA keeps in browser storage.
- **After login** the user goes back to the page that sent them to Login, when it is a path the SPA knows that starts with a single `/` (not `//` or `/\`), so a crafted link cannot send a fresh session to another site. Otherwise the user lands on the remembered project's Dashboard while `GET /api/projects` still lists it, else on the first listed project's. A user with no project sees "No projects yet", which says an administrator must give the account a role; My account and Sign out still work.
- **Dashboard count.** The Dashboard item carries the number of pending approvals the user can decide, across every project they can read, from every page of `GET /api/approvals?decidable=true` every 15 s. It shows only when it is above 0, for a user who holds `approvals.view` somewhere; its accessible name ends ", n approvals waiting for your review" ("approval" when n is 1).
- **Old links.** `/approvals`, the M14 inbox, opens the Dashboard of the remembered or first project.
- A run has a global route, `/runs/{id}`, so links from the Dashboard, the audit log and git host statuses work without a project.
- Completed actions show a toast at the bottom of the window for 5 s. A failed action never shows a toast: its error stays beside the action.

## 2. Rules for every screen

Every screen is built from the same parts: a page header with the title and the screen's primary action; a toolbar with search and filters above each list; tables with right-aligned numeric columns and at most one row action plus an overflow menu ("More actions for `<object>`"); status chips; create and edit forms in a side sheet (full screen below 640px); confirmations that name the object; toasts for completed actions; and empty states that say what to do next. A choice of an existing object (pool, environment, project, role, user, connection, pipeline or folder) is a searchable select fed by the API, never a free-text field. The pickers read every page of their list and filter in the browser ([TD-96](tech-debt.md#register)).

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

Run history, environment deployments and the audit log page with **Load more**. Every other list, the project picker included, reads every page, 200 items at a time.

### Errors

| Response | What the UI does |
|---|---|
| `401` | Go to Login, then back to the same page after sign-in. An open sheet's input is lost. |
| `403 password_change_required` | Show the **Choose a password** form ([section 4](#4-login-and-my-account)). |
| `400`, `403`, `404`, `409` | Show the server's `message` in the sheet or dialog that failed, or beside the action or panel, with no Retry. Refusals such as `escalation`, `self_assignment`, `last_admin`, `locked` and `in_use` show the same way, with the server's text. |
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
| **New pipeline** (side sheet): name, connection (a select of the project's git connections), repository, default branch (`main`), YAML path (`pipeline.yml`), folder (a select of the existing folders, or a new path such as `web/frontend`, which wins over the select) | `pipelines.create` | `POST /api/projects/{p}/pipelines`, then the new pipeline's page. A `422` shows the compile diagnostics. |

### Recent tab

Pipelines that have runs, newest run first. Each row: status lamp, the pipeline name with its folder path beneath, the last run as its title ([Run titles](#run-titles)) with its reason, requester and branch, then on the right when it started and its duration. Empty state: "No pipeline has run yet. Open one from All and run it."

### All tab

A folder tree, sorted by name at each level. Each folder is a button that collapses or expands it; folders start expanded, and every folder opens while a search is typed. A folder shows only when it holds a pipeline the user can see. Each pipeline row: status lamp, name, and its last run's title, or "No runs yet".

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
| **Move**: the folder select, or a new path | `pipelines.move` | `PATCH /api/projects/{p}/pipelines/{id}` with `{folder}` ([api/rest.md](api/rest.md#patch-apiprojectsppipelinesid)), audited as `pipeline.update` |

Four tabs:

| Tab | Shows | Data |
|---|---|---|
| **Runs** (default) | The Runs table above, for this pipeline | `GET /api/runs?project={p}&pipelineId={id}&limit=50` |
| **Stages** | One row per stage name: its latest result, the run that last ran it with that run's requester and branch, its start time and elapsed time, from the pipeline's latest 50 runs. A stage none of them ran shows "Not run in the last 50 runs". | [`GET .../pipelines/{id}/stages`](api/rest.md#get-apiprojectsppipelinesidstages) ([TD-97](tech-debt.md#register)) |
| **Branches** | Each branch that has runs with its latest run: result, title, requester, when and duration, newest first | [`GET .../pipelines/{id}/branches`](api/rest.md#get-apiprojectsppipelinesidbranches) |
| **Analytics** | Pass rate (Succeeded and Succeeded with issues over completed runs) and average duration of the latest 50 completed runs, each with the number of runs it covers | [`GET .../pipelines/{id}/analytics`](api/rest.md#get-apiprojectsppipelinesidanalytics) |

**Edit** is not in v1 ([TD-79](tech-debt.md#register)): the `PATCH` route changes only the folder. When Edit ships, it edits the connection, repository, default branch, YAML path, status name and pipeline-settings variables, and the status name field carries a hint: "Changing this renames the required check on the git host. Update branch protection at the same time, or pull requests wait for the old name."

### Queue dialog

A side sheet, "Run `<pipeline>`".

1. **Branch.** Defaults to the pipeline's default branch. A short name or a full `refs/heads/` ref.
2. **Runtime parameters.** The form loads the parameters that the root file declares at the head of that branch from [`GET /api/projects/{p}/pipelines/{id}/parameters?branch=`](api/rest.md#get-apiprojectsppipelinesidparameters), when the sheet opens and again when the user leaves the branch field or presses Enter, never per keystroke, because each load fetches from the git host. The call needs `runs.queue`. A `422` lists its diagnostics under the branch. One field per parameter, labelled with `displayName`:

   | Parameter | Field |
   |---|---|
   | Has `values` | Select list |
   | `string` | Text field |
   | `number` | Number field |
   | `boolean` | Checkbox |
   | `stringList` | List of text values |
   | `object` and the step, job, deployment and stage types | YAML text area. Only the server validates it. |

   A parameter with no `default` is required ([yaml-reference.md](yaml-reference.md)). The field is not marked `required` in HTML, so an empty one reaches the server, whose `422` names it. An empty field is left out of the request, so the server applies the default.

3. **Variables.** Name and value rows. The sheet says: "A variable with the same name in the YAML wins over this value." ([variables.md](variables.md#queue-time-and-pipeline-settings-variables))
4. **Queue run** calls `POST /api/projects/{p}/pipelines/{id}/runs`.
   - `201`: go to the run page.
   - `422`: list the diagnostics in the sheet and keep the user's input.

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

Drawn from the plan's stages and their dependencies: cards left to right in `dependsOn` columns, joined by lines, solid into a stage that was reached and dashed into one that was not; below 640px the columns stack ([section 19](#19-visual-design)). Each card shows:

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
| **New environment** (side sheet: name) | `environments.create` | `POST /api/environments`. A `409` means the name exists. |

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
- **Editor:** a side sheet per kind, with the fields from [environments-and-approvals.md](environments-and-approvals.md#3-checks):

  | Kind | Fields |
  |---|---|
  | `branch_control` | Allowed branches, one per line |
  | `required_template` | Repository, paths, refs |
  | `approval` | Approver roles and approver users (searchable multi-selects of the roles and users), minimum approvals, "The person who requested the run may approve it", timeout in minutes, instructions |
  | `exclusive_lock` | None. Its config is `{}`. |

- **Every save posts the whole ordered list:** `POST /api/environments/{id}/checks`. A `422` shows the message in the sheet, without the server's `check N (kind):` prefix; an unknown approver role is one.

**Resources.** Data: `GET /api/environments/{id}/resources`, polled every 15 s.

- Table: name, agent status, enabled, tags.
- Resources are added by registering an agent with `--environment` ([agents.md](agents.md)); there is no Add resource. The empty state says so and links to Tokens.

| Action | Permission | Calls |
|---|---|---|
| **Edit tags** | `environments.resources.edit` | `PATCH /api/environments/{id}/resources/{resourceId}` |
| **Remove** (overflow). The confirmation says the agent stays in its pool. | `environments.resources.edit` | `DELETE /api/environments/{id}/resources/{resourceId}` |

## 9. Pools and agents

Route `/agents`, or `/agents?pool=<name>` for one pool. Permission: `pools.view` for the pools and `agents.view` for the agents.

**Pools.** Data: `GET /api/pools`.

- Table: name, description, agents, idle, busy, offline, disabled. **Show agents** filters the agents table to the pool.
- **New pool** (`pools.create`, side sheet: name and description): `POST /api/pools`. A pool cannot be renamed.

**Agents.** Data: `GET /api/agents`, filtered by `pool` and `status`. Under Own scope only the agents registered by a token or robot the user created.

- **Toolbar:** search by name or hostname, a pool select and a status select.
- **Table:** name, status, pool, hostname, OS and architecture, agent version, last heartbeat (relative), environments with tags.
- **Status** is one of:
  - **Idle:** online, no current dispatch.
  - **Busy:** online with `currentDispatchId`.
  - **Offline:** no heartbeat for 45 s ([agents.md](agents.md)).
  - **Disabled.**

**Agent detail** opens in a side sheet from the agent's name and shows the system capabilities (read-only) and the user capabilities.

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
| **Create token** (side sheet): name, auto-create (with new pool names the first agent may create), allowed pools, allowed environments, hold until enabled, max uses (empty for unlimited), expires in days (1 to 365, default 7) | `regtokens.create` | `POST /api/regtokens` |
| **Revoke token** (overflow, with a confirmation) | `regtokens.revoke` | `POST /api/regtokens/{id}/revoke` |

### Robots

Route `/admin/robots`. Permission: `robots.view`. A robot is a registration token for an autoscaler: it never expires and never creates pools ([security.md](security.md#threat-model)).

- **Warning,** on the screen and in the create sheet: "A robot token never expires: anyone holding it can register agents into its pools until it is revoked or rotated. Keep it in the autoscaler's secret store, not in a VM image."
- **Table:** name, state (Active or Revoked), allowed pools, allowed environments, uses, last used, and "Never expires". Data: `GET /api/robots` ([api/rest.md](api/rest.md#robots)).
- **Detail** (a side sheet from the name): allowed pools and environments, hold until enabled, uses, last used, created by, created, rotated and revoked times, and the agents it registered (name, status, pool, registered) from `GET /api/agents?registeredBy={id}`.

| Action | Permission | Calls |
|---|---|---|
| **Create robot** (side sheet): name, allowed pools, allowed environments, hold until enabled, max uses. No auto-create and no expiry. | `robots.create`, from a signed-in session | `POST /api/robots` |
| **Rotate value** (overflow). The confirmation says the old value stops at once and registered agents keep working. | `robots.rotate`, from a signed-in session | `POST /api/robots/{id}/rotate`; the new value shows once |
| **Revoke robot** (overflow). It cannot be brought back. | `robots.revoke` | `POST /api/robots/{id}/revoke` |

## 11. Connections

Route `/p/{project}/connections`. Permission: `connections.view`.

- **Table:** name with its URL, kind, trigger mode, webhook URL with **Copy**, poll health, status health. A search box filters by name or URL. Data: every page of `GET /api/connections`, kept to this project's.
- **Create and edit** (side sheet; `connections.create`, and `connections.edit` for the row's **Edit**): `POST /api/connections` and `PATCH /api/connections/{id}`. The form has kind, name, URL, the auth fields for that kind, and the webhook secret. The field shapes are in [api/rest.md](api/rest.md#apiconnections). The UI has no delete; `DELETE /api/connections/{id}` needs `connections.delete`.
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
- **New variable group** (`variablegroups.create`) and **Edit variables** (`variablegroups.edit`) open a side sheet of name, value and secret rows. The user can replace a secret value or switch a variable between plain and secret.
- **Delete** (overflow, `variablegroups.delete`) asks for confirmation.

**Secure files** (`/api/secure-files`; view `securefiles.view`):

- Table: name, size, uploaded by, upload time.
- **Upload file** (`securefiles.upload`) sends `multipart/form-data`, at most 1 MiB. **Delete** (overflow, `securefiles.delete`) asks for confirmation.

## 13. Tasks

Route `/tasks`. Permission: `tasks.view`. Data: `GET /api/tasks`.

- **Table:** name, linking to the task's [Guide](#20-guide) page, versions, built-in or plugin, availability. A search box filters by name.
- The task's inputs and examples are on its Guide page; the screen has no inputs dialog.
- **No import button.** The plugin SDK is post-v1 ([roadmap.md](roadmap.md#post-v1-deferred-2026-10-21)). When it ships, import stays a CLI command (`ci-server task import`). `tasks.import` guards no screen action until then.

## 14. Users, roles and projects

The rules behind these screens (scopes, the no-escalation rule, the last-Admin guard) are in [rbac.md](rbac.md#guards). A refused change shows the server's message in the sheet or dialog.

### Users

Route `/admin/users`. Permission: `users.view`; under Own scope only the user's own account. Data: `GET /api/users` and `GET /api/roles`.

- **Table:** user (username, display name and email), roles ("`<role>`, global" or "`<role>` in `<project>`"), state (Active, Must change password or Disabled). A search box filters by username, display name or email.

| Action | Permission | Calls |
|---|---|---|
| **New user** (side sheet): username, display name, email, roles | `users.create`, from a signed-in session | `POST /api/users`. The one-time password is shown once, to hand to the user. |
| **Edit** (side sheet): display name, email, and roles: a global role select and project rows (a project select and a role select), at most one global role and one per project | `users.edit`, plus cover of every role assigned or removed | `PATCH /api/users/{id}` |
| **Reset password** (overflow) | `users.resetpassword` | `POST /api/users/{id}/password-reset` shows a new one-time password and signs the user out everywhere |
| **API tokens** (overflow): list and revoke | `users.tokens` | `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` |
| **Disable** or **Enable** (overflow) | `users.disable` | `POST /api/users/{id}/disable` or `/enable` ([api/rest.md](api/rest.md#apiusers)) |

A user who does not hold Admin cannot change their own roles (`403 self_assignment`), and no change may leave the platform without an enabled global Admin (`409 last_admin`).

### Roles

Route `/admin/roles`. Permission: `roles.view`. Data: `GET /api/roles` with grants and holders ([api/rest.md](api/rest.md#apiroles)) and the catalogue from `GET /api/permissions`.

- **Table:** role (name, id and description), number of permissions ("All" for Admin), number of users. A search box filters by name, id or description.
- **Admin** shows "Locked" and the reason: "Admin holds every permission, including those later releases add. It cannot be edited or deleted, so no role change can lock everyone out." It can be cloned.
- **Role editor** (a side sheet; read-only as **View** without `roles.edit`): name, id (on create only, following the name until typed; approval checks name a role by its id, so it cannot change), description, a **Reaches** summary of the sidebar screens the role opens (marked "own items" where every view on a screen is Own), and the catalogue grouped by sidebar menu, screen and area with a checkbox per permission. A ticked ownable permission gets a scope select, "All items" or "Own items". Ticking an action also grants its area's view; clearing the view clears the area.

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
- **New project** (`projects.create`, side sheet: name): `POST /api/projects`. Names are lowercase and cannot change.

## 15. Audit log

Route `/admin/audit`, or `/admin/audit?row=<id>` to open the list at one row. Permission: `audit.view`; under Own scope only the rows whose actor is the user. Data: `GET /api/audit` ([api/rest.md](api/rest.md#audit-log)), 100 rows at a time with **Load more**.

- **Chain state** in the header, from `GET /api/audit/chain` every 15 s ([security.md](security.md#audit-log-integrity)):
  - **Verified:** the count of sealed rows, the head (sequence, the start of its hash, when it was sealed) and when it was checked.
  - **Broken:** the kind and sequence of the first break, a link "Show the first broken row", which opens the list at that row and marks it "First break", and when it was checked ([TD-98](tech-debt.md#register)).
  - **Not yet checked:** "No verify has run on this chain yet."
  - Unsealed rows, when there are any: how many wait for the sealer and since when.
- **Verify** (`audit.verify`) runs `POST /api/audit/verify` and shows the new state.
- **Table:** time, actor (or "system"), action, target. **Show data** expands a row's `data` as JSON; secret values are already redacted ([rbac.md](rbac.md#audit-log)).
- **Filters:** a search over the loaded rows, an actor select (with `users.view`), and a **Filters** sheet for action, target type and id, and time range. The API matches one action name; an action area (for example `approval.*`) is filtered in the SPA from the loaded pages.
- A target that is a run links to its page.

## 16. API additions this UI needs

The endpoints and fields this UI asked for, and what M14 and M14b shipped. [api/rest.md](api/rest.md) documents each shipped shape; a deferred part names its row in [tech-debt.md](tech-debt.md#register).

| # | Endpoint or field | Used by | In v1 |
|---|---|---|---|
| A1 | `GET /api/projects` | Project picker | Shipped in M4 |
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
| | `GET /api/tasks` | Tasks | Shipped in M14 as `{name, versions, builtIn, inputs}` items, with no `id`; `inputs` left in M14b, for the Guide ([shape](api/rest.md#apitasks)) |
| | `GET /api/dispatches/{id}/logs?stream=1` | Log viewer | Shipped in M14; the event format is settled ([shape](api/rest.md#get-apidispatchesidlogsstream1-sse)) |
| | `GET /api/permissions` and `effective` on `GET /api/me` | Sidebar; every permission check | Shipped in M14b ([shape](api/rest.md#get-apipermissions)) |
| | `GET`, `POST`, `PATCH` and `DELETE /api/roles`; `POST /api/users/{id}/disable` and `/enable` | Roles; Users | Shipped in M14b ([shape](api/rest.md#apiroles)) |
| | `/api/robots`, with rotate and revoke | Robots | Shipped in M14b ([shape](api/rest.md#robots)) |
| | `GET /api/audit/chain`, `POST /api/audit/verify` | Audit log header | Shipped in M14b ([shape](api/rest.md#get-apiauditchain)) |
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

This section is the design plan for the SPA, rewritten for milestone M14b before any markup changed and then reviewed against its brief. `web/src/style.css` implements its tokens and shared parts; each screen's own styles sit beside it in `web/src/screens/` and use only these tokens. The platform has no brand kit of its own and is not affiliated with any company ([TRADEMARKS.md](TRADEMARKS.md)), so this plan is the brand kit: no company colours, logos or fonts are used. It is numbered last so that every earlier section keeps its number.

The M14 plan drew the right pictures (the run track, the status lamps) inside the wrong frame. Its screens were stacks of panels with rows of bordered buttons, creation happened in long dialogs with free-text fields, and nothing in the shell had an icon, a search box or a toolbar, so the product read as form filling. This plan keeps what worked and replaces the frame.

### Brief

- **Audience:** CI/CD engineers who queue runs, read failures and keep agents registered; release approvers who decide what reaches production, often from a phone; platform admins who define who can do what.
- **Primary job:** see what is failing, what waits for your decision, and what is deployed where, then act on it in one or two clicks; find any object (a pipeline, a token, a user) by typing part of its name.
- **Setting:** a tool opened many times a day, on office monitors and on phones in daylight or a dark room, on networks that may have no internet access. Nothing loads from another origin, and the page follows the system's light or dark setting.

### Idea: the signal box, worked from the lever frame

M14 borrowed the signal box's diagram panel. M14b borrows how a signalman works it. A signal box has a lever frame: one row of numbered levers, each with a plate that names what it moves, so the operator reaches for a place, not a menu. It has the line diagram on the wall, where each section of track has a lamp. And it has the train register, a ruled book of every movement, looked up by name and time.

The SPA maps onto that: the labelled sidebar is the lever frame (each screen a plate with a drawn icon and its name, grouped as the R10 menus), the run track stays the line diagram and the one memorable element, the status lamps stay the lamps, and every list is a register: ruled rows you search and filter, with one action per row. The icons are drawn in the language of the line diagram: 1.5px strokes with round ends, circles for stations, straight track between them. The product mark is a short stretch of that track: a hollow station, a line, and a lit lamp.

### Colour

Seven named colours per theme. Every other tone is a step of one of them. Light and dark are two value sets of the same tokens, chosen by `prefers-color-scheme` (R4).

| Token | Light | Dark | Role |
|---|---|---|---|
| Ballast (`--ground`) | `#F1F2EF` | `#131413` | The frame: sidebar and window ground. A cool grey with a trace of green by day, a near-neutral black by night, never navy. |
| Paper (`--surface`) | `#FFFFFF` | `#1B1D1B` | The working sheet, tables, side sheets, menus, inputs. |
| Graphite (`--ink`) | `#1F2630` | `#E8EBE7` | Text, the drawn track, icons in the active item, the primary button fill, the focus ring. |
| Signal red (`--red`) | `#B42318` | `#F2735F` | Failed, rejected, offline, error messages. Never decoration. |
| Signal amber (`--amber`) | `#8A5200` | `#E2A94B` | Waiting for a decision, a lock or a start; expiring soon; succeeded with issues; the count of approvals waiting. |
| Signal green (`--green`) | `#17703F` | `#5DC58B` | Succeeded, idle agents, approved, active tokens. |
| Muted (`--muted`) | `#566070` | `#A2A9A3` | Secondary text, table headers, group labels, icons at rest. |

Derived steps:

| Token | Light | Dark | Use |
|---|---|---|---|
| `--raised` | `#E6E8E3` | `#2A2D2A` | The active sidebar item (a neutral pill), hover on rows and menu items. |
| `--line` | `#DCDFD9` | `#323632` | 1px edge of the sheet, side sheets, menus and grouped regions (decorative, not a control boundary). |
| `--rule` | `#ECEEEA` | `#272A27` | Row rules in tables and lists, one step lighter than `--line`. |
| `--edge` | `#7D858E` | `#737B74` | Input, select, search and secondary-button borders. |
| `--red-tint`, `--amber-tint`, `--green-tint` | `#FDECEA`, `#FCF1DE`, `#E5F3EA` | `#3B1F1A`, `#352A10`, `#16301F` | Grounds of status chips, the warning line and toasts that report a failure. |

Contrast (WCAG 2.2: text 4.5:1; icons, control edges and focus rings 3:1), measured:

| Foreground | Light on Paper / Ballast / raised | Dark on Paper / Ballast / raised |
|---|---|---|
| Graphite | 15.2 / 13.6 / 12.3 | 14.1 / 15.4 / 11.6 |
| Muted | 6.4 / 5.7 / 5.2 | 7.1 / 7.7 / 5.8 |
| Signal red | 6.6 / 5.9 / 5.3 | 6.0 / 6.5 / 4.9 |
| Signal amber | 6.4 / 5.7 / 5.2 | 8.1 / 8.8 / 6.6 |
| Signal green | 6.1 / 5.5 / 5.0 | 7.9 / 8.6 / 6.5 |
| Control edge | 3.7 / 3.3 / 3.0 | 3.9 / 4.2 / 3.2 |
| Each signal colour on its own tint | 5.7 red, 5.7 amber, 5.4 green | 5.3 red, 6.7 amber, 6.7 green |
| Primary label (Paper on a Graphite fill) | 15.2 | 14.1 |

Colour is never the only signal (R6, R8). A status is a lamp shape plus its section 2 label, and a status chip pairs the same lamp with a word:

| Status | Lamp (16px icon) | Colour |
|---|---|---|
| Succeeded | Filled disc with a check | Signal green |
| Succeeded with issues | Ring with a check | Signal amber |
| Failed | Filled disc with a cross | Signal red |
| Canceled | Ring with a slash | Graphite |
| Running | Ring with its right half filled | Graphite |
| Queued | Dashed ring | Muted |
| Pending approval | Filled disc with two bars (held) | Signal amber |
| Waiting for lock, Waiting for manual start, Waiting for authorization | Ring with two bars | Signal amber |
| Skipped | Ring with a dash | Muted |
| Agent idle, busy, offline, disabled | Filled disc, half disc, ring with a cross, ring with a dash | Signal green, Graphite, Signal red, Muted |

The accent is the data: colour appears on lamps, chips, the approvals count and errors, and nowhere in the chrome. The one primary button per view is a Graphite fill.

### Type

The page loads no font file (R2). Most common UI faces ship under the SIL Open Font License, which is outside the allowed licences, so every face is a system stack.

| Role | Stack | Why |
|---|---|---|
| Text, headings, numbers | `Seravek, "Gill Sans Nova", Ubuntu, Calibri, "DejaVu Sans", source-sans-pro, sans-serif` | A humanist sans in the line of the lettering railways put on their signs and lever plates. It reads at 12px on a phone and is not the neo-grotesk every dashboard kit defaults to. Figures use `font-variant-numeric: tabular-nums` in tables, durations and counts. |
| Log text, commit SHAs, token prefixes, file paths in diagnostics | `ui-monospace, "Cascadia Mono", "Segoe UI Mono", "Liberation Mono", Menlo, Consolas, monospace` | Log output is fixed-width text, and a SHA or a token prefix is code. The monospace face has no other job: labels, build numbers and table headers stay in the text face. |

Scale on a 4px grid, weights 400 and 600 only:

| Step | Size / line height | Use |
|---|---|---|
| Small | 12 / 16 | Table headers, group labels, meta lines, hints, chip text (the floor; nothing smaller) |
| Body | 14 / 20 | Cells, the sidebar, form fields, buttons, log text |
| Section | 16 / 24, 600 | Side sheet and panel titles, the product name |
| Title | 24 / 32, 600 | The one h1 per screen; 20 / 28 below 640px |

Copy is sentence case everywhere, including the sidebar, group labels, table headers, buttons, chips and status labels. The capitals in the ASCII sketches of sections 3 to 15 show layout only.

### Layout

One left edge per screen: the h1, the toolbar, table text and the drawn track all start on the same line, 24px inside the sheet (16px below 640px). Text is left-aligned; numeric columns (durations, counts, sizes) are right-aligned in tabular figures. Nothing is centred except the text of an empty state and the sign-in column, which stands alone in the window.

**Shell (R3): a tinted frame and a white sheet.** The sidebar, 232px, sits on Ballast with no rule against the sheet. From the top: the product mark and name (the working name `pipelines`, defined once in `web/src/app.jsx` for open item O1); the project switcher, a searchable select; then the menus of R10 as rows of a 16px outline icon and a label, 32px tall on a 34px pitch, with sentence-case group labels in Muted 12px. The active item is a neutral `--raised` pill with the label and icon in Graphite; no coloured bar. Guide and My account sit at the bottom, above the user row: the user's initial and display name, and Sign out. The Dashboard item carries the number of approvals waiting for the user's decision in an amber count; it is the only count in the sidebar, because it is the only queue that needs action (R85). The working sheet is Paper, inset 8px from the window's top, right and bottom, with an 8px radius, a 1px `--line` edge and no shadow. There is no top bar on a desktop: nothing would fill it.

Below 900px the sidebar folds behind a Menu button in a 48px top bar that also holds the product mark; the button opens the sidebar as a full-height sheet from the left over a scrim, with the main region inert, and Escape or the Close button returns focus to Menu. The sheet then fills the window with no inset or radius.

```text
desktop (1280)
+-----------------+------------------------------------------------------------+
| o--* pipelines  | Pipelines                                    [New pipeline]|
| [web          v]| Every pipeline in web, newest run first.                   |
|                 |                                                            |
| # Dashboard   2 | [/ Search pipelines      ] [Folder v] [Status v]  12 items |
|                 | Name                Last run              Branch   Duration|
| Delivery        | ---------------------------------------------------------- |
| = Pipelines     | (v) web-app         20261023.4 2 min ago  main      4 min  |
| o Environments  |                                       [Run]  [...]         |
|                 | (x) orders-api      20261023.2 1 h ago    main      1 min  |
| Agents          |                                                            |
| [] Pools and .. |                                                            |
| ~ Tokens        |                                                            |
| @ Robots        |                                                            |
|                 |                                                            |
| Project settings|                                                            |
| ...             |                                                            |
|                 |                                                            |
| ? Guide         |                                                            |
| (o) My account  |                                                            |
| L Lee  Sign out |                                                            |
+-----------------+------------------------------------------------------------+

phone (360)
+------------------------------+   Menu open
| [=] o--* pipelines           |   +------------------------+-----+
+------------------------------+   | o--* pipelines     [x] |scrim|
| Pipelines      [New pipeline]|   | [web              v]   |     |
| [/ Search pipelines        ] |   | # Dashboard          2 |     |
| [Folder v] [Status v]        |   | Delivery               |     |
| (v) web-app                  |   | = Pipelines            |     |
|     20261023.4, main, 4 min  |   | ...                    |     |
|                       [...]  |   | L Lee Tan     Sign out |     |
+------------------------------+   +------------------------+-----+
```

**The shared parts (R6, R7).** Every screen is built from the same parts in `web/src/ui/`:

- *Page header:* the h1, an optional one-line Muted description of the data (never of the interface), and the screen's actions at the right; the primary one is the Graphite fill. Below 640px the actions wrap under the title.
- *Toolbar:* above each list, a 32px search field with a search icon (the label names what it searches) on the left, then filters as selects, and the item count in Muted at the right.
- *Tables* are rules and alignment: Muted 12px sentence-case headers with no band, `--rule` row lines, no zebra, numbers right-aligned. Each row offers at most one visible action (a text button) and an overflow menu (a 32px icon button named "More actions for <object>") with the rest, so no row carries a row of bordered buttons. A wide table scrolls inside its own frame below 640px; the page never does.
- *Status chips:* a 20px tag with a 4px radius on the status's tint with the lamp and a word in the status colour, never a bare coloured dot.
- *Side sheets* hold every create and edit form: 480px from the right on Paper with a `--line` edge and the only shadow besides menus, a title row with a Close icon button, a scrolling body, and a footer with the primary action and Cancel. Below 640px the sheet is full screen. Short confirmations stay centred dialogs that name the object ("Revoke token build-farm?").
- *Selects* for every existing object (R7): a combobox that filters a listbox as the user types. The single select shows the chosen name; the multi-select shows each choice as a chip with a remove button. The lists come from the API, never from free text.
- *Toasts* say that an action finished ("Token revoked"), Paper text on a Graphite fill at the bottom of the window, gone after 5 s, announced politely to screen readers. Errors stay beside the action that failed, not in a toast.
- *Empty states* say what belongs in the list and offer the action that adds it when the user may take it.

**Dashboard.** Unchanged in spirit: regions of one sheet divided by rules, not separate cards, read in the order of the primary job. The approvals waiting for the user lead the first row beside the failing pipelines; What's deployed where spans the second; Agents and Recent runs share the third. Each region keeps its heading, count, loading, error and empty state.

**Run page: the line diagram.** The memorable element. The header (lamp, build number as the h1, pipeline, branch, commit message, actions at the right), then the track: stages are stations on a drawn Graphite line in `dependsOn` columns, solid into stages that ran, dashed into stages not reached, stopping at a red lamp where a stage failed. A stage held for approval shows the amber held lamp, and the approval review sits on the run page itself (R81-R86). Below the track: the jobs tree beside the log viewer; on a phone they stack and the track runs top to bottom.

```text
+----------------------------------------------------------------------------------+
| (=) 20261020.3                                      [Cancel] [Redeploy] [...]   |
| dotnet-iis-app, Fix the login redirect, main 3f2a9c1, by lee.tan, 6 min          |
+----------------------------------------------------------------------------------+
| Build ------------ Deploy_staging ------------ Deploy_production                 |
| (v) Succeeded      (v) Succeeded               (=) Waiting for your review       |
+----------------------------------------------------------------------------------+
```

### Principles

1. **The lamp is the status.** One status mark per row: a lamp with its label, or a chip that pairs them. Red appears only where something failed or is offline, once per object.
2. **Quiet frame, loud facts.** The sidebar, rules and headers stay Ballast, `--line` and Muted. Ink and colour go to names, build numbers, errors and the decisions waiting.
3. **Find, then act.** Every list opens with search; every row has one obvious action, and the rest wait in its overflow menu.
4. **Pick, never type, an existing object.** Pools, environments, projects, roles, users, connections, pipelines and folders are chosen from the API's own list.
5. **One primary action per view**, a Graphite fill (New pipeline, Queue run, Save). Secondary actions are outlined; destructive ones are outlined in Signal red and confirmed by name. Button text names the action and carries no arrow.
6. **Motion answers a person.** A side sheet slides 16px and fades over 160 ms when opened, a menu fades over 120 ms; nothing moves on its own. Under `prefers-reduced-motion: reduce` every transition is off.
7. **Every state has words.** Loading keeps the headings and says Loading; an error says what failed and how to fix it, with Retry; an empty list says what belongs there.
8. **Works in one hand, by keyboard, in the dark.** Every screen works from 360px with no sideways page scroll and 44px targets below 640px; every control shows a 2px Graphite focus ring with a 2px offset; side sheets and dialogs keep focus inside, close on Escape and return focus to their opener; both themes meet the contrast table above.

### Review against the brief

The first draft of this plan was checked against the defaults that generated interfaces fall into (the frontend-design tells) and against the tells of generated dashboards in the taste-skill app-screen rules, section 14, by asking what the same prompt for any admin tool would produce. Each default, whether the plan used it, and what changed:

| Default | Used? | Decision |
|---|---|---|
| Cream ground with a terracotta accent | No | Ballast is a cool grey from the track bed; the only hues are the three signal colours, each tied to a status. |
| Near-black ground with one acid accent | Partly, revised | The dark theme is near-black because the brief now includes a dark room, but it has no accent of its own: the same three signals, lifted for contrast. The first draft used a blue-grey slate for dark; it moved to a neutral black with the trace of green the light ground has, because a slate night theme is the kit default. |
| Broadsheet layout: hairlines, zero radius, dense columns | No | One 8px radius for the sheet, 6px for controls, 4px for chips; rows keep 12px of padding. |
| SaaS card kit: identical rounded cards, soft grey shadow, gradient washes | No, revised | The first draft gave every list its own bordered card on the sheet. Lists now sit directly on the sheet under their toolbar; only the Dashboard divides regions, by rules. Shadows only on side sheets, dialogs and menus, which float; no gradients anywhere. |
| All-caps eyebrow over every heading | No | Group labels in the sidebar are 12px sentence case; headings stand alone. |
| Meta strings joined with middle dots | No | Meta lines are phrases with commas ("main 3f2a9c1, by lee.tan"). |
| `WORD — fragment` labels | No | Labels are plain phrases. |
| Tinted near-black standing in for black | Kept, with a reason | Graphite `#1F2630` is the ink of the light theme, used as a colour (the drawn track, the primary fill, the focus ring). |
| Monospace for small data labels | No | Monospace only for logs, SHAs, token prefixes and diagnostic paths; build numbers and counts use the text face with tabular figures. |
| Arrows appended to links and buttons | No | Buttons name their action. The only chevrons are the select's disclosure and the user row's. |
| Neo-grotesk UI face (the kit default, and the taste-skill "kit's own face" tell) | No | A humanist system stack in the line of railway lettering. |
| Dark or tinted sidebar with a coloured active pill and a left bar (section 14) | No, revised | The first draft marked the active item with a Graphite left bar. It became a neutral `--raised` pill with the label unchanged, the sidebar on the window ground. |
| "Welcome back" greeting, hero header (section 14) | No | Every h1 is the screen's noun (KTD9) at 24px. |
| KPI tiles with icons in tinted circles, sparklines, a green "+12.5%" (section 14) | No | The Dashboard answers with the items themselves and the regions' counts, no tiles. |
| A zebra table under uppercase headers with a checkbox, avatar, chip and kebab on every row (section 14) | No, revised | The first draft gave every row a status chip and a kebab and kept the M14 text buttons. Rows now carry one status mark, one text action where most rows need it, and the overflow menu; no checkboxes, because there are no bulk actions. |
| Saturated chips with white text (section 14) | No | Pale tints with the status colour as text. |
| The accent on every button, tab and link (section 14) | No | One Graphite primary per view; tabs are Graphite underlines; links are Graphite. |
| A top bar with search, a bell and an avatar on every screen (section 14) | No, revised | The first draft kept the M14 top bar on a desktop. It went: the product, project and user moved into the sidebar, search belongs to each list's toolbar, and the bar appears only below 900px, where it holds the Menu button. |
| A coloured icon per category, icons in boxes down a list (section 14) | No | One house icon set, 16px outline at 1.5px, Muted at rest and Graphite when active, in the sidebar and as single affordances (search, close, more). |
| Placeholder people and vanity totals (section 14) | No | Screenshots show the seeded data at its real size. |
| A count on every sidebar item | No | One count, on Dashboard, with an accessible name that says what it counts ("2 approvals waiting for your review"). |

Cut in the review: a coloured left bar on failing rows (the red lamp already marks the row), a summary strip of counts above the Dashboard (the regions' own counts answer it), a breadcrumb trail above every h1 (the sidebar already shows where you are; item pages link back to their list in the description line), an icon on every button (only icon-only buttons such as Close and More carry one, with an accessible name), and an animated pulse on running lamps (motion no person asked for).

## 20. Guide

Routes `/guide` and `/guide/{page}`. Permission: `guide.view`, judged over every role the user holds; the Guide needs no project and is read-only.

- **Home:** "Writing pipelines", the four authoring references ([yaml-reference.md](yaml-reference.md), [expressions.md](expressions.md), [variables.md](variables.md), [logging-commands.md](logging-commands.md)), then every task page of [tasks/](tasks/README.md), grouped by category in the README's order, each group with its count. Each task row: name (linking to its page), tier, purpose and status: "Available" when the server has the task's manifest, otherwise "Not in v1:" with the README's tier meaning. A search over name and purpose, a tier filter and an availability filter narrow the list.
- **Page:** the page's title, a link back to the Guide, and for a task its category, tier and status. Headings, paragraphs, lists, tables, inline code, emphasis, links and code blocks render as React elements; any markup in a page shows as text. A link to another Guide page opens it in the Guide, and a link to the same page scrolls to the heading. A link to a page outside the Guide, such as a tech-debt row, renders as plain text.
- **Data:** `GET /api/guide` (the task list with each task's category, tier, purpose and availability, and the references) and `GET /api/guide/{page}` (one page as a tree of blocks), each read once ([api/rest.md](api/rest.md#guide)). The server embeds the pages when it is built, so a changed page reaches the Guide with the next server build, and nothing under `docs/migration/` is included ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)).
