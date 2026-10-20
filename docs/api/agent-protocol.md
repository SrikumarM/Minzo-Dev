# Agent protocol (v1)

> Status: design specification (Phase A). Not implemented yet.

This document defines the HTTPS protocol between `ci-agent` and `ci-server`: registration, heartbeat, the long-poll job claim, the JobMessage, timeline and log upload, variables, completion, artifacts, task bundles, externals and the git proxy. The agent only makes outbound calls (ADR 0001).

Related: [../agents.md](../agents.md), [rest.md](rest.md), [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md), [../logging-commands.md](../logging-commands.md), [../security.md](../security.md).

## Contents

- [Overview](#overview)
- [Authentication](#authentication)
- [POST /register](#post-register)
- [POST /heartbeat](#post-heartbeat)
- [GET /jobs/next (long-poll)](#get-jobsnext-long-poll)
- [JobMessage](#jobmessage)
- [POST /dispatches/{id}/timeline](#post-dispatchesidtimeline)
- [POST /dispatches/{id}/logs](#post-dispatchesidlogs)
- [POST /dispatches/{id}/variables](#post-dispatchesidvariables)
- [POST /dispatches/{id}/complete](#post-dispatchesidcomplete)
- [Artifacts: presign and commit](#artifacts-presign-and-commit)
- [GET /tasks/{id}/{version}.zip](#get-tasksidversionzip)
- [GET /externals/{name}](#get-externalsname)
- [Git smart-HTTP proxy](#git-smart-http-proxy)
- [Cancel and timeout](#cancel-and-timeout)
- [Errors, retries and back-off](#errors-retries-and-back-off)
- [Open items](#open-items)

## Overview

- Base path: `https://ci.example.internal/api/agent/v1`
- Protocol version: `v1`. It appears in the path and in every JobMessage (`"protocol": "v1"`). The DTOs live in `internal/protocol/`.
- JSON over HTTPS. The agent refuses `http://` unless `--insecure-dev` is set.
- Error bodies use the REST format: `{"error": {"code": "…", "message": "…"}}`. See [rest.md](rest.md#errors).

```
POST /register        {token, name, pool, environments:[{name,tags[]}], os, arch, version, capabilities}
                   →  {agentId, secret, heartbeatSeconds:10, pollWaitSeconds:30}
POST /heartbeat       {status, dispatchId?, capabilities?}  →  {cancel:[dispatchId], drain:bool}
GET  /jobs/next?wait=30                                     →  204 | JobMessage
POST /dispatches/{id}/timeline   [{seq,name,status,result,startedAt,finishedAt,issues}]
POST /dispatches/{id}/logs       {stepSeq, fromLine, lines:[{ts,text}]}   (idempotent by line_no)
POST /dispatches/{id}/variables  [{name,value,isSecret,isOutput,stepName}]
POST /dispatches/{id}/complete   {result, outputs}
POST /artifacts/presign          {dispatchId, op:"put"|"get", artifact, runId?} → {url, headers, sha256?}
POST /artifacts/commit           {dispatchId, artifact, sha256, size}
GET  /tasks/{id}/{version}.zip
GET  /externals/{name}           node24-linux-x64.tar.gz, node24-win-x64.zip, mingit-x64.zip
*    /git/{dispatchId}/{alias}.git/...   smart-HTTP (upload-pack only), job-token auth
```

## Authentication

| Endpoint | `Authorization` | `X-Job-Token` |
|---|---|---|
| `POST /register` | none; the registration token is in the body | no |
| `POST /heartbeat`, `GET /jobs/next` | `Bearer <agentSecret>` | no |
| `POST /dispatches/{id}/*` | `Bearer <agentSecret>` | yes |
| `POST /artifacts/presign`, `POST /artifacts/commit` | `Bearer <agentSecret>` | yes |
| `GET /tasks/…`, `GET /externals/…` | `Bearer <agentSecret>` | no |
| `* /git/{dispatchId}/…` | `bearer <jobToken>` (git `http.extraheader`) | no |

The **job token** (`jt_…`) arrives in the JobMessage. It is valid only for that dispatch, its pinned SHAs and its artifacts. It expires at `timeout_at + cancelTimeout` and is revoked when the dispatch completes. A dispatch id in the path that does not match the token's dispatch is refused.

## POST /register

Called once by `ci-agent configure`. See [../agents.md](../agents.md#auto-registration-flow).

```json
{
  "token": "rt_Q2h1bmt5LXJhbmRvbS12YWx1ZQ",
  "name": "web-01",
  "pool": "windows-iis-prod",
  "environments": [{"name": "production", "tags": ["iis", "web"]}],
  "os": "Windows",
  "arch": "x64",
  "version": "1.0.0",
  "capabilities": {"Agent.OS": "Windows", "powershell": "5.1", "git": "2.46.0"}
}
```

Response `200 OK`:

```json
{"agentId": 57, "secret": "…", "heartbeatSeconds": 10, "pollWaitSeconds": 30}
```

Server checks: the token hash matches; the token is not revoked or expired; `uses < max_uses`; the pool is in `allowed_pools` (or is created when `auto_create`); every environment is in `allowed_environments`. On success, `uses` goes up by one.

| Error | When |
|---|---|
| `401 unauthorized` | Unknown, revoked, expired or used-up token |
| `403 forbidden` | Pool or environment outside the token's scope |
| `404 not_found` | Pool does not exist and the token has no `auto_create` |

Registering again with the same name rotates the secret and keeps `agentId`, when the token allows it.

## POST /heartbeat

Every `heartbeatSeconds` (10 s).

```json
{"status": "busy", "dispatchId": 90211}
```

`capabilities` is included only when they changed since the last call.

Response `200 OK`:

```json
{"cancel": [90211], "drain": false}
```

| Field | Meaning |
|---|---|
| `cancel` | Dispatches the agent must stop now: run canceled, or `timeout_at` passed |
| `drain` | `true`: finish the current job, then stop claiming new ones |

The server updates `last_heartbeat_at`. Without a heartbeat for 45 s (`CI_HEARTBEAT_TIMEOUT`) the watchdog marks the agent `offline` and fails its running dispatches with `AgentLost`.

## GET /jobs/next (long-poll)

```http
GET /api/agent/v1/jobs/next?wait=30
Authorization: Bearer <agentSecret>
```

| Response | Meaning |
|---|---|
| `204 No Content` | No work within `wait` seconds. Poll again at once |
| `200 OK` + JobMessage | A dispatch was claimed for this agent |

Rules:

- **One job at a time.** The agent polls only when idle.
- **Atomic claim.** The server claims in one transaction with `FOR UPDATE SKIP LOCKED`. Two agents can never claim the same dispatch, and server replicas never block each other.
- **Matching.** A dispatch is offered to an agent when it is queued, its pool is the agent's pool, it is either unpinned (`agent_id` null) or pinned to this agent, its demands are met by the agent's capabilities, and the agent is enabled.
- **On claim** the server records `agent_id`, `claimed_at`, the job token hash and `timeout_at`.
- **Client timeout.** Set the HTTP client timeout above `wait`, for example `wait + 10 s`.

Illustrative claim query:

```sql
with next as (
  select id from dispatches
   where status = 'queued'
     and pool_id = $1
     and (agent_id is null or agent_id = $2)
     -- demands are matched against the agent's capabilities by the dispatcher
   order by id
   for update skip locked
   limit 1)
update dispatches d
   set status = 'running', agent_id = $2, claimed_at = now(),
       job_token_hash = $3, timeout_at = now() + make_interval(mins => $4)
  from next
 where d.id = next.id
returning d.*;
```

## JobMessage

Everything the agent needs to run one dispatch:

```json
{
  "protocol": "v1",
  "dispatchId": 90211,
  "jobToken": "jt_…",
  "timeoutInMinutes": 60, "cancelTimeoutInMinutes": 5,
  "run": {"id": 1234, "buildNumber": "20261020.3", "isRedeploy": false, "reason": "IndividualCI"},
  "job": {"name": "DeployIIS", "kind": "deployment", "hooks": ["deploy"],
          "strategy": "rolling", "cycle": "Iteration",
          "environment": {"name": "production", "resourceName": "web-01"}},
  "variables": {"Build.BuildId": "1234", "Build.SourceVersion": "9f1c…", "appName": "MyProdDotNetApp"},
  "secrets": {"DbPassword": "…"},
  "repositories": [{"alias": "templates", "url": "https://ci.example.internal/api/agent/v1/git/90211/templates.git",
                    "sha": "a41d…", "ref": "refs/heads/main", "name": "company-pipeline-templates"}],
  "artifacts": [{"name": "drop", "runId": 1234}],
  "container": null, "services": {},
  "connections": {},
  "steps": [
    {"seq": 1, "kind": "checkout", "alias": "templates", "path": "templates"},
    {"seq": 2, "kind": "task", "task": {"name": "DownloadArtifact", "version": "1.0.0", "handler": "native"},
     "inputs": {"source": "current", "artifact": "drop"}, "condition": "succeeded()"},
    {"seq": 3, "kind": "task", "task": {"name": "PowerShell", "version": "1.0.0", "handler": "native"},
     "displayName": "Deploy to IIS", "inputs": {"targetType": "filePath", "filePath": "…"},
     "env": {}, "condition": "succeeded()", "continueOnError": false,
     "timeoutInMinutes": 0, "retryCountOnTaskFailure": 0}
  ]
}
```

### Fields

| Field | Type | Meaning |
|---|---|---|
| `protocol` | string | Always `v1` for this version |
| `dispatchId` | int | Id used in every job-scoped call |
| `jobToken` | string | `jt_…`. Send as `X-Job-Token`; use for the git proxy |
| `timeoutInMinutes` | int | Job timeout. The server sets `timeout_at` from it |
| `cancelTimeoutInMinutes` | int | Grace after a cancel before the server force-fails the dispatch |
| `run.id` | int | Run id (`Build.BuildId`) |
| `run.buildNumber` | string | `Build.BuildNumber` |
| `run.isRedeploy` | bool | `true` for a redeploy run |
| `run.reason` | string | `Build.Reason`: `Manual`, `IndividualCI`, `BatchedCI`, `Schedule`, `PullRequest`, `ResourceTrigger`, `Redeploy` |
| `job.name` | string | Job or deployment name |
| `job.kind` | string | `job` or `deployment` |
| `job.hooks` | string[] | Deployment hooks this dispatch runs, in order |
| `job.strategy` | string | `runOnce` or `rolling` (`Strategy.Name`) |
| `job.cycle` | string | `Strategy.CycleName`: `PreIteration`, `Iteration`, `PostIteration` |
| `job.environment` | object | `name` and, for VM deployments, `resourceName` |
| `variables` | map | Non-secret variables, already merged per scope |
| `secrets` | map | Only the secrets this job references. Never logged; added to the masker at once |
| `repositories[]` | array | One entry per repository the job may check out: `alias`, proxy `url`, pinned `sha`, `ref`, `name` |
| `artifacts[]` | array | Artifacts the job may download: `name`, `runId`. On a redeploy, `runId` is the source run |
| `container` | object or null | Job container spec, for container jobs |
| `services` | map | Service containers by alias |
| `connections` | map | Resolved connection details the job's tasks use |
| `steps[]` | array | Steps in order, see below |

Step fields:

| Field | Steps | Meaning |
|---|---|---|
| `seq` | all | Position; also the timeline record key and `stepSeq` for logs |
| `kind` | all | `checkout` or `task` |
| `alias`, `path` | checkout | Repository alias and target path (relative to `Pipeline.Workspace`) |
| `task.name`, `task.version` | task | Exact pinned version, for example `1.0.0` |
| `task.handler` | task | `native`, `node`, `pwsh`, `powershell` or `process` |
| `inputs` | task | Input values; `$(var)` macros are expanded by the agent before the step runs |
| `displayName` | all | Name shown in the timeline |
| `env` | task | The step's explicit `env:` map |
| `condition` | all | Runtime expression; evaluated by the agent with `Agent.JobStatus` |
| `continueOnError` | all | A failure gives `SucceededWithIssues` |
| `timeoutInMinutes` | all | `0` means no step timeout beyond the job's |
| `retryCountOnTaskFailure` | task | Retries on failure |

### Step kinds

There are exactly two step kinds:

- `checkout`: fetch a pinned SHA through the git proxy. See [Git smart-HTTP proxy](#git-smart-http-proxy).
- `task`: run a task with a handler.

Every YAML shorthand (`script`, `bash`, `pwsh`, `powershell`, `publish`, `download`) has already been compiled to a task (ADR 0008). Step templates have been expanded. Server tasks (`ManualValidation@1`, `Delay@1`, and `InvokeREST@1` in `pool: server`) run on the server and never reach an agent.

## POST /dispatches/{id}/timeline

Reports step state. Each record is keyed by `seq`; sending a record again replaces it.

```json
[
  {"seq": 3, "name": "Deploy to IIS", "status": "completed", "result": "Failed",
   "startedAt": "2026-10-20T08:41:02Z", "finishedAt": "2026-10-20T08:41:40Z",
   "issues": [{"type": "error", "message": "Site 'MyProdDotNetApp' not found",
               "sourcePath": "scripts/windows/iis-standard-deploy.ps1", "lineNumber": 11}]}
]
```

Response: `204 No Content`. `issues` come from `##ci[task.logissue …]`. See [../logging-commands.md](../logging-commands.md).

## POST /dispatches/{id}/logs

Uploads a batch of lines for one step.

```json
{
  "stepSeq": 3,
  "fromLine": 41,
  "lines": [
    {"ts": "2026-10-20T08:41:09.002Z", "text": "Expanding package to D:\\sites\\MyProdDotNetApp"},
    {"ts": "2026-10-20T08:41:09.115Z", "text": "Connection string: Password=***"}
  ]
}
```

Response: `204 No Content`.

**Idempotency.** Line `i` of the batch is stored as `line_no = fromLine + i`. The primary key is `(dispatch_id, step_seq, line_no)` and a line that already exists is not inserted again. A batch that is resent after a timeout therefore creates no duplicates. The agent must never send different text for a line number it has already sent.

**Batching.** The agent sends every 1 s or every 200 lines, whichever comes first. If the server is unreachable the backlog spills to disk and is sent later, in order.

**Masking.** The agent masks before sending. The server masks again before insert. See [../security.md](../security.md#secret-handling-end-to-end).

## POST /dispatches/{id}/variables

Reports variables set with `##ci[task.setvariable …]`.

```json
[
  {"name": "packageName", "value": "MyProdDotNetApp.zip", "isSecret": false, "isOutput": true, "stepName": "meta"},
  {"name": "sessionKey", "value": "…", "isSecret": true, "isOutput": false, "stepName": "login"}
]
```

Response: `204 No Content`.

- Output variables become `dependencies.<job>.outputs['<stepName>.<name>']` and `stageDependencies.<stage>.<job>.outputs['<stepName>.<name>']`.
- Secret values are stored encrypted in `run_variables` and added to the server-side scrubber.

## POST /dispatches/{id}/complete

```json
{"result": "Succeeded", "outputs": {"meta.packageName": "MyProdDotNetApp.zip"}}
```

`result`: `Succeeded`, `SucceededWithIssues`, `Failed` or `Canceled`.

Response: `204 No Content`. The server records the result, revokes the job token, and notifies the scheduler. For a VM deployment this is the input to the halt rule. See [../deployment-strategies.md](../deployment-strategies.md#6-the-halt-rule).

## Artifacts: presign and commit

Publish:

1. `POST /artifacts/presign` `{"dispatchId": 90207, "op": "put", "artifact": "drop"}` returns `{url, headers}`.
2. The agent sends the `.tar.gz` with `PUT` to `url`, with `headers`.
3. `POST /artifacts/commit` `{"dispatchId": 90207, "artifact": "drop", "sha256": "5f1c0d…e9", "size": 48213377}` returns `201 Created`. The server checks the size with `HeadObject` and inserts the row.

Download:

1. `POST /artifacts/presign` `{"dispatchId": 90211, "op": "get", "artifact": "drop", "runId": 1234}` returns `{url, headers, sha256}`.
2. The agent sends a `GET` to `url`, checks the sha256, then extracts to `$(Pipeline.Workspace)/drop`.

A second commit of the same (run, artifact) returns `409 conflict`. Sequence diagrams: [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#publish).

## GET /tasks/{id}/{version}.zip

Downloads a plugin task bundle. `{id}` is the task's UUID from `task.yaml`; `{version}` is the exact version pinned in the plan.

```http
GET /api/agent/v1/tasks/7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11/1.0.0.zip
```

The agent caches it at `_work/_tasks/<name>_<id>/<version>` and does not download it again. Native tasks are built into the agent and need no bundle. See [../plugin-sdk.md](../plugin-sdk.md).

## GET /externals/{name}

Downloads a runtime the agent needs: `mingit-x64.zip` in v1; `node24-linux-x64.tar.gz` and `node24-win-x64.zip` once plugin tasks exist (post-v1). The agent fetches missing ones at startup.

## Git smart-HTTP proxy

Agents never hold git credentials (ADR 0002). They fetch through the server, which serves its bare mirrors with `git http-backend`.

URL: `/api/agent/v1/git/{dispatchId}/{alias}.git/…`, as given in `repositories[].url`.

Rules:

- **upload-pack only.** `GET …/info/refs?service=git-upload-pack` and `POST …/git-upload-pack` are served. Any `receive-pack` request is refused with `403`.
- **Pinned SHAs only.** Only SHAs pinned in the run (`repositories[].sha`) can be fetched. A request for another object is refused.
- **Job-token auth.** The job token goes in `AUTHORIZATION: bearer <jobToken>` through `http.extraheader`. The `{dispatchId}` in the path must match the token.
- **Expiry.** The token stops working at `timeout_at + cancelTimeout` or at complete. `persistCredentials` writes the header into `.git/config`, but the token expires anyway.

Agent side:

```bash
git init <path>                     # or reuse the existing repo
git -c http.extraheader="AUTHORIZATION: bearer <jobToken>" \
    fetch --depth=<fetchDepth> <proxyUrl> <sha>
git checkout --force <sha>
```

`fetchTags`, `fetchFilter`, sparse checkout and `clean` map to the matching git flags. Submodules are rewritten to the proxy with `url.<proxy>/sub/<name>.git.insteadOf`; this works only when the submodule lives on a configured connection.

## Cancel and timeout

```mermaid
sequenceDiagram
    participant S as ci-server
    participant A as ci-agent
    participant P as Step process tree
    Note over S: run canceled, or timeout_at passed
    A->>S: POST /heartbeat {status:"busy", dispatchId:90211}
    S-->>A: {cancel:[90211], drain:false}
    A->>P: Linux: SIGTERM to process group, SIGKILL after 5 s<br/>Windows: close Job Object (kill-on-close)
    A->>S: POST /dispatches/90211/timeline (step canceled)
    A->>S: POST /dispatches/90211/complete {result:"Canceled"}
    Note over S: no complete within cancelTimeoutInMinutes → force-fail
```

## Errors, retries and back-off

| Call | Network error or `5xx` | Other errors |
|---|---|---|
| `register` | Retry with back-off | `401` / `403` / `404`: stop, print the error, exit non-zero |
| `heartbeat` | Retry at the next interval. After 3 failures in a row, log a warning and keep trying. The job keeps running | `401`: the secret was rejected. See below |
| `jobs/next` | Back off from 1 s up to 60 s, with jitter | `204` is not an error: poll again at once |
| `timeline`, `logs`, `variables` | Retry with back-off. Logs spill to disk. All three are safe to resend | `401` on the job token: the dispatch is over. Stop the job |
| `complete` | Retry until accepted | `401` on the job token: the server has already finalised the dispatch |
| `presign`, `commit` | Retry with back-off | `409` on commit: duplicate artifact, the step fails |
| git proxy | git's own retry; the step fails after it | `403`: SHA not pinned, or push attempted |

The server decides whether an agent is lost. The agent never abandons a running job only because heartbeats fail.

## Open items

- **TBD:** heartbeat `status` values (`idle`, `busy` shown here).
- **TBD:** behaviour when a claim response is lost in transit (the dispatch is claimed but the agent never got it). Proposed: the next heartbeat without `dispatchId` lets the server requeue or fail it.
- **TBD:** whether `complete` is idempotent on the server.
- **TBD:** the agent's behaviour on `401` for its own secret (proposed: stop polling and log "re-run configure").
- **TBD:** the first line number in a log batch (`0` or `1`).
- **TBD:** how steps map to `job.hooks` when a lifecycle dispatch runs several hooks (for example a `hook` field per step).
- **TBD:** checkout option fields on `checkout` steps, and the step `name` and `target` fields.
- **TBD:** the shapes of `container`, `services` and `connections`.
- **TBD:** the shape of `outputs` in `complete`.
- **TBD:** protocol negotiation when a server and an agent differ in version (`/v2` alongside `/v1`).
- **TBD:** whether `/tasks` downloads also need `X-Job-Token`.
- **TBD:** the response code of `register` for a name conflict when re-registration is not allowed.
