# ADR 0037: A database-held retention policy and a leader pruner that deletes runs through the run delete path

> Status: Accepted 2026-11-01. Builds on [ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md) (artifact records, the deletion schedule), [ADR 0026](0026-stage-attempts-retention-leases-structured-job-logs-and-new-pipeline-wizard.md) (retention leases) and the run delete route of 2026-10-30 ([api/rest.md](../api/rest.md#delete-apirunsid)).

**Status:** Accepted (2026-11-01)

## Context

- Until now retention only removed the contents of runs: `CI_ARTIFACT_RETENTION_DAYS` and `CI_ARTIFACT_KEEP_RUNS` prune artifacts, `CI_LOG_RETENTION_DAYS` purges log lines, and a fixed 7 days expires cache entries ([TD-73](../tech-debt.md#register)). The run rows, stages, dispatches, timelines and test results of a busy pipeline grow without bound, and the only way to remove them is to delete one run at a time or the whole pipeline.
- The settings are global and read from the environment, so one project cannot keep more than another.
- What a run is kept for already has one definition: `derivedLeases` in `store/leases.go` (the newest successful run, an environment's current deployment, a redeploy source, a pipeline resource of a live run), `run_leases` (a pin: a lease with no expiry made by `POST /api/runs/{id}/leases`, ADR 0026), and the guard of `DELETE /api/runs/{id}` (`store.RunDeletionOf`). The delete itself is `store.DeleteRuns`, which also queues the artifacts' objects in `object_deletions`, where the existing sweep removes them.
- Requirements: a global default with project and pipeline overrides; "keep the last N runs and/or runs younger than D days"; a dry run in the UI before saving; storage usage per project; a background pruner on the leader only that is batched, bounded and never blocks the scheduler; every policy change and every deletion audited.

## Decision

**A policy is four optional numbers at three levels.** Table `retention_policies` (migration 0025) holds at most one row for the global default, one per project and one per pipeline, each with `keep_runs`, `keep_days`, `cache_days` and `cache_max_mb`. `NULL` inherits from the next wider level; `0` means "no limit"; below the global row is a built-in default (`0`, `0`, `7`, `0`), so an upgraded server deletes nothing it did not delete before. `store.EffectivePolicy` resolves it for the API; one SQL fragment (`effPolicy`) resolves it for every pipeline in the pruner, the dry run and the cache passes.

**How N and D combine.** A finished run is deleted only when it is outside every limit that is set: beyond the newest `keep_runs` finished runs of its pipeline (when above 0) **and** finished more than `keep_days` days ago (when above 0). So a run is kept if *either* limit keeps it; with one limit set that limit decides; with none, nothing is deleted. N counts finished runs of any result, per pipeline. This is the conservative reading of "and/or": the union of the two keep sets.

**What is never deleted.** The candidate query (`store.RetentionCandidates`) excludes, in the same query for the pruner and the dry run: runs held by a derived lease with the newest *one* successful run of each pipeline (so a policy never removes the rollback base; `CI_ARTIFACT_KEEP_RUNS` does not apply to run deletion, the policy's N does), an environment's current deployment, redeploy sources, resources of live runs, runs with a pin, and every run that has not completed. **Pinned** is the existing concept: a row in `run_leases`, which has no expiry, so no new definition is needed. The pruner re-applies the run delete guard (`RunDeletion.Blocked`, `Current`) under each run's row lock, so a pin, a redeploy or a finishing trigger event that appears after the query still wins; such a run is skipped and counted.

**The pruner reuses the delete path.** `retention.RunPruner` (leader only, started beside the other loops in `serve.go`) runs hourly, or every minute while a pass hit its cap. A pass does nothing while no level sets `keep_runs` or `keep_days`. It reads candidates in id order, 20 runs per transaction (`LockRun`, `RunDeletionOf`, `DeleteRuns`, one `run.delete` audit row per run with no actor and `by: retention`), pauses 100 ms between transactions, deletes at most 2,000 runs per pass, and sets `lock_timeout` to 5 s, so it queues behind nothing and the scheduler, which never reads a finished run, does not wait on it. It then sweeps the object deletions that are due, with the same function the artifact pruner uses, and logs and audits (`retention.pass`) a summary. No delete SQL is new.

**Cache.** `ExpireCache` takes each pipeline's effective `cache_days` (default 7, `0`: never) and the new `EvictCache` removes, per pipeline, the least recently used entries beyond `cache_max_mb`, using `cache_entries.last_used_at`, which a restore sets at most once an hour. Both run in the existing artifact retention pass and queue objects in `object_deletions`.

**Environment variables.** `CI_ARTIFACT_*` and `CI_LOG_RETENTION_DAYS` keep their names, defaults and meaning: they prune the artifacts and log lines of runs that survive, for every project. They are not copied into the table; the global default screen shows them read-only. A run the policy deletes takes its logs, artifacts and test results with it, whatever those settings say.

**Dry run.** `POST …/retention/preview` stores the proposed policy in a transaction, runs `RetentionCandidates`, and rolls back. The list is therefore the pruner's own query result, not a second implementation. It returns a count (capped at 10,000), the oldest 100 runs and the artifact bytes.

**Usage.** `GET /api/projects/{p}/retention` returns bytes of artifacts and cache entries per pipeline, measured, and log bytes as `dispatches.log_line_count` times 100, marked as an estimate.

**Permissions.** `retention.view` and `retention.edit` are judged in the project; `retention.defaults.edit` is global. Migration 0025 grants `retention.view` to roles that hold `runs.view` at All; the other two belong to Admin until an administrator grants them. Policy changes write `retention.update` with the policy before and after.

**UI.** Project settings > Retention (policy form, storage, dry run); a Retention section on the pipeline edit screen; Administration > Retention defaults. One shared form, existing components only ([web-ui.md section 23](../web-ui.md#23-retention)).

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Seed the global default from `CI_ARTIFACT_*` into the table | Medium | The variables prune artifacts, not runs. Copying them makes a deployment's behaviour depend on the order of an env change and a UI edit, and a second source of truth. Kept as separate layers, documented (TD-251 tracks merging). |
| Union vs intersection of N and D as "keep" sets | Low | Deleting a run that either limit would keep surprises the person who set both; keeping a run any limit keeps cannot lose data the policy promised. |
| A new pruner with its own delete SQL | High | `DeleteRuns` already holds the ordering of foreign keys, the object queue and the schedule state; a copy would drift. |
| Evaluate the policy in Go over all runs | Medium | Loads every run into memory per pass; the window query ranks in the database and pages by id. A pure Go function would also be a second definition of the rule next to the SQL. |
| A `pinned` boolean on `runs` | Low | `run_leases` already is the pin, with the creator, a note and the permission `runs.retain`. |
| Dry run by a copy of the query with the policy as parameters | Medium | Two queries to keep equal. A rolled-back write runs the one query. |
| Dry run from the saved policy only | Low | The user must save a policy that deletes runs before seeing what it deletes. |
| Per-project overrides of the artifact and log settings | Medium | A larger change to `PruneCandidates` and the log purge; deferred (TD-251). |
| Measure log bytes exactly | Medium | `octet_length` over `log_lines` scans the largest table on every page view (TD-252). |

## Consequences

**Positive**

- A project or pipeline can bound its run history by count and age; a bad policy is caught by the dry run before it is saved.
- The pruner, the dry run and the run delete route cannot disagree about what is protected.
- No behaviour changes on upgrade: the default policy deletes nothing new and keeps the 7-day cache expiry.

**Negative**

- A deletion is permanent, and a policy set too low removes history; the audit log records each run and the policy change, but a deleted run cannot be restored.
- A batch of 20 runs deletes its log lines inside one transaction (TD-250).
- Two retention systems stay in place: the environment variables for artifacts and logs, and the table for runs and cache (TD-251).
- Usage figures are computed on request, and logs are estimated (TD-252); the dry run is capped and unpaged (TD-254); the cache cap is per pipeline with approximate recency (TD-253).

**Revisit** when a project's run table passes a few million rows (the candidate query ranks all finished runs of the pipelines that have a limit), or when a person needs "why was this run kept" per run.

## Shortcuts

TD-250, TD-251, TD-252, TD-253 and TD-254 in [tech-debt.md](../tech-debt.md#register). [TD-73](../tech-debt.md#register) is updated: cache entries now leave on the policy's age or size, but no route purges one by key.
