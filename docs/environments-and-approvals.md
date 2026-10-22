# Environments and approvals

> Status: environments and their VM resources are implemented in milestone M5, and deployments select their targets from them since M7. Checks, approvals and locks are design specification (M10).

Environments are server-side deployment targets. Each one holds VM resources (agents with tags) and an ordered list of checks. This document covers resources, the four check kinds, the "Pending Approval" gate and the "Approve & Release" flow.

Related: [deployment-strategies.md](deployment-strategies.md), [agents.md](agents.md), [rbac.md](rbac.md), [api/rest.md](api/rest.md), [runbooks/approve-production-release.md](runbooks/approve-production-release.md).

## Contents

1. [Concepts](#1-concepts)
2. [VM resources](#2-vm-resources)
3. [Checks](#3-checks)
4. [The "Pending Approval" lifecycle](#4-the-pending-approval-lifecycle)
5. [Who can approve](#5-who-can-approve)
6. [Reject and timeout](#6-reject-and-timeout)
7. [The "Approve & Release" UI flow](#7-the-approve--release-ui-flow)
8. [Audit](#8-audit)
9. [Why checks are never in YAML](#9-why-checks-are-never-in-yaml)
10. [Open items](#10-open-items)

## 1. Concepts

| Concept | Stored in | Notes |
|---|---|---|
| Environment | `environments` | A name, unique per project (`staging`, `production`). Pipelines reference it by name in a `deployment` job. Written `project/environment` where the project is not implied, for example in a registration token |
| Resource | `environment_resources` | One VM: an agent plus a set of tags, named after the agent. Unique per (environment, agent), and its name unique per environment ignoring case |
| Check | `environment_checks` | `kind` + `config` (JSON) + `ordinal`. Kinds: `branch_control`, `required_template`, `approval`, `exclusive_lock` |
| Approval | `approvals`, `approval_decisions` | Created when a stage reaches an `approval` check |
| Lock | `environment_locks` | At most one holder (run, stage) per environment |

Managing environments, resources and checks needs `environments.manage` (Admin). Reading them needs `*.read` (every role). Both are judged in the environment's project; a caller who cannot read that project gets `404`. See [rbac.md](rbac.md).

Create an environment:

```bash
curl -sS https://ci.example.internal/api/environments \
  -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
  -H "Content-Type: application/json" \
  -d '{"name": "production", "project": "platform"}'
```

```json
{"id": 7, "project": "platform", "name": "production", "resources": 0, "createdAt": "2026-10-20T08:40:02Z"}
```

The environment name follows the project name rule: 1 to 64 characters from `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. A count of checks is added with the checks in M10.

## 2. VM resources

A VM joins an environment when its agent registers. The agent stays a member of its pool; the environment resource is an extra membership. Registration never creates an environment; create it first.

```bash
ci-agent configure --url https://ci.example.internal --token rt_xxx \
  --pool windows-iis-prod --name web-01 \
  --environment production --tags iis,web
```

The agent sends this in `POST /api/agent/v1/register`:

```json
{
  "token": "rt_xxx",
  "name": "web-01",
  "pool": "windows-iis-prod",
  "environments": [ {"name": "production", "tags": ["iis", "web"]} ],
  "os": "Windows", "arch": "X64", "version": "1.0.0",
  "capabilities": {"Agent.OS": "Windows",
                   "powershell": "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe"}
}
```

The server then:

1. Resolves `production` among the registration token's `allowedEnvironments`, for example `platform/production`. A bare name must match exactly one entry (`400` otherwise); a `project/environment` name must be listed as written. A name the token does not allow gets `403`; an environment that does not exist gets `404`.
2. Inserts or updates the `environment_resources` row: environment `platform/production`, the agent, name `web-01`, tags `{iis,web}`. A resource of another agent with that name in the environment gets `409`.
3. Removes the agent's resources in environments it did not request, so a re-registration leaves the agent in exactly the environments it names.

Rules:

- The resource name is the agent name. Name your agents so they sort well (`web-01`, not `web-1`). Rolling batches follow name order. See [deployment-strategies.md](deployment-strategies.md#2-target-selection).
- One agent is at most one resource per environment. The register body takes an array, so one agent can join several environments; `ci-agent configure` takes one `--environment`.
- Admins can edit tags or remove a resource later (UI: Environments, or the API below). Both are audited (`environment.resource.update`, `environment.resource.remove`). A change applies to jobs that start after it. Running jobs keep their target snapshot, but a removed target fails in them (see [Resources in deployments](#resources-in-deployments)).
- A removed resource comes back only when its agent re-registers with that environment.
- A deployment selects the resources that carry **all** of its `tags`.

Edit tags and remove a resource:

```bash
# retag web-01
curl -sS -X PATCH https://ci.example.internal/api/environments/7/resources/31 \
  -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
  -H "Content-Type: application/json" -d '{"tags": ["iis", "web", "eu"]}'

# remove web-04 from the environment (the agent stays in its pool)
curl -sS -X DELETE https://ci.example.internal/api/environments/7/resources/34 \
  -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci"
```

### Resources in deployments

Since M7 a VM deployment takes its targets from the environment's resources when the job starts, and rolls out to them in batches ([deployment-strategies.md](deployment-strategies.md#2-target-selection)):

- **Selection.** The targets are the resources, in the run's project, that carry all the job's `tags`, narrowed by `resourceName` or `resourceId`, sorted by name. No target, or an enabled target whose agent is offline, fails the job before any dispatch.
- **Disabled agents.** A resource whose agent is disabled is left out, with a warning on the job that names it. When an agent is disabled while its target's lifecycle dispatch is queued, the watchdog fails that dispatch with `AgentDisabled`, and the rollout halts.
- **Membership at claim.** A target's dispatch is pinned to the target's agent and is offered only while the resource still belongs to that agent. The claim checks it under a lock in the same statement. An agent that re-registers without the environment loses the resource, and with it the pinned work. So a token without `production` cannot take over a production target's dispatches by re-registering its name.
- **Removed targets.** A resource removed, or moved to another agent, while its dispatch is queued fails that dispatch with `TargetRemoved`. One removed before its batch is created gets a `Failed` row with `TargetRemoved`. Either way the target counts as failed and the rollout halts.
- **Forks.** A run from a fork cannot deploy, and none of its jobs runs on an agent that is a resource of any environment, until the checks of M10 exist ([security.md](security.md#pull-requests-from-forks)).

The stage gate exists since M7, but no environment has checks yet, so every stage passes it. Checks, approvals, the exclusive lock and `lockBehavior` take effect in M10 ([section 3](#3-checks)).

## 3. Checks

Checks are server configuration. Admins set them through the API or the UI checks editor. Pipeline YAML cannot add, change or remove them.

### When checks run

The scheduler runs the checks when a stage is ready to start: its dependencies are final, its condition is true, and a manual trigger (if set) has fired. It evaluates the checks of **every environment used by the stage**, in order:

```
for check in checks(environments used by stage) ordered:
    branch_control:    Build.SourceBranch must match the allowed list        -> fail => stage failed
    required_template: plan.templates_used must include an allowed entry     -> fail => stage failed
    approval:          ensure approvals row; pending => waiting_approval ("Pending Approval");
                       rejected => stage failed; expired => stage skipped
    exclusive_lock:    INSERT environment_locks ON CONFLICT DO NOTHING;
                       held => lockBehavior: sequential = wait, runLatest = cancel older waiting runs
-> stage running; its ready jobs start
```

Checks are ordered by `ordinal`, which is their position in the array you POST. The reference order is `branch_control`, `required_template`, `approval`, `exclusive_lock`. With it, a rejected branch never asks a human, and nobody holds the lock while waiting for approval.

The production configuration from the examples. The same payload ships as [examples/environment-checks/production.json](../examples/environment-checks/production.json):

```http
POST /api/environments/production/checks
Content-Type: application/json
X-Requested-With: ci

[
  {"kind": "branch_control",    "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}},
  {"kind": "required_template", "config": {"repository": "platform/pipeline-templates",
                                           "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}},
  {"kind": "approval",          "config": {"approverRoles": ["release_manager", "admin"],
                                           "approverUsers": [],
                                           "minApprovals": 1, "allowRequester": false,
                                           "timeoutMinutes": 1440,
                                           "instructions": "Check the change ticket before releasing to production."}},
  {"kind": "exclusive_lock",    "config": {}}
]
```

Outcome vocabulary used in the tables below:

- **pass**: the check is satisfied; the next check runs.
- **fail**: the stage fails, so the run fails.
- **pending**: the stage waits; the scheduler re-evaluates on the next event or 2 s tick.
- **expired**: the wait timed out.

### branch_control

Allows the stage only for runs built from listed branches. It matches `Build.SourceBranch` (the full ref, for example `refs/heads/main`). `*` is a wildcard, as in triggers.

Config schema:

```json
{
  "type": "object",
  "required": ["allowedBranches"],
  "properties": {
    "allowedBranches": {"type": "array", "items": {"type": "string"}, "minItems": 1}
  },
  "additionalProperties": false
}
```

Example:

```json
{"kind": "branch_control", "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}}
```

| Outcome | When | Effect |
|---|---|---|
| pass | `Build.SourceBranch` matches an entry | Next check |
| fail | No entry matches (for example `refs/heads/feature/x`) | Stage `failed`, run `failed` |
| pending | n/a | n/a |
| expired | n/a | n/a |

On a redeploy, the branch is the source run's branch. See [artifacts-and-redeploy.md](artifacts-and-redeploy.md#what-still-runs).

### required_template

Allows the stage only if the run's compiled plan used an approved template. The compiler records every template file it expanded as `templates_used[] {alias, path, sha}`, together with the pinned ref of each repository.

The check passes when `templates_used` holds an entry from repository `repository`, with a path in `paths`, at a ref that matches one of `refs`.

Config schema:

```json
{
  "type": "object",
  "required": ["repository", "paths", "refs"],
  "properties": {
    "repository": {"type": "string"},
    "paths": {"type": "array", "items": {"type": "string"}, "minItems": 1},
    "refs":  {"type": "array", "items": {"type": "string"}, "minItems": 1}
  },
  "additionalProperties": false
}
```

Example:

```json
{"kind": "required_template",
 "config": {"repository": "platform/pipeline-templates",
            "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}}
```

| Outcome | When | Effect |
|---|---|---|
| pass | The app pipeline extends `pipelines/dotnet-iis.yml@templates` with `ref: refs/tags/v3.2.0` | Next check |
| fail | Template not used, wrong repository, or ref not allowed (for example `refs/heads/main`) | Stage `failed`, run `failed` |
| pending | n/a | n/a |
| expired | n/a | n/a |

With `refs: ["refs/tags/v*"]`, a pipeline that pins the template repo to a branch fails. This is why both app examples pin `ref: refs/tags/v3.2.0`, and why [examples/environment-checks/production.json](../examples/environment-checks/production.json) lists both `pipelines/dotnet-iis.yml` and `stages/deploy-docker.yml` in `paths`.

### approval

Holds the stage in **Pending Approval** until enough authorised people approve it.

Config schema:

```json
{
  "type": "object",
  "properties": {
    "approverRoles":  {"type": "array", "items": {"enum": ["admin", "release_manager", "developer", "viewer"]}},
    "approverUsers":  {"type": "array", "items": {"type": "string"}},
    "minApprovals":   {"type": "integer", "minimum": 1},
    "allowRequester": {"type": "boolean"},
    "timeoutMinutes": {"type": "integer", "minimum": 1},
    "instructions":   {"type": "string"}
  },
  "additionalProperties": false
}
```

| Field | Meaning |
|---|---|
| `approverRoles` | Roles whose members may approve |
| `approverUsers` | Individual users who may approve |
| `minApprovals` | Distinct approvals needed |
| `allowRequester` | `true` lets the user who queued the run approve it |
| `timeoutMinutes` | Time until the approval expires. `expires_at = requested_at + timeoutMinutes` |
| `instructions` | Shown to approvers in the inbox |

Example:

```json
{"kind": "approval",
 "config": {"approverRoles": ["release_manager", "admin"], "minApprovals": 1,
            "allowRequester": false, "timeoutMinutes": 1440,
            "instructions": "Check the change ticket before releasing to production."}}
```

| Outcome | When | Effect |
|---|---|---|
| pass | Approvals reach `minApprovals` | Approval `approved`; next check |
| fail | Any authorised approver rejects | Approval `rejected`; stage `failed`, run `failed` |
| pending | Fewer than `minApprovals`, not expired | Stage `waiting_approval` ("Pending Approval") |
| expired | `expires_at` passed | Approval `expired`; stage `skipped` |

### exclusive_lock

Allows one stage at a time to deploy into the environment. It has no config.

Config schema:

```json
{"type": "object", "additionalProperties": false}
```

Example:

```json
{"kind": "exclusive_lock", "config": {}}
```

The stage takes the lock with `INSERT INTO environment_locks ... ON CONFLICT DO NOTHING`. It releases the lock when all its jobs are final.

| Outcome | When | Effect |
|---|---|---|
| pass | No holder: the insert succeeds | Stage `running`; it holds the lock |
| fail | n/a | n/a |
| pending | Another run holds the lock, `lockBehavior: sequential` | Stage waits until the lock is free |
| pending | Another run holds the lock, `lockBehavior: runLatest` | Older runs waiting for this lock are canceled; this run waits |
| expired | n/a | n/a |

See [deployment-strategies.md](deployment-strategies.md#10-lockbehavior-interplay).

## 4. The "Pending Approval" lifecycle

When the scheduler reaches an `approval` check:

1. It inserts an `approvals` row: run, stage, environment, check, `status = pending`, `requested_by` (the run's requester), `expires_at`.
2. It sets the stage status to `waiting_approval`. The UI shows "Pending Approval".
3. It notifies the SPA approvals inbox. Email and webhook notification are a later add-on.
4. Approvers decide through the inbox or the API.
5. When the approval reaches `minApprovals`, it becomes `approved` and the scheduler gets a `NOTIFY`. The stage moves on to the next check.

```mermaid
stateDiagram-v2
    [*] --> pending: stage reaches approval check
    pending --> pending: approve (count < minApprovals)
    pending --> approved: approve (count reaches minApprovals)
    pending --> rejected: any authorised reject
    pending --> expired: watchdog, now > expires_at
    approved --> [*]: stage continues to next check
    rejected --> [*]: stage failed, run failed
    expired --> [*]: stage skipped
```

Stage status as seen in the UI:

```mermaid
stateDiagram-v2
    [*] --> pending
    pending --> waiting_approval: approval check reached
    waiting_approval --> running: approved (and lock acquired)
    waiting_approval --> failed: rejected
    waiting_approval --> skipped: expired
    running --> [*]
    failed --> [*]
    skipped --> [*]
```

## 5. Who can approve

`POST /api/approvals/{id}/approve` runs these checks in order:

1. The caller has the RBAC permission `releases.approve` (Admin, Release Manager). Otherwise `403 forbidden`.
2. The caller is in the check's `approverRoles` or `approverUsers`. Otherwise `403 forbidden`.
3. The caller is not the run's requester (`runs.requested_by`), unless `allowRequester` is `true`. Otherwise `409 conflict`.
4. The decision is inserted. One decision per user per approval; a second one gets `409 conflict`.
5. If the approval count reaches `minApprovals`, the approval becomes `approved` and the scheduler is notified.
6. The audit log entry is written.

Both conditions 1 and 2 must hold. Listing `developer` in `approverRoles`, or a Developer user in `approverUsers`, has no effect: that user lacks `releases.approve`.

| Caller | `releases.approve` | In approver list | Requester | Result |
|---|---|---|---|---|
| Developer | no | any | any | `403 forbidden` |
| Viewer | no | any | any | `403 forbidden` |
| Release Manager, role listed | yes | yes | no | `200`, decision counted |
| Release Manager who queued the run, `allowRequester: false` | yes | yes | yes | `409 conflict` (self-approval) |
| Release Manager who queued the run, `allowRequester: true` | yes | yes | yes | `200`, decision counted |
| Admin, only `release_manager` listed | yes | no | no | `403 forbidden` |
| Approver who already decided | yes | yes | no | `409 conflict` |

Project-scoped roles override global roles. A user who is a Release Manager in project `platform` can approve `platform` releases even if their global role is Developer. See [rbac.md](rbac.md#project-scoped-vs-global-roles).

For a redeploy, the requester is the user who clicked Redeploy: since M9 the redeploy run's `requestedBy` and `Build.RequestedFor` name that user. The approval runs again; a previous approval of the source run does not carry over. Until M10 builds the checks, a redeploy deploys without approval, like any run.

## 6. Reject and timeout

**Reject.** `POST /api/approvals/{id}/reject` with a comment. The same rules 1 to 3 apply. One authorised reject sets the approval to `rejected`, even if `minApprovals` is above 1 and others already approved. The stage fails, so the run fails.

```bash
curl -sS -X POST https://ci.example.internal/api/approvals/512/reject \
  -H "Authorization: Bearer $CI_API_TOKEN" -H "X-Requested-With: ci" \
  -H "Content-Type: application/json" \
  -d '{"comment": "CAB-2291 not approved yet."}'
```

**Timeout.** The watchdog runs every 15 s. An approval past `expires_at` becomes `expired`, and the stage becomes `skipped`. Stages that depend on it are skipped by the default `succeeded()` condition. To release later, queue a new run, or redeploy the run. See [runbooks/redeploy-previous-build.md](runbooks/redeploy-previous-build.md).

`timeoutMinutes` is separate from `ManualApproval@1`. That task pauses a `pool: server` job, is written in YAML, and has its own `onTimeout` input. See [tasks/ManualApproval.md](tasks/ManualApproval.md).

## 7. The "Approve & Release" UI flow

1. The approver opens **Approvals** in the SPA. The inbox lists `GET /api/approvals?status=pending` for the approver.
2. Each card shows:
   - pipeline, build number, branch and commit
   - environment and stage
   - who requested the run, and when the approval expires
   - the check's `instructions`, for example "Check the change ticket before releasing to production."
   - a **Redeploy** badge when `Build.IsRedeploy` is `True`, with the source build number
   - links to the run, its artifacts and the stage graph
3. The approver reviews the run, then clicks **Approve & Release** and adds an optional comment. The SPA calls `POST /api/approvals/{id}/approve`.
4. With `minApprovals: 2`, the card shows "1 of 2 approvals" until a second approver decides.
5. When the count is reached, the stage leaves "Pending Approval". It may still wait for the environment lock, then it starts.
6. **Reject** asks for a comment and calls `POST /api/approvals/{id}/reject`.
7. Errors appear on the card: `403` ("You are not an approver for production"), `409` ("You requested this run and cannot approve it").

Request and response:

```http
POST /api/approvals/512/approve
Content-Type: application/json
X-Requested-With: ci

{"comment": "CAB-2291 approved. Releasing 20261020.3."}
```

```json
{
  "id": 512,
  "runId": 1234,
  "stage": "Deploy_production",
  "environment": "production",
  "status": "approved",
  "minApprovals": 1,
  "decisions": [
    {"user": "rm.lee", "decision": "approve", "comment": "CAB-2291 approved. Releasing 20261020.3.",
     "at": "2026-10-20T09:12:44Z"}
  ],
  "requestedBy": "dev.tan",
  "requestedAt": "2026-10-20T08:40:02Z",
  "expiresAt": "2026-10-21T08:40:02Z"
}
```

## 8. Audit

Every decision writes an `audit_log` row: actor, action, target type `approval`, target id, and data (run, stage, environment, decision, comment). Every denied mutation is logged as well, so a Developer's `403` attempt and a requester's `409` attempt both leave a trace. Expiry is recorded with the system as actor. See [rbac.md](rbac.md#audit-log) for the event list.

Changes to checks and resources are audited too: who changed which check of which environment, with the old and new config.

## 9. Why checks are never in YAML

Checks live on the environment, in server configuration (ADR 0004, see [adr/](adr/)).

- **A YAML edit cannot remove the gate.** If the approval lived in `pipeline.yml`, anyone who can push a branch could delete it and deploy. Environment checks apply whatever the YAML says.
- **Branch control stops unreviewed code.** A feature branch that edits the deploy stage still fails `branch_control` before it reaches production.
- **Required template stops custom deploy logic.** Teams cannot replace the vetted template with their own steps and still deploy to production.
- **The redeploy guard is server-side too.** Redeploys go through the same checks. See [artifacts-and-redeploy.md](artifacts-and-redeploy.md).

`ManualApproval@1` is a YAML task. It is useful for a pause in an agentless job, but it is not a control: whoever edits the YAML can remove it. Use the environment `approval` check for production gates.

## 10. Open items

- **TBD:** whether the server enforces the kind order (`branch_control`, `required_template`, `approval`, `exclusive_lock`) or follows `ordinal` as given.
- **TBD:** whether `POST /api/environments/{id}/checks` replaces the whole list (assumed here) or appends. The §12.13 example addresses the environment by name; whether `{id}` also accepts a name is TBD.
- **TBD:** defaults and required fields of the `approval` config (proposed: at least one of `approverRoles` / `approverUsers`; `minApprovals` default 1).
- **TBD:** whether `approverUsers` holds usernames (as shown) or user ids.
- **TBD:** creating an environment at agent registration. M5 refuses an environment that does not exist with `404`.
- **TBD:** joining several environments from the CLI. M5's `ci-agent configure` takes one `--environment`; the register API takes a list.
- **TBD:** what happens to a pending approval when the run is canceled.
- **TBD:** the requester of a webhook-triggered run, for the self-approval rule (`requested_by` mapping from the git host user).
- **TBD:** a timeout for stages that wait on `exclusive_lock`.
- **TBD:** whether `Build.SourceBranch` of a pull-request run can ever pass `branch_control`.
