# Deployment strategies

> Status: implemented in milestone M7: target selection, batches, the halt rule, outcome hooks, lost, disabled and removed targets, and cancel. The agent runs the hooks' steps since M8, and the `deploy` hook's artifact auto-download since M9, and the environment checks and locks since M10.

This document explains how the platform turns a `deployment` job into dispatches. It covers which targets a job selects, how targets are batched, the order lifecycle hooks run in, and what happens when a target fails (the halt rule).

Related: [yaml-reference.md](yaml-reference.md) (keys), [environments-and-approvals.md](environments-and-approvals.md) (checks, locks and pool resources), [agents.md](agents.md) (how VMs join an environment), [artifacts-and-redeploy.md](artifacts-and-redeploy.md) (artifact download and deploying an earlier build again), [ADR 0015](adr/0015-scheduler-reconcile-deployments-and-status-outbox.md) (how the scheduler carries it out).

## Contents

1. [Deployment jobs at a glance](#1-deployment-jobs-at-a-glance)
2. [Target selection](#2-target-selection)
3. [runOnce](#3-runonce)
4. [rolling](#4-rolling)
5. [Lifecycle hooks](#5-lifecycle-hooks)
6. [The halt rule](#6-the-halt-rule)
7. [Agent lost during a deployment](#7-agent-lost-during-a-deployment)
8. [Dispatch states](#8-dispatch-states)
9. [job vs deployment vs matrix/parallel](#9-job-vs-deployment-vs-matrixparallel)
10. [lockBehavior interplay](#10-lockbehavior-interplay)
11. [You want X, write Y](#11-you-want-x-write-y)
12. [Open items](#12-open-items)

## 1. Deployment jobs at a glance

A `deployment` is a job that targets an environment. It accepts the same keys as a `job`, except `steps`. Steps live inside the lifecycle hooks of a deployment `strategy` instead.

There are three shapes:

| Shape | `environment` value | Dispatches | Runs on |
|---|---|---|---|
| Without resources | `staging` (a name, no resource selector) | One lifecycle dispatch that runs the four lifecycle hooks, plus one `on.failure` or `on.success` dispatch | Any agent of the job's `pool` that meets the demands. The outcome hook runs on the same agent |
| With VM resources | `{name, resourceType: virtualMachine, tags}`, or any of `resourceName`, `resourceId` and `tags` | One lifecycle dispatch per target, created in batches, plus `on.failure` / `on.success` dispatches | The agent registered as each target resource |
| With pool resources | `{name, resourceType: pool, tags}`, with `resourceName` or `resourceId` optional | The same as with VM resources: one target per agent | Each agent of the environment's pool resources that is selected |

The `environment` key accepts three forms:

```yaml
environment: production                 # name only
environment: production.web-01          # name.resource
environment:                            # full form
  name: production
  resourceType: virtualMachine
  tags: iis,web                         # resourceName / resourceId also allowed
```

All shapes share these rules:

- The environment checks run before the stage starts, for every environment its deployment jobs name: branch control, required template, approval, exclusive lock, in each environment's stored order. See [environments-and-approvals.md](environments-and-approvals.md#3-checks). A stage whose environments have no checks starts at once.
- `checkout` is implicitly `none`. Add `checkout: self` or `checkout: <alias>` to a hook when you need sources.
- Since M9 the `deploy` hook starts with a visible step, "Download artifacts", that downloads every artifact of the run into `$(Pipeline.Workspace)/<artifact>`. A run without artifacts makes that step succeed with nothing downloaded. In a redeploy run (made before redeploy was removed on 2026-12-09) it downloads the source run's artifacts. Put `download: none` in the hook to opt out. See [artifacts-and-redeploy.md](artifacts-and-redeploy.md#download).
- Steps can read `Environment.Name`, `Environment.ResourceName`, `Environment.ResourceId`, `Strategy.Name` and `Strategy.CycleName`. `Environment.Id` is not set yet. See [variables.md](variables.md#environment).
- Every dispatch of the job takes the job's `timeoutInMinutes` (`0` gives 360) and `cancelTimeoutInMinutes` (`0` gives 60). Each counts for one dispatch from its claim, not for the whole rollout.
- When the job starts, the scheduler checks the connections that the steps of all its hooks name, as for any job ([git-hosts.md](git-hosts.md#71-tokens)).
- A deployment job of a run from a fork passes through its stage's checks like any other. Its dispatches go only to agents that are a resource of no environment other than those the stage deploys to, either themselves or through their pool. See [security.md](security.md#pull-requests-from-forks).

### Deployment without resources

The job runs once, on one pool agent. Use it for work that is not tied to a specific machine: a database migration, a call to an internal API, a cache flush.

Its lifecycle dispatch runs in the job's `pool`, with the pool's demands. When it is final, `on.failure` or `on.success` runs as a dispatch of its own, pinned to the agent that ran the lifecycle dispatch. A lifecycle dispatch that no agent claimed has no agent to pin a hook to, so it gets none.

```yaml
jobs:
  - deployment: Migrate
    displayName: Run DB migrations
    pool: linux-docker-builds
    environment: staging                # checks of "staging" still apply
    strategy:
      runOnce:
        deploy:
          steps:
            # artifacts auto-download: $(Pipeline.Workspace)/drop
            - bash: $(Pipeline.Workspace)/drop/migrate.sh
```

### Deployment with VM resources

Each target is a VM whose agent joined the environment at registration (`minzo-client configure --environment production --tags iis,web`, see [agents.md](agents.md)). Every target runs its own hooks on its own agent. Excerpt from [examples/templates-repo/stages/deploy-iis.yml](../examples/templates-repo/stages/deploy-iis.yml):

```yaml
- deployment: DeployIIS
  environment:
    name: production
    resourceType: virtualMachine
    tags: iis,web
  strategy:
    rolling:
      maxParallel: 25%
      preDeploy:        { steps: [ ... ] }
      deploy:           { steps: [ ... ] }
      routeTraffic:     { steps: [ ... ] }
      postRouteTraffic: { steps: [ ... ] }
      on:
        failure:        { steps: [ ... ] }   # rollback on the failed target
        success:        { steps: [ ... ] }
```

A VM deployment needs no `pool`. Each target's dispatch is placed in the pool of the target's agent, pinned to that agent, and carries no demands.

### Deployment with pool resources

An admin can add a whole pool to an environment, on the environment's Resources tab ([environments-and-approvals.md](environments-and-approvals.md#pool-resources)). `resourceType: pool` then deploys to that pool's agents. Each agent is one target and runs its own hooks, exactly like a VM target. An agent that joins the pool later is a target of the next run, without any YAML change.

```yaml
- deployment: DeployWeb
  environment:
    name: production
    resourceType: pool
    tags: web                 # only agents tagged web; leave out for every agent
  strategy:
    rolling:
      maxParallel: 2
      deploy:           { steps: [ ... ] }
      on:
        failure:        { steps: [ ... ] }
```

A pool deployment, like a VM deployment, needs no `pool` of its own, cannot use `container`, `services` or a step `target` that names a container, and `rolling` does not warn. `resourceType: virtualMachine` never reaches the agents of a pool resource, and `resourceType: pool` never reaches a VM resource.

## 2. Target selection

For a VM or pool deployment the scheduler computes the target list once, when the job starts:

```
targets := resources of env in the run's project
           WHERE every rule of tags matches     (compared ignoring case)
             AND name = resourceName            (ignoring case, when given)
             AND id = resourceId                (when given)
             AND the resource's agent is enabled
           ORDER BY name                         (byte order)
```

Rules for VM targets (pool targets follow the same rules, with the changes in [Pool targets](#pool-targets)):

1. **Candidates.** Every resource of the named environment, in the run's project, is a candidate.
2. **All tag rules.** `tags` is split on commas, and a resource is a target only if it matches **every** rule: `iis` needs the tag, `'!iis'` needs it absent, `none` needs a resource with no tags and `'!none'` one with at least one tag. `tags: iis,web` selects resources tagged `iis` *and* `web`. A resource tagged only `iis` is not selected. Each rule is trimmed and compared ignoring case, and their order does not matter. With no `tags`, every resource of the environment is a target. A `'!tag'` that no resource carries leaves nothing out, and the job gets a warning: `tags '!iss' left nothing out: no target of environment 'production' has the tag 'iss'`. See [yaml-reference.md](yaml-reference.md#tag-rules) for the values that do not compile.
3. **Narrowed by name or id.** `resourceName` (compared ignoring case) or `resourceId` keeps only that resource, and only if it also carries the tags. `environment: production.web-01` is `resourceName: web-01`.
4. **Disabled agents are left out.** A resource whose agent is disabled is not a target. The job gets a warning that names them: `targets left out because their agent is disabled: web-05`.
5. **Sorted by name.** Targets are ordered by resource name, and batches follow that order. The sort is by bytes, not by locale: `web-10` sorts before `web-2`, and `Web-2` sorts before `web-01`, because upper-case letters come first. Zero-pad names (`web-02`, `web-10`) and keep one letter case when batch order matters.
6. **Snapshot at job start.** The list is fixed when the job starts and stored with the job. A VM that registers or is retagged during the job does not change that job's targets; it takes part in the next run. A target removed during the job fails (see [Removed, disabled and moved targets](#removed-disabled-and-moved-targets)).
7. **No target fails the job.** When no target is left, the job fails before any dispatch is created, with a message that names the environment and the selectors: `environment 'production' has no target with tags 'iis,web'`. A `resourceName` or `resourceId` adds `and resource name 'web-01'` or `and resource id 12`.
8. **Offline enabled target fails the job before batch 1.** If any target's agent is enabled but `offline`, the job fails with `target offline: <names>` before any dispatch is created. No hook runs on any target, including `on.failure`. This rule prevents silent drift: the platform never deploys to part of a fleet while a member is unreachable. To deploy to the rest anyway, set `offlineTargets: skip` (see [Offline targets](#offline-targets)).

Worked example. Environment `production` has these resources:

| Resource | Tags | Agent |
|---|---|---|
| `api-01` | `docker`, `orders` | idle |
| `web-01` | `iis`, `web` | idle |
| `web-02` | `iis`, `web` | idle |
| `web-03` | `iis` | idle |
| `web-04` | `iis`, `web` | offline (enabled) |
| `web-05` | `iis`, `web` | disabled |

- `tags: iis,web` selects `web-01`, `web-02`, `web-04`. `web-05` is left out with a warning. `web-04` is offline, so the job fails with `target offline: web-04` and nothing is deployed.
- `tags: iis` selects `web-01`, `web-02`, `web-03`, `web-04`. The job fails for the same reason.
- `tags: docker,orders` selects `api-01` only. The job runs.
- `tags: iis,linux` selects nothing. The job fails with `environment 'production' has no target with tags 'iis,linux'`.
- `tags: '!web'` selects `api-01` and `web-03`, the resources without `web`. The job runs.
- `tags: none` selects nothing here, because every resource has a tag.

How rules combine, for five targets: `web-01` (`iis`, `web`), `web-02` (`iis`), `api-01` (`docker`, `web`), `db-01` (`docker`) and `app-01` (no tags):

| `tags` | Selects |
|---|---|
| left out, or `''` | all five |
| `iis` | `web-01`, `web-02` |
| `iis,web` | `web-01` |
| `'!iis'` | `api-01`, `db-01`, `app-01` |
| `'iis,!web'` | `web-02` |
| `'!iis,web'` | `api-01` |
| `'!iis,!web'` | `db-01`, `app-01` |
| `none` | `app-01` |
| `'!none'` | `web-01`, `web-02`, `api-01`, `db-01` |
| `'!none,!iis'` | `api-01`, `db-01` |
| `none,iis` | nothing: the job fails |

To deploy while `web-04` is down, bring its agent back online, disable it, take the resource out of the target set (edit its tags or remove it from the environment), or set `offlineTargets: skip`. See [runbooks/agent-lost-during-deployment.md](runbooks/agent-lost-during-deployment.md).

### Pool targets

With `resourceType: pool` the candidates are the agents of the environment's pool resources, not the resources themselves:

```
targets := agents of the pool resources of env in the run's project
           WHERE pool resource name = resourceName  (ignoring case, when given)
             AND pool resource id = resourceId      (when given)
             AND every rule of tags matches         (compared ignoring case)
             AND the agent is enabled
           ORDER BY agent name                      (byte order)
```

- **Tags.** An agent's tags are the ones it registered with (`minzo-client configure --tags`, or the install script). They cannot be edited in the web UI, so a click cannot point a deployment at another agent. With no `tags`, every agent of the pool is a target.
- **One pool.** `resourceName` or `resourceId` picks one pool resource. A pool resource is named after its pool.
- **Disabled agents** are left out with the same warning as VM targets.
- **Names.** The target name, and `$(Environment.ResourceName)`, is the agent's name. `$(Environment.ResourceId)` is the pool resource's id, the same for every agent of that pool.
- **Snapshot.** The agent list is fixed when the job starts. An agent that leaves the pool, or a pool resource that is removed, during the job fails that target with `TargetRemoved`.
- The offline rule and `offlineTargets` apply as for VM targets.
- **No target.** When nothing is left, the message says `pool resource target`: `environment 'production' has no pool resource target with tags 'web'`.

Worked example. Pool `linux-web` is a resource of `production`. Its agents registered with these tags:

| Agent | Tags | State |
|---|---|---|
| `lnx-01` | `linux`, `web` | idle |
| `lnx-02` | `linux`, `web` | idle |
| `lnx-03` | `linux` | idle |
| `lnx-04` | `linux`, `web` | disabled |

- No `tags` selects `lnx-01`, `lnx-02`, `lnx-03`. `lnx-04` is left out with a warning.
- `tags: web` selects `lnx-01`, `lnx-02`.
- `tags: linux,web` selects the same two.

### Offline targets

`offlineTargets` says what an enabled target whose agent is offline does when the job starts. It works for VM and pool targets, and needs a resource type (set, or implied by `resourceName`, `resourceId` or `tags`).

| Value | Effect |
|---|---|
| `fail` (default) | The job fails before batch 1 with `target offline: <names>` (rule 8) |
| `skip` | Each offline target gets a `Skipped` row with the warning `target offline: <name>` before batch 1, and the other targets deploy. Skipped targets do not count when a `maxParallel` percentage is worked out. A job that skipped a target ends `SucceededWithIssues` at best. When every target is offline, the job fails with `target offline: <names>` |

```yaml
environment:
  name: production
  resourceType: virtualMachine
  tags: iis,web
  offlineTargets: skip      # in the example above: deploy to web-01 and web-02, skip web-04
```

A skipped target keeps its old version. Use `skip` only where part of the fleet may lag behind.

## 3. runOnce

`runOnce` deploys to all targets at once. Internally it is `rolling` with `maxParallel: 100%`: one batch that holds every target.

```yaml
strategy:
  runOnce:
    deploy:
      steps:
        - checkout: templates
        - bash: $(Build.SourcesDirectory)/scripts/linux/docker-deploy.sh "$(cat $(Pipeline.Workspace)/image-ref/image.txt)"
          env:
            REGISTRY_TOKEN: $(REGISTRY_TOKEN)   # secrets need explicit mapping
```

Without resources, `runOnce` gives one lifecycle dispatch on one pool agent, then an outcome hook dispatch on that agent. With VM or pool resources, it gives one lifecycle dispatch per target, all in batch 1. The halt rule still applies: `on.failure` runs on each failed target and the job fails. Because there is only one batch, nothing is skipped.

## 4. rolling

`rolling` deploys to the targets in batches of size `n`. Batch `k+1` starts only after every dispatch of batch `k` is final and none of them failed.

```yaml
strategy:
  rolling:
    maxParallel: 25%      # or an integer: 1, 2, 5 ...
```

`rolling` with no resource selector at all (no `resourceType`, `resourceName`, `resourceId` or `tags`) runs like a deployment without resources: one lifecycle dispatch on an agent of the job's pool. The compiler warns that it does.

### Batch size

```
n := maxParallel is "x%" ? ceil(len(targets) * x / 100) : maxParallel
n := clamp(n, 1, len(targets))
batches := chunk(targets, n)
```

- An integer is the batch size. The default is `1`.
- `maxParallel` must be a whole number from `1`, or a percentage from `1%` to `100%`. Anything else, such as `0`, `0%`, `150%` or `12.5%`, is a compile error.
- A percentage is rounded **up**, so a small fleet never gets an empty batch.
- The result is clamped to `1..len(targets)`. A batch size larger than the fleet gives one batch.
- The value can come from a template parameter (`maxParallel: ${{ parameters.maxParallel }}`). The examples pass it as a string (`'1'`, `'25%'`).

### Worked example: 10 servers at 25%

Ten targets `web-01` … `web-10`, `maxParallel: 25%`:

```
n = ceil(10 * 25 / 100) = ceil(2.5) = 3
```

| Batch | Targets | Size |
|---|---|---|
| 1 | `web-01`, `web-02`, `web-03` | 3 |
| 2 | `web-04`, `web-05`, `web-06` | 3 |
| 3 | `web-07`, `web-08`, `web-09` | 3 |
| 4 | `web-10` | 1 |

More values:

| Targets | `maxParallel` | `n` | Batches |
|---|---|---|---|
| 10 | `25%` | 3 | 3, 3, 3, 1 |
| 10 | `50%` | 5 | 5, 5 |
| 10 | `100%` | 10 | 10 (same as `runOnce`) |
| 10 | `1` | 1 | 1 × 10 |
| 10 | `4` | 4 | 4, 4, 2 |
| 3 | `10%` | `ceil(0.3)` = 1 | 1, 1, 1 |
| 3 | `5` | clamped to 3 | 3 |

## 5. Lifecycle hooks

| Hook | Purpose | Dispatch |
|---|---|---|
| `preDeploy` | Pre-flight checks, fetch scripts | lifecycle |
| `deploy` | Install the new version. Artifacts auto-download here | lifecycle |
| `routeTraffic` | Put the target back in service (start app pool, re-add to load balancer) | lifecycle |
| `postRouteTraffic` | Health checks, smoke tests | lifecycle |
| `on.failure` | Roll back the failed target | `on_failure`, same agent |
| `on.success` | Record success, notify | `on_success`, same agent |

Each hook takes `steps` only. A hook-level `pool` is a compile error, because every hook of a target runs on that target's agent. Both strategies accept all six hooks, and none is required. Step names are unique across all hooks of one deployment, so each output variable key names one step.

### Order per target

The four lifecycle hooks run **in sequence inside one dispatch** on the target's agent. A failed hook skips the remaining lifecycle hooks of that target. The outcome hooks run later, as separate dispatches on the same agent, with or without resources. An outcome hook runs only when the job defines it.

```mermaid
flowchart LR
    A[preDeploy] --> B[deploy] --> C[routeTraffic] --> D[postRouteTraffic]
    A -. fails .-> F
    B -. fails .-> F
    C -. fails .-> F
    D -. fails .-> F
    D -- all batches succeeded --> S[on.success]
    F[target failed] --> R[on.failure]
```

Inside a hook, steps follow the normal step rules. A step without `condition` runs only if the previous steps succeeded. A step with `continueOnError: true` that fails gives `SucceededWithIssues`, which counts as success for the halt rule.

Each step in a dispatch's job message names its hook ([api/agent-protocol.md](api/agent-protocol.md#jobmessage)). The agent sets `Strategy.CycleName` from it: `PreIteration` for `preDeploy`, `Iteration` for `deploy`, `routeTraffic` and `postRouteTraffic`, and `PostIteration` for `on.failure` and `on.success`.

`on.success` does **not** run after each batch. It runs once per target, after **all** batches have succeeded.

## 6. The halt rule

The rolling engine processes batches in order:

```
for k, batch in batches:
    create one lifecycle dispatch per target (pinned to the target's agent, batch_no = k)
    wait until all dispatches of batch k are final
    failed := { d in batch | d.result not in {Succeeded, SucceededWithIssues} }
    if failed is not empty:
        insert Skipped rows for every target of batches k+1..
        for d in failed: create on_failure dispatch on d's agent   # when the job has on.failure
        job.result := worst result of its dispatches, once all are final
        STOP
on all batches succeeded: create one on_success dispatch per target   # when the job has on.success
job.result := worst result of its dispatches, once all are final
```

The rule in words:

1. All dispatches of a batch run concurrently, each on its own target agent.
2. A failure does **not** cancel the other targets of the same batch. The engine waits until every dispatch in the batch is final.
3. A target has failed when its lifecycle result is anything other than `Succeeded` or `SucceededWithIssues`. That includes `Failed`, `Canceled`, a timeout, `AgentLost`, `AgentDisabled` and `TargetRemoved`.
4. If any target of batch `k` failed:
   - `on.failure` runs on **each failed target**, on the agent that claimed its lifecycle dispatch, or else the agent it was pinned to. A target that failed because its resource was removed, or because its agent is disabled, gets none: no agent could claim it.
   - Batches `k+1` and later are **skipped**. Their dispatch rows exist with result `Skipped` and the warning `batch <k> failed`, so the UI dispatch grid shows them.
   - The job result becomes `Failed` after the `on.failure` dispatches finish.
5. Targets that succeeded, in the failing batch or in earlier batches, get neither `on.failure` nor `on.success`. They keep the new version.
6. The job result is the worst result of all its dispatches, outcome hooks included, from worst `Canceled`, `Failed`, `SucceededWithIssues`, `Succeeded`. `Skipped` rows do not count, except that a job which skipped an offline target (`offlineTargets: skip`) is never better than `SucceededWithIssues`. A failed `on.success` therefore fails the job. With `continueOnError: true` on the job, `Failed` becomes `SucceededWithIssues`.

A deployment without resources follows the same rule with one target and one batch: `on.failure` after a failed lifecycle dispatch, `on.success` after a successful one.

Example: three targets, `maxParallel: 1`, the deploy script fails on `web-02`.

| Batch | Target | Lifecycle | Outcome hook | Version after the job |
|---|---|---|---|---|
| 1 | `web-01` | Succeeded | none | new |
| 2 | `web-02` | Failed (in `deploy`) | `on.failure` runs (rollback) | old (if rollback worked) |
| 3 | `web-03` | Skipped | none | old |

Job result: `Failed`. Run result: `Failed`.

After a halt the fleet runs mixed versions. Fix forward with a new run, or bring every target back to one version by rerunning the deploy stage of the last good run. See [runbooks/redeploy-previous-build.md](runbooks/redeploy-previous-build.md).

### A canceled run

A deployment whose condition is false under `canceled()`, as the default `succeeded()` is, stops when its run is canceled:

- Its queued dispatches, queued outcome hooks included, end `Canceled`.
- Every target of the batches not created yet gets a `Skipped` row with the warning `the run was canceled`.
- Its running dispatches get the cancel request in their agents' next heartbeat ([api/agent-protocol.md](api/agent-protocol.md#cancel-and-timeout)).
- The job ends when they are all final, with result `Canceled`.

After a cancel no new outcome hook is created, not even for a target that failed before the cancel. A deployment whose condition still holds under `canceled()`, such as `always()`, keeps rolling out, and its outcome hooks already queued stay queued, but it gets no new ones.

## 7. Agent lost during a deployment

The watchdog marks an agent `offline` when it has sent no heartbeat for 45 s (`MZ_HEARTBEAT_TIMEOUT`). Its running dispatches get `result=Failed` with the issue `AgentLost`. See [agents.md](agents.md#heartbeat-long-poll-and-the-watchdog).

For a rolling deployment:

- A lost lifecycle dispatch counts as a **failed target**. The halt rule applies: later batches are skipped. A queued lifecycle dispatch whose agent stays offline for 5 minutes also fails with `AgentLost`, as a failed target.
- `on.failure` is still queued for that agent. Outcome hooks are exempt from the 5-minute rule: each one waits for its agent until its `wait_until`, which is the time it was queued plus the job's `timeoutInMinutes` (`0` gives 360), on the database clock. A hook created late in a long rollout therefore still gets the full wait. It runs if the agent comes back before then.
- If the agent does not come back in time, the `on.failure` dispatch is marked `Skipped` with the warning `on.failure did not run: its agent did not come back within the job timeout` (code `AgentLost`). The target's state is then unknown and needs manual work. See [runbooks/agent-lost-during-deployment.md](runbooks/agent-lost-during-deployment.md).
- An `on.success` dispatch whose agent does not come back in time fails with `AgentLost`, so the job fails.
- Until the agent is online again, every later deployment that selects this target fails before batch 1 (`target offline: <name>`), unless it sets `offlineTargets: skip`.

Deleting an agent fails its queued dispatches, outcome hooks included, with `AgentLost` at once, and removes its resources.

### Removed, disabled and moved targets

The claim offers a target's dispatch only to an agent that is still that environment resource's agent ([api/agent-protocol.md](api/agent-protocol.md#get-jobsnext-long-poll)). So:

| Change after the job started | Effect |
|---|---|
| The resource was removed, the agent re-registered without the environment, the resource now belongs to another agent, or a pool target's agent left the pool, before the target's batch was created | The target gets a row that is already `Failed` with `TargetRemoved`. It is a failed target and halts the rollout. It gets no outcome hook |
| The same, while the target's dispatch is queued | The dispatch is never offered. The watchdog fails it with `TargetRemoved`, as a failed target. A queued outcome hook of that target fails the same way |
| The target's agent was disabled while its lifecycle dispatch is queued | The watchdog fails it with `AgentDisabled` on its next pass, as a failed target. It gets no `on.failure`, because a disabled agent cannot claim it |
| The target's agent was disabled while an outcome hook waits for it | The hook waits for its `wait_until` and then expires, as above |

## 8. Dispatch states

A dispatch is one unit of work for one agent: a job, a matrix leg, a target's lifecycle, or an outcome hook. The database keeps three statuses, `queued`, `running` and `finished`, and the result says how a finished dispatch ended. The REST API shows `queued`, `running`, `canceling` (running, with a cancel request) and `completed` ([api/rest.md](api/rest.md#status-values)). The diagram shows one dispatch.

```mermaid
stateDiagram-v2
    [*] --> queued: scheduler creates it
    [*] --> skipped: later batch after a halt or a cancel
    [*] --> failed: target removed before its batch
    queued --> running: agent claims it (long-poll, SKIP LOCKED)
    queued --> failed: lifecycle pinned to an agent offline 5 min or disabled
    queued --> failed: pinned agent deleted, or target removed or moved
    queued --> skipped: on_failure past wait_until
    queued --> failed: on_success past wait_until
    queued --> canceled: run canceled
    running --> queued: claim lost before the start, no cancel request
    running --> canceled: claim lost before the start, run canceled
    running --> succeeded: complete(Succeeded or SucceededWithIssues)
    running --> failed: complete(Failed)
    running --> failed: AgentLost (no heartbeat for 45 s)
    running --> canceling: timeout_at passed or run canceled
    canceling --> canceled: agent stops the process tree and reports
    canceling --> failed: past timeout_at without a run cancel (TimedOut)
    canceling --> failed: cancelTimeoutInMinutes passed (TimedOut)
    succeeded --> [*]
    failed --> [*]
    canceled --> [*]
    skipped --> [*]
```

The `hook` column of a dispatch is one of `job`, `lifecycle`, `on_failure`, `on_success`. VM and pool deployment dispatches also carry `batch_no`, `target_name` and `environment_resource_id`, and outcome hooks carry `wait_until`. For a pool target, `target_name` is the agent's name and `environment_resource_id` is the pool resource, so a pool's history is kept per pool resource and the run shows one row per agent.

## 9. job vs deployment vs matrix/parallel

| | `job` | `job` + `strategy.matrix` / `parallel` | `deployment`, no resources | `deployment`, VM or pool resources |
|---|---|---|---|---|
| Dispatches | 1 | 1 per matrix leg or parallel slot | 1 lifecycle dispatch, plus 1 outcome-hook dispatch | 1 lifecycle dispatch per target, plus outcome-hook dispatches |
| Agent | Any pool agent that meets the demands | Any pool agent that meets the demands | Any pool agent that meets the demands; the outcome hook on the same agent | Pinned: the target's own agent |
| `maxParallel` means | n/a | Cap on concurrent legs | n/a | Batch size |
| One unit fails | Job fails | That leg fails; no halt rule | Job fails | Halt rule: skip later batches, `on.failure` per failed target |
| Environment checks (since M10) | No | No | Yes | Yes |
| Artifact auto-download (since M9) | No | No | Yes, in `deploy` | Yes, in `deploy` |
| Rollback hook | No | No | `on.failure` | `on.failure` per failed target |

`maxParallel` means different things in a matrix and in `rolling`. In a matrix it only limits how many legs run at the same time. In `rolling` it sets the batch size, and a failed batch stops the job.

## 10. lockBehavior interplay

`lockBehavior` (`sequential` | `runLatest`) is a root or stage key. It defaults to `sequential`. It is stored in the Plan and takes effect when the environment has an `exclusive_lock` check. See [environments-and-approvals.md](environments-and-approvals.md#exclusive_lock).

- A stage takes its locks only after every other check passed, so a run is approved first, then it takes the lock. An approved run can still wait for the lock (`waitingReason: lock`).
- The lock is per environment. The stage takes it when it starts and releases it when all its jobs are final. A rolling job holds the lock for every batch, through the halt and the `on.failure` dispatches.
- When another stage holds the lock:
  - `sequential`: the stage waits its turn; a freed lock goes to the waiting stage of the oldest run.
  - `runLatest`: older runs of the same pipeline that are waiting for the same lock are canceled, and the newest run waits. Their pending approvals become `canceled`. Runs of other pipelines that deploy to the environment, and the run that holds the lock, are not canceled.
- A target agent runs one job at a time. If a target is busy with another job, its dispatch stays queued and its batch waits.

```yaml
- stage: Deploy_production
  lockBehavior: sequential          # one deployment per environment at a time
  jobs:
    - deployment: DeployIIS
      environment: { name: production, resourceType: virtualMachine, tags: iis,web }
```

## 11. You want X, write Y

| You want | Write |
|---|---|
| All targets at once | `strategy: { runOnce: { deploy: ... } }` |
| One target at a time | `strategy: { rolling: { maxParallel: 1, ... } }` |
| N targets at a time | `strategy: { rolling: { maxParallel: N, ... } }` |
| A share of the fleet per batch | `strategy: { rolling: { maxParallel: "25%", ... } }` |
| Only VMs that carry several tags | `environment: { name: production, resourceType: virtualMachine, tags: iis,web }` |
| Every VM except those with a tag | `environment: { name: production, resourceType: virtualMachine, tags: '!iis' }` |
| Only VMs with no tags | `environment: { name: production, resourceType: virtualMachine, tags: none }` |
| One specific VM | `environment: production.web-01` |
| Every agent of a pool | Add the pool on the environment's Resources tab, then `environment: { name: production, resourceType: pool }` |
| Only the tagged agents of a pool | `environment: { name: production, resourceType: pool, tags: web }` |
| Deploy to the online targets when some are offline | `offlineTargets: skip` in the `environment` mapping |
| A deployment that is not tied to a VM | `environment: staging` plus a `pool` |
| Roll back a failed target | `on.failure` steps (run on that target's agent) |
| Something after the whole fleet succeeded | `on.success` steps (one per target) |
| No automatic artifact download | `download: none` in the `deploy` hook |
| One deployment per environment at a time | An `exclusive_lock` check on the environment, plus `lockBehavior: sequential` |
| Leave a broken VM out of deployments | Disable its agent, or remove its resource from the environment |
| A canary strategy | Not supported (`canary` is a compile error). Use `rolling` with a small first `maxParallel` |

## 12. Open items

Settled in M7:

- A **disabled** target agent is left out of the target set, with a warning that names it. A target whose agent is disabled while its lifecycle dispatch is queued fails with `AgentDisabled`, as a failed target.
- A selection with **zero** targets fails the job before any dispatch, with a message that names the environment and the selectors.
- `resourceName` and `resourceId` narrow the set that `tags` selects.
- `rolling` without any resource selector runs as one lifecycle dispatch on a pool agent, like `runOnce`, and the compiler warns. `resourceName`, `resourceId` or `tags` without `resourceType` make a VM deployment.
- Both strategies accept all six hooks; none is required.
- For a deployment without resources, `on.failure` and `on.success` run in a follow-up dispatch pinned to the agent that ran the lifecycle dispatch.
- A failed `on.success` hook fails the job.
- `maxParallel` takes a whole number from `1` or a percentage from `1%` to `100%`. `0`, `0%`, `150%` and `12.5%` are compile errors.
- Hooks map to `Strategy.CycleName` as `PreIteration` (`preDeploy`), `Iteration` (`deploy`, `routeTraffic`, `postRouteTraffic`) and `PostIteration` (`on.failure`, `on.success`). Each step of the job message names its hook.
- A hook-level `pool` is a compile error.
- `lockBehavior` defaults to `sequential` when neither the root nor the stage sets it.

Still open:

- **TBD:** `Environment.Id` is not set yet; it needs an environment lookup when the job starts.
