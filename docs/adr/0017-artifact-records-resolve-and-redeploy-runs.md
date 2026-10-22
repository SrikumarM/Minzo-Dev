# ADR 0017: Artifacts are insert-only records of per-dispatch objects, downloads resolve on the server, and a redeploy is a new run of a rewritten stored Plan

> Status: implemented in milestone M9. Refines [ADR 0003](0003-presigned-object-storage-urls.md) and [ADR 0005](0005-redeploy-guard-plan-rewrite.md).

This record explains how M9 stores, reads and keeps artifacts, and how a redeploy run is made. It is for anyone changing the artifact tasks, the agent artifact routes, the redeploy endpoint or retention. The user-facing rules are in [artifacts-and-redeploy.md](../artifacts-and-redeploy.md); the wire format is in [api/agent-protocol.md](../api/agent-protocol.md).

**Status:** Accepted (2026-10-22); implemented in M9

## Context

- ADR 0003 chose presigned URLs so that agents never hold storage credentials and bytes never pass through the server. It left open the URL lifetime, the cleanup of uploads that are never committed, and whether the agent spools the archive.
- ADR 0005 chose a server-side rewrite of the stored Plan for redeploys. It left open how downloads find the source run, whether template checkouts stay, and which runs are eligible.
- A presigned PUT needs a `Content-Length`. A lost agent's URL stays valid until it expires, while the server may already have requeued its dispatch to another agent.
- Since M6 a pipeline resource may pin a run of another project's pipeline without any read check. Its `version` pins no run (TD-43).
- The agent's job routes share one job-token gate since M8 (ADR 0016). The leader already runs a daily log retention pass.
- Scale: about 500 agents, one job each. Go dependencies follow [architecture.md](../architecture.md) section 4, which allows `aws-sdk-go-v2/{config,service/s3}`.

## Decision

**Storage**

- The server uses the S3 SDK (`config`, `service/s3`) for presigning, `HeadObject` and `DeleteObject`, with the SDK's standard credential chain. Agents get only presigned URLs.
- An object's key is `<project>/<pipeline>/<runId>/<artifact>/<dispatchId>.tar.gz`. A URL handed to a dispatch can write only that dispatch's key, so a late upload from a lost dispatch never overwrites an artifact another dispatch committed.
- A presigned URL is valid for 15 minutes, for one object and one method. The server issues it only to the agent running the dispatch, under the dispatch's job token. A PUT URL also signs the archive's size, so the store refuses a body of another length.
- `CI_S3_PUBLIC_ENDPOINT` names the endpoint the agents dial, when it differs from the server's `CI_S3_ENDPOINT`: a presigned URL signs its host.

**Records**

- `artifacts` holds one row per (run, name), with the name unique in its run without regard to case: the key, sha256, size, `properties`, the committing dispatch and `pruned_at`. A trigger rejects every `DELETE`, `TRUNCATE` and `UPDATE`, except one that only sets `pruned_at`, once, inside the `admin_prune` function.
- A commit checks the stored object's size with `HeadObject` before it inserts the row. A repeated commit from the same dispatch with the same sha256 and size succeeds and changes nothing, so a lost answer can be retried. Any other second commit of the name answers `409`.
- `object_deletions` lists objects to delete once due. A presigned PUT adds its key, due one hour after the URL expires, or later for a large archive (the time to send it at 1 MiB/s); the commit removes it in the same statement as the insert, and only while it is not due. Pruning adds a key due at once. The leader's daily pass deletes objects more than 5 minutes past due, then their rows; a failed delete stays for the next pass.
- Caps: a dispatch starts at most 100 uploads, a run holds at most 1,000 artifacts, `properties` hold at most 16 KiB, and a download stops when an archive expands past 64 GiB or 1,000,000 entries.

**Agent side**

- `ArtifactPublish@1` packs into a temporary file while hashing, then uploads it with `Content-Length` and commits. The file is deleted afterwards.
- `ArtifactDownload@1` first asks `POST /artifacts/resolve` which run and artifacts its inputs select. Then, per artifact, it gets a URL and the stored sha256 from `POST /artifacts/presign`, downloads to a temporary file while hashing, and extracts only on a match. Extraction refuses any entry or link that would leave the target folder.
- The job message no longer carries `artifacts[]`. A list built at dispatch would miss later commits and pipeline resources, and resolve is always current.
- The scheduler adds the deploy hook's automatic download as a visible first step of the hook when it builds the job message. A run without artifacts makes that step succeed; the compiled Plan does not change.

**Reads**

- Resolve and presign serve only runs of the dispatch's own project. Cross-project downloads fail closed until a grant exists (TD-57).
- A fork pull request run reads only its own artifacts, and no other run reads a fork run's artifacts.
- Picking a run by rule (`latest`, `latestFromBranch`, a pipeline resource, the retention keep set) takes only completed runs that are neither pull request runs nor redeploy runs. A redeploy run refuses a download that picks its run by rule: a rollback deploys only pinned bytes.
- `current` resolves to `coalesce(redeploy_of_run_id, run_id)`. On a redeploy, every `current` download, explicit or automatic, therefore takes the source run's artifacts, and neither YAML nor the agent can change that.
- A pipeline resource's `version` is the source run's build number; the newest matching run is pinned at compile time. A `tags` filter matches no run, because runs carry no tags (TD-58).

**Redeploy**

- `POST /api/runs/{id}/redeploy` accepts only a source run that is `Succeeded`, is not a pull request run and is not itself a redeploy, and that has artifacts, its own or in the runs its pipeline resources pinned, none of them pruned. Any other source answers `409`.
- The new run copies the source run's stored Plan, pinned resources, parameters, queue-time variables, branch and commit, and records `redeploy_of_run_id`. The Plan goes through a pure rewrite:
  - keep only deployment jobs;
  - drop `checkout: self`;
  - drop stages left empty;
  - prune `dependsOn` to the stages and jobs that remain, replacing a removed one by what it depended on, so the order stays.
- Template repositories keep their pinned commits. Before the run is created, the server makes sure each one is on its mirror (fetching if needed) and answers `409` when the host no longer has it.
- The build number and counters are evaluated as for a new run.
- A redeploy run in which every deployment job was skipped ends `Failed`. Its status functions that name a removed stage or job are false, not errors. `Build.IsRedeploy`, `Build.Reason` and `Build.RedeployOfBuildId` come from `redeploy_of_run_id`.
- A redeploy writes a `run.redeploy` audit row. It never takes part in its commit's git status.

**Retention**

- Once a day the leader prunes artifacts of runs finished more than `CI_ARTIFACT_RETENTION_DAYS` (default 30) days ago. It keeps redeploy sources and the newest `CI_ARTIFACT_KEEP_RUNS` (default 10) `Succeeded` runs of each pipeline.
- Each run is pruned in its own transaction, under the run's row lock, which a redeploy also takes on its source. A redeploy therefore never starts from artifacts that are being pruned.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Hand-signed SigV4 requests from the standard library | Medium | Must rebuild the credential chain (environment, instance role) the SDK already has; architecture.md allows the SDK. |
| Stream the archive into the PUT | Low | A presigned PUT needs `Content-Length`; a retry would have to pack again. |
| Key without the dispatch id, as ADR 0003 first wrote | Low | A lost dispatch's URL could overwrite a committed object until it expires; the sha256 check would catch it only at download, too late. |
| Conditional PUT (`If-None-Match: *`) | Low | Not supported the same way by every S3-compatible store. |
| Sweep orphans by listing the bucket | Medium | Lists grow with the bucket and differ between stores; the deletion table knows its keys. |
| Rewrite every download step in the stored Plan for a redeploy | Medium | Two places to keep right (explicit steps and the auto-download); resolving `current` on the server covers both in one rule. |
| Compile the auto-download into the Plan | Medium | Changes every golden plan; the step is the same when added at dispatch. |
| Fill `artifacts[]` in the job message | Low | Stale for later commits; still needs a server call for pipeline resources and specific runs. |
| Allow cross-project downloads as M6 pinned them | Low | No one authorised them; artifacts may carry anything a build packs. |
| Redeploy `SucceededWithIssues` or pull request runs | Low | ADR 0005 says `Succeeded`; a pull request run's deployment hooks hold branch or fork YAML that would skip fork authorization. |
| Zero-git redeploy (open item O3) | High | Needs templates to publish their scripts; the roadmap default is a pinned-commit checkout. |
| Copy the source run's build number | Low | Two runs with one build number confuse the run list and `version` pins. |

## Consequences

**Positive**

- No path lets a committed object change: rows are insert-only, keys are per dispatch, and every download is checked against the stored sha256.
- One server-side rule sends all of a redeploy's `current` downloads to the source run.
- Uncommitted uploads and pruned artifacts leave storage within a day, without listing the bucket.
- A redeploy fails before it starts when a pinned template commit is gone, not halfway through a deployment.

**Negative**

- The agent needs free disk for one archive while it publishes or downloads.
- A new Go dependency tree (the SDK and its modules) must stay in `NOTICE`.
- The object key differs from the layout ADR 0003 first described; the docs are updated with it.
- Pipelines cannot share artifacts across projects in v1.
- On a versioned bucket a deleted object leaves a noncurrent version; the bucket needs a lifecycle rule that expires noncurrent versions and delete markers.
- One artifact is limited to 5 GB (TD-15).

## Revisit when

- An artifact must exceed 5 GB: presigned multipart upload (TD-15).
- Teams need cross-project artifacts: a grant on the source project, checked in resolve and presign.
- Run tags exist: `tags` filters in resolve and on pipeline resources.
- Git mirrors get garbage collection (TD-41): keep a ref per pinned commit so redeploy checkouts survive it.
- Runs hold many artifacts: page resolve, batch presigns.
