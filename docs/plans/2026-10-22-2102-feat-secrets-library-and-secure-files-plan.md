---
title: Secrets, Library and Secure Files - Plan
type: feat
date: 2026-10-22
topic: secrets-library-and-secure-files
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Secrets, Library and Secure Files - Plan

## Goal Capsule

- **Objective:** A team can keep a registry token, a signing key or a deploy password in the server, and use it in a pipeline. The value never shows in plain text anywhere it is stored: logs, the Plan, the timeline, the audit log or an API response. It reaches only the jobs that use it, and never a run from a fork.
- **Means:** variable groups and secure files in a project library, sealed with the existing `CI_MASTER_KEY` sealer; secret values added to a job's message only when an agent claims it; a server-side masking pass over everything an agent sends to be stored (KTD1 to KTD12, [ADR 0019](../adr/0019-secrets-variable-groups-and-secure-files.md)).
- **Product authority:** docs/roadmap.md "M11: Secrets, library, secure files" (items 1 to 3 and its Accept-when), then ADR 0019 for mechanism, then docs/security.md sections 1 to 5, then the design pages listed under Sources. The user directed this run to go ahead without questions and to cut anything the roadmap's M11 items and Accept-when do not justify, with the least new code. Decisions those pages left open are settled here from the docs and the M1 to M10 code, and each one names its source. The web UI Library page (M14), plugin tasks and resolved connections in the job message (M12), and key rotation (TD-07) are not active scope.
- **Execution profile:** Work happens on `main`. Build and test only through `MSYS_NO_PATHCONV=1 scripts/dev.sh ...` in the `golang:1.27` container, with the `pipelines-testdb` (PostgreSQL 16) and `pipelines-tests3` (SeaweedFS) test containers on network `pipelines-dev`, using tmpfs and no host mount. Any Docker volume or data folder lives under `bin/` in the repo. Go dependencies stay within docs/architecture.md section 4 (stdlib, pgx/v5, yaml, golang.org/x/crypto, golang.org/x/sys, aws-sdk-go-v2); M11 needs nothing beyond stdlib and pgx/v5. Every shortcut gets a `// shortcut: <limit>, <when to upgrade> (TD-nn)` comment and a docs/tech-debt.md row: TD-64 to TD-67 are reserved for this plan (KTD12), and the next free number is TD-68. Third-party CI product names appear only in docs/migration/ and internal/server/gitprovider/kinds.go. Once M11 is complete, commit it and push to `origin main` (user-directed).
- **Stop conditions:** a gate in the Verification Contract fails and cannot be fixed inside this plan's scope; or a fix needs a Go dependency outside docs/architecture.md section 4; or a test finds a secret value in plain text in any stored row and the fix needs a design change beyond ADR 0019.
- **Open blockers:** none.

---

## Product Contract

Product Contract preservation: changed: R1 narrowed to what the server writes, because neither masking pass masks secure-file content a step prints (doc review, security; recorded under TD-03). Planning non-goals were added under Scope Boundaries ("Considered and not built"). KTD2 serves the "read" of R4 and R16 through the list route, and KTD9 names the agent-sent texts R20 covers (the agent reports no job name).

### Summary

Admins keep variable groups and secure files in each project's library. A pipeline pulls a group in with `- group: <name>`, and a job downloads a secure file with `SecureFileDownload@1`. Secret values are sealed at rest. They are added to a job's message only when an agent claims the job, and only for the groups in that job's scope. The server masks every log line and every other agent-sent text a second time before storing it. A run from a fork gets no secret value and no secure file.

### Problem Frame

Since M6 the server seals git connection credentials, and since M8 the agent masks values a step marks secret. Nothing else can hold a secret. A pipeline that needs a registry token or a signing key must put it in YAML or in a script, where it lands in the Plan and in the repository. The job message has had an empty `secrets` field since M7. Secret output variables are stored sealed but never reach a later job. The server stores log lines exactly as the agent sends them, so an old or faulty agent leaks every value it misses (TD-03). docs/security.md promises all of this for M11.

### Key Decisions

- **The existing sealer is the envelope.** Roadmap item 1 asks for an AES-GCM envelope. `internal/server/secrets` already seals with AES-256-GCM under `CI_MASTER_KEY`, with a version byte and a purpose string as additional data (ADR 0014). M11 adds purposes, not a second format. A per-value data key wrapped by the master key adds nothing while the master key lives in the same process; it pays off only with a KMS, which TD-07 tracks. Governs R1, R2.
- **A library belongs to one project, and any pipeline of that project may use it.** docs/rest.md puts `project` on every group, and docs/rbac.md gates writes with `secrets.manage`. variables.md leaves pipeline authorization TBD. A per-pipeline grant is a second permission system for v1, so the project is the boundary (TD-64). Governs R3, R9.
- **Group values load when an agent claims a job, not when the run starts.** yaml-reference.md says group values load at runtime, and artifacts-and-redeploy.md says a redeploy uses current values. Loading at claim also keeps secret values out of the stored job message: `dispatches.message` holds the message in plain JSON. Governs R10, R13.
- **A job gets the secrets of the groups in its scope.** security.md says a job carries only the secrets it references, meaning the groups linked to it. Naming a group at pipeline, stage or job level is that reference. Scanning every macro for each secret name would add a parser and miss `env` mappings built at run time. Governs R12.
- **The server masks with the project's secrets, not only the job's.** security.md section 5 says the second pass uses the project's secrets plus the run's secret runtime variables. A secret pasted into a script from another group is still caught. Governs R19.
- **Secure files are sealed in PostgreSQL, capped at 1 MiB.** Keystores, certificates, provisioning profiles and SSH keys fit easily. Sealing a stream into the object store needs chunked encryption for no v1 need (TD-65). architecture.md left the location TBD. Governs R15.
- **Secret pipeline-settings variables and resolved connections are deferred.** variables.md lists pipeline settings as a secret source, but the roadmap's M11 items name only groups and secure files. Connections in the job message serve plugin tasks, which arrive in M12. Each is a tech-debt row (TD-66) or an M12 item, not M11 scope.

### Actors

- A1. Admin: holds `secrets.manage` and manages groups and secure files.
- A2. Any project member: holds `*.read` and sees group names, non-secret values and secure-file metadata, never a secret value or file content.
- A3. Pipeline author: names groups and secure files in YAML.
- A4. Agent: claims a job, receives its secrets, downloads secure files, masks pass 1.
- A5. Server: seals, delivers and masks pass 2.

### Requirements

**Sealed storage**

- R1. A secret group value and a secure file's content are stored only sealed, with the existing `CI_MASTER_KEY` sealer and a purpose string of their own. No other column, response body or audit row the server writes holds them in plain text. A step that prints a secure file's content stores it in the log unmasked (TD-03).
- R2. A sealed value that fails to open fails the job that needs it with an error that names the group or file but not the value. Key rotation stays out of scope (TD-07).

**Variable groups**

- R3. A variable group belongs to one project and has a name unique in that project, compared case-insensitively, and a map of variables. Each variable has a value and an `isSecret` flag.
- R4. `/api/variable-groups` lists and reads groups with `*.read` and creates, updates and deletes them with `secrets.manage`, judged in the group's project. A secret variable appears in every response as `{"isSecret": true}` with no value (docs/api/rest.md).
- R5. An update replaces the group's whole variable map. A secret variable sent with `isSecret: true` and no value keeps its stored value. A new secret variable with no value is refused with `422`.
- R6. Creating, updating and deleting a group each write an audit row (`variablegroup.create`, `variablegroup.update`, `variablegroup.delete`) that lists variable names, with every secret value written as `***`.
- R7. Deleting a group is allowed while pipelines name it. A job that then needs it fails, per R11.

**Using a group**

- R8. A `- group: <name>` entry in a list-form `variables` block at pipeline, stage or job level pulls in every variable of that group in the pipeline's project.
- R9. Run creation refuses a run whose Plan names a group that does not exist in the pipeline's project, with a message that names the group. A group from another project cannot be named.
- R10. A group entry acts as name and value entries at its position in the list: a later entry with the same name wins, and a deeper scope overrides an outer one, as for any variable (docs/variables.md). Group values are not available to `${{ }}`.
- R11. When an agent claims a job whose scope names a group that no longer exists, the job fails with an error issue that names the group.

**Delivery to the job**

- R12. The message an agent receives for a job carries the secret values of every group in that job's scope, and the secret output variables it maps from jobs it depends on. It carries no other secret value.
- R13. No secret value is written to the stored job message, the Plan, the timeline or the audit log.
- R14. A job of a run from a fork receives no secret value and no secure file. Non-secret group values still reach it. A `$(name)` macro for a withheld secret is left as written.

**Secure files**

- R15. `/api/secure-files` uploads a file as `multipart/form-data` with a `name`, with `secrets.manage`, and refuses a file larger than 1 MiB. Names are unique in the project; uploading an existing name is a `409`.
- R16. Listing and reading return metadata only (id, name, size, upload time and uploader) with `*.read`. Deleting needs `secrets.manage`. No route returns a file's content to a user. Uploads and deletes write `securefile.upload` and `securefile.delete` audit rows without content.
- R17. `SecureFileDownload@1` takes a `secureFile` input naming a secure file of the run's project. It writes the file to the agent's temp folder, readable only by the agent's user, and sets the output variable `secureFilePath`. The agent deletes the file when the job ends, whatever the result.
- R18. The agent may download only a file that a `SecureFileDownload@1` step of its own job names, through a route gated by the job's token. A missing file, a fork run or any other file fails the step.

**Server masking (pass 2)**

- R19. Before the server stores text an agent sent, it masks every secret value of the run's project's groups, every secret runtime variable of the run, and the job's token. It uses the agent's rules: each value plus its base64, query-escaped and path-escaped forms (docs/security.md section 4).
- R20. Pass 2 covers every agent-sent text the server stores: log lines, timeline issue messages, step and job names the agent reports, and non-secret output variable values.

**Acceptance**

- R21. End to end, a pipeline uses a group secret: it echoes the value plainly and in base64, passes it to a step through `env`, and sets it as a secret output read by a later job. With the agent's own masking switched off, as an old agent behaves, a search for the value in `log_lines`, the stored Plan, the stored job messages and the timeline returns 0 rows.

### Key Flows

- F1. Use a group secret
  - **Trigger:** an Admin creates group `docker-api-secrets` with secret `REGISTRY_TOKEN` in project `platform` (R3 to R6).
  - A pipeline of `platform` has `variables: [- group: docker-api-secrets]`. Run creation finds the group (R9). The Plan records the group name only (R13).
  - An agent claims the job. The server opens the group, adds `REGISTRY_TOKEN` to the message it returns, and stores nothing new (R10, R12, R13).
  - A step maps `REGISTRY_TOKEN: $(REGISTRY_TOKEN)` in `env`. The agent masks the value in its output (pass 1). The server masks again before it stores the lines (R19, R20).
- F2. Use a secure file
  - **Trigger:** an Admin uploads `release.keystore` (R15, R16).
  - A step `SecureFileDownload@1` with `secureFile: release.keystore` runs. The agent fetches the file with its job token, writes it to its temp folder and sets `secureFilePath` (R17, R18).
  - A later step reads `$(secureFilePath)`. The job ends and the agent deletes the file (R17).
- F3. A fork run
  - **Trigger:** an authorized fork pull request run reaches a job that names a group and downloads a secure file.
  - The job's message holds the group's non-secret values only. `$(REGISTRY_TOKEN)` stays as written. The `SecureFileDownload@1` step fails (R14, R18).

### Acceptance Examples

- AE1. **Covers R5.** A group holds secret `A` and plain `B=1`. An update sends `{"A": {"isSecret": true}, "B": {"value": "2"}}`. `A` keeps its value and `B` becomes `2`. An update that adds `{"C": {"isSecret": true}}` with no value is `422`, and the group is unchanged.
- AE2. **Covers R9, R11.** A pipeline names group `missing`: run creation is refused, naming `missing`. A pipeline names group `g`, a run starts, and an Admin deletes `g` before the second job is claimed: the first job keeps its values, and the second fails with an error issue naming `g`.
- AE3. **Covers R10.** Pipeline variables are `[- name: X, value: a]`, then `[- group: g]` where `g` holds `X=b`, then a job-level `X=c`. The job sees `c`. Without the job-level entry it sees `b`.
- AE4. **Covers R12.** Stage `Build` names group `ci`, and stage `Deploy` names group `prod`. A job of `Build` receives the secrets of `ci` only.
- AE5. **Covers R14.** A fork run's job names group `g` with secret `S` and plain `P`. Its message has `P` and no `S`. `echo $(S)` prints `$(S)`.
- AE6. **Covers R18.** Job 1 downloads `a.keystore`. Its token asking for `b.keystore`, which no step of job 1 names, is refused, and the step that asked fails.
- AE7. **Covers R19, R20.** An agent with masking off sends a log line holding the secret, its base64 form and a timeline issue quoting it. The stored line and issue hold `***` in each place.

### Success Criteria

- R21 passes in `go test ./...` with the PostgreSQL and SeaweedFS test containers.
- No new Go dependency.

### Scope Boundaries

- Deferred: key rotation and a KMS (TD-07); per-pipeline authorization of groups and secure files (TD-64); secure files larger than 1 MiB (TD-65); secret pipeline-settings variables (TD-66); masking a substring or another encoding of a secret (TD-03 stays open for that).
- Deferred to M12: resolved connections in the job message (`connections` stays empty), and plugin tasks receiving secrets as `CI_SECRET_<NAME>`.
- Deferred to M14: the web UI Library page.
- Not in this product: reading a secret value back through any API.
- Considered and not built (planning):
  - `GET /api/variable-groups/{id}` and `GET /api/secure-files/{id}`: the list items carry the same fields, as the connection routes do (KTD2). Add them when the M14 Library page needs a single read.
  - A `?project=` filter on the two list routes: the connection list has none, and each item names its project (KTD2).
  - A per-replica pass-2 cache: it needs cross-replica invalidation, itself a query, to save a few opens per batch (ADR 0019). Revisit when log ingest p99 regresses or a project holds hundreds of secrets.
  - Honoring `retryCount` and `socketTimeout` on `SecureFileDownload@1`: the agent's shared retry covers a lost connection, and a 1 MiB body needs no socket tuning (TD-67).
  - Masking the job token's hash or the agent secret on the server: the server holds neither in plain text, and the agent masks both (R19 names the job token only, which the request carries).
  - Retrying the remaining candidates in the same claim after a source fails to open: the case is rare, and the agent's next poll takes other work (KTD8).
  - Rejecting a group variable whose name starts with `secret`: that YAML rule guards plain variables written in a repository, and group values never live there.

### Dependencies / Assumptions

- `CI_MASTER_KEY` is already required by `ci-server serve` (M6), so no new setting is needed.
- The agent already masks values it is given and values a step marks secret (M8); R12 only adds values to the set it starts with.
- Assumption: an agent claims a job with the job message the claim returns, so secrets added at claim time reach the agent without being stored (internal/server/store/dispatches.go `Claim`).

### Sources / Research

- docs/roadmap.md "M11"; docs/security.md sections 1 to 5 and the threat table; docs/variables.md "Secret variables" and "Variable groups"; docs/yaml-reference.md variables list form; docs/api/rest.md `/api/variable-groups` and `/api/secure-files`; docs/rbac.md `secrets.manage`; docs/api/agent-protocol.md JobMessage `secrets` and `POST /dispatches/{id}/variables`; docs/tasks/SecureFileDownload.md; docs/configuration.md `CI_MASTER_KEY`; docs/adr/0014 and 0016.
- Code: internal/server/secrets/secrets.go (sealer); internal/server/scheduler/message.go (stored job message, empty `Secrets`); internal/server/store/dispatches.go `Claim` (message plus envelope); internal/server/store/logs.go `AddLogLines` (pass 2 insertion point); internal/server/store/runvars.go and migrations/0005_executor.sql (`run_variables`); internal/agent/executor/mask.go and executor.go `taskRunners`.
- docs/architecture.md says a `secure_files` table exists; no migration creates it, so the doc is corrected in this work.

---

## Planning Contract

### Key Technical Decisions

- KTD1. **Migration `0008_library.sql` stores each group as plain `variables` jsonb plus one sealed `secrets` blob, and each secure file as one sealed `content` bytea.** `variables` is already the API shape (plain values, and each secret as `{"isSecret": true}`), so reads return the column as stored. `secrets` seals `{name: value}` for the group's secrets, `NULL` when it has none, so a claim or a masker build opens one blob per group. Names are unique per project on `lower(name)`, like `connections`. `dispatches.secret_refs` jsonb (KTD5) is added in the same migration. The purposes `variableGroup.secrets` and `secureFile.content` join `runVariable.value`, moved from `api/jobroutes.go`, as constants in `internal/server/secrets`. Source: ADR 0019 "Storage". Governs R1, R3, R15.
- KTD2. **The library routes copy the connection routes: list, create, `PATCH`, `DELETE`.** Reads are `*.read` and writes `secrets.manage`, judged in the row's project through `project(...)` and `inProject`, and audited inside the write transaction with `c.audit`. There is no single-item `GET` and no `?project=` filter: `/api/connections` has neither, and the list item carries every field a reader may see, which serves the "read" of R4 and R16. A group's name is fixed after create, and its update follows AE1. Variable names inside a group must be non-empty and distinct ignoring case, or the request is `422`. Source: `internal/server/api/connections.go`, ADR 0019 "Library routes".
- KTD3. **An upload is read part by part through `r.MultipartReader()` under `http.MaxBytesReader`, never through `ParseMultipartForm`.** `ParseMultipartForm` may spill a large file part to a plain temp file on disk, which would break R1. The body cap is 1 MiB plus 64 KiB for the form fields. A file part over 1 MiB is `413`. A duplicate name is `409` through the unique index. Governs R15.
- KTD4. **`plan.Plan` gains one helper that lists the group names its root, stages and jobs name.** Run creation (`runs.(*Creator).finish`) uses it for R9: each missing name becomes an `l.Errorf` diagnostic, like the pipeline-resource check, and the lookup is keyed by the pipeline's project. The scheduler uses it so that `runVarsOf` loads only the named groups, name and `variables` only, in one query, and loads nothing for a Plan with no group. The leader never reads a `secrets` blob. A redeploy is not re-checked at creation; a group deleted since fails it at dispatch (R11).
- KTD5. **A secret travels from merge to claim as a marker, and `rc.dispatch` moves every marker into `dispatches.secret_refs` before it stores the message.** `mergeVariables` expands a group at its list position through the existing `set`: a plain value as itself, a secret as `\x00secret\x00group\x00<group>\x00<variable>`, so a secret mapped under another name still knows its source. Later entries and deeper scopes overwrite it like any variable, so R10 and AE3 need no extra code. A group missing from the loaded map fails the instance through `rc.fail` (R11); with a nil `eval` (`conditionVars`) it is skipped. `rc.dispatch` removes each marker from `vars`, records `{name: {"group": g, "name": v}}` or `{name: {"dispatch", "step", "name"}}` in `NewDispatch.SecretRefs` (`NULL` when empty), and builds the message from what is left (R13). The stored message stays the agent's message minus the envelope. Agents cannot forge a marker, because `noNUL` already strips NUL from every agent-sent output. A pipeline expression can rebuild one from a real marker, but the claim opens only groups of the run's project and outputs of the run itself (KTD8), which the pipeline may name anyway. Source: ADR 0019 "Groups in a run".
- KTD6. **Markers never leave the scheduler.** Two guards close the paths a marker could take into a stored row:
  1. `lookup` in `scheduler/jobs.go` reports any value that holds NUL as not found. Every server-side `$(name)` expansion (pool name, connection inputs and server-job task inputs) goes through it, so a secret macro stays as written there, like an unknown name, and no NUL reaches an issue or a server step's state.
  2. `rc.variables` fails the instance with "map a secret variable as a whole value" when a value holds NUL but is not exactly a marker, as `$[ format(...) ]` or `$[ upper(...) ]` around a secret would produce. Without it, PostgreSQL would refuse the NUL in the stored message and abort the reconcile on every tick.
- KTD7. **A dependency's secret output is a marker that `load` adds from `run_variables` names.** `load` reads `dispatch_id, step_name, name` of the run's `is_output` rows (no sealed bytes) and puts the marker under the output's key in the matching in-memory `Dispatch.Outputs`. `jobOutputs` then carries it like any output, so `$[ dependencies.A.outputs['s.v'] ]` maps it, and KTD5 turns it into a ref (R12). A job that does not map the output gets nothing. The executor sends a step's secret variables before it completes the job, so the rows exist when a dependent dispatches.
- KTD8. **The claim adds `secrets` to the returned JSON only, inside the claim transaction.** `store.Claim` also returns the dispatch id and `secret_refs`, the latter `NULL` in SQL for a fork run's dispatch (`fork_environments IS NOT NULL`), so a fork gets `{}` and its `$(S)` stays as written (R14). With refs, the dispatcher reads every named group blob of the dispatch's project and every named `run_variables` row of the dispatch's own run in one query, opens them with the sealer `dispatcher.New` now receives, and sets `secrets` in the returned message, each value looked up by the ref's source name (R12). A missing group, a variable no longer secret in its group, a missing output row or a blob that does not open fails that dispatch in the same transaction through `failWhere`, with a message that names the group and variable and quotes no value (R2, R11). The claim then returns no job; the agent's next poll takes other work. `nextJob` already answers with `Cache-Control: no-store`. Source: ADR 0019 "Claim".
- KTD9. **Pass 2 is one masker per request, built from one query, in the four handlers that store agent text.** The masker core moves from `internal/agent/executor/mask.go` to a neutral `internal/mask` (exported `New`, `Add`, `Mask`, `MaxLen`, `MaskLine`, and `Cut`, the old `reportCut`), so both passes share one rule and the server imports no agent code. A `Server.masker` helper reads the sealed group blobs of the dispatch's project and the sealed `run_variables` of its run, opens them, and adds the `X-Job-Token` the request presents, the only plain copy of the token the server sees (R19). `logLines` masks each line's text, `timelineRecords` each record name and issue, `complete` each issue and output value, and `commitArtifact` each string value of the artifact's `properties`, which a step builds from expanded macros and the agent does not mask (R20). Issue code and source path are masked too, as the agent does. Masking runs before the store's 32 KiB cut. A blob that does not open is logged without its bytes and skipped, because failing the write would only lose the agent's logs. There is no cache: a group edited mid-run is masked on the next batch on any replica. Source: ADR 0019 "Pass-2 masking".
- KTD10. **`SecureFileDownload@1` fetches through `POST /api/agent/v1/dispatches/{id}/secure-file`, which answers `{"name", "content"}` with base64 content.** JSON reuses the agent's `Client` request path and its `out` decoding, and the 1 MiB cap keeps the base64 overhead small. One store statement reuses `jobGate`, joins the run's project, requires `fork_environments IS NULL`, and requires a `SecureFileDownload` step of the stored message whose `secureFile` input names the file by name or id (R18). Anything it refuses is `404` "secure file 'x' is not available to this job", whatever the cause, so a job cannot probe other files. A blob that does not open is `422` naming the file (R2). The agent task calls it inside `s.try`, which retries only network errors, 5xx, 408 and 429, writes `<temp>/<name>` with mode `0o600`, and sets `secureFilePath`. The temp folder is already emptied at job end (R17). The upload refuses a name that breaks the artifact-name rule (`protocol.ArtifactNameError`) with `422`, so `<temp>/<name>` never leaves the folder that is emptied. Because the gate compares the stored input, a runtime `$(var)` in `secureFile` is refused (TD-67). Source: ADR 0019 "Secure files on the agent".
- KTD11. **The acceptance test plays an old agent by moving `secrets` into `variables` before the real executor runs.** The in-process agent's `Runner` hook rewrites the claimed message, so the executor treats each secret as a plain variable: `$(REGISTRY_TOKEN)` still expands in `env`, and pass 1 masks nothing but the job token and the agent secret. No production switch disables masking. Governs R21.
- KTD12. **Tech debt.** Each row gets its `// shortcut:` comment:
  - TD-64: the project is the boundary of the library, so any pipeline of a project, on any branch, may use any of its groups and secure files, and environment checks do not gate them (`internal/server/runs/create.go`, the R9 check).
  - TD-65: secure files are capped at 1 MiB and live sealed in PostgreSQL (`internal/server/api/securefiles.go`, the upload).
  - TD-66: pipeline-settings variables cannot be secret (`internal/server/scheduler/variables.go`, `runVarsOf`).
  - TD-67: `SecureFileDownload@1` accepts only a literal or compile-time `secureFile`, and ignores `retryCount` and `socketTimeout` (`internal/agent/executor/securefile.go`).
  - TD-03 stays open, reworded: the server side is closed by pass 2, and a substring or another encoding of a secret, or a secure file's content a step prints, is still not masked.

### High-Level Technical Design

Where M11 touches the system. The leader reads names and plain values only; values are opened on the replica that answers the agent.

```mermaid
flowchart TB
  ADM[Admin: /api/variable-groups, /api/secure-files] -->|seal| LIB[(variable_groups: variables + sealed secrets; secure_files: sealed content)]
  RC[runs.finish: R9 group check] --> LIB
  SCH[leader reconcile: runVarsOf + mergeVariables + load] -->|names, plain values, run_variables names| LIB
  SCH -->|message without secrets; secret_refs names only| DSP[(dispatches)]
  CLM[dispatcher.Claim, any replica] --> DSP
  CLM -->|open named blobs| LIB
  CLM -->|message + secrets, no-store| AG[agent: masker pass 1]
  AG -->|SecureFileDownload@1| SF[agent route secure-file: job gate + step names file + not fork]
  SF --> LIB
  AG -->|logs, timeline, complete, artifact commit| P2[api: pass-2 masker per request]
  P2 -->|open project blobs + run_variables| LIB
  P2 --> ST[(log_lines, timeline, dispatches.issues/outputs, artifacts.properties)]
```

A group secret from YAML to the agent:

```mermaid
sequenceDiagram
  participant Y as Plan
  participant S as scheduler (leader)
  participant D as dispatches
  participant C as dispatcher claim
  participant A as agent
  Y->>S: variables [- group: g] (name only)
  S->>S: mergeVariables: plain values, secret -> marker
  S->>S: rc.dispatch: markers -> secret_refs
  S->>D: insert message (no secret, no marker) + secret_refs
  A->>C: GET /jobs/next
  C->>D: claim tx: running, return message + id + refs (NULL if fork)
  C->>C: one query: named blobs; open with sealer
  alt group gone or blob does not open
    C->>D: failWhere: Failed, issue names group and variable; no job this poll
  else ok
    C-->>A: message with secrets (only in this answer)
  end
```

Pass 2 on one agent request:

```mermaid
flowchart TB
  R[POST logs / timeline / complete / artifacts commit] --> K[jobKey: dispatch id + presented job token]
  K --> Q[one query: project group blobs + run run_variables]
  Q --> O[open each; skip and log one that fails]
  O --> M[mask.New values + job token]
  M --> T[mask text fields]
  T --> W[store write behind jobGate; cut to 32 KiB]
```

### Assumptions

- The user's direction to proceed without questions covers this plan's scoping confirmation and its least-code cuts; the cuts are listed under Scope Boundaries with their reasons.
- The list route is the "read" of R4 and R16 (KTD2); no consumer before M14 needs a single-item read.
- R20's "job names the agent reports" covers nothing in practice: the agent reports step names in timeline records and no job name. KTD9 masks every text field the agent sends.
- The agent protocol version stays unchanged: the `secrets` field already exists, and the secure-file route is new on both sides of one release.
- On Windows the job's temp folder inherits the owner-only ACL the agent gives its work folder, so mode `0o600` plus that ACL meets "readable only by the agent's user" (R17).
- Expression lookups on job outputs ignore letter case, so a marker stored under the lower-cased `run_variables` name still matches `outputs['s.Token']`. U5 proves it with a test.
- A group edited between dispatch and claim delivers its new secret values with its old plain values; ADR 0019 records this as accepted.
- A condition that compares a secret variable or a secret output compares the marker. Secrets are not available to conditions (docs/variables.md), so this is documented, not fixed.

### Sequencing

```mermaid
flowchart TB
  U1[U1 migration 0008 + purposes] --> U3[U3 variable group routes]
  U1 --> U4[U4 secure file routes]
  U1 --> U5[U5 groups in a run]
  U5 --> U6[U6 claim delivery]
  U2[U2 internal/mask] --> U7[U7 pass-2 masking]
  U1 --> U7
  U4 --> U8[U8 SecureFileDownload@1]
  U3 --> U9[U9 acceptance]
  U6 --> U9
  U7 --> U9
  U8 --> U9
  U9 --> U10[U10 docs and tech debt]
```

### System-Wide Impact

- **Trust boundary:** secret values exist in plain text only in the claim answer, in the agent's memory and files, and briefly in server memory during a claim or a masker build. Every stored copy is sealed. The leader never opens a secret (KTD4, KTD5).
- **Log ingest:** each log, timeline, complete or artifact-commit request adds one indexed query, a few AES-GCM opens and one replacer build. At about 500 batches/s this roughly doubles the statement count on that path (ADR 0019).
- **Claims:** a job with no refs pays only a wider `RETURNING`. A job with refs adds one query and its opens inside the claim transaction, which holds its row locks about 1 ms longer.
- **Agents:** old agents keep working; the server masks what they miss. `SecureFileDownload@1` needs an M11 agent. The executor's `ReportClient` interface gains one method, so its test fakes change.
- **Operators:** migration 0008 is forward only. Its `ALTER TABLE dispatches ADD COLUMN` takes a brief lock under `lock_timeout`. Losing `CI_MASTER_KEY` now also loses every group secret and secure file.

### Risks

| Risk | Mitigation |
|---|---|
| A marker or value reaches a stored row through a path the plan missed | U5 tests read `dispatches.message`, `run_jobs.issues` and server step state; U9 searches every stored text column for the value, its base64 form and the marker prefix |
| `ParseMultipartForm` spills an uploaded file to disk | KTD3 forbids it; U4 code review checks the handler reads parts itself |
| The pass-2 query before the job gate lets an agent make the server open another run's secrets | The opened values are never returned, and the gate then answers `401`; this wastes work but leaks nothing |
| Moving the masker changes pass 1 | The move is a rename; the moved `mask_test.go` and the executor tests run unchanged |
| A pipeline expression rebuilds a marker to reach another run's secret output | KTD8 reads outputs only of the claiming dispatch's run; U6 tests it |

### Sources

- Repo anchors: `Sealer` in `internal/server/secrets/secrets.go`; `runVariablePurpose`, `jobKey`, `logLines`, `timelineRecords`, `runVariables` in `internal/server/api/jobroutes.go`; `agentTable`, `nextJob`, `complete` in `api/agentapi.go`; `connections`, `createConnection`, `pathConnection`, `updateConnection`, `deleteConnection` in `api/connections.go`; `inProject` in `api/environments.go`; `table`, `project`, `c.audit` in `api/server.go`; `maxBody`, `readJSON` in `api/json.go`; `failSet`, `failWhere`, `NewDispatch`, `insertDispatch`, `Claim`, `Complete`, `jobGate`, `noNUL`, `DispatchesOfRun` in `internal/server/store/dispatches.go`; `SetRunVariables` in `store/runvars.go`; `AddLogLines`, `DispatchProject` in `store/logs.go`; `JobRun` in `store/artifacts.go`; `Claim` and `New` in `internal/server/dispatcher/claim.go`; `variables`, `runVarsOf`, `conditionVars`, `mergeVariables` in `internal/server/scheduler/variables.go`; `rc.dispatch`, `jobMessage` in `scheduler/message.go`; `lookup`, `rc.pool`, `checkConnections` in `scheduler/jobs.go`; server-step input expansion in `scheduler/server.go`; `load` in `scheduler/reconcile.go`; `jobOutputs` in `scheduler/context.go`; `finish` in `internal/server/runs/create.go`; `Variable.Group` in `internal/pipeline/plan/plan.go`; `masker`, `reportCut` in `internal/agent/executor/mask.go` and `report.go`; `Run`, `prepare`, `setOutput` in `executor/executor.go`; `try` in `executor/artifacts.go`; `taskRunners` in `executor/tasks.go`; `ReportClient` in `executor/report.go`; `startAgent` in `internal/server/cli/executor_e2e_test.go`.
- Inline flow analysis found the server-side macro path (KTD6), the claim retry (KTD8) and the multipart spill (KTD3); the other gaps were closed in ADR 0019.

---

## Implementation Units

### U1. Migration 0008 and purposes

- **Goal:** the schema holds variable groups, secure files and dispatch secret refs, and every sealing purpose has one definition.
- **Requirements:** R1, R3, R15; KTD1, KTD5.
- **Dependencies:** none.
- **Files:** `migrations/0008_library.sql`, `internal/server/store/migrate_test.go`, `internal/server/secrets/secrets.go`, `internal/server/secrets/secrets_test.go`, `internal/server/api/jobroutes.go`.
- **Approach:**
  1. Header, comment style and `SET LOCAL lock_timeout` as in `0007_checks.sql`; the `dispatches` statement comes last.
  2. `variable_groups` and `secure_files` as ADR 0019 and KTD1 state, with `uploaded_by_user_id` referencing `users` and `ON DELETE SET NULL`.
  3. `dispatches.secret_refs jsonb`, nullable, with a comment that it holds names only.
  4. Purpose constants in `internal/server/secrets`; `jobroutes.go` uses the moved `runVariable.value` constant.
- **Patterns to follow:** `migrations/0007_checks.sql`; `connections_project_name_key` in `migrations/0003_git.sql`.
- **Test scenarios:**
  - The migration applies on an empty database and on one holding M10 rows, and the migration test counts the new file.
  - Two groups named `Docker` and `docker` in one project are refused; the same name in two projects is allowed. The same holds for secure files.
  - A value sealed under one purpose does not open under another.
- **Verification:** store and secrets tests pass on PostgreSQL 16.

### U2. Shared masker package

- **Goal:** the server and the agent mask with one implementation.
- **Requirements:** R19; KTD9.
- **Dependencies:** none.
- **Files:** `internal/mask/mask.go`, `internal/mask/mask_test.go` (moved from `internal/agent/executor/mask_test.go`), `internal/agent/executor/mask.go` (deleted), `internal/agent/executor/executor.go`, `executor/report.go`, `executor/logcmd.go`, `executor/artifacts.go`, `executor/tasks.go`, `executor/report_test.go`, `executor/logcmd_test.go`.
- **Approach:**
  1. Move the masker type, its methods and `maskedLogLineMax` into `internal/mask` with exported names; `reportCut` moves as `mask.Cut`.
  2. Rename every executor call site; `reportCutRunes` stays in the executor.
  3. `internal/mask` imports only stdlib and `internal/protocol`.
- **Execution note:** pure move; keep every existing masker test byte-for-byte except package and names, and run them before touching any other unit.
- **Patterns to follow:** the existing `mask.go`.
- **Test scenarios:**
  - Test expectation: none new -- behavior is unchanged; the moved `mask_test.go` and the executor's masking tests pass as they did.
- **Verification:** `go test ./internal/mask/... ./internal/agent/...` passes, with `-race`; `GOOS=windows go vet ./...` passes.

### U3. Variable group routes

- **Goal:** admins create, update, list and delete variable groups, and no response or audit row holds a secret value.
- **Requirements:** R1, R3 to R7; KTD1, KTD2; AE1.
- **Dependencies:** U1.
- **Files:** `internal/server/store/library.go`, `internal/server/store/library_test.go`, `internal/server/api/variablegroups.go`, `internal/server/api/variablegroups_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`.
- **Approach:**
  1. Store: list (by readable projects, paginated as connections), create, a row lock for update, update, delete.
  2. Handler body type maps each variable to `{value, isSecret}`; split into the `variables` column and the `secrets` map.
  3. Update per AE1 and KTD2: lock the row, open the old blob, keep the values of secrets sent without a value, refuse a new secret without a value with `422` before any write, seal again.
  4. Audit data per R6: variable names, plain values, secrets as `***`.
  5. Four routes in `table()` wrapped in `project(...)`, plus matrix rows.
- **Patterns to follow:** `api/connections.go` (list, create, path load, update, delete, audit); `connections_test.go` for audit assertions.
- **Test scenarios:**
  - Creating `docker-api-secrets` with secret `REGISTRY_TOKEN` and plain `REGISTRY_HOST` answers `201`; the response shows `REGISTRY_TOKEN` as `{"isSecret": true}` with no value; the `variables` column holds no value for it; the `secrets` blob opens to it.
  - Covers AE1. `A` keeps its value and `B` becomes `2`; adding `C` as a secret with no value answers `422` and the stored row is unchanged.
  - A create with a secret and no value answers `422`; two variable names equal ignoring case answer `422`; an empty name answers `422`.
  - A second group named `Docker-API-Secrets` in the same project answers `409`.
  - The create, update and delete audit rows hold variable names and `***` for every secret, and no secret value appears in any audit row.
  - Deleting a group that a pipeline names answers `204` (R7).
  - A Developer gets `403` on every write; a caller who cannot read the project gets `404` on `PATCH` and `DELETE` and does not see the group in the list.
- **Verification:** API and store tests pass; the matrix test covers all four routes.

### U4. Secure file routes

- **Goal:** admins upload, list and delete secure files, and no route returns content.
- **Requirements:** R1, R15 to R17; KTD1 to KTD3, KTD10.
- **Dependencies:** U1.
- **Files:** `internal/server/store/library.go`, `internal/server/store/library_test.go`, `internal/server/api/securefiles.go`, `internal/server/api/securefiles_test.go`, `internal/server/api/server.go`, `internal/server/api/matrix_test.go`.
- **Approach:**
  1. Store: list metadata (never `content`), insert, delete.
  2. Upload per KTD3: read the `project`, `name` and `file` parts in order through the multipart reader; check the name per KTD10; seal; insert; audit `{project, name, size}`. The TD-65 shortcut comment sits here.
  3. Three routes in `table()` wrapped in `project(...)`, plus matrix rows.
- **Patterns to follow:** `api/connections.go`; `inProject` in `api/environments.go`.
- **Test scenarios:**
  - Uploading `release.keystore` answers `201` with id, name, size, upload time and uploader; the `content` column does not equal the file and opens to it.
  - A file of 1 MiB plus one byte answers `413` and stores nothing; a file of exactly 1 MiB is stored.
  - A second upload named `Release.Keystore` answers `409`.
  - A request without a `name` or a `file` part, or one that is not multipart, answers `400`.
  - The names `../x` and `a/b` answer `422` and store nothing.
  - The list shows metadata only; the upload and delete audit rows hold name and size and no content.
  - A Developer gets `403` on upload and delete; a caller who cannot read the project gets `404` on delete.
- **Verification:** API and store tests pass; the matrix test covers all three routes.

### U5. Groups in a run

- **Goal:** a run checks its groups at creation, and each dispatch stores plain group values and secret refs, never a secret value.
- **Requirements:** R8 to R14; KTD4 to KTD7; AE2, AE3, AE4.
- **Dependencies:** U1.
- **Files:** `internal/pipeline/plan/plan.go`, `internal/pipeline/plan/plan_test.go`, `internal/server/runs/create.go`, `internal/server/runs/create_test.go`, `internal/server/scheduler/variables.go`, `internal/server/scheduler/variables_test.go`, `internal/server/scheduler/jobs.go`, `internal/server/scheduler/message.go`, `internal/server/scheduler/message_test.go`, `internal/server/scheduler/reconcile.go`, `internal/server/scheduler/server_test.go`, `internal/server/store/dispatches.go`, `internal/server/store/dispatches_test.go`, `internal/server/store/library.go`, `internal/server/store/runvars.go`, `internal/server/store/runvars_test.go`.
- **Approach:**
  1. `plan.Plan` group-names helper (KTD4).
  2. `finish` adds the R9 check with the TD-64 shortcut comment.
  3. `runVars` gains the loaded groups; `runVarsOf` loads them per KTD4 and carries the TD-66 shortcut comment; `mergeVariables` takes the map and expands groups per KTD5.
  4. `rc.variables` fails a value that contains a marker but is not one, and `lookup` hides markers (KTD6).
  5. `NewDispatch.SecretRefs` inserted by `insertDispatch`; `rc.dispatch` splits markers into it before `jobMessage` (KTD5).
  6. A store read of the run's secret output names, and `load` adds their markers (KTD7).
- **Execution note:** start with a failing scheduler test that a group secret's value and marker are absent from `dispatches.message`.
- **Patterns to follow:** the pipeline-resource check in `finish`; `newSim`-style scheduler tests; `store.SetRunVariables` for seeding secret outputs in tests.
- **Test scenarios:**
  - Covers AE2. A Plan naming group `missing` is refused at run creation with a diagnostic naming `missing`; a group of the same name in another project does not satisfy it.
  - Covers AE3. With `X=a`, then group `g` holding `X=b`, then job-level `X=c`, the dispatched message has `X=c`; without the job entry it has `X=b`.
  - A group secret `S` and plain `P` produce a message with `P` in `variables`, no `S` anywhere in the message, and `secret_refs` `{"S": {"group": "g", "name": "S"}}`; a pipeline with no group stores `secret_refs` `NULL` and runs no group query.
  - Covers AE4. A job of stage `Build` (group `ci`) has refs for `ci` only; a job of `Deploy` has refs for `prod`.
  - A later plain `S` entry after the group replaces the secret: no ref, and `S` is plain.
  - A group deleted before the job dispatches fails the instance with an issue naming the group.
  - `$[ format('{0}-x', variables.S) ]` and `$[ upper(variables.S) ]` each fail the instance with the whole-value message, and the reconcile commits.
  - `T: $[ variables.S ]` maps it as the ref `{"T": {"group": "g", "name": "S"}}`.
  - A `pool: server` job whose task input holds `$(S)` sees `$(S)` as written, and its stored state holds no NUL.
  - A dependent job mapping `$[ dependencies.A.outputs['login.Token'] ]` from a secret output gets the ref `{"dispatch", "step": "login", "name": "token"}`; a job that does not map it gets none.
  - A condition reading a variable of a missing group is evaluated without error.
- **Verification:** plan, runs, scheduler and store tests pass on PostgreSQL 16, with `-race` on `scheduler`.

### U6. Claim delivery

- **Goal:** the agent receives a job's secrets in the claim answer only, and a missing or unreadable source fails the job by name.
- **Requirements:** R2, R11 to R14; KTD8; AE2, AE5.
- **Dependencies:** U5.
- **Files:** `internal/server/store/dispatches.go`, `internal/server/store/dispatches_test.go`, `internal/server/store/library.go`, `internal/server/store/library_test.go`, `internal/server/dispatcher/claim.go`, `internal/server/dispatcher/claim_test.go`, `internal/server/api/server.go`.
- **Approach:**
  1. `store.Claim` returns the dispatch id and refs with the message (KTD8); update its callers.
  2. A store read of the sealed sources for a dispatch's refs, in one query (groups of its project, outputs of its run), with a missing source reported by name.
  3. `dispatcher.New` takes the sealer; `api/server.go` passes `o.Sealer`.
  4. `Dispatcher.Claim` opens, sets `secrets`, or fails the dispatch and returns no job (KTD8).
- **Patterns to follow:** `failWhere`; `claim_test.go` fixtures.
- **Test scenarios:**
  - A claimed dispatch with a group ref returns `secrets` `{"S": "<value>"}`, while `dispatches.message` still holds no `secrets` value.
  - A claimed dispatch with a secret-output ref returns the output's value under its variable name.
  - Covers AE5. A fork run's dispatch with refs returns `secrets` `{}` and keeps the plain `P` in `variables`.
  - Covers AE2. A group deleted between dispatch and claim fails the dispatch with an error issue naming `g`, and the claim returns no job.
  - A secret removed from its group, or made plain, between dispatch and claim fails the dispatch with an issue naming the group and the variable.
  - A ref that names a secret output of another run is not delivered, and the dispatch fails naming the variable.
  - A blob sealed under another key fails the dispatch with a message that names the group and holds no value.
  - A dispatch without refs is claimed exactly as before.
- **Verification:** store and dispatcher tests pass, with `-race`.

### U7. Pass-2 masking

- **Goal:** the server stores no whole secret value, in any of the four forms, from any agent text.
- **Requirements:** R19, R20; KTD9; AE7.
- **Dependencies:** U1, U2.
- **Files:** `internal/server/store/library.go`, `internal/server/store/library_test.go`, `internal/server/api/jobroutes.go`, `internal/server/api/agentapi.go`, `internal/server/api/artifacts.go`, `internal/server/api/jobroutes_test.go`, `internal/server/api/agentapi_test.go`, `internal/server/api/artifacts_test.go`.
- **Approach:**
  1. A store read of the sealed group blobs of a dispatch's project and the sealed `run_variables` of its run, one query.
  2. `Server.masker` per KTD9.
  3. `logLines`, `timelineRecords`, `complete` and `commitArtifact` mask before their store call.
- **Patterns to follow:** `DispatchProject` in `store/logs.go` for the project join; `jobroutes_test.go` fixtures.
- **Test scenarios:**
  - Covers AE7. A log batch holding the group secret and its base64 form, and a timeline record whose issue quotes it, are stored with `***` in each place.
  - The query-escaped and path-escaped forms of a secret with a space and a slash are masked.
  - A secret set at runtime and stored in `run_variables` is masked in a later batch of the same run.
  - The presented job token in a log line is masked.
  - A step name holding the secret, a complete issue message, and a plain output value holding it are stored masked.
  - An artifact committed with a `properties` value holding the secret stores `***` in `artifacts.properties`.
  - A group edited mid-run has its new secret masked on the next batch.
  - A line of 40 KiB with a secret across the 32 KiB mark is stored without any part of the secret.
  - A blob that does not open is skipped and logged without its bytes, and the batch is stored.
- **Verification:** API and store tests pass, with `-race` on `internal/server/api`.

### U8. SecureFileDownload@1

- **Goal:** a job downloads a secure file its own step names, and nothing else.
- **Requirements:** R2, R14, R17, R18; KTD10; AE6; F2, F3.
- **Dependencies:** U1, U4.
- **Files:** `internal/protocol/protocol.go`, `internal/server/store/library.go`, `internal/server/store/library_test.go`, `internal/server/api/agentapi.go`, `internal/server/api/jobroutes.go`, `internal/server/api/jobroutes_test.go`, `internal/agent/client.go`, `internal/agent/client_test.go`, `internal/agent/executor/report.go`, `internal/agent/executor/securefile.go`, `internal/agent/executor/securefile_test.go`, `internal/agent/executor/artifacts_test.go`.
- **Approach:**
  1. Protocol request and response types for the route.
  2. The gated store statement per KTD10.
  3. The agent route in `agentTable` and its handler: open, answer, `404` or `422`.
  4. `Client.SecureFile`, and the method on `ReportClient` and its test fakes.
  5. The task in `taskRunners`, with the TD-67 shortcut comment.
- **Patterns to follow:** `JobRun` in `store/artifacts.go` for `jobGate` reuse; `Client.Resolve` and `runArtifactDownload` for the agent side.
- **Test scenarios:**
  - Covers F2. A job whose step names `release.keystore` downloads it; the file holds the uploaded bytes, has mode `0o600` on Linux, and `$(<step>.secureFilePath)` points to it.
  - The same step naming the file by its id downloads it.
  - Covers AE6. The job's token asking for `b.keystore`, which no step names, answers `404`, and the step fails without retrying.
  - Covers F3. A fork run's job asking for a file its step names answers `404`.
  - A file deleted after the run started answers `404`, and the step fails naming the file.
  - A blob that does not open answers `422`, and the step fails with a message naming the file.
  - After the job ends, whatever its result, the file is gone from the temp folder.
- **Verification:** store, API, agent and executor tests pass, with `-race` on `executor`; `GOOS=windows go vet ./...` passes.

### U9. Acceptance

- **Goal:** prove the roadmap Accept-when and R21 end to end.
- **Requirements:** R21; Success Criteria; KTD11; F1, F2.
- **Dependencies:** U3, U6, U7, U8.
- **Files:** `internal/server/cli/secrets_e2e_test.go`, `internal/server/cli/executor_e2e_test.go`.
- **Approach:**
  1. `startAgent` gains a variant that takes a message rewrite; the plain form passes none.
  2. Real server, database and in-process agent as in `TestExecutorAcceptance`. The admin creates group `docker-api-secrets` with secret `REGISTRY_TOKEN` and uploads `release.keystore` through the API.
  3. A two-job pipeline. Job `A` maps `REGISTRY_TOKEN` through `env`, echoes it plainly and in base64, sets it as a secret output, and runs `SecureFileDownload@1` and checks the file exists. Job `B` depends on `A`, maps the output and echoes it.
  4. The agent runs with the KTD11 rewrite.
- **Patterns to follow:** `TestExecutorAcceptance`, `startAgent`, `waitSucceeded`, `gitE2E.call`.
- **Test scenarios:**
  - The run succeeds, and job `B` printed the secret output (its stored line is `***`).
  - A search for the value and its base64 form in `log_lines.text`, `runs.plan`, `dispatches.message`, `timeline`, `run_jobs.issues`, `dispatches.issues`, `dispatches.outputs`, `artifacts.properties` and `audit_log.data` returns 0 rows, and none holds the marker prefix.
  - The group's `GET` list response holds no value for `REGISTRY_TOKEN`.
- **Verification:** `TestSecretsAcceptance` passes with `pipelines-testdb` and `pipelines-tests3` running.

### U10. Documentation and tech debt

- **Goal:** the docs describe what M11 built and close the open items it settled.
- **Requirements:** KTD12; Sources.
- **Dependencies:** U9.
- **Files:** `docs/security.md`, `docs/variables.md`, `docs/yaml-reference.md`, `docs/api/rest.md`, `docs/api/agent-protocol.md`, `docs/logging-commands.md`, `docs/rbac.md`, `docs/configuration.md`, `docs/architecture.md`, `docs/tasks/SecureFileDownload.md`, `docs/tasks/README.md`, `docs/artifacts-and-redeploy.md`, `docs/roadmap.md`, `docs/tech-debt.md`, `docs/adr/0019-secrets-variable-groups-and-secure-files.md`, `README.md`.
- **Approach:**
  1. security.md: sections 1, 2 and 5 and the threat row in present tense; pass 2 is live; the fork rule covers secrets and secure files. A threat row and a checklist line say that environment checks do not gate variable groups or secure files: any branch of any pipeline in the project receives them, so deployment credentials belong in a project whose repositories only trusted people can push to (TD-64).
  2. variables.md: settle the group-order TBD (R10), the `${{ }}` TBD and the authorization TBD (TD-64); secret outputs reach later jobs that map them; secret markers in conditions.
  3. rest.md: both sections with their routes, bodies and errors; remove the CRUD TBD; no single-item reads.
  4. agent-protocol.md: `secrets` is filled at claim; the secure-file route; the server's second pass.
  5. SecureFileDownload.md: implemented; the pipeline rule points to TD-64; `retryCount` and `socketTimeout` point to TD-67.
  6. architecture.md: the `secure_files` row reads PostgreSQL, sealed; the secrets row reads live.
  7. tech-debt.md: TD-64 to TD-67 added; TD-03 reworded per KTD12; the M11 row of the milestone table.
  8. ADR 0019: status implemented; amend the group marker to carry its variable, the claim's output read to the dispatch's own run, the NUL guard, the claim's no-retry failure, and `commitArtifact` among the pass-2 handlers. roadmap.md and README: M11 done.
- **Test expectation:** none -- documentation; the brand-word lint and the link checks in `make lint` cover it.
- **Verification:** no "TBD" this plan settles and no "M11" future tense remains in the docs; `make lint` passes.

---

## Verification Contract

| Gate | Command (through `MSYS_NO_PATHCONV=1 scripts/dev.sh …`) | Applies to |
|---|---|---|
| Format | `gofmt -l .` prints nothing | all units |
| Modules | `go mod tidy -diff` prints nothing (no new dependency) | all units |
| Vet | `go vet ./...` and `GOOS=windows go vet ./...` | all units |
| Lint | `make lint` (staticcheck, brand words, license and NOTICE, links) | all units |
| Tests | `go test ./...` with `pipelines-testdb` and `pipelines-tests3` running (`CI_REQUIRE_DB=1`, `CI_REQUIRE_S3=1`) | all units |
| Race | `go test -race` on `internal/mask`, `internal/agent/executor`, `internal/server/api`, `store`, `scheduler`, `dispatcher` | U2 to U8 |
| Acceptance | `TestSecretsAcceptance` (U9) | U9 |

---

## Definition of Done

- Every unit's test scenarios exist and pass, and every gate above is green.
- The roadmap Accept-when holds through U9: a search for the secret value in `log_lines`, the Plan and the timeline returns 0 rows, with the agent's own masking off.
- `internal/agent/executor/mask.go` is gone, and the agent and server mask through `internal/mask`.
- Each shortcut has a `// shortcut: … (TD-nn)` comment and a `docs/tech-debt.md` row (TD-64 to TD-67), and TD-03 is reworded.
- No dead or experimental code from abandoned approaches remains in the diff.
- `ce-simplify-code` and `ce-code-review` ran and their accepted findings are applied; then M11 is committed and pushed to `origin main`.
