# Environments and approvals

> Status: environments and their VM resources are implemented in milestone M5, and deployments select their targets from them since M7. Checks, approvals and locks are implemented in milestone M10 (ADR 0018). The web UI's checks editor ships in M14; since M14b approvals are decided on the run page and the environment page has Deployments, Approvals and checks, and Resources tabs, plus a Settings tab for `environments.edit` (sections 3 and 7, [web-ui.md](web-ui.md#8-environments)).

Environments are server-side deployment targets. Each one holds VM resources (agents with tags), pool resources (whole pools, whose agents carry the tags they registered with) and an ordered list of checks. This document covers resources, the four check kinds, the "Pending Approval" gate and the approve flow on the run page.

Related: [deployment-strategies.md](deployment-strategies.md), [agents.md](agents.md), [rbac.md](rbac.md), [api/rest.md](api/rest.md), [runbooks/approve-production-release.md](runbooks/approve-production-release.md).

## Contents

1. [Concepts](#1-concepts)
2. [VM and pool resources](#2-vm-and-pool-resources)
3. [Checks](#3-checks)
4. [The "Pending Approval" lifecycle](#4-the-pending-approval-lifecycle)
5. [Who can approve](#5-who-can-approve)
6. [Reject and timeout](#6-reject-and-timeout)
7. [The approve UI flow](#7-the-approve-ui-flow)
8. [Audit](#8-audit)
9. [Why checks are never in YAML](#9-why-checks-are-never-in-yaml)
10. [Open items](#10-open-items)

## 1. Concepts

| Concept | Stored in | Notes |
|---|---|---|
| Environment | `environments` | A name, unique per project (`staging`, `production`), a `position` in the project's delivery path, a `production` flag and a keep-releases count ([Keep releases](#keep-releases)). Pipelines reference it by name in a `deployment` job. Written `project/environment` where the project is not implied, for example in a registration token |
| Resource | `environment_resources` | One VM (an agent plus a set of tags, named after the agent) or, since migration 0067, one pool (named after the pool, without tags). Exactly one of the agent and the pool is set. Unique per (environment, agent) and per (environment, pool), and its name unique per environment ignoring case, across both kinds |
| Agent tags | `agents` | The tags an agent registered with (migration 0068). `resourceType: pool` deployments select the pool's agents by them, in every environment |
| Check | `environment_checks` | `kind` + `config` (JSON) + `ordinal`. Kinds: `branch_control`, `required_template`, `approval`, `exclusive_lock` |
| Approval | `approvals`, `approval_decisions` | Created when a stage reaches an `approval` check |
| Lock | `environment_locks` | At most one holder (run, stage) per environment |

Creating an environment needs `environments.create`, setting its production flag or keep-releases count or reordering the project's delivery path `environments.edit`, editing its checks `environments.checks.edit`, editing or removing its resources `environments.resources.edit`, and deleting it `environments.delete` (all Admin only by default). Adding a pool resource needs `environments.resources.edit` in the project **and** `environments.pools.add`, because it changes how that organization-wide pool's agents may be used by fork runs of every project. Reading them needs `environments.view` (every built-in role except Own). All are judged in the environment's project; a caller who cannot read that project, or holds `environments.view` only at Own and did not create the environment, gets `404`. See [rbac.md](rbac.md).

Create an environment:

```bash
curl -sS https://ci.example.internal/api/environments \
  -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
  -H "Content-Type: application/json" \
  -d '{"name": "production", "project": "platform", "production": true}'
```

```json
{"id": 7, "project": "platform", "name": "production", "position": 2, "production": true,
 "resources": 0, "createdAt": "2026-10-20T08:40:02Z", "keepReleases": null, "lastDeployment": null}
```

The environment name follows the project name rule: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It keeps the case typed and is unique in its project without regard to case, so a job's `environment: Staging` finds the environment stored as `staging` and its run records that spelling. This answer carries no count of checks (TD-82).

### The delivery path

An environment carries two fields that describe where it sits in the project's deployment order, so that a page can draw the path left to right and count production deploys without reading names (migration 0039):

- `position` is its place in that order, from 1. A new environment is appended: the server gives it one more than the highest position in its project, and a client cannot choose it at creation. Two environments of a project may share a position, so the order is `(position, id)` and no reorder can collide halfway through. `GET /api/environments` stays in id order, because its page cursor is the id; a client sorts the items it received. `GET /api/projects/{p}/deployments/current` returns its columns already in `(position, id)` order.
- `production` says that a deploy here is a production deploy, and it is what the Dashboard's production deploys figure is counted by. It is a flag rather than a name match because a project may call its production environment `prod`, `live` or anything in another language. It is a boolean, not a kind, so a project with regional production environments can mark several of them.

On upgrade, migration 0039 backfills both. Positions follow creation order with the production environments last, which is right for the usual project that created production first and added staging afterwards. The production flag is set only where the name is exactly `production`, `prod`, `prd` or `live`, ignoring case: `preprod`, `pre-production`, `non-prod` and `prod-eu` are **not** flagged, because a wrong flag here would make the production deploys figure wrong and mislead a reader about what is live. A project whose environments match none of those names comes out of the upgrade with no production environment at all.

Both fields can be changed afterwards, with `environments.edit` (since 2026-11-23). `PATCH /api/environments/{id}` sets one environment's `production` flag, which is how a project the backfill left with no production environment says which one it is. `PUT /api/projects/{p}/environments/order` takes the project's environment ids in their new order and renumbers them from 1 in one transaction, so no reader ever sees half a reorder; the list must name each of the project's environments exactly once, and anything else is refused before a row is written. An environment created after the upgrade is still appended, which puts it after the project's production environment until the path is reordered.

### Keep releases

An environment can keep more than its current release (ADR 0061). The Settings tab's **Keep releases**, or `keepReleases` in `PATCH /api/environments/{id}`, says how many of the newest passing releases of each pipeline to it are kept, from 0 to 1000. Retention then neither prunes their artifacts nor deletes their runs. Empty (`null`) inherits the project's or the global default when the environment is a production one, else 1. The current release is always kept ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#retention-leases)).

### Deleting an environment

`DELETE /api/environments/{id}` removes an environment and its checks (since 2026-12-08). Its past deployments stay in the runs' history, by the environment's name. The delete is refused with `409` while:

- a deployment to it is queued or running (`active_deployment`)
- a deployment holds its lock or waits for it (`environment_locked`)
- it has approval history (`approval_history`)
- it has resources (`environment_in_use`). `?force=true`, with the environment's name as `confirm` in the body, detaches them first; the agents stay in their pools

## 2. VM and pool resources

A VM joins an environment when its agent registers. The agent stays a member of its pool; the environment resource is an extra membership. Registration never creates an environment; create it first.

```bash
MINZO_TOKEN=mz_xxx minzo-client configure --url https://ci.example.internal \
  --pool windows-iis-prod --name web-01 \
  --environment production --tags iis,web
```

The agent sends this in `POST /api/agent/v1/register`:

```json
{
  "token": "mz_xxx",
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
- One agent is at most one resource per environment. The register body takes an array, so one agent can join several environments; `minzo-client configure` takes one `--environment`.
- Admins can edit tags or remove a resource later (UI: Environments, or the API below). Both are audited (`environment.resource.update`, `environment.resource.remove`). A change applies to jobs that start after it. Running jobs keep their target snapshot, but a removed target fails in them (see [Resources in deployments](#resources-in-deployments)).
- A removed resource comes back only when its agent re-registers with that environment.
- A deployment selects the resources that match **every** rule of its `tags`: a tag, `'!tag'`, `none` or `'!none'` ([yaml-reference.md](yaml-reference.md#tag-rules)). So `none` cannot be a resource's tag, and a tag cannot start with `!` or contain `,` or `$(`.

Edit tags and remove a resource:

```bash
# retag web-01
curl -sS -X PATCH https://ci.example.internal/api/environments/7/resources/31 \
  -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
  -H "Content-Type: application/json" -d '{"tags": ["iis", "web", "eu"]}'

# remove web-04 from the environment (the agent stays in its pool)
curl -sS -X DELETE https://ci.example.internal/api/environments/7/resources/34 \
  -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo"
```

### Pool resources

An admin can add a whole pool to an environment instead of registering each agent with `--environment`. A deployment with `resourceType: pool` then reaches the pool's agents ([deployment-strategies.md](deployment-strategies.md#pool-targets)). Agents that join the pool later are included without any change.

- **Adding.** On the environment's Resources tab, **Add pool** picks one or more pools that are not already resources there; each becomes a resource of its own. It needs `environments.resources.edit` on the project and `environments.pools.add`. The pool resource is named after its pool, so it cannot share a name with an agent resource of the same environment. An agent is a resource of an environment once: a pool whose agents are already resources there is refused until they are removed, and an agent that registers with an environment that holds its pool joins through the pool, with no resource of its own.
- **Tags.** A pool resource has no tags. Each agent carries the tags it registered with (`minzo-client configure --tags`, or the install script), the same in every environment its pool is a resource of. The web UI shows them and cannot change them; to change them, register the agent again with the new `--tags`.
- **Removing.** **Remove** takes the pool resource out of the environment and leaves its agents in their pool, with their tags.
- **Pool delete.** A pool that is a resource of any environment cannot be deleted, plain or forced, until it is removed from those environments. The refusal names them ([api/rest.md](api/rest.md#delete-apipoolsid)).
- **Forks.** The agents of a pool that is a resource of an environment are barred from fork runs of other environments, as VM resources are (see [Resources in deployments](#resources-in-deployments)). A pool that runs fork pull requests should not be added to an environment.
- **Audit.** Adding a pool resource is audited as `environment.resource.add`. Removing it is audited as `environment.resource.remove`. An agent's tags are in its `agent.register` and `agent.reregister` rows.

Add a pool. Its agents are tagged where they run:

```bash
# add pool 4 (linux-web) to environment 7
curl -sS -X POST https://ci.example.internal/api/environments/7/resources \
  -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
  -H "Content-Type: application/json" -d '{"poolId": 4}'

# on the agent's machine: tag it web
MINZO_TOKEN=mz_xxx minzo-client configure --url https://ci.example.internal --pool linux-web --tags web
```

### Resources in deployments

Since M7 a VM deployment takes its targets from the environment's resources when the job starts, and rolls out to them in batches ([deployment-strategies.md](deployment-strategies.md#2-target-selection)):

- **Selection.** The targets are the resources, in the run's project, that match every rule of the job's `tags`, narrowed by `resourceName` or `resourceId`, sorted by name. With `resourceType: pool` they are the agents of the pool resources instead, sorted by agent name. No target, or an enabled target whose agent is offline, fails the job before any dispatch, unless the job sets `offlineTargets: skip` ([deployment-strategies.md](deployment-strategies.md#offline-targets)).
- **Disabled agents.** A resource whose agent is disabled is left out, with a warning on the job that names it. When an agent is disabled while its target's lifecycle dispatch is queued, the watchdog fails that dispatch with `AgentDisabled`, and the rollout halts.
- **Membership at claim.** A target's dispatch is pinned to the target's agent and is offered only while the resource still belongs to that agent, or for a pool target, while the agent is still in that pool resource's pool. The claim checks it under a lock in the same statement. An agent that re-registers without the environment loses the resource, and with it the pinned work. So a token without `production` cannot take over a production target's dispatches by re-registering its name.
- **Removed targets.** A resource removed, or moved to another agent, while its dispatch is queued fails that dispatch with `TargetRemoved`. One removed before its batch is created gets a `Failed` row with `TargetRemoved`. Either way the target counts as failed and the rollout halts.
- **Forks.** A run from a fork deploys through its stage's checks like any run. Its dispatches are offered only to an agent that is a resource of no environment other than those its stage deploys to, either itself or through its pool; the claim checks it in the same statement, so an agent that joins another environment while the dispatch waits cannot take it. A queued fork dispatch pinned to an agent that the rule now bars fails with `TargetRemoved` at the watchdog's next pass ([security.md](security.md#pull-requests-from-forks)).

### Normal jobs on the agents of an environment

An agent that is a resource of an environment, itself or through its pool, takes only the jobs of stages that deploy to that environment. Such a stage has passed the environment's checks, so its normal jobs may run there too. Every other job, such as a build in a stage without a deployment, is never given to that agent: without this rule, a build could reach a production machine with no approval.

- **A pool with other agents.** The job runs on an agent of the pool that belongs to no environment, or waits for one.
- **A pool with only such agents.** The job fails when it starts, with "pool '`<name>`' has no agent for this job".
- **An agent of several environments.** It takes a job without a target only when the stage deploys to every one of them. A deployment that picks its targets from the environment's resources (`resourceType`) is not limited this way: it reaches exactly the machines the environment lists.
- **Allowing it.** For a pool that builds and deployments share, turn on **Allow normal jobs on agents that belong to an environment** in the pool's **Settings** (Pools and agents, Pools), or send [`PATCH /api/pools/{id}`](api/rest.md#patch-apipoolsid). A build then reaches those machines without the environment's checks, so give production its own pool instead. Runs from forks stay barred either way.
- **At the upgrade.** Migration 0080 leaves the setting off for every pool. Jobs already queued keep the old rule. Before you upgrade, list the pools this touches:

  ```sql
  SELECT p.name AS pool, count(*) AS agents, count(*) FILTER (WHERE e.n > 0) AS environment_agents
  FROM pools p JOIN agents a ON a.pool_id = p.id
  CROSS JOIN LATERAL (SELECT count(*) AS n FROM environment_resources r WHERE r.agent_id = a.id OR r.pool_id = p.id) e
  GROUP BY p.id HAVING count(*) FILTER (WHERE e.n > 0) > 0 ORDER BY p.name;
  ```

  In a pool where both counts are equal, builds stop until you allow normal jobs or give them another pool. In the others, builds run on the remaining agents only.

## 3. Checks

Checks are server configuration. Admins set them through the API or the UI checks editor. Pipeline YAML cannot add, change or remove them.

### When checks run

The scheduler runs the checks when a stage is ready to start: its dependencies are final, its condition is true, and a manual trigger (if set) has fired. It evaluates the checks of **every environment that the stage's deployment jobs name**, environment by environment in the order the jobs first name them, and each environment's checks in their stored order. It reads the current checks on every evaluation, so a check edit applies to stages that have not started. A started stage is never checked again; a rerun of it is a new stage attempt, which is ([Reruns](#reruns)). A stage that names no environment, or whose environments have no checks, starts at once.

```
for env in environments named by the stage's deployment jobs:
  for check in checks(env) by ordinal:
    branch_control:    Build.SourceBranch must match the allowed list        -> fail => stage failed
    required_template: the pipeline must extend an allowed template          -> fail => stage failed
    approval:          ensure an approvals row; pending => stage waiting, waitingReason approval;
                       rejected => stage failed; expired => stage skipped
    exclusive_lock:    noted; probed after every other check passed
take every noted lock in one step, or wait (waitingReason lock) on the first one that is not free;
  runLatest: also cancel older runs of the same pipeline that wait for that lock
-> stage running; its ready jobs start
```

### Checks on secure files

A secure file can have an **Approval** and a **Branch control** check, and a list of the pipelines that may use it (ADR 0076; [web-ui.md](web-ui.md#12-library)). After the environments, the gate looks at every secure file the stage's enabled task steps name in a `secureFile` input, deployment hooks included, by name in any letter case or by id for a ref of digits:

- a pipeline that is not permitted fails the stage: "secure file 'x': pipeline 'y' may not use it";
- a branch the branch control refuses fails the stage;
- an approval makes the stage wait, after the approvals of its environments, with an approval of kind `secureFile` in the inbox. Its approvers, timeout and the reject and expiry rules are those of an environment approval.

When the agent fetches the file, the server checks the same three again. A ref that holds a variable, such as `$(keyFile)`, is only known on the agent, so the gate cannot see it: the fetch then refuses a file with an approval check, and says to name the file without a variable so the stage waits for its approval. A new file, and every file from before this version, is open to every pipeline of its project and has no checks.

A waiting stage keeps the status `waiting`; its `waitingReason` is `approval` or `lock`. There is no `waiting_approval` status: "Pending Approval" is a UI label. The scheduler looks at a waiting stage again on its 2 s tick, so a decision, an expiry, a check change or a lock release takes effect within about 2 s (TD-60). When the stage's environment no longer has an approval check, its pending approval becomes `canceled` and the stage moves on.

Checks run in the order of their `ordinal`, which is their position in the array you POST. The server never reorders them by kind. The reference order is `branch_control`, `required_template`, `approval`, `exclusive_lock`: with it, a rejected branch never asks a human. Whatever the order, a stage takes its locks only after every other check passed, so nobody holds a lock while waiting for approval.

`POST /api/environments/{id}/checks` replaces the whole list in one transaction and writes one `environment.checks.update` audit row with the old and the new list. `{id}` is the numeric environment id. A list is refused with `422 unprocessable`, and the stored list is left as it was, when it holds an unknown kind, a config that breaks its kind's schema below (unknown fields included), two checks of one kind, or an `approverUsers` entry that names no user. Reading the list needs `environments.view`: `GET /api/environments/{id}/checks`.

The production configuration from the examples, for environment 7. The same payload ships as [examples/environment-checks/production.json](../examples/environment-checks/production.json):

```http
POST /api/environments/7/checks
Content-Type: application/json
X-Requested-With: minzo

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
- **pending**: the stage waits; the scheduler re-evaluates on its 2 s tick.
- **expired**: the wait timed out.

### Reruns

A rerun ([api/rest.md](api/rest.md#post-apirunsidstagesnamererun), since M14e) gives a stage of a finished run a new attempt. The new attempt is a new stage row, so it starts at the top of [When checks run](#when-checks-run): its checks run a second time, against the current configuration of every environment its deployment jobs name and against the run as it is now. A rerun is not a way around a gate. It is the same gate, asked again.

| Check | What a rerun does |
|---|---|
| `branch_control` | Evaluated again against the run's branch. A run that passed once passes again unless the allowed list changed |
| `required_template` | Evaluated again against the run's pinned template |
| `approval` | A new approval is asked for, even when the earlier attempt was approved. The stage waits with `waitingReason: approval` and the approvers decide again. The approval of the earlier attempt stays as it was |
| `exclusive_lock` | The new attempt queues for the lock like a first run. The earlier attempt released the lock when it completed, and the lock is held per stage attempt |

A `ManualApproval@1` or `ManualPause@1` step asks again for the same reason: its approval belongs to a job row of the attempt, and a rerun creates new job rows. A job instance that a `failed` rerun carried over from an earlier attempt does not run, so it asks nothing; the stage's own checks still run first.

History is kept per attempt:

- `GET /api/approvals` lists the approvals of every attempt. Each item has `stageAttempt`, the attempt of the stage it was asked for, and the run page shows them under their attempt ([web-ui.md](web-ui.md#6-run)).
- Deployments keep one record per attempt that deployed, with the `attempt` on it ([api/rest.md](api/rest.md#get-apienvironmentsiddeployments)). A deployment of an attempt that a rerun replaced still counts while it succeeded, so the environment keeps naming what was deployed while the rerun waits for its approval or runs.
- A stage whose approval expired is `Skipped`, and a `Skipped` stage cannot be rerun. A stage whose approval was rejected is `Failed` and can be: rerunning it asks for approval again, and a new rejection is a new decision with its own audit row.

A rerun needs `runs.rerun`, not an approval permission. Since redeploy was removed on 2026-12-09, a rerun of an earlier run's deploy stage is also how to go back to that build ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#part-2-deploying-an-earlier-build-again)). A rerun of a stage that deploys to an environment with checks always passes through them.

### branch_control

Allows the stage only for runs built from listed branches. It matches `Build.SourceBranch` (the full ref, for example `refs/heads/main`). `*` is a wildcard, as in triggers. An entry without `refs/` is stored as `refs/heads/<entry>`, so `GET` returns `refs/heads/main` for `main`. The full ref is matched, so a tag named `main` does not pass `refs/heads/main`. A pull request run's branch is `refs/pull/<n>/head`, which passes only when an entry such as `refs/pull/*/head` matches it.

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
| fail | No entry matches (for example `refs/heads/feature/x`) | Stage `failed`, run `failed`. The stage's jobs end `Skipped` with the issue `environment 'production': branch_control: refs/heads/feature/x matches none of refs/heads/main, refs/heads/release/*` |
| pending | n/a | n/a |
| expired | n/a | n/a |

A stored config that no longer decodes fails the check: the gate fails closed.

### required_template

Allows the stage only if the run's pipeline extends an approved template. The compiler records every template file it expanded as `templates_used[] {alias, path, sha, extends}`, together with the pinned ref of each repository.

The check passes when the pipeline extends (`extends:`) a template at a path in `paths`, read from the repository resource whose `name` is `repository` and whose `endpoint` is `connection`, pinned to a ref that matches one of `refs`. `connection` is optional; leave it out when the templates live on the pipeline's own connection, so the resource must not name an `endpoint`. The connection is compared because two connections can each hold a repository with the same name. A template that is only included, a template from the pipeline's own repository, and a repository pinned to a commit never pass. A short `ref` such as `main` is read as `refs/heads/main`. A template library is named `library:<name>` ([templates.md](templates.md)); library names are global, so the name means the same library in every project.

Config schema:

```json
{
  "type": "object",
  "required": ["repository", "paths", "refs"],
  "properties": {
    "repository": {"type": "string"},
    "connection": {"type": "string"},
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
| fail | Template not extended, wrong repository, or ref not allowed (for example `refs/heads/main`) | Stage `failed`, run `failed`; the issue names the closest miss |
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
    "approverRoles":  {"type": "array", "items": {"type": "string"}},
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
| `approverRoles` | Roles whose members may approve: the caller holds one of them globally or in the run's project. Any role id, built-in or custom; each must name an existing role when the list is posted, and a role a check names cannot be deleted |
| `approverUsers` | Individual users who may approve, by username. Each must name an existing user when the list is posted |
| `minApprovals` | Distinct approvals needed. Default 1 |
| `allowRequester` | `true` lets the user who queued the run approve it. Default `false` |
| `timeoutMinutes` | Time until the approval expires, from 1 to 43200 (30 days). Default 1440. `expires_at = requested_at + timeoutMinutes` |
| `instructions` | Shown to approvers in the run page's review panel |

At least one of `approverRoles` and `approverUsers` must name someone. The stored config has the defaults filled. A pending approval keeps the config it was created with: a check edit applies to the next stage that reaches the check.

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
| pending | Fewer than `minApprovals`, not expired | Stage `waiting`, `waitingReason: approval` ("Pending Approval") |
| expired | `expires_at` passed | Approval `expired`; stage `skipped`; its jobs carry the warning `environment 'production': approval 512 expired` |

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

`environment_locks` holds one row per held lock: the holder's run and stage. Waiters are the stages themselves, with `waitingReason: lock` and the environment they wait on. The lock is free for a stage when no other stage holds it and no stage of an older unfinished run waits for it, so a freed lock goes to the waiting stage of the oldest run. After every other check of every environment passed, the stage takes all the locks it needs in one step, or none. It releases them when all its jobs are final, or when its run ends.

| Outcome | When | Effect |
|---|---|---|
| pass | The lock is free for this stage | Stage `running`; it holds the lock |
| fail | n/a | n/a |
| pending | Another stage holds the lock, or an older run waits for it, `lockBehavior: sequential` | Stage waits, `waitingReason: lock`, until the lock is free for it |
| pending | The same, `lockBehavior: runLatest` | Older runs of the same pipeline that wait for this lock are canceled; this run waits. A run of another pipeline, and the run that holds the lock, are not canceled |
| expired | n/a | n/a |

A lock wait has no timeout of its own. It ends when the lock is free, when the run is canceled, or when `runLatest` cancels it. The holder's job timeouts bound it once its jobs are claimed; a holder job still waiting in the queue is not timed (TD-48), so cancel the holding run. A stage that needs several locked environments waits on one lock at a time (TD-61).

See [deployment-strategies.md](deployment-strategies.md#10-lockbehavior-interplay).

## 4. The "Pending Approval" lifecycle

When the scheduler reaches an `approval` check:

1. It inserts an `approvals` row: run, stage, environment, a snapshot of the check's config, `status = pending`, `expires_at`. The requester is read from the run when someone decides.
2. It sets the stage status to `waiting` with `waitingReason: approval`. The UI shows "Pending Approval". While nothing else of the run is queued or running, the run's `waitingReason` is `approval` and its git status reads `Waiting for approval: <environment>`.
3. The approval appears in `GET /api/approvals?status=pending`. A project channel subscribed to `approval.waiting` tells approvers by email or webhook (ADR 0036).
4. Approvers decide on the run page of the web UI, which the Dashboard's "Waiting for your review" panel links to, or through the API.
5. When the approval reaches `minApprovals`, it becomes `approved`. On its next 2 s tick the scheduler moves the stage on to the next check.

A run cancel skips a stage that waits for approval, whatever its condition, and its pending approval becomes `canceled`. A completed stage and a finished run cancel theirs too.

```mermaid
stateDiagram-v2
    [*] --> pending: stage reaches approval check
    pending --> pending: approve (count < minApprovals)
    pending --> approved: approve (count reaches minApprovals)
    pending --> rejected: any authorised reject
    pending --> expired: leader reconcile, now > expires_at
    pending --> canceled: run canceled, runLatest, check removed, or stage completed
    approved --> [*]: stage continues to next check
    rejected --> [*]: stage failed, run failed
    expired --> [*]: stage skipped
    canceled --> [*]: stage skipped or check gone
```

Stage status and waiting reason:

```mermaid
stateDiagram-v2
    state "waiting (approval)" as waitApproval
    state "waiting (lock)" as waitLock
    [*] --> pending
    pending --> waitApproval: approval check reached
    waitApproval --> waitLock: approved, lock not free
    waitApproval --> running: approved, lock free or none
    waitLock --> running: lock free
    waitApproval --> failed: rejected
    waitApproval --> skipped: expired or run canceled
    waitLock --> skipped: run canceled
    running --> [*]
    failed --> [*]
    skipped --> [*]
```

## 5. Who can approve

`POST /api/approvals/{id}/approve` runs these checks in order. A caller without `approvals.view` in the run's project, or who holds it only at Own scope and does not own the approval, gets `404 not_found` first. At Own scope an approval is the user's own when they requested its run, are named in its approver list, or hold a role it names ([rbac.md](rbac.md#scopes-all-and-own)).

1. The approval is still pending, not past `expires_at`, and its run has no cancel request. Otherwise `409 conflict`, for every caller.
2. The caller has the RBAC permission `approvals.decide` (Admin, Release Manager) in the run's project. Otherwise `403 forbidden`.
3. A role the caller holds globally or in the run's project is in the check's `approverRoles`, or their username is in `approverUsers`. Otherwise `403 forbidden`.
4. The caller is not the run's requester, unless `allowRequester` is `true`. Otherwise `409 conflict` with "self-approval is not allowed for this environment".
5. The decision is inserted. One decision per user per approval; a second one gets `409 conflict`.
6. If the approval count reaches `minApprovals`, the approval becomes `approved`. The scheduler acts on it at its next tick.
7. The audit log entry is written in the same transaction.

Both conditions 2 and 3 must hold. Listing `developer` in `approverRoles`, or a Developer user in `approverUsers`, has no effect for someone whose only role is Developer: they lack `approvals.decide`. The two conditions can be met by different roles of one user.

| Caller | `approvals.decide` | In approver list | Requester | Result |
|---|---|---|---|---|
| Developer | no | any | any | `403 forbidden` |
| Viewer | no | any | any | `403 forbidden` |
| Release Manager, role listed | yes | yes | no | `200`, decision counted |
| Release Manager who queued the run, `allowRequester: false` | yes | yes | yes | `409 conflict` (self-approval) |
| Release Manager who queued the run, `allowRequester: true` | yes | yes | yes | `200`, decision counted |
| Admin, only `release_manager` listed | yes | no | no | `403 forbidden` |
| Approver who already decided | yes | yes | no | `409 conflict` |

A `ManualPause@1` step's approval (after v1) skips rule 3 and rule 4: it has no approver list, so every holder of `approvals.decide` in the run's project may resume or reject it, the run's requester included, and a caller without that permission gets `403 forbidden`. See [tasks/ManualPause.md](tasks/ManualPause.md).

Roles add up. A user who is a Release Manager in project `platform` can approve `platform` releases whatever their global roles are, and a global Release Manager can approve in every project, also where they hold another role. See [rbac.md](rbac.md#project-scoped-vs-global-roles).

The requester is the user who queued the run by hand. For a redeploy run, made before redeploy was removed on 2026-12-09, it is the user who clicked Redeploy. A rerun keeps the run's original requester, so the rule does not refuse the user who clicked Rerun ([Reruns](#reruns)). A run started by a push, pull request, schedule or pipeline trigger has no requester, because git identities are not mapped to users, so the self-approval rule refuses nobody for it (TD-59). Queue protected releases by hand, or list approvers who do not push to the branch.

## 6. Reject and timeout

**Reject.** `POST /api/approvals/{id}/reject` with a comment. A reject without a comment gets `400 bad_request`. The same rules 1 to 5 apply. One authorised reject sets the approval to `rejected`, even if `minApprovals` is above 1 and others already approved. The stage fails, so the run fails.

```bash
curl -sS -X POST https://ci.example.internal/api/approvals/512/reject \
  -H "Authorization: Bearer $MZ_API_TOKEN" -H "X-Requested-With: minzo" \
  -H "Content-Type: application/json" \
  -d '{"comment": "CAB-2291 not approved yet."}'
```

**Timeout.** The leader's reconcile looks at every run that waits for approval on its 2 s tick. An approval past `expires_at` becomes `expired`, and the stage becomes `skipped`; its jobs carry the warning `environment '<name>': approval <id> expired`. Stages that depend on it are skipped by the default `succeeded()` condition. A pull request run in which an approval expired posts failure with `Approval expired` when it completes. A skipped stage cannot be rerun, so to release later, queue a new run.

`timeoutMinutes` is separate from `ManualApproval@1` and `ManualPause@1`. Those tasks pause a `pool: server` job, are written in YAML, and have their own `onTimeout` input. See [tasks/ManualApproval.md](tasks/ManualApproval.md) and [tasks/ManualPause.md](tasks/ManualPause.md).

## 7. The approve UI flow

Approvals are decided on the run they hold up; the web UI has no separate Approvals menu ([web-ui.md](web-ui.md#7-approvals-on-the-run-page)).

1. **Finding it.** The Dashboard's sidebar item counts the pending approvals the user can decide, across every project they can read, and its **Waiting for your review** tab lists them, oldest first, from `GET /api/approvals?decidable=true`. Each row links to the run page.
2. **The banner.** The run page shows a banner while the run has pending approvals the user can see: "n approval(s) need(s) your review before this run can continue to `<environment>`" when the user can decide at least one, with a **Review** button, otherwise "Waiting for n approval(s) before `<environment>`".
3. **The review panel.** **Review** opens "Waiting for review". It groups the run's pending approvals by environment (a manual approval by its job). Each shows "Approval", the environment as a link to its page, "Waiting for approval" with the progress, for example "1 of 2", the stage, when it expires, and the check's `instructions`, for example "Check the change ticket before releasing to production." A `ManualPause@1` step's approval (`task: ManualPause`) shows "Pause" and "Paused" instead, with **Reject** and **Resume**, and a decided one reads "Resumed". The run page itself shows the stage graph, the artifacts and, for a redeploy, "Redeploy of" the source build, so the approver reviews what would be released in one place.
4. **Approve.** The approver adds an optional comment and clicks **Approve**. The SPA calls `POST /api/approvals/{id}/approve`. With `minApprovals: 2`, the progress reads "1 of 2" until a second approver decides.
5. When the count is reached, the stage leaves "Pending Approval". It may still wait for the environment lock, then it starts. The stage card shows a "Waiting" badge with "n check(s) in progress" while it waits for approvals or the lock.
6. **Reject** needs a comment and calls `POST /api/approvals/{id}/reject`.
7. **Refusals** keep the panel open with the server's message, and the page reads the run again at once: `403` ("you are not an approver of approval 512"), `409` ("self-approval is not allowed for this environment", or "approval 512 is approved" when other approvers already reached the count). An approval the user cannot decide shows why instead of the buttons.
8. **Decided approvals.** The panel also lists the run's approved, rejected, expired and canceled approvals with each decision's user, time and comment, from `GET /api/approvals?runId=`.

Request and response:

```http
POST /api/approvals/512/approve
Content-Type: application/json
X-Requested-With: minzo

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

Every decision writes an `approval.approve` or `approval.reject` row in `audit_log`: actor, target type `approval`, target id, and data (run, project, pipeline, stage, environment or job, decision, comment). Every refused attempt is logged as `access.denied`, so a Developer's `403` attempt and a requester's `409` attempt both leave a trace. Expiry is recorded as `approval.expire` with no actor. A rerun writes `run.rerun`, and the approval it asks for is decided and audited like any other. See [rbac.md](rbac.md#audit-log) for the event list.

Changes to checks and resources are audited too: who changed which check of which environment, with the old and new config.

## 8a. Deployment history

The Environment page's Deployments tab shows the version live per pipeline (build, commit, artifacts, approvers) above a timeline of every deployment with its result, approvers and duration, and each resource opens the history of the deployments that reached it. All of it is derived from `run_jobs`, `approvals` and `dispatches` at read time (ADR 0038, [API](api/rest.md#get-apienvironmentsidcurrent)). **Roll back** and its route were removed on 2026-12-09 (ADR 0039); earlier `environment.rollback` audit rows stay. To go back to an earlier deployment, open its run and rerun the deploy stage ([Reruns](#reruns), [runbooks/redeploy-previous-build.md](runbooks/redeploy-previous-build.md)).

## 9. Why checks are never in YAML

Checks live on the environment, in server configuration (ADR 0004).

- **A YAML edit cannot remove the gate.** If the approval lived in `pipeline.yml`, anyone who can push a branch could delete it and deploy. Environment checks apply whatever the YAML says.
- **Branch control stops unreviewed code.** A feature branch that edits the deploy stage still fails `branch_control` before it reaches production.
- **Required template stops custom deploy logic.** Teams cannot replace the vetted template with their own steps and still deploy to production.
- **Reruns pass the same checks.** A rerun of a deploying stage asks the environment's checks again. See [Reruns](#reruns).

`ManualApproval@1` and `ManualPause@1` are YAML tasks. They are useful for a pause in an agentless job, but they are not a control: whoever edits the YAML can remove it. Use the environment `approval` check for production gates.

## 10. Open items

- **Settled in M10:** the server follows `ordinal` as given and never reorders by kind; `POST /api/environments/{id}/checks` replaces the whole list and takes only the numeric id; the `approval` defaults and limits are in [section 3](#approval); `approverUsers` holds usernames; a run cancel cancels a pending approval; a lock wait has no timeout of its own; a pull request run passes `branch_control` only through an entry that matches `refs/pull/<n>/head`.
- **Settled in M14e:** a rerun of a stage asks every check again, approvals and lock queue included ([Reruns](#reruns)); an earlier attempt's approvals and deployments stay in history with their attempt number.
- **TBD:** creating an environment at agent registration. M5 refuses an environment that does not exist with `404`.
- **Settled on 2026-11-23:** editing an environment's `position` and `production` flag after creation. `PATCH /api/environments/{id}` sets the flag and `PUT /api/projects/{p}/environments/order` renumbers the whole path in one transaction, both under the new `environments.edit`, which is granted to every role that holds `environments.create` ([The delivery path](#the-delivery-path)). The Dashboard's production deploys figure follows the flag, so `GET /api/runs/stats` no longer takes an environment name.
- **TBD:** joining several environments from the CLI. M5's `minzo-client configure` takes one `--environment`; the register API takes a list.
- **TBD:** the requester of a trigger-started run, for the self-approval rule: mapping a git host identity to a user (TD-59).
