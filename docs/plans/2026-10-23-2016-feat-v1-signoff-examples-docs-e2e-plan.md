---
title: M15 v1 sign-off - examples, docs, end-to-end harness and residual risks - Plan
type: feat
date: 2026-10-23
topic: v1-signoff-examples-docs-e2e
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# M15 v1 sign-off - examples, docs, end-to-end harness and residual risks - Plan

## Goal Capsule

- **Objective:** After M15, v1 can be signed off. One command proves that the platform builds, gates, deploys, halts and redeploys a real multi-stage pipeline on real containers. Every user and operator document describes the code as it is. Every residual risk that earlier milestones left for sign-off is either fixed or recorded with a reason.
- **Product authority:** docs/roadmap.md "M15: Examples, docs, end-to-end harness" and its "End-to-end scenario", then docs/tech-debt.md (TD-12 and the Rules), then the coordinator's brief of 2026-10-23, which lists the residual risks. The run is headless: the user directed that no question be asked, so every decision below is settled from the docs and the code.
- **Means:** a container harness with a Go driver (KTD1), two docs-against-code tests (KTD8, KTD9), one careful read of the remaining prose, and small local fixes for the residual risks (KTD10-KTD15).
- **Stop conditions:** stop and report if a fix needs a new Go module or npm package, a change to a shipped migration, or touching any Docker object without the `pipelines-e2e=1` label.
- **Finish and ship:** `ce-work` implements U1-U12, runs the Verification Contract, then commits once and pushes to `origin main` (R35).
- **Open blockers:** none.
- **Execution profile:** Go builds and tests run only through `MSYS_NO_PATHCONV=1 scripts/dev.sh ...` in `golang:1.27`, and JavaScript only through `scripts/web.sh`. The test containers `pipelines-testdb` and `pipelines-tests3` run on network `pipelines-dev` with tmpfs. Every data and scratch directory lives under `bin/`. No new Go module and no new npm package.

---

## Product Contract

### Summary

M15 adds `test/e2e/run.sh`, which runs the roadmap's nine-step end-to-end scenario against the server image, three containerised Linux agents, PostgreSQL, the object store and a local git host. It also reconciles the docs with the code, with tests that keep the route and environment-variable lists from drifting again. Six cheap residual risks are fixed: the server HttpRequest pool, cache key errors and stalled transfers, the log viewer's endless reconnect, secure-file refs made of digits, the duplicated LISTEN loop, and agent tests that fail on Windows. The other three get tech-debt rows with reasons.

### Problem Frame

Each milestone so far proved itself with in-process acceptance tests (`internal/server/cli/*_e2e_test.go`). These tests start the server and agents inside one Go test process. No run has yet put the shipped server image, the real `ci-agent` binary, the object store and a git host in separate containers and driven the whole roadmap scenario through them. The M15 acceptance line, "the full end-to-end scenario passes", is still unmet.

The docs were written ahead of the code (TD-12). 163 pages outside `docs/plans/` and `docs/adr/` still carry "Status: design specification (Phase A). Not implemented yet." Some of those pages describe shipped features. Others describe post-v1 work, and nothing on the page says so. The roadmap still names `releases.approve` and the Approvals inbox, which M14b replaced with `approvals.decide` and approvals decided on the run page. agents.md and configuration.md still carry "TBD (M15)" for the externals folder and checksums, which have no code at all.

Earlier milestones also left known risks for sign-off. A `pool: server` HttpRequest can hold one of 16 workers for a whole job timeout, and a request the full queue drops waits `timeoutSeconds` + 30 s before it is sent again. A cache key over an unreadable file fails the step, although the task page promises that a cache problem is only a miss. A stalled cache transfer hangs until the job times out. The log viewer reconnects every 5 s forever after a permanent 404. A secure-file ref of `42` matches both the file named `42` and the file with id 42, and which one wins is undefined.

---

### Key Decisions

- **The M3 golden test already meets M15 step 1.** `TestExamples` in `internal/server/compiler/examples_test.go` compiles every `examples/*/pipeline.yml`, plus caller fixtures for templates that no example calls, and compares each Plan byte for byte. Every file under `examples/templates-repo/` is reached. M15 adds nothing here unless the docs pass finds an uncovered file. Governs R1, R2.
- **`run.sh` orchestrates; a Go driver asserts.** The shell script builds the images, starts the containers and tears them down. The scenario's assertions live in a Go test that runs only when `run.sh` sets its environment variable, through `scripts/dev.sh` joined to the e2e network. This follows the `CI_WEB_E2E` pattern of `TestWebHarness`. Rejected: shell assertions over curl, which need `jq` or fragile parsing; and another in-process test, which would not exercise the image, the binary or the network. Governs R3-R6.
- **Self-approval is checked on a run that a user queued.** A run started by a trigger has no requester (TD-59), so the 409 can only appear on a run a person queued. That person must also be an eligible approver, or the 403 check fires first. Governs R9.
- **The scenario starts with a successful baseline run.** Step 7 redeploys "the older successful run". In the roadmap's order, steps 5 and 6 both end failed, so without a baseline there would be nothing to redeploy. Governs F1, R8-R14.
- **Route and environment-variable drift gets a test. The rest of the prose gets one careful read.** These two lists are mechanical contracts that integrators and operators depend on. The repo already tests docs this way: docs/rbac.md against the permission catalogue, and task pages against their manifests. Prose has no such test. Governs R17, R18, R21.
- **Externals are not in v1.** No code serves `/api/agent/v1/externals/{name}` or reads `CI_EXTERNALS_DIR`. configuration.md already tells Windows operators to install Git for Windows. Building the download now is scope that v1 does not need. Governs R20.
- **Six risks are fixed and three are deferred.** A risk is fixed when the fix is small and breaks a documented promise or wastes a shared resource. It is deferred when the fix needs infrastructure that v1 does not have (shared assets across replicas, an elevated Windows host) or would rewrite shipped migrations. Governs R23-R32.
- **A `pool: server` attempt waits at most 300 s.** The leader has 16 workers in total. Without a cap, 16 slow endpoints could block every server request in the fleet for a full job timeout: 60 min by default, and up to 30 days for a `pool: server` job. 300 s still covers slow deployment hooks. Governs R23.
- **A secure-file ref matches by name first.** Rejected: refusing all-digit names at upload, which would strand files that already exist; and matching by id first, which would let id 42 hide a file named `42`. Governs R27.
- **New all-digit secure-file names are refused.** Name-first would let anyone allowed to upload in the project (an Own-scope grant is enough) take over a ref that means an id, by uploading a file with that number as its name. Refusing only new names strands no existing file. Governs R36.
- **One commit for M15, pushed to `origin main`** (session-settled: user-directed — chosen over the roadmap's working rule that milestone commits are not pushed: the user directed commit and push after M15). Governs R35.

---

### Requirements

**Examples**

- R1. Every pipeline and template under `examples/`, except `examples/plugins/` (post-v1), compiles against the real compiler. `make test` checks each one against a stored golden Plan.
- R2. `examples/environment-checks/production.json` stays covered by the checks test. `examples/README.md` loses its Phase A status line.

**End-to-end harness**

- R3. `test/e2e/run.sh` runs the end-to-end scenario of docs/roadmap.md on this host. The stack is PostgreSQL 16, the S3-compatible store, the server image built from `deploy/server.Dockerfile`, a git host serving local bare repos, and three Linux agents, each in its own container running the real `ci-agent` binary.
- R4. Everything `run.sh` creates belongs to it: containers, network and volumes carry an e2e prefix distinct from `pipelines-dev`, `pipelines-testdb` and `pipelines-tests3`. Scratch files, keys, certificates and logs live under `bin/e2e/`, and the PostgreSQL data is on tmpfs.
- R5. `run.sh` removes what it created when it exits, pass or fail. On a failure it keeps the server, agent and git host logs under `bin/e2e/`.
- R6. `run.sh` needs only bash and Docker on the host. It builds Go only through `scripts/dev.sh`, exits 0 on a pass, and on a failure exits non-zero naming the failed scenario step. `make test` never runs it.
- R7. Each agent registers with `ci-agent configure` and a registration token into pool `linux-docker-builds` and environment `production`, with tags `docker,orders` (scenario step 1).
- R8. A push to the app's bare repo reaches the server as a `generic-git` webhook with a valid HMAC and starts a run. The build runs on an agent and publishes `image-ref` (scenario steps 2 and 3).
- R9. The production approval enforces who may decide (scenario step 4). A Developer's approve gets 403. A requester who is an eligible Release Manager gets 409 on their own run. Another Release Manager's approve releases the stage.
- R10. In a rolling deploy with `maxParallel: 1`, a deploy script that fails on agent 2 skips agent 3. `on.failure` runs on agent 2, and the run fails (scenario step 5).
- R11. Killing agent 1's container in the middle of a step fails its dispatch with `AgentLost` within 60 s and halts the rolling deploy (scenario step 6). Agent 1 is back online before the redeploy.
- R12. A redeploy of the baseline run has no Build stage and no `checkout: self`. It verifies the historic sha256 and needs approval again (scenario step 7).
- R13. A secret variable that the pipeline uses never appears in log rows, the stored Plan or the timeline of any scenario run (scenario step 8).
- R14. A run from a feature branch is blocked by the environment's branch control (scenario step 9).
- R15. The scenario's pipeline, templates and scripts are e2e fixtures modelled on the examples. Their deploy scripts need no Docker daemon inside the agent container.

**Docs aligned with the code**

- R16. No page outside `docs/plans/` and `docs/adr/` keeps the Phase A status line. Each status says what v1 implements. Pages about post-v1 work say they are not in v1: the task pages outside the Tier 1 catalogue, `plugin-sdk.md` and `docs/migration/`.
- R17. `docs/api/rest.md` and `docs/api/agent-protocol.md` document exactly the routes the server serves. A test compares the documented method-and-path set with the route tables, in both directions.
- R18. `docs/configuration.md` lists exactly the environment variables that the server and the agent read. A test checks this in both directions.
- R19. docs/roadmap.md matches what shipped. The M10 text and the UI checks use `approvals.decide` and approvals on the run page, with no Approvals inbox. M14b and M15 have "Done" entries. The working rules match practice: one commit per milestone, pushed to `origin main`. O5 is recorded as settled without naming an address. The Windows check is marked as not run, pointing to TD-13. docs/architecture.md stops naming `releases.approve`.
- R20. Each "TBD (M15)" is settled. v1 has no externals download, so Windows agents need Git for Windows on PATH. The externals route and `CI_EXTERNALS_DIR` are documented as post-v1 under a new TD row, and the checksums of downloaded agent binaries fold into TD-16.
- R21. Every page in docs/*.md, docs/api/*, docs/tasks/README.md, docs/web-ui.md and README.md is read against the code. Each statement about behaviour the code does not have is corrected. README's quick start works as written against `deploy/docker-compose.yml`.
- R22. The brand lint passes over every new and changed file. No third-party CI product name appears outside `docs/migration/` and `internal/server/gitprovider/kinds.go`, and the product name of the `ms-git-repos` host appears nowhere.

**Residual risks: fixed**

- R23. In `pool: server`, an `HttpRequest@1` attempt waits at most 300 s, whatever `timeoutSeconds` says, and the task page states the cap. When the full queue drops a request, it is sent again at the step's next reconcile, not after `timeoutSeconds` + 30 s.
- R24. When a `PipelineCache` key or restore-key segment names files that cannot be walked or read, the restore is a logged miss and the step succeeds. Nothing is saved under that key.
- R25. Each cache download and upload attempt has a deadline that grows with the entry size. A stalled transfer therefore ends as a miss on restore, or a warning on save, well before the job timeout.
- R26. When the log stream closes and the log turns out to be permanently unavailable (403 or 404), the log viewer stops reconnecting and says so. A 401 still goes to Login, and any other failure retries every 5 s as today.
- R27. A secure-file ref matches a file of the project by name (any letter case) first. A ref of digits matches by id only when no file has that name. Every place that resolves the ref applies this rule, and docs/tasks/SecureFileDownload.md states it.
- R28. The scheduler's `ci_run` listener and the dispatcher's `ci_dispatch` listener share one listen-and-reconnect loop. The behaviour does not change: a 1 s back-off doubling to 30 s, a ping after 5 s of quiet, and a full sweep (scheduler) or a wake of every pool (dispatcher) after each reconnect.
- R29. `TestSaveLoad`, `TestPrepareDir` and `TestStopDuringJob` either pass when built for Windows or skip there with a stated reason. Each skip carries a `shortcut:` comment that cites TD-13.
- R36. Uploading a secure file whose name is all digits is refused with a 422 that says why. Files that already have such a name keep working.

**Residual risks: deferred**

- R30. Mixed-version replicas during a rolling upgrade that 404 each other's hashed web assets become TD-99. configuration.md's upgrade section tells operators to reload a browser that loaded during the upgrade window.
- R31. Migrations that backfill big tables in a single transaction become TD-100. Migrations 0010 and 0011 stay as shipped, since their pauses are already documented. The row records the rule for later migrations: backfill big tables in batches, outside the schema transaction.
- R32. Elevated `ci-agent configure` and Windows service mode, the "Open for M15" items of `bin/agent-win/RUN-NOTES.md`, fold into TD-13's Windows end-to-end runner (H1), and TD-13's text names them.

**Register and ship**

- R33. docs/tech-debt.md moves TD-12 to Resolved and adds the new rows from TD-99 up (R20, R30, R31). It gains an M15 line in the remediation table, updates the H1 and H2 lists, and drops its own Phase A status line.
- R34. M15 is done when `test/e2e/run.sh` passes. The following must also pass: `scripts/dev.sh make test` and `make lint` with the test database and store running, `scripts/web.sh e2e`, and `make cross`.
- R35. Then the work is committed once and pushed to `origin main`.

---

### Key Flows

- F1. The end-to-end scenario, in run order
  - **Trigger:** an operator runs `test/e2e/run.sh` from the repo root.
  - **Actors:** the admin (set-up), Developer `dev`, Release Managers `rm1` and `rm2`, agents 1-3.
  - **Steps:**
    1. Build the images and the agent binary, start the stack, create the users, the connection and the environment checks, and register agents 1-3 (R7).
    2. Baseline: a push with good code builds and reaches Pending Approval. `dev` gets 403, `rm1` releases, and all three agents deploy (R8, R9).
    3. A push whose deploy fails on agent 2 halts the rolling deploy (R10).
    4. `rm1` queues the fixed code. `rm1`'s own approve gets 409 and `rm2` releases. Agent 1's container is killed mid-step, the dispatch fails with `AgentLost` and the deploy halts. Agent 1 restarts (R9, R11).
    5. Redeploy the baseline run, approve it, and check what ran (R12).
    6. Queue a feature-branch run and see it blocked (R14).
    7. Check every run for the secret (R13). Tear down (R5).
  - **Outcome:** exit 0, or a non-zero exit naming the step that failed (R6).
  - **Covered by:** R3-R15

---

### Acceptance Examples

- AE1. **Covers R23.** Given a `pool: server` step with `timeoutSeconds: 3600` against an endpoint that never answers, the attempt fails after 300 s and a retry follows its `retryIntervalSeconds`. Given a full queue that drops a request, that request is sent on a reconcile within seconds of a worker freeing up, not an hour later.
- AE2. **Covers R24.** Given `key: 'deps | locks/**'` where one file under `locks/` cannot be read, the step logs a miss naming the segment and succeeds, `cacheHitVar` is `false`, and the post-job step saves nothing.
- AE3. **Covers R26.** Given a run page whose dispatch was deleted, the viewer shows that the log is not available and makes no further requests. Given a server restart mid-stream, the viewer reconnects and resumes after the last line.
- AE4. **Covers R27.** Given project files `42` (id 7) and `deploy.pfx` (id 42), the ref `42` fetches the file named `42`. Given only `deploy.pfx` (id 42), the ref `42` fetches `deploy.pfx`.
- AE5. **Covers R9.** Given the baseline run, which was started by a push, `dev`'s approve gets 403 and `rm1` releases it. Given the run `rm1` queued, `rm1` gets 409 "self-approval is not allowed for this environment" and `rm2` releases it.

---

### Success Criteria

- `test/e2e/run.sh` finishes in under 15 minutes on this host. Two runs in a row both pass and leave no e2e container, network or volume behind.
- A reviewer who reads any page in R21's set finds no behaviour that the code lacks, except behaviour the page itself marks as not in v1.

---

### Scope Boundaries

- The roadmap's "Windows check" is not run in M15. It needs an elevated Windows host and stays with TD-13 (R32).
- The UI checks remain the M14/M14b Playwright flows (`scripts/web.sh e2e`). `run.sh` drives the API, not the browser.
- YAML fragments inside docs are not compiled by a test. Only `examples/` has golden Plans.
- Artifact transfers get no new per-attempt deadline. A stalled artifact transfer failing the job is acceptable, because the artifact is required. R25 covers caches only, because a cache problem must never fail a job.
- No new released image or Dockerfile under `deploy/`. Anything the agent containers need is a test fixture under `test/e2e/`.
- The HttpRequest worker count stays at 16. There is no setting for it and no per-project fairness.
- The externals download, checksum verification and agent self-update are not built (R20, TD-16).

**Considered and not built**

- No progress-based (idle) timeout for cache transfers. The size-based deadline (KTD11) is enough until a stall is seen in practice on a fast link.
- No skip rule in the route test for negative mentions such as "no `GET /api/approvals/{id}`". The one such line in `docs/api/rest.md` is reworded instead (KTD8).
- No cleanup of dropped-request flags for runs that end while dropped. They live until the leader term ends and cost a map entry each (KTD10, TD-102).
- No Windows fix for agent tests other than the three R29 names. If the Windows run of U9 shows the `sleep 30` tests in `internal/agent/run_test.go` failing too, they get the same OS-chosen command as `TestStopDuringJob`; otherwise they stay as they are.
- No new store test for `store.Listener`. The dispatcher hub test and the scheduler wake test exercise the loop through both callers (KTD12).

---

### Outstanding Questions

**Resolved in planning** (each answer is owned by the KTD named)

- The cache transfer deadline formula (R25): KTD11.
- How agent containers get git and bash: the server image, KTD3.
- Who sends the webhook: the driver, KTD3.
- How the route and environment-variable tests read the code's lists (R17, R18): KTD8 and KTD9.
- Fix or skip for each Windows-failing agent test (R29): KTD15.

---

### Sources / Research

- docs/roadmap.md lines 487-492 (M15) and 527-551 (End-to-end scenario).
- docs/tech-debt.md: TD-12, TD-13, TD-16, TD-59, and Rule 1.
- `internal/server/scheduler/server.go:280-329` (timeout and the timeout + 30 s resend), `internal/server/scheduler/httpworker.go` (16 workers, queue-full drop).
- `internal/agent/executor/cache.go:40-70` (key errors return a step error), `internal/agent/executor/artifacts.go:72-130` (no per-attempt deadline), docs/tasks/PipelineCache.md lines 71-77.
- `web/src/logstream.jsx:71-84` (reopen after `/api/me` only).
- `internal/server/store/library.go:223-238` (`lower(f.name) = lower($4) OR f.id::text = $4`).
- `internal/server/scheduler/listen.go` and `internal/server/dispatcher/hub.go:96-147` (the same loop twice).
- `internal/agent/config_test.go`, `internal/agent/run_test.go:532`.
- docs/configuration.md "Upgrading to M14" and "Upgrading to M14b" (documented pauses, stop-old-first).
- `bin/agent-win/RUN-NOTES.md` "Open for M15".
- docs/adr/0022 (the `approvals.decide` rename and removal of the inbox).
- `internal/server/rbac/rbac_test.go:34-81` and `internal/server/tasks/catalog_test.go:224` (existing docs-against-code tests).
- `internal/server/cli/web_e2e_test.go` (`CI_WEB_E2E` gating pattern).
- [ADR 0023](../adr/0023-e2e-harness-docs-drift-tests-and-shared-listener.md): the harness shape, the drift tests and the shared listen loop.
- `scripts/web.sh` (the `e2e` case: named harness container, `trap` teardown, output on stderr) and `scripts/testdb.sh` (tmpfs PostgreSQL and SeaweedFS, readiness waits).
- `internal/server/cli/git_e2e_test.go` (`postReceive`: the `generic-git` body and `X-Signature-256`).
- `internal/agent/client.go` (`requestTimeout`, 30 s on every agent API call) and `internal/agent/executor/artifacts.go` (`try`).
- `internal/server/api/jobroutes_test.go` (`TestSecureFileRoute`, the job-gate fixture) and `internal/server/rbac/catalogue.go` (`securefiles.upload` may be granted at Own scope).
- `internal/server/scheduler/deploy.go` (rolling order and the `on.failure` hook pinned to its agent) and `internal/server/scheduler/decide.go` (the environment lock is released when the stage completes).
- `internal/server/config/config.go` (`CI_HEARTBEAT_TIMEOUT` at least 15 s; agents heartbeat every 10 s).
- `internal/lint/brand_test.go` and `internal/lint/spdx_test.go` (both run in `make test` and walk every text file outside `bin/`, `.git/` and `web/dist/`).
- `migrations/0001_init.sql` (built-in roles `developer` and `release_manager`).

---

## Planning Contract

Product Contract preservation: changed: R36 added, which refuses new all-digit secure-file names because name-first (R27) would otherwise make a takeover certain. The Problem Frame page count is corrected from 156 to 163. The deferred questions are resolved into KTDs. No other R, F or AE changed.

### Key Technical Decisions

- KTD1. **`run.sh` owns infrastructure and a Go driver owns the scenario, as ADR 0023 records.** Names and inputs fixed here so U1 and U2 can be written in parallel:
  - Network `pipelines-e2e`. Containers `pipelines-e2e-{db,s3,githost,server,driver}` and `pipelines-e2e-agent-{1,2,3}`, image `pipelines-e2e-server:local`.
  - Network aliases: `db`, `s3`, `githost` and `server` for the matching containers. The server runs with `CI_LISTEN=:8080` and `CI_PUBLIC_URL=http://server:8080`.
  - Driver inputs: `CI_E2E=1`, `CI_E2E_ADMIN_PASSWORD`, `CI_E2E_IMAGE`, `CI_E2E_SERVER=http://server:8080` and `CI_E2E_DATABASE_URL=postgres://ci:ci@db:5432/ci?sslmode=disable`, passed through `CI_DEV_ARGS` (no value has a space).
  - The git host starts with empty bare repos `team/app.git` and `team/templates.git`. The driver pushes to `http://githost/team/<repo>.git`, and the server's connection uses `https://githost`.
  - The Engine API helper in `test/e2e/docker_test.go` (U1) offers exactly three operations, which U2 calls: `startAgent(t, n, token)` creates and starts agent N, `killAgent(t, n)` and `restartAgent(t, n)`. N is 1 to 3.
  - `TestScenario` runs seven subtests, `1-setup` to `7-secret`, and the first failure ends the test. run.sh prints the first `--- FAIL: TestScenario/<name>` line as the failed step.
- KTD2. **The Docker safety rule is enforced in three places, and one of them is a test that runs in `make test`.**
  - The driver reaches the Engine API through one helper. It refuses any container name that does not start with `pipelines-e2e-agent-`. It reads the container's labels and requires `pipelines-e2e=1` before a kill, start or remove. A create always sets that label and the `pipelines-e2e` network. `TestDockerGuard` checks the name and label rule without Docker: it refuses `pipelines-ui`, `pipelines-testdb`, `pipelines-tests3`, `pm-api` and `pipelines-e2e-server`, and accepts `pipelines-e2e-agent-2`.
  - run.sh labels every container it creates, the driver included, and the network. It removes only IDs listed by `--filter label=pipelines-e2e=1`, plus the driver by its exact name. It never prunes and creates no named volume.
  - run.sh records the ID, name and `.State.Status` of every container without the label before it starts. After teardown it fails with `e2e: SAFETY: <name> was removed or stopped` when a recorded container no longer exists, or was `running` and no longer is. Other state changes are not the harness's doing and are ignored.
  - Teardown order: the driver by name, then the label sweep (skipped when the list is empty), then the network, then the image tag. The INT and TERM handlers call `exit`, so teardown runs once, from EXIT.
- KTD3. **Agents run the server image, the git host is the M8 fixture moved in, and the driver sends each webhook (ADR 0023).**
  - Agent N registers as `e2e-agent-N` (`ci-agent configure --name e2e-agent-N`). The scheduler orders rolling targets by resource name, so the order is 1, 2, 3. `FAIL_ON` and `HOLD_ON` in `deploy.env` use the same names.
  - The container's command runs `configure` only when no `agent.json` exists under `CI_AGENT_CONFIG_DIR`, then execs `ci-agent run`. A restarted container therefore resumes as the same agent without registering again.
  - The git host moves to `test/e2e/githost/main.go`. It gains `http.receivepack`, a plain-http listener on `:80` for pushes and `GET /ca.pem`, error handling, and an SPDX header.
  - The server image has no curl. Readiness checks run `curl` inside `pipelines-e2e-githost`, since `golang:1.27` has it.
  - The webhook body and signature follow `postReceive` in `internal/server/cli/git_e2e_test.go`.
- KTD4. **The e2e server runs with `CI_HEARTBEAT_TIMEOUT=25s`, not the 15 s in ADR 0023.** Agents heartbeat every 10 s, so 15 s leaves 5 s for a busy Docker Desktop VM before a live agent is failed with `AgentLost`. At 25 s a killed agent still turns into `AgentLost` within 25 + 15 s, inside R11's 60 s. U1 updates the ADR line.
- KTD5. **The driver never writes under `/src`.** `scripts/dev.sh` copies back to the repo every file the command creates there. The driver copies the fixtures to `t.TempDir()` and does every clone, edit and push there. The fixtures live under `test/e2e/testdata/`, which the SPDX lint exempts and the brand lint still scans.
- KTD6. **The scenario respects the server's state rules.**
  - It uses the built-in roles `developer` and `release_manager` by id and creates no role.
  - The environment checks are stored in this order: `branch_control`, `required_template`, `approval`, `exclusive_lock`. The gate stops at the first approval, so `branch_control` must come first.
  - The fixture's deploy job sets `timeoutInMinutes: 5`. After an `AgentLost`, the `on.failure` hook stays pinned to agent 1 and holds the environment lock until it runs or times out.
  - Subtests 3 and 4 wait until their run has completed, and with it released the lock, before the next subtest starts.
  - There is no "authorize resources" step: v1 has no such wait outside fork runs.
  - The secret check reads the log API and, over SQL with pgx, `runs.plan`, `timeline` and `log_lines`.
- KTD7. **Each page's status line says what v1 implements.** The 20 Tier 1 task pages keep their "implemented in" lines. The other 147 task pages, `docs/plugin-sdk.md` and `docs/migration/` say they are not in v1. The other pages describe v1 as shipped and mark any section that is not in v1.
- KTD8. **The route test resolves documented mentions with `http.ServeMux` (ADR 0023).**
  - Code patterns: `(&Server{}).table()`, `agentTable()`, `POST /api/hooks/{id}`, `gitproxy.Pattern`, and `GET /download/{name}` as a literal naming `cli/serve.go`.
  - Excluded: the `/` web handler and the `/api/` catch-all 404.
  - Doc mentions: cut at `]`, `?` and `#`. Skip any path containing `*` or `…`, and any line that says `post-v1`.
  - The negative mention "no `GET /api/approvals/{id}`" in `docs/api/rest.md` is reworded so that it no longer reads as a route. No skip rule is added for it.
- KTD9. **The environment-variable test reads `"CI_…"` literals from non-test Go files (ADR 0023).** Today that set has 20 names. The table rows of `docs/configuration.md` must equal it: add `CI_AGENT_CONFIG_DIR` in a new Agent table, and move `CI_EXTERNALS_DIR` and `CI_ALLOW_REMOTE_LOGIN_TASKS` to post-v1 prose.
- KTD10. **A `pool: server` call is capped at 300 s, and a dropped call is resent on its run's next reconcile with the same attempt (R23).**
  - The call timeout is the smallest of `timeoutSeconds`, 300 s and the job's remaining time. The stale-resend window uses the capped value plus 30 s.
  - `Scheduler.dropped` sits beside `inflight`, under `s.mu`. `sendHTTP` sets the flag when the queue is full and clears it when it queues the call. The worker's completion notifies every flagged run.
  - Reconcile checks in this order: the stored result, then `inFlight`, then `takeDropped`, then the stale rule. Any other order can send a non-idempotent request twice.
  - Shortcut: flags of runs that end while dropped stay until the leader term ends, and each completion wakes every flagged run. The comment and docs/tech-debt.md cite TD-102.
- KTD11. **A cache problem never fails the step.**
  - A `cacheKey` error on the key or on any restore key gives a logged miss naming the segment, `cacheHitVar=false`, no save, and `Succeeded`. An `inputPath` error stays a step error, because a bad `path` is a pipeline bug.
  - Each download and upload attempt gets the deadline `2 min + size at 1 MiB/s`. The floor is a package variable, so tests can shorten it, as they do `reportTimes`.
  - When the attempt's own deadline expires, the callback returns a cache-only final error, and `try` stops on that type. `try` does not stop on any `context.DeadlineExceeded`: every agent API call already has its own 30 s timeout (`internal/agent/client.go`), and those calls must keep their retries.
- KTD12. **One `store.Listener` serves `ci_run` and `ci_dispatch` (ADR 0023).** `Hub.Run` and `Scheduler.listen` keep their signatures, so `scheduler.go` and `cli/serve.go` do not change.
- KTD13. **The log viewer probes the log route after a failed reconnect.**
  - After `/api/me` succeeds, it requests `/api/dispatches/{id}/logs?limit=1`.
  - On 404, or on a 403 whose code is not `password_change_required`, it sets phase `unavailable` and stops. A `password_change_required` 403 is not a lost log in R26's sense: `api()` already sends the user to change the password.
  - Any other answer retries after 5 s.
  - The notice "This log is not available" renders with `role="status"` whether or not lines have arrived. `unavailable` is excluded from `streaming` and suppresses the empty-state line, so with no lines the notice is the only text. Follow hides, and `unavailable` counts as ended for the target-line wait.
- KTD14. **The secure-file lookup prefers a name match, and the job gate compares the ref with the step's input (R27, R36).**
  - A `JOIN LATERAL … ORDER BY lower(f.name) = lower($4) DESC LIMIT 1` picks the name match when there is one.
  - The gate checks `lower(step input) = lower(ref)`.
  - `uploadSecureFile` refuses a name of digits only with 422.
- KTD15. **`TestSaveLoad` and `TestPrepareDir` skip on Windows only when `PrepareDir` returns a permission error, and `TestStopDuringJob` picks its sleep command by OS (R29).**
  - The skips carry `// shortcut: needs an elevated shell on Windows, run it on the Windows end-to-end runner (TD-13)`. They still run when the shell is elevated.
  - On Windows the sleep is `ping -n 2 127.0.0.1 >nul`.
  - The Windows check cross-compiles the agent test binary through `scripts/dev.sh` and runs it on the host, as M8 did.

### High-Level Technical Design

The e2e harness and who touches what (KTD1, KTD2):

```mermaid
flowchart TB
  RS[test/e2e/run.sh on the host] -->|docker build, run, rm by label| NET
  subgraph NET[network pipelines-e2e, every object labelled pipelines-e2e=1]
    DB[pipelines-e2e-db tmpfs]
    S3[pipelines-e2e-s3 tmpfs]
    GH[pipelines-e2e-githost :443 tls, :80 http]
    SV[pipelines-e2e-server :8080]
    DR[pipelines-e2e-driver go test TestScenario]
    AG[pipelines-e2e-agent-1..3]
  end
  DR -->|API, webhooks| SV
  DR -->|git push, /ca.pem| GH
  DR -->|SQL secret check| DB
  DR -->|Engine API via guard: agent-N and label only| SOCK[host Docker socket]
  SOCK --> AG
  AG -->|register, poll, git proxy| SV
  SV --> DB
  SV --> S3
  SV -->|mirror over https| GH
```

The HttpRequest drop and resend (KTD10):

```mermaid
sequenceDiagram
  participant R as reconcile (leader)
  participant Q as httpq (16 workers)
  participant W as worker
  R->>Q: sendHTTP(call)
  alt queue full
    Q-->>R: dropped[key] = run
  else queued
    Q-->>R: delete dropped[key]
  end
  W->>W: doHTTP ends (defer)
  W->>R: notify each run in dropped
  R->>R: result? no. inFlight? no. takeDropped? yes
  R->>Q: send the same Attempt again
```

The log viewer after a closed stream (KTD13):

```mermaid
flowchart TB
  E[stream closed] --> M{GET /api/me}
  M -->|401| L[api goes to Login, stop]
  M -->|ok| P{GET logs?limit=1}
  P -->|404, or 403 not password_change_required| U[phase unavailable, notice, stop]
  P -->|anything else| T[retry the stream after 5 s]
```

The cache restore (KTD11):

```mermaid
flowchart TB
  K{every key resolves?} -->|no| MISS1[log miss naming the segment, skip save, Succeeded]
  K -->|yes| LK{lookup hit?}
  LK -->|no| MISS2[miss, save at post-job]
  LK -->|yes| DL{download within its deadline?}
  DL -->|no, final error| MISS3[log miss, Succeeded]
  DL -->|yes| HIT[extract, cacheHitVar true]
```

### Assumptions

- R36 is a security addition made without asking, because the run is headless. It refuses only new names, so nothing that works today breaks.
- `CI_HEARTBEAT_TIMEOUT=25s` replaces the ADR's 15 s (KTD4).
- When only a restore key fails to resolve, the save is skipped as well. This is R24 read literally.
- `bin/agent-win/RUN-NOTES.md` is gitignored, so R32 is met by TD-13's text alone.
- The second half of AE3 (resume after a server restart) has no existing test. U7 adds one with mocked routes.
- The Windows check runs a cross-compiled test binary on this host, as M8 did. That needs no elevation for the three R29 tests.

### Sequencing

- U1 and U3 to U12 touch disjoint files and can run in parallel.
- U2 can be written in parallel with U1, because KTD1 fixes the names and the helper's three operations (create-and-start an agent, kill, start). U2 runs only after U1 lands.
- Some units share a Go package but no file: U3 and U8 (`internal/server/api`), U4 and U6 (`internal/server/scheduler`). Workers in one working tree may see the other unit's half-edited package fail to compile. Separate worktrees avoid that.
- U3 also documents U8's new 422 in `docs/api/rest.md`. U12 writes the TD-102 row that U4's comment cites.
- The Verification Contract runs last, then the single commit and push (R35).

```mermaid
flowchart TB
  U1 --> U2
  U2 --> V[Verification Contract, commit, push]
  U1 --> V
  U3 --> V
  U4 --> V
  U5 --> V
  U6 --> V
  U7 --> V
  U8 --> V
  U9 --> V
  U10 --> V
  U11 --> V
  U12 --> V
```

### Risks

| Risk | Mitigation |
|---|---|
| The driver can control the host's Docker daemon through the socket | KTD2: the guard helper and its test, label-only removal, and the before-and-after check of every other container |
| Kill-to-`AgentLost` timing is flaky on a loaded VM | KTD4 heartbeat margin; the driver waits up to R11's 60 s, not a fixed sleep |
| The first image build makes the run slow (budget 15 min) | Build layers stay in the builder cache, and teardown removes only the tag |
| On Docker Desktop the socket does not exist on the host file system; only the mount resolves it inside the VM | run.sh exports `MSYS_NO_PATHCONV=1`, as `scripts/testdb.sh` does, and mounts `/var/run/docker.sock`. It makes no host-side check. `1-setup` first calls the Engine API `GET /_ping` and, on failure, names the socket |
| A worker reading the docs against code that another unit is changing | U4, U5, U7 and U8 own the pages that describe their own change, and U10 and U11 skip those pages |

---

## Implementation Units

| U-ID | Title | Files touched | Depends on |
|---|---|---|---|
| U1 | E2E infrastructure and Docker safety | `test/e2e/run.sh`, `test/e2e/githost/`, `test/e2e/docker_test.go`, ADR 0023 | - |
| U2 | Scenario driver and fixtures | `test/e2e/e2e_test.go`, `test/e2e/testdata/` | U1 (to run) |
| U3 | Route and env-var drift tests | `internal/server/api/docs_test.go`, `internal/server/config/docs_test.go`, `docs/api/*`, `docs/configuration.md` | - |
| U4 | HttpRequest cap and resend | `internal/server/scheduler/{httpworker,server,scheduler,reconcile}.go`, `docs/tasks/HttpRequest.md` | - |
| U5 | Cache miss and transfer deadline | `internal/agent/executor/{cache,artifacts}.go`, `objectstest/fake.go`, `docs/tasks/PipelineCache.md` | - |
| U6 | Shared listen loop | `internal/server/store/listen.go`, `scheduler/listen.go`, `dispatcher/hub.go` | - |
| U7 | Log viewer stops on a lost log | `web/src/logstream.jsx`, `web/e2e/flows/logs.spec.js`, `docs/web-ui.md` | - |
| U8 | Name-first secure-file ref | `internal/server/store/library.go`, `internal/server/api/securefiles.go`, `docs/tasks/SecureFileDownload.md` | - |
| U9 | Windows agent tests | `internal/agent/config_test.go`, `internal/agent/run_test.go` | - |
| U10 | Task, plugin and migration page statuses | `docs/tasks/*.md` (non-Tier-1, README), `docs/plugin-sdk.md`, `docs/migration/` | - |
| U11 | Top-level docs against the code | `README.md`, `examples/README.md`, `docs/*.md` not owned elsewhere | - |
| U12 | Tech-debt register | `docs/tech-debt.md` | - |

### U1. E2E infrastructure and Docker safety

- **Goal:** `test/e2e/run.sh` builds the image, starts the stack, runs the driver, keeps logs on failure, and removes only what it created.
- **Requirements:** R3, R4, R5, R6; KTD1, KTD2, KTD3, KTD4.
- **Dependencies:** none.
- **Files:**
  - Create `test/e2e/run.sh`, `test/e2e/githost/main.go` and `test/e2e/githost/start.sh`.
  - Create `test/e2e/docker_test.go`, which holds the Engine API helper and `TestDockerGuard`.
  - Modify `docs/adr/0023-e2e-harness-docs-drift-tests-and-shared-listener.md`: the heartbeat becomes 25 s, the driver gets the label, and the safety check is recorded.
- **Approach:**
  1. run.sh: `set -euo pipefail`, then the safety snapshot, then a label sweep of leftovers. `rm -rf bin/e2e` and recreate it.
  2. Build the image with `VERSION=e2e`. Create the labelled network. Start db and s3 on tmpfs and wait as `scripts/testdb.sh` does. Create bucket `ci-e2e`.
  3. Start the git host and copy `/ca.pem` out to `bin/e2e/`. `docker create` the server, append the CA to its system bundle with `docker cp`, then start it. Wait for `GET /api/me` to answer 401.
  4. Run `bootstrap-admin` and keep its password in `bin/e2e/`. Run the driver through `scripts/dev.sh` with `CI_DEV_ARGS` (KTD1), the label and the socket mount. Capture stderr to `bin/e2e/driver.log` as well as the terminal.
  5. Teardown follows KTD2's order. On failure it first saves `docker logs` of the server, the git host and every labelled agent to `bin/e2e/`.
  6. The helper speaks HTTP over the unix socket with `net/http`. It offers create-and-start for agent N with KTD3's spec from ADR 0023, plus kill and start. Every call passes the guard.
- **Patterns to follow:** `scripts/web.sh` (the `e2e` case), `scripts/testdb.sh`, and the githost fixture at `bin/agent-win/githost/main.go`.
- **Test scenarios:**
  - `TestDockerGuard` refuses `pipelines-ui`, `pipelines-testdb`, `pipelines-tests3`, `pm-api`, `pipelines-e2e-server` and an empty name.
  - `TestDockerGuard` accepts `pipelines-e2e-agent-1`.
  - Given container JSON whose labels lack `pipelines-e2e=1`, the label check refuses kill, start and remove even for an agent-named container.
  - A create request body always carries the label and the `pipelines-e2e` network.
  - Smoke: two runs in a row both clean up, leave nothing labelled, and pass the before-and-after safety check.
- **Verification:** `TestDockerGuard` passes in `make test` with no Docker. After a run, `docker ps -a --filter label=pipelines-e2e=1 -q` prints nothing and the user's containers keep their states.

### U2. Scenario driver and fixtures

- **Goal:** `TestScenario` drives F1 end to end through the API, git and the Engine API helper.
- **Requirements:** R7-R15, F1, AE5; KTD1, KTD3, KTD5, KTD6.
- **Dependencies:** U1 to run. It can be written in parallel.
- **Files:**
  - Create `test/e2e/e2e_test.go`.
  - Create `test/e2e/testdata/app/pipeline.yml` and `test/e2e/testdata/app/deploy.env`.
  - Create `test/e2e/testdata/templates/stages/deploy.yml`, `test/e2e/testdata/templates/scripts/deploy.sh` and `test/e2e/testdata/templates/scripts/rollback.sh`.
- **Approach:**
  1. Gate with `CI_E2E` (`t.Skip` otherwise). Run the subtests in order and end at the first failure.
  2. Log in with `X-Requested-With: ci`, sending the `__Host-` session cookie by hand, because it is Secure and travels over http. Change the one-time password and use an API token after that.
  3. The fixtures follow `examples/docker-api-app` and `examples/templates-repo/stages/deploy-docker.yml`. `deploy.sh` reacts to `FAIL_ON` and `HOLD_ON` from `deploy.env` and echoes the mapped secret.
  4. The subtests follow F1, with KTD6's waits and orders.
- **Patterns to follow:** `internal/server/cli/web_e2e_test.go` (the gate), `internal/server/cli/git_e2e_test.go` (`postReceive`), and the API sequence in `bin/agent-win/RUN-NOTES.md`.
- **Test scenarios:**
  - `1-setup`: the Engine API answers `GET /_ping`. Three agents are online and are resources of `production` with tags `docker,orders`, listed in the order `e2e-agent-1`, `e2e-agent-2`, `e2e-agent-3`.
  - `2-baseline`: a push with a webhook starts a run that reaches Pending Approval. Covers AE5: `dev` gets 403, `rm1` releases, the run succeeds on all three agents, and artifact `image-ref` exists.
  - `3-fail-on-agent-2`: agent 2 fails, `on.failure` runs on agent 2, agent 3 is Skipped, and the run completes Failed.
  - `4-agent-lost`: covers AE5. `rm1` gets 409 "self-approval is not allowed for this environment" on its own run, and `rm2` releases it. Agent 1 is killed after `e2e: holding`, and its dispatch fails with `AgentLost` within 60 s. Agents 2 and 3 are Skipped. Agent 1 comes back online and the run completes Failed.
  - `5-redeploy`: the timeline has no Build stage and no `checkout: self` record. The log shows the baseline artifact's sha256. A new approval is needed, and the run succeeds.
  - `6-branch-control`: the `feature/x` run is blocked by `branch_control`, and no approval was created.
  - `7-secret`: the secret value appears in no log page, no `runs.plan` and no `timeline` row of any run.
  - No file under the repo tree changes during a run.
- **Verification:** `test/e2e/run.sh` exits 0 in under 15 minutes. A forced failure names its subtest.

### U3. Route and environment-variable drift tests

- **Goal:** `make test` fails when a route or a setting and its docs disagree, and the three contract pages match the code.
- **Requirements:** R17, R18, R20 (`configuration.md`), R30 (the reload note), and R16 and R21 for `docs/api/rest.md`, `docs/api/agent-protocol.md` and `docs/configuration.md`; KTD8, KTD9.
- **Dependencies:** none. It documents U8's 422 on `POST /api/secure-files`.
- **Files:**
  - Create `internal/server/api/docs_test.go` and `internal/server/config/docs_test.go`.
  - Modify `docs/api/rest.md`, `docs/api/agent-protocol.md` and `docs/configuration.md`.
- **Approach:** write the two tests first and let their failures drive the doc edits. Then read the three pages against the code for the rest of R21. In `configuration.md`, settle the two "TBD (M15)" lines per R20, add the post-v1 sentence that cites TD-101, and add the reload note to the upgrade section per R30.
- **Patterns to follow:** `internal/server/api/matrix_test.go` (walking `table()`), `internal/server/rbac/rbac_test.go` (reading a doc), and the `repoRoot` helper in `internal/server/tasks/catalog_test.go`.
- **Test scenarios:**
  - Every documented mention resolves to a code pattern, including concrete ones such as `GET /api/runs/9` and `POST /api/hooks/5`.
  - Every code pattern is resolved by at least one mention.
  - Mentions written as markdown links, with `](#…` glued on, still parse.
  - Agent-relative paths in `agent-protocol.md` get `protocol.BasePath`.
  - Family paths and `post-v1` lines are skipped.
  - A failure names the route and the page.
  - The env test's code set equals the table rows, and a failure names each extra or missing variable with its side.
- **Verification:** both tests pass. Adding a fake row or route makes them fail.

### U4. HttpRequest cap and resend

- **Goal:** a `pool: server` request holds a worker for at most 300 s, and a request the full queue drops is sent again as soon as a worker frees.
- **Requirements:** R23, AE1; KTD10.
- **Dependencies:** none. U12 writes the TD-102 row.
- **Files:** modify `internal/server/scheduler/httpworker.go`, `server.go`, `scheduler.go` and `reconcile.go`, plus `server_test.go` and `docs/tasks/HttpRequest.md`.
- **Approach:** add the flag map, the `takeDropped` hook on `runCtx` and the cap as KTD10 orders. The task page states the 300 s cap for `pool: server`.
- **Patterns to follow:** `TestServerHTTPRequestStale` in `internal/server/scheduler/server_test.go`, which reads `httpq` directly and edits `inflight` under `s.mu`.
- **Test scenarios:**
  - Covers AE1. With `timeoutSeconds: 3600`, the queued call's timeout is 300 s.
  - With a job deadline 60 s away, the call's timeout is 60 s.
  - With workers not started, fill the queue. The next call is dropped and its key is flagged.
  - A worker completion notifies that run, and the next reconcile sends the same attempt again. The attempt count does not grow.
  - A dropped call that the stale rule already resent and that is now in flight is not sent again by an old flag.
  - Covers AE1. Once the stale window passes, an attempt with no result is resent after `min(timeout, 300 s) + 30 s`, and retries follow `retryIntervalSeconds`.
- **Verification:** the scheduler tests pass, including the existing stale, retry and in-flight-cancel tests.

### U5. Cache miss and transfer deadline

- **Goal:** an unreadable cache key or a stalled transfer is a miss or a warning, never a failed step.
- **Requirements:** R24, R25, AE2; KTD11.
- **Dependencies:** none.
- **Files:**
  - Modify `internal/agent/executor/cache.go`, `artifacts.go` (`try` stops on the cache-only final error) and `cache_test.go`.
  - Modify `internal/server/objects/objectstest/fake.go` to add a hook that holds a transfer until released.
  - Modify `docs/tasks/PipelineCache.md` to state both rules.
- **Approach:** turn key errors into the miss path before the lookup. Wrap each `storeGet` and `storePut` attempt in the size-based deadline, and map that deadline's expiry to the final error.
- **Patterns to follow:** `TestCacheFailedDownload` and `TestCacheKey` in `cache_test.go`. The test-tunable timing follows `reportTimes`.
- **Test scenarios:**
  - Covers AE2. `key: 'deps | locks/**'` where `locks/` holds a dangling symlink, not a `chmod 000` file, because tests run as root. The step logs a miss naming the segment and succeeds, `cacheHitVar` is `false`, and the post-job step saves nothing.
  - A bad restore key with a good primary key gives the same miss and no save.
  - A bad `path` input still fails the step.
  - With the floor shortened, a held download ends as a logged miss after one attempt, and the step succeeds.
  - A held upload ends as the "cache was not saved" warning after one attempt.
  - An artifact download whose agent API call times out once is still retried.
- **Verification:** the executor tests pass. The objectstest change leaves the server tests that use the fake green.

### U6. Shared listen loop

- **Goal:** one listen, ping and reconnect loop serves the scheduler and the dispatcher, with unchanged behaviour.
- **Requirements:** R28; KTD12.
- **Dependencies:** none.
- **Files:** create `internal/server/store/listen.go`. Modify `internal/server/scheduler/listen.go` and `internal/server/dispatcher/hub.go`.
- **Approach:** lift `Hub.Run` and `Hub.listen` into `store.Listener` as ADR 0023 specifies. Each caller passes its channel, its name, its `Connected` action and its payload parser. Delete `listenOnce` and the scheduler's `quiet` constant.
- **Patterns to follow:** the current `internal/server/dispatcher/hub.go`.
- **Test scenarios:** Test expectation: none new. This is behaviour-preserving, and `TestHub` (quiet pings do not reconnect) and `TestRunWakesOnNotifications` cover the loop through both callers.
- **Verification:** both tests pass unchanged, and the log line `"<Name> lost its database connection; reconnecting"` keeps its text.

### U7. Log viewer stops on a lost log

- **Goal:** the viewer stops and says so when a log is gone, and keeps retrying otherwise.
- **Requirements:** R26, AE3, and R21 for `docs/web-ui.md`; KTD13.
- **Dependencies:** none.
- **Files:** modify `web/src/logstream.jsx`, `web/e2e/flows/logs.spec.js` and `docs/web-ui.md`.
- **Approach:** add the probe and the `unavailable` phase as KTD13 describes. Read `docs/web-ui.md` against the UI, including the new notice.
- **Patterns to follow:** the `page.route` mocking in `web/e2e/flows/retry.spec.js` and `approvals.spec.js`.
- **Test scenarios:**
  - Covers AE3. The stream and `?limit=1` answer 404. The page shows "This log is not available" and no empty-state line, Follow is hidden, and no log request follows for 6 s.
  - Same with a 403 whose code is not `password_change_required`.
  - Lines already streamed, then a 404: the notice shows above the lines.
  - Covers AE3. The stream fails once with a network error and the probe answers 200. The viewer reconnects after about 5 s and resumes after the last line, with no duplicate line.
- **Verification:** `scripts/web.sh e2e` passes.

### U8. Name-first secure-file ref

- **Goal:** a ref resolves to the file of that name first, and no new file can take a number as its name.
- **Requirements:** R27, R36, AE4; KTD14.
- **Dependencies:** none.
- **Files:**
  - Modify `internal/server/store/library.go` (`JobSecureFile`) and `internal/server/api/securefiles.go` (`uploadSecureFile`).
  - Modify `internal/server/api/jobroutes_test.go` (`TestSecureFileRoute`) and `internal/server/api/securefiles_test.go`.
  - Modify `docs/tasks/SecureFileDownload.md` to state the rule.
- **Approach:** change the query as KTD14 describes. Check its plan with `EXPLAIN` once during implementation; the test does not assert the plan. Refuse all-digit names where the upload validates `name`.
- **Patterns to follow:** the `step(ref)` builder and `newArtFixture` in `TestSecureFileRoute`.
- **Test scenarios:**
  - Covers AE4. Files `42` (id 7) and `deploy.pfx` (id 42): ref `42` returns the file named `42`.
  - Covers AE4. Only `deploy.pfx` (id 42): ref `42` returns `deploy.pfx`.
  - A step input `A.keystore` with ref `a.keystore` returns the file. The case-insensitive match keeps working.
  - A ref that no step names is refused, even when it resolves to the same file by id.
  - Uploading a file named `0042` returns 422 with a message naming the rule.
  - Uploading `v42.pfx` succeeds.
- **Verification:** the api tests pass against the test database.

### U9. Windows agent tests

- **Goal:** the three R29 tests pass or skip with a reason on Windows.
- **Requirements:** R29; KTD15.
- **Dependencies:** none.
- **Files:** modify `internal/agent/config_test.go` and `internal/agent/run_test.go`.
- **Approach:** add the conditional skip at each `PrepareDir` call, with the `shortcut:` comment that cites TD-13. Choose the sleep command by `runtime.GOOS` in `TestStopDuringJob`.
- **Patterns to follow:** the `runtime.GOOS == "windows"` checks in `internal/agent/capabilities_test.go`.
- **Test scenarios:**
  - On Linux, all three tests run and pass as before.
  - On non-elevated Windows, `TestSaveLoad` and `TestPrepareDir` skip with the permission reason, and `TestStopDuringJob` passes.
- **Verification:** `make test` passes. The cross-compiled agent test binary, run on this host, shows the two skips and one pass.

### U10. Task, plugin and migration page statuses

- **Goal:** every non-Tier-1 task page, `docs/plugin-sdk.md` and `docs/migration/` say they are not in v1.
- **Requirements:** R16, and R21 for `docs/tasks/README.md`; KTD7.
- **Dependencies:** none.
- **Files:** modify the 147 `docs/tasks/*.md` pages that carry the Phase A line, plus `docs/tasks/README.md`, `docs/plugin-sdk.md`, `docs/migration/README.md`, `docs/migration/input-renames.md` and `docs/migration/task-map.md`. Leave out the 20 Tier 1 pages, which match `internal/server/tasks/manifests`.
- **Approach:** replace the status line mechanically, then read `docs/tasks/README.md` against the catalogue. These pages are embedded for the Guide (`docs/embed.go`), so the server build ships them.
- **Test scenarios:**
  - Test expectation: none new.
  - `TestDocsInputs` and the Guide tests still pass.
  - The brand lint still passes over `docs/tasks/`.
- **Verification:** no Phase A line remains under `docs/tasks/`, `docs/migration/` or `docs/plugin-sdk.md`.

### U11. Top-level docs against the code

- **Goal:** the remaining user and operator pages describe v1 as shipped.
- **Requirements:** R1, R2, R16, R19, R20 (`docs/agents.md`), R21, R22; KTD7.
- **Dependencies:** none.
- **Files:**
  - Modify `README.md`, `examples/README.md`, `docs/roadmap.md`, `docs/architecture.md` and `docs/agents.md`.
  - Modify `docs/security.md`, `docs/expressions.md`, `docs/variables.md`, `docs/yaml-reference.md` and `docs/TRADEMARKS.md`.
  - Modify any other `docs/*.md` that U3, U7, U10 and U12 do not own.
- **Approach:**
  1. Read each page against the code and fix each claim the code does not back.
  2. In the roadmap and `architecture.md`, apply R19. That covers `approvals.decide`, no Approvals inbox, the M14b and M15 Done entries, the working rules, O5, and the Windows check pointing to TD-13.
  3. Settle the "TBD (M15)" lines in `agents.md` per R20.
  4. Check README's quick start against `deploy/docker-compose.yml`.
  5. If a file under `examples/` turns out not to be covered by `TestExamples`, add its golden Plan (R1).
- **Test scenarios:**
  - Test expectation: none new.
  - `TestExamples`, `TestDocsInputs` and the brand lint still pass.
- **Verification:** no Phase A line remains outside `docs/plans/` and `docs/adr/`, and `releases.approve` appears nowhere in `docs/` outside `docs/plans/` and `docs/adr/`.

### U12. Tech-debt register

- **Goal:** the register records what M15 resolved and what it left.
- **Requirements:** R20, R30, R31, R32, R33.
- **Dependencies:** none. The TD numbers are fixed here.
- **Files:** modify `docs/tech-debt.md`.
- **Approach:**
  1. Move TD-12 to Resolved.
  2. Add TD-99 (mixed-version web assets), TD-100 (big-table backfills and the batching rule), TD-101 (the externals route and `CI_EXTERNALS_DIR` are post-v1) and TD-102 (KTD10's dropped flags and notify-all).
  3. Fold the agent-binary checksums into TD-16. Name the elevated `configure` and service mode in TD-13.
  4. Add an M15 line to the remediation table, update the H1 and H2 lists, and drop the page's Phase A line.
- **Test scenarios:** Test expectation: none. This is a docs register.
- **Verification:** every `(TD-nn)` cited in a new `shortcut:` comment has a row, and no id between TD-99 and TD-102 is used twice.

---

## Verification Contract

| Gate | Command | Proves |
|---|---|---|
| Unit, drift and lint tests | `scripts/testdb.sh start`, then `MSYS_NO_PATHCONV=1 scripts/dev.sh make test` | U3-U9, `TestDockerGuard`, `TestExamples`, the brand and SPDX lints over every new file |
| Static checks | `MSYS_NO_PATHCONV=1 scripts/dev.sh make lint` | vet and staticcheck, including `test/e2e` |
| Cross build | `MSYS_NO_PATHCONV=1 scripts/dev.sh make cross` | every target still builds |
| UI flows | `scripts/web.sh e2e` | U7 and the M14/M14b flows |
| Windows tests | cross-compile `./internal/agent/` to `bin/wintest/agent.test.exe` through `scripts/dev.sh` and run it on the host for the three R29 tests | U9 |
| End to end | `test/e2e/run.sh`, twice in a row | R3-R15, the 15-minute budget, and that nothing labelled `pipelines-e2e=1` is left behind |
| Safety | run.sh's before-and-after check, plus `docker ps -a` showing `pipelines-ui`, `pipelines-testdb`, `pipelines-tests3` and every `pm-*` container still present, and still running if it was running | KTD2 |

`scripts/testdb.sh stop` ends the test containers afterwards.

---

## Definition of Done

- Every gate in the Verification Contract passes on this host (R34).
- No new Go module or npm package. `go.mod`, `go.sum` and `web/package-lock.json` are unchanged.
- Every new `shortcut:` comment has the form `shortcut: <limit>, <when to upgrade> (TD-nn)`, and its TD row exists.
- No third-party CI product name appears outside `docs/migration/` and `internal/server/gitprovider/kinds.go`, and the `ms-git-repos` host's product name appears nowhere.
- Nothing from a failed or abandoned attempt is left in the diff, and nothing under `bin/` is committed.
- Each unit's Verification line holds.
- One commit, pushed to `origin main` (R35).
