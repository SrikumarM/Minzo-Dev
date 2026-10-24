# ADR 0026: Reruns are new stage attempts inside the same run, retention leases name why a run is kept, job logs have standard steps, groups and inputs, and the New pipeline wizard is a page

> Status: Accepted for milestone M14e. Builds on [ADR 0015](0015-scheduler-reconcile-deployments-and-status-outbox.md) (the reconcile loop and the status outbox), [ADR 0016](0016-agent-executor-spool-and-job-reports.md) (the executor, the spool and the job reports), [ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md) (artifact records), [ADR 0018](0018-environment-checks-approvals-and-locks.md) (approvals and locks), [ADR 0019](0019-secrets-variable-groups-and-secure-files.md) (masking), [ADR 0021](0021-web-ui-spa-embed-and-live-logs.md) (live logs), [ADR 0022](0022-roles-own-scope-robots-audit-chain-and-guide.md) (roles and Own scope) and [ADR 0025](0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md) (folder records, the overlay layer). It reverses the M14b cut of in-run rerun, and amends [docs/logging-commands.md](../logging-commands.md) ("collapsing is not in v1") and the Projects category of [docs/web-ui.md](../web-ui.md) section 1.

This record explains how M14e answers one request: make the pipelines screens, the run page, the job log and the New pipeline flow follow a reference flow the user supplied as 18 screenshots, with detailed job output, rerun of stages, retention leases, and two sidebar fixes. The decisions that need a record are the attempt model for rerun, retention leases, the structured job log and the new routes. The design is in the milestone's system-design document.

**Status:** Accepted (2026-10-24)

## Context

- A run's stages and jobs are one row each: `run_stages` is unique on `(run_id, name)` and `run_jobs` on `(stage_id, name, instance)`. The scheduler reads them in `load`, decides, and treats a `completed` run as terminal. M14b cut "Rerun failed jobs", "Rerun all jobs" and "Rerun just this stage" for five stated reasons: no attempts in the scheduler, a finished run would reopen, its posted git status and deployment records would change, artifact names would collide, and approval gates would need a second pass. The user now asks for them explicitly.
- `timeline` and `log_lines` are keyed by dispatch. The server accepts a record or a log batch only for a `seq` from 1 to the number of steps in the job message. The agent writes a few lines of its own and one record per step. `##[group]` and `##[endgroup]` are stored as plain lines and the UI does not fold them.
- Retention (M9) is two passes: artifacts of runs older than `CI_ARTIFACT_RETENTION_DAYS` are pruned except redeploy sources, the newest `CI_ARTIFACT_KEEP_RUNS` successful runs of each pipeline and runs pinned as resources; log lines are purged by dispatch age. The reasons are code in a query, not data.
- `internal/server/gitprovider` can `ls-remote`, fetch, read a file, list pull requests and post statuses. It cannot list repositories. The New pipeline dialog takes a typed repository path.
- A permission change reaches every replica through `role_grants` and `rbac_state.version` (ADR 0022); migration 0012 shows the pattern for new permissions.
- The Projects category holds the largest scrolling block of the sidebar, and in the collapsed rail its scroll box paints a platform scrollbar.
- Constraints: no dependency beyond `docs/architecture.md` section 4 and ADR 0024's list; servers upgrade before agents (forward-only migrations) and an old agent must keep working; no third-party product name in code, copy or docs; a log still has the per-dispatch cap of 1,000,000 lines, 32 KiB per line and 1,000 lines per batch.

## Decision

**Reruns are new attempts of a stage, inside the same run**

- `run_stages` and `run_jobs` gain `attempt` and `superseded_at`; `run_jobs` also gains `carried_from_job_id`. A stage is unique per `(run_id, name, attempt)`, and a partial unique index allows one current row per stage. The scheduler, the status outbox, the lock queue and every list read only current rows. Dispatches, timeline, log lines, outputs and approvals hang off the attempt's own rows, so they are per attempt without a key change.
- `POST /api/runs/{id}/stages/{name}/rerun` with `mode` `stage`, `failed` or `all`, under a new permission `runs.rerun`. It needs a completed run and a completed, rerunnable stage, and it reopens the run: status `running`, result and finish time cleared, a cancel request cleared, `runs.attempt` raised (a trigger on that column wakes the scheduler). `failed` mode inserts the jobs that succeeded as completed rows that point at the original (outputs are read through the pointer). Downstream stages that were `Skipped` get a new attempt so the run continues; a downstream stage that ran is left alone.
- The five M14b concerns: attempts exist in the rows and in `load`; the reopen is explicit and tested; the host status is recomputed on reopen and on completion, a `run_finished` trigger is queued on the first completion only, and deployment records, which come from dispatches, gain one entry per rerun; `artifacts` gain `attempt` with a unique index on `(run_id, lower(name), attempt)`, and resolve and download take the newest attempt of each name (rows stay insert-only); a new stage row is a new approval and lock queue entry, so checks run a second time by design.
- One rerun at a time per run (a request while the run is not completed answers 409). Own scope: a user at Own reruns only runs they requested. Audit row `run.rerun`.
- Not built: a rerun that cascades to stages that already ran, and a rerun of one job. Both are in TD-117.

**Retention leases make the reason a run is kept visible**

- A lease is a reason a run keeps its artifacts and logs. One kind is stored, `pin` in `run_leases`, made by `POST /api/runs/{id}/leases` ("Retain") under a new permission `runs.retain`; four kinds are derived: the newest N successful runs of the pipeline, a run that is an environment's newest deployment, a redeploy source, and a pinned pipeline resource. One SQL function computes the derived kinds, and the pruner and `GET /api/runs/{id}/leases` both use it, so the screen cannot disagree with the pruner.
- A pin joins the prune guard and exempts the run's dispatches from log purge. It has no expiry; the creator or an All holder releases it. At most 100 pins per pipeline. Audit rows `run.retain` and `run.release`.
- The keep rule stays per pipeline, not per branch, so storage stays bounded by one number; the banner says "one of N recent successful runs of <pipeline>" (TD-128).

**The job log gets standard steps, groups, inputs and a header**

- The agent writes `Initialize job` as step 0 and `Finalize job` as step n+1. The server gate widens from `1..steps` to `0..steps+1` for records and log batches; an old agent never sends them. A new agent on an old server loses those two records, and its other records lose `kind` and `inputs`: the old server decodes strictly and answers 400 to them, so the agent sends a refused post once more without the two fields and then sends none for the rest of the job (no probe, no claim flag).
- A record gains `kind` (`init`, `checkout`, `task`, `post`, `finalize`) and `inputs` (resolved, masked by the agent and again by the server, at most 50 values of 4 KiB). Both are new columns of `timeline`. The job header (pool, agent, OS, architecture, agent version, image, capability count) is a snapshot written at claim into `dispatches.header`.
- Each step logs `##[section]` lines, command lines, task statistics for what the code really knows (files, bytes, hash, duration, rate; no chunk or deduplication figures), and a standard prologue and epilogue. The added lines are bounded (about 60 per step, 12 progress lines per transfer), so the line, batch and dispatch caps are unchanged. Everything goes through the existing masked log path.
- The viewer folds `##[group]` ... `##[endgroup]` (nested to 4), searches, jumps by anchor and shows task inputs. The log route gains `step`, `q`, `format=raw` and `ts`. The wire protocol stays `v1`: every change is an added field or an added accepted value.

**New routes and permissions for the screens**

- `runs.rerun` and `runs.retain` join the catalogue and are granted by the migration to every role that holds `runs.queue`, at the same scope, with a role-matrix reload.
- Favourites: `pipeline_favourites (user_id, pipeline_id)` with `PUT` and `DELETE .../favourite`, judged by `pipelines.view`; a personal preference with no Own rule and no audit row.
- `GET /api/runs` takes `q`, `state`, `repository`, `requestedFor`, `branch` and `pinned`, and `GET /api/runs/facets` lists the options; this resolves TD-76. Tags are not built because runs have no tag model.
- `GET /api/runs/{id}/change` reads the commit and changed paths from the mirror only; it makes no host call.
- Migration `0013_attempts_leases_favourites_logs.sql` holds every M14e schema change.

**The New pipeline wizard is a page, and the user commits the YAML**

- `/p/{project}/pipelines/new` replaces the dialog: Connect, Select, Configure, Review, with the state in the query string. It needs `pipelines.create`; connection reads keep the M14b Own rule.
- The provider layer gains `ListRepositories` for the host kinds that have a list API, behind `GET /api/connections/{id}/repositories` (paged, filtered, rate limited per user). A kind with no list API, or a failed call, falls back to a typed path checked with `ls-remote` through `POST /api/projects/{p}/pipeline-checks`, which also reads and compiles a file at a branch head, or compiles posted text.
- Starters are embedded YAML written for our own tasks, served read-only by `GET /api/starters`; a test compiles each one. The kind labels come from `GET /api/connection-kinds`, so the SPA holds no host names and no logos.
- The server never writes to a repository. The Review step shows the YAML for copying and checks the real file before "Save and run" (TD-130).

**Two sidebar fixes**

- The rail hides its scrollbar and uses hairlines and icon buttons with a CSS tooltip. The Projects category leaves the sidebar; the current project becomes a switcher in a context bar above the page title, with "All projects" in its footer. Admin > Projects stays.

**Shortcuts**

- TD-117: rerun does not cascade to stages that ran, and one rerun at a time.
- TD-118: a rerun of an old run reads artifacts that may be pruned.
- TD-119: no standard post step is written for a checkout.
- TD-120: task statistics are per-task code.
- TD-121: log search is a bounded substring scan.
- TD-123: the job header is a snapshot taken at claim.
- TD-126: no run tags.
- TD-127: the runs `q` filter has no index.
- TD-128: leases are per pipeline, not per branch.
- TD-129: a rerun queues no `run_finished` trigger.
- TD-130: the wizard cannot commit a starter.
- TD-131: repository listing scans at most 500 repositories per filter.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Reset the stage and job rows in place for a rerun | Medium | Old dispatches keep a foreign key to the reset rows, so history is lost or mixed; the approval and lock rows keyed by the stage id would need special cases. |
| Create a new run for each rerun (a "rerun" reason) | Low | The reference reruns inside the run, with the same number, parameters and artifacts; a new run changes the run number and the host status, and `redeploy` already covers a new run. |
| A history table that copies old rows away | Medium | Every old foreign key (`dispatches.job_id`, `approvals`) must be re-pointed, and the move is a data copy under the run lock. |
| Allow several reruns at once | High | Two attempts of different stages interleave with locks and approvals; one at a time keeps the reasoning to one open attempt. |
| Reuse the earlier approval for a rerun | Low | Approval then means "approved once for this run", and a rerun can deploy again; the M14b plan listed a second pass as a reason to cut rerun, so it is the rule here. |
| Refuse rerun of any stage that published an artifact | Low | Excludes the Build rerun the reference shows. |
| Suffix the artifact name with the attempt | Low | Breaks `ArtifactDownload` by name and the redeploy rules. |
| Store every lease as a row, including derived ones | High | A row per kept run, rewritten whenever the keep set moves; derived reasons are already a query, and one shared function avoids a second copy of the rule. |
| Per-branch recent-run leases | Medium | Keeps N runs for every live branch, including one-off pull request branches; storage is no longer bounded by one number (TD-128). |
| A lease with an expiry date | Medium | A date to pick and a job to expire it; nobody asked, and release is one click. |
| Put `Initialize job` and `Finalize job` into the job message as steps | Medium | Shifts every step number, breaks `postCache` references, and an old agent refuses a step kind it does not know. |
| A separate `job_logs` table with its own format | High | Duplicates `log_lines`, the cap, the stream and the purge; the stored line format already carries groups. |
| Parse groups on the server and store a tree | High | The agent and every task would have to agree on a tree; groups are plain lines and the viewer can fold them. |
| Invent upload chunk and deduplication figures to match the reference | Low | The numbers would not describe what the agent does. |
| A new permission for the wizard | Low | `pipelines.create` and the connection read rule already express it. |
| Push the starter YAML to the repository from the server | High | A write scope the connections do not ask for, branch protection and review policy per host, and a new permission model (TD-130). |
| Add a repository-list library for each host | Medium | A new dependency beyond ADR 0024's list for what a short HTTP call does, as `ListPulls` already does. |
| Only a typed repository path | Low | Kept as the fallback; it loses the picker the user asked for. |
| Keep the Projects category and only fix the scrollbar | Low | The user's red arrow asks for the project at the top of the page. |
| A trigram extension for the runs `q` filter | Medium | An extension is a new database dependency; the page-bounded scan is enough now (TD-127). |

## Consequences

**Positive**

- A failed deploy is fixed and rerun in the same run, with the old attempt's logs, approvals and artifacts kept and visible.
- Anyone can see why a run is kept, pin one in a click, and trust that the pruner agrees with the screen.
- A job log reads like a build log: a header, an initialize and a finalize step, folded groups, inputs with secrets hidden, a raw download and a search.
- The pipelines screens show trigger, requester, branch, commit, retained state and stage strip, filter on what the data holds, and favourites persist per user.
- Creating a pipeline is a guided page with a repository list, a checked YAML path and starters that cannot rot.
- The sidebar is shorter, and the rail has no scrollbar.

**Negative**

- Every reader of `run_stages` and `run_jobs` must filter superseded rows. A missed site double counts a stage; the partial unique indexes and a replay test are the guard.
- A completed run is no longer final. Code that read "completed" as terminal (outbox, auto-cancel, trigger events) now reads `runs.attempt` where it matters.
- Migration 0013 is forward only; an older server refuses to start, so servers upgrade before agents.
- A new agent on an old server loses the two standard records, `kind` and `inputs` until the server upgrades; the step records themselves arrive.
- The log gets more lines per step; the caps are unchanged, so a very chatty step still loses its tail.
- Host list APIs rate limit, and listing is bounded; the typed path is the fallback.
- Two new catalogue permissions, about fourteen route rows, and docs and matrix tests that fail until `docs/rbac.md` and `docs/api/rest.md` have them.
- A rerun of a gated stage asks for approval again, which some users will read as friction.

## Revisit when

- A user needs a stage and everything after it rerun, or two reruns at once: lift TD-117 with a per-stage in-progress flag.
- Pipelines have per-branch retention needs: build branch leases with a cap per pipeline (TD-128).
- Runs per pipeline pass about 10,000 or users filter by text often: index `q` (TD-127).
- Users want the wizard to commit the starter: design write scopes and a review policy per host kind (TD-130).
- A second task family needs the same statistics block: add a shared statistics schema (TD-120).
- Log search over million-line logs becomes slow: store a text-search index (TD-121).
- Pipeline resource triggers must fire on reruns: queue `run_finished` per attempt with a de-duplicating key (TD-129).
