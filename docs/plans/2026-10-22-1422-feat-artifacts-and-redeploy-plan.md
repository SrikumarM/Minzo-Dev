---
title: Artifacts and Redeploy Guard - Plan
type: feat
date: 2026-10-22
topic: artifacts-and-redeploy
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
deepened: 2026-10-22
---

# Artifacts and Redeploy Guard - Plan

## Goal Capsule

- **Objective:** A build hands its output to the deploy stages that follow it, and a release manager can put an environment back on the exact bytes an earlier successful run built, with one request. Both are proven by the sha256 recorded when the artifact was published and checked on every download, against a source run the server chooses, never the YAML.
- **Means:** S3-compatible object storage reached through short-lived presigned URLs, an insert-only artifact record, `ArtifactPublish@1` and `ArtifactDownload@1` on the agent, and a server-side plan rewrite for redeploys (KTD1, KTD4, KTD9, [ADR 0017](../adr/0017-artifact-records-resolve-and-redeploy-runs.md)).
- **Product authority:** docs/roadmap.md "M9: Artifacts and redeploy guard" (items 1 to 5 and its Accept-when), with the design pages listed under Sources. Decisions those pages left open are settled here from the docs, because the user directed the run to proceed without questions. Environment checks and approvals (M10), server-side secrets (M11) and the web UI (M14) are not active scope.
- **Execution profile:** work on `main`; once M9 is complete (all skills, review fixes, gates green) commit and push to `origin main` (user-directed). Build and test only through `scripts/dev.sh` in the `golang:1.27` container. Every local data folder stays under `bin/` in the repo or on container tmpfs.
- **Stop conditions:** a gate in the Verification Contract fails and cannot be fixed inside this plan's scope; or a fix needs a Go dependency outside the list in docs/architecture.md section 4.
- **Open blockers:** none.

---

## Product Contract

Product Contract preservation: changed: R5, R8, R12, R19, R22, R23, R31, R36, R40 and AE7 sharpened, R40 to R51 and AE13 to AE20 added. The flow analysis and the security pass found gaps that would deploy wrong bytes, crash the scheduler, hand fork pull request runs the project's release artifacts, or fill an agent's disk; each change takes the safer default the docs imply.

### Summary

Runs publish named, immutable artifacts to object storage and later jobs download them, checked against the stored sha256. `POST /api/runs/{id}/redeploy` creates a new run from a successful run's stored Plan, rewritten on the server so that only its deployment jobs run, against that run's artifacts and pinned template commits. Artifacts are kept for redeploy sources and recent successful runs, and pruned and swept otherwise.

### Problem Frame

Since M8 an agent runs script steps, but nothing a build produces outlives its job. Deploy stages cannot receive a package, so every deployment rebuilds or fetches from somewhere the platform does not control. The deploy hook already promises an automatic download, and the compiler already turns `publish:` and `download:` into task steps, but no agent can run those tasks: they fail with "not available on this agent".

Rollback is the sharper cost. When a release breaks production, the fix the docs promise is "redeploy the last good build". Today the only way is to queue a new run on an old commit, which rebuilds from source, runs every stage, and can produce different bytes than the build that worked. The run fields for a redeploy exist (`isRedeploy`, `redeployOfRunId`) but are always `false` and `null`.

Two loose ends from earlier milestones block trust in downloads. A pipeline resource may name another project's pipeline, and since M6 its run is pinned without any check of who may read that project's artifacts. A pipeline resource's `version` pins no run at all (TD-43), so a download from it would have nothing to fetch.

### Key Decisions

- **Object storage through the S3 SDK named in docs/architecture.md section 4.** `github.com/aws/aws-sdk-go-v2/{config,service/s3}` presigns, checks sizes and deletes; credentials come from the SDK environment variables or an instance role, as docs/configuration.md says. Chosen over hand-signed requests, which would have to rebuild the credential chain. Governs R1.
- **The agent spools the archive to a temporary file before the upload.** A presigned PUT needs a `Content-Length`, which a stream does not have; the file also gives the sha256 and size before the upload starts. This replaces "nothing is staged on disk first" in docs/tasks/ArtifactPublish.md. Governs R3.
- **A run reads artifacts of its own project only in v1.** Downloads from another project's runs fail closed until a grant exists. Chosen over trusting the M6 pin, which no one authorised. Governs R16, R47.
- **A pipeline resource's `version` is the source run's build number** (`Build.BuildNumber`, as the run list shows it), not its run id. A build number is what a person reads in the UI and release notes. Governs R36.
- **Only a `Succeeded` build run can be a redeploy source: not a pull request run, not a redeploy run.** `SucceededWithIssues` stays ineligible, as ADR 0005 states. A pull request run's deployment hooks hold YAML from the pull request's branch, possibly a fork. A redeploy of a redeploy would point `current` at the wrong run, so the answer names the original build instead. Governs R19.
- **Run selection by rule never picks a pull request run or a redeploy run.** Otherwise `latest` could deploy fork-built bytes, and rollbacks would crowd real builds out of pins and retention. Governs R43.
- **Template repositories are checked out at the source run's pinned commit on a redeploy** (roadmap open item O3, default "pinned-SHA checkout allowed"). Zero-git redeploys are not built. Governs R25.
- **A redeploy does not copy the source run's stage outputs or results.** A deploy stage that reads a removed stage's outputs or result gets `''`, as docs/artifacts-and-redeploy.md describes; deploy stages take their inputs from the artifact or parameters. Governs R27, R44.
- **A redeploy is named and counted like a new run.** Its build number comes from the stored Plan's `name` format, evaluated again, and `counter()` evaluates again. Governs R28.
- **A redeploy never changes the commit's status on the git host and never triggers other pipelines.** It is not a build of the commit; a failed rollback must not turn a released commit red. Governs R29.
- **Retention keeps the last 10 successful runs per pipeline and prunes others after 30 days**, through `CI_ARTIFACT_KEEP_RUNS` and `CI_ARTIFACT_RETENTION_DAYS`. Rollback reach on a busy pipeline is the 30 days; the keep count extends reach only for pipelines that build rarely. Keeping what each environment currently runs is deferred. Governs R31.
- **Run tags are not built.** `build.addbuildtag` keeps its "later milestone" warning, and a `tags` filter on a download or a pipeline resource matches no run. Governs R15, R37.
- **An artifact folder is replaced, not merged.** Extracting into the per-artifact folder empties it first, so a rollback cannot leave files of the newer build behind. Governs R41.
- **A fork pull request run is sealed off from other runs' artifacts, and other runs from its artifacts.** security.md promises fork runs no secrets; release artifacts may carry configuration and binaries, and fork-built bytes must not reach a deploy. Governs R49.
- **Artifact volume is capped.** Caps set now cost nothing; caps added after release break pipelines that grew past them. Governs R50.
- **A redeploy refuses rule-based downloads.** `latest` and its kin would deploy today's bytes under a rollback label; a pipeline resource or an explicit run id pins them. Governs R51.

### Actors

- A1. Pipeline author: writes `publish`, `download` and `ArtifactDownload@1` steps and pipeline resources.
- A2. Agent: packs, uploads, downloads, verifies and extracts artifacts for the dispatch it runs.
- A3. Release manager: holds `runs.redeploy` (Release Manager or Admin) and starts redeploys.
- A4. Server: hands out presigned URLs, records artifacts, rewrites redeploy plans, and runs the daily retention.
- A5. Operator: runs the server and the object store, and sets the storage and retention settings.

### Requirements

**Storage and publish**

- R1. The server reaches S3-compatible object storage with `CI_S3_ENDPOINT`, `CI_S3_BUCKET` and `CI_S3_REGION` and the SDK's standard credentials, and never sends those credentials to an agent.
- R2. `ArtifactPublish@1` (and the `publish:` shorthand) packs `targetPath`, a folder or a single file, into one `.tar.gz` stored at `<project>/<pipeline>/<runId>/<artifact>/<dispatchId>.tar.gz` in the bucket.
- R3. The agent writes the archive to a temporary file under its work folder while computing the sha256, uploads it with a presigned PUT, and deletes the file whatever the outcome.
- R4. A commit records the artifact once the server has confirmed that the stored object's size equals the reported size; a size mismatch fails the step and records nothing.
- R5. An artifact name is unique within a run: a second publish of a name fails its step with `409 conflict`, while a repeated commit with the same sha256 and size from the same dispatch succeeds, and a step retry that finds its name already committed by its own dispatch succeeds without uploading again.
- R6. An artifact record can never be changed or deleted, except by the retention prune of R31 marking it pruned.
- R7. An empty `artifact` name gets a name unique within the run, built from the job name, the dispatch id and the step number.
- R8. A publish fails its step with a message naming the cause when the name is invalid (a character docs/tasks/ArtifactPublish.md forbids, `.` or `..`, a control character, a leading or trailing dot or space, a Windows reserved device name such as `CON` or `NUL` with or without an extension, more than 255 bytes, or equal to another artifact of the run ignoring case), `properties` is not a JSON object of `user-` keys, `targetPath` is missing, or the archive is over 5 GB; `properties` are stored with the artifact.

**Download**

- R9. `ArtifactDownload@1` (and the `download:` shorthand) fetches each requested artifact with a presigned GET, compares its sha256 with the stored value, and extracts nothing of that artifact when they differ.
- R10. Extraction refuses any archive entry that would land outside the target folder, through `..`, an absolute path or a link, and checks every entry before it writes any file of that artifact.
- R11. The source run is chosen as docs/tasks/ArtifactDownload.md step 1 says: `current`, a pipeline resource alias, or `specific` with `latest`, `latestFromBranch` or `specific` and the `allowPartiallySucceededBuilds` and `allowFailedBuilds` flags.
- R12. Files land where docs/tasks/ArtifactDownload.md step 4 says, filtered by `itemPattern` as its step 5 says (a pattern that keeps no file succeeds with a warning), and the task sets the `BuildNumber` and `runId` outputs to the source run's id.
- R13. A download fails when no run matches, a named artifact does not exist, a fetch fails or a sha256 differs; with no `artifactName` it downloads every artifact of the source run and fails when there are none.
- R14. The `deploy` hook of a deployment job downloads every artifact of the run first, as a visible step, unless the hook says `download: none`; a run without artifacts makes that step succeed with nothing downloaded.
- R15. A `tags` input on `ArtifactDownload@1` matches no run (Key Decisions: run tags are not built).

**Who may read an artifact**

- R16. A dispatch may obtain a download URL only for an artifact of a run in its own run's project; any other request fails the step with a message that cross-project downloads are not supported.
- R17. Upload and download URLs are issued only to the agent running the dispatch, under its job token while the dispatch runs, and each URL is valid for one object and 15 minutes.

**Redeploy**

- R18. `POST /api/runs/{id}/redeploy`, with an empty body and the `runs.redeploy` permission in the run's project, creates and queues a new run and answers `201` with it.
- R19. The request fails `404 not_found` when the run does not exist or the caller cannot read it, and `409 conflict` with a message naming the rule when the run is not `Succeeded`, is a pull request run, is itself a redeploy (the message names its source), has no artifacts of its own and none in the pipeline-resource runs it pinned, has a pruned artifact in either set, has a Plan of a version this server cannot rewrite, or has no deployment job.
- R20. The new run copies the source run's stored Plan, pinned resources, parameters, queue-time variables, source branch and commit; the pipeline's YAML is not fetched or compiled again.
- R21. The new run has `isRedeploy` `true`, `redeployOfRunId` the source id, `Build.Reason` `Redeploy`, `Build.IsRedeploy` `True` and `Build.RedeployOfBuildId` the source id; a run that is not a redeploy has `Build.RedeployOfBuildId` empty.
- R22. The rewritten Plan keeps only deployment jobs, removes every `checkout: self` step, drops stages left without jobs, and keeps in each stage's and each job's `dependsOn` only stages and jobs that remain.
- R23. In a redeploy run every download whose source is `current`, the deploy-hook download included, takes the source run's artifacts and verifies them; the server decides this, not the agent or the YAML. Artifacts the redeploy run publishes are recorded under its own id.
- R24. Downloads from a pipeline resource keep the source run's pinned resource run.
- R25. A template repository checkout uses the commit the source run pinned, and the request fails `409 conflict` when that commit can no longer be fetched.
- R26. The rewrite is server-side and unconditional: no YAML, template or parameter can turn it off.
- R27. Expressions that read outputs or results of a removed stage or job see `''`, and a status function that names one (`succeeded('Build')`) is false rather than an evaluation error.
- R28. The new run's build number and counters are computed as for a new run of its pipeline.
- R29. A redeploy run reports no status to the git host, does not take over the status of the source run's commit, and starts no pipeline-resource triggers.
- R30. Each redeploy writes a `run.redeploy` audit row naming the caller, the new run and the source run, and the caller is the run's `requestedBy`.

**Retention and cleanup**

- R31. Once a day the leader prunes the artifacts of runs that finished more than `CI_ARTIFACT_RETENTION_DAYS` (default 30; 0 never prunes) days ago, except runs that are a redeploy source, the newest `CI_ARTIFACT_KEEP_RUNS` (default 10; 0 keeps none by count) selectable `Succeeded` runs of each pipeline (R43), and runs pinned as a pipeline resource by any of those or by a run that has not completed.
- R32. Pruning marks the record pruned and then deletes the object; a pruned artifact cannot be downloaded and its run cannot be redeployed.
- R33. An upload that was never committed is deleted from storage within a day after its URL expired, whatever `CI_ARTIFACT_RETENTION_DAYS` says.
- R34. Retention and the sweep keep working after a failed day: whatever was missed is done on the next run.

**Pipeline resource `version`**

- R35. A pipeline resource without `version` keeps the M6 rule: the newest selectable `Succeeded` run of the source on its branch (R43).
- R36. A pipeline resource with `version` pins the newest selectable completed run of the source pipeline whose build number equals it (R43); when none exists the run fails to compile with a diagnostic naming the resource and the version.
- R37. A pipeline resource with `tags` pins no run, as today, even with `version`, and a download from it fails with a message that run tags are not supported.

**Reads and documents**

- R38. `GET /api/runs/{id}` returns `artifacts`, each with name, size, sha256, creation time and whether it was pruned, and real `isRedeploy` and `redeployOfRunId` values in every run read.
- R39. The design pages, the API references, configuration, security, RBAC, tech-debt and the runbook describe what M9 built, and every open item this plan settles is closed in the docs that raised it.

**Added by flow analysis**

- R40. A download refuses an artifact whose destination folder would be a workspace folder (`s`, `a`, `b`, `TestResults`) or a pipeline resource alias folder, compared ignoring case.
- R41. When `targetPath` is left at its default, the artifact's own folder is emptied before extraction; with a `targetPath` the YAML sets, files are written over what is there.
- R42. `specificBuildWithTriggering: true` takes the run of `definition` that this run's pipeline resources pinned, when such a pin exists; otherwise the `buildVersionToDownload` rule applies.
- R43. A run is selectable by rule (`latest`, `latestFromBranch`, a pipeline resource with or without `version`, the retention keep set) only when it is completed, not a pull request run and not a redeploy run; an explicit run id (`pipelineId`) may still name any run of the project.
- R44. A redeploy run in which every deployment job instance was skipped ends `Failed` with the issue "nothing was deployed: every deployment job was skipped".
- R45. A publish refuses a link whose target is absolute or leaves `targetPath`, naming the link; a Windows agent fails a download that holds a link, naming it.
- R46. A publish, upload or download stops when its step is canceled, stopped or times out, and leaves no temporary file behind.
- R47. A pipeline resource on another project's pipeline compiles with a warning that its artifacts cannot be downloaded in v1.
- R48. A failed upload or download is retried for network errors and `5xx` answers, with a fresh URL when the old one may have expired; an upload whose deletion mark expired before commit fails with "the upload expired before commit".

**Added by the security pass**

- R49. A fork pull request run reads only its own artifacts, and no other run reads a fork pull request run's artifacts; any other request fails the step with a message naming the rule.
- R50. A dispatch may start at most 100 uploads and a run may hold at most 1,000 artifacts; `properties` may hold at most 16 KiB; a download stops when an artifact expands past 64 GiB or 1,000,000 entries. Each refusal names the cap.
- R51. In a redeploy run, an `ArtifactDownload@1` that selects its run by rule (`latest`, `latestFromBranch`, or `specificBuildWithTriggering` without a pin) fails with a message that a redeploy deploys only pinned bytes.

### Key Flows

- F1. Publish
  - **Trigger:** a job runs a `publish:` or `ArtifactPublish@1` step.
  - **Actors:** A2, A4
  - **Steps:** the agent packs and hashes to a temporary file; asks for a PUT URL for the dispatch, name and size; uploads; commits sha256 and size; the server checks the stored size and records the artifact.
  - **Outcome:** the artifact is recorded once and readable by later jobs of the run. A duplicate name, a size mismatch or a storage failure fails the step.
  - **Covered by:** R2, R3, R4, R5, R7, R8, R17, R45, R46, R48, R50
- F2. Download
  - **Trigger:** a `download:` or `ArtifactDownload@1` step, or the start of a `deploy` hook.
  - **Actors:** A2, A4
  - **Steps:** the agent asks the server which run and artifacts the inputs select; the server checks the project rule; for each artifact the agent gets a GET URL and the stored sha256, downloads, verifies, checks every entry, empties the artifact folder, filters and extracts.
  - **Outcome:** exactly the published bytes are on disk, or the step failed and extracted nothing of the failing artifact.
  - **Covered by:** R9 to R17, R40 to R43, R45, R46, R48, R49, R50, R51
- F3. Redeploy
  - **Trigger:** a release manager posts a redeploy of run N-2.
  - **Actors:** A3, A4, A2
  - **Steps:** the server checks the preconditions; copies and rewrites the Plan; checks pinned template commits on the mirror; queues the new run and audits it; the scheduler runs only the deploy stages; each deploy hook downloads run N-2's artifacts and verifies their sha256; template checkouts use run N-2's pinned commits.
  - **Outcome:** the environment runs run N-2's bytes, deployed by run N-2's scripts, and the commit status on the git host is unchanged.
  - **Covered by:** R18 to R30, R44
- F4. Daily retention
  - **Trigger:** the start of a leader term, then the leader's daily tick.
  - **Actors:** A4
  - **Steps:** mark expired artifacts pruned outside the kept set; delete their objects; delete objects of uploads never committed whose URL expired.
  - **Outcome:** storage holds the artifacts a rollback may need and nothing else.
  - **Covered by:** R31 to R34

### Acceptance Examples

- AE1. **Covers R5.** Given run 1234 committed `drop`, when another job of run 1234 publishes `drop`, then its step fails with `409 conflict`; when the same dispatch repeats its commit with the same sha256 and size, then the commit succeeds and the record is unchanged.
- AE2. **Covers R9, R13.** Given `drop` was recorded with sha256 A, when the object in the bucket is replaced by bytes with sha256 B, then every download of `drop` fails its step and extracts nothing.
- AE3. **Covers R10.** Given an archive that holds `../../etc/x` or a link to `/`, when it is downloaded, then the step fails and no file of that archive is written.
- AE4. **Covers R14.** Given a deployment whose run published nothing, when its `deploy` hook starts, then the download step succeeds with nothing downloaded and the hook's own steps run.
- AE5. **Covers R16.** Given pipeline `app` in project `alpha` with a pipeline resource on project `beta`, when its `download: <alias>` step runs, then the step fails with the cross-project message and no URL is issued.
- AE6. **Covers R19.** Given run 1177 ended `Failed`, when a release manager redeploys it, then the answer is `409 conflict` with "run 1177 cannot be redeployed: result is Failed (Succeeded required)".
- AE7. **Covers R19.** Given run 1240 is a redeploy of run 1180, when it is redeployed, then the answer is `409 conflict` with "run 1240 cannot be redeployed: it is a redeploy of run 1180; redeploy run 1180".
- AE8. **Covers R22, R23.** Given run 1180 with a `Build` stage (job, `checkout: self`, publish `drop`) and two deploy stages that depend on `Build`, when it is redeployed as run 1240, then run 1240's Plan has no `Build` stage, no `checkout: self`, both deploy stages have empty `dependsOn`, and every `current` download of run 1240 fetches run 1180's artifacts.
- AE9. **Covers R25.** Given run 1180 pinned template repository commit `a41d03b…`, when the template branch was force-pushed since, then run 1240's template checkout fetches `a41d03b…`.
- AE10. **Covers R29.** Given commit `9f1c2e7…` shows `succeeded` on the git host from run 1180, when redeploy run 1240 of it fails, then the commit still shows `succeeded`.
- AE11. **Covers R31.** Given `CI_ARTIFACT_KEEP_RUNS=2` and four `Succeeded` build runs older than the retention period, of which the oldest was redeployed once, when retention runs, then only the second-oldest run's artifacts are pruned.
- AE12. **Covers R36.** Given source pipeline runs with build numbers `20261020.1` and `20261021.1`, when a pipeline resource sets `version: 20261020.1`, then the run pins the first; with `version: 20261099.9` the run fails to compile with a diagnostic naming the resource.
- AE13. **Covers R22.** Given a stage holding job `Compile` and deployment `Deploy` with `dependsOn: Compile`, when it is redeployed, then the stage keeps `Deploy` with empty `dependsOn` and the run deploys.
- AE14. **Covers R43.** Given the newest `Succeeded` runs of pipeline `api` are a fork pull request run and a redeploy run, then a `latest` download, a pipeline resource without `version`, and the retention keep set all take the newest branch build before them.
- AE15. **Covers R41.** Given an agent holds `drop/new.dll` from build N, when a redeploy of build N-2 extracts `drop`, then `drop` holds exactly build N-2's files.
- AE16. **Covers R44.** Given a redeploy whose deploy stage condition is `eq(dependencies.Build.result, 'Succeeded')`, when the run finishes, then it ends `Failed` with "nothing was deployed: every deployment job was skipped".
- AE17. **Covers R5.** Given a publish step whose commit answer was lost after the server stored the row, when `retryCountOnTaskFailure` runs the step again, then the retry succeeds and logs "already published by this job".
- AE18. **Covers R40.** Given an artifact named `s` or `S`, when it is downloaded with the default `targetPath`, then the step fails and the sources folder is untouched.
- AE19. **Covers R49.** Given an authorized fork pull request run whose YAML downloads `specific` with the `pipelineId` of release run 1180, when the step runs, then it fails and no URL is issued.
- AE20. **Covers R51.** Given a deploy hook with `ArtifactDownload@1` `specific` + `latest`, when the run is a redeploy, then that step fails with the pinned-bytes message.

### Success Criteria

- Roadmap Accept-when: the redeploy guard's unit tests pass, and end to end a redeploy of run N-2 deploys the sha256 run N-2 published, while runs N-1 and N published different bytes.
- The object-store client is proven against a real S3-compatible store (SeaweedFS, as in the compose file), and the end-to-end redeploy runs a real server and a real agent.

### Scope Boundaries

- Deferred for later:
  - Multipart upload; one artifact stays limited to 5 GB (TD-15).
  - The `artifact.upload` and `build.addbuildtag` logging commands, and run tags in general (TD-58).
  - A grant that lets one project read another project's artifacts (TD-57).
  - A person downloading an artifact through the REST API or the UI (M14 shows the list).
  - Environment checks and approvals on redeploy runs: they apply through the normal scheduler once M10 builds them; before M10 a redeploy deploys without approval, like any run, and two redeploys are not serialised.
  - Zero-git redeploys (O3 alternative).
  - Object-store keys for task bundles and `PipelineCache@1`.
  - Garbage collection of git mirrors (TD-41); this plan relies on mirrors keeping every fetched commit.
  - A retention keep set that follows what each environment currently runs; until then reach is `CI_ARTIFACT_RETENTION_DAYS` on busy pipelines.
- Outside this milestone: `publishLocation: filepath` stays a compile error; a redeploy request body (comment, stage selection) is not accepted; variable groups (M11) load at run time, so a redeploy uses current values.
- Considered and not built:
  - An idempotency key for redeploy requests: two clicks make two runs, both visible and cancelable; revisit if the UI double-submits.
  - Releasing a redeploy source from the keep set when its redeploy never deployed: growth is bounded by the number of rollbacks.
  - Verifying the archive's sha256 at the store through a signed checksum header: the download check already covers it, and store support varies.
  - Pre-scanning every archive of a multi-artifact download before extracting any: doubles disk; atomicity stays per artifact (R10).
  - HTTPS-only object-store URLs on the agent: tests, the compose file and SeaweedFS run plain http, and the agent already talks plain http to a server configured that way; the sha256 check catches a swapped body. Revisit with an agent-wide transport policy.
  - Object keys built from ids instead of names: the key is stored with its row, so a rename cannot break a download.
  - Pinning GETs to a bucket version id: the sha256 check already fails an overwritten object closed. A versioned bucket instead needs a lifecycle rule that expires noncurrent versions, which the docs require.
  - Copying a removed stage's recorded outputs into a redeploy: deploy stages take their inputs from the artifact or parameters (docs/artifacts-and-redeploy.md); the docs warn that such reads see `''`.

### Dependencies / Assumptions

- The object store supports presigned PUT and GET, `HEAD` and `DELETE` on single objects; SeaweedFS 3.97 (compose) and S3 do.
- Agents reach the object-store endpoint directly over the network, as docs/security.md already requires.
- The scheduler of M7 runs a rewritten Plan like any other, so stage, strategy and outcome-hook rules need no redeploy-specific change beyond R44.
- Git mirrors are never garbage collected (TD-41), so a commit a run pinned stays on the mirror unless the mirror itself is lost.

### Sources / Research

- Roadmap and design: docs/roadmap.md (M9, Verification step 7, open item O3), docs/artifacts-and-redeploy.md, docs/adr/0003-presigned-object-storage-urls.md, docs/adr/0005-redeploy-guard-plan-rewrite.md, docs/adr/0017-artifact-records-resolve-and-redeploy-runs.md, docs/tasks/ArtifactPublish.md, docs/tasks/ArtifactDownload.md, docs/runbooks/redeploy-previous-build.md.
- Contracts: docs/api/agent-protocol.md (artifact presign and commit, `artifacts[]`), docs/api/rest.md (`POST /api/runs/{id}/redeploy`, run fields), docs/yaml-reference.md (pipeline resources, `publish`, `download`, deploy-hook auto-download), docs/variables.md (`Build.IsRedeploy`, `Build.RedeployOfBuildId`), docs/expressions.md (counter on redeploy), docs/environments-and-approvals.md (redeploy requester), docs/rbac.md (`runs.redeploy`), docs/security.md (presigned URL row), docs/configuration.md (storage and retention), docs/architecture.md section 4 (dependencies).
- Tech debt paid or touched: TD-04, TD-20 and TD-43 in docs/tech-debt.md; TD-15 and TD-41 stay open.

---

## Planning Contract

### Key Technical Decisions

- KTD1. **One `objects.Store` interface with an S3 implementation and an HTTP fake.** `internal/server/objects` exposes presign PUT (with a signed size), presign GET, size of an object, and delete. The S3 implementation uses `config.LoadDefaultConfig` and `s3.NewFromConfig` with `BaseEndpoint`, `UsePathStyle: true`, `CI_S3_REGION` (default `us-east-1`, since the SDK refuses an empty region), and checksum calculation and validation set to `WhenRequired`, so a third-party store sees no checksum headers. The fake (`internal/server/objects/objectstest`) is a map-backed `httptest` server serving PUT and GET by key, because the agent fetches URLs directly; unit, API, executor and the default e2e tests use it. Expiry, signature and size refusals are proven only against the real store (KTD15).
- KTD2. **Presigned URLs use `CI_S3_PUBLIC_ENDPOINT` when it is set.** A SigV4 URL signs the host, so it must name the host:port the agents dial (research: `127.0.0.1` vs `localhost` broke the signature). The server's own calls use `CI_S3_ENDPOINT`. The compose file sets both when agents run outside its network.
- KTD3. **Presign PUT signs the archive's size; commit still checks it, after the token check.** The agent sends `size` with the PUT presign, the URL signs `content-length;host`, and the store refuses another length. Commit first reads the gate's conditions without a lock (a wrong token answers 401 before the store is touched), builds the key only from the gated dispatch's run, project, pipeline and id plus the validated name, runs `HeadObject` outside any transaction (a slow store must not hold the dispatch row lock), then runs the gated insert. A missing object is "the upload expired before commit" (R48). A body's `runId` only ever chooses a GET source.
- KTD4. **Keys carry the dispatch id; one table schedules deletions, and the commit statement owns its mark.** Key and table shapes are ADR 0017's. Presign PUT upserts `object_deletions(key, now + 15 min + max(1 h, size at 1 MiB/s))`, so a large upload on a slow link keeps its object. The commit statement locks the key's mark only while it is not yet due, inserts from that locked row, and deletes the mark only when the insert returned a row. When the insert returned no row, the KTD6 classification runs first: an artifact of that name answers "already" (same dispatch, sha256 and size) or conflict. Only when no artifact holds the name does the commit answer the expiry error and re-mark the key due now. Prune upserts `(key, now)`. The sweep handles each mark due more than 5 minutes ago in its own short transaction: lock it `SKIP LOCKED`, skip a key that an unpruned artifact holds, delete the object, then the row. Two leaders overlapping therefore do no harm, and a re-marked committed key is never swept.
- KTD5. **Migration `0006_artifacts.sql`.**
  - It starts with `SET LOCAL lock_timeout`, so a busy `runs` table fails the migration (the server exits and is restarted) instead of freezing every reader; the `runs` statements come last.
  - `runs.redeploy_of_run_id` with a plain `NO ACTION` foreign key (never `SET NULL`, which would turn a rollback into a selectable build), a partial index, and checks `(reason = 'Redeploy') = (redeploy_of_run_id IS NOT NULL)` and `redeploy_of_run_id <> id`. `reason = 'Redeploy'` stays the marker the scheduler reads.
  - `artifacts`: ADR 0017's columns, `UNIQUE (run_id, lower(name))`, `UNIQUE (object_key)`, plain `NO ACTION` foreign keys to `runs` and `dispatches`.
  - A `BEFORE UPDATE OR DELETE` row trigger: `DELETE` always raises; `UPDATE` raises unless the transaction-local flag `ci.artifact_prune` is on, the old `pruned_at` is NULL, the new one is not, and the rows are equal with `pruned_at` taken out. A `BEFORE TRUNCATE` statement trigger raises.
  - `admin_prune(run bigint)` sets the flag with `is_local`, updates that run's rows where `pruned_at IS NULL`, and returns the keys it pruned.
  - `object_deletions (object_key PRIMARY KEY, due_at)`.
- KTD6. **Artifact routes keep the documented body shape.** `POST /artifacts/presign`, `/artifacts/commit` and `/artifacts/resolve` carry `dispatchId` in the body (docs/api/agent-protocol.md); a body-id variant of `jobKey` builds the same `store.JobKey`. Every store statement runs under `jobGate`, so the 401 rule of M8 applies. A PUT presign for a name already committed answers `409` with the committing dispatch id, which the agent compares with its own (R5). When an insert did nothing, a separate statement (a fresh snapshot) classifies "already, same dispatch, sha and size" versus conflict; no `artifacts` statement uses `ON CONFLICT DO UPDATE`, which would fire the trigger. Upload and artifact counts (R50) are checked in the gated statements.
- KTD7. **One selectable-run predicate in the store.** `status = 'completed' AND pull_request IS NULL AND redeploy_of_run_id IS NULL`, used by `NewestSucceededRun`, resolve's `latest` and `latestFromBranch`, `version` pinning and the retention keep set. `runs/finished.go` starts no pipeline triggers for a redeploy run; `StatusRuns` skips redeploy runs. `current` resolves to `coalesce(redeploy_of_run_id, run_id)`. Resolve and presign GET then apply, in this order, the fork rule (R49: a fork run's target must be itself; a fork run is never another run's target), the project rule (R16), the redeploy rule (R51) and the pruned check.
- KTD8. **The deploy-hook download is added when the scheduler builds the job message.** `jobMessage` prepends an `ArtifactDownload` step (version from the task catalogue, `"1.0.0"` when tests pass none) with `buildType: current`, display name "Download artifacts" and `autoDownload: true` to a `deploy` hook whose Plan hook has `AutoDownload`. The compiled Plan and its golden files do not change. `artifacts[]` leaves the job message and the protocol doc.
- KTD9. **The redeploy lives in package `runs`.** A pure `RewriteForRedeploy` on a deep copy of the stored Plan does R22; it is the guard the roadmap's unit tests target. `Redeploy` runs the git checks outside the transaction (as `queueRun` does), then in one transaction locks the source run and its pinned pipeline-resource runs with `LockRun` (`FOR UPDATE`, the mode the pruner also takes), rechecks the preconditions in statements after the lock (a lock-and-check in one statement would read a snapshot from before the wait), takes `store.LockPipeline` on the source's pipeline (every run creation locks the pipeline before the name counter, so skipping it could deadlock with `runs.Create`), names the run (`ExpandName` + `NextRev`), inserts it through `store.CreateRun` with `RedeployOfRunID`, and writes the audit row. `Predefined` sets the redeploy variables from `RedeployOfRunID`.
- KTD10. **The scheduler fails a redeploy that deployed nothing, and tolerates names of removed dependencies.** In `decide` (`scheduler/decide.go`), the run-finish action of a redeploy run whose deployment job instances all ended skipped carries result `Failed` and the R44 message, which `reconcile.go` writes with `store.AddRunDiagnostic` before finishing the run. In `scheduler/context.go`, a status function in a redeploy run that names a stage or job that is not a direct dependency counts it as a dependency with result `''` (R27).
- KTD11. **The artifact runners are in-process task runners with a small client surface.** `ReportClient` grows `Presign`, `Commit` and `Resolve`, which `*agent.Client` implements with the job token header and the M8 retry classification (network, `5xx`, `408`, `429`). PUT and GET go to the object store with a plain `http.Client` that shares the agent's TLS roots, follows no redirects and sends no `Authorization` or `X-Job-Token` header, with `req.ContentLength` set explicitly (a file body would otherwise go chunked, which S3 refuses). Every object-store error drops the URL's query before it reaches a log line or an issue (a Go `*url.Error` prints the whole URL, signature included), and each issued URL is added to the job's masker. A new `setOutput` helper beside `setVariable` sets `BuildNumber` and `runId`. Every network call and the extract loop use the step context (R46).
- KTD12. **Archives are tar+gzip from the standard library, checked before extraction and extracted through `os.Root`.** Publish walks `targetPath` in sorted order, stores regular files, folders and in-tree relative links, keeps permission bits only and drops owners. Download writes the archive to `_temp`, verifies the sha256, and scans every entry: only regular files, folders and symlinks; names that pass `filepath.IsLocal` in their OS form and hold no `\` or `:` on any OS; link targets that stay inside; and the R50 size and count caps. It then opens the destination as an `os.Root` (which refuses escapes through links already on disk), empties the artifact folder through that root (R41) and extracts with permission bits only. `itemPattern` uses a small matcher for `**`, `*`, `?` and `!` lines.
- KTD13. **Retention is a second pass type in `internal/server/retention`.** `ArtifactPruner` runs at each leader term start and then daily, beside log retention. The sweep always runs; pruning only when days > 0. Candidates exclude redeploy sources, the keep set, and runs pinned in `resources` by a redeploy source, by a run of the keep set, or by any run that is not completed. Each run is pruned in its own transaction under `LockRun`, with the redeploy-source and pin rechecks in statements after the lock; `admin_prune` touches only that run's rows.
- KTD14. **Settings.** `CI_S3_ENDPOINT`, `CI_S3_PUBLIC_ENDPOINT`, `CI_S3_BUCKET` (required by `LoadServe`, as docs/configuration.md says), `CI_S3_REGION` (default `us-east-1`), `CI_ARTIFACT_RETENTION_DAYS` (default 30, 0 to 3650) and `CI_ARTIFACT_KEEP_RUNS` (default 10, 0 to 1000). Tests inject the fake store through a package variable in `serve.go`, as `gitCA` and `hostClient` do, and `startServe` adds `CI_S3_BUCKET`.
- KTD15. **A SeaweedFS test container beside the test database.** `scripts/testdb.sh` also starts `pipelines-tests3` (`chrislusf/seaweedfs:3.97 server -s3`, tmpfs data, an identity from `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY`, without which SeaweedFS checks no signature). `scripts/dev.sh` passes `CI_TEST_S3_ENDPOINT`, the keys, `AWS_EC2_METADATA_DISABLED=true` and `CI_REQUIRE_S3=1` when it runs. The S3 implementation's tests run against it (expiry, bad signature and wrong size each answer 403); the redeploy acceptance uses it when set, else the fake.
- KTD16. **`version` pins by build number; cross-project resources warn.** In `runs/create.go finish`, `version` resolves through a new store lookup over selectable completed runs (R36), `tags` keeps pinning nothing with its own shortcut (TD-58), and a resource whose project differs from the run's gets the R47 warning.

### High-Level Technical Design

Component flow:

```mermaid
flowchart TB
  subgraph Agent
    P[ArtifactPublish@1] --> AC[agent.Client presign/commit/resolve]
    D[ArtifactDownload@1] --> AC
    P -->|PUT with Content-Length| OS[(Object store)]
    D -->|GET| OS
  end
  AC --> API[api: /artifacts/* behind jobGate]
  API --> ST[store: artifacts, object_deletions]
  API --> OBJ[objects.Store: presign, size]
  OBJ --> OS
  REST[POST /api/runs/id/redeploy] --> RD[runs.Redeploy + RewriteForRedeploy]
  RD --> MIR[gitprovider mirrors: EnsureCommit]
  RD --> ST
  SCH[scheduler: jobMessage + results] --> ST
  RET[retention.ArtifactPruner, leader] --> ST
  RET --> OBJ
```

Artifact lifecycle:

```mermaid
stateDiagram-v2
  [*] --> Presigned: presign PUT (deletion mark due +75 min)
  Presigned --> Committed: commit (HeadObject size ok, insert, mark removed)
  Presigned --> Swept: mark due, no commit
  Committed --> Pruned: admin_prune (outside keep set, older than X days)
  Pruned --> Deleted: sweep deletes object
  Swept --> [*]
  Deleted --> [*]
```

Redeploy request sequence:

```mermaid
sequenceDiagram
  participant RM as Release manager
  participant API as REST api
  participant R as runs.Redeploy
  participant M as Mirrors
  participant DB as PostgreSQL
  RM->>API: POST /api/runs/1180/redeploy
  API->>DB: read run, project rights (404/403)
  API->>R: preconditions on snapshot (409)
  R->>R: RewriteForRedeploy(plan)
  R->>M: EnsureCommit for each remaining checkout alias (409)
  R->>DB: tx: lock 1180 and its pinned runs, recheck, LockPipeline, NextRev, CreateRun(redeploy_of 1180), audit
  API-->>RM: 201 run 1240
```

Resolve decision (directional):

```text
resolve(dispatch, source):
  run := dispatch.run
  switch source.buildType:
    "current"  -> target = run.redeploy_of_run_id ?? run.id
    alias       -> target = run.resources[alias].run ; tags set -> refuse "run tags are not supported"
    "specific"  -> pipeline := lookup(source.project, source.definition)
                   if specificBuildWithTriggering and run pins a run of pipeline -> that run
                   else by rule: latest | latestFromBranch(branch) over selectable runs
                                 with result in {Succeeded} + flags ; specific -> runId
  require project(target) == project(run)          else refuse cross-project
  return target, buildNumber, artifacts(target) where pruned_at is null
```

### Output Structure

```text
internal/server/objects/
  objects.go          Store interface, key builder
  s3.go               SDK implementation
  s3_test.go          against pipelines-tests3
  objectstest/fake.go HTTP fake with signed expiring URLs
internal/server/api/artifacts.go (+ _test)
internal/server/store/artifacts.go (+ _test)
internal/server/runs/redeploy.go (+ _test)
internal/server/retention/artifacts.go (+ _test)
internal/agent/executor/artifacts.go, archive.go (+ _test)
migrations/0006_artifacts.sql
```

### Assumptions

- The user's direction to proceed without questions covers this plan's scoping confirmation; the call-outs it would have raised are recorded as Key Decisions and KTDs.
- Agents and the server can name the object store differently; `CI_S3_PUBLIC_ENDPOINT` covers that without a second credential.
- Leaving `reason = 'Redeploy'` as the scheduler's marker and adding `redeploy_of_run_id` as the link does not change any M7 behaviour, because nothing set `Redeploy` before.
- A pass of retention at each leader term start is enough even when leadership changes often (log retention does the same).

### Sequencing

```mermaid
flowchart TB
  U1[U1 object store, config, deps, test infra] --> U3
  U2[U2 migration and store] --> U3[U3 agent artifact routes]
  U2 --> U4[U4 redeploy]
  U2 --> U5[U5 scheduler]
  U2 --> U6[U6 pipeline resource version]
  U1 --> U7[U7 retention]
  U2 --> U7
  U3 --> U8[U8 agent publish]
  U8 --> U9[U9 agent download]
  U4 --> U10[U10 acceptance]
  U5 --> U10
  U9 --> U10
  U10 --> U11[U11 docs]
```

### System-Wide Impact

- **Trust boundary:** new agent routes hand out URLs; they reuse `jobGate`, so a revoked or foreign token gets 401 before the store is touched and the M8 kill rule applies. Presigned URLs are stripped from errors and masked (KTD11). Any job of a project can read its non-fork artifacts, so security.md gains the line "never pack secrets into an artifact".
- **Data lifecycle:** `artifacts` rows outlive log retention; object deletion runs only through the sweep. A run or dispatch that holds artifacts can never be deleted (plain foreign keys); log retention deletes no dispatch row. Without bucket versioning a committed object can still be overwritten through a leaked PUT URL within its 15 minutes: the sha256 check catches it, and security.md recommends versioning. On a versioned bucket a delete leaves a noncurrent version, so the docs require a lifecycle rule that expires noncurrent versions and delete markers.
- **Scheduler:** job messages gain one step in deploy hooks, which shifts step numbers inside those hooks; timeline and log seqs follow the message, so nothing stored depends on the old numbering.
- **Git status and triggers:** redeploy runs are invisible to status ownership and pipeline triggers.
- **Operators:** a new required setting (`CI_S3_BUCKET`) means an existing server refuses to start until it is set; the configuration doc and the compose file carry it.

### Risks

| Risk | Mitigation |
|---|---|
| Docker disk on the dev host fills again (it was at 100% during research) | Unused build cache was pruned (21 GB freed); tests keep SeaweedFS data on tmpfs |
| A store other than SeaweedFS or S3 behaves differently on presigned PUT | KTD1 uses only single PUT/GET/HEAD/DELETE; the S3 tests pin the behaviour that matters |
| Real S3 refuses chunked uploads, which SeaweedFS accepts | KTD11 sets `ContentLength` explicitly; a unit test asserts the agent's request has it |
| The SDK adds 18 modules to the binary | NOTICE lists each; the license lint fails otherwise |
| Shifted step numbers in deploy hooks confuse an existing test | `TestDeploymentMessage` gets an auto-download sibling; the old one keeps hooks without `AutoDownload` |

### Sources

- Repo patterns, key anchors: `internal/server/api/jobroutes.go` (`jobKey`, `jobError`), `internal/server/store/dispatches.go` (`jobGate`), `internal/server/store/runvars.go` (gated insert), `internal/server/api/runs.go` (`queueRun`, `pathRun`, `toRun`), `internal/server/runs/create.go` (`Create`, `Predefined`, `finish`), `internal/server/scheduler/message.go` (`jobMessage`), `internal/server/scheduler/decide.go` (`stagesFinal`, `planJob`), `internal/agent/client.go` (`do`, `jobPost`), `internal/agent/executor/report.go` (retry classification), `internal/server/cli/executor_e2e_test.go` (acceptance shape), `internal/lint/license_test.go` (NOTICE rule).
- SDK and store behaviour: aws-sdk-go-v2 `service/s3` v1.114.4, `config` v1.33.9 (Go 1.24+, 18 Apache-2.0 modules); presigned PUT signs only `host` unless `ContentLength` is set; SeaweedFS 3.97 checks signatures only with an identity configured, accepts any region, answers `BucketAlreadyExists` on a repeated create, and `NotFound` for a missing key.

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Object store, settings, dependency, test containers | `internal/server/objects/`, `internal/server/config/config.go`, `go.mod`, `NOTICE`, `scripts/testdb.sh`, `scripts/dev.sh` | — |
| U2 | Migration and store | `migrations/0006_artifacts.sql`, `internal/server/store/artifacts.go`, `store/runs.go`, `store/outbox.go` | — |
| U3 | Agent artifact routes | `internal/server/api/artifacts.go`, `internal/protocol/` | U1, U2 |
| U4 | Redeploy | `internal/server/runs/redeploy.go`, `internal/server/api/runs.go`, `runs/create.go`, `runs/finished.go` | U2 |
| U5 | Scheduler | `internal/server/scheduler/message.go`, `scheduler/decide.go`, `scheduler/reconcile.go`, `scheduler/context.go` | U2 |
| U6 | Pipeline resource version | `internal/server/runs/create.go`, `store/runs.go` | U2 |
| U7 | Retention and serve wiring | `internal/server/retention/artifacts.go`, `internal/server/cli/serve.go` | U1, U2 |
| U8 | Agent client and publish | `internal/agent/client.go`, `internal/agent/executor/artifacts.go`, `executor/archive.go` | U3 |
| U9 | Agent download | `internal/agent/executor/artifacts.go`, `executor/archive.go`, `executor/message.go` | U8 |
| U10 | Redeploy acceptance | `internal/server/cli/artifacts_e2e_test.go` | U4, U5, U7, U9 |
| U11 | Documentation | `docs/` pages, `docs/tech-debt.md`, `deploy/docker-compose.yml` | U10 |

### U1. Object store, settings, dependency, test containers

- **Goal:** the server can presign, size and delete objects in an S3-compatible store, and tests have both a fake and a real store.
- **Requirements:** R1, R17 (lifetime), R48 (expiry signal); KTD1, KTD2, KTD14, KTD15.
- **Dependencies:** none.
- **Files:** `internal/server/objects/objects.go`, `internal/server/objects/s3.go`, `internal/server/objects/s3_test.go`, `internal/server/objects/objectstest/fake.go`, `internal/server/config/config.go`, `internal/server/config/config_test.go`, `go.mod`, `go.sum`, `NOTICE`, `scripts/testdb.sh`, `scripts/dev.sh`.
- **Approach:**
  1. Add `aws-sdk-go-v2/config` and `service/s3` at the researched versions; list every linked module in `NOTICE` (derive from `go list -deps`), with the two NOTICE texts the core and smithy modules ship.
  2. `Store` interface: `PresignPut(key, size, ttl)`, `PresignGet(key, ttl)`, `Size(key)` (a distinct not-found error), `Delete(key)`; a key builder for the ADR 0017 layout with each segment path-escaped.
  3. The S3 type takes endpoint, public endpoint, bucket and region; presigning uses a second client on the public endpoint when it differs.
  4. The fake is a map-backed `httptest` server serving PUT and GET by key, with helpers to replace an object's bytes (for AE2), to list keys and requests, and to answer the next request with a given status (for retries).
  5. Config parses the KTD14 settings in `Load`/`LoadServe` with the existing error-joining style.
  6. `testdb.sh` starts and stops `pipelines-tests3` with tmpfs `/data`, the identity env and a `/healthz` wait; `dev.sh` adds the S3 env when the container runs.
- **Patterns to follow:** `CI_LOG_RETENTION_DAYS` parsing in `internal/server/config/config.go`; `scripts/testdb.sh` container lifecycle; `internal/server/gitprovider/gittest` as a test-double package.
- **Test scenarios:**
  - S3 against `pipelines-tests3`: a presigned PUT with the signed size stores the bytes and `Size` returns it.
  - A PUT body one byte longer than the signed size is refused with 403.
  - A URL used after its expiry is refused with 403.
  - A GET URL with a changed signature is refused.
  - `Size` of a missing key returns the not-found error; `Delete` of a missing key succeeds.
  - Config: missing `CI_S3_BUCKET` fails `LoadServe` with a message naming it; `CI_ARTIFACT_KEEP_RUNS=-1` and `CI_ARTIFACT_RETENTION_DAYS=4000` fail; defaults are 10 and 30 and region `us-east-1`.
  - The S3 tests skip without `CI_TEST_S3_ENDPOINT` and fail when `CI_REQUIRE_S3=1`.
- **Verification:** the S3 tests pass against the container; the license lint passes with the new modules.

### U2. Migration and store

- **Goal:** artifacts, deletion marks and the redeploy link are stored with the immutability the ADR states.
- **Requirements:** R5, R6, R19 (store side), R29 (status), R31 to R33 (queries), R36, R38, R43; KTD4, KTD5, KTD7.
- **Dependencies:** none.
- **Files:** `migrations/0006_artifacts.sql`, `internal/server/store/artifacts.go`, `internal/server/store/artifacts_test.go`, `internal/server/store/runs.go`, `internal/server/store/runs_test.go`, `internal/server/store/outbox.go`, `internal/server/store/outbox_test.go`.
- **Approach:**
  1. Migration per KTD5, header and comment style of `0005_executor.sql`, function style of `0002_agents.sql`.
  2. `store.Run` gains `RedeployOfRunID *int64` appended at the end of both `runCols` and `scanRun` (after `status_stale`), so a misplaced column fails as a type error rather than swapping the neighbouring nullable ids; `NewRun` and `CreateRun` gain it as `nullif($n, 0)`.
  3. Gated statements: mark an upload (gate, upload and artifact caps, then upsert the deletion mark, refusing when a row exists and returning its dispatch); commit per KTD4 (gate, lock the not-yet-due mark, insert, delete the mark only on insert), with the KTD6 follow-up classification; both scan `found`/`ok` like `SetRunVariables`.
  4. Reads: artifacts of a run (with pruned flag), one artifact of a run, the dispatch run's project and pins, the selectable-run predicate as a SQL fragment, `NewestSucceededRun` and a new `RunByBuildNumber` using it, resolve queries for `latest`/`latestFromBranch` with the result flags.
  5. Retention queries: prune candidates by run (paged), `admin_prune` call, due deletion marks, delete a mark.
  6. `StatusRuns` adds `AND r.redeploy_of_run_id IS NULL`.
- **Patterns to follow:** `jobGate` usage in `internal/server/store/runvars.go`; `conflict(one(err))` in `store/runs.go`; `PurgeCandidates` paging in `store/logs.go`.
- **Test scenarios:**
  - `UPDATE artifacts SET sha256 = …`, `DELETE FROM artifacts` and `TRUNCATE artifacts` all raise "artifacts are immutable".
  - `admin_prune` sets `pruned_at` once; a second call changes nothing; a direct update of `pruned_at` without the function raises; after `admin_prune` in a transaction that is rolled back, an update on the same pooled connection still raises.
  - The string `ci.artifact_prune` appears in no Go file and in no migration but `0006_artifacts.sql`.
  - A run with reason `Redeploy` and no `redeploy_of_run_id` (or the reverse) is refused by the check.
  - Commit inserts once; a second commit by the same dispatch with the same sha256 and size reports "already"; a different dispatch or a different sha256 conflicts.
  - Two overlapping commits from the same dispatch with the same sha256 both report success.
  - A commit repeated after the first one succeeded reports "already" and leaves no deletion mark.
  - A commit whose mark is due, or missing, and whose name no artifact holds, reports expired and leaves the key marked due now.
  - A presign for 5 GB gets a later due time than one for 1 MB.
  - `drop` and `Drop` in one run conflict.
  - The 101st upload of a dispatch and the 1,001st artifact of a run are refused.
  - Due marks skip a key that an unpruned artifact holds.
  - Covers AE1. Marking an upload for a committed name returns the committing dispatch id.
  - A gated statement with a wrong token, a finished dispatch or another agent finds nothing.
  - Covers AE14. The selectable predicate skips a fork pull request run, a redeploy run and an unfinished run.
  - `RunByBuildNumber` returns the newest selectable completed run with that number.
  - `StatusRuns` omits a redeploy run of the same commit.
  - Prune candidates exclude redeploy sources and the newest N selectable `Succeeded` runs; with N = 0 every old run is a candidate.
- **Verification:** store tests pass on PostgreSQL 16; the migration test counts the new file.

### U3. Agent artifact routes

- **Goal:** an agent running a dispatch can get upload and download URLs, commit uploads, and resolve download sources, within the project rule.
- **Requirements:** R4, R5, R13, R15, R16, R17, R23, R37, R42, R43, R48, R49, R50, R51; KTD3, KTD6, KTD7.
- **Dependencies:** U1, U2.
- **Files:** `internal/protocol/protocol.go`, `internal/server/api/artifacts.go`, `internal/server/api/artifacts_test.go`, `internal/server/api/agentapi.go`, `internal/server/api/server.go`, `internal/server/api/jobroutes_test.go`.
- **Approach:**
  1. Protocol request and answer types for presign (`op`, `artifact`, `size`, `runId`), commit (`sha256`, `size`, `properties`) and resolve (the download inputs, as names of the manifest); the PUT-conflict answer carries `committedBy`.
  2. A body-id `jobKey` variant; routes added to the agent table.
  3. Presign PUT validates the name (R8 rules shared with the agent through `protocol`), marks the upload, then presigns with the size.
  4. Commit: `Size` before the gated statement (404 there is the R48 expiry error, a mismatch is `400 size_mismatch`), then the gated commit; 201, 200 for "already", 409 otherwise.
  5. Resolve per the HTD sketch; presign GET applies KTD7's checks in the same order against the body's `runId`, so a caller with a job token that skips resolve meets the same rules.
  6. `api.Options` gains the store.
- **Patterns to follow:** `internal/server/api/jobroutes.go` handler shape and `jobError`; `refusalError` in `agentapi.go` for 409 mapping; `newJobFixture` in `jobroutes_test.go` (with a `RunID`).
- **Test scenarios:**
  - Presign PUT returns a URL whose upload the fake accepts with the signed size.
  - Covers AE1. Commit after upload answers 201; a repeated commit 200; a commit from a second dispatch of the run 409.
  - A commit whose object is one byte short answers `400 size_mismatch` and stores nothing.
  - A commit whose object is missing answers with the "upload expired before commit" error.
  - Each route with a wrong or revoked token answers 401 (added to `TestJobRoutesToken`).
  - Covers AE5. Resolve of an alias pinned to another project's run answers the cross-project refusal; presign GET for that run too.
  - Resolve `current` in a redeploy run returns the source run's artifacts; in a normal run, its own.
  - Resolve `specific` + `latest` skips pull request and redeploy runs; with `allowFailedBuilds` it can return a failed run.
  - Resolve with `tags` answers "run tags are not supported".
  - Resolve with `specificBuildWithTriggering` takes the pinned run of `definition`.
  - Presign GET of a pruned artifact answers 404.
  - Names `..`, `a/b`, `NUL.txt`, a 256-byte name and a name with a tab are refused with 400; `properties` over 16 KiB is refused.
  - A commit with a wrong token answers 401 and the fake store records no request.
  - A presign PUT whose body names another run's `runId` still uploads under the gated dispatch's run.
  - Covers AE19. A fork pull request run's resolve of another run, by alias or `pipelineId`, is refused; its `current` resolves to itself; a normal run's `pipelineId` naming a fork run is refused.
  - Covers AE20. In a redeploy run, resolve with `specific` + `latest` is refused; with an explicit `pipelineId` it succeeds.
  - A fork pull request run's presign GET naming release run 1180 is refused and the fake store issues no URL; a normal run's presign GET naming a fork run's artifact is refused.
  - In a redeploy run, a presign GET naming a run other than the source, a pinned resource run or an explicit `pipelineId` target follows the same rules as resolve.
- **Verification:** API tests pass with the fake store and the database.

### U4. Redeploy

- **Goal:** a release manager can redeploy a successful build, and the new run is the rewritten, linked run the requirements describe.
- **Requirements:** R18 to R22, R24 to R30, R38; KTD5, KTD7, KTD9; AE6 to AE10, AE13.
- **Dependencies:** U2.
- **Files:** `internal/server/runs/redeploy.go`, `internal/server/runs/redeploy_test.go`, `internal/server/runs/create.go`, `internal/server/runs/finished.go`, `internal/server/runs/finished_test.go`, `internal/server/api/runs.go`, `internal/server/api/runs_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`.
- **Approach:**
  1. `RewriteForRedeploy(*plan.Plan) (*plan.Plan, error)`: deep copy, keep deployment jobs, drop `checkout` steps on `self` in every hook, drop empty stages, intersect stage and job `dependsOn`; error when nothing remains.
  2. `Redeploy(ctx, db, mirrors, sealer, src, user)`: preconditions of R19 on a snapshot (plan version, result, pull request, redeploy link, at least one artifact across the source and its pinned resource runs, none pruned), rewrite, `EnsureCommit` for each alias the remaining checkouts name, then the transaction of KTD9 (run locks, recheck, `LockPipeline`, name, insert, audit).
  3. `Predefined` reads `RedeployOfRunID` for `Build.IsRedeploy`, `Build.RedeployOfBuildId` (empty otherwise), with `Reason` `Redeploy`.
  4. `finished.go` skips pipeline triggers for a redeploy run.
  5. REST route `POST /api/runs/{id}/redeploy` with `rbac.RunsRedeploy`; `toRun` sets `isRedeploy` and `redeployOfRunId`; the run detail adds `artifacts`.
- **Patterns to follow:** `queueRun` in `internal/server/api/runs.go` (git outside the transaction, `ErrHost` to 502); `runs.Create` for naming and insert; `cancelRun` for audit; the matrix row of `cancel`.
- **Test scenarios:**
  - Covers AE8. A Plan with `Build` (job with `checkout: self` and publish) and two deploy stages depending on it rewrites to two stages with empty `dependsOn` and no `checkout: self`.
  - Covers AE13. A stage with `Compile` and `Deploy` (`dependsOn: Compile`) keeps `Deploy` with empty `dependsOn`.
  - A deployment hook with `checkout: templates` keeps it; `on.failure` and `on.success` hooks lose `checkout: self` too.
  - A Plan without deployment jobs fails the rewrite; the route answers 409.
  - The rewrite does not modify the source Plan value.
  - Covers AE6. A Failed source answers 409 with the documented message.
  - Covers AE7. A redeploy source answers 409 naming its source.
  - A pull request source, a source with no artifacts anywhere, a source with a pruned artifact, a source whose pinned resource run is pruned each answer 409 with their rule.
  - A source that publishes nothing but downloads from a pinned pipeline resource redeploys, and its download fetches the pinned run's artifacts.
  - A redeploy and a normal run creation on the same pipeline at once both succeed.
  - Covers AE9. A template commit missing on the mirror and on the host answers 409; one missing on the mirror but present on the host is fetched and the redeploy succeeds.
  - A created redeploy copies resources, parameters, variables, branch and commit; has reason `Redeploy`, `redeployOfRunId`, a new build number from the name format, and a `run.redeploy` audit row with the caller.
  - A Developer gets 403, a caller without read on the project 404 (matrix row `yynnnh`).
  - `Predefined` of a redeploy run gives `Build.IsRedeploy=True` and the source id; of a normal run `False` and empty.
  - A redeploy run finishing `Succeeded` starts no pipeline-resource trigger.
  - Covers AE10. Recompute for the commit keeps the source run's state while a redeploy run of it fails.
- **Verification:** runs and api tests pass; the guard tests named above are the roadmap's "guard unit tests".

### U5. Scheduler

- **Goal:** deploy hooks download artifacts first, and a redeploy that deployed nothing does not report success.
- **Requirements:** R14, R27, R44; KTD8, KTD10; AE4, AE16.
- **Dependencies:** U2.
- **Files:** `internal/server/scheduler/message.go`, `internal/server/scheduler/message_test.go`, `internal/server/scheduler/decide.go`, `internal/server/scheduler/decide_test.go`, `internal/server/scheduler/reconcile.go`, `internal/server/scheduler/context.go`, `internal/server/scheduler/context_test.go`.
- **Approach:**
  1. In `jobMessage`, before adding a `deploy` hook's steps, prepend the KTD8 step when the hook has `AutoDownload`; numbering stays contiguous.
  2. Remove `Artifacts` from the stored message.
  3. In `decide`, the run-finish action of a run with `Reason == "Redeploy"` whose deployment job instances are all skipped (or none exist) carries `Failed` and the R44 message; `reconcile.go` writes it as a run diagnostic before finishing.
  4. In `context.go`, a redeploy run's status function naming a missing dependency evaluates as a dependency with result `''`.
- **Patterns to follow:** `TestDeploymentMessage` for the hook-order assertion; `store.AddRunDiagnostic` for the issue text.
- **Test scenarios:**
  - A deployment with `preDeploy` and a `deploy` hook with `AutoDownload` yields steps `1 preDeploy`, `2 deploy Download artifacts (autoDownload)`, `3 deploy <first step>`.
  - A `deploy` hook without `AutoDownload` gets no extra step.
  - The stored message has no `artifacts` key.
  - Covers AE16. A redeploy run whose only deploy stage was skipped ends `Failed` with the issue; a normal run with the same shape ends as today.
  - A redeploy whose deploy stage condition is `succeeded('Build')` ends `Failed` with the R44 issue, not a condition error.
- **Verification:** scheduler tests pass, including the existing message golden updated for the removed key.

### U6. Pipeline resource version

- **Goal:** a pipeline resource with `version` pins the run it names, rule-based pins skip pull request and redeploy runs, and cross-project resources warn.
- **Requirements:** R35, R36, R37, R43, R47; KTD16; AE12, AE14.
- **Dependencies:** U2.
- **Files:** `internal/server/runs/create.go`, `internal/server/runs/create_test.go`.
- **Approach:**
  1. In `finish`, `version` set and no `tags`: look up by build number; none is an error diagnostic naming alias and version.
  2. `tags` set: keep pinning nothing, with a shortcut comment for TD-58 replacing the TD-43 one.
  3. A resource whose project differs from the run's adds the R47 warning.
- **Patterns to follow:** the existing pipeline-resource switch and diagnostics in `finish`.
- **Test scenarios:**
  - Covers AE12. `version: 20261020.1` pins that run; an unknown version fails the compile with the diagnostic.
  - `version` matching only a redeploy run or a running run fails the compile.
  - `version` plus `tags` pins nothing.
  - Covers AE14. Without `version`, a newer fork pull request run and a newer redeploy run are skipped.
  - A resource on another project compiles with the warning.
- **Verification:** runs tests pass.

### U7. Retention and serve wiring

- **Goal:** storage keeps what a rollback needs and loses uncommitted uploads and expired artifacts on its own.
- **Requirements:** R31 to R34; KTD4, KTD13, KTD14; AE11.
- **Dependencies:** U1, U2.
- **Files:** `internal/server/retention/artifacts.go`, `internal/server/retention/artifacts_test.go`, `internal/server/cli/serve.go`, `internal/server/cli/serve_test.go`.
- **Approach:**
  1. `ArtifactPruner{db, store, log, Options{Days, Keep, Tick}}` with `Run` (pass at once, then each tick) and `Pass` (prune when days > 0, then sweep).
  2. Prune per run in its own transaction: lock the run, recheck it is not a redeploy source, `admin_prune` its artifacts, upsert deletion marks due now.
  3. Sweep pages due marks: delete object, then delete mark; an error logs and leaves the mark.
  4. `serve.go` builds the S3 store (or the injected test store), passes it to `api.Options` and starts the pruner in the leader term.
- **Patterns to follow:** `internal/server/retention/retention.go` (`Purger`), `term.Go` in `serve.go`, the `gitCA`/`hostClient` injection variables.
- **Test scenarios:**
  - Covers AE11. With keep 2 and four old `Succeeded` build runs, the oldest a redeploy source, only the second-oldest is pruned and its object deleted.
  - Days 0 prunes nothing, and the sweep still deletes an expired uncommitted upload.
  - A committed upload's object is never deleted by the sweep.
  - A delete that fails leaves the mark; the next pass deletes it.
  - A redeploy created after the candidate query but before the run's prune transaction keeps the run's artifacts.
  - A run pinned as a pipeline resource by an unfinished run, by a run of the keep set, or by a redeploy source is not pruned.
  - A commit racing the sweep of its own key ends either committed with the object present, or expired with the object gone.
  - A mark due less than 5 minutes ago is not swept.
- **Verification:** retention tests pass with the fake store and the database; `startServe` tests start with the injected store.

### U8. Agent client and publish

- **Goal:** an agent publishes a folder or file as an artifact the server records.
- **Requirements:** R2, R3, R5, R7, R8, R45, R46, R48; KTD3, KTD11, KTD12; AE17.
- **Dependencies:** U3.
- **Files:** `internal/agent/client.go`, `internal/agent/client_test.go`, `internal/agent/executor/report.go`, `internal/agent/executor/report_test.go`, `internal/agent/executor/artifacts.go`, `internal/agent/executor/archive.go`, `internal/agent/executor/artifacts_test.go`, `internal/agent/executor/archive_test.go`, `internal/agent/executor/executor.go`.
- **Approach:**
  1. `Client` gains `Presign`, `Commit` and `Resolve` posting to `/artifacts/*` with the job token; `ReportClient` grows them; `fakeReports` implements them against the fake store.
  2. `archive.go`: pack (sorted walk, link rule of R45, mode rule of KTD12, hash while writing) and the checks shared with download.
  3. `runArtifactPublish`: inputs and defaults from the manifest, name rule (shared with the server), empty name per R7, pack to `_temp`, size check, presign with size (a 409 naming this dispatch is success, R5), PUT with explicit `ContentLength` and retries per R48, commit, delete the temp file in every path.
  4. Register `ArtifactPublish@1`; add the `setOutput` helper used by U9.
- **Patterns to follow:** `jobReporter.post` retry classification; `runCommandLine` registration in `tasks.go`; `fakeTask` and `runJob` helpers in `executor_test.go`.
- **Test scenarios:**
  - A folder with nested files and an executable publishes; the fake holds an archive whose entries and modes match, and the commit carries its sha256 and size.
  - A single file publishes as a one-entry archive.
  - An empty folder publishes a valid archive.
  - A missing `targetPath` fails the step with the path in the message.
  - Names `..` and `a:b` fail before any upload.
  - A link to `/etc/passwd` and a link to `../x` fail naming the link; a link to a sibling file inside the tree publishes.
  - Covers AE17. A presign answering 409 with this dispatch's id succeeds and logs "already published by this job"; with another dispatch's id it fails.
  - A PUT answered 503 once is retried and succeeds; the request had `ContentLength` set.
  - A canceled step stops the upload and leaves no file in `_temp`.
  - An empty `artifact` gets `<job>_<dispatchId>_<seq>`.
  - A PUT that fails leaves no `X-Amz-Signature` or `X-Amz-Credential` in the step log, the issues or the agent log.
  - The PUT carries no `Authorization` or `X-Job-Token` header, and a `307` answer is not followed.
  - A setuid file publishes with permission bits only.
- **Verification:** executor and client tests pass on Linux; the cross build passes for Windows.

### U9. Agent download

- **Goal:** an agent downloads and extracts exactly the published bytes into the documented folders.
- **Requirements:** R9 to R16, R40, R41, R42, R45, R46, R48, R50; KTD11, KTD12; AE2, AE3, AE4, AE15, AE18.
- **Dependencies:** U8.
- **Files:** `internal/agent/executor/artifacts.go`, `internal/agent/executor/archive.go`, `internal/agent/executor/artifacts_test.go`, `internal/agent/executor/archive_test.go`, `internal/agent/executor/message.go`.
- **Approach:**
  1. Decode `autoDownload` on the message step.
  2. `runArtifactDownload`: inputs and manifest defaults; resolve; for each artifact: presign GET, GET to `_temp` while hashing with retries per R48, compare, scan entries, compute the destination (R12, R40), empty it when it is the artifact's own folder (R41), extract the entries `itemPattern` keeps, delete the temp file.
  3. Zero artifacts: success when `autoDownload`, else the R13 failure. Pattern keeping no file: warning.
  4. Outputs `BuildNumber` and `runId` through `setOutput`.
  5. Windows: a link entry fails naming it (R45).
- **Patterns to follow:** U8's runner; `emptyDir` in `executor.go` for clearing a folder.
- **Test scenarios:**
  - Covers AE2. A download whose object bytes were replaced in the fake fails and writes nothing.
  - Covers AE3. Archives with `../../etc/x`, an absolute path and a link to `/` each fail with no file written.
  - Covers AE15. A folder holding `new.dll` from an older extraction holds exactly the archive's files after a download.
  - Covers AE18. An artifact named `s` with the default `targetPath` fails; the sources folder is untouched.
  - `targetPath` plus `artifactName` writes files directly into `targetPath`; `targetPath` without `artifactName` puts each artifact in its own subfolder; in both cases files already there stay.
  - An alias download lands in `<workspace>/<alias>/<artifact>`.
  - `itemPattern` `**/*.dll` plus `!**/test/**` keeps only the non-test dlls; a pattern matching nothing warns and succeeds.
  - Covers AE4. An auto download with no artifacts succeeds; an explicit one without `artifactName` and no artifacts fails.
  - The step sets `BuildNumber` and `runId` to the source run's id.
  - A GET answered 500 once is retried with a fresh URL.
  - Archives holding a hard link, a device, `..\x`, `C:x` or `x:stream` fail with no file written (the backslash cases also run natively on Windows).
  - An artifact folder that is a symlink to a folder outside the workspace is refused; the outside folder keeps its files.
  - With `targetPath` and `artifactName` set and an existing link `targetPath/x -> /etc`, an entry `x/passwd` fails without writing outside.
  - An archive that expands past the size cap or the entry cap stops with the cap named.
  - A setuid entry extracts with permission bits only.
- **Verification:** executor tests pass on Linux and natively on Windows (the cross-compiled test binary under `bin/wintest/`).

### U10. Redeploy acceptance

- **Goal:** prove the roadmap Accept-when end to end.
- **Requirements:** Success Criteria; F1 to F3; AE8, AE9.
- **Dependencies:** U4, U5, U7, U9.
- **Files:** `internal/server/cli/artifacts_e2e_test.go`.
- **Approach:** a pipeline whose build stage writes a file holding the commit SHA and publishes it as `drop`, and whose deploy stage (deployment job, environment without resources) prints the sha256 of the downloaded file and checks out a template repository. Run it three times on three commits (N-2, N-1, N); redeploy N-2; wait for success. Use `pipelines-tests3` when `CI_TEST_S3_ENDPOINT` is set, else the fake.
- **Patterns to follow:** `TestExecutorAcceptance` in `internal/server/cli/executor_e2e_test.go` (server, agent, git host, waiting).
- **Test scenarios:**
  - Covers F3. The redeploy run's timeline has no build stage and no `checkout: self`.
  - The redeploy's download step log names run N-2, and the printed sha256 equals run N-2's recorded `drop` sha256, which differs from N-1's and N's.
  - The template checkout used N-2's pinned template commit after the template branch moved.
  - `GET /api/runs/{redeploy}` shows `isRedeploy` true and `redeployOfRunId` N-2's id.
- **Verification:** the acceptance passes with the database and the S3 container.

### U11. Documentation

- **Goal:** the docs describe what M9 built and close the open items it settled.
- **Requirements:** R39; every open item listed in Approach step 2.
- **Dependencies:** U10.
- **Files:** `docs/artifacts-and-redeploy.md`, `docs/adr/0003-presigned-object-storage-urls.md`, `docs/adr/0005-redeploy-guard-plan-rewrite.md`, `docs/adr/0017-artifact-records-resolve-and-redeploy-runs.md`, `docs/tasks/ArtifactPublish.md`, `docs/tasks/ArtifactDownload.md`, `docs/api/agent-protocol.md`, `docs/api/rest.md`, `docs/yaml-reference.md`, `docs/variables.md`, `docs/expressions.md`, `docs/configuration.md`, `docs/security.md`, `docs/rbac.md`, `docs/architecture.md`, `docs/roadmap.md`, `docs/tech-debt.md`, `docs/runbooks/redeploy-previous-build.md`, `deploy/docker-compose.yml`, `README.md`.
- **Approach:**
  1. Status lines: implemented in M9 where they said "Not implemented yet".
  2. Settle each TBD in place (URL lifetime, N and X with their settings, spooling, auto-name format, `properties` storage, `version` meaning, cross-project rule, redeploy build number, `SucceededWithIssues`, request body, removed-stage outputs, counters on redeploy, `Build.RedeployOfBuildId` in a normal run, O3).
  3. Key layout with the dispatch id; `artifacts[]` removed; the resolve route and the presign `size`.
  4. Publish-name advice for matrix and deployment publishers (unique names); per-artifact atomicity; links and Windows; the security note that a redeploy's job token still opens the proxy for the copied `self` commit; on a redeploy `Build.BuildId` and `Build.BuildNumber` are the new run's, so steps that name the deployed build use `Build.RedeployOfBuildId` or take the identity from the artifact; a versioned bucket needs a lifecycle rule expiring noncurrent versions and delete markers.
  5. `docs/rbac.md` `run.redeploy` audit name stays; the permission is `runs.redeploy`.
  6. Tech debt: TD-04, TD-20, TD-43 resolved; TD-57 (cross-project grant) and TD-58 (run tags) added with their shortcut comments.
  7. Compose: `CI_S3_PUBLIC_ENDPOINT` and the SeaweedFS identity.
- **Test expectation:** none -- documentation; the brand-word lint and the link checks in `make lint` cover it.
- **Verification:** no "TBD (M9)" remains in the docs; `make lint` passes.

---

## Verification Contract

| Gate | Command (through `MSYS_NO_PATHCONV=1 scripts/dev.sh …`) | Applies to |
|---|---|---|
| Format | `gofmt -l .` prints nothing | all units |
| Modules | `go mod tidy -diff` prints nothing | U1 |
| Vet | `go vet ./...` and `GOOS=windows go vet ./...` | all units |
| Lint | `make lint` (staticcheck, brand words, license and NOTICE) | all units |
| Tests | `go test ./...` with `pipelines-testdb` and `pipelines-tests3` running (`CI_REQUIRE_DB=1`, `CI_REQUIRE_S3=1`) | all units |
| Race | `go test -race` on `internal/server/api`, `store`, `scheduler`, `runs`, `retention`, `internal/agent/executor` | U2 to U9 |
| Cross | `make cross` | U8, U9 |
| Windows | the executor test binary cross-compiled to `bin/wintest/` and run natively | U9 |
| Acceptance | `TestRedeployAcceptance` (U10) | U10 |

---

## Definition of Done

- Every unit's test scenarios exist and pass, and every gate above is green.
- The roadmap Accept-when holds: the guard tests in U4 pass and U10 proves the N-2 sha256.
- No "TBD (M9)" or "Not implemented yet" remains for artifacts or redeploy in the docs; ADR 0017 is marked implemented.
- Each shortcut has a `shortcut: … (TD-nn)` comment and a `docs/tech-debt.md` row.
- No dead or experimental code from abandoned approaches remains in the diff.
- `ce-simplify-code` and `ce-code-review` ran and their accepted findings are applied; then M9 is committed and pushed to `origin main`.
