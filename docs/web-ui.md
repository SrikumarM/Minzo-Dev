# Web UI

> Status: implemented in milestone M14 ([ADR 0021](adr/0021-web-ui-spa-embed-and-live-logs.md)). The API additions that M14 deferred are listed in [section 16](#16-api-additions-this-ui-needs) with their tech-debt ids, and each screen says what it does without them.

The web UI is the React SPA that `ci-server` serves (milestone M14). This document lists every screen: what it is for, what it shows, which actions it offers, the permission each action needs, and the REST call behind it. It starts with the **Dashboard**, the home screen that shows in one view what is failing, what waits for approval, what is deployed where, and whether the agents can take work.

Related: [api/rest.md](api/rest.md), [rbac.md](rbac.md), [environments-and-approvals.md](environments-and-approvals.md), [deployment-strategies.md](deployment-strategies.md), [artifacts-and-redeploy.md](artifacts-and-redeploy.md), [agents.md](agents.md), [git-hosts.md](git-hosts.md), [roadmap.md](roadmap.md#m14-web-ui-react-spa).

A call or field that M14 deferred carries its tech-debt id, for example ([TD-81](tech-debt.md#register)). [Section 16](#16-api-additions-this-ui-needs) lists every addition, shipped and deferred.

## Contents

1. [Layout and navigation](#1-layout-and-navigation)
2. [Rules for every screen](#2-rules-for-every-screen)
3. [Dashboard](#3-dashboard)
4. [Login](#4-login)
5. [Pipelines](#5-pipelines)
6. [Run](#6-run)
7. [Approvals inbox](#7-approvals-inbox)
8. [Environments](#8-environments)
9. [Pools and agents](#9-pools-and-agents)
10. [Registration tokens](#10-registration-tokens)
11. [Connections](#11-connections)
12. [Library](#12-library)
13. [Tasks](#13-tasks)
14. [Users and roles](#14-users-and-roles)
15. [Audit log](#15-audit-log)
16. [API additions this UI needs](#16-api-additions-this-ui-needs)
17. [Not in v1](#17-not-in-v1)
18. [Open items](#18-open-items)
19. [Visual design](#19-visual-design)

## 1. Layout and navigation

A top bar holds the project picker and the user menu (display name, **Sign out**). A left navigation lists the screens:

| Group | Screen | Route | Scope |
|---|---|---|---|
| | Dashboard | `/p/{project}` | Project |
| | Pipelines | `/p/{project}/pipelines` | Project |
| | Approvals | `/approvals` | All projects the user can read |
| | Environments | `/p/{project}/environments` | Project |
| | Pools and agents | `/agents` | Global |
| Admin | Registration tokens | `/admin/regtokens` | Global |
| Admin | Connections | `/p/{project}/connections` | Project |
| Admin | Library | `/p/{project}/library` | Project |
| Admin | Tasks | `/tasks` | Global |
| Admin | Users and roles | `/admin/users` | Global |
| Admin | Audit log | `/admin/audit` | Global |

- The project picker lists `GET /api/projects`: every project for a user with a global role, otherwise the projects where the user holds a role. Switching project keeps the current screen. The browser remembers the last project as `ci.lastProject`, the only value the SPA keeps in browser storage.
- **After login** the user goes back to the page that sent them to Login, when it is a path the SPA knows that starts with a single `/` (not `//` or `/\`), so a crafted link cannot send a fresh session to another site. Otherwise the user lands on the remembered project's Dashboard while `GET /api/projects` still lists it, else on the first listed project's. A user with no role sees "No projects yet", which says an administrator must give the account a role; My account and Sign out still work.
- **Approvals** carries a badge: the number of pending approvals the user can decide (`canApprove`, see [section 7](#7-approvals-inbox)).
- A run has a global route, `/runs/{id}`, so links in approval cards, notifications and the audit log work without a project.
- Every screen is readable by every role, because every role holds `*.read` ([rbac.md](rbac.md#permission-matrix)). Global screens (pools, agents, tokens, tasks, users, audit log) need a global role ([rbac.md](rbac.md#project-scoped-vs-global-roles)). New users get no role by default, so an admin assigns one; a user with only project roles sees `403` on the global screens. The Dashboard's Agents panel shows pool counts only to a user with a global role, and always lists the project's offline targets. The Admin group is shown to everyone; its write actions are hidden from users without the permission.
- **Approvals badge** polls every 15 s, only for a user with a role. It counts the pending approvals with `canApprove`, over every page.

## 2. Rules for every screen

### Status labels

Every status shows an icon **and** a text label. Colour is never the only signal.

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

The status values are in [api/rest.md](api/rest.md#status-values). A waiting reason replaces Queued or Running while it is set. The UI offers no action for the manual start or the fork authorization: a user with `runs.queue` calls [`POST /api/runs/{id}/stages/{name}/start`](api/rest.md#post-apirunsidstagesnamestart) or [`POST /api/runs/{id}/authorize`](api/rest.md#post-apirunsidauthorize).

### Durations: ran and waited

In v1 a run, stage or step shows one elapsed time: from its start to its end, or to now while it runs, in at most two units ("4 min 11 s"). The ran and waited split below waits for `waitedSeconds` on run objects, which the server does not record yet ([TD-78](tech-debt.md#register)).

A run that holds at an approval gate for two days did not build for two days. The split shows every run duration as two numbers:

- **Waited**: wall-clock time during which at least one stage was `waiting` for approval or waiting for the environment lock, and no job of the run was queued or running. Parallel waiting stages are not added together.
- **Ran**: total time minus waited time.

Example: `4m 11s ran · 17h 2m waited`.

### Times

The API sends UTC ([api/rest.md](api/rest.md#conventions)). The UI shows times in the browser's time zone, relative when under 7 days, in one unit ("12 min ago"), with the absolute time and zone on hover. Dates read day, month, year ("15 Oct 2026").

### Permissions in the UI

1. After login the SPA reads `GET /api/me` (roles) and `GET /api/roles` (permissions per role). `GET /api/roles` does not say which permissions only a global role grants, so the SPA keeps that list itself: `users.manage`, `projects.manage`, `tasks.import`, `pools.manage`, `agents.manage` and `regtokens.manage`.
2. On project screens it uses the user's effective role in that project: a project role overrides the global role ([rbac.md](rbac.md#project-scoped-vs-global-roles)). On `/runs/{id}` and on approval cards it uses the effective role in the item's own `project`.
3. It hides a button the user cannot use.
4. Hiding is a convenience only. The server checks every call, and the UI shows a `403` the same way as any other error.

Approval buttons need more than the permission (approver lists, self-approval). The server sends `canApprove` per approval so the UI does not repeat those rules. One server function decides both the field and the approve call, so they cannot disagree. It is `true` only when the approval is pending and rules 1 to 4 of [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve) all hold, including that this user has not decided yet. When it is `false`, `cannotApproveReason` says why: `no_permission`, `not_approver`, `requester`, `already_decided` or `not_pending`.

### Refresh

| Screen | How it refreshes |
|---|---|
| Dashboard, lists | Poll every 15 s. |
| Run page | Poll `GET /api/runs/{id}` and `GET /api/runs/{id}/timeline` together every 5 s until the run is `completed`; the timeline carries no run status. |
| Log viewer | SSE stream, `GET /api/dispatches/{id}/logs?stream=1`, resumed after the last line received ([section 6](#log-viewer)). |

All polling stops while the browser tab is hidden and refreshes once when it becomes visible again. The next poll starts only after the previous one has answered.

Only the log stream needs the 3 s live-log target ([architecture.md](architecture.md#3-non-functional-requirements-and-assumptions)), so it is the only SSE connection. The run page polls ([open item 18.2](#18-open-items)).

Run history, the inbox's Decided tab and the audit log page with **Load more**. Every other list, the project picker included, reads every page, 200 items at a time.

### Errors

| Response | What the UI does |
|---|---|
| `401` | Go to Login, then back to the same page after sign-in. An open dialog's input is lost. |
| `403 password_change_required` | Show the **Choose a password** form ([section 4](#4-login)). |
| `400`, `403`, `409` | Show the server's `message` next to the action that failed, or in the panel that failed to load, with no Retry. |
| `422` | Show the message. When `diagnostics` are present, list each as `file:line:col  message`. |
| Network error or `5xx` | Show an error with **Retry** inside the panel or table that failed. The rest of the screen keeps working. |

## 3. Dashboard

Route `/p/{project}`. Permission: `*.read`. This is the home screen.

It answers four questions: what is broken, what is waiting for a decision, which build runs in which environment, and whether the agents can take work. Each panel loads and fails on its own.

```
┌─ Dashboard · project: platform ──────────────────────────── refreshes every 15 s ──┐
│ Failing pipelines (2)                     │ Pending approvals (1)                  │
│ FAILED orders-api  20261021.4             │ dotnet-iis-app  20261020.3  production │
│   Deploy_dev > SetUp: exit code 1         │   waited 17h 2m · expires in 6h 58m    │
│   failing 2 runs, since 10:12             │   0 of 1 approvals                     │
│                                           │   [Approve & Release]  [Reject]        │
├───────────────────────────────────────────┴────────────────────────────────────────┤
│ What's deployed where                                                              │
│ Pipeline         │ staging                       │ production                      │
│ dotnet-iis-app   │ 20261020.3 · 2 h ago          │ 20261018.1 · 3 d ago            │
│                  │                               │ PENDING APPROVAL 20261020.3     │
│ docker-api-app   │ 20261021.1 · DEPLOYING        │ -                               │
│ orders-api       │ 20261019.2 · 2 d ago          │ 20261019.2 · 2 d ago            │
│                  │ LAST ATTEMPT FAILED 20261021.4│                                 │
├───────────────────────────────────────────┬────────────────────────────────────────┤
│ Agents                                    │ Recent runs                            │
│ windows-iis-prod  10 idle · 1 busy · 1 off│ OK     20261021.2 library-ci   main 2m │
│ linux-docker-builds 3 idle · 0 busy       │ FAILED 20261021.4 orders-api   main 4m │
│ OFFLINE TARGET web-04 (production)        │ RUN    20261021.1 docker-api   main 1m │
└───────────────────────────────────────────┴────────────────────────────────────────┘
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

### Pending approvals

- **Each row:** pipeline, build number, environment, stage, waited time (now minus `requestedAt`), time to `expiresAt`, "n of m approvals", and a **Redeploy** badge when `isRedeploy`.
- Rows the user can decide (`canApprove`) show **Approve & Release** and **Reject**. Both open the same comment dialog as the inbox ([section 7](#7-approvals-inbox)). Other rows are read-only.
- **Warning style** when less than 1 hour is left before expiry. An expired approval skips the stage ([environments-and-approvals.md](environments-and-approvals.md#6-reject-and-timeout)).
- **Order:** longest waiting first.
- **Data:** every page of `GET /api/approvals?status=pending`, kept to the items whose `project` is this project in the browser: the server has no `project` filter ([TD-81](tech-debt.md#register)).

### What's deployed where

A grid: one row per pipeline that has a deployment job, one column per environment in the project.

- **Rows:** every pipeline with a started deployment job, in pipeline order. A row whose deployments never succeeded shows `-` in each cell.
- **Columns** are ordered by environment id, which is creation order ([open item 18.1](#18-open-items)). Create environments in promotion order (`dev`, `staging`, `production`).
- **Live build in a cell.** The newest started deployment job of the pipeline to the environment decides how the cell is read:
  - **A job with VM targets** (a `targets` snapshot, `resourceType: virtualMachine`): each target of that job's run runs the build of its newest lifecycle dispatch of this pipeline that ended `Succeeded` or `SucceededWithIssues`. The cell shows the build that most targets run (the newer build on a tie). A target with no such dispatch, or whose resource was deleted, counts in the total but never wins.
  - **Any other job** (a pool deployment): the newest run in which every started deployment job targeting the environment ended `Succeeded` or `SucceededWithIssues`. A later stage of the same run that never ran (an approval expired, say) does not undo an earlier stage's deployment.

  The cell shows the build number, short commit SHA, age, and requester. It shows "Redeploy of `<build number>`" when the run was a redeploy.
- **Mixed line under the live build:** "Mixed: n of m targets on `<build>`", with the amber ring-with-check lamp, when the targets of a VM cell run different builds, for any reason: a `rolling` deployment halted after a failed batch, a run was canceled mid-deployment, or a target was added later. It names the newest other build, `n` counts the targets on it and `m` every target of the snapshot. It stays until one run deploys every target ([deployment-strategies.md](deployment-strategies.md)). The line links to that build's run.
- **Lines not in v1** ([TD-83](tech-debt.md#register)). A deployment in flight or a failed attempt shows on the run page only:

  | Line | Would show when |
  |---|---|
  | DEPLOYING `<build>` | A deployment job targeting the environment is running. |
  | PENDING APPROVAL `<build>` | A stage that deploys here is `waiting` for approval. |
  | WAITING FOR LOCK `<build>` | A stage that deploys here was approved and waits for the environment lock. |
  | LAST ATTEMPT FAILED `<build>` | A deployment job targeting the environment ran and failed after the live build was deployed. A stage stopped by a rejected approval or a failed check does not set it. |

- **Empty cell:** `-` (nothing live).
- **Click** the build number to open the live run.
- **Data:** `GET /api/projects/{p}/deployments/current` ([api/rest.md](api/rest.md#get-apiprojectspdeploymentscurrent)). It is a separate endpoint because the client cannot rebuild the grid from paginated history: a pipeline last deployed months ago would need every page. The server picks the live build and the mixed line; the SPA only renders them.

### Agents

- **One row per pool:** idle, busy, offline and disabled counts. A row links to Pools and agents filtered to that pool.
- **Offline deployment targets.** Every agent that is enabled, offline, and a resource in one of this project's environments is listed by name with those environments. A deployment to that environment fails with `target offline: <name>` before batch 1 ([deployment-strategies.md](deployment-strategies.md#2-target-selection)), so the problem must show before a release is attempted.
- **Data:** counts per pool on `GET /api/pools`, shown only to a user with a global role, because the route is global. Offline targets come from `GET /api/environments/{id}/resources` for each of the project's environments, filtered to `enabled` and `agentStatus: offline`. The agent list is not used for this, because environment names repeat across projects.

### Recent runs

- The last 10 runs in the project, newest first.
- **Each row:** status, build number, pipeline, branch, reason (`IndividualCI`, `Manual`, `Redeploy`, …), requester, start time and elapsed time, or the queue time before it starts. The stage strip waits for a stage summary on the runs list ([TD-76](tech-debt.md#register)), and the ran · waited split for `waitedSeconds` ([TD-78](tech-debt.md#register)).
- **Data:** `GET /api/runs?project={p}&limit=10` ([api/rest.md](api/rest.md#get-apiruns)), with pipeline names from the pipeline list.

## 4. Login

Route `/login`. Permission: none.

- **Form:** username and password. The first admin is created with `ci-server bootstrap-admin` ([README](../README.md#5-minute-quick-start-target-ux)).
- **Submit:** `POST /api/auth/login`, then `GET /api/me`, then the return URL or the last project's Dashboard.
- **One-time password.** When the login answer has `mustChangePassword: true` (a new account, a reset or `bootstrap-admin`), the SPA shows a **Choose a password** form before anything else: current password, new password twice, `POST /api/me/password`. Every other call answers `403 password_change_required` until then.

| Response | Message |
|---|---|
| `401` | "Wrong username or password." |
| `429` | "Too many attempts. Wait one minute and try again." |

- **Sign out** in the user menu calls `POST /api/auth/logout` and returns to Login.
- **My account** in the user menu: change password (`POST /api/me/password`, which signs out the user's other sessions) and API tokens (`GET`, `POST` and `DELETE /api/me/tokens`). A new token's value is shown once, with a copy button.

## 5. Pipelines

Route `/p/{project}/pipelines`. Two tabs.

### Pipelines tab

- **Table:** name, repository, last run (status, build number, branch, short SHA), when, and its elapsed time. The first line of the commit message waits for `sourceMessage` on run objects ([TD-77](tech-debt.md#register)), and the ran · waited split for `waitedSeconds` ([TD-78](tech-debt.md#register)).
- **Sort** by last run (default) or by name. A filter box matches name or repository.
- **Data:** every page of `GET /api/projects/{p}/pipelines`, whose items carry `lastRun`, the newest run on any branch.

| Action | Permission | Calls |
|---|---|---|
| **New pipeline**: name, connection, repository, default branch, YAML path (default `pipeline.yml`) | `pipelines.manage` | `POST /api/projects/{p}/pipelines`. A `422` shows the compile diagnostics. |
| Open a pipeline | `*.read` | Pipeline page |

### Runs tab

- **Table:** every run in the project, newest first, 50 at a time with **Load more**. Status, build number, branch, short SHA, pipeline, reason and requester, start time (or queue time), elapsed time.
- **Filter:** pipeline.
- **Data:** `GET /api/runs?project={p}&pipelineId=&limit=50` ([api/rest.md](api/rest.md#get-apiruns)).
- **Not in v1:** filters by branch, result, reason and requester, and the stage strip ([TD-76](tech-debt.md#register)); the commit message ([TD-77](tech-debt.md#register)).

### Pipeline page

Route `/p/{project}/pipelines/{id}`.

- **Header:** name, connection, repository, default branch, YAML path, and the status check name `ci/<statusName>` when the connection reports status ([git-hosts.md](git-hosts.md#51-what-is-reported)).
- **Run history:** the Runs table filtered to this pipeline.
- **Data:** the pipeline comes from the project's pipeline list, because there is no single-pipeline `GET` ([TD-84](tech-debt.md#register)).

| Action | Permission | Calls |
|---|---|---|
| **Run pipeline** | `runs.queue` | Opens the queue dialog below |

**Edit** is not in v1 ([TD-79](tech-debt.md#register)): the API has no `PATCH /api/projects/{p}/pipelines/{id}`. When it ships, it edits the connection, repository, default branch, YAML path, status name and pipeline-settings variables (`pipelines.manage`), and the status name field carries a hint: "Changing this renames the required check on the git host. Update branch protection at the same time, or pull requests wait for the old name."

### Queue dialog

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
4. **Queue** calls `POST /api/projects/{p}/pipelines/{id}/runs`.
   - `201`: go to the run page.
   - `422`: list the diagnostics in the dialog and keep the user's input.

## 6. Run

Route `/runs/{id}`. Permission: `*.read`. Data: `GET /api/runs/{id}` (run, pinned resources, plan) and `GET /api/runs/{id}/timeline`.

### Header

Status, build number, pipeline (link), reason, requester, branch, short SHA, start time, elapsed time. A redeploy shows "Redeploy of `<build number>`" with a link to the source run. The commit message waits for `sourceMessage` ([TD-77](tech-debt.md#register)); the ran · waited split for `waitedSeconds` ([TD-78](tech-debt.md#register)).

| Action | Shown when | Permission | Calls |
|---|---|---|---|
| **Cancel** | The run is not final | `runs.cancel` | `POST /api/runs/{id}/cancel` |
| **Redeploy** | Result is `Succeeded`, the run is not a redeploy or a pull request run, and none of its own artifacts has `pruned: true` ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#part-2-redeploy)) | `runs.redeploy` | `POST /api/runs/{id}/redeploy`, then go to the new run. A refusal the page cannot see (a pruned artifact of a pinned pipeline-resource run, no artifacts anywhere, an old Plan version) comes back as `409` and shows the server's reason. |
| **Run new** | Always | `runs.queue` | The queue dialog, filled with this run's branch and the parameters the branch still declares |

Cancel and Redeploy act at once, without a confirmation dialog. A `409` shows next to the actions. The permission is judged in the run's own `project`.

### Summary

- **Resources:** `self` SHA, and each template repository's ref and SHA.
- **Parameters** the run was queued with.
- **Artifacts:** name, size, SHA-256. No download from the browser in v1 ([TD-80](tech-debt.md#register)).
- **Errors:** every error issue in the timeline as `stage > job > step: message`, without the implicit stage and job names of a pipeline that declares none. An issue carries no log position (its `lineNumber` is a line of a source file), so its link opens the step's log at the first `##[error]` line that contains the issue message, else at the step's first `##[error]` line, else at its last line. An issue on a job instance, which no step reported, has no link.
- **Git status:** shown when the run reports status, from `gitStatus` on [`GET /api/runs/{id}`](api/rest.md#get-apirunsid). One line: the check name `ci/<statusName>`, the state last posted, and the delivery state: delivered, pending, or failed with the host's error. See [git-hosts.md](git-hosts.md#5-status-reporting). The page stops polling once the run is final, so a delivery after that shows on the next reload ([TD-85](tech-debt.md#register), open item 18.5).

### Stage graph

Drawn from the plan's stages and their dependencies, as stations on a drawn track in `dependsOn` columns ([section 19](#19-visual-design)). The line is solid into a stage that was reached and dashed into one that was not; below 640px the columns stack. Each stage box shows its name, status label, duration, and its jobs with their status.

| Stage state | Extra line in the box |
|---|---|
| `waiting`, reason `approval` | One line per pending approval of the stage: "Pending approval: `<environment>`, n of m" (a manual approval names its job). Links to the inbox. **Approve & Release** shows when `canApprove`. Data: every page of `GET /api/approvals?status=pending`, kept to this run's items in the browser, read only while a stage waits for an approval ([TD-81](tech-debt.md#register)). |
| `waiting`, reason `lock` | "Waiting for lock on `<environment>`" |
| `waiting`, reason `manual` | The label "Waiting for manual start", with no action ([section 2](#status-labels)) |
| Result `Skipped` | "Skipped", plus a reason only when the timeline carries one: the first issue of the stage's job instances, for example "approval expired" ([open item 18.4](#18-open-items)) |

### Jobs and dispatch grid

- **Jobs view:** a tree of stage, job, dispatch and step records, each with status and duration. Selecting a step opens its log. Before the user picks one, the log opens the running dispatch at its running step, else the first failed step.
- **Dispatch grid** for a deployment job with VM resources:
  - One row per batch. One cell per target: resource name, agent, hook, status.
  - Batches skipped by the halt rule still show, as `skipped` ([deployment-strategies.md](deployment-strategies.md)).
  - `on.failure` and `on.success` dispatches show under their target.

### Log viewer

The viewer shows one dispatch and scrolls to the selected step.

- **Finished dispatch** (timeline status `completed`): `GET /api/dispatches/{id}/logs`, 1,000 lines a page with **Load more lines**. To reach an error's line it pages until it finds it.
- **Any other dispatch:** the SSE stream, `GET /api/dispatches/{id}/logs?stream=1` ([api/rest.md](api/rest.md#get-apidispatchesidlogsstream1-sse)), with **Follow** on by default. Scrolling up turns Follow off. The viewer closes the stream on `end`.
- **Dropped stream.** The browser's own reconnect resumes with `Last-Event-ID`. When the stream is closed for good (the 5-minute lifetime, a `503`), the viewer calls `GET /api/me` (a `401` goes to Login), waits 5 s, and opens a new stream with `?after=<last id>`. No line shows twice and none is skipped. "Reconnecting" shows while it waits.
- **Long logs.** While streaming, the viewer keeps the newest 10,000 lines and, once it drops any, says "Showing the newest 10,000 lines" ([TD-90](tech-debt.md#register)).
- **Empty log:** "Waiting for output" while the dispatch runs, "This step produced no output" when it is final, and "This step did not run" when the step was skipped.
- **Formatting:** `##[section]`, `##[error]` and `##[warning]` lines are styled and their prefix is hidden ([logging-commands.md](logging-commands.md)).
- Lines arrive already masked. The UI never unmasks them, and shows each as text, never as HTML.

## 7. Approvals inbox

Route `/approvals`. Permission to view: `releases.read`. Permission to decide: `releases.approve` plus the approval rules.

The card content and the **Approve & Release** and **Reject** flow are specified in [environments-and-approvals.md](environments-and-approvals.md#7-the-approve--release-ui-flow). This screen adds:

- **Tabs:** Pending, and Decided (approved, rejected, expired, canceled).
  - **Pending** reads every page of `GET /api/approvals?status=pending` and shows the oldest request first.
  - **Decided** reads `GET /api/approvals` with no status, drops the pending items in the browser, and shows the newest first, 50 at a time with **Load more**, because decided history has no end.
- **Scope:** all projects the user can read, with a project filter that works in the browser on each item's `project` ([TD-81](tech-debt.md#register)).
- **Cards:** a manual approval names its job where an environment approval names its environment.
- **Buttons:** Approve & Release and Reject show only on cards with `canApprove: true`. Other cards turn `cannotApproveReason` into a sentence:

  | `cannotApproveReason` | Sentence |
  |---|---|
  | `requester` | You requested this run. |
  | `no_permission` | You do not have permission to approve releases in this project. |
  | `not_approver` | You are not one of the approvers for this approval. |
  | `already_decided` | You already decided on this approval. |
  | `not_pending` | This approval is no longer pending. |

- **After a refused decision** (`403` or `409`, for example because another approver decided first), the dialog stays open with the server's message and the list polls again at once.

## 8. Environments

### List

Route `/p/{project}/environments`.

- **Table:** name and number of resources. Agent status per resource is on the Resources tab.
- **Data:** every page of `GET /api/environments`, kept to this project's in the browser.
- **Not in v1** ([TD-82](tech-debt.md#register)): the server-side `project` filter, the last deployment (build number, pipeline, result, when) and the number of checks.

| Action | Permission | Calls |
|---|---|---|
| **New environment** | `environments.manage` | `POST /api/environments`. A `409` means the name exists. |

### Environment page

Route `/p/{project}/environments/{id}`. Two tabs in v1, Resources and Checks.

**Deployments** is not in v1 ([TD-82](tech-debt.md#register)). It would list every deployment job that targeted this environment, newest first: run (build number and commit message), pipeline, stage and job, result, requester, when, ran · waited, from `GET /api/environments/{id}/deployments`.

**Resources.** Data: `GET /api/environments/{id}/resources`.

- Table: name, agent status, enabled, tags.
- Resources are added by registering an agent with `--environment` ([agents.md](agents.md)). The empty state says so and links to Registration tokens.

| Action | Permission | Calls |
|---|---|---|
| Edit tags | `environments.manage` | `PATCH /api/environments/{id}/resources/{resourceId}` |
| Remove resource. The confirmation says the agent stays in its pool. | `environments.manage` | `DELETE /api/environments/{id}/resources/{resourceId}` |

**Checks.** Data: `GET /api/environments/{id}/checks`.

- An ordered list. Users without `environments.manage` see it read-only. This includes Release Managers: the people who pass a gate cannot move it ([rbac.md](rbac.md#permission-matrix)).
- **Editor** (`environments.manage`): add, remove and reorder checks. One form per kind, with the fields from [environments-and-approvals.md](environments-and-approvals.md#3-checks):

  | Kind | Fields |
  |---|---|
  | `branch_control` | Allowed branches |
  | `required_template` | Repository, paths, refs |
  | `approval` | Approver roles, approver users, minimum approvals, allow requester, timeout, instructions |
  | `exclusive_lock` | None. Its config is `{}`. |

- **Save** posts the whole ordered list: `POST /api/environments/{id}/checks`. A `422` shows the message next to the failing check, found by the number in the server's `check N (kind): ...` message; checks show their numbers for that reason.

## 9. Pools and agents

Route `/agents`.

**Pools.** Data: `GET /api/pools`.

- Table: name, description, total agents, idle, busy, offline, disabled.
- **New pool** (`pools.manage`): `POST /api/pools`.

**Agents.** Data: `GET /api/agents`, filterable by `pool` and `status`.

- **Table:** name, pool, hostname, OS and architecture, agent version, status, last heartbeat (relative), environments with tags.
- **Status** is one of:
  - **Idle:** online, no current dispatch.
  - **Busy:** online with `currentDispatchId`. Links to the run.
  - **Offline:** no heartbeat for 45 s ([agents.md](agents.md)).
  - **Disabled.**

**Agent detail** opens in a side panel and shows the system capabilities (read-only) and the user capabilities.

| Action | Permission | Calls |
|---|---|---|
| Enable or disable | `agents.manage` | `PATCH /api/agents/{id}` with `enabled` |
| Edit user capabilities | `agents.manage` | `PATCH /api/agents/{id}` with `userCapabilities` |
| Delete. The confirmation says this also removes its environment resources and stops its secret working. | `agents.manage` | `DELETE /api/agents/{id}` |

## 10. Registration tokens

Route `/admin/regtokens`.

- **Table:** name, allowed pools, allowed environments (`project/environment`), auto-create, hold until enabled, uses of max uses, expiry, revoked. Data: `GET /api/regtokens`.

| Action | Permission | Calls |
|---|---|---|
| **New token**: name, allowed pools, allowed environments, auto-create, hold until enabled, expiry (at most 365 days), max uses | `regtokens.manage` | `POST /api/regtokens` |
| **Revoke** | `regtokens.manage` | `POST /api/regtokens/{id}/revoke` |

After create, the token value shows once, with **Copy** and the warning "This token is shown only once." Closing the dialog discards it. See [runbooks/rotate-registration-token-and-agent-secret.md](runbooks/rotate-registration-token-and-agent-secret.md).

## 11. Connections

Route `/p/{project}/connections`.

- **Table:** name, kind, URL, trigger mode, webhook URL with **Copy**, poll health, status health. Data: `GET /api/connections`.
- **Create and edit** (`connections.manage`): `POST /api/connections` and `PATCH /api/connections/{id}`. The form has kind, URL, the auth fields for that kind, and the webhook secret. The field shapes are in [api/rest.md](api/rest.md#apiconnections).
- **Write-only secrets.** `auth` and `webhookSecret` are never returned. The edit form shows "Set" with a **Replace** button and never a value. The API does not say whether a secret is set, so the form shows "Set" for every existing connection.

Git kinds (`github`, `gitlab`, `ms-git-repos`, `generic-git`) add these fields ([api/rest.md](api/rest.md#apiconnections)):

| Field | Shown when | Notes |
|---|---|---|
| `triggerMode` | Always | `webhook` (default), `poll` or `both`. Hint: "Use `poll` only when the git host cannot reach this server." ([git-hosts.md](git-hosts.md#2-trigger-modes)) |
| `pollIntervalSeconds` | `triggerMode` is `poll` or `both` | Default 60, minimum 30 ([git-hosts.md](git-hosts.md#35-interval-and-rate-limits)). |
| Webhook secret | `triggerMode` is `webhook` or `both` | Without it the connection accepts no delivery, so the form warns when it is empty. |
| `reportStatus` | Kind is not `generic-git` | On by default. Hidden for `generic-git`, which has no status API. Switching it off shows a hint: "Remove the check from branch protection, or pending checks block merges." ([git-hosts.md](git-hosts.md#55-switching-reporting-off)) |

- **Webhook URL** shows only when `triggerMode` is `webhook` or `both`. In `poll` mode the host must have no webhook for the connection.
- **Switching from `webhook` to `poll` or `both`** shows: "The first poll records the current branches and pull requests and starts no runs." Switching to `poll` also shows: "Pushes before the first poll are not built. Switch to `both` first." ([git-hosts.md](git-hosts.md#33-baseline-on-the-first-poll))
- **Poll health** comes from `pollState`: the last poll, and its error when it failed.
- **Status health** comes from `statusState`: the last delivery, and its error when the host rejected a post.
- A row with a poll or status error shows the error with a warning label. [git-hosts.md](git-hosts.md#9-failure-modes) lists the causes and fixes.
- Host setup (tokens, required checks, DMZ proxy) is in [git-hosts.md](git-hosts.md#7-host-setup).

## 12. Library

Route `/p/{project}/library`. Two tabs. Writes need `secrets.manage`.

**Variable groups** (`/api/variable-groups`): name and a variables table.

- A secret variable shows "Secret" and never its value.
- The user can replace a secret value or switch a variable between plain and secret.

**Secure files** (`/api/secure-files`):

- Table: name, size, upload time.
- **Upload** sends `multipart/form-data`. **Delete** asks for confirmation.

## 13. Tasks

Route `/tasks`. Data: `GET /api/tasks`.

- **Table:** name, versions, built-in or plugin.
- **Detail** shows the task's inputs: name, type, required, default and options, in manifest order. Each task's page is under [tasks/](tasks/README.md) in the repository; the UI does not link to it.
- **No import button.** The plugin SDK is post-v1 ([roadmap.md](roadmap.md#post-v1-deferred-2026-10-21)). When it ships, import stays a CLI command (`ci-server task import`).

## 14. Users and roles

Route `/admin/users`. Writes need `users.manage`.

**Users.** Data: `GET /api/users`.

- Table: username, display name, email, roles (global and per project).
- **New user:** `POST /api/users`. The answer's one-time password is shown once, to hand to the user.
- **Edit:** display name, email, enabled, and roles (at most one global role and one per project) with `PATCH /api/users/{id}`.
- **Reset password:** `POST /api/users/{id}/password-reset` shows a new one-time password and signs the user out everywhere.
- **API tokens** of the user: list and revoke (`/api/users/{id}/tokens`).
- **Projects:** create one with `POST /api/projects` (`projects.manage`). Names are lowercase and cannot change.

**Roles.** The four roles and their permissions, read-only, from `GET /api/roles`.

## 15. Audit log

Route `/admin/audit`. Data: `GET /api/audit` ([api/rest.md](api/rest.md#audit-log)). Needs `*.read` in a global role.

- **Table:** time, actor (or "system"), action, target. Expanding a row shows `data` as JSON; secret values are already redacted ([rbac.md](rbac.md#audit-log)).
- **Filters:** actor, action, target type and id, time range. The API matches one action name; an action area (for example `approval.*`) is filtered in the SPA from the loaded pages.
- A target that is a run or an approval links to its screen.

## 16. API additions this UI needs

The endpoints and fields this UI asked for, and what M14 shipped. [api/rest.md](api/rest.md) documents each shipped shape; a deferred part names its row in [tech-debt.md](tech-debt.md#register).

| # | Endpoint or field | Used by | In v1 |
|---|---|---|---|
| A1 | `GET /api/projects` | Project picker | Shipped in M4 |
| A2 | On `GET /api/projects/{p}/pipelines`, per pipeline: `lastRun` (run summary), `firstError` (`{stage, job, step, message}`), `failureStreak`, `failingSince`; and a `failing=true` filter that applies the [failing rule](#failing-pipelines) | Pipelines tab; Failing pipelines | Shipped in M14 ([shapes](api/rest.md#failing-pipelines)). `lastRun` is on every item; `firstError`, `failureStreak` and `failingSince` only on `failing=true` items, which also carry `failedRun`, the failed run the row opens. The failing list is not paginated |
| A3 | `GET /api/runs?project=&pipelineId=&branch=&result=&reason=&requestedBy=&limit=&cursor=`, each item with a stage summary (name, status, result) | Runs tab; pipeline page; Recent runs | Shipped in M14 with `project` (required), `pipelineId`, `limit` and `cursor`; items add `startedAt` and `finishedAt` ([shape](api/rest.md#get-apiruns)). The other filters and the stage summary: [TD-76](tech-debt.md#register) |
| A4 | `project`, `sourceMessage` (first line of the head commit message) and `waitedSeconds` ([definition](#durations-ran-and-waited)) on run objects | Every run list; run header; permissions on `/runs/{id}` | `project` shipped in M14, on every run answer. `sourceMessage`: [TD-77](tech-debt.md#register). `waitedSeconds`: [TD-78](tech-debt.md#register) |
| A5 | `GET /api/projects/{p}/pipelines/{id}/parameters?branch=`: the root parameters at that branch | Queue dialog | Shipped in M14 ([shape](api/rest.md#get-apiprojectsppipelinesidparameters)). It reads the root file's declarations without a compile, needs `runs.queue`, and answers `{branch, sha, parameters}` |
| A6 | `PATCH /api/projects/{p}/pipelines/{id}`, including `statusName` | Pipeline edit | [TD-79](tech-debt.md#register) |
| A7 | `GET /api/runs/{id}/artifacts/{name}/download`, a redirect to a presigned GET URL | Run summary | [TD-80](tech-debt.md#register) |
| A8 | On `GET /api/approvals`: `project` and `runId` filters, and `GET /api/approvals/{id}`; per item `project`, `canApprove` and `cannotApproveReason` ([rules](#permissions-in-the-ui)) | Approvals inbox; Pending approvals; run page | `project` shipped in M10; `canApprove` and `cannotApproveReason` in M14, on list items and on the approve and reject answers ([shape](api/rest.md#get-apiapprovalsstatuspending)). The filters and the single-approval route: [TD-81](tech-debt.md#register) |
| A9 | `GET /api/environments/{id}/deployments` | Environment Deployments tab | [TD-82](tech-debt.md#register) |
| A10 | `project` filter, `lastDeployment` and a checks count on `GET /api/environments` | Environments list | [TD-82](tech-debt.md#register) |
| A11 | `GET /api/projects/{p}/deployments/current`: per pipeline and environment, the live run ([rule](#whats-deployed-where)), the build of each target for VM environments, runs deploying, pending approval or waiting for the lock, and the last failed attempt | What's deployed where | Shipped in M14 with the live run and the mixed line ([shape](api/rest.md#get-apiprojectspdeploymentscurrent)). The other lines: [TD-83](tech-debt.md#register) |
| A12 | Idle, busy, offline and disabled counts on `GET /api/pools` | Agents panel; Pools | Shipped in M5 |
| A13 | `pool` and `status` filters on `GET /api/agents` | Agents | Shipped in M5 |
| | A single-pipeline `GET /api/projects/{p}/pipelines/{id}` | Pipeline page | [TD-84](tech-debt.md#register): the page reads the list |
| | `GET /api/tasks` | Tasks | Shipped in M14 as `{name, versions, builtIn, inputs}` items, with no `id` ([shape](api/rest.md#apitasks)) |
| | `GET /api/dispatches/{id}/logs?stream=1` | Log viewer | Shipped in M14; the event format is settled ([shape](api/rest.md#get-apidispatchesidlogsstream1-sse)) |

The connection, variable group and secure file shapes were settled in M6 and M11.

## 17. Not in v1

- **Rerun** failed jobs or a single stage of an existing run, or starting a skipped stage by hand. Queue a new run, or redeploy.
- Test results and coverage tabs. How `CoveragePublish@1` results are stored is TBD ([tasks/CoveragePublish.md](tasks/CoveragePublish.md)).
- Links to work items.
- Pipeline folders. Projects group pipelines.
- Choosing or rearranging Dashboard panels.
- Email and webhook notifications. The inbox is the only notification ([tech-debt.md](tech-debt.md), TD-11).

## 18. Open items

All five were settled in M14 ([ADR 0021](adr/0021-web-ui-spa-embed-and-live-logs.md)).

- **18.1 Environment order.** Settled: no order field. Grid columns follow environment id, which is creation order, and `deployments/current` returns the environments in that order.
- **18.2 Polling or a run-page stream.** Settled: polling stays (15 s lists, 5 s run page), and the run page has no SSE stream. Only the log viewer streams. Polling waits for the previous answer and stops while the tab is hidden.
- **18.3 `SucceededWithIssues` on the Dashboard.** Settled: it passes. It does not count as failing, and a deployment that ended with it counts as deployed.
- **18.4 Skipped by a condition or by an expired approval.** Settled: no new skip-reason field. The stage graph shows "Skipped", and adds a reason only when the timeline carries one, as an issue on the stage's job instances (an expired approval or a stopping check writes one; a false condition does not).
- **18.5 `gitStatus` after a final run.** Settled: not refreshed. The run page stops polling at final, and a reload shows the latest delivery state ([TD-85](tech-debt.md#register)).

## 19. Visual design

This section is the design plan for the SPA, written before any markup and reviewed against its brief. `web/src/style.css` implements its tokens. The platform has no brand kit of its own and is not affiliated with any company ([TRADEMARKS.md](TRADEMARKS.md)), so this plan is the brand kit: no company colours, logos or fonts are used. It is numbered last so that every earlier section keeps its number.

### Brief

- **Audience:** CI/CD engineers who queue runs and read failures, and release approvers who decide what reaches production, often from a phone and away from a desk.
- **Primary job:** see what is failing, what waits for approval, and what is deployed where, then act on it in one or two clicks.
- **Setting:** a tool opened many times a day, on office monitors and on phones in daylight, on networks that may have no internet access. Nothing loads from another origin.

### Idea: the signal box

A railway signal box shows a whole line on one panel: track drawn as lines, each section lit by a lamp, a red lamp where something stopped, an amber lamp where a train is held at a signal. A pipeline is the same picture. Stages are sections of track, an approval gate is a signal held at caution, a failure is a red lamp, and an environment is a station that a build has reached. The UI borrows that vernacular, not its nostalgia: plain light panels, a drawn line through the stages of a run, and status lamps whose shape and label carry the meaning before their colour does.

### Colour

Six named colours. Every other tone is a tint of one of them.

| Name | Hex | Role |
|---|---|---|
| Ballast | `#EEF0EC` | Page ground behind panels and the navigation. A cool grey with a trace of green, not a cream. |
| Paper | `#FFFFFF` | Panels, tables, dialogs, inputs. |
| Graphite | `#1F2630` | Text, the drawn track, the primary button, the focus ring, the running and canceled lamps. |
| Signal red | `#B42318` | Failed, rejected, offline, error messages. Never decoration. |
| Signal amber | `#8A5200` | Pending approval, waiting for lock or start, expiring within an hour, succeeded with issues. |
| Signal green | `#17703F` | Succeeded, idle agents, approved. |

Derived tones:

| Token | Hex | Use |
|---|---|---|
| Muted text | `#555E69` | Secondary text, table headers, meta lines. |
| Rule | `#D9DDD6` | 1px panel edges and row rules (decorative, not a control boundary). |
| Control edge | `#8C949C` | Input, select and secondary-button borders. |
| Red tint, amber tint, green tint | `#FBE9E7`, `#FBF0DC`, `#E3F2E8` | Pale backgrounds of status pills and of the one warning line per panel. |

Contrast (WCAG 2.2; text needs 4.5:1, icons, control edges and focus rings 3:1):

| Foreground | On Paper | On Ballast | On its own tint |
|---|---|---|---|
| Graphite | 15.2:1 | 13.3:1 | 13.0:1 or more |
| Muted text | 6.6:1 | 5.7:1 | 5.6:1 or more |
| Signal red | 6.6:1 | 5.7:1 | 5.6:1 |
| Signal amber | 6.4:1 | 5.6:1 | 5.7:1 |
| Signal green | 6.1:1 | 5.3:1 | 5.3:1 |
| Control edge | 3.1:1 | (inputs sit on Paper) | |
| White text on a Graphite or Signal red button | 15.2:1 and 6.6:1 | | |

Colour is never the only signal (R4). Each status has a lamp shape and its section 2 label:

| Status | Lamp (16px icon) | Colour |
|---|---|---|
| Succeeded | Filled disc with a check | Signal green |
| Succeeded with issues | Ring with a check | Signal amber |
| Failed | Filled disc with a cross | Signal red |
| Canceled | Ring with a slash | Graphite |
| Running | Ring with its right half filled | Graphite |
| Queued | Dashed ring | Muted text |
| Pending approval | Filled disc with two bars (held) | Signal amber |
| Waiting for lock, Waiting for manual start, Waiting for authorization | Ring with two bars | Signal amber |
| Skipped | Ring with a dash | Muted text |
| Agent idle, busy, offline, disabled | Filled disc, half disc, ring with a cross, ring with a dash | Signal green, Graphite, Signal red, Muted text |

### Type

The page loads no font file. Most common UI faces ship under the SIL Open Font License, which is outside the allowed licences, so every face is a system stack.

| Role | Stack | Why |
|---|---|---|
| Text, headings, numbers | `Seravek, "Gill Sans Nova", Ubuntu, Calibri, "DejaVu Sans", source-sans-pro, sans-serif` | A humanist sans in the line of the lettering railways used on their signs. It reads at small sizes on phones and is not the neo-grotesk every dashboard defaults to. Figures use `font-variant-numeric: tabular-nums` in tables, durations and counts. |
| Log text, commit SHAs, file paths in diagnostics | `ui-monospace, "Cascadia Mono", "Segoe UI Mono", "Liberation Mono", Menlo, Consolas, monospace` | Log output is fixed-width text, and a SHA is code. The monospace face has no other job: labels, build numbers and table headers stay in the text face. |

Scale, on a 4px grid, with weights 400 and 600 only:

| Step | Size / line height | Use |
|---|---|---|
| Small | 12 / 16 | Meta lines, hints, pill text (the floor; nothing smaller) |
| Body | 14 / 20 | Table cells, navigation, form fields, log text |
| Section | 16 / 24, 600 | Panel and dialog titles, the wordmark |
| Title | 24 / 32, 600 | The one h1 per screen; 20 / 28 below 640px |

Copy is sentence case everywhere, including the navigation, table headers, buttons and status labels. The capitals in the ASCII sketches of sections 3 to 15 show layout only.

### Layout

One left edge per screen: the h1, panel titles, table text and the drawn track all start on the same line, 24px inside the canvas (16px below 640px). Text and numbers are left-aligned except numeric columns (durations, counts, sizes), which are right-aligned in tabular figures. Nothing is centred except the text of an empty state inside its panel.

**Shell.** A labelled navigation column, 224px, on the Ballast ground with no rule against the canvas; the active screen is a Paper pill with Graphite text. The top bar, 48px, also on Ballast, holds the wordmark (the working name `pipelines`, defined once in `web/src/app.jsx` for open item O1), the project picker and the user menu. Screens sit on Paper sheets with a 1px Rule edge and a 6px radius, no shadow. Below 900px the navigation folds behind a Menu button in the top bar into a full-height sheet; nothing else moves.

```text
desktop (1280)                                              phone (360)
+--------------------------------------------------------+  +------------------------------+
| pipelines   [platform v]                 Lee Tan v     |  | [Menu] pipelines [platform v]|
+-------------+------------------------------------------+  +------------------------------+
| Dashboard   | Dashboard                                |  | Dashboard                    |
| Pipelines   | +--------------------------------------+ |  | +--------------------------+ |
| Approvals 2 | |  panels on one Paper sheet           | |  | | panels stacked, one      | |
| Environments| |                                      | |  | | column, same order       | |
| Pools and   | +--------------------------------------+ |  | +--------------------------+ |
|  agents     |                                          |  |                              |
| Admin       |                                          |  |  Menu opens a full-height    |
|  Reg. tokens|                                          |  |  sheet: navigation, project, |
|  ...        |                                          |  |  My account, Sign out        |
+-------------+------------------------------------------+  +------------------------------+
```

**Dashboard.** The panels are regions of one Paper sheet divided by 1px Rules, not five separate cards: one faceplate, read top to bottom in the order of the primary job. Failing pipelines and Pending approvals share the first row because they are the two things that need a person; What's deployed where spans the second row; Agents and Recent runs share the third. Each region keeps its own heading, count, loading, error and empty state.

```text
desktop
+----------------------------------------------------------------------------------+
| Failing pipelines  2                     | Pending approvals  1                  |
| (x) orders-api  20261021.4               | (=) dotnet-iis-app 20261020.3         |
|     Deploy_dev > SetUp > Run script:     |     production, 0 of 1 approvals      |
|     exit code 1                          |     expires in 6 h 58 min             |
|     2 failed runs in a row, since 10:12  |     [Approve & Release] [Reject]      |
+------------------------------------------+---------------------------------------+
| What's deployed where                                                            |
| Pipeline          staging                      production                        |
| dotnet-iis-app    20261020.3  2 h ago          20261018.1  3 days ago            |
|                                                Mixed: 1 of 3 targets on .4       |
| orders-api        20261019.2  2 days ago       -                                 |
+------------------------------------------+---------------------------------------+
| Agents                                   | Recent runs                           |
| windows-iis-prod  10 idle, 1 busy, 1 off | (v) 20261021.2 library-ci  main  2 min|
| Offline target web-04 (production)       | (x) 20261021.4 orders-api  main  4 min|
+----------------------------------------------------------------------------------+

phone (360): same regions in one column, same order. The grid's environment
columns scroll sideways inside their region; the pipeline column stays put.
+------------------------------+
| Failing pipelines  2         |
| (x) orders-api 20261021.4    |
|     Deploy_dev > SetUp:      |
|     exit code 1              |
+------------------------------+
| Pending approvals  1         |
| (=) dotnet-iis-app .3        |
|     production, 0 of 1       |
| [Approve & Release] [Reject] |
+------------------------------+
| What's deployed where   >>>  |
```

**Run page.** The header (status lamp, build number as the h1, pipeline, branch, SHA, actions on the right), the summary, then the track: the one memorable element. Stages are stations on a drawn Graphite line, laid out in `dependsOn` columns. The line is solid into stages that ran, dashed into stages not reached, and stops at a red lamp where a stage failed. A stage held for approval shows the amber held lamp and, for an eligible user, Approve & Release in its box. Below the track: the jobs tree on the left and the log viewer on the right; on a phone they stack and the track runs top to bottom.

```text
desktop
+----------------------------------------------------------------------------------+
| (=) 20261020.3                          [Cancel] [Redeploy] [Run new]            |
| dotnet-iis-app, Manual by lee.tan, refs/heads/main 3f2a9c1, started 10:02, 6 min |
+----------------------------------------------------------------------------------+
| Build ------------ Deploy_staging ------------ Deploy_production                 |
| (v) Succeeded      (v) Succeeded               (=) Pending approval: production, |
|     2 min 4 s          1 min 10 s                  0 of 1 [Approve & Release]    |
+-------------------------------+--------------------------------------------------+
| Jobs                          | Log: Build > Compile > Run script     [Follow on]|
| Build                         |  1  Starting: Run script                         |
|  Compile (v)                  |  2  restore             (section line, bold)     |
|   Checkout (v)                |  3  error CS1002: ; expected   (error line, red) |
|   Run script (x)  <selected>  |                                                  |
+-------------------------------+--------------------------------------------------+

phone (360): header, actions wrap under it; the track runs top to bottom;
the jobs tree, then the log below it.
+------------------------------+
| (=) 20261020.3               |
| dotnet-iis-app, main 3f2a9c1 |
| [Cancel] [Redeploy] [Run new]|
| (v) Build                    |
|  |                           |
| (v) Deploy_staging           |
|  :                           |
| (=) Deploy_production        |
|     Pending approval: prod.. |
|     [Approve & Release]      |
+------------------------------+
```

**Approvals inbox.** One list on a Paper sheet, not a grid of cards: each approval is a row block with the pipeline and build on line one, environment, requester and waited time on line two, expiry on line three (amber below one hour), and the two decision buttons at the right on desktop or under the text on a phone, each at least 44px tall there.

```text
desktop
+----------------------------------------------------------------------------------+
| Approvals            [Pending] [Decided]                  Project [all v]        |
| (=) dotnet-iis-app  20261020.3   production                [Approve & Release]   |
|     Requested by dev.a 17 h ago, 0 of 1 approvals          [Reject]              |
|     Expires in 58 min                                                            |
| (=) orders-api  20261021.1   staging                                             |
|     Requested by you 2 h ago. You requested this run.                            |
+----------------------------------------------------------------------------------+

phone (360)
+------------------------------+
| Approvals                    |
| [Pending] [Decided]          |
| (=) dotnet-iis-app .3        |
|     production, by dev.a     |
|     Expires in 58 min        |
| [Approve & Release] [Reject] |
+------------------------------+
```

### Principles

1. **The lamp is the status.** One status mark per row: a lamp with its label. Red appears only where something failed or is offline, once per object.
2. **Show the line, not a score.** The run page draws where a release is on its track; the Dashboard answers its questions with the items themselves, never with totals or charts.
3. **Quiet chrome, loud facts.** Navigation, borders and headings stay Ballast, Rule and Muted text. Ink and colour go to build numbers, errors and the decisions waiting.
4. **One primary action per view**, a Graphite fill (Approve & Release, Queue run, Save). Secondary actions are outlined; Reject and Remove are outlined in Signal red. Button text names the action and carries no arrow.
5. **Motion answers a person.** A dialog fades in over 120 ms when opened; nothing moves on its own. Under `prefers-reduced-motion: reduce` every transition and smooth scroll is off.
6. **Every state has words.** Loading keeps the layout with the headings shown; an error says what failed and how to fix it, with Retry; an empty panel says what belongs there and offers the action that adds it when the user may take it.
7. **Works in one hand.** Every screen works from 360px. Targets are at least 44px tall below 640px, wide tables scroll inside their own panel, and the page never scrolls sideways.
8. **Keyboard first-class.** Every control is a native button, link or input, and shows a 2px Graphite focus ring with a 2px offset (3:1 or more on every ground). Dialogs trap focus, close on Escape, return focus to the control that opened them, and disable their submit button while the call runs, so a decision cannot be sent twice.

### Review against the brief

The first draft of this plan was checked against the defaults that generated interfaces fall into, by asking what the same prompt for any dashboard would produce. Each default, whether the plan used it, and what changed:

| Default | Used? | Decision |
|---|---|---|
| Cream ground with a terracotta accent | No | The first draft had a warm off-white ground. It moved to Ballast, a cool grey from the track bed, and the only accents are the three signal colours, each tied to a status. |
| Near-black ground with one acid accent | No | A light ground suits approvers reading in daylight on phones. No dark theme ships in v1 (theming is out of scope). |
| Broadsheet layout: hairlines, zero radius, dense columns | Partly, revised | The Dashboard keeps 1px Rules because it is one faceplate of regions, but the sheet keeps a 6px radius, rows keep 12px of padding, and no region is set as dense columns of text. |
| SaaS card kit: identical rounded cards, one radius, soft grey shadow, gradient washes | No, revised | The first draft had five equal Dashboard cards. They became regions of one sheet divided by Rules, of different spans by content. Shadows only on dialogs and menus, which float; no gradients anywhere. |
| All-caps eyebrow label over every heading | No | Headings stand alone in sentence case. The capitals in the sketches of sections 3 to 15 (FAILED, PENDING APPROVAL, MIXED) render as sentence-case labels with a lamp. |
| Meta strings joined with middle dots | No, revised | The first draft joined run meta with dots. Meta lines are short phrases with commas ("Manual by lee.tan, refs/heads/main 3f2a9c1"). The one exception is the `ran · waited` duration format that section 2 pins; it ships only once `waitedSeconds` exists (TD-78), so v1 shows one elapsed duration. |
| `WORD — fragment` labels | No | Labels are plain phrases. |
| Tinted near-black standing in for black | Kept, with a reason | Graphite `#1F2630` is the ink. On a light ground the ink has to be dark; it is chosen to sit beside the signal colours and is used as a colour (the drawn track, the primary fill, the focus ring), not as a stand-in for a black ground. |
| Monospace for small data labels | No | Monospace only for log text, SHAs and diagnostic paths. Build numbers, counts and durations use the text face with tabular figures. |
| Arrows appended to links and buttons | No | Buttons and links name their action. The only chevrons are the disclosure in the jobs tree and the project picker's select. |
| Neo-grotesk UI face (the kit default) | No, revised | The first draft used `system-ui`. It changed to a humanist stack in the line of railway signage, which also stays legible at 12px. |

Cut in the review: a coloured left bar on failing rows (a generated-dashboard tell; the red lamp already marks the row), a summary strip of counts above the Dashboard (the panels' own counts answer it), and an animated pulse on running lamps (motion that no person asked for).
