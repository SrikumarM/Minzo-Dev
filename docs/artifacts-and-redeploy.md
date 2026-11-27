# Artifacts and redeploy

> Status: implemented in milestone M9 ([ADR 0017](adr/0017-artifact-records-resolve-and-redeploy-runs.md)). Since M10 a redeploy passes the environment checks like any run. A person downloads an artifact from the run page, which links to `GET /api/runs/{id}/artifacts/{name}/download` ([api/rest.md](api/rest.md#get-apirunsidartifactsnamedownload)). Since M14e artifacts belong to a stage attempt, and retention names the reasons a run is kept as leases ([Attempts](#attempts), [Retention leases](#retention-leases)).

This document describes how build artifacts are stored, verified and kept immutable in S3-compatible object storage. It also covers the redeploy guard, which deploys a historic build's exact artifacts without rebuilding or checking out the app source.

Related: [deployment-strategies.md](deployment-strategies.md), [environments-and-approvals.md](environments-and-approvals.md), [api/agent-protocol.md](api/agent-protocol.md), [tasks/ArtifactPublish.md](tasks/ArtifactPublish.md), [tasks/ArtifactDownload.md](tasks/ArtifactDownload.md), [configuration.md](configuration.md), [runbooks/redeploy-previous-build.md](runbooks/redeploy-previous-build.md).

## Contents

- [Part 1: Artifacts](#part-1-artifacts)
  - [Storage layout](#storage-layout)
  - [Publish](#publish)
  - [Download](#download)
  - [Who may read an artifact](#who-may-read-an-artifact)
  - [Immutability](#immutability)
  - [Attempts](#attempts)
  - [Retention](#retention)
  - [Retention leases](#retention-leases)
  - [Storage configuration](#storage-configuration)
- [Part 2: Redeploy](#part-2-redeploy)
  - [Preconditions](#preconditions)
  - [Plan rewrite rules](#plan-rewrite-rules)
  - [What still runs](#what-still-runs)
  - [Variables](#variables)
  - [Before and after](#before-and-after)
- [Open items](#open-items)

# Part 1: Artifacts

Agents never hold object-storage credentials ([ADR 0003](adr/0003-presigned-object-storage-urls.md)). The server holds them and hands out presigned URLs for one object at a time. A URL is valid for 15 minutes, for one object and one method.

## Storage layout

One artifact is one object in the bucket `MZ_S3_BUCKET`. A folder is a gzipped tar:

```
<project>/<pipeline>/<runId>/<artifact>/<dispatchId>.tar.gz
```

A single file is stored as it is, under its own name and extension and with a `Content-Type`
from the extension, so `dev-build.zip` stays a zip ([ADR 0043](adr/0043-single-file-artifacts-stored-as-is.md)):

```
<project>/<pipeline>/<runId>/<artifact>/<dispatchId>/<file name>
```

The two shapes differ by one key segment, and the server reads the shape from the key, so the
`artifacts` table has no column for it. Every artifact published before this change is a tar.gz
and downloads as before.

Each part is path-escaped. The dispatch id is the dispatch that published the artifact. A URL handed to a dispatch can write only that dispatch's key, so a late upload from a lost dispatch never overwrites an object another dispatch committed.

Example: dispatch 90207 of run 1234 of pipeline `dotnet-iis-app` in project `platform` publishes `drop`:

```
minzo-artifacts / platform/dotnet-iis-app/1234/drop/90207.tar.gz
```

Each artifact has one row in the `artifacts` table:

| Column | Example | Notes |
|---|---|---|
| `run_id` | `1234` | The run that published it. The name is unique in the run and attempt, ignoring case |
| `attempt` | `1` | The attempt of the stage whose job published it (since M14e, [Attempts](#attempts)). 1 for a run that was never rerun |
| `dispatch_id` | `90207` | The dispatch that committed it |
| `name` | `drop` | The `artifact` name from YAML |
| `object_key` | `platform/dotnet-iis-app/1234/drop/90207.tar.gz` | Unique |
| `sha256` | `5f1c…e9` | Hash of the `.tar.gz` object, computed by the agent |
| `size` | `48213377` | Checked against the stored object at commit |
| `properties` | `{"user-commit": "9f1c2e7"}` | The `properties` input: a JSON object of `user-` keys, at most 16 KiB. Secret values in it are masked before it is stored |
| `created_at` | `2026-10-20T08:31:10Z` | The commit time |
| `pruned_at` | `null` | Set once, when retention prunes it |

`GET /api/runs/{id}` lists a run's artifacts with name, size, sha256, creation time, whether they were pruned, the publishing stage and its attempt ([api/rest.md](api/rest.md#get-apirunsid)).

## Publish

`ArtifactPublish@1` and the `publish:` shorthand use the same flow:

```yaml
- publish: $(Build.ArtifactStagingDirectory)/pkg
  artifact: drop
```

Steps:

1. The agent packs `targetPath`, when it is a folder, as tar and gzip into a temporary file under `_temp`, and computes the sha256 as it goes. A single file is not packed: it is hashed and uploaded as it is. A presigned PUT needs a `Content-Length`, so the archive is spooled first. The file is deleted afterwards, whatever the outcome.
2. It asks the server for a presigned PUT URL for the dispatch, name and size, and uploads the file to it. The URL signs the size, so the store refuses a body of another length.
3. It calls `commit` with the sha256 and size. The server runs `HeadObject` to check that the stored size matches, then inserts the row. A size mismatch fails the step and records nothing.
4. The row is insert-only. A second publish of the same name in the same run and attempt, in any letter case, fails with `409 conflict`. A rerun of the stage is a new attempt and may publish the name again ([Attempts](#attempts)).

```mermaid
sequenceDiagram
    autonumber
    participant A as Agent (ArtifactPublish@1)
    participant S as minzo-server
    participant D as PostgreSQL
    participant O as Object storage
    A->>A: tar + gzip to a temp file, sha256 while writing
    A->>S: POST /api/agent/v1/artifacts/presign {dispatchId, op:"put", artifact:"drop", size}
    S->>D: name free in the run? caps? schedule deletion of the key
    S-->>A: {url}
    A->>O: PUT <presigned url> (Content-Length, archive bytes)
    O-->>A: 200
    A->>S: POST /api/agent/v1/artifacts/commit {dispatchId, artifact:"drop", sha256, size}
    S->>O: HeadObject(object_key)
    O-->>S: Content-Length
    S->>D: INSERT INTO artifacts, remove the key's deletion mark
    S-->>A: 201 Created (200 for a repeated identical commit)
```

Presign request and response:

```json
POST /api/agent/v1/artifacts/presign
{"dispatchId": 90207, "op": "put", "artifact": "drop", "size": 48213377}
```

```json
{"url": "https://objects.example.internal/minzo-artifacts/platform/dotnet-iis-app/1234/drop/90207.tar.gz?X-Amz-Algorithm=…&X-Amz-Signature=…"}
```

Commit:

```json
POST /api/agent/v1/artifacts/commit
{"dispatchId": 90207, "artifact": "drop", "sha256": "5f1c0d…e9", "size": 48213377}
```

Rules:

- **Retries.** A repeated commit from the same dispatch with the same sha256 and size succeeds and changes nothing, so a lost answer can be retried. A step retry that finds its name already committed by its own dispatch, with the sha256 of the archive it just packed, succeeds without uploading again ("already published by this job"). A second publish of the name with other bytes fails, also in the same job. Network errors and `5xx`, `408` and `429` answers are retried, up to 5 attempts, each with a fresh URL.
- **Expired uploads.** An upload that is not committed in time is deleted (see [Retention](#retention)). A commit after that fails with "the upload expired before commit".
- **Names.** An `ArtifactPublish@1` step with an empty `artifact` gets the name `<job>_<dispatchId>_<step>`. The `publish:` shorthand needs `artifact`. Name rules are in [tasks/ArtifactPublish.md](tasks/ArtifactPublish.md).
- **Several copies of a job.** Each matrix leg, parallel slot and deployment target is a dispatch of its own. When they all publish, put a value that differs per copy in the name, such as `drop-$(System.JobPositionInPhase)` or `logs-$(Environment.ResourceName)`; otherwise the second copy fails with `409 conflict`. Copies of one stage attempt share the rule; a rerun does not conflict with them.
- **Links.** The archive keeps links that stay inside `targetPath`. A link whose target is absolute or leaves `targetPath` fails the step, naming the link.
- **Caps.** A dispatch may start at most 100 uploads, a run may hold at most 1,000 artifacts, `properties` may hold at most 16 KiB, and one archive may be at most 5 GiB ([TD-15](tech-debt.md#register)). Each refusal names the cap.

Agents reach the object-storage endpoint (`MZ_S3_PUBLIC_ENDPOINT`) directly with the presigned URL. Allow outbound HTTPS from agents to that endpoint as well as to the server.

## Download

`ArtifactDownload@1`, the `download:` shorthand and the automatic download in a deployment's `deploy` hook use the same flow:

1. The agent sends the task's inputs to `resolve`. The server picks the source run and lists its artifacts that are not pruned, with their sha256 and size.
2. For each artifact, the agent asks for a presigned GET.
3. It downloads to a temporary file under `_temp` and computes the sha256. A mismatch with the stored value fails the step, and nothing of that artifact is extracted.
4. It checks every entry of the archive before it writes any file of that artifact. An entry or a link that would land outside the target folder, through `..`, an absolute path or a link, fails the step. So does an archive that expands past 64 GiB or 1,000,000 entries.
5. With the default `targetPath`, it empties the artifact's own folder, then extracts into it. A rollback therefore never leaves files of a newer build behind. With a `targetPath` the YAML sets, files are written over what is there; without `artifactName`, each artifact goes to `<targetPath>/<artifact>`.

```mermaid
sequenceDiagram
    autonumber
    participant A as Agent (ArtifactDownload@1 / deploy hook)
    participant S as minzo-server
    participant D as PostgreSQL
    participant O as Object storage
    A->>S: POST /api/agent/v1/artifacts/resolve {dispatchId, buildType:"current", artifact:"drop"}
    S->>D: pick the run; project, fork and redeploy rules; artifacts not pruned
    S-->>A: {runId:1234, buildNumber, artifacts:[{name, sha256, size}]}
    A->>S: POST /api/agent/v1/artifacts/presign {dispatchId, op:"get", artifact:"drop", runId:1234}
    S-->>A: {url, sha256, size}
    A->>O: GET <presigned url>
    O-->>A: archive bytes
    A->>A: sha256(archive) == stored sha256? every entry stays inside?
    A->>A: empty $(Pipeline.Workspace)/drop, then extract
```

Where files land:

| Source | Folder |
|---|---|
| `current` or `specific` | `$(Pipeline.Workspace)/<artifact>` |
| A pipeline resource alias | `$(Pipeline.Workspace)/<alias>/<artifact>` |

A download refuses an artifact whose folder would be a workspace folder (`s`, `a`, `b`, `TestResults`) or a pipeline resource alias folder, compared ignoring case. A Windows agent fails a download whose archive holds a link, naming it. The task sets the outputs `BuildNumber` and `runId` to the source run's id. Inputs, run selection and `itemPattern` are in [tasks/ArtifactDownload.md](tasks/ArtifactDownload.md).

**Automatic download in deployments.** The `deploy` hook of a deployment job starts with a visible step, "Download artifacts", that downloads every artifact of the run (`current`). A run without artifacts makes that step succeed with nothing downloaded. Add `- download: none` to the hook to opt out. Artifacts of pipeline resources are not downloaded automatically.

## Who may read an artifact

The server decides which run a download reads, in `resolve` and again in `presign`:

| Rule | Result |
|---|---|
| `current` | The run itself. In a redeploy run, the source run |
| Pick by rule: `latest`, `latestFromBranch`, a pipeline resource with or without `version`, the retention keep set | Only completed runs that are neither pull request runs nor redeploy runs |
| An explicit run id (`pipelineId`) | Any run of the pipeline that `definition` names, in the run's project, under the rules below |
| A run of another project | Refused: "downloads from another project's runs are not supported" ([TD-57](tech-debt.md#register)) |
| A fork pull request run reading another run | Refused: a fork run reads only its own artifacts |
| Any run reading a fork pull request run | Refused: a fork run's artifacts are readable only by that run |
| A redeploy run picking its run by rule (`latest`, `latestFromBranch`, `specificBuildWithTriggering` without a pin) | Refused: "a redeploy deploys only pinned bytes" |
| A `tags` filter | Refused: runs carry no tags ([TD-58](tech-debt.md#register)) |
| A pruned artifact | Not listed and not downloadable |

URLs are issued only to the agent running the dispatch, under its job token. The agent masks each URL in the job's logs.

## Immutability

An artifact never changes after commit:

- **Unique per run, name and attempt.** A unique index on `(run_id, lower(name), attempt)`. A second publish of `drop` or `Drop` in run 1234 fails inside one attempt. A rerun is a new attempt, so it can publish `drop` again, and the earlier row stays.
- **Insert-only rows.** A database trigger rejects every `UPDATE`, `DELETE` and `TRUNCATE` on `artifacts`. Two paths are allowed: the `admin_prune` function may set `pruned_at` once, and change nothing else; and since 2026-10-30 the `admin_delete_artifacts` function deletes the rows of runs that a run delete or a pipeline force delete removes ([api/rest.md](api/rest.md#delete-apirunsid)).
- **One key per dispatch.** A PUT URL writes only its dispatch's own key, and signs the size.
- **Verified on every download.** The sha256 recorded at commit is checked on every download, including downloads in a redeploy months later.
- **Bucket protection (recommended).** Turn on bucket versioning and object lock so that nobody can overwrite or delete an object outside the platform either. On a versioned bucket, add a lifecycle rule that expires noncurrent versions and delete markers; otherwise pruned objects keep using space. See [security.md](security.md#hardening-checklist-for-operators).

## Attempts

A rerun ([api/rest.md](api/rest.md#post-apirunsidstagesnamererun), since M14e) gives a stage a new attempt inside the same run. Artifacts follow the attempt of the stage whose job publishes them:

- **One row per attempt.** `artifacts` has an `attempt` column, the attempt of the publishing job's stage, and the unique key is `(run_id, lower(name), attempt)`. The conflict checks at presign and commit look inside the publishing attempt only, so a rerun Build can publish `drop` again. Rows stay insert-only, and the object key still holds the dispatch id, so the two archives never share a key.
- **The newest attempt wins by name.** The run's artifact list, a download by name, `resolve` and a redeploy take, for each name, the row of the newest attempt. The older row stays in the database, with its object, until retention prunes the run. A name that only an earlier attempt published is still listed and still downloadable.
- **A carried job publishes nothing.** A `failed` rerun keeps the job instances that passed. They do not run again, so their artifacts stay those of the earlier attempt, and the newest-attempt rule finds them there.
- **Retention prunes every attempt of a run together.** A run is pruned or kept as a whole ([Retention](#retention)); there is no pruning of one attempt.
- **A rerun of an old run is refused when its inputs are gone.** When a stage the rerun reads from, one it does not re-attempt, has a dispatch whose logs and variables retention purged (purging deletes the dispatch's run variables with its logs), or an artifact retention pruned, the rerun is `409 inputs_gone` and the stage card shows its Rerun buttons disabled, with the reason as the tooltip. The check is per stage, not per artifact the rerun reads ([TD-118](tech-debt.md#register)).

## Retention

Once a day, and at the start of each leader term, the leader prunes artifacts:

- It looks at runs that finished more than `MZ_ARTIFACT_RETENTION_DAYS` days ago (default 30; `0` never prunes).
- It keeps the artifacts of every run that holds a lease ([Retention leases](#retention-leases)):
  - **redeploy sources**: runs that a redeploy run points at;
  - the newest `MZ_ARTIFACT_KEEP_RUNS` (default 10; `0` keeps none by count) `Succeeded` runs of each pipeline that are neither pull request runs nor redeploy runs;
  - runs that one of those, or a run that has not completed, pinned as a pipeline resource;
  - the newest run of each pipeline whose deployments to an environment all passed, and the run of each environment resource's newest passed lifecycle deployment;
  - the next newest such runs of an environment, up to its configured **keep releases** count (ADR 0061);
  - runs a person retained with a pin.
- It never prunes a run that has not completed. A run that a rerun reopened keeps its artifacts while it runs.
- It prunes the others. Pruning sets `pruned_at` and schedules the object for deletion. A pruned artifact cannot be downloaded, and its run cannot be redeployed.

Each run is pruned in its own transaction, under the run's row lock, which a redeploy also takes on its source. A redeploy therefore never starts from artifacts that are being pruned.

The same daily pass deletes objects from the bucket. The `object_deletions` table lists each key with the time it is due:

- A presigned PUT adds its key, due 15 minutes plus the longer of 1 hour and the time to send the archive at 1 MiB/s. The commit removes it, only while it is not due yet.
- Pruning adds the key, due at once.
- Deleting a run (`DELETE /api/runs/{id}`) or force-deleting a pipeline adds the key of each of its artifacts not pruned yet, and a pipeline delete each of its cache entries' keys, due at once, so the next pass frees the space without waiting for the retention age (since 2026-10-30).

The same pass deletes `PipelineCache@1` entries saved more than 7 days ago and schedules their objects.

The pass deletes each object more than 5 minutes past due, then its row. A key that an artifact which is not pruned, or a cache entry, holds is never deleted. A delete that fails stays for the next pass, so a missed day is caught up.

### Retention leases

A lease is a reason a run keeps its artifacts. Since M14e each reason has a name, `GET /api/runs/{id}/leases` lists them, and the run page shows the first in its retention banner ([api/rest.md](api/rest.md#get-apirunsidleases)). There are six kinds:

| Kind | Stored | The run is kept because | Shown as |
|---|---|---|---|
| `pin` | yes, one row per user and run | a person retained it with Retain | `Retained by <user>` |
| `environment` | no | it is the newest run of its pipeline whose started deployment jobs to an environment all passed, or the run of an environment resource's newest passed lifecycle deployment | `Deployed to <environment>` |
| `environment_keep` | no | it is one of the next newest such runs, within the environment's **keep releases** count (ADR 0061) | `One of the N newest releases to <environment>` |
| `redeploy_source` | no | another run is a redeploy of it | `Source of redeploy #N` |
| `pinned_resource` | no | a run that is kept, a redeploy source, or has not completed pins it as a pipeline resource | `Pinned as a resource by run #N` |
| `recent` | no | it is one of the newest `MZ_ARTIFACT_KEEP_RUNS` successful runs of its pipeline | `One of the N newest successful runs of <pipeline>` |

The list is in that priority order, with `pin` first, then `environment`, `environment_keep`, `redeploy_source`, `pinned_resource` and `recent`. A run can hold several. The effective keep-releases count is the environment's own `keep_releases`, else the project or global `keep_prod_releases` default when the environment is production, else 1 (the current deployment); so N = 1 keeps exactly today's current deployment and adds no `environment_keep` rows.

**The screen and the pruner share one rule.** The derived kinds are computed by one query that both the daily prune pass and the leases route run, so the lease list cannot say a run is kept while the pruner would prune it, or the other way round. A test runs both over the same data.

**Pins.**

- `POST /api/runs/{id}/leases` retains a finished run with an optional note of up to 200 characters. Each user has one pin per run, a repeat changes nothing, and a pipeline holds at most 100 pins at once (`409 too_many_pins`; the count and the insert run under a lock of the pipeline).
- A pin never expires. `DELETE /api/runs/{id}/leases/{leaseId}` releases it. Its creator and a holder of `runs.retain` at All may release it ([rbac.md](rbac.md#retention-pins)). Releasing a pin prunes nothing at once: the run is then kept or pruned by its other leases and its age.
- A pin keeps the run's artifacts and its logs. The prune pass leaves a pinned run alone, and the log purge by dispatch age skips the dispatches of a pinned run. The derived kinds keep artifacts only: the logs of a run that is kept by a derived lease still go `MZ_LOG_RETENTION_DAYS` after its dispatches finished.
- The prune pass checks for a pin again under the run's row lock, as it does for a redeploy, so a pin made while the pass runs keeps the run.

**The keep rule is per pipeline, not per branch.** The reference keeps recent runs for each branch. Here one number bounds storage for a pipeline, so one-off pull request branches cannot multiply it ([TD-128](tech-debt.md#register)).

Rollback reach is `MZ_ARTIFACT_RETENTION_DAYS` on a busy pipeline. `MZ_ARTIFACT_KEEP_RUNS` extends it for pipelines that build rarely. Set both long enough for every build you may need to roll back to.

Log retention is a separate setting (`MZ_LOG_RETENTION_DAYS`, see [configuration.md](configuration.md)).

### Retention policy

Since 2026-11-01 ([ADR 0037](adr/0037-retention-policy-and-pruner.md)) the leader also deletes whole runs, as a policy says; the pass above only prunes the artifacts of runs it leaves in place. The policy has a global default, a project override and a pipeline override ([api/rest.md](api/rest.md#retention)).

- **What a limit means.** `keepRuns` N keeps the newest N finished runs of each pipeline; `keepDays` D keeps a run for D days after it finished; `0` or unset at every level means no limit. A run is deleted only when it is outside every limit that is set: beyond the newest N **and** older than D days. With only one limit set, that one decides; with neither, no run is deleted. Counting is per pipeline, over finished runs of any result.
- **Never deleted.** The run delete route's guard and the retention leases above decide it, in one query shared by the pruner and the dry run: a run with a pin (a lease with no expiry; there is no other pin concept), a run that is an environment's current deployment, a redeploy source, a run an unfinished or redeploy-source run reads as a resource, the newest successful run of each pipeline (the rollback base), and every run that has not finished. The pruner checks the same guard again under each run's row lock, so a pin made after the query still wins. A redeploy run is deleted before its source; the source follows on a later pass.
- **How a run goes.** Through `store.DeleteRuns`, the code behind `DELETE /api/runs/{id}`: stages, jobs, dispatches with logs and timelines, variables, test results, approvals, counters and trigger events. The objects of its artifacts are queued in the deletion schedule and swept like any other. The pipeline's run counter stays, so a number is never reused.
- **Cache.** `cacheDays` expires an entry that many days after its save; `cacheMaxMb` evicts, per pipeline, the least recently used entries beyond that size. An entry is used when saved and, at most once an hour, when restored.
- **Dry run.** The Retention screens and `POST …/retention/preview` run the pruner's query over the policy being edited, in a transaction that is rolled back, and list the runs it would delete now.
- **Storage usage.** `GET /api/projects/{p}/retention` sums artifact and cache bytes per pipeline. Logs are counted in lines (`dispatches.log_line_count`) and sized at 100 bytes a line, so the log figure is an estimate.

## Storage configuration

| Variable | Purpose |
|---|---|
| `MZ_S3_ENDPOINT` | S3-compatible endpoint URL the server calls. Empty means the default service endpoint |
| `MZ_S3_PUBLIC_ENDPOINT` | Endpoint the agents dial; presigned URLs sign this host. Defaults to `MZ_S3_ENDPOINT` |
| `MZ_S3_BUCKET` | Bucket for artifacts. Required by `serve`. The server does not create it |
| `MZ_S3_REGION` | Region. Default `us-east-1` |
| `MZ_ARTIFACT_RETENTION_DAYS`, `MZ_ARTIFACT_KEEP_RUNS` | [Retention](#retention) |
| Credentials | From the standard S3 SDK chain: environment variables, shared files or an instance role. They are never sent to agents |

Self-hosted SeaweedFS, as in the compose file ([deploy/server/docker-compose.yml](../deploy/server/docker-compose.yml)), where an `objects-init` service creates the bucket:

```bash
MZ_S3_ENDPOINT=http://objects:8333
MZ_S3_PUBLIC_ENDPOINT=http://localhost:8333   # what agents outside the compose network dial
MZ_S3_BUCKET=minzo-artifacts
MZ_S3_REGION=us-east-1
AWS_ACCESS_KEY_ID=ci
AWS_SECRET_ACCESS_KEY=…            # server only; MZ_S3_SECRET in the compose file
```

On a cloud VM with an instance role, leave the key variables unset. See [configuration.md](configuration.md).

# Part 2: Redeploy

A redeploy takes a historic successful run and deploys **its** artifacts again. It never builds and never checks out the app source. The server does this by rewriting the stored Plan ([ADR 0005](adr/0005-redeploy-guard-plan-rewrite.md)), so a template cannot bypass it.

```http
POST /api/runs/1180/redeploy
Authorization: Bearer <api token>
X-Requested-With: minzo
```

Required permission: `runs.redeploy` in the run's project (Admin, Release Manager). The request has no body. It answers `201 Created` with the new run, queued:

```json
{
  "id": 1240,
  "pipelineId": 12,
  "buildNumber": "20261022.4",
  "status": "queued",
  "reason": "Redeploy",
  "isRedeploy": true,
  "redeployOfRunId": 1180,
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "requestedBy": "Lee Release"
}
```

Each request makes a new run: there is no idempotency key, and two redeploys of one environment are serialised only by an `exclusive_lock` check on it. Each redeploy is audited as `run.redeploy`, with the new run as target and `redeployOfRunId` naming the source.

## Preconditions

| Rule | Failure |
|---|---|
| Caller can read the run's project | `404 not_found` |
| Caller has `runs.redeploy` there | `403 forbidden` |
| Source run exists | `404 not_found` |
| The source run has finished with result `Succeeded`. `SucceededWithIssues` is refused | `409 conflict` |
| It is not a pull request run. Its deployment hooks hold YAML from the pull request's branch, possibly a fork | `409 conflict` |
| It is not itself a redeploy. The message names the original run to redeploy instead | `409 conflict` |
| It has at least one artifact, or the runs its pipeline resources pinned do | `409 conflict` |
| None of those artifacts was pruned | `409 conflict` |
| Its Plan has a version this server can rewrite | `409 conflict` |
| Its Plan has a deployment job | `409 conflict` |
| Each repository its deployment hooks check out was pinned, and the pinned commit is on the mirror or can still be fetched from the git host | `409 conflict` |

The exact messages are in [api/rest.md](api/rest.md#post-apirunsidredeploy). A redeploy run normally publishes no artifacts of its own, and it can never be a redeploy source. To roll back again, redeploy the original build.

## Plan rewrite rules

The server builds the new run from the source run:

```
src := run(id); require src is a Succeeded build run with artifacts, none pruned
new := copy(src.plan, src.resources, src.parameters, src.queueVariables, src.branch, src.commit)
new.redeploy_of_run_id = src.id; new.reason = Redeploy
for stage in new.plan.stages:
    stage.jobs := [j for j in stage.jobs if j.kind == deployment]
    for j in stage.jobs: for hook in j.hooks:
        hook.steps := [s for s in hook.steps if !(s.kind == checkout && s.repository == "self")]
    for j in stage.jobs: j.dependsOn := remaining jobs that j.dependsOn reaches, through removed ones
new.plan.stages := [s for s in stages if s.jobs ≠ ∅]
for s in stages: s.dependsOn := remaining stages that s.dependsOn reaches, through removed ones
every checkout in the hooks  ->  src.resources[alias].sha, fetched onto the mirror first
resolve(current) in new      ->  src.id
```

The rules as a list:

1. **Copy, do not recompile.** The new run copies the source run's stored Plan, pinned resources, parameters, queue-time variables, source branch and commit. `pipeline.yml` is not fetched or compiled again, so later YAML changes have no effect. Variable groups load at run time, so a redeploy uses their current values.
2. **Flag the run.** `redeploy_of_run_id = src.id`, `reason = Redeploy`. The API shows `isRedeploy: true` and `redeployOfRunId`.
3. **Keep only deployment jobs.** Every `job` and `server` job is removed from every stage.
4. **Drop `checkout: self`.** Every `checkout: self` step is removed from every hook. App source is never checked out.
5. **Drop empty stages.** A stage with no deployment job left is removed. The build stage disappears.
6. **Prune `dependsOn`.** Each stage's and each job's `dependsOn` keeps only stages and jobs that still exist. A dependency on a removed one is replaced by what that one depended on, so the order stays: a deploy stage that depended on `Build` now has no dependency, and `Prod` that depended on a removed `Smoke` stage after `Staging` now depends on `Staging`. This stops `succeeded()` from skipping a stage because `Build` never ran, without letting `Prod` start beside `Staging`.
7. **Send `current` downloads to the source run.** The server resolves `current` to the source run for every download of the redeploy, the deploy-hook auto-download and `ArtifactDownload@1` alike. No download step is rewritten; neither YAML nor the agent can change this. Artifacts the redeploy run publishes are recorded under its own id.
8. **Keep pipeline resource pins.** A download from a pipeline resource takes the run the source run pinned.
9. **Refuse rule-based downloads.** A download that picks its run by rule (`latest`, `latestFromBranch`, or `specificBuildWithTriggering` without a pin) fails with "a redeploy deploys only pinned bytes". `current`, a pipeline resource or an explicit `pipelineId` work.
10. **Pin template checkouts.** `checkout: <alias>` of a template repository uses the source run's pinned commit. Before the run is created, the server makes sure each of these commits is on its mirror, and fetches it from the host when needed. When the host no longer has it, the request fails with `409 conflict`. The deploy and rollback scripts are the exact versions that deployed the original build.
11. **Name and count like a new run.** The build number comes from the stored `name` format, evaluated again, so `$(Rev:r)` counts on. `counter()` is evaluated again too.
12. **Leave git alone.** A redeploy reports no status to the git host, does not take over the status of its commit, and starts no pipeline-resource triggers. A failed rollback does not turn a released commit red.
13. **Fail an empty redeploy.** When every deployment job of the redeploy was skipped, the run ends `Failed` with the issue "nothing was deployed: every deployment job was skipped".

The rewrite is a pure function on a copy of the stored Plan. Unit tests (`TestRewriteForRedeploy` in `internal/server/runs`) check that a redeploy Plan has no non-deployment job, no `checkout: self`, no empty stage, and no `dependsOn` on a removed stage or job.

The YAML belt in the example build stage is optional:

```yaml
condition: and(succeeded(), ne(variables['Build.IsRedeploy'], 'True'))
```

The server removes the build stage anyway. The condition only documents intent.

## What still runs

| Item | On redeploy |
|---|---|
| Build stages and jobs | Removed |
| `checkout: self` | Removed |
| Deployment jobs and their hooks | Run, with the same strategy and `maxParallel` |
| Template repo checkout (`checkout: templates`) | Runs at the source run's pinned commit (open item O3, settled in M9) |
| Artifact download | Source run's artifacts, sha256 verified |
| Outputs and results of removed stages and jobs | Read as `''`. A status function that names one, such as `succeeded('Build')`, is `false`, not an error |
| `branch_control` | Runs, against the **source run's branch** |
| `required_template` | Runs against the copied `templatesUsed` |
| `approval` | Runs again. A new approval is needed, and the user who asked for the redeploy is its requester |
| `exclusive_lock` | Runs |
| Target selection, offline rule, halt rule, `on.failure` | Unchanged. See [deployment-strategies.md](deployment-strategies.md) |
| Git status and pipeline triggers | None |

Deploy stages should take their inputs from the artifact or from parameters, never from build-stage outputs. A condition such as `eq(dependencies.Build.result, 'Succeeded')` on a deploy stage is false in a redeploy, so the stage is skipped and the redeploy fails.

## Variables

| Variable | Fresh run | Redeploy |
|---|---|---|
| `Build.IsRedeploy` | `False` | `True` |
| `Build.Reason` | `IndividualCI`, `Manual`, … | `Redeploy` |
| `Build.RedeployOfBuildId` | empty | Source run id, for example `1180` |
| `Build.BuildId`, `Build.BuildNumber` | This run's | The new run's own id and build number |
| `Build.RequestedFor` | The queuing user or the commit author | The user who redeployed |
| `Build.SourceBranch`, `Build.SourceVersion` | This run's | Copied from the source run |

A step that names the deployed build must use `Build.RedeployOfBuildId` in a redeploy, or read the identity from the artifact. `Build.BuildId` and `Build.BuildNumber` name the redeploy run.

`Build.IsRedeploy` is in the compile-time ("template-safe") set, but at compile time it is always `False`: a redeploy reuses the stored Plan and does not compile again. Branch on it in a runtime condition, as in the example above. See [variables.md](variables.md) and [expressions.md](expressions.md).

## Before and after

Stored Plan of source run 1180 (abridged; the real Plan has more fields):

```json
{
  "planVersion": 1,
  "stages": [
    {"name": "Build", "dependsOn": [], "jobs": [
      {"name": "Compile", "kind": "job", "steps": [
        {"kind": "checkout", "repository": "self"},
        {"kind": "task", "task": "CommandLine", "displayName": "Restore"},
        {"kind": "task", "task": "FileArchive", "displayName": "Zip site"},
        {"kind": "task", "task": "ArtifactPublish", "inputs": {"artifact": "drop"}}
      ]}
    ]},
    {"name": "Deploy_staging", "dependsOn": ["Build"], "jobs": [
      {"name": "DeployIIS", "kind": "deployment", "dependsOn": [],
       "environment": {"name": "staging", "resourceType": "virtualMachine", "tags": "iis"},
       "deployment": {"strategy": "rolling", "hooks": {
         "deploy":    {"autoDownload": true, "steps": [
                        {"kind": "checkout", "repository": "templates"},
                        {"kind": "task", "task": "PowerShellScript", "displayName": "Deploy via repo script"}]},
         "onFailure": {"steps": [{"kind": "checkout", "repository": "templates"}, {"kind": "task", "task": "PowerShellScript"}]}
       }}}
    ]},
    {"name": "Deploy_production", "dependsOn": ["Build"], "jobs": [ "…same shape, environment production…" ]}
  ]
}
```

Pinned resources of run 1180: `self` at `9f1c2e7…`, `templates` at `a41d03b…` (`refs/tags/v3.2.0`).

Stored Plan of redeploy run 1240 of run 1180:

```json
{
  "planVersion": 1,
  "stages": [
    {"name": "Deploy_staging", "dependsOn": [], "jobs": [
      {"name": "DeployIIS", "kind": "deployment", "dependsOn": [],
       "environment": {"name": "staging", "resourceType": "virtualMachine", "tags": "iis"},
       "deployment": {"strategy": "rolling", "hooks": {
         "deploy":    {"autoDownload": true, "steps": [
                        {"kind": "checkout", "repository": "templates"},
                        {"kind": "task", "task": "PowerShellScript", "displayName": "Deploy via repo script"}]},
         "onFailure": {"steps": [{"kind": "checkout", "repository": "templates"}, {"kind": "task", "task": "PowerShellScript"}]}
       }}}
    ]},
    {"name": "Deploy_production", "dependsOn": [], "jobs": [ "…same shape, environment production…" ]}
  ]
}
```

Run 1240 has `redeployOfRunId` 1180, a copy of run 1180's pinned resources, and `Build.IsRedeploy` `True`.

What changed:

- `Build` is gone: it held only a `job`.
- `Deploy_staging.dependsOn` and `Deploy_production.dependsOn` went from `["Build"]` to `[]`.
- The auto-download in each `deploy` hook resolves `current` to run 1180 and fetches `drop` from it.
- Template checkouts use `a41d03b…`, the commit pinned by run 1180, even if `v3.2.0` moved since.
- `Deploy_production` still stops at its approval check.

## Open items

- **O3 (settled in M9):** template-repo checkout at the pinned commit on redeploy. "Zero git on redeploy" is not built.
- **Settled in M9:** URL lifetime (15 minutes); spooling to a temporary file; the auto-name format; `properties` stored with the artifact; a pipeline resource's `version` is the build number; cross-project downloads are refused; a redeploy gets its own build number and counters; `SucceededWithIssues` is not eligible; the request has no body; outputs of removed stages read as `''`; `Build.RedeployOfBuildId` is empty in a normal run; retention through `MZ_ARTIFACT_RETENTION_DAYS` (30) and `MZ_ARTIFACT_KEEP_RUNS` (10).
- **Settled in M14e:** artifacts per stage attempt with the newest attempt winning by name; retention leases, the pin, and one rule for the pruner and the leases screen; an environment's newest successful deployment is kept ([Attempts](#attempts), [Retention leases](#retention-leases)).
- **TD-118:** the check that refuses a rerun whose inputs are gone is per stage, not per artifact. See [tech-debt.md](tech-debt.md#register).
- **TD-128:** leases are per pipeline, not per branch. See [tech-debt.md](tech-debt.md#register).
- **TD-15:** no multipart upload, so one artifact is limited to 5 GiB. See [tech-debt.md](tech-debt.md#register).
- **TD-41:** git mirrors are never garbage collected; redeploy checkouts rely on that. See [tech-debt.md](tech-debt.md#register).
- **TD-57:** no grant lets one project read another project's artifacts.
- **TD-58:** runs carry no tags, so `tags` filters match no run.
- Not built: object-store keys for task bundles (post-v1). `PipelineCache@1` archives share the bucket under `cache/` ([tasks/PipelineCache.md](tasks/PipelineCache.md)).
