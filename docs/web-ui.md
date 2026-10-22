# Web UI

> Status: design specification (Phase A). Not implemented yet.

The web UI is the React SPA that `ci-server` serves (milestone M14). This document lists every screen: what it is for, what it shows, which actions it offers, the permission each action needs, and the REST call behind it. It starts with the **Dashboard**, the home screen that shows in one view what is failing, what waits for approval, what is deployed where, and whether the agents can take work.

Related: [api/rest.md](api/rest.md), [rbac.md](rbac.md), [environments-and-approvals.md](environments-and-approvals.md), [deployment-strategies.md](deployment-strategies.md), [artifacts-and-redeploy.md](artifacts-and-redeploy.md), [agents.md](agents.md), [git-hosts.md](git-hosts.md), [roadmap.md](roadmap.md#m14-web-ui-react-spa).

Calls marked **TBD** do not exist in [api/rest.md](api/rest.md) yet. [Section 16](#16-api-additions-this-ui-needs) lists them all.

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

- The project picker lists `GET /api/projects`: every project for a user with a global role, otherwise the projects where the user holds a role. Switching project keeps the current screen. The browser remembers the last project; after login the user lands on that project's Dashboard.
- **Approvals** carries a badge: the number of pending approvals the user can decide (`canApprove`, see [section 7](#7-approvals-inbox)).
- A run has a global route, `/runs/{id}`, so links in approval cards, notifications and the audit log work without a project.
- Every screen is readable by every role, because every role holds `*.read` ([rbac.md](rbac.md#permission-matrix)). Global screens (pools, agents, tokens, tasks, users, audit log) need a global role ([rbac.md](rbac.md#project-scoped-vs-global-roles)). New users get no role by default, so an admin assigns one; a user with only project roles sees `403` on the global screens and on the Dashboard's Agents panel. The Admin group is shown to everyone; its write actions are hidden from users without the permission.

## 2. Rules for every screen

### Status labels

Every status shows an icon **and** a text label. Colour is never the only signal.

| API value | Label |
|---|---|
| run or stage `queued` | Queued |
| run or stage `running` | Running |
| stage `waiting`, reason `approval` | Pending approval |
| stage waiting for the environment lock | Waiting for lock |
| result `Succeeded` | Succeeded |
| result `SucceededWithIssues` | Succeeded with issues |
| result `Failed` | Failed |
| result `Canceled` | Canceled |
| stage `skipped` | Skipped |

The final status enums are open in [api/rest.md](api/rest.md#open-items). This table follows them.

### Durations: ran and waited

A run that holds at an approval gate for two days did not build for two days. Every run duration is shown as two numbers:

- **Waited**: wall-clock time during which at least one stage was `waiting` for approval or waiting for the environment lock, and no job of the run was queued or running. Parallel waiting stages are not added together.
- **Ran**: total time minus waited time.

Example: `4m 11s ran · 17h 2m waited`. The server returns `waitedSeconds` on run objects (**TBD**).

### Times

The API sends UTC ([api/rest.md](api/rest.md#conventions)). The UI shows times in the browser's time zone, relative when under 7 days ("12 min ago"), with the absolute time and zone on hover.

### Permissions in the UI

1. After login the SPA reads `GET /api/me` (roles) and `GET /api/roles` (permissions per role).
2. On project screens it uses the user's effective role in that project: a project role overrides the global role ([rbac.md](rbac.md#project-scoped-vs-global-roles)). On `/runs/{id}` and on approval cards it uses the effective role in the item's own `project` (**TBD**, A4 and A8).
3. It hides a button the user cannot use.
4. Hiding is a convenience only. The server checks every call, and the UI shows a `403` the same way as any other error.

Approval buttons need more than the permission (approver lists, self-approval). The server sends `canApprove` per approval (**TBD**, A8) so the UI does not repeat those rules. It is `true` only when the approval is pending and rules 1 to 4 of [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve) all hold, including that this user has not decided yet. When it is `false`, `cannotApproveReason` says why: `no_permission`, `not_approver`, `requester`, `already_decided` or `not_pending`.

### Refresh

| Screen | How it refreshes |
|---|---|
| Dashboard, lists | Poll every 15 s. |
| Run page | Poll `GET /api/runs/{id}/timeline` every 5 s until the run is final. |
| Log viewer | SSE stream, `GET /api/dispatches/{id}/logs?stream=1`, resumed with `Last-Event-ID`. |

All polling stops while the browser tab is hidden and refreshes once when it becomes visible again.

Only the log stream needs the 3 s live-log target ([architecture.md](architecture.md#3-non-functional-requirements-and-assumptions)), so it is the only SSE connection.

### Errors

| Response | What the UI does |
|---|---|
| `401` | Go to Login, then back to the same page after sign-in. |
| `400`, `403`, `409` | Show the server's `message` next to the action that failed. |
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
- **Each row:** pipeline, build number, the failed stage and job, the first error issue from the timeline, how many runs in a row have failed and since when, and who requested the run. The row links to the run.
- **Order:** newest failure first.
- **Empty state:** "Every pipeline passed its last run on its default branch." It shows only when the call returns no items and `nextCursor` is `null`.
- **Data:** `GET /api/projects/{p}/pipelines?failing=true`, which returns only failing pipelines, newest failure first, each with `lastRun`, `firstError`, `failureStreak` and `failingSince` (**TBD**, A2). The server applies the rule above, so the panel does not page through every pipeline. `firstError` is `{stage, job, step, message}`. `job` and `step` are empty when a job failed before any step ran, for example `target offline: web-04`.

### Pending approvals

- **Each row:** pipeline, build number, environment, stage, waited time (now minus `requestedAt`), time to `expiresAt`, "n of m approvals", and a **Redeploy** badge when `isRedeploy`.
- Rows the user can decide (`canApprove`) show **Approve & Release** and **Reject**. Both open the same comment dialog as the inbox ([section 7](#7-approvals-inbox)). Other rows are read-only.
- **Warning style** when less than 1 hour is left before expiry. An expired approval skips the stage ([environments-and-approvals.md](environments-and-approvals.md#6-reject-and-timeout)).
- **Order:** longest waiting first.
- **Data:** `GET /api/approvals?status=pending&project={p}`. The `project` filter and `canApprove` are **TBD**.

### What's deployed where

A grid: one row per pipeline that has a deployment job, one column per environment in the project.

- **Columns** are ordered by environment id, which is creation order. Create environments in promotion order (`dev`, `staging`, `production`).
- **Live build in a cell.** It depends on whether the environment has VM resources:
  - **With VM resources:** each target runs the build of its latest `Succeeded` lifecycle dispatch. The cell shows the build that most targets run (the newer build on a tie).
  - **Without resources:** the latest run in which at least one deployment job targeting the environment ran, and every such job that ran ended `Succeeded` or `SucceededWithIssues`. A later stage of the same run that never ran (an approval expired, say) does not undo an earlier stage's deployment.

  The cell shows the build number, short commit SHA, branch (only when it is not the default branch), age, and requester. It shows "Redeploy of `<build number>`" when the run was a redeploy.
- **Status lines under the live build.** Every line that applies is shown:

  | Line | Shown when |
  |---|---|
  | MIXED: n of m targets on `<build>` | Targets run different builds, for any reason: a `rolling` deployment halted after a failed batch, a run was canceled mid-deployment, or a target was added later. It stays until one run deploys every target ([deployment-strategies.md](deployment-strategies.md)). |
  | DEPLOYING `<build>` | A deployment job targeting the environment is running. |
  | PENDING APPROVAL `<build>` | A stage that deploys here is `waiting` for approval. |
  | WAITING FOR LOCK `<build>` | A stage that deploys here was approved and waits for the environment lock. |
  | LAST ATTEMPT FAILED `<build>` | A deployment job targeting the environment ran and failed after the live build was deployed. A stage stopped by a rejected approval or a failed check does not set it. |

- **Empty cell:** `-` (never deployed).
- **Click** a cell to open the run at that environment's stage.
- **Data:** `GET /api/projects/{p}/deployments/current` (**TBD**, A11). It is a separate endpoint because the client cannot rebuild the grid from paginated history: a pipeline last deployed months ago would need every page.

### Agents

- **One row per pool:** idle, busy, offline and disabled counts. A row links to Pools and agents filtered to that pool.
- **Offline deployment targets.** Every agent that is enabled, offline, and a resource in one of this project's environments is listed by name with those environments. A deployment to that environment fails with `target offline: <name>` before batch 1 ([deployment-strategies.md](deployment-strategies.md#2-target-selection)), so the problem must show before a release is attempted.
- **Data:** counts per pool on `GET /api/pools` (**TBD**, A12). Offline targets come from `GET /api/environments/{id}/resources` for each of the project's environments, filtered to `enabled` and `agentStatus: offline`. The agent list is not used for this, because environment names repeat across projects.

### Recent runs

- The last 10 runs in the project, newest first.
- **Each row:** status, build number, pipeline, branch, reason (`IndividualCI`, `Manual`, `Redeploy`, …), the stage strip (one status icon per stage, name and result on hover), requester, start time, ran · waited.
- **Data:** `GET /api/runs?project={p}&limit=10` (**TBD**).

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

- **Table:** status of the last run, name, repository, last run (build number, first line of the commit message, branch, reason), when, ran · waited.
- **Sort** by last run (default) or by name. A filter box matches name or repository.
- **Data:** `GET /api/projects/{p}/pipelines` with `lastRun` (**TBD**). The commit message comes from `sourceMessage` on run objects (**TBD**).

| Action | Permission | Calls |
|---|---|---|
| **New pipeline**: name, connection, repository, default branch, YAML path (default `pipeline.yml`) | `pipelines.manage` | `POST /api/projects/{p}/pipelines`. A `422` shows the compile diagnostics. |
| Open a pipeline | `*.read` | Pipeline page |

### Runs tab

- **Table:** every run in the project, newest first. Status, commit message, build number, pipeline, branch, short SHA, stage strip, start time, ran · waited.
- **Filters:** pipeline, branch, result, reason, requester.
- **Data:** `GET /api/runs?project={p}&…` (**TBD**).

### Pipeline page

Route `/p/{project}/pipelines/{id}`.

- **Header:** name, connection, repository, default branch, YAML path, and the status check name `ci/<statusName>` when the connection reports status ([git-hosts.md](git-hosts.md#51-what-is-reported)).
- **Run history:** the Runs table filtered to this pipeline.

| Action | Permission | Calls |
|---|---|---|
| **Run pipeline** | `runs.queue` | Opens the queue dialog below |
| **Edit**: connection, repository, default branch, YAML path, status name, pipeline-settings variables | `pipelines.manage` | `PATCH /api/projects/{p}/pipelines/{id}` (**TBD**) |

The status name field carries a hint: "Changing this renames the required check on the git host. Update branch protection at the same time, or pull requests wait for the old name."

### Queue dialog

1. **Branch.** Defaults to the pipeline's default branch.
2. **Runtime parameters.** The form loads the root parameters compiled at that branch from `GET /api/projects/{p}/pipelines/{id}/parameters?branch=` (**TBD**). One field per parameter, labelled with `displayName`:

   | Parameter | Field |
   |---|---|
   | Has `values` | Select list |
   | `string` | Text field |
   | `number` | Number field |
   | `boolean` | Checkbox |
   | `stringList` | List of text values |
   | `object` and the step, job, deployment and stage types | YAML text area. Only the server validates it. |

   A parameter with no `default` is required ([yaml-reference.md](yaml-reference.md)).

3. **Variables.** Name and value rows. The dialog says: "A variable with the same name in the YAML wins over this value." ([variables.md](variables.md#queue-time-and-pipeline-settings-variables))
4. **Queue** calls `POST /api/projects/{p}/pipelines/{id}/runs`.
   - `201`: go to the run page.
   - `422`: list the diagnostics in the dialog and keep the user's input.

## 6. Run

Route `/runs/{id}`. Permission: `*.read`. Data: `GET /api/runs/{id}` (run, pinned resources, plan) and `GET /api/runs/{id}/timeline`.

### Header

Status, build number, commit message, pipeline (link), reason, requester, branch, short SHA, start time, ran · waited. A redeploy shows "Redeploy of `<build number>`" with a link to the source run.

| Action | Shown when | Permission | Calls |
|---|---|---|---|
| **Cancel** | The run is not final | `runs.cancel` | `POST /api/runs/{id}/cancel` |
| **Redeploy** | Result is `Succeeded` and the run has artifacts ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#part-2-redeploy)) | `runs.redeploy` | `POST /api/runs/{id}/redeploy`, then go to the new run. A `409` shows the server's reason. |
| **Run new** | Always | `runs.queue` | The queue dialog, filled with this run's branch and parameters |

### Summary

- **Resources:** `self` SHA, and each template repository's ref and SHA.
- **Parameters** the run was queued with.
- **Artifacts:** name, size, SHA-256. **Download** calls `GET /api/runs/{id}/artifacts/{name}/download`, which redirects to a presigned URL (**TBD**).
- **Errors:** every error issue in the timeline as `stage > job > step: message`. Each links to its log line.
- **Git status:** shown when the run reports status, from `gitStatus` on [`GET /api/runs/{id}`](api/rest.md#get-apirunsid). One line: the check name `ci/<statusName>`, the state last posted, and the delivery state: delivered, pending, or failed with the host's error. See [git-hosts.md](git-hosts.md#5-status-reporting).

### Stage graph

Drawn from the plan's stages and their dependencies. Each stage box shows its name, status label, duration, and its jobs with their status.

| Stage state | Extra line in the box |
|---|---|
| `waiting`, reason `approval` | One line per pending approval of the stage: "Pending approval: `<environment>`, n of m". Links to the approval. **Approve & Release** shows when `canApprove`. Data: `GET /api/approvals?runId={id}&status=pending` (**TBD**, A8). |
| Waiting for the lock | "Waiting for lock on `<environment>`" |
| `skipped` | The reason when known, for example "approval expired" |

### Jobs and dispatch grid

- **Jobs view:** a tree of stage, job, dispatch and step records, each with status and duration. Selecting a step opens its log.
- **Dispatch grid** for a deployment job with VM resources:
  - One row per batch. One cell per target: resource name, agent, hook, status.
  - Batches skipped by the halt rule still show, as `skipped` ([deployment-strategies.md](deployment-strategies.md)).
  - `on.failure` and `on.success` dispatches show under their target.

### Log viewer

- **Finished dispatch:** `GET /api/dispatches/{id}/logs`, paged.
- **Running dispatch:** the SSE stream, with **Follow** on by default. Scrolling up turns Follow off.
- **Formatting:** `##[section]`, `##[error]` and `##[warning]` lines are styled ([logging-commands.md](logging-commands.md)).
- Lines arrive already masked. The UI never unmasks them.

## 7. Approvals inbox

Route `/approvals`. Permission to view: `releases.read`. Permission to decide: `releases.approve` plus the approval rules.

The card content and the **Approve & Release** and **Reject** flow are specified in [environments-and-approvals.md](environments-and-approvals.md#7-the-approve--release-ui-flow). This screen adds:

- **Tabs:** Pending, and Decided (approved, rejected, expired). Data: `GET /api/approvals?status=…`.
- **Scope:** all projects the user can read, with a project filter.
- **Buttons:** Approve & Release and Reject show only on cards with `canApprove: true` (**TBD**). Other cards turn `cannotApproveReason` into a sentence, for example `requester` becomes "You requested this run".
- **Order:** oldest request first.

## 8. Environments

### List

Route `/p/{project}/environments`.

- **Table:** name, last deployment (build number, pipeline, result, when), number of resources, number of checks. Agent status per resource is on the Resources tab.
- **Data:** `GET /api/environments?project={p}`. The `project` filter and `lastDeployment` field are **TBD**.

| Action | Permission | Calls |
|---|---|---|
| **New environment** | `environments.manage` | `POST /api/environments`. A `409` means the name exists. |

### Environment page

Route `/p/{project}/environments/{id}`. Three tabs.

**Deployments.** Every deployment job that targeted this environment, newest first: run (build number and commit message), pipeline, stage and job, result, requester, when, ran · waited. Data: `GET /api/environments/{id}/deployments` (**TBD**).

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

- **Save** posts the whole ordered list: `POST /api/environments/{id}/checks`. A `422` shows the message next to the failing check.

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
- **Create and edit** (`connections.manage`): `POST /api/connections`. The form has kind, URL, the auth fields for that kind, and the webhook secret. The full field shapes are open in [api/rest.md](api/rest.md#open-items).
- **Write-only secrets.** `auth` and `webhookSecret` are never returned. The edit form shows "Set" with a **Replace** button and never a value.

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
- **Detail** shows the task's inputs and links to its page under [tasks/](tasks/README.md).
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

New endpoints and fields. Each is **TBD** until it is added to [api/rest.md](api/rest.md).

| # | Endpoint or field | Used by |
|---|---|---|
| A1 | `GET /api/projects` (added in M4) | Project picker |
| A2 | On `GET /api/projects/{p}/pipelines`, per pipeline: `lastRun` (run summary), `firstError` (`{stage, job, step, message}`), `failureStreak`, `failingSince`; and a `failing=true` filter that applies the [failing rule](#failing-pipelines) | Pipelines tab; Failing pipelines |
| A3 | `GET /api/runs?project=&pipelineId=&branch=&result=&reason=&requestedBy=&limit=&cursor=`, each item with a stage summary (name, status, result) | Runs tab; pipeline page; Recent runs |
| A4 | `project`, `sourceMessage` (first line of the head commit message) and `waitedSeconds` ([definition](#durations-ran-and-waited)) on run objects | Every run list; run header; permissions on `/runs/{id}` |
| A5 | `GET /api/projects/{p}/pipelines/{id}/parameters?branch=`: the root parameters compiled at that branch | Queue dialog |
| A6 | `PATCH /api/projects/{p}/pipelines/{id}`, including `statusName` | Pipeline edit |
| A7 | `GET /api/runs/{id}/artifacts/{name}/download`, a redirect to a presigned GET URL | Run summary |
| A8 | On `GET /api/approvals`: `project` and `runId` filters; per item `project`, `canApprove` and `cannotApproveReason` ([rules](#permissions-in-the-ui)) | Approvals inbox; Pending approvals; run page |
| A9 | `GET /api/environments/{id}/deployments` | Environment Deployments tab |
| A10 | `project` filter and `lastDeployment` on `GET /api/environments` | Environments list |
| A11 | `GET /api/projects/{p}/deployments/current`: per pipeline and environment, the live run ([rule](#whats-deployed-where)), the build of each target for VM environments, runs deploying, pending approval or waiting for the lock, and the last failed attempt | What's deployed where |
| A12 | Idle, busy, offline and disabled counts on `GET /api/pools` (added in M5) | Agents panel; Pools |
| A13 | `pool` and `status` filters on `GET /api/agents` (added in M5) | Agents |

Already open in [api/rest.md](api/rest.md#open-items) and needed here:

- Full shapes for connections, variable groups and secure files.

## 17. Not in v1

- **Rerun** failed jobs or a single stage of an existing run, or starting a skipped stage by hand. Queue a new run, or redeploy.
- Test results and coverage tabs. How `CoveragePublish@1` results are stored is TBD ([tasks/CoveragePublish.md](tasks/CoveragePublish.md)).
- Links to work items.
- Pipeline folders. Projects group pipelines.
- Choosing or rearranging Dashboard panels.
- Email and webhook notifications. The inbox is the only notification ([tech-debt.md](tech-debt.md), TD-11).

## 18. Open items

- **TBD:** an explicit environment order field. Until then, grid columns follow creation order.
- **TBD:** whether polling (15 s lists, 5 s run timeline) is enough at target scale, or the run page needs its own SSE stream.
- **TBD:** whether `SucceededWithIssues` should count as failing on the Dashboard. Default: no.
- **TBD:** how the stage graph labels a stage skipped by a condition versus by an expired approval. This depends on the timeline carrying a skip reason.
- **TBD:** whether the run page refreshes `gitStatus` after the run is final. A status post can still be pending then, and the timeline poll stops.
