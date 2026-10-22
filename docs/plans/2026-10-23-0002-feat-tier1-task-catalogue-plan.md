---
title: Tier 1 Task Catalogue - Plan
type: feat
date: 2026-10-23
topic: tier1-task-catalogue
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Tier 1 Task Catalogue - Plan

## Goal Capsule

- **Objective:** A pipeline can copy, delete, pack and unpack files, write variables into config files, cache a package folder, build and push container images, run compose applications, call an HTTP endpoint from an agent or from the server, and deploy to a local IIS site, using only the tasks the platform ships. Each of the 20 Tier 1 tasks runs where its page says it runs, and a step that names a missing or wrong input fails at compile time, not halfway through a run.
- **Product authority:** docs/roadmap.md "M12: Tier 1 task catalogue" (items 1 to 3 and its Accept-when), then each task's page under docs/tasks/ and its manifest under internal/server/tasks/manifests/, then docs/security.md and docs/api/agent-protocol.md. The user directed this run to go ahead without questions and to cut anything the roadmap's M12 items and Accept-when do not justify, with the least new code. Every TBD those pages leave open is settled here, each with its source. The web UI (M14), plugin tasks and `CI_SECRET_<NAME>` (post-v1), cloud provider adapters (backlog), and a Windows end-to-end runner (TD-13, H1) are not active scope.
- **Execution profile:** Work happens on `main`. Build and test only through `MSYS_NO_PATHCONV=1 scripts/dev.sh ...` in the `golang:1.27` container, with the `pipelines-testdb` (PostgreSQL 16) and `pipelines-tests3` (SeaweedFS) test containers on network `pipelines-dev`, using tmpfs and no host mount. Any Docker volume or data folder lives under `bin/` in the repo. Go dependencies stay within docs/architecture.md section 4; M12 needs nothing beyond the standard library and what is already in go.mod. Every shortcut gets a `// shortcut: <limit>, <when to upgrade> (TD-nn)` comment and a docs/tech-debt.md row; the next free number is TD-69. Third-party CI product names appear only in docs/migration/ and internal/server/gitprovider/kinds.go. Once M12 is complete, commit it and push to `origin main` (user-directed).
- **Means:** native agent runners per task family, connections delivered at claim like M11 secrets, cache entries as rows over object storage, and a leader worker for server HTTP calls (KTD1 to KTD13, [ADR 0020](../adr/0020-tier1-tasks-connections-cache-and-server-http.md)).
- **Stop conditions:** a gate in the Verification Contract fails and cannot be fixed inside this plan's scope; or a task needs a Go dependency outside docs/architecture.md section 4; or a test finds a connection credential in plain text in any stored row.
- **Open blockers:** none.

---

## Product Contract

### Summary

The agent gains native runners for FileCopy, FileDelete, FileArchive, FileExtract, ConfigTransform, PipelineCache, ContainerImage, ComposeServices, HttpRequest, IISSiteDeploy and IISSiteManage. `HttpRequest@1` also runs in `pool: server` jobs. The compiler enforces each manifest's conditional inputs (TD-35) and adds each task's demands to its job (TD-56). Jobs that name a registry or generic connection receive its resolved details when an agent claims them, the same way secrets arrive since M11.

### Problem Frame

Since M8 the agent runs the script tasks, and since M9 to M11 the artifact and secure-file tasks. The other eleven Tier 1 tasks have manifests and pages, so the compiler accepts them, but the agent answers "is not available on this agent" and a `pool: server` job that reaches `HttpRequest@1` fails with "runs in pool: server from milestone M12". Pipelines have to fall back to shell scripts for copying files, editing configs and calling docker, which loses the cross-platform behaviour, the masking of registry passwords and the compile-time checks the catalogue promises. The job message's `connections` field has been empty since M7, so no task can log in to a registry or call an authenticated endpoint. Conditional inputs such as `serviceName` for "Run a specific service" are recorded but not checked, so a missing one fails mid-run (TD-35), and a script task can land on an agent that lacks its interpreter (TD-56).

### Key Decisions

- **Every task stays a thin, native runner over what the platform or the host already has.** File and archive tasks use the standard library; ContainerImage and ComposeServices drive the `docker` and `docker compose` CLIs; the IIS tasks drive `appcmd.exe`. No task embeds a docker client, a Web Deploy engine or an IIS COM binding. Governs R1, R13, R16, R22.
- **Inputs a v1 runner cannot honour are compile errors, not silent no-ops.** This follows the pattern FileArchive's `7z` and `wim` already use (`unsupported` and `unsupportedValues` in the manifest). It covers `waitForCompletion: 'true'`, the cloud connection inputs, IISSiteDeploy's Web Deploy inputs and FileExtract's `pathToSevenZipTool`. Governs R6, R18, R22, R23.
- **Connections reach a job the way secrets do.** The server resolves the registry and generic connections a job's steps name when an agent claims the job, adds them only to the claim's answer, masks their credentials on both sides, and sends none to a fork run. This reuses the M11 claim path and keeps credentials out of the stored message. Governs R25 to R27.
- **The server never holds a scheduler transaction open across an HTTP call.** The scheduler hands a `pool: server` HttpRequest step to a worker on the leader and reads the stored result on a later reconcile, the same look-again model Wait@1 uses. Governs R20.
- **A server-side request goes only to an admin-registered connection.** In `pool: server`, a request's base URL must come from a generic connection, so pipeline authors cannot point the server at an internal address of their choosing. The `url` input stays available on agents. Governs R19.
- **`xdt:Import` is always refused, and `CI_ALLOW_UNSAFE_XDT` is dropped.** The Go engine cannot load external transform code, so there is nothing for the setting to unlock. Governs R10.
- **Cache entries live in object storage with a row per entry, kept 7 days from their save.** The object store has no list call, and the restore-key prefix search needs one; a row per entry answers the search and the retention sweep. Governs R12, R14.

---

### Requirements

**File tasks**

- R1. FileCopy@1, FileDelete@1, FileArchive@1 and FileExtract@1 run natively on Linux and Windows agents with every input their pages list, with no external tool.
- R2. Their `Contents` and `archiveFilePatterns` inputs take minimatch-style patterns: `**` for any folders, `*` and `?` within a name, `[]` for a literal glob character, and a line starting with `!` that removes earlier matches. Lines apply in order.
- R3. FileCopy with `flattenFolders: true` treats two files with one name like any existing target: with `OverWrite: false` the later file is skipped and logged, with `OverWrite: true` the later file wins.
- R4. FileDelete succeeds and logs a line when nothing matches, and fails when a matched item cannot be deleted, without retrying.
- R5. FileArchive writes zip, tar and gzip-compressed tar archives, and appends to an existing zip or uncompressed tar when `replaceExistingArchive` is `false`.
- R6. FileExtract reads zip, tar and gzip-compressed tar, decides the format from the file's header, fails when no archive matches, skips and logs an existing file when `overwriteExistingFiles` is `false`, and fails on an entry whose path leaves `destinationFolder`. Setting `pathToSevenZipTool` is a compile error.

**ConfigTransform**

- R7. ConfigTransform@1 substitutes variables into the listed JSON and XML files: a dotted variable name replaces that JSON key's value, and an XML key in `appSettings`, `applicationSettings`, `connectionStrings` or `parameters.xml` takes the variable of the same name. New keys are never added.
- R8. Predefined variables (names under `Agent.`, `Build.`, `System.`, `Pipeline.`, `Environment.`, `Strategy.`, `Resources.` and `Task.`) are never substituted; secret variables are, and no file content reaches the log.
- R9. A `folderPath` wildcard may match several folders or zips, and each is processed; a zip is extracted and transformed, and written back to its path with its entry order kept only when a file in it changed.
- R10. The XDT engine supports the Transform and Locator operations on the page, with XPath limited to a documented subset; a transform that uses `xdt:Import` or XPath outside that subset fails the task naming the construct.
- R11. An XDT rule `-transform <pattern> -xml <pattern>` pairs each transform file `<name>.<x>.config` with `<name>.config` in the same folder, and writes to `-result` when given, else over the config.

**PipelineCache**

- R12. PipelineCache@1 restores the newest entry for its key from the pipeline's branch scope, then its default branch, then each `restoreKeys` prefix in the same scope order, through presigned URLs, and sets `cacheHitVar` to `true`, `inexact` or `false`.
- R13. After every earlier step of the job succeeded, and only when there was no exact hit, a post-job step archives `path` and saves it under the key in the current branch scope. The first save of a key wins; a later one is skipped.
- R14. A cache entry is removed 7 days after it was saved.
- R14a. A fork run's PipelineCache step makes no cache request: it sets `cacheHitVar` to `false` and saves nothing, so a fork can neither read what trusted runs cached nor plant an entry they restore. The server refuses a fork's restore and save. An object store failure counts as a miss on restore and a logged warning on save; neither fails the job.

**Container tasks**

- R15. ContainerImage@1 runs its seven commands through the `docker` CLI. A registry connection's login is written into a per-job docker config that no credential helper reads, and the login state of a job never reaches another job on the agent or the host's credential store.
- R16. ComposeServices@1 runs its eight actions through `docker compose`, or the binary `dockerComposePath` names, with a registry connection's login when `containerregistrytype` is `Container Registry`.
- R17. Both tasks write the docker output to a file named by their output variable, and send output lines through the job's masker. `addPipelineData` adds OCI labels for the source repository, the commit, the build number and the pipeline name.
- R18. Setting `cloudConnection`, `cloudServiceConnection` or `cloudContainerRegistry` is a compile error until cloud provider adapters exist.

**HttpRequest**

- R19. HttpRequest@1 runs on agents and in `pool: server` jobs. On an agent the base URL comes from a generic connection or from `url`, never both; in `pool: server` it comes only from a generic connection, and `url` is a compile error there. A request built from a connection must keep the connection URL's scheme, host and port after `urlSuffix` is joined, or the step fails. A generic connection's token is sent as a Bearer token, and its username and password as Basic auth.
- R19a. A `pool: server` HttpRequest step whose inputs hold a secret variable fails, naming the variable and pointing to the generic connection for credentials.
- R20. A `pool: server` request leaves from the leader outside any scheduler transaction, honours `timeoutSeconds`, `retries` and `retryIntervalSeconds` (default 10), reads at most 1 MiB of the response, and does not follow redirects. A cancel or timeout of the job wins over a result that arrives later.
- R21. Success needs a status in `expectedStatus` (codes and `NNN-NNN` ranges, comma-separated), else any `2xx`, and then a true `successCriteria`, where `root` is the parsed JSON body or, for any other body, the body text. `retries` covers transport errors, timeouts, a status miss and a false criteria; a `successCriteria` that does not parse is a compile error. On an agent the task sets `statusCode` and logs up to the first 4 KiB of the response body through the masker; in `pool: server` the status and that excerpt, masked, go into the step's record message.
- R22. `waitForCompletion: 'true'` is a compile error in v1.

**IIS tasks**

- R23. IISSiteDeploy@1 deploys a zip or folder into a local IIS site or application with `appcmd`: an optional zip backup (`backupPath` unset takes none, `retainBackups` default 5), `app_offline.htm`, app pool stop (waiting up to 60 s), a file sync, the ConfigTransform engine, and app pool start. `SetParametersFile` and `AdditionalArguments` are compile errors. A missing site or application fails the task before anything changes.
- R24. IISSiteManage@1 creates, updates, starts, stops and recycles sites, applications, virtual directories and app pools with `appcmd`, restores a site from an IISSiteDeploy backup (from a folder: the newest zip), installs IIS when `EnableIIS` is set, and runs `AppCmdCommands` after the main action. Listed bindings replace the site's bindings; other settings the inputs do not mention stay as they are.

**Connections in a job**

- R25. A job whose steps name a registry or generic connection, literally or through a variable known when the job is dispatched, receives that connection's kind, URL and auth in its claim answer only; the stored job message never holds the auth. The claim delivers only a connection of the kind the input expects.
- R26. Both masking passes mask a delivered connection's password, token, and the base64 of `username:password`.
- R27. A fork run's job, on an agent or in `pool: server`, receives no connection, and a step that needs one fails with an issue naming the connection. For any other run, a named connection that is gone by claim time fails the dispatch with an issue naming it, as a missing secret does.

**Compiler**

- R28. The compiler enforces each manifest's `requiredWhen` condition when the inputs it reads are literal values, treats an empty value as unset, and reports a missing input with the condition that requires it. Every pipeline under docs/ and examples/ still compiles.
- R29. Each task's manifest demands join every job dispatch that an agent pool routes: `bash` for BashScript, `docker` for ContainerImage and ComposeServices, and `Agent.OS -equals Windows` for the IIS tasks. A dispatch pinned to one deployment target or hook agent gets none, so a wrong target still fails at the step instead of waiting.

**Acceptance**

- R30. Every task has unit tests. The IIS tasks test their `appcmd` command lines on every platform, and run against a temporary site under a `windows`-tagged test that skips with a reason when `appcmd` is missing or the test process is not elevated.
- R31. Each task's page and manifest match what ships: the "Not implemented yet" status line goes, and every TBD this plan settles is replaced by its decision.

---

### Acceptance Examples

- AE1. **Covers R2.** Given `Contents` lines `**` then `!**/*.map`, when FileCopy runs over `app.js` and `app.js.map`, then only `app.js` is copied.
- AE2. **Covers R6.** Given a zip with an entry `../../etc/passwd`, when FileExtract reaches it, then the task fails naming the entry and writes nothing outside `destinationFolder`.
- AE3. **Covers R12, R13.** Given a branch `feature/x` with no entry and the default branch holding key `npm|linux|abc`, when a job on `feature/x` restores that key, then `cacheHitVar` is `true`; when the job succeeds, nothing is saved, because the hit was exact.
- AE4. **Covers R13.** Given a restore that missed, when a later step of the job fails, then no entry is saved.
- AE5. **Covers R19.** Given a `pool: server` job with `HttpRequest@1` and `url: http://169.254.169.254/`, when the pipeline compiles, then compilation fails naming `url`.
- AE6. **Covers R21.** Given `expectedStatus: 200,204-206` and a `205` answer with body `ok`, when `successCriteria` is `eq(root, 'ok')`, then the step succeeds and `statusCode` is `205`.
- AE7. **Covers R25, R27.** Given a ContainerImage step with `containerRegistry: acr`, when a fork run's job is claimed, then the claim answer has no connections and the step fails naming `acr`.
- AE10. **Covers R19.** Given a generic connection `https://api.example.com` and `urlSuffix: '@169.254.169.254/'`, when the step runs, then it fails before sending, naming the host change.
- AE8. **Covers R28.** Given ComposeServices with `action: Run a specific service` and no `serviceName`, when the pipeline compiles, then it fails with "task 'ComposeServices' needs input 'serviceName' when action = Run a specific service"; given `action: $(act)`, it compiles.
- AE9. **Covers R10.** Given a transform file with `xdt:Import`, when ConfigTransform applies it, then the task fails naming `xdt:Import`.

---

### Scope Boundaries

- `waitForCompletion: 'true'` and its callback endpoint and single-use token (deferred, TD row).
- Web Deploy (`SetParametersFile`, `AdditionalArguments`) for IISSiteDeploy (deferred, TD row).
- Full XPath in XDT locators (deferred, TD row; R10 names the subset).
- Cloud provider adapters for `connection:cloud` inputs (backlog, R18).
- Plugin tasks, plugin import and `CI_SECRET_<NAME>` (post-v1).
- A Windows end-to-end runner with a test IIS site (TD-13, H1); M12 delivers the unit-level Windows tests only.
- Checksums and the location of the agent's externals folder (docs/agents.md, `CI_EXTERNALS_DIR`): they do not block any Tier 1 task and stay with the M15 docs reconciliation.
- A connection named through a variable that only the agent knows at run time: such a step fails naming the input (R25).
- Outputs of a `pool: server` HttpRequest step for later jobs, and secret variables in its inputs (R19a, R21; TD rows).
- A purge route for a bad cache entry; until it exists, change the key (TD row).
- Automatic demands that depend on input values, such as `pwsh` for PowerShellScript; manifests list only unconditional demands.

### Dependencies / Assumptions

- Agents that run ContainerImage or ComposeServices have the docker CLI, the Compose v2 plugin and a reachable engine; the tasks do not install them.
- IIS agents run the agent with rights to manage IIS; `EnableIIS` needs local admin.
- The `docker compose config --resolve-image-digests` flag of Compose v2 serves "Lock services" and "Write service image digests".

### Sources / Research

- Task pages docs/tasks/FileCopy.md, FileDelete.md, FileArchive.md, FileExtract.md, ConfigTransform.md, PipelineCache.md, ContainerImage.md, ComposeServices.md, HttpRequest.md, IISSiteDeploy.md, IISSiteManage.md, and their manifests under internal/server/tasks/manifests/.
- Runner contract internal/agent/executor/executor.go (taskRunners, stepRun) and internal/agent/executor/tasks.go; server steps internal/server/servertasks/servertasks.go and internal/server/scheduler/server.go.
- Input checks internal/server/tasks/inputs.go (`CheckInputs`, TD-35 shortcut) and connection checks internal/server/compiler/compiler.go, internal/server/runs/resolver.go.
- Claim-time delivery internal/server/dispatcher/claim.go (`addSecrets`, M11) and connection auth shapes internal/server/gitprovider/kinds.go (`Auth`, registry and generic).
- Archive and glob code internal/agent/executor/archive.go (`packArchive`, `checkEntry`, `itemPattern`); object store internal/server/objects/objects.go.
- docs/tech-debt.md TD-13, TD-24, TD-35, TD-56; docs/configuration.md `CI_ALLOW_UNSAFE_XDT`; docs/api/agent-protocol.md `connections`.

---

## Planning Contract

### Key Technical Decisions

- KTD1. **One runner file per task family, with pure builders.** Runners live in `internal/agent/executor` (`files.go`, `archivetask.go`, `configxform.go`, `cache.go`, `docker.go`, `httprequest.go`, `iis.go`), registered in the `init` of `tasks.go`. Every command line (docker, compose, appcmd) comes from a pure function that unit tests check on Linux. Governs R1, R15, R16, R23, R24, R30.
- KTD2. **A new ordered glob matcher; the artifact matcher stays.** `glob.go` applies pattern lines in order (a `!` line removes earlier matches, R2). It turns `\` into `/` before matching, so the Windows-style defaults (`**\*.Release.config`, `$(System.DefaultWorkingDirectory)\**\*.zip`) work. It splits a leading absolute or UNC prefix off the pattern, matches without case on Windows, includes dot files except where FileDelete's `RemoveDotFiles` is false, and returns results sorted by relative path so "later file" in R3 is deterministic. `itemPattern` keeps its M9 meaning. Matches are collected before any write, so a target inside the source is never copied again. Folder links are not followed, file links copy as content, FileDelete removes a link and never its target, and read-only bits are cleared before an overwrite or delete.
- KTD3. **Archives use the standard library, are rewritten rather than appended, and are judged by their bytes.** Zip uses `archive/zip`. Appending writes a temp file (old entries through `Writer.Copy`, then new ones) and renames it over the original; uncompressed tar appends the same way. FileExtract reads the header magic (zip `PK\x03\x04` or `PK\x05\x06`, gzip `1f 8b`, `ustar` at offset 257). Zip entry names have `\` turned into `/` and then pass the same local-path test as `checkEntry`. Symlink entries are refused on Windows. Bytes are counted as read against `protocol.MaxExpandedBytes` and `MaxArchiveEntries`. `overwriteExistingFiles: false` opens with `O_EXCL` and skips an existing file with a log line. `cleanDestinationFolder` and `CleanTargetFolder` refuse a drive or share root, `Pipeline.Workspace` and `Build.SourcesDirectory`. Governs R5, R6.
- KTD4. **XDT runs on a small order-preserving DOM with an XPath subset.** The DOM keeps element order, comments, processing instructions and whitespace text. Replace and Remove act on the first match; RemoveAll and SetAttributes act on all. A Replace, Remove or SetAttributes with no match logs a warning, as the reference engine does. `Condition()` appends its predicate to the element's own path; `XPath()`, `InsertBefore()` and `InsertAfter()` take an absolute path. The subset is child steps (`name`, `*`, `.`, `..`) with predicates `[@a='v']`, `[@a]` and `[n]` joined by `and` or `or`. Anything else, and `xdt:Import`, fails the task naming it. JSON and XML files keep a UTF-8 BOM and CRLF line endings. JSON substitution replaces each matched value at its byte span, found by walking the file with `json.Decoder` tokens and `InputOffset`, so key order, indentation and every other value stay byte-identical. A zip is written back only when a file in it changed, through a temp file and a rename. Governs R7 to R11 (TD-71).
- KTD5. **Connection refs follow the secret-ref path.** The scheduler records connection names after expanding inputs with the job's dispatch-time variables, skipping a value that still holds `$(` or a secret marker, into `dispatches.connection_refs` as `{name: kind}`. `store.Claim` returns them only when `fork_environments IS NULL`, and the claim's early return checks both kinds of ref. `addConnections` reads each connection by name with a matching `kind`, refuses a git kind, and opens its auth with `gitprovider.OpenAuth`. It fails the dispatch with the new server-only issue code `ConnectionMissing` when one is gone. The agent seeds its masker with each password, token and `base64(username:password)`, and `Server.masker` adds the same from the dispatch's refs. Governs R25 to R27.
- KTD6. **Caches are rows plus objects under their own prefix.** Migration `0009_tasks.sql` adds `cache_entries` and `dispatches.connection_refs`. Object keys are `cache/<pipelineId>/<sha256(scope|key)>/<dispatchId>.tar.gz`. The scope is the run's stored `source_branch`, so a pull request run saves into `refs/pull/<n>/head`; the fallback scope is `refs/heads/` plus the pipeline's `default_branch`. A fork run's step makes no cache request (R14a), and the routes refuse a fork. `/cache/restore`, `/cache/save` and `/cache/commit` copy the artifact route pattern. Save marks the object in `object_deletions` as `MarkUpload` does; commit checks that `Store.Size` equals the declared size before `INSERT … ON CONFLICT DO NOTHING`; an entry is capped at 5 GiB like an artifact. `SweepDeletion`'s `held` check also looks at `cache_entries`. The artifact pruner's pass deletes entries saved more than 7 days ago and queues their objects. The agent downloads a hit to a file under `_temp`, checks its size, and only then extracts it into `path`, writing over existing files; a failed download leaves `path` as it was and counts as a miss. Governs R12 to R14a (TD-73).
- KTD7. **The cache save is a real message step that the scheduler adds.** For each PipelineCache step, the scheduler appends a step "Post-job: <display name>" after the job's last step, newest first, with `postCache: <seq of the restore step>` and condition `succeeded()`, as it adds the AutoDownload step. The agent's restore keeps the hashed key and hit state per seq in job memory, and the post step reuses them, so a lockfile changed during the job does not change the key. `SucceededWithIssues` counts as succeeded. Governs R13.
- KTD8. **Docker logins are written, not run.** Each job gets `DOCKER_CONFIG=<Agent.TempDirectory>/docker`. Its `config.json` starts from the agent account's docker config with `auths`, `credsStore` and `credHelpers` removed; the host's `contexts` folder is copied in, and the host's `cli-plugins` folder is added to `cliPluginsExtraDirs`, so contexts, proxies and plugins keep working. The runner then writes `auths` from the delivered registry connection. No `docker login` runs, so no host credential helper sees the password. ContainerImage's `login` command writes the entry for later steps, and `logout` removes it. Governs R15, R16.
- KTD9. **One HTTP package serves the agent and the server.** `internal/httptask` builds the request: the base URL comes from a connection or `url`, and after `urlSuffix` is joined the result is checked against the connection's scheme, host and port. It adds auth, sends with no redirect following and a 1 MiB read cap, parses `expectedStatus`, converts a JSON body to an expression value for `root`, evaluates `successCriteria`, and returns the status, the verdict and a 4 KiB body excerpt. Governs R19 to R21.
- KTD10. **The server HttpRequest worker never writes job state.** The scheduler's HttpRequest case sits after the cancel and deadline cases. A first look, or a look at or after `NextAt`, stores `Pending`, `Attempt` and `SentAt`, and collects the request on `runCtx`. The case expands the step inputs inside the reconcile transaction. A `$(name)` whose value is a secret marker fails the step there, naming the variable (R19a), and a fork run's step fails naming its connection without reading it (R27). After `InTx` commits, the scheduler hands the collected, already-expanded requests to a 16-slot worker pool started in `Scheduler.Run`; when its queue is full the hand-off is dropped. The worker only reads and opens the generic connection. It seeds a masker with the connection's password, token and `base64(username:password)`, sends with a timeout of the smaller of `timeoutSeconds` and the job's remaining time, masks the excerpt and any error text, writes `{status, passed, message}` to `run_server_results(run_job_id, step, attempt)` and calls `notify`. The next reconcile folds a result for the current attempt into the step, retries at `NextAt`, or ends it; a result for a canceled or timed-out step is ignored. A `Pending` step with no result `timeoutSeconds + 30 s` after `SentAt`, and no in-flight entry in this leader term, is sent again, so delivery is at least once. Governs R19a, R20, R21 (TD-72).
- KTD11. **Compiler checks stay per step; demands join at dispatch.** `checkManifest` parses `requiredWhen` at `Load`: `input = words`, `input is empty`, `and` binds tighter than `or`, trailing parenthesised prose is stripped, and an `or` followed by bare words continues the value list. `CheckInputs` enforces it with literal values and manifest defaults, treats empty as unset, and parses `successCriteria`. The IISSiteManage manifest gains the `IISDeploymentType = …` conjunct its conditions lack. `checker.Task` refuses `url` in a `pool: server` HttpRequest step, and `url` together with `serviceConnection` on an agent. Manifests gain `demands:`; the scheduler adds them to `NewDispatch.Demands` in `startJob` and `deploy.queue` for dispatches with no pinned agent (R29), so stored Plans and golden files do not change. Governs R18, R22, R28, R29.
- KTD12. **IIS code runs only in Windows builds.** `iis.go` (untagged) holds the argv builders and input decoding, `iis_windows.go` runs them, and `iis_other.go` fails with "runs only on Windows agents". `iis_windows_test.go` creates a temporary site under `%TEMP%` and skips with a reason when `appcmd.exe` is missing or the process is not elevated (TD-13). IISSiteDeploy's file sync copies changed files by size and modification time, deletes extra files only with `RemoveAdditionalFilesFlag`, keeps `App_Data` with `ExcludeFilesFromAppDataFlag`, and calls the ConfigTransform engine. Passwords on `appcmd` command lines go through the masker. Governs R23, R24, R30.
- KTD13. **Tech-debt numbers.** TD-69 `waitForCompletion: 'true'`; TD-70 the Web Deploy inputs; TD-71 the XPath subset; TD-72 server HttpRequest outputs for later jobs and secrets in its inputs; TD-73 a cache purge route; TD-74 demands that depend on input values or the platform; TD-75 connections named by an agent-runtime variable. TD-35 and TD-56 are resolved; TD-13 keeps its H1 part.

### High-Level Technical Design

```mermaid
flowchart TB
  C[compile: CheckInputs, requiredWhen, server url check] --> S[scheduler startJob]
  S -->|manifest demands| D[(dispatches: connection_refs, demands)]
  S -->|PipelineCache: add Post-job step| D
  D --> CL[claim: addSecrets and addConnections]
  CL -->|connections in the answer only| AG[agent runners]
  AG -->|cache restore, save, commit| API[agent API]
  API --> CE[(cache_entries)]
  API --> OS[(object store: cache/...)]
  R[reconcile: HttpRequest step] -->|after commit| W[leader worker pool]
  W --> RS[(run_server_results)]
  W -->|notify| R
```

### Assumptions

- `docker compose config --resolve-image-digests` pins tags to digests and needs registry access. "Lock services" and "Write service image digests" both use it; "Combine configuration" uses plain `config`.
- `appcmd list site /name:<x>` exits non-zero for a missing site; the Windows test confirms it.

### Sequencing

U1 comes first, because the runners rely on its catalog and compiler rules. U2 comes next, then U3 and U4; U4 and U11 reuse the matcher and the archive code. U5 precedes U6 to U8 and U10, because it adds the migration and the connections. U9 precedes U10, U4 precedes U11, and U12 comes last.

### Risks

| Risk | Mitigation |
|---|---|
| requiredWhen enforcement breaks existing pipelines | U1 compiles every pipeline under docs/ and examples/ in a test before enabling it |
| docker or appcmd behaviour differs by version | Pure builders are unit-tested; real runs are opt-in tests that skip without the tool |
| A duplicate server HTTP request on failover | Documented as at least once on the task page; KTD10 keeps one send per term |
| The artifact sweep deletes cache objects | KTD6 extends `held`, and a test covers it |
| A job whose new demand no agent in its pool meets waits queued with no message | The same behaviour as a user-written demand today (TD-48); each task page names its demands |

---

## Implementation Units

| U | Title | Main files | Depends on |
|---|---|---|---|
| U1 | Catalog rules and demands | `internal/server/tasks/*`, manifests, `compiler.go`, `scheduler/jobs.go` | none |
| U2 | Glob matcher, FileCopy, FileDelete | `executor/glob.go`, `executor/files.go` | U1 |
| U3 | FileArchive, FileExtract | `executor/archivetask.go`, `archive.go` | U2 |
| U4 | ConfigTransform engine | `executor/configxform.go`, `executor/xdt.go` | U2, U3 |
| U5 | Migration 0009 and connections in a job | `migrations/0009_tasks.sql`, scheduler, dispatcher, store, executor, api | U1 |
| U6 | Cache server side | store, api, protocol, retention | U5 |
| U7 | PipelineCache runner and post-job step | `executor/cache.go`, `scheduler/message.go`, agent client | U6 |
| U8 | ContainerImage and ComposeServices | `executor/docker.go` | U5 |
| U9 | HttpRequest package and agent runner | `internal/httptask`, `executor/httprequest.go` | U5 |
| U10 | HttpRequest in pool: server | scheduler, servertasks, store | U9 |
| U11 | IIS tasks | `executor/iis*.go` | U4 |
| U12 | Docs and tech debt | `docs/tasks/*`, `docs/*.md`, `docs/tech-debt.md` | all |

### U1. Catalog rules and demands

- **Goal:** the compiler enforces conditional inputs and refuses unsupported ones, and every task's demands reach its job.
- **Requirements:** R18, R19, R22, R23, R28, R29; KTD11, KTD13.
- **Dependencies:** none.
- **Files:** `internal/server/tasks/catalog.go`, `internal/server/tasks/inputs.go`, `internal/server/tasks/cond.go` (new), `internal/server/tasks/*_test.go`; manifests `HttpRequest.yaml`, `ComposeServices.yaml`, `ContainerImage.yaml`, `IISSiteDeploy.yaml`, `IISSiteManage.yaml`, `BashScript.yaml`; `internal/server/compiler/compiler.go`, `internal/server/compiler/compiler_test.go`, `internal/server/scheduler/jobs.go`, `internal/server/scheduler/deploy.go`, `internal/server/scheduler/*_test.go`.
- **Approach:**
  1. `manifest` and `Task` gain `Demands []string`. `checkManifest` parses each `requiredWhen` into a condition and fails `Load` on a parse error.
  2. `CheckInputs` evaluates the conditions with literal values or defaults. It skips a condition that reads a `$(` value, treats empty as unset, and parses `successCriteria` with `expr`.
  3. Manifests: `unsupportedValues` for `waitForCompletion: 'true'`; `unsupported` for `cloudConnection`, `cloudServiceConnection`, `cloudContainerRegistry`, `SetParametersFile` and `AdditionalArguments`; the IISSiteManage conditions gain their `IISDeploymentType` conjunct; `demands` lists per R29.
  4. `checker.Task` refuses `url` in a server HttpRequest step, and `url` with `serviceConnection`.
  5. `startJob` and `deploy.queue` append the job's manifest demands to unpinned dispatches, deduplicated without regard to case.
- **Patterns to follow:** `checkValue` and `UnsupportedValues` in `inputs.go`; the `TestCheckInputs` table.
- **Test scenarios:**
  - AE8 both ways; `X is empty` with `''`; `and` binds before `or`; a condition that reads a macro is skipped.
  - Every manifest condition parses; IISSiteManage compiles for each `IISDeploymentType` with its minimal inputs.
  - Every YAML pipeline under docs/ and examples/ still compiles.
  - AE5; `url` plus `serviceConnection` on an agent is refused; a `successCriteria` that does not parse is a compile error.
  - A BashScript job's dispatch carries `bash`; an IIS job's carries `Agent.OS -equals Windows`; a job that already demands `docker` gets it once; a pinned lifecycle dispatch with an IIS step gets no added demand.
- **Verification:** tasks, compiler and scheduler tests pass, and `TestDocsInputs` still matches.

### U2. Glob matcher, FileCopy, FileDelete

- **Goal:** pipelines copy and delete files by ordered patterns on both platforms.
- **Requirements:** R1 to R4; KTD1, KTD2, KTD3 (the target-folder guard).
- **Dependencies:** U1.
- **Files:** `internal/agent/executor/glob.go`, `glob_test.go`, `files.go`, `files_test.go`, `tasks.go`.
- **Approach:** the matcher per KTD2. FileCopy honours `CleanTargetFolder`, `OverWrite`, `flattenFolders`, `preserveTimestamp`, `retryCount`, `delayBetweenRetries`, `ignoreMakeDirErrors` and `failOnEmpty`. FileDelete honours `RemoveSourceFolder` and `RemoveDotFiles`.
- **Patterns to follow:** the `runSecureFileDownload` shape; the `fakeStep`, `runJob`, `writeTree` and `tree` helpers.
- **Test scenarios:**
  - AE1; `**\*.map` written with backslashes matches; `[*]` matches a literal `*`; dot files with and without `RemoveDotFiles`.
  - A flatten collision with each `OverWrite` value, deterministic by sorted path; a target inside the source copies each file once.
  - FileDelete with no match succeeds; a folder match removes its tree; a link is removed and its target kept; `failOnEmpty` fails FileCopy on no match.
  - A read-only target is overwritten (the assertion runs on Windows only); `CleanTargetFolder` refuses a drive or share root, `Pipeline.Workspace` and `Build.SourcesDirectory`.
- **Verification:** executor tests pass on Linux and in the cross-compiled Windows test binary.

### U3. FileArchive, FileExtract

- **Goal:** pipelines pack and unpack zip, tar and tar.gz without external tools.
- **Requirements:** R5, R6; KTD3.
- **Dependencies:** U2.
- **Files:** `internal/agent/executor/archivetask.go`, `archivetask_test.go`, `archive.go` (a name-level entry check shared by tar and zip).
- **Approach:** per KTD3. `includeRootFolder`, `replaceExistingArchive`, `verbose` and `quiet` are honoured, and `tarCompression: none` writes a plain tar.
- **Test scenarios:**
  - A round trip of each format, with and without the root folder; appending to a zip and to a plain tar; appending to a tar.gz fails.
  - AE2; a zip with `\` names extracts into folders; a zip that expands past the cap fails; no matching archive fails; a `.zip` that is really a tar.gz extracts by its header.
  - `overwriteExistingFiles: false` keeps an existing file and logs it; `cleanDestinationFolder` refuses the sources folder.
- **Verification:** executor tests pass.

### U4. ConfigTransform engine

- **Goal:** pipelines write variables into JSON and XML configs and apply XDT files on both platforms.
- **Requirements:** R7 to R11; KTD4.
- **Dependencies:** U2, U3.
- **Files:** `internal/agent/executor/configxform.go`, `xdt.go`, `xdt_test.go`, `configxform_test.go`, `testdata/xdt/*`.
- **Approach:** per KTD4. Variables come from the job's variable table without predefined names (R8), and rules pair files per R11. One package-level function, `transformFolder(s, folder, opts)`, is what IISSiteDeploy calls.
- **Test scenarios:**
  - Each Transform and Locator on a web.config fixture, compared with an expected file; a Replace with no match logs a warning; `xdt:Import` and `following-sibling::x` fail by name (AE9).
  - A JSON dotted key is replaced, a missing key is not added, and a BOM is kept; XML `appSettings` and `connectionStrings` are substituted; `Build.BuildId` is never substituted; a secret is substituted and not logged.
  - In a zip package, a changed config is written back with entry order kept; an unchanged zip keeps its bytes; the default rule `**\*.Release.config` pairs `web.Release.config` with `web.config`.
- **Verification:** executor tests pass.

### U5. Migration 0009 and connections in a job

- **Goal:** a job gets the registry and generic connections it names at claim time, masked on both sides and never on a fork.
- **Requirements:** R25 to R27; KTD5, plus the tables of KTD6 and KTD10.
- **Dependencies:** U1.
- **Files:** `migrations/0009_tasks.sql`, `internal/server/store/dispatches.go`, `internal/server/store/connections.go`, `internal/server/scheduler/message.go`, `internal/server/scheduler/jobs.go`, `internal/server/dispatcher/claim.go`, `internal/server/dispatcher/connections_test.go`, `internal/protocol/protocol.go`, `internal/agent/executor/message.go`, `internal/agent/executor/executor.go`, `internal/server/api/jobroutes.go`, `internal/server/api/jobroutes_test.go`.
- **Approach:**
  1. The migration adds `dispatches.connection_refs jsonb`, `cache_entries` and `run_server_results`, with the header and comments of 0008.
  2. The scheduler collects refs per KTD5 next to `checkConnections` and sets `NewDispatch.ConnectionRefs`.
  3. The claim gets a fork-aware RETURNING and runs `addConnections` after `addSecrets`; `IssueConnectionMissing` joins `ServerIssueCodes`.
  4. The agent gets `jobMessage.Connections`, seeds its masker from them, and gives runners a `connection(name, kind)` helper that fails naming the input when the connection is absent.
  5. `Server.masker` adds the dispatch's connection auth.
- **Patterns to follow:** `secret_refs` end to end; `TestClaimSecrets`; `TestPassTwoMasking`.
- **Test scenarios:**
  - A claim answer holds `connections.acr` with its auth, and the stored message's `connections` stays `{}`.
  - AE7; a connection deleted before the claim fails the dispatch with `ConnectionMissing` naming it; a git connection recreated under the name is not delivered; a name from a pipeline variable is delivered.
  - A job with connection refs and no secrets still gets its connections (the early-return fix).
  - Pass 2 masks a delivered password and `base64(user:pass)` in a log line.
- **Verification:** store, dispatcher, scheduler and api tests pass on PostgreSQL 16, and the migrate tests pass.

### U6. Cache server side

- **Goal:** agents find, upload and commit cache entries by scope, and old entries go away.
- **Requirements:** R12 to R14a; KTD6.
- **Dependencies:** U5.
- **Files:** `internal/server/store/cache.go`, `cache_test.go`, `internal/server/store/artifacts.go` (`held`), `internal/server/api/cache.go`, `cache_test.go`, `agentapi.go`, `internal/protocol/protocol.go`, `internal/server/retention/artifacts.go`, `internal/server/retention/artifacts_test.go`, `docs/api/agent-protocol.md`.
- **Approach:** per KTD6. The routes sit behind `tokenKey`; the scope comes from `store.JobRun` and the pipeline; a fork's save is refused with `403`.
- **Test scenarios:**
  - An exact hit in the branch scope; the fallback to the default branch with a short `default_branch`; a prefix hit picks the newest entry; a PR run saves to `refs/pull/<n>/head`.
  - A second save of a key answers skip; a commit whose object is missing or the wrong size is refused; a save over 5 GiB is refused.
  - A fork's restore and save are refused.
  - Retention removes an entry after 7 days and the sweep deletes its object; a live entry's object survives the sweep.
- **Verification:** store, api and retention tests pass with SeaweedFS.

### U7. PipelineCache runner and post-job step

- **Goal:** a job restores a cache by key and saves it after a successful job.
- **Requirements:** R12, R13, R14a; KTD6, KTD7.
- **Dependencies:** U6.
- **Files:** `internal/agent/executor/cache.go`, `cache_test.go`, `internal/agent/executor/message.go` (`postCache`), `internal/agent/client.go`, `internal/agent/executor/report.go` (`ReportClient`), `internal/server/scheduler/message.go`, `internal/server/scheduler/message_test.go`.
- **Approach:** key hashing per the task page: a quoted segment is literal, a segment that matches files becomes a hash of their contents in sorted order, and commas split globs. A restore goes to a temp folder and is then moved; the post step works per KTD7; store failures are a miss or a warning (R14a).
- **Test scenarios:**
  - AE3 and AE4; `cacheHitVar` takes `true`, `inexact` and `false`.
  - A lockfile changed after the restore still saves under the original key.
  - A failed download leaves `path` untouched and sets `false`; a hit restores into a `path` that already exists and holds files.
  - A fork run's step makes no cache request, sets `false`, and adds no save.
  - The scheduler adds one post step per cache step, newest first, with `succeeded()`.
- **Verification:** executor and scheduler tests pass.

### U8. ContainerImage and ComposeServices

- **Goal:** pipelines build, push and run images and compose applications through the docker CLI, with isolated logins.
- **Requirements:** R15 to R17; KTD8.
- **Dependencies:** U5.
- **Files:** `internal/agent/executor/docker.go`, `docker_test.go`.
- **Approach:** argv builders for each command and action. The global `-f`, `-p` and `--env-file` go before the subcommand, `run` gets `-T`, and `--abort-on-container-exit` is added only when not detached. The per-job config works per KTD8. A `Dockerfile` pattern that matches nothing fails the task. The tasks write output files and set `DockerOutput` or `DockerComposeOutput`, and add the OCI labels.
- **Test scenarios:**
  - The argv of each command and action from given inputs, including `buildAndPush` tags and labels.
  - The per-job `config.json` holds the registry entry, `logout` removes it, and no `docker login` argv appears.
  - A host config holding `credsStore`, `auths`, `currentContext` and `proxies` yields a per-job config with the context, the proxies and the plugin folder, and without the credential fields.
  - On Linux, a fake `docker` script on PATH records its calls, and the output reaches the output file masked.
- **Verification:** executor tests pass.

### U9. HttpRequest package and agent runner

- **Goal:** an agent step calls an HTTP endpoint and judges the answer.
- **Requirements:** R19, R21; KTD9.
- **Dependencies:** U5.
- **Files:** `internal/httptask/httptask.go`, `httptask_test.go`, `internal/agent/executor/httprequest.go`, `httprequest_test.go`.
- **Approach:** per KTD9. The agent retries in process every `retryIntervalSeconds`, sets the `statusCode` output, and logs the body excerpt through the masker.
- **Test scenarios:**
  - AE6; AE10; Bearer and Basic auth from a connection; `url` without a connection; a redirect is not followed.
  - `root` as a JSON object and as text; a 2 MiB body is cut at 1 MiB; retries stop on the first success.
- **Verification:** httptask and executor tests pass.

### U10. HttpRequest in pool: server

- **Goal:** a `pool: server` job calls an HTTP endpoint from the leader without holding a transaction open.
- **Requirements:** R19a, R20, R21; KTD10.
- **Dependencies:** U9.
- **Files:** `internal/server/servertasks/servertasks.go`, `servertasks_test.go`, `internal/server/scheduler/server.go`, `internal/server/scheduler/httpworker.go`, `internal/server/scheduler/scheduler.go`, `internal/server/scheduler/reconcile.go`, `internal/server/store/serverresults.go`, `internal/server/scheduler/server_test.go`.
- **Approach:** per KTD10. `Progress` gains comparable scalar fields, and the M12 placeholder message and its test go.
- **Test scenarios:**
  - A request to a test server passes, and the step succeeds with `HTTP 200` in its message.
  - A failing status retries at `NextAt` and then fails; a cancel while the request is in flight ends the step Canceled, and a late result is ignored.
  - A secret variable in a header fails the step naming it (R19a); a stored Plan with `url` fails at run time.
  - A `Pending` step past its stale time, with no in-flight entry, is sent again.
  - An authorized fork run's server HttpRequest step fails naming its connection, and no request reaches the test server.
  - A test server that echoes the `Authorization` header leaves no token in the stored step message.
- **Verification:** scheduler and servertasks tests pass, including a race run on the scheduler.

### U11. IIS tasks

- **Goal:** a Windows agent deploys to and manages local IIS sites.
- **Requirements:** R23, R24, R30; KTD12.
- **Dependencies:** U4.
- **Files:** `internal/agent/executor/iis.go`, `iis_test.go`, `iis_windows.go`, `iis_other.go`, `iis_windows_test.go`.
- **Approach:** per KTD12. IISSiteDeploy names a backup `<site>[_<app>]_<yyyyMMdd-HHmmss>.zip` and keeps the `retainBackups` newest. It pads `app_offline.htm` past 512 bytes, and the pool stop waits up to 60 s. IISSiteManage's start and stop wait up to 30 s for the new state. RestoreBackup stops and restarts the pool, and from a folder it takes the newest zip.
- **Test scenarios:**
  - The argv for each IISSiteManage kind and action: bindings, an identity with a masked password, and `AppCmdCommands` appended last.
  - The IISSiteDeploy action list for a zip and a folder, with and without a backup, the offline page and transforms.
  - Windows-tagged: create a temp site, deploy a folder, stop and start it, restore its backup; skipped with a reason without `appcmd.exe`.
- **Verification:** executor tests pass on Linux, and the cross-compiled Windows test binary runs or skips with its reason.

### U12. Docs and tech debt

- **Goal:** each task page and the shared docs match what ships.
- **Requirements:** R31; KTD13.
- **Dependencies:** U1 to U11.
- **Files:** the eleven `docs/tasks/<Task>.md` pages, `docs/tasks/README.md`, `docs/api/agent-protocol.md`, `docs/configuration.md`, `docs/yaml-reference.md`, `docs/roadmap.md`, `docs/architecture.md`, `docs/security.md`, `docs/tech-debt.md`, `docs/adr/0020-tier1-tasks-connections-cache-and-server-http.md`.
- **Approach:** remove the "Not implemented yet" status lines, and replace each TBD this plan settles with its decision. Document the `connections` shape and the `/cache/*` routes, drop `CI_ALLOW_UNSAFE_XDT`, and mark ADR 0020 implemented. Add TD-69 to TD-75 and resolve TD-35 and TD-56.
- **Test scenarios:** `make lint` (links, brand words) and `TestDocsInputs` pass.
- **Verification:** lint passes.

---

## Verification Contract

| Gate | Command (through `MSYS_NO_PATHCONV=1 scripts/dev.sh …`) | Applies to |
|---|---|---|
| Format | `gofmt -l .` prints nothing | all units |
| Modules | `go mod tidy -diff` prints nothing (no new dependency) | all units |
| Vet | `go vet ./...` and `GOOS=windows go vet ./...` | all units |
| Lint | `make lint` (staticcheck, brand words, license and NOTICE, links) | all units |
| Cross | `make cross` | all units |
| Tests | `go test ./...` with `pipelines-testdb` and `pipelines-tests3` running | all units |
| Race | `go test -race` on `internal/agent/executor`, `internal/httptask`, `internal/server/scheduler`, `dispatcher`, `api` and `store` | U2 to U10 |
| Windows | `GOOS=windows go test -c -o bin/wintest/executor.test.exe ./internal/agent/executor`, run on the Windows host with `GIT_TERMINAL_PROMPT=0` | U2 to U4, U11 |

---

## Definition of Done

- Every unit's test scenarios exist and pass, and every gate above is green.
- All 20 Tier 1 tasks run where their pages say: no runner answers "is not available on this agent", and no server step answers "from milestone M12".
- Each shortcut has a `// shortcut: … (TD-nn)` comment and a `docs/tech-debt.md` row (TD-69 to TD-75), and TD-35 and TD-56 are resolved.
- No dead or experimental code from abandoned approaches remains in the diff.
- `ce-simplify-code` and `ce-code-review` ran and their accepted findings are applied; then M12 is committed and pushed to `origin main`.
