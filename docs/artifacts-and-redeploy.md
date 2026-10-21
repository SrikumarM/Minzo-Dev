# Artifacts and redeploy

> Status: design specification (Phase A). Not implemented yet.

This document describes how build artifacts are stored, verified and kept immutable in S3-compatible object storage. It also covers the redeploy guard, which deploys a historic build's exact artifacts without rebuilding or checking out the app source.

Related: [deployment-strategies.md](deployment-strategies.md), [environments-and-approvals.md](environments-and-approvals.md), [api/agent-protocol.md](api/agent-protocol.md), [tasks/ArtifactPublish.md](tasks/ArtifactPublish.md), [tasks/ArtifactDownload.md](tasks/ArtifactDownload.md), [configuration.md](configuration.md), [runbooks/redeploy-previous-build.md](runbooks/redeploy-previous-build.md).

## Contents

- [Part 1: Artifacts](#part-1-artifacts)
  - [Storage layout](#storage-layout)
  - [Publish](#publish)
  - [Download](#download)
  - [Immutability](#immutability)
  - [Retention](#retention)
  - [Storage configuration](#storage-configuration)
- [Part 2: Redeploy](#part-2-redeploy)
  - [Preconditions](#preconditions)
  - [Plan rewrite rules](#plan-rewrite-rules)
  - [What still runs](#what-still-runs)
  - [Variables](#variables)
  - [Before and after](#before-and-after)
- [Open items](#open-items)

# Part 1: Artifacts

Agents never hold object-storage credentials (ADR 0003, see [adr/](adr/)). The server holds them and hands out short-lived presigned URLs for one object at a time.

## Storage layout

One artifact is one gzipped tar object:

```
<bucket>/<project>/<pipeline>/<runId>/<artifact>.tar.gz
```

Example: run 1234 of pipeline `dotnet-iis-app` in project `platform` publishes `drop`:

```
ci-artifacts/platform/dotnet-iis-app/1234/drop.tar.gz
```

Each artifact has one row in the `artifacts` table:

| Column | Example | Notes |
|---|---|---|
| `run_id` | `1234` | Unique together with `name` |
| `name` | `drop` | The `artifact:` name from YAML |
| `bucket` | `ci-artifacts` | |
| `object_key` | `platform/dotnet-iis-app/1234/drop.tar.gz` | |
| `sha256` | `5f1c…e9` | Hash of the `.tar.gz` object, computed by the agent |
| `size` | `48213377` | Checked against the stored object |
| `created_at` | `2026-10-20T08:31:10Z` | |

## Publish

`ArtifactPublish@1` and the `publish:` shorthand use the same flow:

```yaml
- publish: $(Build.ArtifactStagingDirectory)/pkg
  artifact: drop
```

Steps:

1. The agent tars and gzips the folder as a stream and computes the sha256 as it goes.
2. It asks the server for a presigned PUT URL and uploads the archive to it.
3. It calls `commit` with the sha256 and size. The server runs `HeadObject` to check that the size matches, then stores the row.
4. The row is insert-only. A second publish of the same name in the same run fails with `409 conflict`.

```mermaid
sequenceDiagram
    autonumber
    participant A as Agent (ArtifactPublish@1)
    participant S as ci-server
    participant D as PostgreSQL
    participant O as Object storage
    A->>A: tar + gzip folder, sha256 while streaming
    A->>S: POST /api/agent/v1/artifacts/presign {dispatchId, op:"put", artifact:"drop"}
    S->>D: (run, "drop") not in artifacts?
    S-->>A: {url, headers}
    A->>O: PUT <presigned url> + headers (archive bytes)
    O-->>A: 200
    A->>S: POST /api/agent/v1/artifacts/commit {dispatchId, artifact:"drop", sha256, size}
    S->>O: HeadObject(object_key)
    O-->>S: Content-Length
    S->>S: size matches?
    S->>D: INSERT INTO artifacts (run_id, name, bucket, object_key, sha256, size)
    S-->>A: 201 Created
```

Presign request and response:

```json
POST /api/agent/v1/artifacts/presign
{"dispatchId": 90207, "op": "put", "artifact": "drop"}
```

```json
{
  "url": "https://s3.internal.example/ci-artifacts/platform/dotnet-iis-app/1234/drop.tar.gz?X-Amz-Algorithm=…&X-Amz-Signature=…",
  "headers": {"Content-Type": "application/gzip"}
}
```

Commit:

```json
POST /api/agent/v1/artifacts/commit
{"dispatchId": 90207, "artifact": "drop", "sha256": "5f1c0d…e9", "size": 48213377}
```

Agents reach the object-storage endpoint directly with the presigned URL. Allow outbound HTTPS from agents to that endpoint as well as to the server.

## Download

`ArtifactDownload@1`, the `download:` shorthand and the automatic download in a deployment's `deploy` hook use the same flow:

1. The agent asks for a presigned GET for (run, artifact).
2. The server returns the URL and the stored sha256.
3. The agent downloads, computes the sha256 and compares it with the stored value. A mismatch fails the step and nothing is extracted.
4. The agent extracts into `$(Pipeline.Workspace)/<artifact>`.

```mermaid
sequenceDiagram
    autonumber
    participant A as Agent (ArtifactDownload@1 / deploy hook)
    participant S as ci-server
    participant D as PostgreSQL
    participant O as Object storage
    A->>S: POST /api/agent/v1/artifacts/presign {dispatchId, op:"get", artifact:"drop", runId:1234}
    S->>D: SELECT object_key, sha256 FROM artifacts WHERE run_id=1234 AND name='drop'
    S-->>A: {url, headers, sha256}
    A->>O: GET <presigned url>
    O-->>A: archive bytes
    A->>A: sha256(archive) == stored sha256 ?
    A->>A: extract to $(Pipeline.Workspace)/drop
```

```json
{"url": "https://s3.internal.example/ci-artifacts/…/1234/drop.tar.gz?X-Amz-…", "headers": {},
 "sha256": "5f1c0d…e9"}
```

The JobMessage lists the artifacts a dispatch may read (`"artifacts": [{"name": "drop", "runId": 1234}]`). On a redeploy, `runId` is the source run. See [api/agent-protocol.md](api/agent-protocol.md).

## Immutability

An artifact never changes after commit:

- **Unique per run and name.** `unique (run_id, name)`. A second publish of `drop` in run 1234 fails.
- **Insert-only rows.** A database trigger rejects every `UPDATE` and `DELETE` on `artifacts`:

  ```sql
  create function deny_mutation() returns trigger language plpgsql as
    $$ begin raise exception 'artifacts are immutable'; end $$;
  create trigger artifacts_immutable before update or delete on artifacts
    for each row execute function deny_mutation();
  ```

- **Verified on every download.** The sha256 recorded at publish time is checked on every download, including downloads in a redeploy months later.
- **Bucket protection (recommended).** Turn on bucket versioning and object lock so that nobody can overwrite or delete an object outside the platform either. See [security.md](security.md#hardening-checklist-for-operators).

## Retention

- Artifacts of runs that are **redeploy sources** are never pruned.
- Artifacts of the **last N successful runs** of a pipeline are never pruned.
- Other artifacts are pruned after **X days**.
- Pruning is a soft delete. The immutability trigger allows one path only: the `admin_prune` function.

Keep N large enough to cover every build you may need to roll back to. A run whose artifacts were pruned cannot be redeployed.

Log retention is a separate setting (`CI_LOG_RETENTION_DAYS`, see [configuration.md](configuration.md)).

## Storage configuration

| Variable | Purpose |
|---|---|
| `CI_S3_ENDPOINT` | S3-compatible endpoint URL. Empty means the default service endpoint |
| `CI_S3_BUCKET` | Bucket for artifacts. Task bundles and `PipelineCache@1` entries also live in object storage; their key layout is TBD |
| `CI_S3_REGION` | Region |
| Credentials | From the standard S3 SDK environment variables or an instance role. They are never sent to agents |

Self-hosted MinIO, as in the compose file:

```bash
CI_S3_ENDPOINT=http://minio:9000
CI_S3_BUCKET=ci-artifacts
CI_S3_REGION=us-east-1
AWS_ACCESS_KEY_ID=ci-server
AWS_SECRET_ACCESS_KEY=…            # server only
```

On a cloud VM with an instance role, leave the key variables unset. See [configuration.md](configuration.md).

# Part 2: Redeploy

A redeploy takes a historic successful run and deploys **its** artifacts again. It never builds and never checks out the app source. The server does this by rewriting the plan (ADR 0005, see [adr/](adr/)), so a template cannot bypass it.

```http
POST /api/runs/1180/redeploy
Authorization: Bearer <api token>
X-Requested-With: ci
```

Required permission: `runs.redeploy` (Admin, Release Manager). The UI shows a **Redeploy** button on eligible runs.

```json
{
  "id": 1240,
  "pipelineId": 12,
  "status": "queued",
  "reason": "Redeploy",
  "isRedeploy": true,
  "redeployOfRunId": 1180,
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "requestedBy": "rm.lee"
}
```

## Preconditions

| Rule | Failure |
|---|---|
| Caller has `runs.redeploy` | `403 forbidden` |
| Source run exists | `404 not_found` |
| `src.result == Succeeded` | `409 conflict` |
| The source run has at least one artifact | `409 conflict` |
| The source artifacts were not pruned | `409 conflict` |

A redeploy run normally publishes no artifacts of its own, because its build stage is removed. It therefore fails the artifact precondition. To roll back again, redeploy the original build.

## Plan rewrite rules

The server builds the new run from the source run:

```
src := run(id); require src.result == Succeeded && artifacts(src) ≠ ∅
new := copy(src.plan, src.resources, src.parameters); new.is_redeploy = true
new.variables += {Build.IsRedeploy: True, Build.Reason: Redeploy, Build.RedeployOfBuildId: src.id}
for stage in new.plan.stages:
    stage.jobs := [j for j in stage.jobs if j.kind == deployment]
    for j in stage.jobs: for hook in j.hooks:
        hook.steps := [s for s in hook.steps if !(s.kind == checkout && s.alias == "self")]
new.plan.stages := [s for s in stages if s.jobs ≠ ∅]
for s in stages: s.dependsOn := s.dependsOn ∩ remaining stage names
DownloadArtifact source=current  ->  runId = src.id
auto-download in deploy hook     ->  src.id artifacts
template-repo checkouts          ->  src.resources[alias].sha
checks still apply (approval, branch control against src branch, lock)
```

The rules as a list:

1. **Copy, do not recompile.** The new run copies the source run's compiled plan, pinned resources and parameters. `pipeline.yml` is not fetched or compiled again, so later YAML changes have no effect.
2. **Flag the run.** `is_redeploy = true` and `redeploy_of_run_id = src.id`.
3. **Keep only deployment jobs.** Every `job` and `server` job is removed from every stage.
4. **Drop `checkout: self`.** Every `checkout: self` step is removed from every hook. App source is never checked out.
5. **Drop empty stages.** A stage with no deployment job left is removed. The build stage disappears.
6. **Prune `dependsOn`.** Each stage's `dependsOn` keeps only stages that still exist. A deploy stage that depended on `Build` now has no dependency. This stops `succeeded()` from skipping it because `Build` never ran.
7. **Point downloads at the source run.** `ArtifactDownload@1` with `source: current`, and `BuildArtifactDownload@1` with `buildType: current`, are rewritten to `runId = src.id`.
8. **Point auto-download at the source run.** The `deploy` hook auto-download fetches the source run's artifacts.
9. **Pin template checkouts.** `checkout: <alias>` of a template repository uses the source run's pinned SHA, `src.resources[alias].sha`. The deploy and rollback scripts are the exact versions that deployed the original build.

Unit tests assert that a redeploy plan has no non-deployment job, no `checkout: self`, and that every download points at `src.id`.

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
| Template repo checkout (`checkout: templates`) | Runs at the source run's pinned SHA (open item O3) |
| Artifact download | Source run's artifacts, sha256 verified |
| `branch_control` | Runs, against the **source run's branch** |
| `required_template` | Runs against the copied `templates_used` |
| `approval` | Runs again. A new approval is needed |
| `exclusive_lock` | Runs |
| Target selection, offline rule, halt rule, `on.failure` | Unchanged. See [deployment-strategies.md](deployment-strategies.md) |

**Open item O3.** By default the template-repo checkout stays allowed, at the pinned SHA. The alternative is "zero git on redeploy". It would need templates to `publish` their scripts as an artifact, so that a redeploy never touches git.

## Variables

| Variable | Fresh run | Redeploy |
|---|---|---|
| `Build.IsRedeploy` | `False` | `True` |
| `Build.Reason` | `IndividualCI`, `Manual`, … | `Redeploy` |
| `Build.RedeployOfBuildId` | empty | Source run id, for example `1180` |
| `Build.SourceBranch`, `Build.SourceVersion` | This run's | Copied from the source run |

`Build.IsRedeploy` is in the compile-time ("template-safe") set, but at compile time it is always `False`: a redeploy reuses the stored Plan and does not compile again. Branch on it in a runtime condition, as in the example above. See [variables.md](variables.md) and [expressions.md](expressions.md).

## Before and after

Source run 1180 (abridged plan, field names illustrative):

```json
{
  "stages": [
    {"name": "Build", "dependsOn": [], "jobs": [
      {"name": "Compile", "kind": "job", "steps": [
        {"kind": "checkout", "alias": "self"},
        {"kind": "task", "task": "CommandLine@1", "displayName": "Restore"},
        {"kind": "task", "task": "FileArchive@1", "displayName": "Zip site"},
        {"kind": "task", "task": "ArtifactPublish@1", "inputs": {"artifact": "drop"}}
      ]}
    ]},
    {"name": "Deploy_staging", "dependsOn": ["Build"], "jobs": [
      {"name": "DeployIIS", "kind": "deployment", "environment": "staging",
       "strategy": {"rolling": {"maxParallel": "1"}},
       "hooks": {
         "deploy":    [{"kind": "checkout", "alias": "templates", "path": "templates"},
                       {"kind": "task", "task": "PowerShellScript@1", "displayName": "Deploy via repo script"}],
         "on.failure":[{"kind": "checkout", "alias": "templates"}, {"kind": "task", "task": "PowerShellScript@1"}]
       }}
    ]},
    {"name": "Deploy_production", "dependsOn": ["Build"], "jobs": [ "…same shape, environment production…" ]}
  ],
  "resources": {"self": {"sha": "9f1c2e7…"}, "templates": {"sha": "a41d03b…", "ref": "refs/tags/v3.2.0"}}
}
```

Redeploy run 1240 of run 1180:

```json
{
  "isRedeploy": true,
  "redeployOfRunId": 1180,
  "variables": {"Build.IsRedeploy": "True", "Build.Reason": "Redeploy", "Build.RedeployOfBuildId": "1180"},
  "stages": [
    {"name": "Deploy_staging", "dependsOn": [], "jobs": [
      {"name": "DeployIIS", "kind": "deployment", "environment": "staging",
       "strategy": {"rolling": {"maxParallel": "1"}},
       "artifacts": [{"name": "drop", "runId": 1180}],
       "hooks": {
         "deploy":    [{"kind": "checkout", "alias": "templates", "path": "templates", "sha": "a41d03b…"},
                       {"kind": "task", "task": "PowerShellScript@1", "displayName": "Deploy via repo script"}],
         "on.failure":[{"kind": "checkout", "alias": "templates", "sha": "a41d03b…"}, {"kind": "task", "task": "PowerShellScript@1"}]
       }}
    ]},
    {"name": "Deploy_production", "dependsOn": [], "jobs": [ "…same shape, artifacts from run 1180…" ]}
  ],
  "resources": {"self": {"sha": "9f1c2e7…"}, "templates": {"sha": "a41d03b…", "ref": "refs/tags/v3.2.0"}}
}
```

What changed:

- `Build` is gone: it held only a `job`.
- `Deploy_staging.dependsOn` and `Deploy_production.dependsOn` went from `["Build"]` to `[]`.
- Artifact downloads point at run 1180.
- Template checkouts are pinned to `a41d03b…`, the SHA used by run 1180.
- `Deploy_production` still stops at its approval check.

## Open items

- **O3 (open):** template-repo checkout at the pinned SHA on redeploy (default), or "zero git on redeploy".
- **TBD:** output variables of removed stages. A deploy stage that reads `stageDependencies.Build.<job>.outputs[...]` gets `''` on a redeploy, because the `Build` stage is removed, unless the redeploy copies the source run's recorded outputs. The decision is open. The examples avoid the problem: deploy stages never read build-stage outputs and take their inputs from the artifact or from parameters (see [examples/README.md](../examples/README.md)).
- **TD-04:** a redeploy needs the pinned template SHA to still exist on the git mirror. See [tech-debt.md](tech-debt.md).
- **TD-15, TD-20:** no multipart upload (5 GB limit per artifact); uploaded but uncommitted objects are left behind. See [tech-debt.md](tech-debt.md).
- **TBD:** whether a `SucceededWithIssues` run is eligible for redeploy (the rule says `Succeeded`).
- **TBD:** build number of a redeploy run (new `name` evaluation, or derived from the source).
- **TBD:** request body for `POST /api/runs/{id}/redeploy` (for example a comment or a stage selection). Assumed empty here.
- **TBD:** values of N (successful runs kept) and X (days), and their configuration variables.
- **TBD:** presigned URL lifetime.
- **TBD:** whether the agent spools the archive to a temp file before the PUT, to send `Content-Length`.
- **TBD:** which other runs a dispatch may download from (`ArtifactDownload@1` with `source: specific` or a pipeline resource), and how the server authorises that presign.
