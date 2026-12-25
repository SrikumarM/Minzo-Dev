# Agent protocol (v1)

> Status: implemented in v1. Every route below is served except the externals download, which is post-v1 (TD-101). The task bundle download is implemented after v1 (2026-10-29), with plugin tasks (ADR 0029). Container jobs, and with them the job message's `container`, `services` and `targets` and the step fields `target` and `initContainers`, are implemented after v1 (2026-10-29), in ADR 0030.

This document defines the HTTPS protocol between `minzo-client` and `minzo-server`: registration, heartbeat, the long-poll job claim, the JobMessage, timeline and log upload, variables, completion, artifacts, task bundles, externals and the git proxy. The agent only makes outbound calls (ADR 0001).

Related: [../agents.md](../agents.md), [rest.md](rest.md), [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md), [../logging-commands.md](../logging-commands.md), [../security.md](../security.md), ADR 0013.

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
- [POST /dispatches/{id}/secure-file](#post-dispatchesidsecure-file)
- [POST /dispatches/{id}/tests](#post-dispatchesidtests)
- [Job report answers](#job-report-answers)
- [POST /dispatches/{id}/complete](#post-dispatchesidcomplete)
- [Artifacts: presign and commit](#artifacts-presign-and-commit)
- [Cache: restore, save and commit](#cache-restore-save-and-commit)
- [GET /tasks/{id}/{version}.zip](#get-tasksidversionzip)
- [GET /externals/{name} (post-v1)](#get-externalsname-post-v1)
- [Git smart-HTTP proxy](#git-smart-http-proxy)
- [Cancel and timeout](#cancel-and-timeout)
- [Errors, retries and back-off](#errors-retries-and-back-off)
- [Open items](#open-items)

## Overview

- Base path: `https://ci.example.internal/api/agent/v1`
- Protocol version: `v1`. It appears in the path and in every JobMessage (`"protocol": "v1"`). The DTOs live in `internal/protocol/`.
- JSON over HTTPS. The agent refuses `http://` unless `--insecure-dev` is set. Request bodies are at most 1 MiB, and unknown fields are rejected with `400 bad_request`.
- Error bodies use the REST format: `{"error": {"code": "…", "message": "…"}}`. See [rest.md](rest.md#errors).

```
POST /register        {token, name, pool, environments:[{name,tags[]}], tags[], os, arch, version, publicKey, sealKey?, capabilities}
                   →  {agentId, poolId, heartbeatSeconds:10, pollWaitSeconds:30, brand?}
POST /token           {agentId, iat, exp, signature}        →  {token, expiresAt}
POST /key             {publicKey}                           →  204   (legacy agents, once)
POST /seal-key        {sealKey}                             →  204 | 409   (agents registered without a seal key)
POST /heartbeat       {status, dispatchId?, capabilities?, version?, updateVersion?, updateStatus?, updateError?}
                   →  {cancel:[dispatchId], drain:bool, update?}
GET  /jobs/next?wait=30                                     →  204 | JobMessage
POST /dispatches/{id}/timeline   [{seq,name,kind?,inputs?,status,result,startedAt,finishedAt,issues}]
POST /dispatches/{id}/logs       {stepSeq, fromLine, lines:[{ts,text}]}   (idempotent by line_no)
POST /dispatches/{id}/variables  [{name,value,isSecret,isOutput,stepName}]
POST /dispatches/{id}/secure-file  {secureFile}             →  {name, content}
POST /dispatches/{id}/tests      {key, stepSeq, run | coverage}  →  204
POST /dispatches/{id}/complete   {result, outputs, issues}  →  204
POST /artifacts/presign          {dispatchId, op:"put"|"get", artifact, file?, size?, runId?} → {url, contentType?, sha256?, size?}
POST /artifacts/commit           {dispatchId, artifact, file?, sha256, size, properties?}  →  201 | 200
POST /artifacts/resolve          {dispatchId, buildType, …ArtifactDownload@1 inputs} → {runId, buildNumber, artifacts}
POST /cache/restore              {dispatchId, key, restoreKeys?}  →  {url?, key?, size?, exact?}
POST /cache/save                 {dispatchId, key, size}  →  {url?}
POST /cache/commit               {dispatchId, key, size}  →  201 | 200
GET  /tasks/{id}/{version}.zip
GET  /externals/{name}                                      (post-v1)
*    /git/{dispatchId}/{alias}.git/...   smart-HTTP (upload-pack only), job-token auth
```

## Authentication

New agents authenticate with an Ed25519 key (ADR 0033).
`configure` sends the base64 public key at registration and stores the private key in `agent.key`.
Before other calls the agent posts a signed `{agentId,iat,exp}` assertion to `POST /token`; `exp`
is at most five minutes after `iat`. The server rejects expired, future or replayed assertions and
returns a one-hour `mza_` bearer token. An existing `mzs_` agent uses `POST /key` once to install
its public key; the server then deletes the legacy secret.

Every heartbeat includes the running agent version. Its reply may include
`update: {version,url,sha256}` for a dashboard-requested same-server update, sent to an idle agent whose version differs from the requested one. **The offered update is the version the agent was asked for, not the newest the server holds**, so it may be a downgrade (ADR 0058); without a version named, it is the server's default version, or the newest when none is set, and the request is refused for an agent that is not older than that (ADR 0034).

| Endpoint | `Authorization` | `X-Job-Token` |
|---|---|---|
| `POST /register` | none; the registration token is in the body | no |
| `POST /token` | none; body contains the signed assertion | no |
| `POST /key` | legacy `Bearer mzs_…`; one-time migration only | no |
| `POST /seal-key` | `Bearer <agentAccess>` (or a legacy secret) | no |
| `POST /heartbeat`, `GET /jobs/next` | `Bearer <agentAccess>` | no |
| `POST /dispatches/{id}/*` | `Bearer <agentAccess>` | yes |
| `POST /artifacts/presign`, `POST /artifacts/commit`, `POST /artifacts/resolve` | `Bearer <agentAccess>` | yes |
| `POST /cache/restore`, `POST /cache/save`, `POST /cache/commit` | `Bearer <agentAccess>` | yes |
| `GET /tasks/…` | `Bearer <agentAccess>` | no |
| `GET /externals/…` (post-v1) | `Bearer <agentAccess>` | no |
| `* /git/{dispatchId}/…` | `bearer <jobToken>` (git `http.extraheader`) | no |

Bearer credentials use a prefix followed by 43 base64url characters (32 random bytes). The server stores only their SHA-256. The persistent agent credential is instead an Ed25519 private key whose public half is stored by the server.

| Credential | Prefix | Issued |
|---|---|---|
| Registration token | `mz_` | By an admin, `POST /api/regtokens` |
| Agent access | `mza_` | At `/token`, valid for one hour |
| Legacy agent secret | `mzs_` | Earlier installs only; exchanged once at `/key` |
| Job token | `mzj_` | At claim, in the JobMessage |

The agent API reads only the `Authorization` header after token exchange. It ignores cookies, needs no `X-Requested-With`, and RBAC does not apply. It accepts only an agent access token (or a legacy secret on `/key`): an API token (`mzt_…`), a session cookie or a missing header gets `401 unauthorized`. The user API (`/api/*`) refuses agent credentials in the same way.

The **job token** (`mzj_…`) arrives in the JobMessage. It is accepted only for that dispatch, from the agent that claimed it, while the dispatch is running. Completing the dispatch, or the server failing it, clears it. At the latest that happens at `timeout_at` plus the cancel grace, when the watchdog fails the dispatch with `TimedOut`. A dispatch id in the path that does not match the token's dispatch is refused. Since M6 it also opens the git proxy for the commits its run pinned; from M9 it covers the run's artifacts.

A `401` carries one of two codes, and the agent treats them differently:

| `code` | Meaning | Agent |
|---|---|---|
| `unauthorized` | The agent's access or signed assertion was refused: the agent was deleted, or re-registered with a new key | Stops, logs "run minzo-client configure again", exits with code 3 |
| `job_token_invalid` | The job token is not valid for a running dispatch of this agent | Drops the job and goes on |

## POST /register

Called once by `minzo-client configure`, and again on each re-registration. See [../agents.md](../agents.md#auto-registration-flow).

```json
{
  "token": "mz_70f5zTjgd-TqlY4H8FU_5Pqg4ra37l5bKG6R5XsXPKg",
  "name": "web-01",
  "pool": "windows-iis-prod",
  "environments": [{"name": "production", "tags": ["iis", "web"]}],
  "tags": [],
  "os": "Windows",
  "arch": "X64",
  "version": "1.0.0",
  "publicKey": "base64-raw-Ed25519-public-key",
  "sealKey": "base64-raw-X25519-public-key",
  "capabilities": {"Agent.Name": "web-01", "Agent.OS": "Windows", "Agent.OSArchitecture": "X64",
                   "Agent.Version": "1.0.0", "Agent.ComputerName": "WEB-01", "Agent.Tags": "iis,web",
                   "powershell": "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe"}
}
```

- `name`: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`. Unique in the pool, ignoring case.
- `pool`: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. The pool is found without regard to case, and the agent joins it under its stored spelling.
- `environments[].name`: a bare environment name, or `project/environment`. Tags are trimmed; empty tags and repeats (ignoring case) are dropped. Here and in `tags`, a tag that is `none`, starts with `!` or contains `,` or `$(` is `400 bad_request`.
- `tags`: optional tags of the agent itself. The server adds the tags of every requested environment to them, and `resourceType: pool` deployments select the agent by the result. `configure` sends `tags` only when it names no environment, so a server older than this field refuses (`400`) only `--tags` without `--environment`.
- The server shows `capabilities["Agent.ComputerName"]` as the agent's host name.
- `sealKey`: optional. The agent's X25519 public key, 32 bytes in base64 without padding, to which the server seals the secrets of its claims ([Sealed secrets](#sealed-secrets)). A key of another length, or a low-order point, is `400 bad_request`. A registration without it clears the key an earlier registration of the name left. `configure` sends it; a server older than this field refuses it with `400` (unknown field) before it spends a token use, and `configure` then registers again without it.

Response `200 OK`:

```json
{"agentId": 57, "poolId": 9, "heartbeatSeconds": 10, "pollWaitSeconds": 30, "brand": "Minzo Dev"}
```

`brand` is the active branding's application name, which `configure` stores and `service install` puts in the service's display name; it is left out when the server cannot read it, and an older server never sends it.

The response contains no persistent bearer secret: it also has a `secret` field, which is empty for a request with a `publicKey` and holds the legacy `mzs_` secret for an older agent that sends none. The server checks, in one transaction:

1. The token row, locked so concurrent registrations count its uses exactly: the hash matches, it is not revoked or expired, and `uses < maxUses` when a limit is set.
2. The pool is in `allowedPools`. A missing pool is created when the token has `autoCreate`.
3. Each environment resolves among `allowedEnvironments`. A qualified name must be listed as written. A bare name must match exactly one entry. The environment must exist; registration never creates one.
4. The agent is created, or taken over by name (below). It is created offline, and enabled unless the token has `startDisabled`.
5. Its resources become the requested environments, named after the agent, with their tags. An environment that has the agent's pool as a resource gets none: the agent is there through its pool. A resource name is unique in its environment, ignoring case. The agent's own tags are replaced, so a registration without tags clears them.
6. `uses` goes up by one, and the audit log gets `agent.register` or `agent.reregister` (and `pool.create` when the pool was created). The rows hold the agent's tags, the token's id and name and the client address, never the token, and `sealKeyFingerprint` (16 hex digits of the seal key's SHA-256) when a `sealKey` was sent.

| Error | When |
|---|---|
| `400 bad_request` | A field breaks its rule, or a bare environment name matches several of the token's environments ("qualify it as project/name") |
| `401 unauthorized` | Unknown, revoked, expired or used-up token |
| `403 forbidden` | Pool or environment outside the token's scope |
| `404 not_found` | The pool does not exist and the token has no `autoCreate`, or the environment does not exist |
| `409 conflict` | The environment already has a resource with this name (an agent of the same name in another pool) |

A refused registration is logged as a warning with the name, pool and client address, never the token.

**Re-registration.** Registering a name that already exists in the pool takes over that agent. A valid token that allows the pool is enough. The agent keeps its id and gets a new public key; assertions from the old key and its access token stop working at once. Its environment memberships become the requested ones, its reported capabilities are replaced and its user capabilities kept. A dispatch it was running fails with `AgentLost`. It is offline until its next heartbeat. It is never enabled this way: an agent an admin disabled stays disabled, and a `startDisabled` token disables it. Each re-registration spends one token use.

## POST /seal-key

Called by an agent registered without a seal key, at every start once it has one in `seal.key`:

```json
{"sealKey": "base64-raw-X25519-public-key"}
```

| Answer | When |
|---|---|
| `204 No Content` | The agent had no seal key and this one is stored, or it already has this one. Only the first is audited, as `agent.sealkey.set` with `sealKeyFingerprint` and the client address |
| `400 bad_request` | The key is not 32 bytes of base64 without padding, or is a low-order point |
| `409 conflict` | The agent already has another seal key. Only a registration replaces it, so whoever holds the agent's bearer cannot point the sealed secrets at a key of their own. Run `configure` again |

A server older than seal keys answers `404`; the agent then runs on, and that server sends its secrets in plain.

## POST /heartbeat

Every `heartbeatSeconds` (10 s).

```json
{"status": "busy", "dispatchId": 90211, "version": "1.0.0"}
```

| Field | Meaning |
|---|---|
| `status` | `idle` or `busy`. Any other value is `400 bad_request` |
| `dispatchId` | The dispatch the agent runs, with `busy` |
| `capabilities` | The agent's capabilities. Sent with every heartbeat until one carrying them is accepted, so after each start. They replace the stored reported capabilities |
| `version` | The running agent version, used to finish or offer a requested update |
| `updateVersion`, `updateStatus`, `updateError` | A failed update: the offered version, `failed` and the error, sent until a heartbeat is accepted. A successful update shows as the new `version`. The server also takes `done`; any other `updateStatus`, one without an `updateVersion` of at most 100 bytes, or an `updateError` over 2,000 bytes is `400 bad_request` |

Response `200 OK`:

```json
{"cancel": [90211], "drain": false, "update": {"version": "1.0.1", "url": "/download/minzo-client-windows-amd64.exe", "sha256": "…"}}
```

| Field | Meaning |
|---|---|
| `cancel` | Dispatches the agent must stop now, or not start: running dispatches of this agent with a cancel request or past `timeout_at`, and the named `dispatchId` when it no longer runs on this agent (the server finished, requeued or failed it meanwhile). Empty list when there are none |
| `drain` | `true` while the agent is disabled: finish the current job, then stop claiming new ones |
| `update` | Present after a dashboard update request when this idle agent does not run the version it was asked for. The version offered is the requested one, which may be older than the agent's. The URL is same-server, carries that version in its file name, and the checksum must match before replacement; a redirect is refused |

The server, in one transaction:

- sets `last_heartbeat_at` and marks the agent online; an offline agent is online again
- marks the named dispatch **started** when it is running on this agent, and lists it in `cancel` when it is not
- handles a claim the agent no longer reports (below)
- answers the `cancel` list and `drain`

A disabled agent still heartbeats and gets `200`. A deleted agent, an old access token after re-registration, or an assertion from the replaced key gets `401 unauthorized`.

**Started rule.** A dispatch is started when a heartbeat naming it is accepted, or when it is completed. The agent runs nothing on a claimed dispatch before such a heartbeat is accepted, and drops the dispatch without running it when that heartbeat lists it in `cancel`: the server failed or requeued it while the agent could not reach it, for example after the watchdog marked the agent offline.

**Lost claim.** A heartbeat that does not name a running dispatch of this agent, sent when that dispatch is more than 30 s old:

- requeues it when it was never started: the claim response was lost, so no work ran. It goes back to the queue, still pinned if it was pinned, and gets a new job token at its next claim. Since M7 a dispatch that was never started ends `Canceled` instead, with a warning, when it or its run has a cancel request, so no agent claims a canceled run's work again. Since M8 a claim that was already requeued 3 times fails with `AgentLost` and `the job was claimed 4 times and never started`, so a job message that crashes agents stops cycling through the pool.
- fails it with `AgentLost` when it was started more than 30 s before, so the server never runs it twice.

Without a heartbeat for 45 s (`MZ_HEARTBEAT_TIMEOUT`) the watchdog marks the agent `offline` and fails its running dispatches with `AgentLost`. See [../agents.md](../agents.md#heartbeat-long-poll-and-the-watchdog).

## GET /jobs/next (long-poll)

```http
GET /api/agent/v1/jobs/next?wait=30
Authorization: Bearer <agentAccess>
```

`wait` is 1 to 30 seconds, default 30. A larger or smaller number is clamped; a value that is not a number means 30.

| Response | Meaning |
|---|---|
| `204 No Content` | No work within `wait` seconds, or the server is shutting down. Poll again at once |
| `200 OK` + JobMessage | A dispatch was claimed for this agent. `Cache-Control: no-store` |

Rules:

- **One job at a time.** The agent polls only when idle. The server allows one running dispatch per agent; an agent that holds one gets no other.
- **Matching.** A dispatch is offered to an agent when it is queued, its pool is the agent's pool, it is unpinned or pinned to this agent, its demands are met by the agent's capabilities, and the agent is enabled and online. An agent that has registered but not yet heartbeated gets no work.
- **Agents of an environment.** An agent that is a resource of an environment is offered a dispatch without a target only when the dispatch's stage deploys to every environment of the agent, or its pool allows normal jobs. The claim checks it again.
- **Projects of a pool.** A dispatch of a run is offered only while its pool serves the run's project. The claim checks it again, and the watchdog fails one whose pool no longer does with `PoolNotAllowed`.
- **Deployment targets.** A dispatch for a VM deployment target is offered only while the target's environment resource still belongs to the claiming agent, as the agent itself or as a pool resource of the agent's pool. The claim checks it again under a lock. A queued target whose resource was removed, or whose agent re-registered without that environment, is never offered; the watchdog fails it with `TargetRemoved`. One whose agent is disabled fails with `AgentDisabled` ([issue codes](#post-dispatchesidcomplete)).
- **Demands.** `name` needs the capability to exist; `name -equals value` needs it to equal the value. Names, the operator and values ignore case. A user capability replaces a reported one with the same name. A demand that does not parse never matches.
- **Match first, then claim.** The server reads up to 100 of the pool's oldest queued dispatches that are unpinned or pinned to this agent, without locks, and matches their demands. It then claims the oldest match in one transaction. That transaction locks the agent row, which must still hold the same secret and be enabled and online, so a disable, delete, re-registration or offline mark that committed during the poll wins. It picks the dispatch with `FOR UPDATE SKIP LOCKED`, so two agents or replicas never claim the same dispatch and never block each other.
- **Wake-up.** A held poll keeps no database connection. A database trigger sends `NOTIFY mz_dispatch` with the pool id whenever a dispatch is queued. Each server replica listens on one connection and wakes every poll held on that pool, which then tries again. After that connection reconnects, the replica wakes every held poll.
- **On claim** the server records `agent_id`, `claimed_at`, the job token hash and `timeout_at` (`now()` plus `timeoutInMinutes`).
- **Secrets at claim.** The stored job message holds no secret. The dispatch keeps only the names of its secrets' sources (`secret_refs`): a variable of a variable group, or a secret output of a job of the same run. In the claim transaction the server opens them and sets `secrets` in the answer only. A source that is gone or does not open fails the dispatch with a `SecretMissing` issue that names it, and the poll goes on without a job. A run from a fork's dispatch gets `secrets: {}`.
- **Sealed at claim.** For an agent with a seal key, the answer carries the secrets and every connection's auth only inside `sealed`, and `MZ_REQUIRE_SEALED_SECRETS` keeps them from an agent without one ([Sealed secrets](#sealed-secrets)).
- **Connections at claim.** The dispatch keeps only the names and kinds of the registry, package-feed, kubernetes, ssh, winrm, cloud, generic and git connections its steps name (`connection_refs`, where a `connection:git` input's kind is `git`; an input that lists names separated by commas adds each), after their inputs are expanded with the variables known at dispatch. In the claim transaction the server reads each by name, opens its auth and sets `connections` in the answer only ([Connections](#connections)). A connection that is gone, is now of a kind the ref does not take (a git connection for any ref but `git`), is a git connection that now polls or reports status, or does not open fails the dispatch with a `ConnectionMissing` issue that names it, and the poll goes on without a job. A run from a fork's dispatch gets `connections: {}`.
- **Client timeout.** Set the HTTP client timeout above `wait`. The agent uses `wait + 10 s`.

The claim:

```sql
with next as (
  select id from dispatches
   where id = any($1)                -- the matched candidates, oldest first
     and status = 'queued'
     and (pinned_agent_id is null or pinned_agent_id = $2)
     and (target_name is null           -- a deployment target: still this agent's resource or its pool's
          or exists (select 1 from environment_resources r
                      where r.id = environment_resource_id
                        and (r.agent_id = $2 or r.pool_id = (select pool_id from agents where id = $2))
                      for share))
   order by id
   limit 1
   for update skip locked)
update dispatches d
   set status = 'running', agent_id = $2, claimed_at = now(), started_at = null,
       cancel_requested_at = null, job_token_hash = $3,
       timeout_at = now() + make_interval(mins => d.timeout_minutes)
  from next
 where d.id = next.id
returning d.id, d.message || jsonb_build_object('protocol', 'v1', 'dispatchId', d.id, 'jobToken', $4,
          'timeoutInMinutes', d.timeout_minutes, 'cancelTimeoutInMinutes', d.cancel_timeout_minutes),
          case when d.fork_environments is null then d.secret_refs end,  -- a fork run's: none
          case when d.fork_environments is null then d.connection_refs end;
```

Known limits: a matching dispatch behind more than 100 queued ones this agent cannot run waits until older ones clear (TD-38), and every new dispatch wakes every poll held on its pool (TD-39).

## JobMessage

Everything the agent needs to run one dispatch. The server sends the dispatch's stored message with the envelope fields added; an envelope field replaces a stored key with the same name. M5 defined the envelope (`protocol`, `dispatchId`, `jobToken`, `timeoutInMinutes`, `cancelTimeoutInMinutes`). Since M7 the scheduler stores the rest when it creates the dispatch, in the same transaction; it inserts the dispatch first, because the repository URLs carry its id. The agent's executor reads it. A message it cannot read, or one without `dispatchId` and `jobToken`, or with steps out of order, completes `Failed` with the issue `the job message could not be read: …`.

A lifecycle dispatch of a VM deployment target:

```json
{
  "protocol": "v1",
  "dispatchId": 90211,
  "jobToken": "mzj_…",
  "timeoutInMinutes": 60, "cancelTimeoutInMinutes": 5,
  "run": {"id": 1234, "buildNumber": "20261020.3", "isRedeploy": false, "reason": "IndividualCI", "attempt": 1},
  "job": {"name": "DeployIIS", "kind": "deployment", "displayName": "IIS production", "pool": "windows",
          "hooks": ["preDeploy", "deploy", "routeTraffic", "postRouteTraffic"], "strategy": "rolling",
          "environment": {"name": "production", "resourceName": "web-01"}},
  "variables": {"Build.BuildId": "1234", "Build.SourceVersion": "9f1c…", "Environment.Name": "production",
                "Environment.ResourceName": "web-01", "Environment.ResourceId": "12", "Strategy.Name": "rolling",
                "appName": "MyProdDotNetApp"},
  "secrets": {},
  "repositories": [{"alias": "self", "url": "https://ci.example.internal/api/agent/v1/git/90211/self.git",
                    "sha": "9f1c…", "ref": "refs/heads/main", "name": "platform/orders-api"},
                   {"alias": "templates", "url": "https://ci.example.internal/api/agent/v1/git/90211/templates.git",
                    "sha": "a41d…", "ref": "refs/tags/v3.2.0", "name": "platform/pipeline-templates"}],
  "pipelineResources": [],
  "container": null, "services": {},
  "connections": {},
  "steps": [
    {"seq": 1, "kind": "checkout", "hook": "preDeploy", "alias": "templates", "path": "templates",
     "displayName": "Checkout templates", "condition": "succeeded()", "continueOnError": false, "timeoutInMinutes": 0},
    {"seq": 2, "kind": "task", "hook": "deploy", "name": "iis", "displayName": "Deploy to IIS",
     "task": {"name": "IISSiteDeploy", "version": "1.0.0", "handler": "native"},
     "inputs": {"WebSiteName": "MyApp", "Package": "$(Pipeline.Workspace)/drop/MyApp.zip"},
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
| `jobToken` | string | `mzj_…`. Send as `X-Job-Token`; use for the git proxy |
| `sealed` | string | For an agent with a seal key, when the job has secrets or connections: the job's `secrets` and every connection's `auth`, sealed to that key ([Sealed secrets](#sealed-secrets)). Left out otherwise |
| `timeoutInMinutes` | int | Job timeout, 1 to 360: the job's `timeoutInMinutes` (default 60), with `0` giving 360. The server sets `timeout_at` from it at claim |
| `cancelTimeoutInMinutes` | int | Grace after a cancel request before the server fails the dispatch, 1 to 60: the job's `cancelTimeoutInMinutes` (default 5), with `0` giving 60 |
| `run.id` | int | Run id (`Build.BuildId`) |
| `run.buildNumber` | string | `Build.BuildNumber` |
| `run.isRedeploy` | bool | `true` for a redeploy run, which only runs made before 2026-12-09 can be |
| `run.reason` | string | `Build.Reason`: `Manual`, `IndividualCI`, `BatchedCI`, `Schedule`, `PullRequest`, `ResourceTrigger`, or `Redeploy` on a redeploy run |
| `run.attempt` | int | 1, then one more each time a stage rerun reopened the run (since M14e). The agent prints it in its Initialize job log when it is more than 1. An older server leaves it out |
| `job.name` | string | Job or deployment name. A matrix leg or parallel slot has its job's name |
| `job.kind` | string | `job` or `deployment`. A `pool: server` job runs in the server and has no dispatch |
| `job.displayName` | string | The job's `displayName` |
| `job.pool` | string | The name of the pool the job runs in (since M14e). The agent prints it in its Initialize job log. An older server leaves it out |
| `job.hooks` | string[] | Deployments only: the hooks this dispatch runs, in order, by their Plan names. A lifecycle dispatch runs `preDeploy`, `deploy`, `routeTraffic` and `postRouteTraffic`; an outcome hook dispatch runs `onFailure` or `onSuccess`. Hooks the job does not define are left out |
| `job.strategy` | string | Deployments only: `runOnce` or `rolling` (`Strategy.Name`) |
| `job.environment` | object | Deployments only: `name` and, for a VM target, `resourceName` |
| `job.workspace` | object | The job's `workspace` options: `clean` is `outputs`, `resources` or `all` ([../yaml-reference.md](../yaml-reference.md#jobs)). Left out when the job sets none |
| `variables` | map | Non-secret variables, merged per scope with the predefined values on top ([../variables.md](../variables.md#user-variables-and-precedence)). `$[ ]` values are already evaluated |
| `readOnlyVariables` | string[] | Names of the variables the YAML marked `readonly: true`. `task.setvariable` refuses them. Left out when there are none |
| `secrets` | map | Only the secrets this job references: those of the variable groups named at its pipeline, stage or job level, and the secret outputs it maps from jobs it depends on. Set at claim, in the answer only. Never logged; added to the masker at once. Always empty for a run from a fork |
| `repositories[]` | array | The repositories the run pinned: `self` first, then the Plan's repository resources in order. Each has `alias`, proxy `url`, pinned `sha`, `ref` and `name` (the repository path). The `url` carries the dispatch id. A run from a fork pins only `self` |
| `pipelineResources` | string[] | The aliases of the run's pipeline resources, sorted. A download refuses an artifact whose folder would be one of them. The job message carries no artifact list: `POST /artifacts/resolve` names a step's artifacts when it runs |
| `container` | object or null | The job container of a container job, else `null` (since 2026-10-29). See [Containers](#containers) |
| `services` | map | The service containers by service name, each an object like `container`. Empty without services |
| `targets` | map | The other containers the job's enabled steps name in `target`, by alias, each an object like `container`. Left out when there are none |
| `connections` | map | The registry, package-feed, kubernetes, ssh, winrm, cloud, generic and git connections the job's steps name, by name, with their kind, URL and auth ([Connections](#connections)). Set at claim, in the answer only. Always empty for a run from a fork |
| `steps[]` | array | Steps in order, see below |

### Connections

`connections` maps each registry, package-feed, kubernetes, ssh, winrm, cloud or generic connection name that a task input of the job names, as written after the `$(var)` macros known at dispatch are expanded, to its details:

```json
"connections": {
  "internal-registry": {"kind": "registry", "url": "registry.example.internal",
                        "auth": {"username": "ci-push", "password": "…"}},
  "change-api": {"kind": "generic", "url": "https://change.example.internal/api",
                 "auth": {"token": "…"}}
}
```

| Field | Meaning |
|---|---|
| `kind` | `registry`, `package-feed`, `kubernetes`, `ssh`, `winrm`, `cloud`, `generic`, or a git kind (`github`, `gitlab`, `ms-git-repos`, `generic-git`). The claim delivers a connection only when its kind is the one the input expects. A git connection is delivered only for a `connection:git` input, which takes `github`, `gitlab` and `ms-git-repos` but not `generic-git` (no host API), and only while it neither polls nor reports status ([../git-hosts.md](../git-hosts.md#71-tokens)). Checkout never receives a token |
| `url` | The connection's URL. A registry URL may omit the scheme. An `ssh` URL is `ssh://<host>` or `ssh://<host>:<port>`, a `winrm` URL `winrm://<host>` or `winrm://<host>:<port>`. Empty on a `cloud` connection |
| `provider`, `region` | On a `cloud` connection: the provider (`aws`, `azure`, `oci`) and the connection's default region (a task's `region` input overrides it). The CloudCommand and CloudCli tasks read them with `auth.cloud` to build the CLI environment |
| `auth.cloud` | On a `cloud` connection: the provider's credentials. The secret fields (`secretAccessKey`, `sessionToken`, `clientSecret`, the OCI `privateKey`) are masked; `accessKeyId`, `roleArn`, `tenantId`, `clientId`, `userOcid`, `tenancyOcid`, `fingerprint`, `subscriptionId`, `externalId` and `ambient` are not. The agent exposes them as `MZ_CONNECTION_<name>_` variables (`SCHEME=cloud`, `DATA_PROVIDER`, `DATA_REGION`, `AUTH_*` for secrets, `DATA_*` for the rest) |
| `auth.token` | A token, when the connection has one. `HttpRequest@1` sends it as a Bearer token |
| `auth.headers` | On a `generic` connection, optional: request headers, one `Name: value` per line. `HttpRequest@1` sends each, replacing a step header of the same name. Every value is a secret |
| `auth.username`, `auth.password` | A user name and password, when the connection has them. `HttpRequest@1` sends them as Basic auth; the container tasks write them into the job's docker config |
| `auth.kubeconfig` | A whole kubeconfig file, on a `kubernetes` connection that holds one. The Kubernetes tasks write it to a 0600 file in `Agent.TempDirectory`, name it in `KUBECONFIG` and delete it when the step ends |
| `auth.caCert`, `auth.insecure` | With `auth.token` on a `kubernetes` connection: the API server's PEM CA certificate, or `true` to skip the server certificate check. The tasks build a kubeconfig of `url`, the token and one of them |
| `auth.privateKey`, `auth.passphrase` | On an `ssh` connection, with `auth.username`: the private key in PEM or OpenSSH text and its optional passphrase. An `ssh` connection has this pair or `auth.password`, never both. The SSH tasks write the key to a 0600 file in `Agent.TempDirectory` and delete it when the step ends |
| `auth.knownHosts` | On an `ssh` connection, optional: `known_hosts` lines that pin the host key. Not a secret |
| `auth.authentication`, `auth.useHttps`, `auth.thumbprint` | On a `winrm` connection, with `auth.username` and `auth.password`: `Negotiate` (when absent), `Kerberos` or `Basic`; `false` for HTTP (absent means HTTPS); and the optional upper-case hex SHA-1 or SHA-256 thumbprint that pins the machine's HTTPS certificate. The WinRM tasks hand the username and password to PowerShell through the environment only. None of the three is a secret |

The stored job message keeps `connections: {}`; the dispatch keeps only the names and kinds. The agent adds each token, each password, each `username:password`, each ssh private key and passphrase (a multi-line key line by line too), each value of a generic connection's `headers`, the credential values of a kubeconfig (`token`, `client-key-data`, `password`, `id-token`, `refresh-token`, `client-secret`) and a cloud connection's secret fields to its masker before the first step runs, with their base64 forms, so a Basic auth header is masked too. The server's masking pass hides the same values in every text the agent sends ([../security.md](../security.md#5-masking-pass-2-server)). A step whose input names a connection the job did not receive fails, naming the input and the connection. A name that only a step sets at run time is not delivered (TD-75).

### Sealed secrets

TLS alone leaves the claim's answer readable wherever TLS ends: a reverse proxy, a load balancer, an inspecting firewall, or a log of responses. So for an agent with a seal key (`sealKey` at registration, or `POST /seal-key`) the server seals the secret values of the answer to that key, and only that agent opens them.

- When the job has secrets or connections, the answer carries `secrets: {}`, every connection with `auth: {}`, and `sealed`. A connection's `kind`, `url`, `provider` and `region` stay plain. The plaintext of `sealed` is `{"secrets": {…}, "auth": {"<connection name>": {…}}}`: the `secrets` map and each connection's `auth` object as an unsealed answer carries them.
- `sealed` is base64 without padding of an HPKE (RFC 9180) base-mode message, single shot: DHKEM(X25519, HKDF-SHA256), HKDF-SHA256 and AES-256-GCM, the encapsulated key first. Its `info` is `minzo claim seal v1\ndispatch <dispatchId>\nagent <agentId>`, so a blob opens for that dispatch and that agent only. The code is `internal/protocol/seal.go`.
- The agent opens it right after the claim and puts the values back where an unsealed answer has them, so its steps and its masker see the same values. A blob it cannot open, sealed to another key, for another dispatch or agent, or changed on the way, completes the job `Failed` with `the job's secrets could not be opened with this agent's seal key, so no step ran: …`, and no secret is used.
- An agent without a seal key gets the answer in plain, as before. With `MZ_REQUIRE_SEALED_SECRETS=true` the server instead fails such a claim of a job with secrets or connections with a `SecretMissing` issue that names the setting, sends no secret and answers `204`. A job without them still goes to that agent.
- `jobToken` stays plain: the agent sends it in a header on every job call and to the git proxy, so sealing it here would hide nothing. Secure files (`POST /dispatches/{id}/secure-file`) and the secret variables an agent posts (`POST /dispatches/{id}/variables`) are not sealed; they rely on TLS alone.
- Sealing hides the values from what only reads the traffic. Whoever can change the traffic and holds the agent's access token can claim the job itself, so it is no defence against that.

### Containers

A container job's `container`, each `services` entry and each `targets` entry is a container object (since 2026-10-29, ADR 0030). The server copies it from the Plan's `resources.containers` item, or from a job's inline container, and expands the `$(var)` macros of `endpoint` with the job's variables:

```json
"container": {"alias": "sdk", "image": "registry.internal/sdk:8.0", "endpoint": "internal-registry",
              "env": {"DB_PASSWORD": "$(TestDbPassword)"}, "ports": ["8080:80"], "volumes": [],
              "options": "--cpus 2", "mapDockerSocket": false,
              "mountReadOnly": {"work": false, "externals": true, "tools": true, "tasks": true}},
"services": {"postgres": {"alias": "pg", "image": "registry.internal/postgres:16", "mapDockerSocket": false,
                          "mountReadOnly": {"work": false, "externals": true, "tools": true, "tasks": true}}}
```

| Field | Meaning |
|---|---|
| `alias` | The `resources.containers` alias; left out for an inline job container |
| `image` | The image reference the agent pulls |
| `endpoint` | The name of a `registry` connection in `connections`, left out when there is none. Its name joins the dispatch's connection refs like a step's registry input, so the claim delivers it; a run from a fork gets none |
| `env` | Environment of the container; the agent expands the `$(var)` macros, secrets included |
| `ports`, `volumes` | Passed to `docker` as `-p` and `-v` |
| `options` | Extra `docker create` (or `docker run`) flags, split into words like a task's `arguments` |
| `mapDockerSocket` | `true` mounts `/var/run/docker.sock` |
| `mountReadOnly` | Which agent folders the job container and a target container get read-only. `externals` has no effect |

A container job's first step is the server's `Initialize containers` step: `{"seq": 1, "kind": "task", "initContainers": true, "displayName": "Initialize containers", "task": {"name": "InitializeContainers", "version": "1.0.0", "handler": "native"}, "condition": "succeeded()", …}`. The agent starts the network and the containers in it and writes its record with kind `init` ([../agents.md](../agents.md#container-jobs)). The compiler gives a container job the demand `containerJobs`, a capability only an agent that runs container jobs reports (Linux, with the docker CLI), so an agent built before container jobs never claims one. Were it to run the job, it would fail this step with `the task InitializeContainers@1.0.0 is not available on this agent` and run the steps whose condition still holds, such as `always()`, on the host.

There is no `job.cycle`. The agent derives `Strategy.CycleName` from each step's `hook`: `PreIteration` for `preDeploy`, `Iteration` for `deploy`, `routeTraffic` and `postRouteTraffic`, `PostIteration` for `onFailure` and `onSuccess` ([../deployment-strategies.md](../deployment-strategies.md#5-lifecycle-hooks)).

Step fields:

| Field | Steps | Meaning |
|---|---|---|
| `seq` | all | Position from 1; also the timeline record key and `stepSeq` for logs. Disabled steps are left out. The agent adds two records of its own around them, seq 0 and seq `steps+1` ([Standard records](#standard-records)); the message has no step for either |
| `kind` | all | `checkout` or `task`. This is the step's kind in the message; the timeline record's `kind` is a separate field ([Standard records](#standard-records)) |
| `hook` | deployments | The Plan name of the hook that holds the step: `preDeploy`, `deploy`, `routeTraffic`, `postRouteTraffic`, `onFailure` or `onSuccess` |
| `name` | all, when set | The step's `name`. The agent keys the step's output variables by it (`<name>.<variable>`) |
| `alias` | checkout | Repository alias |
| `path`, `clean`, `fetchDepth`, … | checkout | The checkout options as written in the YAML, as strings. `path` is relative to `Pipeline.Workspace`. The agent does not expand `$(var)` macros in them |
| `task.name`, `task.version` | task | Task name and exact pinned version, for example `IISSiteDeploy` and `1.0.0` |
| `task.handler` | task | `native` for every built-in task. For a plugin task, the handlers its manifest lists, comma-separated in the order the agent tries them: `process`, `node`, `pwsh`, `powershell` ([../plugin-sdk.md](../plugin-sdk.md#execution-handlers)) |
| `task.id`, `task.sha256` | plugin task | The task's UUID and the sha256 of its bundle zip, which the agent downloads from [GET /tasks/{id}/{version}.zip](#get-tasksidversionzip) and checks |
| `task.execution` | plugin task | The manifest's handlers: `{"node": {"target": "index.js"}, "process": {"target": "bin/notify", "platforms": ["linux-x64"]}}` |
| `task.minimumAgentVersion` | plugin task, when set | An older agent fails the step |
| `task.inputTypes` | plugin task, when any | The type of each `secureFile` and `connection:<kind>` input by name, so the agent downloads the file or sets the connection's environment ([../plugin-sdk.md](../plugin-sdk.md#environment-contract)) |
| `inputs` | task | Input values; `$(var)` macros are expanded by the agent before the step runs. `{}` when none. A plugin task's defaults are already applied |
| `displayName` | all | Name shown in the timeline |
| `env` | task | The step's explicit `env:` map. `{}` when none. `$(var)` macros are expanded by the agent |
| `condition` | all | Runtime expression; evaluated by the agent with `Agent.JobStatus`. Empty means `succeeded()` |
| `continueOnError` | all | A failure gives `SucceededWithIssues` |
| `timeoutInMinutes` | all | `0` means no step timeout beyond the job's. A step past it is stopped and fails with `the step timed out after N minutes`; the job goes on |
| `retryCountOnTaskFailure` | task | Retries on failure, at most 10. Never after a cancel, a stop or the step's timeout |
| `autoDownload` | task, deployments | `true` on the step the server adds at the start of a `deploy` hook whose Plan hook downloads automatically: `ArtifactDownload` with `buildType: current`, display name "Download artifacts". A run without artifacts makes it succeed |
| `target` | task, when set | Where the step runs: `host`, or a container alias, which names the job container when it is the job container's alias and else an entry of `targets`. Without it the step runs in the job container of a container job, else on the host. Checkout steps have none and run on the host |
| `initContainers` | task | `true` on the `Initialize containers` step the server puts first in a container job ([Containers](#containers)) |
| `postCache` | task | The `seq` of a `PipelineCache@1` step. The server adds one such step per cache step after the job's last step, newest first, named `Post-job: <display name>` with condition `succeeded()`. It saves the cache under the key the restore step resolved, unless that step had an exact hit |

### Step kinds

There are exactly two step kinds:

- `checkout`: fetch a pinned SHA through the git proxy. See [Git smart-HTTP proxy](#git-smart-http-proxy).
- `task`: run a task with a handler.

The agent runs `checkout`, every built-in task that runs on an agent ([../tasks/README.md](../tasks/README.md)), and every plugin task, a step with `task.id` ([../plugin-sdk.md](../plugin-sdk.md)). Any other task fails its step with `the task <name>@<version> is not available on this agent`. So does a plugin task on an agent built before plugin tasks, which ignores `task.id`: the server routes no step by agent version, and only the agent that runs a step checks `task.minimumAgentVersion`.

Every YAML shorthand (`script`, `bash`, `pwsh`, `powershell`, `publish`, `download`) has already been compiled to a task (ADR 0008). Step templates have been expanded. Server tasks (`ManualApproval@1`, `ManualPause@1`, `Wait@1`, and `HttpRequest@1` in `pool: server`) run on the server and never reach an agent ([../yaml-reference.md](../yaml-reference.md#server-jobs)).

## POST /dispatches/{id}/timeline

Reports step state. The body is an array of at most 1,000 records. Each record is keyed by `seq`, the step's position in the job from 1, or 0 and `steps+1` for the two standard records; sending a record again replaces it. A `completed` record is never replaced by a `running` one: such a write still gets `204` and changes nothing. When one body holds a `seq` twice, the same rule picks the record that is kept.

```json
[
  {"seq": 3, "name": "Deploy to IIS", "status": "completed", "result": "Failed",
   "startedAt": "2026-10-20T08:41:02Z", "finishedAt": "2026-10-20T08:41:40Z",
   "issues": [{"type": "error", "message": "Site 'MyProdDotNetApp' not found",
               "sourcePath": "scripts/windows/iis-standard-deploy.ps1", "lineNumber": 11}]}
]
```

Response: `204 No Content`. `issues` come from `##mz[task.logissue …]` and from the agent, for example an exit code or a timeout. See [../logging-commands.md](../logging-commands.md).

The agent sends a `running` record when a step starts and a `completed` record when it ends. A step whose condition is false gets one `completed` record with `Skipped` and no times. A record the agent has not sent yet is replaced by a later one of the same step, so a short step may show only its `completed` record. The agent masks secrets in names, issues and inputs, and keeps within the limits below before it sends. The server masks names, issues and inputs again before it stores them ([logs](#post-dispatchesidlogs)).

| Field | Server rule |
|---|---|
| `seq` | From 0 to the number of steps in the job message plus 1 (since M14e; it was from 1 to the number of steps). Anything else is `400 bad_request` |
| `name` | Cut to 256 characters |
| `kind` | Optional (since M14e): `init`, `checkout`, `task`, `post` or `finalize`. Anything else is `400 bad_request`. A record without one, as an older agent sends it, is stored as `task`, and a later record without a kind does not change the stored one |
| `inputs` | Optional (since M14e): the step's resolved inputs by name, with values the agent and the server both masked. The first 50 names in name order are kept (`MaxRecordInputs`) and each value is cut to 4 KiB (`MaxInputValue`), NUL replaced. A later record without `inputs` keeps the stored ones, so the agent sends them on the `running` record only |
| `status` | `running` or `completed`. Anything else is `400 bad_request` |
| `result` | On a `completed` record: `Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled` or `Skipped`; anything else is `400 bad_request`. Ignored on a `running` record |
| `issues` | The first 100 are kept; each `message` is cut to 4 KiB |

The run timeline in the REST API shows these records ([rest.md](rest.md#get-apirunsidtimeline)).

### Standard records

Since M14e the agent writes two records that are not steps of the job message, so a job log reads from start to end (ADR 0026, [../logging-commands.md](../logging-commands.md#standard-step-output)).

| `seq` | `name` | `kind` | When |
|---|---|---|---|
| `0` | `Initialize job` | `init` | At the start of the run, before step 1 |
| `1` to `steps` | The step's display name | `checkout`, `task`, `post` or `init` | `post` for a `Post-job: ` step the server added for a cache step; `init` for the `Initialize containers` step of a container job, seq 1 |
| `steps+1` | `Finalize job` | `finalize` | At the end of the run, after the last step |

A step that is skipped has a record with its kind and no log lines. `inputs` are on the running record of a task or checkout step. A checkout record's inputs are the repository and the checkout options that were set. The step's `env` is not an input. An inline script whose text holds a `##mz[task.setsecret` command, or `issecret=true` on `task.setvariable`, is not printed in the log, because the text may spell out the value: its command line reads `##[command](the script declares a secret, so it is not shown)`.

**Mixed versions.** The change is additive and the protocol is still `v1`: an older agent sends neither `kind` nor `inputs` nor a standard record. Servers upgrade before agents, so the mixed case is a newer agent on an older server. That server decodes a record strictly, so it answers `400 bad_request` to every record that carries `kind` or `inputs`, and to the records and log batches of seq 0 and `steps+1`. The agent finds this out from the answer, with no probe: a post of step records that is refused with `400` or `422` and carried `kind` or `inputs` is sent once more without them, and when that is taken the agent sends no `kind` or `inputs` for the rest of the job and adds one job warning, `an older server`. Every step record still arrives in its minimal shape. The standard records are posted on their own: when the server refuses them, they and their log lines are not sent and the job gets one warning. Only the two standard records, `kind` and `inputs` are lost.

## POST /dispatches/{id}/logs

Uploads a batch of lines for one step. Line numbers start at 1 in each step.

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

| Field | Server rule |
|---|---|
| `stepSeq` | From 0 to the number of steps in the job message plus 1 (since M14e; it was from 1 to the number of steps), the same range as a record's `seq`. Anything else is `400 bad_request` |
| `fromLine` | At least 1, and the batch's last line number at most 1,000,000. Anything else is `400 bad_request` |
| `lines` | At most 1,000 lines in one batch, else `400 bad_request`. Each `text` is cut to 32 KiB |

A dispatch stores at most 1,000,000 lines, the two standard steps included. Only lines not stored yet count toward that cap. A batch that would take the dispatch past it is `413 too_large`, and none of its lines is stored.

**Idempotency.** Line `i` of the batch is stored as `line_no = fromLine + i`. The primary key is `(dispatch_id, step_seq, line_no)` and a line that already exists is not inserted again. A batch that is resent after a timeout therefore creates no duplicates. The agent must never send different text for a line number it has already sent.

**Batching.** The agent writes every masked line to a spool file, `<work>/_spool/<dispatchId>.jsonl`, and one uploader sends the spool in order (ADR 0016). A batch holds the lines of one step. It is sent at 200 lines, before its JSON would pass about 768 KiB, 1 s after its first line, or when its step ends, whichever comes first. Queued step records and secret variables go before the next batch. While the server cannot be reached the lines wait in the spool, so a slow server never holds up the step. The agent removes the spool when the job ends, and empties `_spool` when it starts.

**Line rules on the agent.** A trailing `\r` is removed. A line longer than 32 KiB is cut, with room for a secret across the cut, and the rest of it up to the next newline is dropped; after masking it is cut to 32 KiB. A `##[debug]` line is sent only when `System.Debug` is `true`. The agent sends 999,999 lines of a dispatch, then sends `[the log ends here: this job reached its limit of 1,000,000 log lines]` as the last line, adds a job warning, and drops later lines. The step runs on.

**Masking.** The agent masks before sending. The server masks every line again before it cuts and stores it, with the secrets of the run's project's variable groups, the run's secret variables and the job token the request presents. It masks the step names, issues and `inputs` values of `timeline`, the issues and outputs of `complete`, the text properties of an artifact `commit`, and the titles, names and failure texts of `tests` the same way. A substring or another encoding of a secret is not masked (TD-03). See [../security.md](../security.md#5-masking-pass-2-server).

## POST /dispatches/{id}/variables

Reports secret variables set with `##mz[task.setvariable …]`. Only secret variables come here. Non-secret output variables travel only in the `outputs` of [`complete`](#post-dispatchesidcomplete), so one place holds each value. The body is an array of at most 1,000 variables.

```json
[
  {"name": "sessionKey", "value": "…", "isSecret": true, "isOutput": false, "stepName": "login"},
  {"name": "deployToken", "value": "…", "isSecret": true, "isOutput": true, "stepName": ""}
]
```

Response: `204 No Content`.

| Field | Server rule |
|---|---|
| `isSecret` | Must be `true`. A non-secret variable is `400 bad_request`, and nothing in the body is stored |
| `name` | 1 to 256 characters, else `400 bad_request`. Compared without case: a step that sets `Token` and then `TOKEN` keeps one variable, the last value |
| `stepName` | The `name` of the step that set it, at most 256 characters, else `400 bad_request`. Kept in its case. `""` is a step without a name |
| `value` | At most 64 KiB, else `400 bad_request` |

A dispatch stores at most 1,000 variables. A body that would take it past that is `413 too_large`, and nothing in it is stored. Sending a variable again replaces its value.

The agent sends a secret variable once the step that set it ends, from its last attempt. It does not send one with a name or step name outside 1 to 256 characters, or a value over 64 KiB: it adds a job warning instead, so the variable cannot take the others of its post with it.

- Values are stored encrypted with `MZ_MASTER_KEY` in `run_variables`. They are deleted with the dispatch's logs, once its run is completed: after the log retention an administrator set ([rest.md](rest.md#put-apiretentionlogs)), else after `MZ_LOG_RETENTION_DAYS` ([../configuration.md](../configuration.md#environment-variables)).
- A later job that maps a secret output receives it in `secrets` at its claim. The server's second masking pass masks every value stored here in the run's later reports.

## POST /dispatches/{id}/secure-file

Fetches a secure file for a `SecureFileDownload@1` step, or for a task's `secureFile` input. It needs `Authorization` and `X-Job-Token`.

```json
{"secureFile": "release.keystore"}
```

Answer `200 OK`: `{"name": "release.keystore", "content": "<base64>"}`, with the file's name as uploaded and its bytes (at most 1 MiB).

- `secureFile` is the file's name, in any letter case, or its id. A file with that name wins over a file with that id, so an id never hides a file named after it. A step of this dispatch's stored job message must name it with the same text, in any letter case: the `secureFile` input of `SecureFileDownload`, `sshKeySecureFile` of `SshKeySetup`, `apksignerKeystoreFile` of `ApkSign`, `certSecureFile` of `InstallSigningCertificate`, `provProfileSecureFile` of `InstallProvisioningProfile`, or a plugin input that `task.inputTypes` marks `secureFile`. So a runtime `$(variable)` in that input is refused (TD-67).
- The file must belong to the project of the dispatch's run, and the run must not be from a fork.
- Since migration 0082 the file's own rules are judged again, as the stage gate did ([../environments-and-approvals.md](../environments-and-approvals.md#checks-on-secure-files)): the file must permit the run's pipeline, the run's branch must pass the file's branch control, and an approval check needs an approved approval of this job's stage. Each refusal is `403 forbidden` naming the file and the reason. A file named only through a runtime variable reached no stage gate, so a file with an approval check is refused then.
- Any file the job may not have, missing or deleted ones included, is `404 not_found` with `secure file '<secureFile>' is not available to this job`, so a job cannot probe for others. A file that does not open with the server's key is `422 unprocessable` naming it. A wrong job token is `401 job_token_invalid`.

## POST /dispatches/{id}/tests

Since the fifth Tier 2 batch (ADR 0028). Reports one test run or one coverage summary that a task step of the job published: `TestResultsPublish@1`, `CoveragePublish@1`, `TestPlatformRun@1`, and the test publishing of the build tasks. The agent reads the result files itself and sends only totals and the first failed cases; the run page's **Tests** tab reads them through [`GET /api/runs/{id}/tests`](rest.md#get-apirunsidtests). It needs `Authorization` and `X-Job-Token`.

```json
{
  "key": "J4ZQX2M7KD3P5RTW6YB8NCVHAE",
  "stepSeq": 3,
  "run": {
    "title": "unit", "format": "JUnit", "platform": "x64", "configuration": "Release",
    "passed": 412, "failed": 2, "skipped": 5, "durationMs": 81234,
    "artifact": "TestResults_90211_3_J4ZQX2M7",
    "failures": [
      {"name": "divides", "class": "calc.CalcTest", "message": "expected 2 but was 3", "stack": "at calc.CalcTest.divides(CalcTest.java:12)", "durationMs": 20}
    ]
  }
}
```

A coverage summary sends `coverage` in place of `run`:

```json
{"key": "Q7M2…", "stepSeq": 4, "coverage": {"format": "Cobertura + JaCoCo", "files": 2, "linesCovered": 1070, "linesTotal": 1300, "branchesCovered": 110, "branchesTotal": 180, "artifact": "Coverage_90211_4_Q7M2ABCD"}}
```

Response: `204 No Content`.

| Field | Server rule |
|---|---|
| `key` | 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `_` and `-`, else `400`. The agent picks a new random key per report. A key the dispatch already stored answers `204` and stores nothing, so a retried post is safe |
| `stepSeq` | A task step of the job, `1` to the number of steps, else `400` |
| `run`, `coverage` | Exactly one of the two, else `400` |
| `run.format` | `JUnit`, `NUnit`, `TRX`, `XUnit` or `CTest`, else `400` |
| `run.passed`, `failed`, `skipped` | `0` to 2^30, else `400`. `skipped` counts every test that neither passed nor failed |
| `run.durationMs`, `failures[].durationMs` | At least `0`, else `400` |
| `run.failures` | At most 50 cases, and no more than `failed`, else `400`. The agent keeps the first 50 failed cases of a run; `failed` counts all |
| `title`, `platform`, `configuration`, `name`, `class` | Masked, then cut to 512 bytes |
| `message`, `stack` | Masked, then cut to 4 KiB and 8 KiB |
| `artifact` | Empty, or a valid artifact name ([Artifacts](#artifacts-presign-and-commit)): the artifact of the run that holds the result files or the coverage reports. The agent publishes it before the report |
| `coverage` | `format` not empty; `files` and the covered counts at least `0`; each covered count at most its total; else `400` |

A dispatch stores at most 200 test runs and coverage summaries together. A report past that is `413 too_large`. The agent drops failed cases from the end of a run until its body fits one post (768 KiB), so a report it sends is never refused for its size.

- The rows live in `test_runs` and `test_coverage` (`migrations/0016_test_results.sql`). Log retention deletes them with the dispatch's log lines, once its run is completed, and a run that holds a pin keeps them ([rest.md](rest.md#put-apiretentionlogs), else `MZ_LOG_RETENTION_DAYS` in [../configuration.md](../configuration.md#environment-variables)). The attached artifacts follow artifact retention.
- The agent posts a report with the retries of an artifact call ([Errors, retries and back-off](#errors-retries-and-back-off)). A failure is the step's to handle: `TestResultsPublish@1` warns unless `failTaskOnFailureToPublishResults` is set, and `CoveragePublish@1` fails.

## Job report answers

`timeline`, `logs`, `variables` and `tests` need `Authorization` and `X-Job-Token`. The server checks the token and the dispatch in the same statement as the write.

| Status | Code | When |
|---|---|---|
| `204` | — | Stored, or nothing new to store |
| `400` | `bad_request` | The body is not valid JSON, has an unknown field, is over 1 MiB, or breaks a rule above. Also a value the database cannot store. Sending it again gives the same answer |
| `401` | `job_token_invalid` | The token is not the current one of a running, started dispatch of this agent ([Started rule](#post-heartbeat)). The dispatch is over for this agent |
| `401` | `unauthorized` | The agent's own secret was refused |
| `404` | `not_found` | `{id}` is not a number. An unknown numeric id is `401 job_token_invalid` |
| `413` | `too_large` | The write would take the dispatch past its cap of 1,000,000 log lines, 1,000 variables or 200 test reports. Nothing of it is stored |

Step code can read the job token, so the server enforces every limit itself.

## POST /dispatches/{id}/complete

```http
POST /api/agent/v1/dispatches/90211/complete
Authorization: Bearer <agentAccess>
X-Job-Token: mzj_…

{"result": "Failed", "outputs": {"meta.packageName": "MyProdDotNetApp.zip"},
 "issues": [{"type": "error", "message": "the agent stopped before the job finished"}]}
```

| Field | Meaning |
|---|---|
| `result` | `Succeeded`, `SucceededWithIssues`, `Failed` or `Canceled`. Anything else is `400 bad_request` |
| `outputs` | The job's non-secret output variables: a JSON object of strings, keyed `<step>.<variable>` ([../expressions.md](../expressions.md#dependencies-and-stagedependencies)). Stored with the dispatch, and read by later jobs and conditions as dependency outputs. At most 64 KiB of JSON. A larger value, or one that is not an object of strings, is dropped: the dispatch gets an `OutputsDropped` warning and the result is still recorded. Secret output variables never go here; they go only through [`POST /dispatches/{id}/variables`](#post-dispatchesidvariables) |
| `issues` | Errors and warnings of the job: `type` (`error` or `warning`), optional `code`, `message`. Added to the dispatch's issues. A code from the table below is cleared, because only the server sets those. The agent sends job-level issues only, such as a stop, a workspace error or dropped reports; a step's issues travel in its timeline record |

Response: `204 No Content`. The server records the result, the outputs and the issues, marks the dispatch started if no heartbeat did, and clears the job token. `complete` never refuses a result because of its outputs, as long as the body fits the 1 MiB request limit; the agent therefore drops outputs over 64 KiB itself, with an `OutputsDropped` warning.

The agent's result is the worst step result (`Skipped` counts as `Succeeded`), `Canceled` after a cancel, and `Failed` with `the agent stopped before the job finished` when a stop or a kill ended a step or left steps unrun. Before it completes, it drains the spool, the records and the variables. Lines it could not send by then give the warning `N log lines were not uploaded`. After any `401` on `timeline`, `logs` or `variables` it sends no `complete`. Since M7 it also wakes the scheduler; for a VM deployment this is the input to the halt rule. See [../deployment-strategies.md](../deployment-strategies.md#6-the-halt-rule).

A `Canceled` result for a dispatch that passed `timeout_at` is stored as `Failed` with a `TimedOut` issue (`the job did not finish within its timeout`) when its run has no cancel request and the dispatch was not asked to cancel before `timeout_at`. A job stopped by its own timeout therefore fails, and a later job with `condition: failed()` runs. A `Canceled` result of a run cancel stays `Canceled`.

`complete` is not repeatable. Once the dispatch is finished, its token is gone, so a second call gets `401 job_token_invalid`. The same answer comes for a missing or wrong job token, another agent's dispatch, and a dispatch the server already failed or requeued. A dispatch id that is not a number is `404 not_found`.

When the server ends a dispatch itself, it sets `result: Failed` and adds one error issue with a code. `OutputsDropped` is a warning on a dispatch the agent completed.

| Issue code | When |
|---|---|
| `AgentLost` | The agent went offline, was deleted or was re-registered while running it; the agent stopped reporting it after it started; or the agent a queued dispatch is pinned to was deleted or stayed offline for 5 minutes. An outcome hook (`on.failure`, `on.success`) waits for its agent until its own wait ends instead ([../deployment-strategies.md](../deployment-strategies.md)) |
| `TimedOut` | It was still running `cancelTimeoutInMinutes` after the server asked it to cancel, at `timeout_at` or for a run cancel (`the job did not stop within its cancel grace after it was asked to cancel`); or the agent reported `Canceled` after `timeout_at` and the run had no cancel request (`the job did not finish within its timeout`) |
| `AgentDisabled` | A queued lifecycle dispatch of a VM deployment target is pinned to an agent that is disabled. It counts as a failed target |
| `TargetRemoved` | A queued dispatch's deployment target is no longer a resource of its environment on the agent it is pinned to: the resource was removed, or the agent re-registered without that environment |
| `PoolNotAllowed` | The project of a queued dispatch's run may no longer use its pool: an administrator changed the pool's settings after the job was queued |
| `SecretMissing` | At claim, a secret of the job could not be read: its variable group is gone, holds no such secret, or does not open with the server's key, or its secret output is not in the run. The issue names the variable and its source, never a value |
| `ConnectionMissing` | At claim, a connection a step of the job names could not be read: it is gone, it is now of a kind the input does not take, it is a git connection that now polls or reports status, or its auth does not open with the server's key. The issue names the connection, never its auth |
| `OutputsDropped` | A warning: the outputs in `complete` were over 64 KiB or not a JSON object of strings, and were not stored |

The server also ends dispatches that never ran without failing them: a queued dispatch of a canceled job, and a lost claim of a canceled run, end `Canceled` with a warning.

## Artifacts: presign and commit

The three artifact routes carry the dispatch id in the body and need the job token, like the job report routes. A token that is not valid for a running dispatch of the agent gets `401 job_token_invalid` before the server touches the object store. A presigned URL is valid for 15 minutes, for one object and one method. Design: ADR 0017.

Publish:

1. The agent packs a folder into a `.tar.gz` in a temporary file under `_temp` while it computes the sha256. A single file is hashed and uploaded as it is, and the requests below also carry `"file": "<its name>"` (`presign` and `commit`).
2. `POST /artifacts/presign` `{"dispatchId": 90207, "op": "put", "artifact": "drop", "size": 48213377}` returns `{url}`. With `"file": "dev-build.zip"` the answer also has `"contentType"`, and the agent sends exactly that `Content-Type` header with the `PUT`, because the URL is signed with it. The key of a file is `<project>/<pipeline>/<runId>/<artifact>/<dispatchId>/<file name>`, and a name that holds a path separator, a control character, `: * ? " < > |`, or is empty, `.`, `..` or over 255 bytes is `400 bad_request`. The URL signs the size, so the store refuses a body of another length. The object key is `<project>/<pipeline>/<runId>/drop/90207.tar.gz`.
3. The agent sends the file with `PUT` to `url`, with `Content-Length` and without any agent header.
4. `POST /artifacts/commit` `{"dispatchId": 90207, "artifact": "drop", "sha256": "5f1c0d…e9", "size": 48213377}` returns `201 Created`. The server checks the stored size with `HeadObject` and inserts the row. `properties`, when sent, is a JSON object whose keys start with `user-`, at most 16 KiB.

Answers:

| Route | Answer | Meaning |
|---|---|---|
| `presign` put | `409 conflict` with `committedBy` and `committedSha256` | The run already holds the name (in any case). When `committedBy` is this dispatch and `committedSha256` is the sha256 of the archive the step just packed, a retried step treats it as published |
| `presign` put | `413 too_large` | The dispatch started 100 uploads, or the run holds 1,000 artifacts |
| `presign` put, `commit` | `400 bad_request` | The name breaks the rules of [../tasks/ArtifactPublish.md](../tasks/ArtifactPublish.md#inputs), the size is over 5 GiB, or `properties` is not valid |
| `commit` | `200 OK` | This dispatch already committed the same sha256 and size; nothing changed |
| `commit` | `409 conflict` | Another dispatch, or another sha256, holds the name |
| `commit` | `400 size_mismatch` | The stored object's size differs from `size`; nothing is recorded |
| `commit` | `410 expired` | The upload is gone or its deletion mark came due: "the upload expired before commit" |

Download:

1. `POST /artifacts/resolve` `{"dispatchId": 90211, "buildType": "current", "artifact": "drop"}` returns `{"runId": 1234, "buildNumber": "20261020.3", "artifacts": [{"name": "drop", "sha256": "5f1c0d…e9", "size": 48213377}]}`. An artifact published as a single file also has `"file": "<its name>"`. The body carries the `ArtifactDownload@1` inputs that pick the run, by name: `buildType` (`current`, `specific` or a pipeline resource alias), `project`, `definition`, `specificBuildWithTriggering`, `buildVersionToDownload`, `branchName`, `pipelineId`, `tags`, `allowPartiallySucceededBuilds`, `allowFailedBuilds`, and `artifact` (empty: every artifact that is not pruned).
2. `POST /artifacts/presign` `{"dispatchId": 90211, "op": "get", "artifact": "drop", "runId": 1234}` returns `{url, sha256, size}`.
3. The agent sends a `GET` to `url`, writes the body to `_temp` while it computes the sha256, compares it with the value resolve returned, checks every entry, then extracts.

The server picks the run (KTD7 of the M9 plan):
- `current` is the run itself. In a redeploy run, made before 2026-12-09, it is the source run.
- Picking by rule (`latest`, `latestFromBranch`) takes only completed runs that are neither pull request runs nor redeploy runs.
- A run reads only runs of its own project (`403`). A pull request run from a fork reads only its own artifacts, and no other run reads a fork run's (`403`). A redeploy run refuses a pick by rule (`403`, "a redeploy deploys only pinned bytes").
- `tags` answers `400`: runs carry no tags. A missing run or artifact, or a pruned artifact, answers `404`.

Sequence diagrams: [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#publish).

## Cache: restore, save and commit

The three cache routes serve `PipelineCache@1` ([../tasks/PipelineCache.md](../tasks/PipelineCache.md)). Like the artifact routes, they carry the dispatch id in the body and need the job token. A key or a restore key is 1 to 1,024 bytes of UTF-8 text. Design: ADR 0020.

A run reads two scopes: its own branch ref (`refs/pull/<n>/head` for a pull request run), then `refs/heads/` plus the pipeline's default branch. It saves only into its own branch scope. The object key is `cache/<pipelineId>/<sha256(scope|key)>/<dispatchId>.tar.gz`.

1. `POST /cache/restore` `{"dispatchId": 90207, "key": "npm|Linux|9f86d0…08", "restoreKeys": ["npm|Linux|"]}` looks for `key` in each scope, then for each restore key, as a prefix, in each scope; the newest entry per prefix wins. A hit returns `{url, key, size, exact}`, where `url` is a presigned `GET` valid for 15 minutes and `exact` is `true` when `key` itself matched. A miss returns `{}`.
2. `POST /cache/save` `{"dispatchId": 90207, "key": "npm|Linux|9f86d0…08", "size": 48213377}` returns `{url}`, a presigned `PUT` of exactly `size` bytes. It returns `{}` when the scope holds the key already: the first save wins, and the agent uploads nothing.
3. `POST /cache/commit` with the same body returns `201 Created` once the stored object has `size` bytes.

Answers:

| Route | Answer | Meaning |
|---|---|---|
| all three | `403 forbidden` | The run is a pull request run from a fork. Its steps make no cache request |
| all three | `400 bad_request` | A key is empty, over 1,024 bytes or not UTF-8, or the size is over 5 GiB |
| `commit` | `200 OK` | This upload was committed already, or another save of the key won; nothing changed |
| `commit` | `400 size_mismatch` | The stored object's size differs from `size`; nothing is recorded |
| `commit` | `410 expired` | The upload is gone or its deletion mark came due |

An entry is deleted `cacheDays` days after its save (7 unless the retention policy says otherwise, `0` sets no limit), and its object soon after. When the policy sets `cacheMaxMb`, the least recently used entries of a pipeline past that size go first ([rest.md](rest.md#retention)).

## GET /tasks/{id}/{version}.zip

Downloads a plugin task bundle, as `application/zip` with its `Content-Length`. `{id}` is the task's UUID from `task.yaml`; `{version}` is the exact version pinned in the job message, for example `/api/agent/v1/tasks/7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11/1.0.0.zip`. An id or version that was never imported is `404 not_found`.

The route takes the agent access token alone, not `X-Job-Token`: any agent may download any imported task. A bundle holds code and the defaults of its manifest, which every project can already run by naming the task, and no secret; the job token would add a per-job check without protecting anything more. The agent downloads with a timeout of 10 minutes and reads at most 100 MiB, the import limit.

The agent checks the zip against `task.sha256` from the job message and caches it at `_work/_tasks/<name>_<id>/<version>.zip`. Each step that runs the task checks the cached zip against `task.sha256` again, downloads it again on a mismatch, and extracts it with the rules of every agent extraction into a new folder under the job's temp folder. Native tasks are built into the agent and need no bundle. See [../plugin-sdk.md](../plugin-sdk.md#agent-cache).

## GET /externals/{name} (post-v1)

Not served, and the agent downloads no externals: the Windows agent binary embeds the git it needs for checkout and uses it when no `git` is on `PATH` ([../agents.md](../agents.md#externals)). Plugin tasks do not use it: the `node` handler takes Node.js 24 from the agent's tool cache, or downloads it there from the upstream mirror ([../plugin-sdk.md](../plugin-sdk.md#execution-handlers)). The design: it downloads a runtime the agent needs from the server, for agents without internet access, and the agent fetches missing ones at startup (TD-101).

## Git smart-HTTP proxy

Agents never hold checkout credentials (ADR 0002); the only git token a job receives is a separate connection a `connection:git` task input names ([Connections](#connections)). Agents fetch through the server, which serves its bare mirrors with `git http-backend`. The proxy denies by default (ADR 0014).

URL: `/api/agent/v1/git/{dispatchId}/{alias}.git/…`, as given in `repositories[].url`. `{alias}` is a repository alias the run pinned: `self` or a repository resource.

Rules:

- **Job-token auth.** The job token goes in `Authorization: Bearer <jobToken>` through `http.extraheader`; the scheme matches in any case. The token must belong to a dispatch that is running, has the `{dispatchId}` of the path, and belongs to a run. Agent access is not needed, and the user API's credentials are not accepted.
- **upload-pack only, protocol v2 only.** Only `GET /git/{dispatchId}/{alias}.git/info/refs?service=git-upload-pack` and `POST /git/{dispatchId}/{alias}.git/git-upload-pack` are served, and both need the header `Git-Protocol: version=2`, which git sends when it speaks protocol v2 (`-c protocol.version=2`).
- **No refs.** An `ls-refs` request is answered with an empty list (`0000`), so no branch or tag name leaves the server. Fetch the pinned SHA by name.
- **Pinned SHAs only.** Every `want` must be the SHA pinned for the alias in the run (`repositories[].sha`), as 40 lowercase hex characters. The other arguments allowed are `have`, `shallow`, `deepen <n>` with `n` from 1 to 99,999,999, `done`, `thin-pack`, `ofs-delta`, `no-progress`, `wait-for-done` and `sideband-all`. `include-tag` is removed from the request, so no tag object is sent. Anything else is refused, including `filter`, `want-ref`, `deepen-relative`, `deepen-since`, `deepen-not` and every command other than `ls-refs` and `fetch`. The only capabilities allowed are `agent`, `session-id` and `object-format=sha1`.
- **Body.** It may be gzip-encoded. It is read whole and may be at most 10 MiB after inflation.
- **Fetched on demand.** A replica that lacks the pinned commit fetches it from the host first: branches and tags, then, for `self` of a pull request run, the pull request's head ref, then the SHA itself.
- **Expiry.** The token stops working at `timeout_at + cancelTimeout` or at complete. `persistCredentials` writes the header into `.git/config`, but the token expires anyway.

Refusals use the error body of [rest.md](rest.md#errors):

| Status | `code` | When |
|---|---|---|
| `400` | `bad_request` | No `Git-Protocol: version=2` header; a body that is not one protocol v2 command request; a `Content-Encoding` other than `gzip`; a command, capability or fetch argument not on the list; a fetch without a `want` |
| `401` | `job_token_invalid` | No `Bearer mzj_…` token, or one that does not belong to a running dispatch of a run with this `{dispatchId}`. Checked first, on every path |
| `403` | `forbidden` | A `want` of a commit the run did not pin for this alias; any `git-receive-pack` request |
| `404` | `not_found` | Any other path or method; an alias the run did not pin; a pinned commit this replica lacks and cannot fetch, because the host no longer has it or cannot be reached. The message names the repository and the SHA |
| `413` | `too_large` | A body over 10 MiB after inflation |

Agent side:

```bash
git init --quiet                    # in the checkout folder, unless it has a .git already
git fetch --no-tags --no-recurse-submodules --depth=<fetchDepth> <proxyUrl> <sha>
git sparse-checkout set --cone -- <dirs>    # or --no-cone -- <patterns>, or disable
git checkout --force --detach <sha>
```

The header `AUTHORIZATION: bearer <jobToken>` reaches git through the `GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_<n>` and `GIT_CONFIG_VALUE_<n>` environment variables, never as an argument, so the token does not show in the process list. The same variables set `protocol.version=2`, an empty `credential.helper`, an empty hooks folder and `core.fsmonitor=false`. `GIT_TERMINAL_PROMPT=0`, `GIT_CONFIG_NOSYSTEM=1` and an empty global configuration keep the host's git configuration and prompts out. The agent passes no `GIT_*` variable of its own environment to git. This needs git 2.31 or later, and 2.35 for a sparse checkout.

- `fetchDepth` defaults to 1. `0` fetches the full history; on a shallow repository the agent sends `--depth=99999999`, because the proxy refuses the depth of `--unshallow`.
- `clean: true` runs `git reset --hard` and `git clean -ffdx` in an existing repository, or empties the folder before `git init`.
- An existing `.git` is reused: stale `*.lock` files are removed, and a header an earlier `persistCredentials` left is removed before the fetch.
- `persistCredentials: true` writes the header into `.git/config` after the checkout, as `http.<proxy URL>.extraheader`, so git sends it to the proxy and to no other host. The token stops working when the job ends.
- `fetchFilter`, `fetchTags: true` and `submodules` other than `false` are compile errors, because the proxy serves only the pinned commit: no partial clone, no tags, no submodules (TD-54).

## Cancel and timeout

When a running dispatch passes `timeout_at`, the watchdog records a cancel request. Every heartbeat of its agent then lists the dispatch in `cancel` until it finishes. If it is still running `cancelTimeoutInMinutes` after the request, the watchdog fails it with `TimedOut` and the message `the job did not stop within its cancel grace after it was asked to cancel`. A run cancel uses the same request, set by the scheduler since M7. An agent that stops a dispatch past `timeout_at` and reports `Canceled` gets `Failed` with `TimedOut` unless the run was canceled ([complete](#post-dispatchesidcomplete)).

The agent treats a heartbeat cancel and its own job timeout alike; it counts `timeoutInMinutes` from the claim. It kills the process trees of the job's steps, then runs the remaining steps whose condition is true with `canceled()` true, such as `condition: always()`. Those steps must end within `cancelTimeoutInMinutes` minus 30 s after the agent saw the cancel, so the report lands before the server's `TimedOut`. When that budget runs out the agent stops the running step and runs no more; a step it never starts gets no record. It completes `Canceled`.

Before it runs any step after a cancel, the agent waits until the step records it has queued are posted. A dispatch the server already failed answers them with `401 job_token_invalid`, and the agent kills the job without running another step or calling `complete`. This is how an agent that comes back after an outage learns that the server failed its dispatch: the heartbeat lists it in `cancel`, and the next report gets `401`.

A stop signal to the agent itself is not a cancel: see [../agents.md](../agents.md#running-jobs).

```mermaid
sequenceDiagram
    participant S as minzo-server
    participant A as minzo-client
    participant P as Step process tree
    Note over S: run canceled, or timeout_at passed
    A->>S: POST /heartbeat {status:"busy", dispatchId:90211}
    S-->>A: {cancel:[90211], drain:false}
    A->>P: Linux: SIGTERM to process group, SIGKILL after 5 s<br/>Windows: close Job Object (kill-on-close)
    A->>S: POST /dispatches/90211/timeline (step canceled)
    A->>S: POST /dispatches/90211/complete {result:"Canceled"}
    Note over S: Canceled past timeout_at without a run cancel → Failed, TimedOut<br/>still running cancelTimeoutInMinutes after the request → fail with TimedOut
```

## Errors, retries and back-off

| Call | Network error or `5xx` | Other errors |
|---|---|---|
| `register` | Retry up to 5 attempts, waiting 1 s and doubling | Any `4xx`: stop, print the server's message, exit 1 |
| `heartbeat` | The first one after start is retried with back-off (1 s up to 60 s, ±20% jitter) until accepted. Later ones wait for the next interval. After 3 failures in a row, log one warning and keep trying. The job keeps running | `401 unauthorized`: the secret was refused; stop and exit 3 |
| `jobs/next` | Back off from 1 s up to 60 s, ±20% jitter; start again from 1 s after a success | `204` is not an error: poll again at once. `401 unauthorized`: exit 3 |
| `timeline`, `logs`, `variables` | Retry with back-off (1 s up to 60 s, ±20% jitter), and also on `404`, `405`, `408` and `429`, which an older replica can answer during an upgrade. Lines wait in the spool. All three are safe to resend. Retries end with the job's report deadline below | Any `401`: the dispatch is over; kill the job and send nothing more, `complete` included. `400`, `413`, `422` and any other `4xx`: drop that post with a job warning and go on |
| `complete` | Retry with back-off until it lands or its deadline passes: the job token's longest life (the claim plus `timeoutInMinutes` plus `cancelTimeoutInMinutes`), 290 s after the first stop signal, or one attempt after a kill | `401 job_token_invalid`: the server has already finished, failed or requeued the dispatch; drop the result. `401 unauthorized`: exit 3. Any other `4xx`: log it and drop the result |
| `presign`, `commit`, `resolve`, `tests`, and the object-store `PUT` and `GET` | Retry up to 5 attempts with back-off, also on `408` and `429`. A retried `PUT` or `GET` asks `presign` for a fresh URL first | `401 job_token_invalid`: the dispatch is over. Any other `4xx` fails the step with the server's message; `409` on a put presign naming this dispatch and the same sha256 is success |
| git proxy | git's own retry; the step fails after it | `401 job_token_invalid`: the dispatch is over. `403`: SHA not pinned, or push attempted. `404`: alias not pinned, or the pinned commit is no longer available |

The server decides whether an agent is lost. The agent never abandons a running job only because heartbeats fail.

The reports of a job (the spool drain) end with the job token's longest life, 275 s after the first stop signal, which leaves 15 s for `complete`, or at once after a kill.

## Open items

Milestone M5 settled the heartbeat `status` values (`idle`, `busy`), a lost claim (requeued unless started; since M7 canceled when it or its run has a cancel request), `complete` (not repeatable; a second call gets `401 job_token_invalid`), the agent's behaviour on `401` (exit 3 on `unauthorized`, drop the job on `job_token_invalid`), and `register` conflicts (re-registering a name always takes the agent over; a resource name taken in an environment is `409 conflict`). See ADR 0013.

- Settled after v1 (2026-10-29), with container jobs: the shapes of `container`, `services` and `targets`, the step fields `target` and `initContainers`, and the `Initialize containers` step ([Containers](#containers), ADR 0030).
- Settled in M12: the shape of `connections` and its delivery at claim ([Connections](#connections)), the `ConnectionMissing` issue code, the `postCache` step field and the `cache` routes.
- Settled in M7: the shape and size limit of `outputs` in `complete`, the issue codes `AgentDisabled`, `TargetRemoved` and `OutputsDropped`, the claim test for deployment targets, and the job message: a `hook` and a `name` on each step, no `job.cycle`, and checkout options passed as written.
- **TBD:** protocol negotiation when a server and an agent differ in version (`/v2` alongside `/v1`). In v1 they ship together.
- Settled after v1 (2026-10-29), with plugin tasks: `/tasks` downloads take agent access alone, not `X-Job-Token` ([GET /tasks/{id}/{version}.zip](#get-tasksidversionzip)), and the plugin step fields `task.id`, `task.sha256`, `task.execution`, `task.minimumAgentVersion` and `task.inputTypes` (ADR 0029).
- Settled in M14e: the timeline record fields `kind` and `inputs`, the standard records at seq 0 and `steps+1` and their log lines, the limits `MaxRecordInputs` (50) and `MaxInputValue` (4 KiB), and the message fields `job.pool` and `run.attempt`. All are additions to `v1`, and an older agent or server keeps working ([Standard records](#standard-records)).
- Settled in M8: log line numbers start at 1; `variables` takes secret variables only; the limits and answers of `timeline`, `logs` and `variables` ([Job report answers](#job-report-answers)); the job message's `job.workspace` and `readOnlyVariables`; an agent that comes back learns that the server failed its dispatch from the heartbeat's `cancel` list and the `401` on its next report ([Cancel and timeout](#cancel-and-timeout)); fetch filters, tags and submodules are compile errors.
