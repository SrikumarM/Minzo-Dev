# ADR 0020: Tier 1 tasks run as thin native runners, connections join a job at claim, caches are indexed rows, and server HTTP calls leave the scheduler transaction

> Status: implemented in milestone M12. Builds on [ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md) (sealer, connections), [ADR 0015](0015-scheduler-reconcile-deployments-and-status-outbox.md) (scheduler, server steps), [ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md) (object store) and [ADR 0019](0019-secrets-variable-groups-and-secure-files.md) (claim-time delivery).

This record explains how M12 adds the eleven remaining Tier 1 tasks, how a job gets the connections its tasks name, how `PipelineCache@1` stores and finds entries, how `HttpRequest@1` runs in a `pool: server` job, and what the compiler now checks. It is for anyone changing a task runner, the claim, the server step loop, the cache routes or the task manifests. The product rules are in the plan ([2026-10-23-0002](../plans/2026-10-23-0002-feat-tier1-task-catalogue-plan.md)); each task's user-facing rules are on its page under [tasks/](../tasks/README.md).

**Status:** Accepted (2026-10-23); implemented in M12

## Context

- The registry exists: `internal/server/tasks` embeds `catalog.yaml` and 20 manifests, and the compiler checks task names, pools, known inputs, pick lists and `connection:<kind>` inputs. `requiredWhen` is recorded but not enforced (TD-35), and no code adds a task's demands (TD-56).
- The agent dispatches steps through `taskRunners["Name@major"]`. Seven runners exist (scripts, artifacts, secure files). A runner gets expanded inputs, the job's folders, `s.exec`, logging, outputs and the masker. There is no post-job hook.
- `servertasks.Step` is a pure function of inputs, stored progress and the database time; the scheduler calls it inside the reconcile transaction on the leader. Only `Wait@1` and `ManualApproval@1` run there.
- The job message has carried an empty `connections` map since M7. Connection auth is sealed (`connections.auth_enc`); registry connections hold a username and password, generic ones a token or a username and password.
- The object store has presigned PUT and GET, size and delete, but no list. Artifacts use tar+gzip with expansion caps (ADR 0017).
- Go dependencies are limited to architecture.md section 4. Scale: about 500 agents, one job each.

## Decision

**Runners**

- Every Tier 1 task is a native runner over what the standard library or the host already has. File tasks walk with `filepath.WalkDir` and a shared minimatch-style matcher (lines applied in order, `!` removes). FileArchive and FileExtract use `archive/zip`, `archive/tar` and `compress/gzip`; FileExtract decides the format from the file header and reuses `checkEntry` so no entry leaves the destination.
- ContainerImage and ComposeServices build `docker` and `docker compose` command lines with pure functions and run them with `s.exec`. Each job gets its own `DOCKER_CONFIG` under the agent temp folder, which the agent already wipes at job end, so a registry login never reaches another job.
- The IIS tasks build `appcmd.exe` command lines with pure functions, tested on every platform; the runners that execute them are built only for Windows.
- ConfigTransform is a Go engine: JSON and XML variable substitution, and XDT over a small order-preserving DOM. Locators take an XPath subset (child steps, `*`, `.`, `..`, and `[@a='v']`, `[@a]`, `[n]` predicates joined with `and`/`or`); anything else, and `xdt:Import`, fails the task by name. `CI_ALLOW_UNSAFE_XDT` is dropped. IISSiteDeploy calls the same engine.
- A runner may queue a post-job action. The executor runs the queue after the last step, newest first, only while the job is still succeeding, each as its own timeline record.

**Inputs a v1 runner cannot honour**

- They are compile errors through the manifest's `unsupported` and `unsupportedValues`, as FileArchive's `7z` already is: `waitForCompletion: 'true'`, the `connection:cloud` inputs, IISSiteDeploy's Web Deploy inputs, and `url` in a `pool: server` HttpRequest step.

**Connections in a job**

- When the scheduler writes a dispatch it records the names, expanded with the job's dispatch-time variables, of the registry and generic connections its steps name in `dispatches.connection_refs`. The claim opens them, in the claim transaction next to `addSecrets`, into `connections[name] = {kind, url, auth}` of the answer only. A fork run's job gets none.
- The agent adds every delivered password and token to its masker; the server's pass-2 masker adds the auth of the dispatch's connection refs.

**PipelineCache**

- Migration `0009` adds `cache_entries(pipeline_id, scope, key, object_key, size, created_at)`, unique on `(pipeline_id, scope, key)`, with a `text_pattern_ops` index for prefix search. Scope is the full branch ref.
- Job-token routes `/cache/restore`, `/cache/save` and `/cache/commit` resolve a key against the run's branch, then the pipeline's default branch, then each restore prefix (newest first), and hand out presigned URLs. A commit inserts with `ON CONFLICT DO NOTHING`, so the first save wins and a loser's object is queued for deletion.
- A fork run's cache step makes no request, and the routes refuse a fork. The retention loop deletes entries 7 days after their save. Store failures are a miss on restore and a warning on save.

**HttpRequest in pool: server**

- The scheduler special-cases `HttpRequest@1` like `ManualApproval@1`. The first look stores `Pending` and, after commit, hands the request to a bounded worker pool on the leader. The worker sends it with a client timeout and no redirect following, judges status and criteria, writes the result into the step's progress in its own short transaction, and wakes the run. A later reconcile finishes the step, schedules a retry at `NextAt`, or fails it. A `Pending` step older than its timeout plus a margin is sent again by a new leader, so delivery is at least once.
- In `pool: server` the base URL comes only from a generic connection. Request building, auth, status lists, criteria and body logging live in one package that the agent runner and the server worker share.

**Compiler**

- Each manifest's `requiredWhen` is parsed at load with a small grammar (`input = value words`, `input is empty`, `and` before `or`, trailing parenthesised prose stripped); a parse error fails `Load`. At compile time a condition that reads only literal inputs is enforced, and the error names the condition.
- A manifest may list `demands`; the compiler appends them to the job's demands: `bash` (BashScript), `docker` (ContainerImage, ComposeServices) and `Agent.OS -equals Windows` (IIS tasks).

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Resolve connections into the stored job message | Low | Puts credentials in `dispatches.message` in plain JSON, against security.md. |
| Seal resolved connections onto the dispatch row | Low | A second sealed copy per job, and an edited connection would not reach queued jobs. |
| Send the server HTTP request inside `Step` | Low | The reconcile transaction would wait up to `timeoutSeconds` times `retries` on the network and hold the run's locks. |
| Any `url` in `pool: server` | Low | Lets a pipeline author make the server call internal addresses (SSRF). |
| Find cache entries by listing object keys | Medium | The store has no list call, and listing gives no first-save-wins or retention. |
| Let fork runs restore or save caches | Low | A restore could read credentials trusted runs cached; a save could plant an entry the base branch later restores. |
| Full XPath 1.0 | High | A library-sized effort for locators that use simple paths in practice (TD row). |
| Docker Engine API client | High | A new dependency; the task pages say the tasks wrap the CLI. |
| IIS through COM or a PowerShell module | Medium | Not testable off Windows; `appcmd` ships with IIS and its argv is testable everywhere. |
| Keep `CI_ALLOW_UNSAFE_XDT` | Low | The Go engine cannot load external transform code, so the switch would unlock nothing. |

## Consequences

- Eleven runners, one shared HTTP package, one glob matcher and one XDT engine join the agent; the agent binary stays dependency-free beyond section 4.
- The claim gains one query, only for dispatches with connection refs.
- Leader failover can send a server HTTP request twice; the task page says so.
- `PipelineCache@1` adds a table, three agent routes and a retention sweep.
- Inputs a runner cannot honour fail at compile time, so pipelines learn early; each deferral has a tech-debt row.

## Revisit when

- Teams need `waitForCompletion: 'true'` (a callback route and a single-use token).
- Cache storage cost shows: add a size cap and a per-pipeline quota.
- A locator needs XPath outside the subset.
- Docker CLI output parsing becomes fragile.
