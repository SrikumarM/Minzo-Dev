# REST API

> Status: design specification (Phase A). Not implemented yet.

This is the JSON API that the web UI and automation scripts use. It lists every endpoint with its required permission and example requests and responses. The agent API is separate: see [agent-protocol.md](agent-protocol.md).

Related: [../rbac.md](../rbac.md), [../security.md](../security.md), [../environments-and-approvals.md](../environments-and-approvals.md), [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md).

Field names in the response examples follow the data model. The final shapes are fixed in milestones M4 to M10.

## Contents

- [Conventions](#conventions)
- [Errors](#errors)
- [Pagination](#pagination)
- [Auth](#auth)
- [Pipelines](#pipelines)
- [Runs](#runs)
- [Logs](#logs)
- [Approvals](#approvals)
- [Environments](#environments)
- [Agents and pools](#agents-and-pools)
- [Admin](#admin)
- [Webhooks](#webhooks)
- [Open items](#open-items)

## Conventions

| Item | Rule |
|---|---|
| Base URL | `https://ci.example.internal/api` |
| Format | JSON, UTF-8. Send `Content-Type: application/json` with a body |
| Timestamps | RFC 3339, UTC: `2026-10-20T08:40:02Z` |
| Auth, browser | Session cookie from `POST /api/auth/login` (`HttpOnly`, `Secure`, `SameSite=Strict`) |
| Auth, scripts | `Authorization: Bearer <api token>` |
| CSRF | Every mutation (`POST`, `PATCH`, `DELETE`) sends `X-Requested-With: ci` |
| Permissions | Every route is wrapped in `rbac.Require(<permission>)`. See [../rbac.md](../rbac.md) |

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
| 401 | `unauthorized` | No session or token, expired session or token, wrong login, failed webhook verification |
| 403 | `forbidden` | Permission missing, or the user is not an approver for this check |
| 404 | `not_found` | Unknown id, or an object the caller may not see |
| 409 | `conflict` | Self-approval, second decision by the same user, approval no longer pending, duplicate name, duplicate `statusName`, duplicate artifact, redeploy precondition not met |
| 422 | `unprocessable` | The request is valid JSON but cannot be processed: pipeline compile errors, invalid check config |
| 429 | `rate_limited` | Login rate limit (5 per minute per user and per IP) |

A compile error carries a `diagnostics` array. Each entry has `severity` (`error` or `warning`),
`file`, `line`, `col` and `message`. Warnings never fail a compile; they are returned with the
errors when a compile fails:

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

## Auth

### POST /api/auth/login

Permission: none. Rate limited.

```http
POST /api/auth/login
Content-Type: application/json
X-Requested-With: ci

{"username": "rm.lee", "password": "…"}
```

```http
HTTP/1.1 200 OK
Set-Cookie: <session>=…; Path=/; HttpOnly; Secure; SameSite=Strict

{"user": {"id": 3, "username": "rm.lee", "displayName": "R. Lee", "email": "rm.lee@example.internal"}}
```

Errors: `401 unauthorized`, `429 rate_limited`.

### POST /api/auth/logout

Permission: a valid session. Deletes the session. Response: `204 No Content`.

### GET /api/me

Permission: a valid session or token.

```json
{
  "id": 3,
  "username": "rm.lee",
  "displayName": "R. Lee",
  "roles": [
    {"role": "developer", "project": null},
    {"role": "release_manager", "project": "platform"}
  ]
}
```

## Pipelines

### GET /api/projects/{p}/pipelines

Permission: `pipelines.read`.

```json
{
  "items": [
    {"id": 12, "name": "dotnet-iis-app", "connection": "app-repos",
     "repo": "platform/dotnet-iis-app", "defaultBranch": "main", "yamlPath": "pipeline.yml",
     "statusName": "dotnet-iis-app"}
  ],
  "nextCursor": null
}
```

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

`statusName` is optional. It defaults to `name`. The server posts run statuses to the git host as `ci/<statusName>` ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). It is unique among the pipelines that build the same host repository through a `github`, `gitlab` or `ms-git-repos` connection; a collision returns `409 conflict` ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). A later pipeline rename does not change it.

Response `201 Created`: the pipeline object, as in the list. Errors: `409 conflict` (name exists in the project, or another pipeline on the same host repository uses the `statusName`), `422 unprocessable`.

### POST /api/projects/{p}/pipelines/{id}/runs

Permission: `runs.queue`. Queues a manual run (`Build.Reason=Manual`). The server compiles the pipeline at the branch head before it answers.

```json
{
  "branch": "refs/heads/main",
  "parameters": {"maxParallel": "25%"},
  "variables": {"verboseLogging": "true"}
}
```

Response `201 Created`:

```json
{
  "id": 1234,
  "pipelineId": 12,
  "number": 3,
  "buildNumber": "20261020.3",
  "status": "queued",
  "reason": "Manual",
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "isRedeploy": false,
  "requestedBy": "dev.tan",
  "createdAt": "2026-10-20T08:30:00Z"
}
```

Errors: `422 unprocessable` with `diagnostics` (compile error, unknown parameter, value not in `values`).

## Runs

### GET /api/runs/{id}

Permission: `runs.read`. Returns the run, its pinned resources and its plan. The UI draws the stage graph from the plan.

```json
{
  "id": 1234,
  "pipelineId": 12,
  "buildNumber": "20261020.3",
  "status": "running",
  "result": null,
  "reason": "IndividualCI",
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "isRedeploy": false,
  "redeployOfRunId": null,
  "requestedBy": "dev.tan",
  "resources": {"self": {"sha": "9f1c2e7…"}, "templates": {"sha": "a41d03b…", "ref": "refs/tags/v3.2.0"}},
  "parameters": {"maxParallel": "1"},
  "tags": [],
  "artifacts": [{"name": "drop", "sha256": "5f1c0d…e9", "size": 48213377}],
  "gitStatus": [
    {"target": "commit", "sha": "9f1c2e7…", "name": "ci/dotnet-iis-app",
     "state": "pending", "delivery": "delivered", "lastError": null}
  ],
  "plan": {"stages": [ "…" ]},
  "createdAt": "2026-10-20T08:30:00Z",
  "startedAt": "2026-10-20T08:30:04Z",
  "finishedAt": null
}
```

`gitStatus` is the status this run reports to the git host, one entry per target. It is empty when the connection does not report status. Delivery goes through an outbox ([../git-hosts.md](../git-hosts.md#54-delivery-through-an-outbox)).

| Field | Meaning |
|---|---|
| `target` | `commit` or `pullRequest`. `ms-git-repos` pull request runs have both |
| `sha` | Commit the status is on |
| `name` | Check name, `ci/<statusName>` |
| `state` | Newest state for this target ([../git-hosts.md](../git-hosts.md#6-status-states-and-apis-per-host)) |
| `delivery` | `pending` (not posted yet, or retrying), `delivered`, or `failed` (the server stopped retrying) |
| `lastError` | Why the last post failed, else `null` |

### GET /api/runs/{id}/timeline

Permission: `runs.read`. Stages, jobs, dispatches and step records. VM deployment dispatches carry `batchNo` and the target resource.

```json
{
  "runId": 1234,
  "stages": [
    {"id": 501, "name": "Build", "status": "completed", "result": "Succeeded", "attempt": 1,
     "jobs": [
       {"id": 901, "name": "Compile", "kind": "job", "status": "completed", "result": "Succeeded",
        "dispatches": [
          {"id": 90207, "hook": "job", "agent": "build-02", "status": "completed", "result": "Succeeded",
           "records": [
             {"seq": 1, "name": "Checkout self", "kind": "checkout", "status": "completed", "result": "Succeeded",
              "startedAt": "2026-10-20T08:30:06Z", "finishedAt": "2026-10-20T08:30:09Z", "issues": []}
           ]}
        ]}
     ]},
    {"id": 502, "name": "Deploy_staging", "status": "running", "result": null,
     "jobs": [
       {"id": 902, "name": "DeployIIS", "kind": "deployment", "environment": "staging",
        "strategy": {"rolling": {"maxParallel": "1"}}, "status": "running",
        "dispatches": [
          {"id": 90211, "hook": "lifecycle", "batchNo": 1, "resource": "web-01", "agent": "web-01",
           "status": "completed", "result": "Succeeded"},
          {"id": 90212, "hook": "lifecycle", "batchNo": 2, "resource": "web-02", "agent": "web-02",
           "status": "running", "result": null}
        ]}
     ]},
    {"id": 503, "name": "Deploy_production", "status": "waiting_approval", "waitingReason": "approval", "jobs": []}
  ]
}
```

### POST /api/runs/{id}/cancel

Permission: `runs.cancel`. Running dispatches receive the cancel flag in their next heartbeat. Response `202 Accepted` with the run object.

### POST /api/runs/{id}/redeploy

Permission: `runs.redeploy`. Creates a new run that deploys the source run's artifacts. No build, no `checkout: self`. See [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#part-2-redeploy).

Request body: none.

Response `201 Created`:

```json
{
  "id": 1240,
  "pipelineId": 12,
  "status": "queued",
  "reason": "Redeploy",
  "isRedeploy": true,
  "redeployOfRunId": 1180,
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "requestedBy": "rm.lee"
}
```

Errors:

```json
{"error": {"code": "conflict", "message": "run 1177 cannot be redeployed: result is Failed (Succeeded required)"}}
```

```json
{"error": {"code": "conflict", "message": "run 1102 cannot be redeployed: it has no artifacts"}}
```

## Logs

### GET /api/dispatches/{id}/logs

Permission: `runs.read`. Stored log lines of one dispatch, already masked. Paginated.

```json
{
  "items": [
    {"stepSeq": 3, "lineNo": 1, "ts": "2026-10-20T08:41:02.120Z", "text": "##[section]Deploy to IIS"},
    {"stepSeq": 3, "lineNo": 2, "ts": "2026-10-20T08:41:02.311Z", "text": "Stopping app pool MyProdDotNetApp"}
  ],
  "nextCursor": "eyJzIjozLCJsIjoyfQ"
}
```

### GET /api/dispatches/{id}/logs?stream=1 (SSE)

Permission: `runs.read`. A Server-Sent Events stream of new lines while the dispatch runs.

```http
GET /api/dispatches/90211/logs?stream=1
Accept: text/event-stream
```

Proposed event format:

```
event: log
id: 3:41
data: {"stepSeq":3,"lineNo":41,"ts":"2026-10-20T08:41:09.002Z","text":"Expanding package to D:\\sites\\MyProdDotNetApp"}

event: step
data: {"seq":3,"status":"completed","result":"Succeeded"}

event: end
data: {"status":"completed","result":"Succeeded"}
```

| Event | Data |
|---|---|
| `log` | One masked line. `id` is `<stepSeq>:<lineNo>` |
| `step` | A timeline record changed (step started or finished) |
| `end` | The dispatch is final. The server closes the stream |

On reconnect the browser sends `Last-Event-ID`. The server resumes after that line.

## Approvals

### GET /api/approvals?status=pending

Permission: `releases.read`. The approvals inbox.

```json
{
  "items": [
    {
      "id": 512,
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
      "instructions": "Check the change ticket before releasing to production."
    }
  ],
  "nextCursor": null
}
```

`status` values: `pending`, `approved`, `rejected`, `expired`.

### POST /api/approvals/{id}/approve

Permission: `releases.approve`, plus the approval rules: the caller is in `approverRoles` or `approverUsers`, and is not the requester unless `allowRequester`. See [../environments-and-approvals.md](../environments-and-approvals.md#5-who-can-approve).

```json
{"comment": "CAB-2291 approved. Releasing 20261020.3."}
```

Response `200 OK`:

```json
{
  "id": 512,
  "status": "approved",
  "minApprovals": 1,
  "decisions": [
    {"user": "rm.lee", "decision": "approve", "comment": "CAB-2291 approved. Releasing 20261020.3.",
     "at": "2026-10-20T09:12:44Z"}
  ]
}
```

Errors:

| Case | Response |
|---|---|
| No `releases.approve` (Developer, Viewer) | `403 forbidden` |
| Not in `approverRoles` / `approverUsers` | `403 forbidden` |
| Caller requested the run, `allowRequester: false` | `409 conflict`: `{"error":{"code":"conflict","message":"self-approval is not allowed for this environment"}}` |
| Caller already decided | `409 conflict` |
| Approval not pending | `409 conflict` |

### POST /api/approvals/{id}/reject

Same permission and rules. One reject fails the stage and the run.

```json
{"comment": "CAB-2291 not approved yet."}
```

Response `200 OK` with `"status": "rejected"`.

## Environments

### GET /api/environments

Permission: `environments.read`.

```json
{"items": [{"id": 7, "project": "platform", "name": "production", "resources": 12, "checks": 4}], "nextCursor": null}
```

### POST /api/environments

Permission: `environments.manage`.

```json
{"name": "production", "project": "platform"}
```

Response `201 Created`. Error: `409 conflict` if the name exists in the project.

### GET /api/environments/{id}/checks

Permission: `environments.read`.

```json
[
  {"id": 21, "ordinal": 1, "kind": "branch_control", "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}},
  {"id": 22, "ordinal": 2, "kind": "required_template", "config": {"repository": "platform/pipeline-templates", "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}},
  {"id": 23, "ordinal": 3, "kind": "approval", "config": {"approverRoles": ["release_manager", "admin"], "minApprovals": 1, "allowRequester": false, "timeoutMinutes": 1440, "instructions": "Check the change ticket before releasing to production."}},
  {"id": 24, "ordinal": 4, "kind": "exclusive_lock", "config": {}}
]
```

### POST /api/environments/{id}/checks

Permission: `environments.manage`. The body is the ordered list of checks; array position becomes `ordinal`.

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

Response `200 OK` with the stored list. Error: `422 unprocessable` for an unknown `kind` or an invalid `config`. Config schemas: [../environments-and-approvals.md](../environments-and-approvals.md#3-checks).

### GET /api/environments/{id}/resources

Permission: `environments.read`.

```json
{
  "items": [
    {"id": 31, "name": "web-01", "agentId": 57, "agentStatus": "online", "enabled": true, "tags": ["iis", "web"]},
    {"id": 34, "name": "web-04", "agentId": 60, "agentStatus": "offline", "enabled": true, "tags": ["iis", "web"]}
  ],
  "nextCursor": null
}
```

### PATCH /api/environments/{id}/resources/{resourceId}

Permission: `environments.manage`. Edit tags.

```json
{"tags": ["iis", "web", "eu"]}
```

Response `200 OK` with the resource.

### DELETE /api/environments/{id}/resources/{resourceId}

Permission: `environments.manage`. Removes the resource from the environment. The agent stays in its pool. Response `204 No Content`.

## Agents and pools

### GET /api/pools

Permission: `pools.read`.

```json
{"items": [{"id": 2, "name": "windows-iis-prod", "description": "IIS production hosts", "autoCreated": false, "agents": 12}], "nextCursor": null}
```

### POST /api/pools

Permission: `pools.manage`.

```json
{"name": "linux-docker-prod", "description": "Docker hosts for production"}
```

Response `201 Created`.

### GET /api/agents

Permission: `agents.read`.

```json
{
  "items": [
    {
      "id": 57,
      "pool": "windows-iis-prod",
      "name": "web-01",
      "hostname": "WEB-01",
      "os": "Windows",
      "arch": "x64",
      "version": "1.0.0",
      "status": "online",
      "enabled": true,
      "lastHeartbeatAt": "2026-10-20T09:13:10Z",
      "currentDispatchId": null,
      "capabilities": {"Agent.OS": "Windows", "powershell": "5.1"},
      "userCapabilities": {"iis": "10"},
      "environments": [{"name": "production", "tags": ["iis", "web"]}],
      "registeredAt": "2026-10-01T02:11:45Z"
    }
  ],
  "nextCursor": null
}
```

### PATCH /api/agents/{id}

Permission: `agents.manage`. Enable or disable the agent; set user capabilities.

```json
{"enabled": false, "userCapabilities": {"iis": "10", "psql": "16"}}
```

Response `200 OK` with the agent.

### DELETE /api/agents/{id}

Permission: `agents.manage`. Deletes the agent and its environment resources. Its secret stops working. Response `204 No Content`.

## Admin

### POST /api/regtokens

Permission: `regtokens.manage`. The token value is in this response only.

```json
{
  "name": "iis-prod-fleet-2026-10",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["production"],
  "autoCreate": false,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20
}
```

```json
{
  "id": 4,
  "name": "iis-prod-fleet-2026-10",
  "token": "rt_Q2h1bmt5LXJhbmRvbS12YWx1ZQ",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["production"],
  "autoCreate": false,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20,
  "uses": 0
}
```

See [../agents.md](../agents.md#registration-tokens).

### /api/connections

Permission: `connections.read` to list, `connections.manage` to write. Kinds: `github`, `gitlab`, `ms-git-repos`, `generic-git`, `registry`, `generic`.

```http
POST /api/connections
Content-Type: application/json
X-Requested-With: ci

{
  "project": "platform",
  "name": "templates-repo",
  "kind": "github",
  "url": "https://github.com/platform/pipeline-templates",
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
  "name": "templates-repo",
  "kind": "github",
  "url": "https://github.com/platform/pipeline-templates",
  "webhookUrl": "https://ci.example.internal/api/hooks/5",
  "triggerMode": "both",
  "pollIntervalSeconds": 60,
  "reportStatus": true,
  "pollState": {"lastPollAt": null, "nextPollAt": null, "lastResult": null, "lastError": null},
  "statusState": {"lastDeliveredAt": null, "failing": 0, "lastError": null}
}
```

`auth` and `webhookSecret` are encrypted at rest and never returned.

Git connection fields. They exist on `github`, `gitlab`, `ms-git-repos` and `generic-git`, not on `registry` or `generic`.

| Field | Default | Rule |
|---|---|---|
| `triggerMode` | `webhook` | `webhook`, `poll` or `both`. How pushes and pull requests reach the server ([../git-hosts.md](../git-hosts.md#2-trigger-modes)) |
| `pollIntervalSeconds` | `60` | Used in `poll` and `both`. Minimum 30. A lower value returns `400 bad_request` |
| `reportStatus` | `true`; `false` on `generic-git` | Post run statuses to the git host ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). Always `false` on `generic-git`. Setting it `true` there returns `400 bad_request` |
| `webhookSecret` | — | Write-only. Needed for deliveries in `webhook` and `both` modes. A connection without it accepts no delivery |
| `pollState` | read-only | Last and next poll, and the last poll's result and error ([../git-hosts.md](../git-hosts.md#3-polling)) |
| `statusState` | read-only | Last delivered status, the count of failing deliveries, and the last error ([../git-hosts.md](../git-hosts.md#54-delivery-through-an-outbox)) |

The `auth` token needs the scopes for the connection's mode: read for git, pull request read for polling, status write when `reportStatus` is `true` ([../git-hosts.md](../git-hosts.md#71-tokens)).

### /api/variable-groups

Permission: `secrets.read` to list, `secrets.manage` to write.

```json
{
  "project": "platform",
  "name": "docker-api-secrets",
  "variables": {
    "REGISTRY_TOKEN": {"value": "…", "isSecret": true},
    "REGISTRY_HOST": {"value": "registry.internal", "isSecret": false}
  }
}
```

In responses, secret variables appear as `{"isSecret": true}` with no value.

### /api/secure-files

Permission: `secrets.read` to list, `secrets.manage` to upload or delete. Upload is `multipart/form-data` with the file and a `name`. Responses hold metadata only (id, name, size, uploaded at). Agents fetch secure files through `SecureFileDownload@1`.

### /api/tasks

Permission: `tasks.read` to list, `tasks.import` to write. Lists built-in and plugin tasks with name, id, versions and manifest. Plugins are imported with `ci-server task import <dir|zip>`. See [../plugin-sdk.md](../plugin-sdk.md).

```json
{"items": [{"id": "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11", "name": "WebhookNotify", "versions": ["1.0.0"], "builtIn": false}], "nextCursor": null}
```

### /api/users and /api/roles

Permission: `users.read` to list, `users.manage` to write.

```json
POST /api/users
{"username": "rm.lee", "email": "rm.lee@example.internal", "displayName": "R. Lee",
 "roles": [{"role": "release_manager", "project": "platform"}]}
```

`GET /api/roles` returns the four roles and their permissions. See [../rbac.md](../rbac.md#permission-matrix).

## Webhooks

### POST /api/hooks/{connectionId}

No session, no API token, no `X-Requested-With`. The server verifies the delivery with the connection's webhook secret (constant-time compare), then runs trigger matching.

| Kind | Verification header | Rule |
|---|---|---|
| `github` | `X-Hub-Signature-256: sha256=<hex>` | HMAC-SHA256 of the raw body with the webhook secret |
| `gitlab` | `X-Gitlab-Token: <secret>` | Equal to the stored secret |
| `ms-git-repos` | `Authorization: Basic …`, or a custom header | Basic auth credentials or a shared secret configured on the connection |
| `generic-git` | HMAC signature header | HMAC-SHA256 of the raw body with the webhook secret |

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
| `202 Accepted` | Verified. Runs were created, or no trigger matched |
| `401 unauthorized` | Verification failed, the connection's `triggerMode` is `poll`, or the connection has no webhook secret. No run is created |

In `poll` mode the endpoint rejects every delivery for the connection. A connection without a webhook secret never accepts a delivery, in any mode ([../git-hosts.md](../git-hosts.md#2-trigger-modes)).

A delivery id seen in the last 10 minutes is acknowledged and ignored. See [../security.md](../security.md#webhook-verification).

## Open items

- **TBD:** run, stage and dispatch status enums (`queued`, `running`, `completed`, `waiting_approval`, … as shown are indicative).
- **TBD:** whether `{p}` and environment `{id}` accept names as well as ids (the check example posts to `/api/environments/production/checks`).
- **TBD:** default and maximum `limit`.
- **TBD:** the SSE event names (proposed above) and resume behaviour.
- **TBD:** query parameters of the non-streaming logs endpoint (by step, from line).
- **TBD:** endpoints to list and revoke registration tokens (the data model has `revoked`; proposed `GET /api/regtokens` and `POST /api/regtokens/{id}/revoke`).
- **TBD:** endpoints for API tokens and for the audit log.
- **TBD:** full CRUD shapes for connections (`auth` per kind), variable groups (pipeline linking), secure files, tasks, users and role assignment.
- **TBD:** response code for a duplicate webhook delivery, the `generic-git` signature header name, the `ms-git-repos` custom header, and the identifier `ms-git-repos` itself (O2).
- **TBD:** whether `branch` in the queue body takes `main` as well as `refs/heads/main`.
- **TBD:** a generic `500` error code.
- **TBD:** read-permission names per area (`pipelines.read`, `runs.read`, … as shown). The matrix defines `*.read` for every role.
- **TBD:** the endpoints and fields the web UI needs (A1–A13), listed in [../web-ui.md](../web-ui.md#16-api-additions-this-ui-needs).
- **TBD:** editing `statusName` after creation. It needs the pipeline edit endpoint (A6, proposed `PATCH /api/projects/{p}/pipelines/{id}`), which also returns `409 conflict` on a duplicate `statusName`.
- **TBD:** allowed characters and maximum length of `statusName`. The hosts limit the check name ([../git-hosts.md](../git-hosts.md#6-status-states-and-apis-per-host)).
- **TBD:** the exact shape of `pollState` and `statusState`: the value set of `lastResult`, and whether `pollState` is given per repository of the connection.
- **TBD:** whether `gitStatus.state` uses each host's state names or one platform-wide set.
- **TBD:** what `gitStatus` shows for a run that does not own its commit's status ([../git-hosts.md](../git-hosts.md#53-one-status-when-several-runs-share-a-commit)).
