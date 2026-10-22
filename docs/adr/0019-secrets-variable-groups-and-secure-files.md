# ADR 0019: Library secrets are sealed per project, join a job's message only at claim, and every agent-sent text is masked again before it is stored

> Status: implemented in milestone M11. Refines [ADR 0014](0014-git-mirrors-proxy-and-trigger-queue.md) and [ADR 0016](0016-agent-executor-spool-and-job-reports.md).

This record explains how M11 stores variable groups and secure files, how a group's secret values reach a job without being written to any row in plain text, how an agent downloads a secure file, and how the server masks what agents send. It is for anyone changing the library routes, the variable merge, the claim, the agent job routes or the masker. The product rules are in the plan ([2026-10-22-2102](../plans/2026-10-22-2102-feat-secrets-library-and-secure-files-plan.md)); the user-facing rules are in [variables.md](../variables.md) and [security.md](../security.md).

**Status:** Accepted (2026-10-22); implemented in M11, with the refinements listed under "As built"

## Context

- ADR 0014 added the sealer: AES-256-GCM under `CI_MASTER_KEY`, a version byte, and a purpose string as additional data. It seals `connection.auth`, and since M8 `runVariable.value`. Every replica has it: `serve` refuses to start without the key.
- ADR 0016 masks on the agent only. The masker is seeded with `msg.Secrets`, the job token and the agent secret, and the server stores lines as sent (TD-03). Secret output variables are sealed in `run_variables` but never reach a later job.
- The job message has carried an empty `secrets` map since M7. `dispatches.message` stores it in plain JSON, and the claim returns it with the envelope added.
- The compiler already parses `- group: <name>` into `plan.Variable{Group}`; `mergeVariables` skips it. A fork run's dispatch is marked by `fork_environments IS NOT NULL` (ADR 0018).
- Scale: about 500 agents, each sending at most one log batch per second, so up to about 500 batches/s across replicas. M11 adds no Go dependency.

## Decision

**Storage**

- Migration `0008_library.sql` adds `variable_groups` (project, name, `variables` jsonb, `secrets` bytea) and `secure_files` (project, name, plain `size`, sealed `content`, uploader, time). Names are unique per project without regard to case, as connections are (R3, R15).
- `variables` holds the API shape: plain values, and each secret as `{"isSecret": true}` with no value. `secrets` is one sealed JSON object `{name: value}` per group, `NULL` when the group has none. A claim or a masker build opens one blob per group.
- The sealer is the envelope (R1). M11 adds purposes, not a second format: `variableGroup.secrets` and `secureFile.content`. Both, and the moved `runVariable.value`, are constants in `internal/server/secrets`.
- A secure file is sealed in PostgreSQL and capped at 1 MiB (R15, TD-65).

**Library routes**

- `/api/variable-groups` and `/api/secure-files` follow the connection routes: read at `*.read`, write at `secrets.manage`, judged in the row's project, and audited inside the write transaction (R4, R16). No new permission.
- A group update replaces the whole map. A secret sent as `{"isSecret": true}` keeps its stored value; a new secret with no value is `422` and nothing changes (R5). The name is fixed after create.
- Audit rows list variable names with every secret value as `***`; secure-file rows hold name and size only (R6, R16). Deleting a group is allowed while pipelines name it (R7).
- An upload is `multipart/form-data` read through `http.MaxBytesReader`; over 1 MiB is `413`, a duplicate name `409`. No route returns a file's content to a user.

**Groups in a run**

- Run creation refuses a Plan that names a group missing from the pipeline's project, with a diagnostic naming it (R9). The lookup is keyed by that project, so another project's group cannot match.
- The scheduler never opens a secret. `runVarsOf` loads each group's name and `variables` only, and `mergeVariables` expands a group at its list position through the existing `set`. Plain values go in as values; a secret goes in as the marker `\x00secret\x00group\x00<name>`. Later entries and deeper scopes overwrite it as for any variable (R8, R10). A group gone at dispatch fails the instance through `rc.fail` (R11). A value that only contains a marker fails the instance.
- A dependency's secret output is a marker too: `load` reads the `run_variables` names (never the bytes) and puts `\x00secret\x00out\x00<dispatch>\x00<step>\x00<name>` under the output's key, so the existing `$[ dependencies… ]` mapping works (R12).
- `rc.dispatch` moves every marker out of the variables into a new column `dispatches.secret_refs` (names only) before it builds and stores the message (R13). The stored message stays the agent's message minus the envelope. An agent cannot forge a marker: stored outputs have NUL removed.

**Claim**

- `store.Claim` also returns `secret_refs`, the fork flag and the run's project. When refs exist and the run is not a fork, the dispatcher reads the named group blobs and `run_variables` rows in one query, opens them, and sets `secrets` in the returned JSON only (R12). The value exists only in the `no-store` HTTP answer. The agent needs no change: it already masks and exposes `msg.Secrets`.
- A group that is gone, or a blob that does not open, fails the dispatch in the claim transaction through `failWhere`, with a message that names the group and quotes no value, and no job is returned (R2, R11).
- A fork run's refs are ignored, so `secrets` is `{}` and `$(S)` stays as written; its plain group values are already in the message (R14).

**Secure files on the agent**

- `POST /api/agent/v1/dispatches/{id}/secure-file` answers `{"name", "content"}` with base64 content, so the agent reuses `Client.do`. One store statement reuses `jobGate`, joins the run's project, requires `fork_environments IS NULL`, and requires a `SecureFileDownload` step of the stored message whose `secureFile` input names the file (R18). Anything else is `404`; a blob that does not open is `422` naming the file (R2).
- `SecureFileDownload@1` writes the file to the job's temp folder with mode `0o600` and sets `secureFilePath`. The temp folder is already emptied at job end (R17).

**Pass-2 masking**

- The masker core moves from `internal/agent/executor` to a neutral `internal/mask`, so both passes use one rule and the server does not import agent code.
- Before `logLines`, `timelineRecords` and `complete` store anything, the server builds a masker per request from one query: the project's group secrets and the run's `run_variables`, plus the presented `X-Job-Token`, which is the only copy of the token the server holds (R19). It masks log text, step names, issue messages and plain output values, each value in the agent's four forms (R20). Masking runs before the 32 KiB cut, so a cut can split only `***`.
- A blob that does not open is logged without its bytes and skipped: failing the write would only lose the agent's logs.
- No cache. Each batch costs one indexed query and a replacer build, and a group edited mid-run is masked on the next batch on any replica.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Seal the job's secret values into the dispatch row at dispatch | Low | A second sealed copy per job, and a group deleted after dispatch would still be delivered, against R11. |
| Do the whole group merge at claim | High | The dispatcher has no expression contexts; it would re-implement `mergeVariables` and scope order. |
| `secretRefs` as a key inside `message`, stripped at claim | Low | Breaks the rule that the stored message is the agent's message minus the envelope. |
| A row per group variable | Medium | More rows, joins and opens per claim and per batch; the `variables` jsonb already is the API shape. |
| A per-value data key wrapped by the master key | Medium | No gain while the master key lives in the same process; it belongs with a KMS (TD-07). |
| Bind the purpose to the row id | Low | Connections and run variables use fixed purposes, and a database writer can rewrite Plans anyway. Revisit with TD-07. |
| Deliver every secret output of every dependency | Low | Gives a job secrets it never mapped, against R12. |
| Server imports `internal/agent/executor` for the masker | Low | Pulls agent code into the server binary. |
| A pass-2 cache per replica | Medium | Needs cross-replica invalidation, itself a query, to save a few opens at about 500 batches/s. |
| Secure files in the object store | High | Needs chunked streaming encryption for no v1 need (TD-65). |
| Raw `application/octet-stream` download | Low | Needs a new client path; base64 JSON reuses `Client.do`, and the 1 MiB cap keeps the overhead small. |

## Consequences

**Positive**

- No stored row holds a secret value in plain text: the Plan and the stored message carry names, and values exist only sealed or in the claim answer (R13, R21).
- A deleted group, a lost key or a fork run fails closed, by name, without quoting a value.
- An old or faulty agent can no longer store an unmasked whole secret: the server masks every text it stores (closes the server side of TD-03).
- The leader never opens a secret, and pass 2 keeps no cross-replica state.

**Negative**

- Every log batch adds one query and a masker build. A claim with refs holds its row locks about 1 ms longer.
- A group edited between dispatch and claim delivers its new secret values but its old plain values: the merge was fixed at dispatch, the secrets are read at claim.
- A condition that compares a secret output compares the marker. Secrets are not available to conditions, so this is documented, not fixed.
- The project is the boundary: any pipeline of a project may use any of its groups and secure files (TD-64).
- Secure files are capped at 1 MiB and live in PostgreSQL (TD-65).
- Pipeline-settings variables still cannot be secret (TD-66).
- `SecureFileDownload@1` does not honour a runtime macro in `secureFile`, because the gate compares the stored input, nor `retryCount` and `socketTimeout` (TD-67). Template parameters and `${{ }}` work.
- Key rotation is still missing (TD-07), and a substring or another encoding of a secret is still not masked (TD-03 stays open for that).

## As built

M11 follows the decision above, with these refinements:

- A group marker names its variable and both markers end with a NUL:
  `\x00secret\x00group\x00<group>\x00<name>\x00` and
  `\x00secret\x00out\x00<dispatch>\x00<step>\x00<name>\x00`. A value with text after a marker
  is therefore not a marker, and fails the instance as any value that only contains one.
- Secrets stay out of the server's own uses: `lookup` treats a value holding a NUL as unset, so a
  condition, a pool name or a `pool: server` input never sees a marker or a value.
- `store.Claim` returns `secret_refs` only, as `NULL` for a fork run's dispatch; the project and
  the run come from the dispatch inside the one query that reads the blobs, and that query reads
  `run_variables` of the dispatch's own run only.
- A secret that cannot be read at claim fails the dispatch with the new issue code
  `SecretMissing`, naming the variable and its source. The dispatch is not retried.
- Pass 2 also masks the text properties of an artifact `commit`. Each text is masked whole before
  the cut, with the masker's `Mask`, so a cut line can split only `***`.
- The secure-file route answers a wrong job token with `401 job_token_invalid`, as every job
  route does; every other refusal is `404`.

## Revisit when

- Teams need to limit a group or file to some pipelines: a grant table changes the run-creation, claim and secure-file predicates and nothing else (TD-64).
- A secure file must exceed 1 MiB: chunked AES-GCM in the object store and a presigned URL, as artifacts do (TD-65).
- Pipeline settings need secrets: reuse the `variables` plus sealed `secrets` split and the marker path (TD-66).
- A KMS arrives: a two-key `Open` under the version byte and a re-seal pass over every sealed column (TD-07).
- Log ingest p99 regresses or projects hold hundreds of secrets: a per-replica pass-2 cache keyed by run, checked by a stamp query.
