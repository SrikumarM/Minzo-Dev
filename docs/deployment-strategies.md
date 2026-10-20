# Deployment strategies

> Status: design specification (Phase A). Not implemented yet.

This document explains how the platform turns a `deployment` job into dispatches. It covers which targets a job selects, how targets are batched, the order lifecycle hooks run in, and what happens when a target fails (the halt rule).

Related: [yaml-reference.md](yaml-reference.md) (keys), [environments-and-approvals.md](environments-and-approvals.md) (checks and locks), [agents.md](agents.md) (how VMs join an environment), [artifacts-and-redeploy.md](artifacts-and-redeploy.md) (artifact download and redeploy).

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

There are two shapes:

| Shape | `environment` value | Dispatches | Runs on |
|---|---|---|---|
| Without resources | `staging` (a name, no `resourceType`) | One dispatch that runs all lifecycle hooks | Any agent of the job's `pool` that meets the demands |
| With VM resources | `{name, resourceType: virtualMachine, tags}` | One lifecycle dispatch per target, created in batches, plus `on.failure` / `on.success` dispatches | The agent registered as each target resource |

The `environment` key accepts three forms:

```yaml
environment: production                 # name only
environment: production.web-01          # name.resource
environment:                            # full form
  name: production
  resourceType: virtualMachine
  tags: iis,web                         # resourceName / resourceId also allowed
```

Both shapes share these rules:

- The environment checks run before the stage starts: branch control, required template, approval, exclusive lock. See [environments-and-approvals.md](environments-and-approvals.md).
- `checkout` is implicitly `none`. Add `checkout: self` or `checkout: <alias>` to a hook when you need sources.
- The run's artifacts download automatically at the start of the `deploy` hook into `$(Pipeline.Workspace)/<artifact>`. Put `download: none` in the hook to opt out.
- Steps can read `Environment.Name`, `Environment.Id`, `Environment.ResourceName`, `Environment.ResourceId`, `Strategy.Name` and `Strategy.CycleName`. See [variables.md](variables.md).

### Deployment without resources

The job runs once, on one pool agent. Use it for work that is not tied to a specific machine: a database migration, a call to an internal API, a cache flush.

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

Each target is a VM whose agent joined the environment at registration (`ci-agent configure --environment production --tags iis,web`, see [agents.md](agents.md)). Every target runs its own hooks on its own agent. Excerpt from [examples/templates-repo/stages/deploy-iis.yml](../examples/templates-repo/stages/deploy-iis.yml):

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

## 2. Target selection

For a VM deployment the scheduler computes the target list once, when the job starts:

```
targets := environment_resources(env) WHERE tags ⊇ requested tags ORDER BY name
```

Rules:

1. **Candidates.** Every resource of the named environment is a candidate.
2. **All listed tags.** A resource is a target only if it carries **every** tag in `tags`. `tags: iis,web` selects resources tagged `iis` *and* `web`. A resource tagged only `iis` is not selected. Tag order does not matter. With no `tags`, every resource of the environment is a target.
3. **Sorted by name.** Targets are ordered by resource name, and batches follow that order. The sort is by string, so `web-10` sorts before `web-2`. Zero-pad names (`web-02`, `web-10`) when batch order matters.
4. **Snapshot at job start.** The list is fixed when the job starts. A VM that registers, is retagged or is removed during the job does not change that job's targets. It takes part in the next run.
5. **Offline enabled target fails the job before batch 1.** If any target's agent is enabled but not `online`, the job fails with `target offline: <name>` before any dispatch is created. No hook runs on any target, including `on.failure`. This rule prevents silent drift: the platform never deploys to part of a fleet while a member is unreachable.

Worked example. Environment `production` has these resources:

| Resource | Tags | Agent |
|---|---|---|
| `api-01` | `docker`, `orders` | online |
| `web-01` | `iis`, `web` | online |
| `web-02` | `iis`, `web` | online |
| `web-03` | `iis` | online |
| `web-04` | `iis`, `web` | offline (enabled) |

- `tags: iis,web` selects `web-01`, `web-02`, `web-04`. `web-04` is offline, so the job fails with `target offline: web-04` and nothing is deployed.
- `tags: iis` selects `web-01`, `web-02`, `web-03`, `web-04`. The job fails for the same reason.
- `tags: docker,orders` selects `api-01` only. The job runs.

To deploy while `web-04` is down, bring its agent back online, or take the resource out of the target set (edit its tags or remove it from the environment). See [runbooks/agent-lost-during-deployment.md](runbooks/agent-lost-during-deployment.md).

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

Without resources, `runOnce` gives one dispatch on one pool agent. With VM resources, it gives one lifecycle dispatch per target, all in batch 1. The halt rule still applies: `on.failure` runs on each failed target and the job fails. Because there is only one batch, nothing is skipped.

## 4. rolling

`rolling` deploys to the targets in batches of size `n`. Batch `k+1` starts only after every dispatch of batch `k` is final and none of them failed.

```yaml
strategy:
  rolling:
    maxParallel: 25%      # or an integer: 1, 2, 5 ...
```

### Batch size

```
n := maxParallel is "x%" ? ceil(len(targets) * x / 100) : maxParallel
n := clamp(n, 1, len(targets))
batches := chunk(targets, n)
```

- An integer is the batch size.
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

Each hook takes `{steps, pool}`. The compiler checks that each hook is valid for the chosen strategy.

### Order per target

The four lifecycle hooks run **in sequence inside one dispatch** on the target's agent. A failed hook skips the remaining lifecycle hooks of that target. The outcome hooks run later, as separate dispatches on the same agent.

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

`on.success` does **not** run after each batch. It runs once per target, after **all** batches have succeeded.

## 6. The halt rule

The rolling engine processes batches in order:

```
for k, batch in batches:
    create one lifecycle dispatch per target (agent = target's agent, batch_no = k)
    wait until all dispatches of batch k are final
    failed := { d in batch | d.result not in {Succeeded, SucceededWithIssues} }
    if failed is not empty:
        for d in failed: create on_failure dispatch on the same agent   # rollback hook
        mark batches k+1.. as Skipped (rows are created for visibility)
        job.result := Failed once the on_failure dispatches finish
        STOP
on all batches succeeded: create one on_success dispatch per target; job Succeeded
```

The rule in words:

1. All dispatches of a batch run concurrently, each on its own target agent.
2. A failure does **not** cancel the other targets of the same batch. The engine waits until every dispatch in the batch is final.
3. A target has failed when its lifecycle result is anything other than `Succeeded` or `SucceededWithIssues`. That includes `Failed`, `Canceled`, a timeout, and `AgentLost`.
4. If any target of batch `k` failed:
   - `on.failure` runs on **each failed target**, on that target's agent.
   - Batches `k+1` and later are **skipped**. Their dispatch rows exist with status `skipped`, so the UI dispatch grid shows them.
   - The job result becomes `Failed` after the `on.failure` dispatches finish.
5. Targets that succeeded, in the failing batch or in earlier batches, get neither `on.failure` nor `on.success`. They keep the new version.

Example: three targets, `maxParallel: 1`, the deploy script fails on `web-02`.

| Batch | Target | Lifecycle | Outcome hook | Version after the job |
|---|---|---|---|---|
| 1 | `web-01` | Succeeded | none | new |
| 2 | `web-02` | Failed (in `deploy`) | `on.failure` runs (rollback) | old (if rollback worked) |
| 3 | `web-03` | Skipped | none | old |

Job result: `Failed`. Run result: `Failed`.

After a halt the fleet runs mixed versions. Fix forward with a new run, or bring every target back to one version with a redeploy of the last good build. See [runbooks/redeploy-previous-build.md](runbooks/redeploy-previous-build.md).

## 7. Agent lost during a deployment

The watchdog marks an agent `offline` when it has sent no heartbeat for 45 s (`CI_HEARTBEAT_TIMEOUT`). Its running dispatches get `result=Failed` with the issue `AgentLost`. See [agents.md](agents.md#heartbeat-long-poll-and-the-watchdog).

For a rolling deployment:

- A lost lifecycle dispatch counts as a **failed target**. The halt rule applies: later batches are skipped.
- `on.failure` is still queued for that agent. It runs if the agent comes back before the dispatch's `timeout_at`.
- If the agent does not come back in time, the `on.failure` dispatch is marked `Skipped` with an issue. The target's state is then unknown and needs manual work. See [runbooks/agent-lost-during-deployment.md](runbooks/agent-lost-during-deployment.md).
- Until the agent is online again, every later deployment that selects this target fails before batch 1 (`target offline: <name>`).

## 8. Dispatch states

A dispatch is one unit of work for one agent: a job, a matrix leg, a target's lifecycle, or an outcome hook. The diagram shows one dispatch. State names are indicative; the exact enum is fixed in milestone M7.

```mermaid
stateDiagram-v2
    [*] --> queued: scheduler creates dispatch
    [*] --> skipped: later batch after a halt
    queued --> running: agent claims it (long-poll, SKIP LOCKED)
    queued --> failed: pinned agent offline for 5 min
    queued --> skipped: on_failure of a lost agent, timeout_at passed
    queued --> canceled: run canceled
    running --> succeeded: complete(Succeeded or SucceededWithIssues)
    running --> failed: complete(Failed)
    running --> failed: AgentLost (no heartbeat for 45 s)
    running --> canceling: timeout_at passed or run canceled
    canceling --> canceled: agent stops the process tree and reports
    canceling --> failed: cancelTimeoutInMinutes passed (force-fail)
    succeeded --> [*]
    failed --> [*]
    canceled --> [*]
    skipped --> [*]
```

The `hook` column of a dispatch is one of `job`, `lifecycle`, `on_failure`, `on_success`. VM deployment dispatches also carry `batch_no` and `environment_resource_id`.

## 9. job vs deployment vs matrix/parallel

| | `job` | `job` + `strategy.matrix` / `parallel` | `deployment`, no resources | `deployment`, VM resources |
|---|---|---|---|---|
| Dispatches | 1 | 1 per matrix leg or parallel slot | 1 | 1 lifecycle dispatch per target, plus outcome-hook dispatches |
| Agent | Any pool agent that meets the demands | Any pool agent that meets the demands | Any pool agent that meets the demands | Pinned: the target's own agent |
| `maxParallel` means | n/a | Cap on concurrent legs | n/a | Batch size |
| One unit fails | Job fails | That leg fails; no halt rule | Job fails | Halt rule: skip later batches, `on.failure` per failed target |
| Environment checks | No | No | Yes | Yes |
| Artifact auto-download | No | No | Yes, in `deploy` | Yes, in `deploy` |
| Rollback hook | No | No | `on.failure` | `on.failure` per failed target |

`maxParallel` means different things in a matrix and in `rolling`. In a matrix it only limits how many legs run at the same time. In `rolling` it sets the batch size, and a failed batch stops the job.

## 10. lockBehavior interplay

`lockBehavior` (`sequential` | `runLatest`) is a root or stage key. It takes effect when the environment has an `exclusive_lock` check. See [environments-and-approvals.md](environments-and-approvals.md#exclusive_lock).

- In the reference check order (branch control, required template, approval, exclusive lock) a run is approved first, then it takes the lock. An approved run can still wait for the lock.
- The lock is per environment. The stage takes it when it starts and releases it when all its jobs are final. A rolling job holds the lock for every batch, through the halt and the `on.failure` dispatches.
- When another run holds the lock:
  - `sequential`: the stage waits its turn.
  - `runLatest`: older runs that are waiting for the same lock are canceled, and the newest run waits. Approvals given to those older runs are discarded with them.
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
| One specific VM | `environment: production.web-01` |
| A deployment that is not tied to a VM | `environment: staging` plus a `pool` |
| Roll back a failed target | `on.failure` steps (run on that target's agent) |
| Something after the whole fleet succeeded | `on.success` steps (one per target) |
| No automatic artifact download | `download: none` in the `deploy` hook |
| One deployment per environment at a time | An `exclusive_lock` check on the environment, plus `lockBehavior: sequential` |
| A canary strategy | Not supported (`canary` is a compile error). Use `rolling` with a small first `maxParallel` |

## 12. Open items

- **TBD:** handling of a **disabled** target agent. The offline rule only fails the job for *enabled* agents. Whether a disabled resource is left out of the target set, or kept and left queued, is not decided.
- **TBD:** result when the tag filter selects **zero** targets (proposed: compile or job error).
- **TBD:** how `resourceName` / `resourceId` combine with `tags` in the rolling engine.
- **TBD:** whether `rolling` without `resourceType: virtualMachine` is a compile error or behaves like `runOnce`.
- **TBD:** exact set of hooks valid per strategy (the compiler validates it).
- **TBD:** for a deployment without resources, whether `on.failure` / `on.success` run in the same dispatch or in a follow-up dispatch on the same agent.
- **TBD:** job result when an `on.success` hook fails.
- **TBD:** validation of `maxParallel` values such as `0`, `0%`, `150%` or `12.5%`.
- **TBD:** mapping of hooks to `Strategy.CycleName` (`PreIteration`, `Iteration`, `PostIteration`). The agent protocol example shows `Iteration` for a rolling `deploy` hook.
- **TBD:** the semantics of a hook-level `pool` on VM deployments, where each target is pinned to its own agent.
- **TBD:** the default `lockBehavior` when neither root nor stage sets it. See [yaml-reference.md](yaml-reference.md).
