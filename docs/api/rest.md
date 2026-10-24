# REST API

> Status: implemented in v1. Every route on this page is served, and a test checks this page
> against the server's route table. Task import is post-v1, with plugin tasks.

This is the JSON API that the web UI and automation scripts use. It lists every endpoint with its required permission and example requests and responses. The agent API is separate: see [agent-protocol.md](agent-protocol.md).

Related: [../rbac.md](../rbac.md), [../security.md](../security.md), [../environments-and-approvals.md](../environments-and-approvals.md), [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md).

Field names in the response examples follow the data model. The examples show the shapes v1 returns.

## Contents

- [Conventions](#conventions)
- [Errors](#errors)
- [Pagination](#pagination)
- [Auth](#auth)
- [API tokens](#api-tokens)
- [Projects](#projects)
- [Pipelines](#pipelines)
- [Runs](#runs)
- [Logs](#logs)
- [Approvals](#approvals)
- [Environments](#environments)
- [Agents and pools](#agents-and-pools)
- [Admin](#admin)
- [Audit log](#audit-log)
- [Guide](#guide)
- [Webhooks](#webhooks)
- [Open items](#open-items)

## Conventions

| Item | Rule |
|---|---|
| Base URL | `https://ci.example.internal/api` |
| Agent downloads | `GET /download/{name}` serves `ci-agent-linux-amd64` and `ci-agent-windows-amd64.exe` without sign-in; any other name is `404` ([../agents.md](../agents.md)) |
| Other paths | A `GET` outside `/api/` and `/download/` answers the web UI's page, never a JSON `404` ([../web-ui.md](../web-ui.md)) |
| Format | JSON, UTF-8. Send `Content-Type: application/json` with a body |
| Timestamps | RFC 3339, UTC: `2026-10-20T08:40:02Z` |
| Auth, browser | Session cookie from `POST /api/auth/login` (`HttpOnly`, `Secure`, `SameSite=Strict`) |
| Auth, scripts | `Authorization: Bearer <api token>` |
| CSRF | Login, and every mutation (`POST`, `PATCH`, `DELETE`) authenticated by the session cookie, sends `X-Requested-With: ci`. Calls with an API token do not need it |
| Permissions | Every route declares its permission, a catalogue id such as `runs.view` ([GET /api/permissions](#get-apipermissions)), checked by `rbac.Require`. See [../rbac.md](../rbac.md#enforcement) |
| Own scope | A role grants a permission at All or at Own. At Own, a list keeps only the caller's own items, an item outside the caller's view scope answers `404 not_found` as if it did not exist, and an action on a visible item the caller does not own answers `403 own_scope` ([../rbac.md](../rbac.md#scopes-all-and-own)) |
| Bodies | At most 1 MiB. Unknown fields are rejected with `400 bad_request` |
| Names | A project, pool, environment or folder segment is 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It keeps the case typed and is unique without regard to case: a second name that differs only by case is `409 conflict` with the words "names ignore case". Wherever a request names one (a path, a `project` query or body field, an agent registration, a token's pools and environments, a plan's `pool:` and `environment:`), any case reaches the same object, and answers show the stored spelling |

A typical script call:

```bash
curl -sS -X POST https://ci.example.internal/api/runs/1234/cancel \
  -H "Authorization: Bearer $CI_API_TOKEN" \
  -H "X-Requested-With: ci"
```

## Errors

Every error has the same body:

```json
{"error": {"code": "forbidden", "message": "missing permission approvals.decide"}}
```

| HTTP | `code` | When |
|---|---|---|
| 400 | `bad_request` | Malformed JSON, missing field, unknown field, invalid query parameter, a connection field that breaks its rule ([/api/connections](#apiconnections)), a pool or environment that does not exist ([Registration tokens](#registration-tokens)) |
| 401 | `unauthorized` | No session or token, expired session or token, wrong login, a webhook delivery that failed verification or reached a connection that takes no webhooks |
| 403 | `forbidden` | Permission missing, `X-Requested-With` missing, an API token on a session-only route, a wrong current password, or the user is not an approver for this check |
| 403 | `own_scope` | The caller holds the permission only at Own, and the item is visible to them but not theirs ([Conventions](#conventions)) |
| 403 | `escalation` | The change would give away permissions the caller does not hold at the same or a wider scope: a role's grants, a role assignment, a password reset, a disable or an enable. The message names the missing permissions ([/api/roles](#apiroles), [/api/users](#apiusers)) |
| 403 | `self_assignment` | A caller without a global Admin assignment changes their own role assignments |
| 403 | `approver_role` | A caller without a global Admin assignment creates a user with, or assigns, a role that an approval check's `approverRoles` names, or resets the password of or disables a user who holds one, without holding that role in the same project or globally ([/api/users](#apiusers)) |
| 403 | `password_change_required` | The user must replace their one-time password first. Only `GET /api/me`, `POST /api/me/password` and logout work until then |
| 404 | `not_found` | Unknown id, or an object the caller may not see |
| 409 | `conflict` | Self-approval, second decision by the same user, approval no longer pending, duplicate name, duplicate `statusName`, duplicate artifact, redeploy precondition not met, a run change its state does not allow ([Runs](#runs)), a revoked robot that is rotated |
| 409 | `folder_not_empty` | A folder delete while a pipeline or a child folder record is below the path |
| 409 | `locked` | A change to the built-in `admin` role, which holds every permission |
| 409 | `in_use` | A role that a user holds or an environment approval check names is deleted. The message names each use |
| 409 | `last_admin` | The change would leave no enabled user with a global Admin assignment |
| 409 | `busy` | An audit chain verify is already running in this server process ([POST /api/audit/verify](#post-apiauditverify)) |
| 413 | `too_large` | A webhook delivery over 25 MiB ([Webhooks](#webhooks)), a secure file over 1 MiB ([/api/secure-files](#apisecure-files)) |
| 422 | `unprocessable` | The request is valid JSON but cannot be processed: pipeline compile errors, a parameter value not allowed, a branch that cannot be queued, a pipeline's connection that is not a git kind, a repository that cannot be read, invalid check config, a secure file name that is not a valid file name or is all digits |
| 429 | `rate_limited` | Login or password-change rate limit ([../rbac.md](../rbac.md#login-rate-limit)) |
| 500 | `internal` | An unexpected failure. The body carries no detail; the server log has it |
| 502 | `bad_gateway` | The fetch from the git host failed while a run was being queued |
| 503 | `unavailable` | The webhook endpoint could not record a delivery. It answers `503` instead of `500`, because one host suspends a subscription after other error codes. Also a log stream over the replica's cap ([Logs](#logs)) |

A `422` from a compile carries a `diagnostics` array. Each entry has `severity` (`error` or
`warning`), `file`, `line`, `col` and `message`. Warnings never fail a compile; they are returned
with the errors when a compile fails. A `422` for any other reason has no `diagnostics`:

```json
{
  "error": {
    "code": "unprocessable",
    "message": "pipeline did not compile",
    "diagnostics": [
      {"severity": "error", "file": "pipeline.yml", "line": 14, "col": 5,
       "message": "'pool.vmImage' is not supported: there are no hosted agents; use 'pool.name'"},
      {"severity": "error", "file": "stages/caller.yml@templates", "line": 4, "col": 20,
       "message": "parameter 'maxParallel' must be one of '1', '2', '25%', '50%', not '30%'"},
      {"severity": "warning", "file": "pipeline.yml", "line": 9, "col": 5,
       "message": "'uses' is ignored"}
    ]
  }
}
```

## Pagination

List endpoints take `?limit=&cursor=` and return `items` plus `nextCursor`:

```http
GET /api/agents?limit=50&cursor=eyJpZCI6NTd9
```

```json
{"items": [ … ], "nextCursor": "eyJpZCI6MTA3fQ"}
```

`nextCursor` is `null` on the last page. Treat the cursor as opaque.

`limit` defaults to 50. A value above 200 is treated as 200; a value below 1, or a cursor the server did not issue, is `400 bad_request`.

## Auth

### POST /api/auth/login

Permission: none. Needs `X-Requested-With: ci`. Rate limited ([../rbac.md](../rbac.md#login-rate-limit)). The username matches in any letter case.

```http
POST /api/auth/login
Content-Type: application/json
X-Requested-With: ci

{"username": "rm.lee", "password": "…"}
```

```http
HTTP/1.1 200 OK
Set-Cookie: __Host-ci_session=…; Path=/; HttpOnly; Secure; SameSite=Strict

{"user": {"id": 3, "username": "rm.lee", "displayName": "R. Lee", "email": "rm.lee@example.internal",
          "disabled": false, "mustChangePassword": false,
          "roles": [{"role": "developer", "project": null}], "createdAt": "2026-10-20T08:40:02Z"}}
```

The cookie has no expiry date, so the browser drops it when it closes. When `mustChangePassword` is `true`, the client must call `POST /api/me/password` next.

Errors: `400 bad_request` (missing field), `401 unauthorized` (unknown user, wrong password or disabled user, all with the same body), `403 forbidden` (no `X-Requested-With`), `429 rate_limited`.

### POST /api/auth/logout

Permission: a signed-in session; an API token gets `403`. Deletes the session and clears the cookie. Response: `204 No Content`.

### GET /api/me

Permission: a signed-in caller, session or token. Works while a one-time password is pending.

```json
{
  "id": 3,
  "username": "rm.lee",
  "displayName": "R. Lee",
  "email": "rm.lee@example.internal",
  "disabled": false,
  "mustChangePassword": false,
  "roles": [
    {"role": "developer", "project": null},
    {"role": "release_manager", "project": "platform"}
  ],
  "createdAt": "2026-10-20T08:40:02Z",
  "effective": {
    "global": {"dashboard.view": "all", "pipelines.view": "all", "runs.view": "all", "guide.view": "all"},
    "projects": {
      "platform": {"dashboard.view": "all", "pipelines.view": "all", "runs.view": "all", "runs.redeploy": "all", "approvals.decide": "all", "guide.view": "all"}
    }
  }
}
```

`effective` is what the caller may do (since M14b). `global` maps each catalogue permission the caller holds globally to its scope, `all` or `own`; `projects` does the same for each project where the caller holds a role, judged as the server judges a route in that project: their role there replaces their global role for project-judged permissions, global-judged permissions come from the global role, and `guide.view` takes the widest scope of any role. A permission the caller does not hold is left out. The example is shortened. The web UI builds its menus and buttons from it.

`GET /api/users/{id}` and the items of `GET /api/users` have the same shape, without `effective`.

### POST /api/me/password

Permission: a signed-in caller. Works while a one-time password is pending. Counts against the username login limits.

```json
{"currentPassword": "…", "newPassword": "…"}
```

The new password is 12 to 256 characters and differs from the current one. The change ends the caller's other sessions and keeps their API tokens. Response: `204 No Content`.

Errors: `400 bad_request` (new password too short, too long or unchanged), `403 forbidden` (wrong current password), `429 rate_limited`.

## API tokens

### GET /api/me/tokens

Permission: a signed-in caller. Lists the caller's tokens, newest first, expired ones included. The value is never returned again.

```json
{"items": [{"id": 12, "name": "release script", "createdAt": "2026-10-20T08:40:02Z",
            "expiresAt": "2027-01-18T08:40:02Z", "lastUsedAt": null}], "nextCursor": null}
```

### POST /api/me/tokens

Permission: a signed-in session; an API token gets `403`, so a token cannot create another.

```json
{"name": "release script", "expiresInDays": 90}
```

`name` is 1 to 100 characters. `expiresInDays` is 1 to 365, default 90. Response `201 Created`: the token as listed, plus `"token": "cit_…"`, the value. It is shown this once.

### DELETE /api/me/tokens/{id}

Permission: a signed-in caller. Revokes one of the caller's tokens. Response: `204 No Content`; another user's token is `404 not_found`.

An admin uses `GET /api/users/{id}/tokens` and `DELETE /api/users/{id}/tokens/{tokenId}` (`users.tokens`) for any user's tokens.

## Projects

### GET /api/projects

Permission: a signed-in caller. A caller with a global role sees every project; otherwise only the projects where they hold a role. Paginated.

```json
{"items": [{"id": 1, "name": "platform", "createdAt": "2026-10-20T08:40:02Z"}], "nextCursor": null}
```

### POST /api/projects

Permission: `projects.create`, global role.

```json
{"name": "platform"}
```

A name is 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit, and cannot be changed. It keeps the case typed (`Mixed-Case` is stored and shown as typed) and is unique without regard to case. Response: `201 Created` with the project. A name in use in any case is `409 conflict`, "names ignore case". `{p}` in the routes below is the project name, in any case: the server uses the stored spelling, and permissions are checked against that project. Existing names keep their spelling.

## Pipelines

A pipeline belongs to a project and builds one repository of a git connection of that project. The routes are judged in project `{p}`. A pipeline is the caller's own when they created it; at `pipelines.view` Own, other pipelines do not exist for the caller (`404 not_found`).

### GET /api/projects/{p}/pipelines

Permission: `pipelines.view`. Paginated, in id order. At Own, only the pipelines the caller created are listed.

```json
{
  "items": [
    {"id": 12, "name": "dotnet-iis-app", "connection": "app-repos",
     "repo": "platform/dotnet-iis-app", "defaultBranch": "main", "yamlPath": "pipeline.yml",
     "statusName": "dotnet-iis-app", "rulesError": null, "createdAt": "2026-10-20T08:40:02Z",
     "lastRun": {"id": 1234, "project": "platform", "pipelineId": 12, "number": 3, "buildNumber": "20261020.3",
                 "name": "20261020.3 Fix login redirect", "status": "completed", "result": "Succeeded",
                 "reason": "Manual", "sourceBranch": "refs/heads/main", "sourceSha": "9f1c2e7…",
                 "isRedeploy": false, "redeployOfRunId": null, "requestedBy": "Dev Tan",
                 "createdAt": "2026-10-20T08:30:00Z", "cancelRequested": false,
                 "sourceMessage": "Fix login redirect",
                 "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:36:40Z"},
     "folder": "web/iis"}
  ],
  "nextCursor": null
}
```

`folder` is the pipeline's folder path, names separated by `/`, or `""` for the root (since M14b). The web UI builds the folder tree from the pipelines' folders and the folder records ([GET /api/projects/{p}/folders](#get-apiprojectspfolders)); a folder exists while a record or a pipeline uses it. Create and move store each segment in the spelling the project already uses for that path without case: the folder records first, then the pipelines' folders ([ADR 0025](../adr/0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md)).

`rulesError` says why the last read of the pipeline file on the default branch failed, or what it left out: an invalid cron, or a repository trigger the server cannot use. The pipeline then keeps its previous schedules and resource triggers ([../git-hosts.md](../git-hosts.md#rules-from-the-default-branch)). It is `null` when the last read succeeded. Pipeline-settings variables are not returned.

`lastRun` is the pipeline's newest run on any branch that the caller sees under `runs.view`, as an item of [`GET /api/runs`](#get-apiruns) without `stages`, or `null` when there is none.

#### Failing pipelines

`?failing=true` returns only the pipelines that fail on their default branch, newest failure first, on one page: `nextCursor` is always `null`, and `limit` and `cursor` are ignored. Any other value of `failing` returns the plain list. This is the Dashboard's Failing pipelines panel ([../web-ui.md](../web-ui.md#failing-pipelines)).

A run counts toward the rule when it is completed, built the default branch (a short `defaultBranch` counts in its full `refs/heads/` form), is not a redeploy, did not end `Canceled`, and was not stopped by a check: a run that ended `Failed` with a plan and no job instance `Failed` was stopped by an environment check, and does not count. A pipeline fails when its newest counted run failed. `SucceededWithIssues` passes.

```json
{
  "items": [
    {"id": 14, "name": "orders-api", "connection": "app-repos", "repo": "platform/orders-api",
     "defaultBranch": "main", "yamlPath": "pipeline.yml", "statusName": "orders-api", "rulesError": null,
     "createdAt": "2026-10-20T08:40:02Z",
     "lastRun": {"id": 1260, "…": "…", "isRedeploy": true, "result": "Succeeded"}, "folder": "",
     "failedRun": {"id": 1251, "…": "…", "buildNumber": "20261021.4", "result": "Failed"},
     "firstError": {"stage": "Deploy_dev", "job": "SetUp", "step": "Run script", "message": "exit code 1"},
     "failureStreak": 2,
     "failingSince": "2026-10-21T10:12:40Z"}
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `lastRun` | As in the plain list. It may be a later redeploy or a run of another branch, so the row opens `failedRun` |
| `failedRun` | The newest counted run, which failed. A run item |
| `firstError` | The first `error` issue of `failedRun` in plan order: stages in plan order, job instances in creation order, and within an instance each dispatch's step issues by `seq`, then the dispatch's own issues, then the instance's own. `job` and `step` are `""` when no step reported it; `stage` is `""` too for a run that did not compile, whose first `error` diagnostic it gives. `null` when the run has none |
| `failureStreak` | How many counted runs in a row failed, back to the newest counted run that did not |
| `failingSince` | The `finishedAt` of the oldest run in that streak |

Each failing pipeline costs a few more queries ([TD-91](../tech-debt.md#register)).

### POST /api/projects/{p}/pipelines

Permission: `pipelines.create`. The caller becomes the pipeline's creator, so it is theirs at Own.

```json
{
  "name": "dotnet-iis-app",
  "connection": "app-repos",
  "repo": "platform/dotnet-iis-app",
  "defaultBranch": "main",
  "yamlPath": "pipeline.yml",
  "statusName": "dotnet-iis-app",
  "folder": "web/iis",
  "settings": {"variables": {"appTier": "web"}}
}
```

| Field | Rule |
|---|---|
| `name` | 1 to 100 characters, unique in the project in any letter case |
| `connection` | Name of a `github`, `gitlab`, `ms-git-repos` or `generic-git` connection of the project that the caller sees under `connections.view` |
| `folder` | Optional; `""` (the root) when absent. Up to 8 names separated by `/`, each following the project name rule (1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit), at most 255 characters in all. A segment that matches a stored folder without regard to case is stored in that folder's spelling |
| `repo` | Repository path under the connection URL ([../git-hosts.md](../git-hosts.md#1-capabilities-by-connection-kind)); `project/repo` on `ms-git-repos` |
| `defaultBranch` | Required. `main` or `refs/heads/main`; stored and returned short |
| `yamlPath` | Required. Path of the pipeline file in the repository |
| `statusName` | Optional, 1 to 100 characters. It defaults to `name` |
| `settings.variables` | Optional. Pipeline-settings variables, name to value ([../variables.md](../variables.md#queue-time-and-pipeline-settings-variables)) |

The server posts run statuses to the git host as `ci/<statusName>` ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). `statusName` is unique among the pipelines that build the same host repository through a `github`, `gitlab` or `ms-git-repos` connection, compared in any letter case; a collision returns `409 conflict`. A later pipeline rename does not change it.

Before it answers, the server checks the repository and the default branch with `git ls-remote`. It does not read the pipeline file. It stores the pipeline, queues a refresh that reads the file's schedules and resource triggers from the default branch, and adds the repository to the poll set when its connection polls. A missing or broken pipeline file therefore still answers `201`; the problem shows in `rulesError` once the refresh has run. Audited as `pipeline.create`, with the folder and the names of the pipeline-settings variables but not their values.

Response `201 Created`: the pipeline object, as in the list. Errors:

- `400 bad_request`: a `folder` that breaks its rule, a `name` or `statusName` of the wrong length, a missing `yamlPath`, an invalid `defaultBranch`, or an invalid `repo` path.
- `404 not_found`: the project has no such connection, or the caller cannot see it under `connections.view` (at Own, a connection they did not create). Before M14b this was `422`.
- `409 conflict`: the name exists in the project, or another pipeline on the same host repository uses the `statusName`.
- `422 unprocessable`: the connection is not a git kind, the repository cannot be read (unreachable host, wrong token, unknown repository), or it has no such branch.

### PATCH /api/projects/{p}/pipelines/{id}

Permission: `pipelines.move`. Moves the pipeline to another folder; `folder` is the only field a pipeline edit changes (since M14b, [TD-79](../tech-debt.md#register)).

```json
{"folder": "web/legacy"}
```

`folder` follows the create rule; `""` or an absent `folder` moves the pipeline to the root. Response `200 OK` with the pipeline, as in the list without `lastRun`. Audited as `pipeline.update`, with the project, the name, and the `old` and `new` folder paths.

Errors: `400 bad_request` (a folder that breaks the rule), `403 forbidden` (no `pipelines.move`), `403 own_scope` (`pipelines.move` at Own on a pipeline the caller did not create), `404 not_found` (no such pipeline in project `{p}`, or one the caller cannot see).

### GET /api/projects/{p}/folders

Permission: `pipelines.view`. The folder records of the project, so an empty folder survives a reload (since M14d). A folder that only a pipeline uses has no record and is not listed. At Own the caller sees only the records they created. Paged like the pipelines list (`?limit=`, `?cursor=`), in creation order.

```json
{"items": [{"id": 3, "path": "Web/Frontend", "createdAt": "2026-10-24T08:00:00Z"}], "nextCursor": null}
```

### POST /api/projects/{p}/folders

Permission: `pipelines.folders.create`. Stores a folder record.

```json
{"path": "web/frontend/api"}
```

`path` follows the pipeline `folder` rule and cannot be empty. Each segment is stored in the first spelling the project uses for that path without case, so `web/frontend/api` becomes `Web/Frontend/api` when `Web/Frontend` exists. Response `201 Created` with the record as the list shows it, `path` in the stored spelling. Audited as `folder.create` (project and path).

Errors: `400 bad_request` (a path that breaks the rule, or the project already holds 1,000 records), `403 forbidden` (no `pipelines.folders.create`), `404 not_found` (no such project, or the caller holds no `pipelines.view` in it, so a create can neither write a folder nor probe paths through the `409` text), `409 conflict` (the path exists in any case; names ignore case).

### DELETE /api/projects/{p}/folders?path=

Permission: `pipelines.folders.delete`. Deletes the record at `path`, which is a query parameter because it holds `/`; the case typed does not matter. Only an empty folder is deleted: no pipeline in or below it, and no other record below it. Response `204 No Content`. Audited as `folder.delete` (project and path). A folder cannot be renamed or moved, and one that holds pipelines cannot be deleted ([TD-113](../tech-debt.md#register)).

Errors: `400 bad_request` (no `path`), `403 forbidden` (no `pipelines.folders.delete`), `403 own_scope` (`pipelines.view` is All and `pipelines.folders.delete` is Own, and the record is another user's: the caller sees it but may not delete it), `404 not_found` (no record at `path`, such as a folder only a pipeline uses, or `pipelines.view` is Own and the record is another user's), `409 folder_not_empty` (a pipeline or a child record is below the path).

### GET /api/projects/{p}/pipelines/{id}/stages

Permission: `runs.view`; the pipeline must also be visible under `pipelines.view`. The pipeline page's Stages tab (since M14b). One page, `nextCursor` always `null`.

```json
{
  "items": [
    {"name": "Build", "run": {"id": 1234, "…": "…", "buildNumber": "20261020.3"}, "status": "completed",
     "result": "Succeeded", "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:31:40Z"},
    {"name": "Deploy_production", "run": {"id": 1230, "…": "…"}, "status": "waiting",
     "result": null, "startedAt": null, "finishedAt": null},
    {"name": "Cleanup", "run": null, "status": null, "result": null, "startedAt": null, "finishedAt": null}
  ],
  "nextCursor": null
}
```

The server takes the pipeline's latest 50 runs that the caller sees under `runs.view`. For each stage name one of them ran, the item has the stage in the newest of those runs: `run` (a run item, as in [`GET /api/runs`](#get-apiruns) without `stages`), and the stage's `status`, `result`, `startedAt` and `finishedAt`. Those items come first, in stage order. A stage still `pending` has not run. Then come the stage names that the pipeline's visible runs had but none of the 50 ran, in name order, with every other field `null` ([TD-97](../tech-debt.md#register)).

### GET /api/projects/{p}/pipelines/{id}/branches

Permission: `runs.view`; the pipeline must also be visible under `pipelines.view`. The newest run of each branch of the pipeline, among the runs the caller sees, newest first (since M14b). Each item is a run item, as in [`GET /api/runs`](#get-apiruns) without `stages`. One page, `nextCursor` always `null`.

```json
{"items": [{"id": 1234, "…": "…", "sourceBranch": "refs/heads/main"}, {"id": 1229, "…": "…", "sourceBranch": "refs/pull/41/head"}], "nextCursor": null}
```

### GET /api/projects/{p}/pipelines/{id}/analytics

Permission: `runs.view`; the pipeline must also be visible under `pipelines.view`. Pass counts and average duration over the pipeline's latest 50 completed runs that the caller sees (since M14b).

```json
{"completed": 50, "succeeded": 41, "succeededWithIssues": 3, "averageDurationSeconds": 412.6, "durationRuns": 49}
```

| Field | Meaning |
|---|---|
| `completed` | The completed runs counted, at most 50 |
| `succeeded`, `succeededWithIssues` | How many of them ended `Succeeded`, and `SucceededWithIssues` |
| `averageDurationSeconds` | Their average time from start to finish, in seconds. `null` when none of them started |
| `durationRuns` | The runs the average covers: those that started |

The three history routes answer `404 not_found` for a pipeline that is not in project `{p}` or that the caller cannot see.

### POST /api/projects/{p}/pipelines/{id}/runs

Permission: `runs.queue`; at Own, only on a pipeline the caller created (else `403 own_scope`). Queues a manual run (`Build.Reason=Manual`). The server fetches the branch, compiles the pipeline at its head with every repository resource pinned to a SHA, and stores the run before it answers.

```json
{
  "branch": "refs/heads/main",
  "parameters": {"maxParallel": "25%"},
  "variables": {"verboseLogging": "true"}
}
```

| Field | Rule |
|---|---|
| `branch` | Optional; the pipeline's default branch when absent. `main` or `refs/heads/main`. A tag or a commit SHA is `422` |
| `parameters` | Optional. Values for the root `parameters`. A string is taken as it is; any other JSON value as its JSON text. They are checked against the parameter's type and `values` |
| `variables` | Optional. Queue-time variables, name to string value. A name equal to a predefined variable, such as `Build.SourceBranch`, is dropped. They are stored with the run and never returned |

Response `201 Created`:

```json
{
  "id": 1234,
  "project": "platform",
  "pipelineId": 12,
  "number": 3,
  "buildNumber": "20261020.3",
  "name": "20261020.3 Fix login redirect",
  "status": "queued",
  "result": null,
  "reason": "Manual",
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "isRedeploy": false,
  "redeployOfRunId": null,
  "requestedBy": "Dev Tan",
  "createdAt": "2026-10-20T08:30:00Z",
  "cancelRequested": false,
  "sourceMessage": "Fix login redirect"
}
```

`number` counts the pipeline's runs from 1. `buildNumber` comes from the root `name` and `name` is the display name: the build number and, unless `appendCommitMessageToRunName` is `false`, the first line of the commit message ([../yaml-reference.md](../yaml-reference.md#run-name-format)). `requestedBy` is the queuing user's display name, else their username. Audited as `run.queue`.

Errors: `404 not_found` (no such pipeline in project `{p}`), `422 unprocessable` (a tag or SHA as `branch`; with `diagnostics`: a compile error, a branch the repository does not have, a missing pipeline file, an unknown parameter or a value not in `values`), `502 bad_gateway` (the fetch from the git host failed: the host is unreachable or refused the connection's token). No run is created on an error.

### GET /api/projects/{p}/pipelines/{id}/parameters

Permission: `runs.queue`, not `runs.view`, because the answer fetches from the git host. At Own, only on a pipeline the caller created. The runtime parameters that the pipeline's root file declares at the head of `?branch=`, for the queue dialog ([../web-ui.md](../web-ui.md#queue-dialog)). The server fetches the repository, resolves the branch as queueing does, and reads the root file's `parameters` at that commit. It does not compile the pipeline, so a required parameter does not fail the answer.

```http
GET /api/projects/platform/pipelines/12/parameters?branch=main
```

```json
{
  "branch": "refs/heads/main",
  "sha": "9f1c2e7…",
  "parameters": [
    {"name": "target", "displayName": "Target host", "type": "string", "default": null, "values": [], "required": true},
    {"name": "workers", "displayName": "workers", "type": "number", "default": "1", "values": ["1", "2"], "required": false},
    {"name": "dryRun", "displayName": "dryRun", "type": "boolean", "default": "true", "values": [], "required": false}
  ]
}
```

| Field | Meaning |
|---|---|
| `branch` | The full ref. `?branch=` takes `main` or `refs/heads/main`; empty or absent means the default branch |
| `sha` | The commit the declarations were read at |
| `parameters` | In declaration order. Always a list |
| `displayName` | The declared `displayName`, else `name` |
| `default` | Converted as the Plan converts values: a scalar as a string, an object or list as JSON. `null` only for a required parameter, one without a `default` |
| `values` | The allowed values, converted the same way. Always a list |

A declared default is not checked against its type here; queueing still checks it.

Errors: `403 forbidden` (no `runs.queue` in `{p}`), `404 not_found` (no such pipeline in project `{p}`), `422 unprocessable`, `502 bad_gateway` (the fetch from the git host failed). A tag, a SHA or a pull request ref as `branch` gets the queue route's `422` with no `diagnostics`. A branch the repository does not have, a missing or unreadable pipeline file, or a bad declaration gets `422` with the message `pipeline parameters could not be read` and the same `diagnostics` that queueing would return.

## Runs

### Status values

The scheduler (M7) moves every run, stage, job instance and dispatch through fixed status values. `result` is `null` until the object is `completed`.

| Object | `status` | Notes |
|---|---|---|
| Run | `queued`, `running`, `completed` | `waitingReason` says when all the run waits for is a person: `fork` on a queued pull request run from a fork that no user has authorized yet; on a running run whose only unfinished work is stages that wait for a person and the stages after them, `approval` when one of those stages waits for an environment approval, else `manual` |
| Stage | `pending`, `waiting`, `running`, `completed` | `waiting` is a stage whose dependencies are final and whose condition is true, but which cannot start yet. Its `waitingReason` is `manual` (a `trigger: manual` stage, until a user starts it), `approval` (an environment approval is pending) or `lock` (another stage holds, or an older run waits for, an environment's exclusive lock) ([../environments-and-approvals.md](../environments-and-approvals.md#3-checks)) |
| Job instance | `pending`, `running`, `completed` | One per job, matrix leg or parallel slot. `kind` is `job`, `deployment` or `server` (`pool: server`) |
| Dispatch | `queued`, `running`, `canceling`, `completed` | `canceling` is a running dispatch whose agent was asked to stop: by a run cancel or because it passed its timeout |

Results are `Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled` and `Skipped`. A stage takes the worst result of its jobs, and a run the worst result of its stages, from worst: `Canceled`, `Failed`, `SucceededWithIssues`, `Succeeded`. `Skipped` lowers nothing, and a run whose stages were all skipped is `Succeeded`. A run asked to cancel ends `Canceled`, unless an internal scheduler error fails it first. A run never ends `Skipped`.

The run object in every run answer (queue, list, `GET`, cancel, authorize, stage start, redeploy) carries `project`, the name of the run's project (since M14); `waitingReason`, left out when empty; `cancelRequested`, `true` once a user or an auto-cancel asked the run to cancel; and `sourceMessage` (since M14b), the first line of the commit message that the run's `name` carries, or `""` when the name carries none. Runs created before M14b take it from their display name.

A run is the caller's own when they requested it or created its pipeline. At `runs.view` Own, other runs do not exist for the caller (`404 not_found`); an action held only at Own on a visible run that is not theirs is `403 own_scope`.

### GET /api/runs

Permission: `runs.view` in project `?project=`. The project's runs that the caller sees, newest first. Paginated (`limit`, `cursor`).

| Query | Rule |
|---|---|
| `project` | Required. Without it: `400 bad_request` |
| `pipelineId` | Optional. Only that pipeline's runs. Not a whole number from 1: `400 bad_request` |

```json
{
  "items": [
    {"id": 1234, "project": "platform", "pipelineId": 12, "number": 3, "buildNumber": "20261020.3",
     "name": "20261020.3 Fix login redirect", "status": "running", "result": null, "reason": "Manual",
     "sourceBranch": "refs/heads/main", "sourceSha": "9f1c2e7…", "isRedeploy": false, "redeployOfRunId": null,
     "requestedBy": "Dev Tan", "createdAt": "2026-10-20T08:30:00Z", "waitingReason": "approval",
     "cancelRequested": false, "sourceMessage": "Fix login redirect",
     "startedAt": "2026-10-20T08:30:02Z", "finishedAt": null,
     "stages": [
       {"name": "Build", "status": "completed", "result": "Succeeded"},
       {"name": "Deploy_production", "status": "waiting", "result": null}
     ]}
  ],
  "nextCursor": "eyJpZCI6MTIzNH0"
}
```

Each item is the run object plus `startedAt` and `finishedAt`, as in [`GET /api/runs/{id}`](#get-apirunsid), and `stages` (since M14b): the stage strip, each stage's `name`, `status` (`pending`, `waiting`, `running` or `completed`) and `result`, in plan order. A queued run has no stages yet, so `stages` is `[]`. There are no filters by branch, result, reason or requester ([TD-76](../tech-debt.md#register)). A caller with no role anywhere gets `403 forbidden`; a caller who cannot read the project gets `404 not_found`. Without `pipelineId` the query is slower on a server with many projects ([TD-89](../tech-debt.md#register)).

### GET /api/runs/{id}

Permission: `runs.view` in the run's project. A run the caller cannot see is `404 not_found`. Returns the run, its pinned resources, its parameters, its plan and its git statuses. The UI draws the stage graph from the plan.

```json
{
  "id": 1234,
  "project": "platform",
  "pipelineId": 12,
  "number": 3,
  "buildNumber": "20261020.3",
  "name": "20261020.3 Fix login redirect",
  "status": "running",
  "result": null,
  "reason": "IndividualCI",
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "isRedeploy": false,
  "redeployOfRunId": null,
  "requestedBy": "Jane Doe",
  "createdAt": "2026-10-20T08:30:00Z",
  "cancelRequested": false,
  "sourceMessage": "Fix login redirect",
  "resources": {
    "self": {"repository": 7, "sha": "9f1c2e7…", "ref": "refs/heads/main"},
    "templates": {"repository": 9, "sha": "a41d03b…", "ref": "refs/tags/v3.2.0"},
    "api": {"pipeline": 4, "run": 1180}
  },
  "parameters": {"maxParallel": "1"},
  "pullRequest": null,
  "plan": {"stages": [ "…" ]},
  "diagnostics": [],
  "startedAt": "2026-10-20T08:30:02Z",
  "finishedAt": null,
  "gitStatus": [
    {"target": "commit", "sha": "9f1c2e7…", "name": "ci/dotnet-iis-app", "state": "running",
     "description": "Running", "delivery": "delivered", "lastError": null}
  ],
  "artifacts": [
    {"name": "drop", "size": 48213377, "sha256": "5f1c0d…e9", "createdAt": "2026-10-20T08:31:10Z", "pruned": false, "stage": "Build"}
  ]
}
```

| Field | Meaning |
|---|---|
| `project` | The name of the run's project. The web UI judges permissions on `/runs/{id}` in it |
| `status`, `result` | A run is created `queued` with `result` `null`, or, when the pipeline could not be compiled, `completed` with `result` `Failed`, no `plan` and the reasons in `diagnostics`. The scheduler starts a queued run, unless it waits for fork authorization, and completes it with one result ([Status values](#status-values)). A queued run whose plan cannot be read, or a run that hits 10 scheduler errors in a row, completes `Failed` with a diagnostic that starts `internal scheduler error:` |
| `waitingReason` | `fork`, `manual` or `approval` ([Status values](#status-values)). Left out when the run waits for no person; a run that waits only for a lock has none |
| `cancelRequested` | `true` once the run was asked to cancel. Its work then stops, and the run completes `Canceled` once all of it is final |
| `reason` | `Build.Reason`: `Manual`, `IndividualCI`, `BatchedCI`, `Schedule`, `PullRequest`, `ResourceTrigger` or `Redeploy` ([../variables.md](../variables.md#buildreason-values)) |
| `isRedeploy`, `redeployOfRunId` | `true` and the source run's id for a redeploy run ([POST /api/runs/{id}/redeploy](#post-apirunsidredeploy)); `false` and `null` for every other run |
| `sourceBranch`, `sourceSha` | The ref and commit the run builds. A pull request run builds `refs/pull/<n>/head` on every host; a tag run builds `refs/tags/<name>` at the tag's commit |
| `requestedBy` | The queuing user's display name for a manual run; the author of the built commit for every other run |
| `resources` | The pinned repositories and pipeline runs, by alias. A repository entry has the server's `repository` id, the pinned `sha` (40 hex characters) and the full `ref` it was pinned from, which is absent when the YAML gave a SHA. A repository-resource trigger records the triggering ref. A pipeline entry has the source `pipeline` id and the pinned `run` id, absent when no run was pinned |
| `parameters` | The final parameter values of a compiled run; the requested values of a run that failed to compile |
| `pullRequest` | For a pull request run: `{"number", "source", "target", "isFork"}`, with full branch refs. Otherwise `null` |
| `diagnostics` | Warnings of the compile, or the errors of a failed run, in the shape of [Errors](#errors) |
| `startedAt`, `finishedAt` | When the scheduler started the run, and when it completed. `null` until then |
| `gitStatus` | The statuses this run reports to the git host (below) |
| `artifacts` | The artifacts the run published, by name: `name`, `size` in bytes, the archive's `sha256`, `createdAt` (the commit time), `pruned`, `true` once retention pruned it, and `stage` (since M14b), the stage of the job that published it, or `""` when none is recorded. A pruned artifact cannot be downloaded, and its run cannot be redeployed ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#retention)). Always a list |

Queue-time variables are stored with the run but never returned. Run tags do not exist, so `tags` is not returned ([TD-58](../tech-debt.md#register)). No REST route downloads an artifact yet; only agents download them ([TD-80](../tech-debt.md#register)).

`gitStatus` lists the statuses this run owns on the git host, one entry per target, and is always a list. It is empty when the connection does not report status, and for a run that does not own its commit's status: when another run owns it, the entry is on that run ([../git-hosts.md](../git-hosts.md#53-one-status-when-several-runs-share-a-commit)). Delivery goes through an outbox ([../git-hosts.md](../git-hosts.md#54-delivery-through-an-outbox)).

| Field | Meaning |
|---|---|
| `target` | `commit` or `pullRequest`. Only `ms-git-repos` has `pullRequest` entries: one per open pull request whose head is the commit and whose result this run is |
| `pullRequest` | The pull request number of a `pullRequest` target. Left out for `commit` |
| `sha` | Commit the status is on |
| `name` | Check name, `ci/<statusName>` |
| `state` | The newest state, in one set for every host: `pending`, `running`, `succeeded`, `failed`, `canceled` or `neutral`. Each host gets its own names for them ([../git-hosts.md](../git-hosts.md#6-status-states-and-apis-per-host)) |
| `description` | The fixed description ([../git-hosts.md](../git-hosts.md#51-what-is-reported)) |
| `delivery` | `delivered` when the host has the newest state; `pending` when it is not posted yet or is being retried; `failed` when the server stopped retrying it |
| `lastError` | Why the last post of the newest state failed. `null` when no post of it failed, and once it is delivered |

### GET /api/runs/{id}/timeline

Permission: `runs.view` in the run's project. A run the caller cannot see is `404 not_found`. Returns the run's stages in plan order, each with its job instances and their dispatches in id order. A queued run has no stages yet, so `stages` is empty. Each dispatch lists the step records its agent reported, in step order.

```json
{
  "runId": 1234,
  "stages": [
    {"id": 501, "name": "Build", "status": "completed", "result": "Succeeded",
     "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:31:41Z", "dependsOn": [],
     "jobs": [
       {"id": 901, "name": "Test", "instance": "linux", "kind": "job", "status": "completed", "result": "Succeeded",
        "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:31:40Z",
        "dispatches": [
          {"id": 90207, "hook": "job", "agent": "build-02", "status": "completed", "result": "Succeeded",
           "steps": [
             {"seq": 1, "name": "Checkout self", "status": "completed", "result": "Succeeded",
              "startedAt": "2026-10-20T08:30:01.204Z", "finishedAt": "2026-10-20T08:30:03.880Z"},
             {"seq": 2, "name": "Unit tests", "status": "completed", "result": "SucceededWithIssues",
              "startedAt": "2026-10-20T08:30:03.912Z", "finishedAt": "2026-10-20T08:31:40.017Z",
              "issues": [{"type": "warning", "message": "3 tests skipped", "sourcePath": "tests/run.sh", "lineNumber": 12}]}
           ]}
        ]},
       {"id": 902, "name": "Test", "instance": "windows", "kind": "job", "status": "completed", "result": "Succeeded",
        "dispatches": [
          {"id": 90208, "hook": "job", "agent": "win-build-01", "status": "completed", "result": "Succeeded", "steps": [ … ]}
        ]}
     ]},
    {"id": 502, "name": "Deploy_staging", "status": "running", "result": null,
     "startedAt": "2026-10-20T08:41:00Z", "finishedAt": null, "dependsOn": ["Build"],
     "jobs": [
       {"id": 903, "name": "DeployIIS", "kind": "deployment", "status": "running", "result": null,
        "dispatches": [
          {"id": 90211, "hook": "lifecycle", "batchNo": 1, "resource": "web-01", "agent": "web-01",
           "status": "completed", "result": "Succeeded", "steps": [ … ]},
          {"id": 90212, "hook": "lifecycle", "batchNo": 2, "resource": "web-02", "agent": "web-02",
           "status": "running", "result": null,
           "steps": [
             {"seq": 1, "name": "Deploy to IIS", "status": "running", "startedAt": "2026-10-20T08:41:02.090Z"}
           ]}
        ]}
     ]},
    {"id": 503, "name": "Cleanup", "status": "waiting", "result": null, "waitingReason": "manual",
     "jobs": [
       {"id": 904, "name": "Purge", "kind": "job", "status": "pending", "result": null, "dispatches": []}
     ]}
  ]
}
```

A stage stopped by an environment check shows the reason on its job instances:

```json
{"id": 504, "name": "Deploy_production", "status": "completed", "result": "Failed",
 "jobs": [
   {"id": 905, "name": "DeployIIS", "kind": "deployment", "status": "completed", "result": "Skipped",
    "issues": [{"type": "error", "message": "environment 'production': branch_control: refs/heads/feature/x matches none of refs/heads/main, refs/heads/release/*"}],
    "dispatches": []}
 ]}
```

| Field | Meaning |
|---|---|
| `status`, `result` | See [Status values](#status-values) |
| `waitingReason` | `manual`, `approval` or `lock` on a waiting stage. Left out otherwise |
| `stages[].startedAt`, `stages[].finishedAt`, `jobs[].startedAt`, `jobs[].finishedAt` | When the stage or job instance started and completed (since M14b). `null` until then |
| `dependsOn` | The names of the stages the stage depends on, from the plan (since M14b). Always a list; `[]` for a stage with no dependency |
| `jobs[].issues` | The job instance's own errors and warnings, which no step reported: a stage condition error, an environment check that stopped the stage, an expired approval, a failure before any dispatch, or a `pool: server` step's message. Left out when there are none |
| `instance` | The matrix leg name or the parallel slot number of a job instance. Left out for a job with one instance |
| `kind` | `job`, `deployment` or `server`. A `server` job runs in the server and has no dispatches |
| `hook` | `job` for a plain job's dispatch; `lifecycle`, `on_failure` or `on_success` for a deployment's ([../deployment-strategies.md](../deployment-strategies.md)) |
| `batchNo` | The batch of a VM deployment's dispatch, from 1. Left out otherwise |
| `resource` | The target resource of a VM deployment's dispatch. Left out otherwise |
| `agent` | The agent that claimed the dispatch, else the agent it is pinned to, else `null`. Also `null` when that agent was deleted |
| `steps` | The dispatch's step records, by `seq`. `[]` until its agent reports one, and for a dispatch no agent ran |
| `seq` | The step's position in the job, from 1. The `stepSeq` of its log lines |
| `name` | The step's display name, cut to 256 characters |
| `steps[].status` | `running` or `completed`. A record of a completed dispatch reads `completed`, even when its agent never reported the step's end; such a record has no `result` |
| `steps[].result` | `Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled` or `Skipped` (the step's condition was false). Left out while the step runs |
| `startedAt`, `finishedAt` | When the step started and ended, as the agent reported them. Left out when not reported |
| `issues` | The step's errors and warnings: `type` (`error` or `warning`), `code`, `message`, and `sourcePath` and `lineNumber` from a `task.logissue` command. At most 100 per step, each message cut to 4 KiB. Left out when there are none; so are empty issue fields |

### POST /api/runs/{id}/cancel

Permission: `runs.cancel` in the run's project. Asks the run to cancel. Request body: none. Response `202 Accepted` with the run object, `cancelRequested` `true`.

The scheduler carries the cancel out:

- A queued run, a fork run waiting for authorization included, completes `Canceled` with every stage `Skipped`.
- In a running run, every stage and job that has not started is evaluated with `canceled()` true and is skipped when its condition is false ([../expressions.md](../expressions.md#status-functions)). A waiting manual stage is skipped whatever its condition.
- A started job whose condition is false under `canceled()` stops. When no agent has claimed any of its dispatches yet, they end `Canceled` and so does the job. A running dispatch gets the cancel request in its agent's next heartbeat, and the watchdog fails it with `TimedOut` if it is still running `cancelTimeoutInMinutes` later ([agent-protocol.md](agent-protocol.md#cancel-and-timeout)). A running server job ends `Canceled` at once.
- The run completes `Canceled` once all its work is final.

| Case | Response |
|---|---|
| The run is completed | `409 conflict` |
| The run was already asked to cancel | `202 Accepted`. Nothing changes and no audit row is written |

Audited as `run.cancel`, with the project, pipeline and run number. A `pr.autoCancel` cancel has no actor and writes no audit row ([../yaml-reference.md](../yaml-reference.md#pr)).

### POST /api/runs/{id}/authorize

Permission: `runs.authorize` in the run's project. Lets a pull request run from a fork start ([../security.md](../security.md#pull-requests-from-forks)). Request body: none. Response `200 OK` with the run object. The answer may still show `waitingReason: fork` until the scheduler has started the run.

| Case | Response |
|---|---|
| The run is not `queued`, not from a fork, already authorized, or was asked to cancel | `409 conflict` |

Audited as `run.authorize`, with the project, pipeline and run number.

### POST /api/runs/{id}/stages/{name}/start

Permission: `runs.stage.start` in the run's project. Starts a waiting `trigger: manual` stage. `{name}` is the stage name as the plan writes it, in the same letter case. Request body: none. Response `202 Accepted` with the run object. The scheduler then starts the stage's jobs.

| Case | Response |
|---|---|
| The run has no stage `{name}`. A queued run has no stages yet | `404 not_found` |
| The run is completed or was asked to cancel | `409 conflict` |
| The stage is not waiting for a manual start (`waitingReason: manual`), or a user already started it. A stage that waits for an approval or a lock cannot be started this way | `409 conflict` |

Audited as `run.stage.start`, with the project, pipeline, run number and stage.

### POST /api/runs/{id}/redeploy

Permission: `runs.redeploy` in the run's project (Release Manager, Admin). A caller who cannot see the run gets `404 not_found`; a caller who sees it without `runs.redeploy`, such as a Developer, gets `403 forbidden`, and one who holds it only at Own on a run that is not theirs gets `403 own_scope`. Creates and queues a new run that deploys the source run's artifacts again. No build, no `checkout: self`. See [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#part-2-redeploy).

Request body: none. There is no idempotency key: two requests make two runs, and both can be canceled.

Response `201 Created` with the new run:

```json
{
  "id": 1240,
  "project": "platform",
  "pipelineId": 12,
  "number": 9,
  "buildNumber": "20261022.4",
  "name": "20261022.4 Fix login redirect",
  "status": "queued",
  "result": null,
  "reason": "Redeploy",
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "isRedeploy": true,
  "redeployOfRunId": 1180,
  "requestedBy": "Lee Release",
  "createdAt": "2026-10-22T09:12:00Z",
  "cancelRequested": false
}
```

The new run gets its own `number` and its own `buildNumber`, from the stored `name` format evaluated again. `requestedBy` is the caller. Audited as `run.redeploy`, with the project, pipeline, number, build number and `redeployOfRunId`.

`409 conflict` names the rule the source run breaks. No run is created. The messages:

| Rule | Message |
|---|---|
| The source run ended `Succeeded` | `run 1177 cannot be redeployed: result is Failed (Succeeded required)` |
| The source run has finished | `run 1201 cannot be redeployed: it has not finished (Succeeded required)` |
| The source run is not a redeploy | `run 1240 cannot be redeployed: it is a redeploy of run 1180; redeploy run 1180` |
| The source run is not a pull request run | `run 1190 cannot be redeployed: it is a pull request run` |
| It, or a run its pipeline resources pinned, has an artifact | `run 1102 cannot be redeployed: it has no artifacts, and neither have the runs its pipeline resources pinned` |
| None of those artifacts was pruned | `run 1020 cannot be redeployed: artifact 'drop' of run 1020 was pruned by retention` |
| This server can rewrite the stored Plan | `run 1180 cannot be redeployed: its Plan has version 0, which this server cannot rewrite` |
| The Plan has a deployment job | `run 1170 cannot be redeployed: it has no deployment job` |
| Each pinned commit the deployment hooks check out can still be fetched | `run 1180 cannot be redeployed: the commit a41d03b… of repository 'templates' can no longer be fetched: <error>` |
| Each repository the deployment hooks check out was pinned | `run 1180 cannot be redeployed: repository 'tools' was not pinned by the run` |

```json
{"error": {"code": "conflict", "message": "run 1177 cannot be redeployed: result is Failed (Succeeded required)"}}
```

## Logs

### GET /api/dispatches/{id}/logs

Permission: `runs.view` in the project of the dispatch's run. Stored log lines of one dispatch, as its agent masked them and the server masked them again before storing them, in step and line order. A dispatch that does not exist, has no run, or belongs to a run the caller cannot see is `404 not_found`. A substring or another encoding of a secret is not masked ([TD-03](../tech-debt.md#register)).

Paginated as in [Pagination](#pagination), with other limits: `limit` defaults to 1,000 and a value above 5,000 is treated as 5,000. A `limit` that is not a whole number from 1, or a cursor the server did not issue, is `400 bad_request`. `nextCursor` is set when the page is full, so the last page can be followed by an empty one. Lines a running dispatch stores later appear after the cursor, so a client can poll with its last cursor.

```http
GET /api/dispatches/90211/logs?limit=1000
```

```json
{
  "items": [
    {"stepSeq": 3, "lineNo": 1, "ts": "2026-10-20T08:41:02.120Z", "text": "##[section]Deploy to IIS"},
    {"stepSeq": 3, "lineNo": 2, "ts": "2026-10-20T08:41:02.311Z", "text": "Stopping app pool MyProdDotNetApp"}
  ],
  "nextCursor": "eyJzIjozLCJsIjoyfQ"
}
```

| Field | Meaning |
|---|---|
| `stepSeq` | The step's `seq` in the [run timeline](#get-apirunsidtimeline) |
| `lineNo` | The line's number in its step, from 1 |
| `ts` | The time the agent gave the line, in UTC with milliseconds |
| `text` | The masked line, cut to 32 KiB. NUL characters read as U+FFFD |

A dispatch stores at most 1,000,000 lines; the server refuses lines past that cap ([agent-protocol.md](agent-protocol.md#job-report-answers)). The server deletes a dispatch's lines `CI_LOG_RETENTION_DAYS` days after it finished (default 30, [../configuration.md](../configuration.md#server)); after that the route returns an empty page.

### GET /api/dispatches/{id}/logs?stream=1 (SSE)

Permission: `runs.view` in the project of the dispatch's run, as for the paged route. A Server-Sent Events stream of the dispatch's log: every stored line, then new lines while the dispatch runs (since M14, [ADR 0021](../adr/0021-web-ui-spa-embed-and-live-logs.md)). The route's gates run first, so a missing session is a JSON `401` and an unreadable dispatch a JSON `404` before any stream byte.

```http
GET /api/dispatches/90211/logs?stream=1&after=3:40
Accept: text/event-stream
```

```http
HTTP/1.1 200 OK
Content-Type: text/event-stream
Cache-Control: no-store
X-Accel-Buffering: no
```

The event format is settled:

```
retry: 2000

event: log
id: 3:41
data: {"stepSeq":3,"lineNo":41,"ts":"2026-10-20T08:41:09.002Z","text":"Expanding package to D:\\sites\\MyProdDotNetApp"}

event: step
data: {"seq":3,"name":"Deploy to IIS","status":"completed","result":"Succeeded"}

: keepalive

event: end
data: {"status":"completed","result":"Succeeded"}
```

| Event | Data |
|---|---|
| `retry: 2000` | First, once: the browser waits 2 s before it reconnects on its own |
| `log` | One masked line, the same object as an item of the paged route. `id` is `<stepSeq>:<lineNo>` |
| `step` | A step record: `seq`, `name`, `status`, and `result`, left out while the step runs. Sent for every step on the first poll, so a reconnect gets the current states, then whenever a record changes. It has no `id`, so the last event id stays on the last line |
| `: keepalive` | A comment after 15 s without an event, so a proxy keeps the connection open |
| `end` | The dispatch is final; `result` is its result. Sent after every stored line. The server then closes the stream |

How it runs:

- **Resume.** The stream starts after `Last-Event-ID`, which a browser's `EventSource` sends on its own reconnects, else after `?after=<stepSeq>:<lineNo>`, for a new `EventSource`, which cannot set the header. The header wins. A malformed value of either is `400 bad_request`: `Last-Event-ID and after must be <stepSeq>:<lineNo>`. The resume key is the table's primary key, so any replica serves a reconnect with no repeated and no missing line.
- **Polling.** Each stream reads the dispatch state and step records, then the lines after its position 200 at a time, once a second ([TD-86](../tech-debt.md#register)). A line can take up to about 2.2 s to arrive. A stream holds no database connection between polls.
- **Lifetime.** The server ends a stream after 5 minutes without `end`, and at shutdown. The client reconnects with `?after=` through the normal gates, which bounds how long a revoked session can read a log.
- **Cap.** Each replica allows 1,000 open streams, with no per-user cap ([TD-87](../tech-debt.md#register)). Above that the answer is `503 unavailable`: `this server has too many open log streams; retry in 5 s`. Retry after 5 s with `?after=`.
- **Errors after the first byte** end the stream without a JSON body; the server logs them. Each write has a 10 s deadline.

A completed dispatch also streams: every stored line, its step records and `end`. The web UI reads a completed dispatch through the paged route instead.

Differences from the proposal in [../web-ui.md](../web-ui.md#16-api-additions-this-ui-needs) and earlier versions of this page: the `step` event carries `name`, `?after=` resumes a new stream, and `retry`, the keepalive, the 5-minute lifetime and the `503` cap are new.

## Approvals

An approval is created by a stage's environment `approval` check (`kind: environment`) or by a `ManualApproval@1` step of a `pool: server` job (`kind: manual`). Both are listed and decided through these routes.

An approval is the caller's own when they requested its run or are listed as its approver, by username or by their role in the run's project. At `approvals.view` Own, other approvals do not exist for the caller.

### GET /api/approvals

Permission: `approvals.view`. The approvals of runs in the projects where the caller holds `approvals.view`, newest first; at Own, only the caller's own approvals. Paginated (`limit`, `cursor`).

| Query | Rule |
|---|---|
| `status` | Optional. `pending`, `approved`, `rejected`, `expired` or `canceled`; without it every status is listed. Another value is `400 bad_request` |
| `runId` | Optional (since M14b). Only that run's approvals, of every status unless `status` is given, each with its `decisions`. The run page reads it. A run that does not exist, a value that is not a number, or a run the caller cannot see under `runs.view` is `404 not_found` |
| `decidable` | Optional (since M14b). `true` lists only the pending approvals the caller can decide now (`canApprove` `true`) across the projects they see, oldest first. It sets `status` to `pending`. The Dashboard reads it. Any other value is ignored |

The Own filter and `decidable=true` keep or drop items after the page is read, so a page can come back with fewer than `limit` items, or none, while `nextCursor` is not `null`. Keep paging until `nextCursor` is `null` ([TD-92](../tech-debt.md#register)).

```json
{
  "items": [
    {
      "id": 512,
      "kind": "environment",
      "project": "platform",
      "runId": 1234,
      "buildNumber": "20261020.3",
      "pipeline": "dotnet-iis-app",
      "stage": "Deploy_production",
      "environment": "production",
      "status": "pending",
      "isRedeploy": false,
      "sourceBranch": "refs/heads/main",
      "requestedBy": "dev.tan",
      "requestedAt": "2026-10-20T08:40:02Z",
      "expiresAt": "2026-10-21T08:40:02Z",
      "minApprovals": 1,
      "approvals": 0,
      "instructions": "Check the change ticket before releasing to production.",
      "canApprove": false,
      "cannotApproveReason": "requester"
    }
  ],
  "nextCursor": null
}
```

There is no `project` filter and no route that reads a single approval; a client filters on the items' `project`, or reads one run's approvals with `runId` ([TD-81](../tech-debt.md#register)).

| Field | Meaning |
|---|---|
| `kind` | `environment` for an environment check's approval, `manual` for a `ManualApproval@1` step's |
| `environment`, `job` | The environment of an `environment` approval, or the job of a `manual` one. The other is left out |
| `status` | `pending`, `approved`, `rejected`, `expired`, or `canceled` (the run was canceled, `runLatest` canceled it, the check was removed, or its stage completed) |
| `requestedBy` | The run's requester: the user who queued it by hand or asked for the redeploy. `null` for a run started by a trigger (TD-59 in [../tech-debt.md](../tech-debt.md)) |
| `requestedAt`, `expiresAt` | When the approval was created, and when it expires: `timeoutMinutes` after creation for an environment approval; the step's timeout, capped by the job's, for a manual one |
| `minApprovals`, `approvals` | Approves needed and approves given. A manual approval needs 1 |
| `instructions` | The check's or the step's `instructions` |
| `notifyUsers` | A manual approval's `notifyUsers` input, shown as given. Nothing is sent. Left out for an environment approval |
| `decisions` | Only with `runId`, and on the approve and reject answers: each decision's `user`, `decision` (`approve` or `reject`), `comment` and `at`. Left out when there are none |
| `canApprove` | `true` when the caller may approve or reject it now: the same check as the approve call, so the two cannot disagree (since M14). A decision made after the list was read turns a `true` into the call's `409` |
| `cannotApproveReason` | Why `canApprove` is `false`, as the first rule the call would refuse, in its order: `not_pending` (not pending, past `expiresAt`, or its run was asked to cancel), `no_permission` (an environment approval without `approvals.decide` in the run's project), `not_approver` (not in the approver roles or users), `requester` (the caller requested the run and self-approval is off), `already_decided`. Left out when `canApprove` is `true` |

### POST /api/approvals/{id}/approve

Permission: the route needs `approvals.view`; the handler then applies the rules of the approval's kind. A caller who cannot see the approval, because they lack `approvals.view` in the run's project or hold it at Own and the approval is not theirs, gets `404 not_found`. See [../environments-and-approvals.md](../environments-and-approvals.md#5-who-can-approve) and [../tasks/ManualApproval.md](../tasks/ManualApproval.md).

```json
{"comment": "CAB-2291 approved. Releasing 20261020.3."}
```

Response `200 OK` with the approval, as in the list, and its decisions:

```json
{
  "id": 512,
  "kind": "environment",
  "project": "platform",
  "runId": 1234,
  "stage": "Deploy_production",
  "environment": "production",
  "status": "approved",
  "minApprovals": 1,
  "approvals": 1,
  "decisions": [
    {"user": "rm.ong", "decision": "approve", "comment": "CAB-2291 approved. Releasing 20261020.3.",
     "at": "2026-10-20T09:12:44Z"}
  ]
}
```

The example shows some of the fields. The answer also carries `canApprove`, always `false` for the caller who just decided, with `cannotApproveReason` `not_pending` when the decision closed the approval, else `already_decided`. Errors, in the order they are checked:

| Case | Response |
|---|---|
| Unknown approval, or one the caller cannot see | `404 not_found` |
| A reject without a comment | `400 bad_request` |
| The approval is not pending, is past `expiresAt`, or its run was asked to cancel | `409 conflict`, for example `approval 512 is approved`, `approval 512 has expired` or `run 1234 was asked to cancel, so approval 512 can no longer be decided` |
| Environment approval: no `approvals.decide` in the run's project (Developer, Viewer) | `403 forbidden` |
| Environment approval: the caller's effective role in the run's project is not in `approverRoles`, and their username is not in `approverUsers` | `403 forbidden` |
| Manual approval: no `approvals.decide` and not in `approvers` | `403 forbidden` |
| Caller requested the run, `allowRequester: false` | `409 conflict`: `{"error":{"code":"conflict","message":"self-approval is not allowed for this environment"}}` |
| Manual approval: caller requested the run, `allowApproversToApproveTheirOwnRuns: false` | `409 conflict`: `self-approval is not allowed for this step` |
| Caller already decided | `409 conflict` |

Each decision is audited as `approval.approve` or `approval.reject`, each refusal as `access.denied`. The approval becomes `approved` when the approves reach `minApprovals`; the scheduler acts on it within about 2 s.

### POST /api/approvals/{id}/reject

Same permission and rules; the comment is required. One reject makes the approval `rejected`, whatever approves came before: an environment approval's stage and run fail, and a `ManualApproval@1` step fails.

```json
{"comment": "CAB-2291 not approved yet."}
```

Response `200 OK` with `"status": "rejected"`.

## Environments

An environment belongs to a project, so its permissions are judged in that project. A caller who cannot see an environment under `environments.view` gets `404 not_found` for it, as if it did not exist; at Own, the caller sees only the environments they created. `{id}` is the environment's numeric id; anything else is `404`.

### GET /api/environments

Permission: `environments.view`, globally or in some project. The environments the caller sees, in the projects where they hold `environments.view`. Paginated, in id order. `?project=` (since M14b) lists only that project's environments.

```json
{"items": [{"id": 7, "project": "platform", "name": "production", "resources": 12, "createdAt": "2026-10-20T08:40:02Z",
            "lastDeployment": {"id": 905, "runId": 1180, "buildNumber": "20261018.1", "sourceMessage": "Fix login redirect",
                               "pipeline": "dotnet-iis-app", "stage": "Deploy_production", "job": "DeployIIS",
                               "status": "completed", "result": "Succeeded", "requestedBy": "lee.release",
                               "startedAt": "2026-10-18T14:00:05Z", "finishedAt": "2026-10-18T14:21:30Z"}}],
 "nextCursor": null}
```

`resources` counts the environment's resources. `lastDeployment` (since M14b) is the newest deployment to the environment of a run the caller sees under `runs.view`, as an item of [GET /api/environments/{id}/deployments](#get-apienvironmentsiddeployments), or `null` when there is none. There is no count of checks; the checks route lists them.

### POST /api/environments

Permission: `environments.create` in the project. The caller becomes the environment's creator, so it is theirs at Own.

```json
{"name": "production", "project": "platform"}
```

A name follows the project name rule: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It keeps the case typed and is unique in its project without regard to case. Response `201 Created` with the environment, `lastDeployment` `null`. Errors: `400 bad_request` (name), `403 forbidden` (the caller holds `environments.view` in the project but not `environments.create`), `404 not_found` (no such project, or one where the caller holds no `environments.view`), `409 conflict` (the name exists in the project in any case; names ignore case). Audited as `environment.create`.

### GET /api/environments/{id}/checks

Permission: `environments.view` in the environment's project. Returns the checks in their stored order, `ordinal` from 1, each config as the server normalized it.

```json
[
  {"id": 21, "ordinal": 1, "kind": "branch_control", "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}},
  {"id": 22, "ordinal": 2, "kind": "required_template", "config": {"repository": "platform/pipeline-templates", "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}},
  {"id": 23, "ordinal": 3, "kind": "approval", "config": {"approverRoles": ["release_manager", "admin"], "minApprovals": 1, "allowRequester": false, "timeoutMinutes": 1440, "instructions": "Check the change ticket before releasing to production."}},
  {"id": 24, "ordinal": 4, "kind": "exclusive_lock", "config": {}}
]
```

### POST /api/environments/{id}/checks

Permission: `environments.checks.edit` in the environment's project; at Own, only on an environment the caller created (else `403 own_scope`). The body is the ordered list of checks; it replaces the whole list, and array position becomes `ordinal`. `[]` removes every check.

```json
[
  {"kind": "branch_control",    "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}},
  {"kind": "required_template", "config": {"repository": "platform/pipeline-templates",
                                           "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}},
  {"kind": "approval",          "config": {"approverRoles": ["release_manager", "admin"],
                                           "minApprovals": 1, "allowRequester": false,
                                           "timeoutMinutes": 1440,
                                           "instructions": "Check the change ticket before releasing to production."}},
  {"kind": "exclusive_lock",    "config": {}}
]
```

Response `200 OK` with the stored list. The server fills the approval defaults (`minApprovals` 1, `allowRequester` false, `timeoutMinutes` 1440) and writes a `branch_control` entry without `refs/` as `refs/heads/<entry>`. Error: `422 unprocessable`, with the stored list unchanged, for an unknown `kind`, a `config` that breaks its kind's schema or has an unknown field, two checks of one kind, an `approval` with no `approverRoles` and no `approverUsers`, an `approverRoles` entry that names no role, an `approverUsers` entry that names no user, or `timeoutMinutes` outside 1 to 43200. Since roles can be created and deleted (M14b), `approverRoles` is checked against the roles that exist when the list is saved, and a role that an approval check names cannot be deleted ([DELETE /api/roles/{id}](#apiroles)). Every validation error here is `422`, a role id included; the M14b plan's R30 said `400` for an unknown role, but the checks contract stays `422`. Audited as `environment.checks.update` with the old and the new list. Config schemas: [../environments-and-approvals.md](../environments-and-approvals.md#3-checks).

### GET /api/environments/{id}/resources

Permission: `environments.view` in the environment's project. Paginated, in id order.

```json
{
  "items": [
    {"id": 31, "name": "web-01", "agentId": 57, "agentStatus": "idle", "enabled": true, "tags": ["iis", "web"]},
    {"id": 34, "name": "web-04", "agentId": 60, "agentStatus": "offline", "enabled": true, "tags": ["iis", "web"]}
  ],
  "nextCursor": null
}
```

A resource is an agent's membership in the environment, created when the agent registers. `name` is the agent's name, unique in the environment ignoring case. `agentStatus` is the agent's `status` (`idle`, `busy`, `offline` or `disabled`, as in [GET /api/agents](#get-apiagents)) and `enabled` its enabled flag.

### PATCH /api/environments/{id}/resources/{resourceId}

Permission: `environments.resources.edit` in the environment's project; at Own, only on an environment the caller created. Replaces the tags.

```json
{"tags": ["iis", "web", "eu"]}
```

`tags` is required. Tags are trimmed; empty tags and repeats (ignoring case) are dropped. Response `200 OK` with the resource. An unknown resource is `404 not_found`. Audited as `environment.resource.update`.

### DELETE /api/environments/{id}/resources/{resourceId}

Permission: `environments.resources.edit` in the environment's project; at Own, only on an environment the caller created. Removes the resource from the environment. The agent stays in its pool, and joins again only when it re-registers with that environment. Response `204 No Content`. Audited as `environment.resource.remove`.

### GET /api/environments/{id}/deployments

Permission: `environments.view` in the environment's project. The environment's Deployments tab (since M14b): the deployments to the environment of the runs the caller sees under `runs.view`, newest first. Paginated (`limit`, `cursor`, 50 a page by default).

```json
{
  "items": [
    {"id": 905, "runId": 1180, "buildNumber": "20261018.1", "sourceMessage": "Fix login redirect",
     "pipeline": "dotnet-iis-app", "stage": "Deploy_production", "job": "DeployIIS",
     "status": "completed", "result": "Succeeded", "requestedBy": "lee.release",
     "startedAt": "2026-10-18T14:00:05Z", "finishedAt": "2026-10-18T14:21:30Z"}
  ],
  "nextCursor": "eyJpZCI6OTA1fQ"
}
```

| Field | Meaning |
|---|---|
| `id` | The deployment's id: the lowest id of its job instances. Deployments are ordered and paged by it |
| `runId`, `buildNumber`, `sourceMessage` | The run, its build number and its `sourceMessage` |
| `pipeline`, `stage`, `job` | The pipeline name, the stage and the deployment job's name |
| `status` | `completed` once every instance of the job is completed, else `running` |
| `result` | The worst result over the job's instances once completed, else `null` |
| `requestedBy` | The username of the run's requester, or `null` for a run started by a trigger |
| `startedAt`, `finishedAt` | When the first instance started, and when the last finished. `finishedAt` is `null` until the deployment is completed |

A deployment is one deployment job of one run to this environment, with all its instances. Only jobs that started count. The rows are grouped at read time ([TD-95](../tech-debt.md#register)).

### GET /api/projects/{p}/deployments/current

Permission: `runs.view` in project `{p}`. At Own, the answer keeps only the cells whose live run is the caller's, and a `mixed` line only when its run is the caller's too; a pipeline with no such cell is left out. What is deployed where: per pipeline of the project and per environment, the run that is live there (since M14). The Dashboard's grid draws it ([../web-ui.md](../web-ui.md#whats-deployed-where)). Not paginated.

```json
{
  "environments": [{"id": 1, "name": "staging"}, {"id": 2, "name": "production"}],
  "items": [
    {"pipelineId": 12, "pipeline": "dotnet-iis-app", "cells": {
      "staging": {
        "live": {"runId": 1250, "buildNumber": "20261023.5", "sourceBranch": "refs/heads/main", "sourceSha": "9f1c2e7…",
                 "requestedBy": "Ana Lim", "startedAt": "2026-10-23T09:02:11Z", "finishedAt": "2026-10-23T09:09:40Z",
                 "isRedeploy": true, "redeployOfBuildNumber": "20261023.3"},
        "mixed": null},
      "production": {
        "live": {"runId": 1180, "buildNumber": "20261018.1", "sourceBranch": "refs/heads/main", "sourceSha": "a41d03b…",
                 "requestedBy": "Lee Release", "startedAt": "2026-10-18T14:00:05Z", "finishedAt": "2026-10-18T14:21:30Z",
                 "isRedeploy": false, "redeployOfBuildNumber": null},
        "mixed": {"count": 1, "total": 3, "runId": 1249, "buildNumber": "20261023.4"}}
    }}
  ]
}
```

| Field | Meaning |
|---|---|
| `environments` | The project's environments by id, which is creation order. A client draws its columns in this order |
| `items` | One per pipeline of the project with a started deployment job, in pipeline id order. Its `cells` may be `{}` when nothing it deployed is live |
| `cells` | By environment name. An environment with nothing live is left out |
| `live` | The live run: `runId`, `buildNumber`, `sourceBranch`, `sourceSha`, `requestedBy`, `startedAt`, `finishedAt`, `isRedeploy`, and `redeployOfBuildNumber`, the source run's build number of a redeploy, else `null` |
| `mixed` | For VM targets that run different builds: the newest other build (`runId`, `buildNumber`), `count`, the targets that run it, and `total`, every target of the snapshot. `null` otherwise |

How the live run is chosen. The newest started deployment job of the pipeline to the environment, by start time, decides the kind of cell:

- **VM cell:** the job has a `targets` snapshot (`resourceType: virtualMachine`). Each target of the snapshots of that job's instances in that run runs the build of its newest lifecycle dispatch of this pipeline that ended `Succeeded` or `SucceededWithIssues`. `live` is the build most targets run, the newer on a tie. A target with no such dispatch, or whose resource was deleted, counts in `total` but never wins.
- **Pool cell:** any other job. `live` is the newest run whose started deployment jobs to the environment all ended `Succeeded` or `SucceededWithIssues`.

Every query stays inside the project: environments and resources match by the project's environment rows, never by name alone. A deployment job to an environment name the project has no row for is left out. Each call reads the project's whole deployment history ([TD-88](../tech-debt.md#register)). Deploying, pending approval, waiting for the lock and the last failed attempt are not returned ([TD-83](../tech-debt.md#register)).

## Agents and pools

Pools and agents have no project, so their permissions are judged on the caller's global role only ([../rbac.md](../rbac.md#project-scoped-vs-global-roles)). An agent is the caller's own when the registration token or robot that last registered it is one the caller created; at `agents.view` Own, other agents do not exist for the caller.

### GET /api/pools

Permission: `pools.view`, global role. Paginated, in id order. `agents` counts the pool's agents by status.

```json
{"items": [{"id": 2, "name": "windows-iis-prod", "description": "IIS production hosts", "autoCreated": false,
            "agents": {"idle": 9, "busy": 2, "offline": 1, "disabled": 0},
            "createdAt": "2026-10-20T08:40:02Z"}], "nextCursor": null}
```

`autoCreated` is `true` for a pool a registration token created.

### POST /api/pools

Permission: `pools.create`, global role.

```json
{"name": "linux-docker-prod", "description": "Docker hosts for production"}
```

A name follows the project name rule: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It keeps the case typed and is unique without regard to case. A description is at most 500 characters. Response `201 Created` with the pool. A name in use in any case is `409 conflict`, "names ignore case". Audited as `pool.create`. There is no route to rename or delete a pool.

### GET /api/agents

Permission: `agents.view`, global role. Paginated, in id order. At Own, only the caller's own agents are listed.

| Query | Filter |
|---|---|
| `pool` | Pool name |
| `status` | `idle`, `busy`, `offline` or `disabled`. Another value is `400 bad_request` |
| `registeredBy` | The id of the registration token or robot that last registered the agent (since M14b). The Robots screen lists a robot's agents with it. A value that is not a number is `400 bad_request` |

```json
{
  "items": [
    {
      "id": 57,
      "pool": "windows-iis-prod",
      "name": "web-01",
      "hostname": "WEB-01",
      "os": "Windows",
      "arch": "X64",
      "version": "1.0.0",
      "status": "idle",
      "enabled": true,
      "lastHeartbeatAt": "2026-10-20T09:13:10Z",
      "currentDispatchId": null,
      "capabilities": {"Agent.Name": "web-01", "Agent.OS": "Windows", "Agent.OSArchitecture": "X64",
                       "Agent.Version": "1.0.0", "Agent.ComputerName": "WEB-01",
                       "powershell": "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe"},
      "userCapabilities": {"iis": "10"},
      "environments": [{"project": "platform", "environment": "production", "tags": ["iis", "web"]}],
      "registeredAt": "2026-10-01T02:11:45Z"
    }
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `status` | `offline` when the agent is not online; otherwise `disabled` when it is not enabled; otherwise `busy` when it runs a dispatch; otherwise `idle`. The pool counts and the `status` filter use the same rule |
| `currentDispatchId` | The dispatch the agent runs, or `null` |
| `capabilities` | What the agent reported: the detected capabilities and its `--capability` values |
| `userCapabilities` | Set by an admin. Each replaces a reported capability with the same name, ignoring case |
| `environments` | The agent's resources, by project and environment, with their tags |

### PATCH /api/agents/{id}

Permission: `agents.edit`, global role; at Own, only on the caller's own agents (else `403 own_scope`). Enable or disable the agent; replace its user capabilities.

```json
{"enabled": false, "userCapabilities": {"iis": "10", "psql": "16"}}
```

- Send `enabled`, `userCapabilities` or both. A body with neither is `400 bad_request`.
- `userCapabilities` replaces the whole map; `{}` clears it. A name is 1 to 100 characters without spaces and a value at most 1000. Two names that differ only in case are `400 bad_request`, because demands ignore case.
- Disabling an agent drains it: its heartbeat answers `drain: true` and it gets no new work, but it finishes its current job. Enabling it resumes polling.

Response `200 OK` with the agent. An unknown agent is `404 not_found`. Audited as `agent.update`.

### DELETE /api/agents/{id}

Permission: `agents.delete`, global role; at Own, only on the caller's own agents. Deletes the agent and its environment resources. Its secret stops working at once. The dispatch it was running, and the queued dispatches pinned to it, fail with the issue `AgentLost`. Response `204 No Content`. Audited as `agent.delete`.

## Admin

### Registration tokens

Permission: `regtokens.view` to list, `regtokens.create` to create, `regtokens.revoke` to revoke, `regtokens.renew` to renew, each in a global role. API tokens are accepted, so fleet rollouts can be scripted. A token is the caller's own when they created it; at `regtokens.view` Own, the caller sees only their own tokens. See [../agents.md](../agents.md#registration-tokens).

| Route | Does |
|---|---|
| `GET /api/regtokens` | Lists the tokens in id order, revoked and expired ones included, never with their value. Robots are not listed here since M14b ([Robots](#robots)). Paginated |
| `POST /api/regtokens` | Creates a token. The value is in this response only |
| `POST /api/regtokens/{id}/revoke` | Revokes a token. Response `204 No Content`. Revoking again also answers `204` and keeps the first time. An unknown token, a robot id, or a token the caller cannot see is `404 not_found`; `regtokens.revoke` at Own on another user's visible token is `403 own_scope` |
| `POST /api/regtokens/{id}/renew` | Renews a token that is not revoked, expired or active, under the same value. Body `{"days": 30}`, a whole number from 1 to 365. The expiry becomes now plus `days`, never the old expiry plus `days`, and nothing else changes: the value, pools, environments and use count stay, so a used-up token stays used up. Response `200` with the token as the list shows it (no `token` field). `400 bad_request` for `days` out of range or when the new expiry would not be later than the current one ("renewal must extend the token"); `409 conflict` for a revoked token, including one revoked while the renewal ran; an unknown token, a robot id, or a token the caller cannot see is `404 not_found`; `regtokens.renew` at Own on another user's visible token is `403 own_scope` |

```json
POST /api/regtokens
{
  "name": "iis-prod-fleet-2026-10",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["platform/production"],
  "autoCreate": false,
  "startDisabled": true,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20
}
```

```json
HTTP/1.1 201 Created
{
  "id": 4,
  "name": "iis-prod-fleet-2026-10",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["platform/production"],
  "autoCreate": false,
  "startDisabled": true,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20,
  "uses": 0,
  "revokedAt": null,
  "createdAt": "2026-10-20T08:40:02Z",
  "token": "rt_70f5zTjgd-TqlY4H8FU_5Pqg4ra37l5bKG6R5XsXPKg"
}
```

Rules, each `400 bad_request` when broken:

- `name` is 1 to 100 characters.
- `allowedPools` names at least one pool; each follows the pool name rule.
- `allowedEnvironments` entries are written `project/environment`. An empty list means the token joins no environment.
- `expiresAt` is required, in the future and at most 365 days away.
- `maxUses`, when given, is at least 1; left out means no limit.
- Every listed pool and environment exists (since M14b). The message names the first that does not: `pool "windows-iis-prod" does not exist` or `environment "platform/production" does not exist`. A token with `autoCreate: true` is exempt from the pool check, not from the environment check.

Repeated pools or environments are stored once. `autoCreate` lets registration create a listed pool that does not exist. `startDisabled` holds every agent the token registers or re-registers until an admin enables it. Tokens cannot be edited, only renewed. Audited as `regtoken.create`, `regtoken.revoke` and `regtoken.renew` (old and new expiry, and the days).

### Robots

A robot is a registration token that never expires and never creates pools, for autoscaled agents (since M14b, [../agents.md](../agents.md#robots)). Agents register with its `rt_` value through the same register route. A robot cannot re-register an agent that another token or robot registered. Its agents are listed by [`GET /api/agents?registeredBy={id}`](#get-apiagents). A robot is the caller's own when they created it; at `robots.view` Own, the caller sees only their own robots.

| Route | Permission | Does |
|---|---|---|
| `GET /api/robots` | `robots.view` | Lists the robots in id order, revoked ones included, never with their value. Paginated |
| `POST /api/robots` | `robots.create`, signed-in session only | Creates a robot. The value is in this response only. Response `201 Created` |
| `POST /api/robots/{id}/rotate` | `robots.rotate`, signed-in session only | Gives the robot a new value; the old one stops at once, and the agents it registered keep their own secrets. Response `200 OK` with the robot and the new `token`, shown once |
| `POST /api/robots/{id}/revoke` | `robots.revoke` | Refuses the robot from now on, for good. Response `204 No Content`. Revoking again also answers `204` and keeps the first time |

Every permission is judged on the global role. Create and rotate mint a credential that never expires, so an API token gets `403 forbidden` there.

```json
POST /api/robots
{
  "name": "iis-prod-autoscaler",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["platform/production"],
  "startDisabled": false,
  "maxUses": null
}
```

```json
HTTP/1.1 201 Created
{
  "id": 9,
  "name": "iis-prod-autoscaler",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["platform/production"],
  "startDisabled": false,
  "maxUses": null,
  "uses": 0,
  "lastUsedAt": null,
  "rotatedAt": null,
  "revokedAt": null,
  "createdBy": "admin",
  "createdAt": "2026-10-23T08:40:02Z",
  "token": "rt_Qm3v…"
}
```

The create body takes the token fields, with these rules: `name`, `allowedPools`, `allowedEnvironments` and `maxUses` as for a token; `autoCreate: true` is `400 bad_request` (`a robot cannot auto-create pools`), and so is any `expiresAt` (`a robot never expires; leave expiresAt out`). Every listed pool and environment must exist, with the token messages. `lastUsedAt` is the last registration with the robot, `rotatedAt` the last rotation, and `createdBy` the creator's username, `""` once that user is gone.

Errors on rotate and revoke: `404 not_found` for an unknown robot, a registration token's id, or a robot the caller cannot see; `403 own_scope` for a robot that is visible but not theirs when the permission is held only at Own. Rotating a revoked robot is `409 conflict`: create a new robot instead. Audited as `robot.create`, `robot.rotate` and `robot.revoke`, with the name; never the value.

### /api/connections

Permission: `connections.view` to list, `connections.create`, `connections.edit` and `connections.delete` in the connection's project to write. A connection belongs to one project and is the caller's own when they created it. A caller who cannot see it under `connections.view`, in its project or at Own because it is not theirs, gets `404 not_found` for it; an edit or delete held only at Own on a visible connection that is not theirs is `403 own_scope`. Creating in a project without `connections.view` there is `404 not_found` for the project. Kinds: `github`, `gitlab`, `ms-git-repos`, `generic-git`, `registry`, `generic`.

| Route | Does |
|---|---|
| `GET /api/connections` | Lists the connections the caller sees, in id order. Paginated |
| `POST /api/connections` | Creates a connection. Response `201 Created` with the connection |
| `PATCH /api/connections/{id}` | Changes `name`, `url`, `auth`, `webhookSecret`, `triggerMode`, `pollIntervalSeconds` or `reportStatus`. Response `200 OK` with the connection |
| `DELETE /api/connections/{id}` | Deletes a connection that no pipeline uses. Response `204 No Content` |

```http
POST /api/connections
Content-Type: application/json
X-Requested-With: ci

{
  "project": "platform",
  "name": "platform-github",
  "kind": "github",
  "url": "https://github.com",
  "auth": {"token": "…"},
  "webhookSecret": "…",
  "triggerMode": "both",
  "pollIntervalSeconds": 60,
  "reportStatus": true
}
```

```json
{
  "id": 5,
  "project": "platform",
  "name": "platform-github",
  "kind": "github",
  "url": "https://github.com",
  "webhookUrl": "https://ci.example.internal/api/hooks/5",
  "triggerMode": "both",
  "pollIntervalSeconds": 60,
  "reportStatus": true,
  "pollState": {"lastPollAt": null, "nextPollAt": null, "lastResult": null, "lastError": null},
  "statusState": {"stopped": 0, "lastError": null, "lastErrorAt": null},
  "createdAt": "2026-10-20T08:40:02Z"
}
```

`url` is the host's base address, not a repository: pipelines and repository resources name the repository path under it, so one connection serves every repository its token can read ([../git-hosts.md](../git-hosts.md#1-capabilities-by-connection-kind)). On `ms-git-repos` it is the organization's address. `webhookUrl` is built from `CI_PUBLIC_URL`. The `registry` and `generic` kinds return none of the git fields.

`auth` and `webhookSecret` are encrypted at rest with `CI_MASTER_KEY` and never returned, logged or written to the audit log; a change of either is audited as `"***"`.

| Field | Rule |
|---|---|
| `project` | Create only. The project's name. It cannot change |
| `kind` | Create only. It cannot change |
| `name` | 1 to 100 characters, unique in the project in any letter case |
| `url` | `https://` with a host, and no user info, query or fragment, on every kind |
| `auth` | Write-only. Its shape depends on the kind (below); on create, a missing `auth` counts as `{}`. Any other field, or a missing required one, is `400 bad_request` |

`auth` per kind:

| Kind | `auth` |
|---|---|
| `github`, `gitlab`, `ms-git-repos` | `{"token": "…"}` |
| `generic-git` | `{"token": "…"}`, or `{"username": "…", "password": "…"}`, or `{}` for a public repository |
| `registry` | `{"username": "…", "password": "…"}` |
| `generic` | `{"token": "…"}`, or `{"username": "…", "password": "…"}` |

Git connection fields. They exist on `github`, `gitlab`, `ms-git-repos` and `generic-git`; sending one for `registry` or `generic` is `400 bad_request`.

| Field | Default | Rule |
|---|---|---|
| `triggerMode` | `webhook` | `webhook`, `poll` or `both`. How pushes and pull requests reach the server ([../git-hosts.md](../git-hosts.md#2-trigger-modes)) |
| `pollIntervalSeconds` | `60` | Used in `poll` and `both`. Minimum 30. A lower value returns `400 bad_request` |
| `reportStatus` | `true`; `false` on `generic-git` | Post run statuses to the git host ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). Always `false` on `generic-git`. Setting it `true` there returns `400 bad_request` |
| `webhookSecret` | none | Write-only. A string, or `null`. Needed for deliveries in `webhook` and `both` modes. A connection without it accepts no delivery |
| `webhookUrl` | read-only | `<CI_PUBLIC_URL>/api/hooks/{id}`, the address to give the git host |
| `pollState` | read-only | A summary over the connection's polled repositories ([../git-hosts.md](../git-hosts.md#3-polling)), below |
| `statusState` | read-only | The delivery state of the connection's run statuses ([../git-hosts.md](../git-hosts.md#54-delivery-through-an-outbox)), below |

`pollState` fields. Each is `null` until a poll has set it.

| Field | Value |
|---|---|
| `lastPollAt` | The oldest last poll of the connection's repositories |
| `nextPollAt` | The earliest next poll |
| `lastResult` | The worst last result: `error`, then `rate_limited`, `baseline`, `changed` and `unchanged` |
| `lastError` | The newest error, prefixed with the repository path: `platform/app: …` |

`statusState` fields. The create, list and `PATCH` answers of the git kinds carry it. There is no route that reads one connection.

| Field | Value |
|---|---|
| `stopped` | How many undelivered statuses of the connection the server stopped retrying. A stopped status shows `delivery: failed` on its run's `gitStatus` |
| `lastError` | The newest failed post of any of the connection's statuses, delivered ones included, else `null` |
| `lastErrorAt` | When that post failed, else `null` |

`PATCH` rules:

- An omitted field keeps its value. `webhookSecret: null` or `""` removes the secret.
- `kind` and `project` cannot change; sending either is `400 bad_request`.
- A new `url` must come with `auth`, else `400 bad_request`, so a stored token is never sent to another host. The change marks the connection's repositories unbaselined, so the next poll takes a new baseline instead of building their history ([../git-hosts.md](../git-hosts.md#33-baseline-on-the-first-poll)). It also recomputes the `statusName` keys of their pipelines.
- A name that is taken, or a URL change that would make two pipelines post the same `statusName` to one host repository, is `409 conflict`.
- A new `auth` makes the connection's stopped statuses due again. Setting `reportStatus` to `false` deletes the connection's undelivered statuses; statuses already on the host stay there ([../git-hosts.md](../git-hosts.md#55-switching-reporting-off)).

`DELETE` answers `409 conflict` when a pipeline is registered on one of the connection's repositories, or names one in a repository-resource `trigger` of its default-branch rules. Step inputs and runs do not count.

Every write recomputes the poll set. Writes are audited as `connection.create`, `connection.update` (with the fields the request set) and `connection.delete`.

The `auth` token needs the scopes for the connection's mode: read for git, pull request read for polling, status write when `reportStatus` is `true` ([../git-hosts.md](../git-hosts.md#71-tokens)).

### /api/variable-groups

Permission: `variablegroups.view` to list, `variablegroups.create`, `variablegroups.edit` and `variablegroups.delete` in the group's project to write. A group belongs to one project and is the caller's own when they created it. A caller who cannot see it under `variablegroups.view` gets `404 not_found` for it; an edit or delete held only at Own on a visible group that is not theirs is `403 own_scope`. Any pipeline of the project may use it ([../variables.md](../variables.md#variable-groups)).

| Route | Does |
|---|---|
| `GET /api/variable-groups` | Lists the groups the caller sees, in id order. Paginated |
| `POST /api/variable-groups` | Creates a group. Response `201 Created` with the group |
| `PATCH /api/variable-groups/{id}` | Replaces the group's `variables`. Response `200 OK` with the group |
| `DELETE /api/variable-groups/{id}` | Deletes a group, even one that pipelines name. Response `204 No Content` |

```json
POST /api/variable-groups
{
  "project": "platform",
  "name": "docker-api-secrets",
  "variables": {
    "REGISTRY_TOKEN": {"value": "…", "isSecret": true},
    "REGISTRY_HOST": {"value": "registry.internal", "isSecret": false}
  }
}
```

```json
{"id": 4, "project": "platform", "name": "docker-api-secrets", "createdAt": "2026-10-22T08:30:00Z",
 "variables": {"REGISTRY_TOKEN": {"isSecret": true}, "REGISTRY_HOST": {"value": "registry.internal", "isSecret": false}}}
```

- A secret variable appears in every response as `{"isSecret": true}` with no value. No route returns a secret value.
- `name` is 1 to 100 characters, unique in the project in any letter case (`409 conflict`), and cannot change. Variable names must not be empty and must differ in more than letter case (`422 unprocessable`).
- `PATCH` takes `{"variables": {…}}` and replaces the whole map. A secret sent as `{"isSecret": true}` without a value keeps its stored value; a new secret without a value is `422 unprocessable`, and nothing changes.
- Writes are audited as `variablegroup.create`, `variablegroup.update` and `variablegroup.delete`, with the variable names, plain values, and `***` for each secret.
- There is no route that reads one group and no `?project=` filter: each list item carries every field and its project.

### /api/secure-files

Permission: `securefiles.view` to list, `securefiles.upload` and `securefiles.delete` in the file's project to write. A file is the caller's own when they uploaded it. A caller who cannot see it under `securefiles.view` gets `404 not_found` for it; a delete held only at Own on a visible file that is not theirs is `403 own_scope`.

| Route | Does |
|---|---|
| `GET /api/secure-files` | Lists file metadata, in id order: `id`, `project`, `name`, `size`, `uploadedBy`, `uploadedAt`. Paginated |
| `POST /api/secure-files` | Uploads a file as `multipart/form-data` with the fields `project`, `name` and `file`. Response `201 Created` with its metadata |
| `DELETE /api/secure-files/{id}` | Deletes a file. Response `204 No Content` |

- A file is at most 1 MiB (`413 too_large`, [TD-65](../tech-debt.md#register)). A request without the three fields, or not `multipart/form-data`, is `400 bad_request`.
- `name` is unique in the project in any letter case (`409 conflict`). It must be a valid file name on Linux and Windows, as an artifact name must ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md)), because the agent writes the file under it: `../x` or `a/b` is `422 unprocessable`. A new name of digits only, such as `42`, is `422 unprocessable` too, because a step's `secureFile` input may name a file by its id. Files that already have such a name keep working.
- No route returns a file's content to a user. Agents fetch a file through `SecureFileDownload@1` ([agent-protocol.md](agent-protocol.md#post-dispatchesidsecure-file)).
- Uploads and deletes are audited as `securefile.upload` and `securefile.delete` with the project, name and size, never the content.

### /api/tasks

#### GET /api/tasks

Permission: `tasks.view`, global role (since M14). Lists the tasks the compiler accepts, in catalogue order, on one page: `nextCursor` is always `null`. Only the built-in Tier 1 tasks exist, so every item has `builtIn: true` and one version.

```json
{
  "items": [
    {"name": "PythonRun", "versions": ["1.0.0"], "builtIn": true}
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `name` | The task name, used as `<name>@<major>` in YAML |
| `versions` | The versions of the task. Today one per task |
| `builtIn` | `true` for a task that ships with the server; `false` is kept for plugin tasks (post-v1) |

Since M14b the items carry no `inputs`: a task's inputs are on its page in the [Guide](#guide).

Items have no `id`, unlike the earlier design: there is no import, so nothing needs one.

Importing plugin tasks (`tasks.import`, `ci-server task import <dir|zip>`) is post-v1. See [../plugin-sdk.md](../plugin-sdk.md).

### /api/users

Users have no project, so these permissions are judged on the caller's global role. A user's own account is theirs: at Own, a caller reaches only their own account, and any other user is `404 not_found`.

| Route | Permission | Does |
|---|---|---|
| `GET /api/users` | `users.view` | Lists users in id order; at Own, only the caller. Paginated |
| `GET /api/users/{id}` | `users.view` | One user, shaped like [GET /api/me](#get-apime) without `effective` |
| `POST /api/users` | `users.create`, signed-in session only | Creates a user |
| `PATCH /api/users/{id}` | `users.edit` | Changes `displayName`, `email` and `roles` |
| `POST /api/users/{id}/disable`, `POST /api/users/{id}/enable` | `users.disable` | Disables or enables the user (since M14b). Request body: none. Response `200 OK` with the user |
| `POST /api/users/{id}/password-reset` | `users.resetpassword`, signed-in session only | Issues a new one-time password |
| `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` | `users.tokens` | Lists or revokes the user's API tokens |

```json
POST /api/users
{"username": "rm.lee", "email": "rm.lee@example.internal", "displayName": "R. Lee",
 "roles": [{"role": "release_manager", "project": "platform"}]}
```

```json
HTTP/1.1 201 Created
{"user": {"id": 3, "username": "rm.lee", "mustChangePassword": true, …}, "oneTimePassword": "…"}
```

- A username is 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, unique in any letter case (`409 conflict` otherwise). A display name is at most 100 characters, an email at most 254.
- `roles` holds at most one global role (`"project": null`) and at most one role per project. An unknown role or project is `400`. Users are never deleted; disable them.
- The one-time password is shown once. The user must replace it at first sign-in.
- In `PATCH`, an absent field stays as it is, and `"roles": []` removes every role. Since M14b, `PATCH` changes the profile and the role assignments only: a body with `disabled` is `400 bad_request`, as an unknown field. Use the disable and enable routes.
- Disabling a user ends their sessions and deletes their API tokens; enabling them brings none back. Disabling or enabling a user who already is so answers `200` and writes no audit row.
- A password reset returns `{"oneTimePassword": "…"}`, ends the user's sessions and deletes their API tokens.
- Audited as `user.create`, `user.update` (the changed profile fields), `role.assign` and `role.revoke` (one row per assignment added or removed), `user.disable`, `user.enable` and `user.password_reset`.

Guards ([../rbac.md](../rbac.md#guards)):

| Case | Response |
|---|---|
| A create or `PATCH` adds or removes an assignment whose role grants a permission the caller does not hold, in that assignment's project (globally for a global assignment), at the same or a wider scope | `403 escalation`, naming the missing permissions: `you do not hold roles.edit, users.disable` |
| A password reset, disable or enable of a user who holds such an assignment: the action takes over or locks out the account, so the caller must cover every grant the user holds | `403 escalation` |
| A caller without a global Admin assignment changes their own role assignments, so no one makes themselves an approver | `403 self_assignment` |
| A `PATCH` that removes, or a disable that ends, the last enabled global Admin assignment | `409 last_admin` |

### /api/roles

A role is a named set of grants over the permission catalogue, each at `all` or `own` (since M14b, [../rbac.md](../rbac.md#roles)). The built-in `admin` role holds every permission at `all`, including permissions a later release adds, and cannot be changed. Roles have no project, so the write permissions are judged on the caller's global role.

| Route | Permission | Does |
|---|---|---|
| `GET /api/roles` | a signed-in caller | Lists every role, the built-in ones first. `grants` and `holders` only for a caller who holds `roles.view` |
| `POST /api/roles` | `roles.create` | Creates a role. Response `201 Created` with the role |
| `PATCH /api/roles/{id}` | `roles.edit` | Changes `name`, `description` or `grants`; an absent field stays as it is. The caller must hold the role's current grants as well as the new ones (`403 escalation`). Response `200 OK` with the role |
| `DELETE /api/roles/{id}` | `roles.delete` | Deletes a role that no user holds and no approval check names. Response `204 No Content` |

```json
GET /api/roles
{
  "items": [
    {"id": "viewer", "name": "Viewer", "description": "",
     "grants": {"dashboard.view": "all", "pipelines.view": "all", "runs.view": "all", "guide.view": "all"},
     "holders": [{"userId": 7, "username": "ana.lim", "project": null},
                 {"userId": 9, "username": "dev.tan", "project": "platform"}]},
    {"id": "own", "name": "Own", "description": "", "grants": {"pipelines.view": "own", "runs.view": "own", "…": "…"}, "holders": []}
  ],
  "nextCursor": null
}
```

Without `roles.view`, each item has only `id`, `name` and `description`, so the role pickers work for every caller. `holders` lists every assignment of the role, by username, with `project` `null` for a global assignment. The example is shortened. There is no clone route: the web UI copies a role's `grants` into a create body.

```json
POST /api/roles
{"id": "deployer", "name": "Deployer", "description": "Queues and redeploys runs in one project.",
 "grants": {"pipelines.view": "all", "runs.view": "all", "runs.queue": "all", "runs.redeploy": "own"}}
```

The answer is the role with `id`, `name`, `description` and `grants`, without `holders`.

| Field | Rule |
|---|---|
| `id` | Create only, required; it never changes, and `PATCH` with `id` is `400 bad_request`. Matches `^[a-z][a-z0-9_]{0,63}$`; an id typed with capitals is folded to lower case. An id in use is `409 conflict` |
| `name` | Required on create. 1 to 100 characters, not only spaces. Unique without regard to case: a new or changed name that equals another role's name in any case is `409 conflict` (roles that already share a name are left alone) |
| `description` | At most 500 characters |
| `grants` | Permission id to `all` or `own`. A `PATCH` with `grants` replaces the whole map. An unknown permission, another scope, or `own` on a permission that is not ownable (`ownable` in [GET /api/permissions](#get-apipermissions)) is `400 bad_request` |

Errors:

| Case | Response |
|---|---|
| `PATCH` or `DELETE` of `admin` | `409 locked` |
| The grants include a permission the caller does not hold globally at the same or a wider scope | `403 escalation`, naming the missing permissions |
| `DELETE` of a role that a user holds or an environment approval check names in `approverRoles` | `409 in_use`, naming each use: `role deployer is in use: held by dev.tan in platform; named by the approval check of platform/production` |
| An unknown role id on `PATCH` or `DELETE` | `404 not_found` |

Audited as `role.create` (name, description and grants), `role.update` (name, description, and the `old` and `new` grants) and `role.delete` (what the role was).

### GET /api/permissions

Permission: a signed-in caller (since M14b). The permission catalogue, in sidebar menu order, on one page: `nextCursor` is always `null`. It changes only with a release. The role editor and the menus read it.

```json
{
  "items": [
    {"id": "dashboard.view", "area": "Dashboard", "screen": "Dashboard", "label": "View the dashboard", "judged": "project", "ownable": true},
    {"id": "approvals.decide", "area": "Approvals", "screen": "Pipelines", "label": "Approve or reject releases", "judged": "project", "ownable": false},
    {"id": "pools.view", "area": "Pools", "screen": "Pools and agents", "label": "View pools", "judged": "global", "ownable": false},
    {"id": "guide.view", "area": "Guide", "screen": "Guide", "label": "Read the Guide", "judged": "any", "ownable": false}
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `id` | The permission id that routes, roles and `effective` use |
| `area`, `screen` | The group it belongs to, and the sidebar screen it is shown on |
| `label` | What it allows |
| `judged` | `project`: judged on the caller's role in the item's project, else their global role. `global`: judged on the global role only, for objects with no project. `any`: the widest scope over every role the caller holds |
| `ownable` | `true` when a role may grant it at `own` |

## Audit log

### GET /api/audit

Permission: `audit.view`, global role. Newest first. Paginated. At Own, only the rows whose actor is the caller are listed.

| Query | Filter |
|---|---|
| `actor` | Username of the actor, any letter case |
| `action` | Event name, for example `user.create` |
| `targetType`, `targetId` | What was acted on. `targetId` needs `targetType` |
| `since`, `until` | RFC 3339 times; `since` is inclusive, `until` exclusive |

```json
{"items": [{"id": 88213, "at": "2026-10-20T09:12:44.512Z", "actor": "admin", "action": "role.assign",
            "targetType": "user", "targetId": "3",
            "data": {"role": "release_manager", "project": "platform"}}],
 "nextCursor": "eyJpZCI6ODgyMTN9"}
```

`actor` is `null` for system actions. The event list is in [../rbac.md](../rbac.md#audit-log).

Since M14b the rows form a SHA-256 hash chain that the database will not let anyone edit ([../security.md](../security.md#audit-log-integrity)). The two routes below verify it and report its state. Both answer the same body:

```json
{
  "state": "verified",
  "checkedAt": "2026-10-23T10:02:11.418Z",
  "count": 88213,
  "head": {"seq": 88213, "hash": "9c1f…e4", "at": "2026-10-23T10:01:58.002Z"},
  "break": null,
  "unsealed": 2,
  "oldestUnsealedAt": "2026-10-23T10:02:10.950Z"
}
```

| Field | Meaning |
|---|---|
| `state` | `verified`, `broken`, or `unchecked` when no verify has run yet |
| `checkedAt` | When the last verify ran. `null` while `unchecked` |
| `count` | The sealed rows the last verify checked: every sealed row of a verified chain, the rows before the break of a broken one. `0` while `unchecked` |
| `head` | The last sealed row of a verified chain: `seq`, `hash` (64 hex digits) and `at`. `"<seq>:<hash>"` is the anchor form verify takes. `null` when the chain is broken, empty or unchecked |
| `break` | The first break of a broken chain: `kind`, and `seq` and `rowId`, each `null` when not known. `null` otherwise |
| `unsealed`, `oldestUnsealedAt` | The rows the sealer has not chained yet, read now, and the time of the oldest, `null` when there are none |

`break.kind` is one of `sequence gap`, `previous-hash mismatch`, `hash mismatch` or `anchor missing` (the anchor's sequence is gone, or holds another hash).

### POST /api/audit/verify

Permission: `audit.verify`, global role. Walks the whole chain in sequence order, stops at the first break and returns the result, `200 OK` with the body above. The body is optional:

```json
{"anchor": "88000:3b7f…a1"}
```

`anchor` is `<seq>:<hash>`, a sequence from 1 and 64 hex digits, taken from an `audit head` server log line or an earlier verify. With it, the verify also fails with `anchor missing` when the chain no longer holds that row with that hash. Only a verify without an anchor stores its result for [GET /api/audit/chain](#get-apiauditchain); an anchored one only returns it. A malformed anchor is `400 bad_request`: `anchor must be <sequence>:<64 hex digits>`.

One verify runs at a time in each server process: a second call while one runs answers `409 busy`. A full walk takes about 20 s at 2 million rows ([TD-93](../tech-debt.md#register)). The command `ci-server audit verify [--anchor <seq>:<hash>]` runs the same verify from the shell and exits 0 for a verified chain, 1 for a broken one and 2 for any error.

### GET /api/audit/chain

Permission: `audit.view`, global role. The result of the last verify, with the unsealed rows read now, in the body above. It does not walk the chain. `state` is `unchecked` until a verify has run.

## Guide

The Guide serves the task pages and the authoring references that ship with the server, as block trees the browser renders without HTML (since M14b, [ADR 0022](../adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)). The pages are the server's embedded copies of `docs/tasks/*.md`, `yaml-reference.md`, `expressions.md`, `variables.md` and `logging-commands.md`, parsed once, on the first Guide request. If they do not parse, both routes answer `500 internal`; no other route is affected.

### GET /api/guide

Permission: `guide.view`, judged on the widest scope of any role the caller holds, so a caller with a role only in some project has it too. The index: every task of the catalogue in [../tasks/README.md](../tasks/README.md) order, and the four references.

```json
{
  "tasks": [
    {"name": "ArtifactDownload@1", "page": "ArtifactDownload", "category": "Utility", "tier": "T1", "tierMeaning": "v1",
     "purpose": "Downloads artifacts from the current run, from a pipeline resource, or from a chosen run of another pipeline, and checks each one against its stored sha256.",
     "available": true}
  ],
  "references": [
    {"page": "yaml-reference", "title": "…"},
    {"page": "expressions", "title": "…"},
    {"page": "variables", "title": "…"},
    {"page": "logging-commands", "title": "…"}
  ]
}
```

| Field | Meaning |
|---|---|
| `name` | The task as a step names it, `<name>@<major>` |
| `page` | The Guide page id, for [GET /api/guide/{page}](#get-apiguidepage) |
| `category` | The catalogue heading the task is listed under |
| `tier`, `tierMeaning` | The task's tier and what the tier means, from the README's Tiers table |
| `purpose` | The catalogue's purpose line, as plain text |
| `available` | `true` when this server has the task, as [GET /api/tasks](#get-apitasks) lists it |

The answer is not paginated.

### GET /api/guide/{page}

Permission: `guide.view`. One page: its id, the text of its level-1 heading, and the blocks after it. An unknown page id is `404 not_found`.

```json
{
  "page": "FileCopy",
  "title": "FileCopy@1",
  "blocks": [
    {"type": "quote", "blocks": [{"type": "paragraph", "inlines": [{"type": "text", "text": "Status: implemented in milestone M12."}]}]},
    {"type": "heading", "level": 2, "id": "purpose", "inlines": [{"type": "text", "text": "Purpose"}]},
    {"type": "paragraph", "inlines": [{"type": "text", "text": "… "}, {"type": "link", "page": "expressions", "anchor": "status-functions",
                                            "children": [{"type": "text", "text": "Status functions"}]}]},
    {"type": "code", "lang": "yaml", "text": "steps:\n  - task: FileCopy@1\n    …"}
  ]
}
```

The example is shortened.

A block's `type` says which fields it has; a field the type does not use, or an empty one, is left out:

| Block `type` | Fields |
|---|---|
| `heading` | `level` (1 to 6), `id` (the anchor a link names, derived as the git host derives it, with `-1`, `-2` on repeats), `inlines` |
| `paragraph` | `inlines` |
| `quote` | `blocks` |
| `list` | `ordered` (left out when `false`), `items`: each item is a list of blocks; a nested list is a `list` block inside an item |
| `table` | `align`, one entry per column (`""`, `left`, `center` or `right`); `header`, one inline list per column; `rows`, each with one inline list per column |
| `code` | `lang`, left out when the fence names none; `text`, the lines joined by `\n` |

| Inline `type` | Fields |
|---|---|
| `text`, `code` | `text` |
| `em`, `strong` | `children` |
| `link` | `page` (a Guide page id), `anchor` (a heading `id` on that page; left out for the page's top) and `children` |

Only a link to another Guide page becomes a `link`. Any other link, such as a URL or a document the Guide does not carry, becomes its text, and raw HTML stays text.

## Webhooks

### POST /api/hooks/{connectionId}

No session, no API token, no `X-Requested-With`. The route sits outside the route table and RBAC. The server verifies the delivery with the connection's webhook secret (constant-time compare) and records its changes for the trigger queue ([../git-hosts.md](../git-hosts.md#4-deduplication)). It never fetches or compiles inside the host's request.

| Kind | Verification | Delivery id | Events recorded |
|---|---|---|---|
| `github` | `X-Hub-Signature-256: sha256=<hex>`: HMAC-SHA256 of the raw body with the webhook secret | `X-GitHub-Delivery` | `push`; `pull_request` with action `opened`, `reopened`, `synchronize`, `closed`, `ready_for_review`, `converted_to_draft`, or `edited` with a new base |
| `gitlab` | `X-Gitlab-Token`, equal to the secret | `Idempotency-Key`, else `X-Gitlab-Event-UUID` | `Push Hook`, `Tag Push Hook`; `Merge Request Hook` with action `open`, `reopen`, `update`, `close` or `merge` |
| `ms-git-repos` | `Authorization: Basic …` whose password is the secret; the user name is ignored | The payload's `id` | `git.push`; `git.pullrequest.created`, `git.pullrequest.updated` and `git.pullrequest.merged`, except pull requests from forks ([TD-31](../tech-debt.md#register)) |
| `generic-git` | `X-Signature-256: sha256=<hex>`: HMAC-SHA256 of the raw body with the webhook secret | `X-Delivery-Id`, optional | A push only (below) |

`gitlab` and `ms-git-repos` are verified from the headers before the body is read. `github` and `generic-git` sign the body, so it is read first, up to 25 MiB.

A `generic-git` delivery is one push of one ref, which a `post-receive` hook can send for each updated ref:

```json
{"repository": "platform/app", "ref": "refs/heads/main", "before": "<40 hex>", "after": "<40 hex>"}
```

`repository` is the path under the connection URL. `before` is 40 zeros for a new ref and `after` is 40 zeros for a deleted one. Only refs under `refs/heads/` and `refs/tags/` count.

Example:

```http
POST /api/hooks/5
Content-Type: application/json
X-GitHub-Event: push
X-GitHub-Delivery: 5c1e7a10-…
X-Hub-Signature-256: sha256=3b7f…

{"ref": "refs/heads/main", "after": "9f1c2e7…", …}
```

| Response | When |
|---|---|
| `202 Accepted` | Verified. The changes are recorded for the trigger queue, which creates the runs. Also for an event the server ignores, a repeated delivery id, a repository the connection does not serve, and a verified body that is not JSON (logged) |
| `401 unauthorized` | Verification failed, the connection id is unknown, the connection is not a git kind, its `triggerMode` is `poll`, or it has no webhook secret. Every case has the same body, so the answer does not reveal which ids exist. No run is created |
| `413 too_large` | The body is over 25 MiB |
| `503 unavailable` | The server could not record the delivery; the host should deliver it again. Never `500`, because one host suspends a subscription after other error codes |

In `poll` mode the endpoint rejects every delivery for the connection. A connection without a webhook secret never accepts a delivery, in any mode ([../git-hosts.md](../git-hosts.md#2-trigger-modes)).

A delivery id seen on that connection in the last 10 minutes, on any replica, is acknowledged with `202` and ignored. The id is stored in the transaction that records the changes, so a delivery that failed can be delivered again. A delivery without an id is never treated as a repeat. A change is looked up only among the delivering connection's repositories, so one connection's secret cannot record a change of another connection's repository. See [../security.md](../security.md#webhook-verification).

## Open items

- `{p}` is the project name.
- **TBD:** the task import shapes, with the plugin SDK (post-v1).
- **TBD:** the identifier `ms-git-repos` itself (O2).
- **TBD:** editing a pipeline after creation, `statusName` and pipeline-settings variables included. Since M14b `PATCH /api/projects/{p}/pipelines/{id}` exists but changes only `folder`; the full edit (A6) is still open, and it must answer `409 conflict` on a duplicate `statusName` ([TD-79](../tech-debt.md#register)).
- Settled in M14b: permissions are catalogue ids, granted at All or Own, and `GET /api/permissions` lists them; `GET /api/me` carries `effective`; roles are created, edited and deleted through `/api/roles`, with the `locked`, `in_use` and `escalation` refusals and no clone route; user disable and enable have their own routes, and `PATCH /api/users/{id}` refuses `disabled`; robots live under `/api/robots`, and `/api/regtokens` lists tokens only; token and robot create check that each pool and environment exists; the audit chain routes and their shared body; the Guide routes and block trees, and `GET /api/tasks` without `inputs`; pipeline `folder`, the folder move and the Stages, Branches and Analytics routes; a create naming a connection the caller cannot see answers `404` instead of `422`; run `sourceMessage` (TD-77), the runs list stage strip (part of TD-76), artifact `stage`, and stage and job times and `dependsOn` in the timeline; the approval `runId` and `decidable` filters (part of TD-81); `GET /api/environments?project=` with `lastDeployment`, and `GET /api/environments/{id}/deployments` (TD-82); checks validation stays `422` for an unknown `approverRoles` role, not the `400` the plan's R30 named.
- Settled in M14: the SSE event format, resume with `Last-Event-ID` or `?after=`, the keepalive, the 5-minute lifetime and the per-replica cap ([GET /api/dispatches/{id}/logs?stream=1](#get-apidispatchesidlogsstream1-sse)); run `project`; `GET /api/runs` with `project` and `pipelineId` only; the pipeline `lastRun` and `failing=true` with `failedRun`; the parameters route, which reads declarations without a compile; `canApprove` and `cannotApproveReason` on approval items and decision answers; `GET /api/projects/{p}/deployments/current` with the live run and the mixed line; `GET /api/tasks` without `id`. The web UI's other additions are deferred with tech-debt ids ([../web-ui.md](../web-ui.md#16-api-additions-this-ui-needs)): runs list filters and the stage summary (TD-76), `sourceMessage` (TD-77), `waitedSeconds` (TD-78), pipeline edit (TD-79), artifact download (TD-80), approval filters and a single-approval read (TD-81), the environment deployments route and list fields (TD-82), the other deployed-where lines (TD-83), a single-pipeline `GET` (TD-84).
- Settled in M11: the variable group and secure file routes. A group or file belongs to one project and needs no pipeline linking ([TD-64](../tech-debt.md#register)).
- Settled in M6: the connection routes and `auth` per kind, `pollState` as a summary over the connection's repositories, the webhook headers, delivery ids and answers (`202` for a repeated delivery), `branch` as `main` or `refs/heads/main`, and `statusName` as 1 to 100 characters of any kind (the hosts limit the check name: [../git-hosts.md](../git-hosts.md#6-status-states-and-apis-per-host)).
- Settled in M7: the status values of runs, stages, job instances and dispatches ([Status values](#status-values)); the timeline shape, with step records left to M8; `gitStatus.state` as one platform-wide set that each host maps to its own names; `gitStatus` listing only the statuses the run owns, so a run that does not own its commit's status shows none; the shape of `statusState`; the cancel, authorize and stage start routes and their `409` cases.
- Settled in M8: the step records in the timeline; the logs route's query parameters, only `limit` and `cursor`, with no filter by step or start line.
- Settled in M10: the checks routes take only the numeric environment id; the approval answer with `kind`, `project` and the `canceled` status; the `approval` and `lock` waiting reasons; job instance `issues` in the timeline. A route that reads one approval, the list's `project` and `runId` filters, and `canApprove` waited for the web UI (M14), which added `canApprove` only.
