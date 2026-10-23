# REST API

> Status: the auth, API token, user, role, project and audit routes are implemented in milestone
> M4; the pool, agent, registration token and environment routes in M5; the connection, pipeline,
> manual queue, `GET /api/runs/{id}` and webhook routes in M6; the run cancel, authorize, stage
> start and timeline routes, `gitStatus` and the connection `statusState` in M7; the timeline step
> records and `GET /api/dispatches/{id}/logs` in M8; `POST /api/runs/{id}/redeploy`, the run
> `artifacts` and the real `isRedeploy` and `redeployOfRunId` values in M9; the approvals and
> environment checks routes, the `approval` and `lock` waiting reasons and the job instance
> `issues` in the timeline in M10; the variable group and secure file routes in M11; the run
> `project`, `GET /api/runs`, the pipeline `lastRun` and `failing=true` filter, the parameters
> route, the approval `canApprove` fields, `GET /api/projects/{p}/deployments/current`,
> `GET /api/tasks` and the log stream in M14 ([ADR 0021](../adr/0021-web-ui-spa-embed-and-live-logs.md)).
> Task import is design specification (post-v1).

This is the JSON API that the web UI and automation scripts use. It lists every endpoint with its required permission and example requests and responses. The agent API is separate: see [agent-protocol.md](agent-protocol.md).

Related: [../rbac.md](../rbac.md), [../security.md](../security.md), [../environments-and-approvals.md](../environments-and-approvals.md), [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md).

Field names in the response examples follow the data model. The final shapes are fixed in milestones M4 to M14.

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
- [Webhooks](#webhooks)
- [Open items](#open-items)

## Conventions

| Item | Rule |
|---|---|
| Base URL | `https://ci.example.internal/api` |
| Other paths | Since M14, a `GET` outside `/api/` and `/download/` answers the web UI's page, never a JSON `404` ([../web-ui.md](../web-ui.md)) |
| Format | JSON, UTF-8. Send `Content-Type: application/json` with a body |
| Timestamps | RFC 3339, UTC: `2026-10-20T08:40:02Z` |
| Auth, browser | Session cookie from `POST /api/auth/login` (`HttpOnly`, `Secure`, `SameSite=Strict`) |
| Auth, scripts | `Authorization: Bearer <api token>` |
| CSRF | Login, and every mutation (`POST`, `PATCH`, `DELETE`) authenticated by the session cookie, sends `X-Requested-With: ci`. Calls with an API token do not need it |
| Permissions | Every route declares its permission, checked by `rbac.Require`. See [../rbac.md](../rbac.md#enforcement) |
| Bodies | At most 1 MiB. Unknown fields are rejected with `400 bad_request` |

A typical script call:

```bash
curl -sS -X POST https://ci.example.internal/api/runs/1234/cancel \
  -H "Authorization: Bearer $CI_API_TOKEN" \
  -H "X-Requested-With: ci"
```

## Errors

Every error has the same body:

```json
{"error": {"code": "forbidden", "message": "missing permission releases.approve"}}
```

| HTTP | `code` | When |
|---|---|---|
| 400 | `bad_request` | Malformed JSON, missing field, invalid query parameter, a connection field that breaks its rule ([/api/connections](#apiconnections)) |
| 401 | `unauthorized` | No session or token, expired session or token, wrong login, a webhook delivery that failed verification or reached a connection that takes no webhooks |
| 403 | `forbidden` | Permission missing, `X-Requested-With` missing, an API token on a session-only route, a wrong current password, or the user is not an approver for this check |
| 403 | `password_change_required` | The user must replace their one-time password first. Only `GET /api/me`, `POST /api/me/password` and logout work until then |
| 404 | `not_found` | Unknown id, or an object the caller may not see |
| 409 | `conflict` | Self-approval, second decision by the same user, approval no longer pending, duplicate name, duplicate `statusName`, duplicate artifact, redeploy precondition not met, a run change its state does not allow ([Runs](#runs)) |
| 413 | `too_large` | A webhook delivery over 25 MiB ([Webhooks](#webhooks)) |
| 422 | `unprocessable` | The request is valid JSON but cannot be processed: pipeline compile errors, a parameter value not allowed, a branch that cannot be queued, a pipeline's connection or repository that does not exist or cannot be read, invalid check config |
| 429 | `rate_limited` | Login or password-change rate limit ([../rbac.md](../rbac.md#login-rate-limit)) |
| 500 | `internal` | An unexpected failure. The body carries no detail; the server log has it |
| 502 | `bad_gateway` | The fetch from the git host failed while a run was being queued |
| 503 | `unavailable` | The webhook endpoint could not record a delivery. It answers `503` instead of `500`, because one host suspends a subscription after other error codes |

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
  "createdAt": "2026-10-20T08:40:02Z"
}
```

`GET /api/users/{id}` and the items of `GET /api/users` have the same shape.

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

An admin uses `GET /api/users/{id}/tokens` and `DELETE /api/users/{id}/tokens/{tokenId}` (`users.manage`) for any user's tokens.

## Projects

### GET /api/projects

Permission: a signed-in caller. A caller with a global role sees every project; otherwise only the projects where they hold a role. Paginated.

```json
{"items": [{"id": 1, "name": "platform", "createdAt": "2026-10-20T08:40:02Z"}], "nextCursor": null}
```

### POST /api/projects

Permission: `projects.manage`, global role.

```json
{"name": "platform"}
```

A name is 1 to 64 characters from `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit, and cannot be changed. Response: `201 Created` with the project. A name in use is `409 conflict`. `{p}` in the routes below is the project name.

## Pipelines

A pipeline belongs to a project and builds one repository of a git connection of that project. The routes are judged in project `{p}`.

### GET /api/projects/{p}/pipelines

Permission: `*.read`. Paginated, in id order.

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
                 "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:36:40Z"}}
  ],
  "nextCursor": null
}
```

`rulesError` says why the last read of the pipeline file on the default branch failed, or what it left out: an invalid cron, or a repository trigger the server cannot use. The pipeline then keeps its previous schedules and resource triggers ([../git-hosts.md](../git-hosts.md#rules-from-the-default-branch)). It is `null` when the last read succeeded. Pipeline-settings variables are not returned.

`lastRun` is the pipeline's newest run on any branch, as an item of [`GET /api/runs`](#get-apiruns), or `null` when it has none.

#### Failing pipelines

`?failing=true` returns only the pipelines that fail on their default branch, newest failure first, on one page: `nextCursor` is always `null`, and `limit` and `cursor` are ignored. Any other value of `failing` returns the plain list. This is the Dashboard's Failing pipelines panel ([../web-ui.md](../web-ui.md#failing-pipelines)).

A run counts toward the rule when it is completed, built the default branch (a short `defaultBranch` counts in its full `refs/heads/` form), is not a redeploy, did not end `Canceled`, and was not stopped by a check: a run that ended `Failed` with a plan and no job instance `Failed` was stopped by an environment check, and does not count. A pipeline fails when its newest counted run failed. `SucceededWithIssues` passes.

```json
{
  "items": [
    {"id": 14, "name": "orders-api", "connection": "app-repos", "repo": "platform/orders-api",
     "defaultBranch": "main", "yamlPath": "pipeline.yml", "statusName": "orders-api", "rulesError": null,
     "createdAt": "2026-10-20T08:40:02Z",
     "lastRun": {"id": 1260, "…": "…", "isRedeploy": true, "result": "Succeeded"},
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

Permission: `pipelines.manage`.

```json
{
  "name": "dotnet-iis-app",
  "connection": "app-repos",
  "repo": "platform/dotnet-iis-app",
  "defaultBranch": "main",
  "yamlPath": "pipeline.yml",
  "statusName": "dotnet-iis-app",
  "settings": {"variables": {"appTier": "web"}}
}
```

| Field | Rule |
|---|---|
| `name` | 1 to 100 characters, unique in the project in any letter case |
| `connection` | Name of a `github`, `gitlab`, `ms-git-repos` or `generic-git` connection of the project |
| `repo` | Repository path under the connection URL ([../git-hosts.md](../git-hosts.md#1-capabilities-by-connection-kind)); `project/repo` on `ms-git-repos` |
| `defaultBranch` | Required. `main` or `refs/heads/main`; stored and returned short |
| `yamlPath` | Required. Path of the pipeline file in the repository |
| `statusName` | Optional, 1 to 100 characters. It defaults to `name` |
| `settings.variables` | Optional. Pipeline-settings variables, name to value ([../variables.md](../variables.md#queue-time-and-pipeline-settings-variables)) |

The server posts run statuses to the git host as `ci/<statusName>` ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). `statusName` is unique among the pipelines that build the same host repository through a `github`, `gitlab` or `ms-git-repos` connection, compared in any letter case; a collision returns `409 conflict`. A later pipeline rename does not change it.

Before it answers, the server checks the repository and the default branch with `git ls-remote`. It does not read the pipeline file. It stores the pipeline, queues a refresh that reads the file's schedules and resource triggers from the default branch, and adds the repository to the poll set when its connection polls. A missing or broken pipeline file therefore still answers `201`; the problem shows in `rulesError` once the refresh has run. Audited as `pipeline.create`, with the names of the pipeline-settings variables but not their values.

Response `201 Created`: the pipeline object, as in the list. Errors:

- `400 bad_request`: a `name` or `statusName` of the wrong length, a missing `yamlPath`, an invalid `defaultBranch`, or an invalid `repo` path.
- `409 conflict`: the name exists in the project, or another pipeline on the same host repository uses the `statusName`.
- `422 unprocessable`: the project has no such connection, the connection is not a git kind, the repository cannot be read (unreachable host, wrong token, unknown repository), or it has no such branch.

### POST /api/projects/{p}/pipelines/{id}/runs

Permission: `runs.queue`. Queues a manual run (`Build.Reason=Manual`). The server fetches the branch, compiles the pipeline at its head with every repository resource pinned to a SHA, and stores the run before it answers.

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
  "cancelRequested": false
}
```

`number` counts the pipeline's runs from 1. `buildNumber` comes from the root `name` and `name` is the display name: the build number and, unless `appendCommitMessageToRunName` is `false`, the first line of the commit message ([../yaml-reference.md](../yaml-reference.md#run-name-format)). `requestedBy` is the queuing user's display name, else their username. Audited as `run.queue`.

Errors: `404 not_found` (no such pipeline in project `{p}`), `422 unprocessable` (a tag or SHA as `branch`; with `diagnostics`: a compile error, a branch the repository does not have, a missing pipeline file, an unknown parameter or a value not in `values`), `502 bad_gateway` (the fetch from the git host failed: the host is unreachable or refused the connection's token). No run is created on an error.

### GET /api/projects/{p}/pipelines/{id}/parameters

Permission: `runs.queue`, not `*.read`, because the answer fetches from the git host. The runtime parameters that the pipeline's root file declares at the head of `?branch=`, for the queue dialog ([../web-ui.md](../web-ui.md#queue-dialog)). The server fetches the repository, resolves the branch as queueing does, and reads the root file's `parameters` at that commit. It does not compile the pipeline, so a required parameter does not fail the answer.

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

The run object in every run answer (queue, list, `GET`, cancel, authorize, stage start, redeploy) carries `project`, the name of the run's project (since M14); `waitingReason`, left out when empty; and `cancelRequested`, `true` once a user or an auto-cancel asked the run to cancel.

### GET /api/runs

Permission: `*.read` in project `?project=`. The project's runs, newest first. Paginated (`limit`, `cursor`).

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
     "cancelRequested": false, "startedAt": "2026-10-20T08:30:02Z", "finishedAt": null}
  ],
  "nextCursor": "eyJpZCI6MTIzNH0"
}
```

Each item is the run object plus `startedAt` and `finishedAt`, as in [`GET /api/runs/{id}`](#get-apirunsid). Items carry no stage summary, and there are no filters by branch, result, reason or requester ([TD-76](../tech-debt.md#register)). A caller with no role anywhere gets `403 forbidden`; a caller who cannot read the project gets `404 not_found`. Without `pipelineId` the query is slower on a server with many projects ([TD-89](../tech-debt.md#register)).

### GET /api/runs/{id}

Permission: `*.read` in the run's project. A run of a project the caller cannot read is `404 not_found`. Returns the run, its pinned resources, its parameters, its plan and its git statuses. The UI draws the stage graph from the plan.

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
    {"name": "drop", "size": 48213377, "sha256": "5f1c0d…e9", "createdAt": "2026-10-20T08:31:10Z", "pruned": false}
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
| `artifacts` | The artifacts the run published, by name: `name`, `size` in bytes, the archive's `sha256`, `createdAt` (the commit time) and `pruned`, `true` once retention pruned it. A pruned artifact cannot be downloaded, and its run cannot be redeployed ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#retention)). Always a list |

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

Permission: `*.read` in the run's project. A run of a project the caller cannot read is `404 not_found`. Returns the run's stages in plan order, each with its job instances and their dispatches in id order. A queued run has no stages yet, so `stages` is empty. Each dispatch lists the step records its agent reported, in step order.

```json
{
  "runId": 1234,
  "stages": [
    {"id": 501, "name": "Build", "status": "completed", "result": "Succeeded",
     "jobs": [
       {"id": 901, "name": "Test", "instance": "linux", "kind": "job", "status": "completed", "result": "Succeeded",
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

Permission: `runs.queue` in the run's project. Lets a pull request run from a fork start ([../security.md](../security.md#pull-requests-from-forks)). Request body: none. Response `200 OK` with the run object. The answer may still show `waitingReason: fork` until the scheduler has started the run.

| Case | Response |
|---|---|
| The run is not `queued`, not from a fork, already authorized, or was asked to cancel | `409 conflict` |

Audited as `run.authorize`, with the project, pipeline and run number.

### POST /api/runs/{id}/stages/{name}/start

Permission: `runs.queue` in the run's project. Starts a waiting `trigger: manual` stage. `{name}` is the stage name as the plan writes it, in the same letter case. Request body: none. Response `202 Accepted` with the run object. The scheduler then starts the stage's jobs.

| Case | Response |
|---|---|
| The run has no stage `{name}`. A queued run has no stages yet | `404 not_found` |
| The run is completed or was asked to cancel | `409 conflict` |
| The stage is not waiting for a manual start (`waitingReason: manual`), or a user already started it. A stage that waits for an approval or a lock cannot be started this way | `409 conflict` |

Audited as `run.stage.start`, with the project, pipeline, run number and stage.

### POST /api/runs/{id}/redeploy

Permission: `runs.redeploy` in the run's project (Release Manager, Admin). A caller who cannot read the project gets `404 not_found`; a caller who can read it without `runs.redeploy`, such as a Developer, gets `403 forbidden`. Creates and queues a new run that deploys the source run's artifacts again. No build, no `checkout: self`. See [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#part-2-redeploy).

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

Permission: `*.read` in the project of the dispatch's run. Stored log lines of one dispatch, as its agent masked them and the server masked them again before storing them, in step and line order. A dispatch that does not exist, has no run, or is in a project the caller cannot read is `404 not_found`. A substring or another encoding of a secret is not masked ([TD-03](../tech-debt.md#register)).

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

Permission: `*.read` in the project of the dispatch's run, as for the paged route. A Server-Sent Events stream of the dispatch's log: every stored line, then new lines while the dispatch runs (since M14, [ADR 0021](../adr/0021-web-ui-spa-embed-and-live-logs.md)). The route's gates run first, so a missing session is a JSON `401` and an unreadable dispatch a JSON `404` before any stream byte.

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

### GET /api/approvals?status=pending

Permission: `*.read`. The approvals inbox: the approvals of runs in the projects the caller can read, newest first. Paginated (`limit`, `cursor`). `status` filters by `pending`, `approved`, `rejected`, `expired` or `canceled`; without it every status is listed.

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

There is no `project` or `runId` filter and no `GET /api/approvals/{id}`; a client filters on the items' `project` and `runId` ([TD-81](../tech-debt.md#register)).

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
| `canApprove` | `true` when the caller may approve or reject it now: the same check as the approve call, so the two cannot disagree (since M14). A decision made after the list was read turns a `true` into the call's `409` |
| `cannotApproveReason` | Why `canApprove` is `false`, as the first rule the call would refuse, in its order: `not_pending` (not pending, past `expiresAt`, or its run was asked to cancel), `no_permission` (an environment approval without `releases.approve` in the run's project), `not_approver` (not in the approver roles or users), `requester` (the caller requested the run and self-approval is off), `already_decided`. Left out when `canApprove` is `true` |

### POST /api/approvals/{id}/approve

Permission: the route needs `*.read`; the handler then applies the rules of the approval's kind. A caller who cannot read the run's project gets `404 not_found`. See [../environments-and-approvals.md](../environments-and-approvals.md#5-who-can-approve) and [../tasks/ManualApproval.md](../tasks/ManualApproval.md).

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
| Unknown approval, or one in a project the caller cannot read | `404 not_found` |
| A reject without a comment | `400 bad_request` |
| The approval is not pending, is past `expiresAt`, or its run was asked to cancel | `409 conflict` |
| Environment approval: no `releases.approve` in the run's project (Developer, Viewer) | `403 forbidden` |
| Environment approval: the caller's effective role in the run's project is not in `approverRoles`, and their username is not in `approverUsers` | `403 forbidden` |
| Manual approval: no `releases.approve` and not in `approvers` | `403 forbidden` |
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

An environment belongs to a project, so its permissions are judged in that project. A caller who cannot read the project gets `404 not_found` for its environments, as if they did not exist. `{id}` is the environment's numeric id; anything else is `404`.

### GET /api/environments

Permission: `*.read`, globally or in some project. A caller with a global role sees every environment; otherwise only the environments of the projects where they hold a role. Paginated, in id order.

```json
{"items": [{"id": 7, "project": "platform", "name": "production", "resources": 12, "createdAt": "2026-10-20T08:40:02Z"}], "nextCursor": null}
```

`resources` counts the environment's resources. There is no `project` filter, no count of checks and no last deployment ([TD-82](../tech-debt.md#register)); a client filters on `project`.

### POST /api/environments

Permission: `environments.manage` in the project.

```json
{"name": "production", "project": "platform"}
```

A name follows the project name rule: 1 to 64 characters from `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It is unique in its project. Response `201 Created` with the environment. Errors: `400 bad_request` (name), `403 forbidden` (the caller can read the project but not manage its environments), `404 not_found` (no such project, or one the caller cannot read), `409 conflict` (the name exists in the project). Audited as `environment.create`.

### GET /api/environments/{id}/checks

Permission: `*.read` in the environment's project. Returns the checks in their stored order, `ordinal` from 1, each config as the server normalized it.

```json
[
  {"id": 21, "ordinal": 1, "kind": "branch_control", "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}},
  {"id": 22, "ordinal": 2, "kind": "required_template", "config": {"repository": "platform/pipeline-templates", "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}},
  {"id": 23, "ordinal": 3, "kind": "approval", "config": {"approverRoles": ["release_manager", "admin"], "minApprovals": 1, "allowRequester": false, "timeoutMinutes": 1440, "instructions": "Check the change ticket before releasing to production."}},
  {"id": 24, "ordinal": 4, "kind": "exclusive_lock", "config": {}}
]
```

### POST /api/environments/{id}/checks

Permission: `environments.manage` in the environment's project. The body is the ordered list of checks; it replaces the whole list, and array position becomes `ordinal`. `[]` removes every check.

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

Response `200 OK` with the stored list. The server fills the approval defaults (`minApprovals` 1, `allowRequester` false, `timeoutMinutes` 1440) and writes a `branch_control` entry without `refs/` as `refs/heads/<entry>`. Error: `422 unprocessable`, with the stored list unchanged, for an unknown `kind`, a `config` that breaks its kind's schema or has an unknown field, two checks of one kind, an `approval` with no `approverRoles` and no `approverUsers`, an unknown role, an `approverUsers` entry that names no user, or `timeoutMinutes` outside 1 to 43200. Audited as `environment.checks.update` with the old and the new list. Config schemas: [../environments-and-approvals.md](../environments-and-approvals.md#3-checks).

### GET /api/environments/{id}/resources

Permission: `*.read` in the environment's project. Paginated, in id order.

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

Permission: `environments.manage` in the environment's project. Replaces the tags.

```json
{"tags": ["iis", "web", "eu"]}
```

`tags` is required. Tags are trimmed; empty tags and repeats (ignoring case) are dropped. Response `200 OK` with the resource. An unknown resource is `404 not_found`. Audited as `environment.resource.update`.

### DELETE /api/environments/{id}/resources/{resourceId}

Permission: `environments.manage` in the environment's project. Removes the resource from the environment. The agent stays in its pool, and joins again only when it re-registers with that environment. Response `204 No Content`. Audited as `environment.resource.remove`.

### GET /api/projects/{p}/deployments/current

Permission: `*.read` in project `{p}`. What is deployed where: per pipeline of the project and per environment, the run that is live there (since M14). The Dashboard's grid draws it ([../web-ui.md](../web-ui.md#whats-deployed-where)). Not paginated.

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

Pools and agents have no project. Reading them needs `*.read` in a global role; writing them needs `pools.manage` or `agents.manage`, which only a global role can hold ([../rbac.md](../rbac.md#project-scoped-vs-global-roles)).

### GET /api/pools

Permission: `*.read`, global role. Paginated, in id order. `agents` counts the pool's agents by status.

```json
{"items": [{"id": 2, "name": "windows-iis-prod", "description": "IIS production hosts", "autoCreated": false,
            "agents": {"idle": 9, "busy": 2, "offline": 1, "disabled": 0},
            "createdAt": "2026-10-20T08:40:02Z"}], "nextCursor": null}
```

`autoCreated` is `true` for a pool a registration token created.

### POST /api/pools

Permission: `pools.manage`.

```json
{"name": "linux-docker-prod", "description": "Docker hosts for production"}
```

A name follows the project name rule: 1 to 64 characters from `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. A description is at most 500 characters. Response `201 Created` with the pool. A name in use is `409 conflict`. Audited as `pool.create`. There is no route to rename or delete a pool.

### GET /api/agents

Permission: `*.read`, global role. Paginated, in id order.

| Query | Filter |
|---|---|
| `pool` | Pool name |
| `status` | `idle`, `busy`, `offline` or `disabled`. Another value is `400 bad_request` |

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

Permission: `agents.manage`. Enable or disable the agent; replace its user capabilities.

```json
{"enabled": false, "userCapabilities": {"iis": "10", "psql": "16"}}
```

- Send `enabled`, `userCapabilities` or both. A body with neither is `400 bad_request`.
- `userCapabilities` replaces the whole map; `{}` clears it. A name is 1 to 100 characters without spaces and a value at most 1000. Two names that differ only in case are `400 bad_request`, because demands ignore case.
- Disabling an agent drains it: its heartbeat answers `drain: true` and it gets no new work, but it finishes its current job. Enabling it resumes polling.

Response `200 OK` with the agent. An unknown agent is `404 not_found`. Audited as `agent.update`.

### DELETE /api/agents/{id}

Permission: `agents.manage`. Deletes the agent and its environment resources. Its secret stops working at once. The dispatch it was running, and the queued dispatches pinned to it, fail with the issue `AgentLost`. Response `204 No Content`. Audited as `agent.delete`.

## Admin

### Registration tokens

Permission: `regtokens.manage`, global role, for all three routes. API tokens are accepted, so fleet rollouts can be scripted. See [../agents.md](../agents.md#registration-tokens).

| Route | Does |
|---|---|
| `GET /api/regtokens` | Lists every token in id order, revoked and expired ones included, never with its value. Paginated |
| `POST /api/regtokens` | Creates a token. The value is in this response only |
| `POST /api/regtokens/{id}/revoke` | Revokes a token. Response `204 No Content`. Revoking again also answers `204` and keeps the first time. An unknown token is `404 not_found` |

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

Repeated pools or environments are stored once. `autoCreate` lets registration create a listed pool that does not exist. `startDisabled` holds every agent the token registers or re-registers until an admin enables it. Tokens cannot be edited. Audited as `regtoken.create` and `regtoken.revoke`.

### /api/connections

Permission: `*.read` to list, `connections.manage` in the connection's project to write. A connection belongs to one project; a caller who cannot read that project gets `404 not_found` for it. Kinds: `github`, `gitlab`, `ms-git-repos`, `generic-git`, `registry`, `generic`.

| Route | Does |
|---|---|
| `GET /api/connections` | Lists the connections, in id order. A caller with a global role sees every connection; otherwise those of the projects where they hold a role. Paginated |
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

Permission: `*.read` to list, `secrets.manage` in the group's project to write. A group belongs to one project; a caller who cannot read that project gets `404 not_found` for it. Any pipeline of the project may use it ([../variables.md](../variables.md#variable-groups)).

| Route | Does |
|---|---|
| `GET /api/variable-groups` | Lists the groups, in id order. A caller with a global role sees every group; otherwise those of the projects where they hold a role. Paginated |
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

Permission: `*.read` to list, `secrets.manage` in the file's project to upload or delete. A caller who cannot read the project gets `404 not_found` for its files.

| Route | Does |
|---|---|
| `GET /api/secure-files` | Lists file metadata, in id order: `id`, `project`, `name`, `size`, `uploadedBy`, `uploadedAt`. Paginated |
| `POST /api/secure-files` | Uploads a file as `multipart/form-data` with the fields `project`, `name` and `file`. Response `201 Created` with its metadata |
| `DELETE /api/secure-files/{id}` | Deletes a file. Response `204 No Content` |

- A file is at most 1 MiB (`413 too_large`, [TD-65](../tech-debt.md#register)). A request without the three fields, or not `multipart/form-data`, is `400 bad_request`.
- `name` is unique in the project in any letter case (`409 conflict`). It must be a valid file name on Linux and Windows, as an artifact name must ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md)), because the agent writes the file under it: `../x` or `a/b` is `422 unprocessable`.
- No route returns a file's content to a user. Agents fetch a file through `SecureFileDownload@1` ([agent-protocol.md](agent-protocol.md#post-dispatchesidsecure-file)).
- Uploads and deletes are audited as `securefile.upload` and `securefile.delete` with the project, name and size, never the content.

### /api/tasks

#### GET /api/tasks

Permission: `*.read` in a global role (since M14). Lists the tasks the compiler accepts, in catalogue order, on one page: `nextCursor` is always `null`. Only the built-in Tier 1 tasks exist, so every item has `builtIn: true` and one version.

```json
{
  "items": [
    {"name": "PythonRun", "versions": ["1.0.0"], "builtIn": true,
     "inputs": [
       {"name": "scriptSource", "type": "pickList", "required": true, "default": "filePath", "options": ["filePath", "inline"]},
       {"name": "arguments", "type": "string", "required": false, "default": "", "options": null}
     ]}
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `name` | The task name, used as `<name>@<major>` in YAML |
| `versions` | The versions of the task. Today one per task |
| `builtIn` | `true` for a task that ships with the server; `false` is kept for plugin tasks (post-v1) |
| `inputs` | The manifest's inputs in manifest order: `name`, `type`, `required`, `default` (`""` when none) and `options` (`null` when the manifest lists none). See [../tasks/README.md](../tasks/README.md) |

Items have no `id`, unlike the earlier design: there is no import, so nothing needs one.

Importing plugin tasks (`tasks.import`, `ci-server task import <dir|zip>`) is post-v1. See [../plugin-sdk.md](../plugin-sdk.md).

### /api/users

Reading users needs `*.read` in a global role; every write needs `users.manage` in a global role.

| Route | Does |
|---|---|
| `GET /api/users` | Lists users in id order. Paginated |
| `GET /api/users/{id}` | One user, shaped like [GET /api/me](#get-apime) |
| `POST /api/users` | Creates a user. Signed-in session only |
| `PATCH /api/users/{id}` | Changes `displayName`, `email`, `disabled` and `roles` |
| `POST /api/users/{id}/password-reset` | Issues a new one-time password. Signed-in session only |
| `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` | Lists or revokes the user's API tokens |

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
- `roles` holds at most one global role (`"project": null`) and at most one role per project. An unknown role or project is `400`. Users are never deleted; set `"disabled": true`.
- The one-time password is shown once. The user must replace it at first sign-in.
- In `PATCH`, an absent field stays as it is, and `"roles": []` removes every role. Disabling a user ends their sessions and deletes their API tokens; enabling them brings none back.
- A password reset returns `{"oneTimePassword": "…"}`, ends the user's sessions and deletes their API tokens.

### GET /api/roles

Permission: a signed-in caller. Returns the four roles and their permissions; they cannot be edited. See [../rbac.md](../rbac.md#permission-matrix).

```json
{"items": [{"id": "viewer", "name": "Viewer", "permissions": ["*.read"]}, …], "nextCursor": null}
```

## Audit log

### GET /api/audit

Permission: `*.read`, global role. Newest first. Paginated.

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
- **TBD:** editing a pipeline after creation, `statusName` and pipeline-settings variables included. It needs the pipeline edit endpoint (A6, proposed `PATCH /api/projects/{p}/pipelines/{id}`), which also returns `409 conflict` on a duplicate `statusName` ([TD-79](../tech-debt.md#register)).
- Settled in M14: the SSE event format, resume with `Last-Event-ID` or `?after=`, the keepalive, the 5-minute lifetime and the per-replica cap ([GET /api/dispatches/{id}/logs?stream=1](#get-apidispatchesidlogsstream1-sse)); run `project`; `GET /api/runs` with `project` and `pipelineId` only; the pipeline `lastRun` and `failing=true` with `failedRun`; the parameters route, which reads declarations without a compile; `canApprove` and `cannotApproveReason` on approval items and decision answers; `GET /api/projects/{p}/deployments/current` with the live run and the mixed line; `GET /api/tasks` without `id`. The web UI's other additions are deferred with tech-debt ids ([../web-ui.md](../web-ui.md#16-api-additions-this-ui-needs)): runs list filters and the stage summary (TD-76), `sourceMessage` (TD-77), `waitedSeconds` (TD-78), pipeline edit (TD-79), artifact download (TD-80), approval filters and `GET /api/approvals/{id}` (TD-81), the environment deployments route and list fields (TD-82), the other deployed-where lines (TD-83), a single-pipeline `GET` (TD-84).
- Settled in M11: the variable group and secure file routes. A group or file belongs to one project and needs no pipeline linking ([TD-64](../tech-debt.md#register)).
- Settled in M6: the connection routes and `auth` per kind, `pollState` as a summary over the connection's repositories, the webhook headers, delivery ids and answers (`202` for a repeated delivery), `branch` as `main` or `refs/heads/main`, and `statusName` as 1 to 100 characters of any kind (the hosts limit the check name: [../git-hosts.md](../git-hosts.md#6-status-states-and-apis-per-host)).
- Settled in M7: the status values of runs, stages, job instances and dispatches ([Status values](#status-values)); the timeline shape, with step records left to M8; `gitStatus.state` as one platform-wide set that each host maps to its own names; `gitStatus` listing only the statuses the run owns, so a run that does not own its commit's status shows none; the shape of `statusState`; the cancel, authorize and stage start routes and their `409` cases.
- Settled in M8: the step records in the timeline; the logs route's query parameters, only `limit` and `cursor`, with no filter by step or start line.
- Settled in M10: the checks routes take only the numeric environment id; the approval answer with `kind`, `project` and the `canceled` status; the `approval` and `lock` waiting reasons; job instance `issues` in the timeline. `GET /api/approvals/{id}`, the inbox's `project` and `runId` filters, and `canApprove` waited for the web UI (M14), which added `canApprove` only.
