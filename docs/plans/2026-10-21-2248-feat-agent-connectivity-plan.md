---
title: Pools, Registration and Agent Connectivity - Plan
type: feat
date: 2026-10-21
topic: agent-connectivity
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
---

# Pools, Registration and Agent Connectivity - Plan

## Goal Capsule

- **Objective:** An operator registers build machines and deployment targets without logging in to them. Each one shows online in its pool and as a resource of its environment. An agent that dies shows offline within 60 seconds and the work it held fails, so the run, deployment and executor milestones can hand jobs to live agents.
- **Means:** Roadmap milestone M5 (`docs/roadmap.md`, M5): the admin API for registration tokens, pools, agents and environments, the agent protocol, the watchdog, and the `ci-agent` command, with the open items of `docs/agents.md`, `docs/api/agent-protocol.md`, ADR 0001 (poll wake-up) and TD-01 (watchdog grace) settled here.
- **Product authority:** This plan covers roadmap milestone M5 only. Creating runs and dispatches (M7), running steps (M8), artifacts (M9), environment checks (M10), externals (M12) and the web UI (M14) are later milestones and not active scope.
- **Execution profile:** Build and test only inside the `golang:1.27` image through `scripts/dev.sh`, with the `pipelines-testdb` PostgreSQL container. The Windows agent is cross-compiled. No commit until M15 or until the user asks.
- **Stop conditions:** Stop and report if the Windows service or event log support in `golang.org/x/sys` cannot be used, or if a decision below proves unworkable against the M4 code.
- **Open blockers:** None.

---

## Product Contract

### Summary

Let admins create registration tokens, pools and environments. Let `ci-agent configure` register a machine into a pool and an environment with such a token. The agent then heartbeats, long-polls for one job at a time, and installs itself as a Windows or Linux service. One server replica at a time runs a watchdog that marks silent agents offline and fails the work they held.

### Problem Frame

M4 gave the server accounts, roles and an audit log, but the server still cannot reach a single machine. There is no way to bring a build host or a production web server under its control, no record of which machines are alive, and no queue an agent could take work from.

Every later milestone needs this. The scheduler (M7) needs pools and agents to dispatch to, rolling deployments need environment resources to pick targets from, and the executor (M8) needs a claimed job and a job token to start from. A deployment that targets a dead agent must fail quickly and visibly, not hang.

The design fixes the protocol, the timers and the token fields (`docs/agents.md`, `docs/api/agent-protocol.md`, ADR 0001, ADR 0006). It leaves open how a held poll wakes up, what the watchdog does after an outage (TD-01), and a dozen smaller items: the hold-until-enabled flag, empty token scopes, re-registration, default names and folders, the capability list, drain, and lost claims. They are settled below.

### Key Decisions

- **M5 builds the claim side of the work queue; M7 fills it and M8 runs it.** The roadmap puts the `SKIP LOCKED` claim and demand matching in M5. Until the scheduler exists only tests create dispatches, so the claim, the job token and `complete` are proven end to end now and M7 adds what links a dispatch to a run. Governs R11, R12, R13.
- **The agent completes every claimed job as failed until the executor exists.** A placeholder that reports honestly keeps the one-job-at-a-time loop real and testable; M8 replaces it. Governs R21.
- **A held poll wakes on a database notification.** Each replica listens once and wakes the polls waiting on that pool, and wakes all of them when its listener reconnects. Re-querying from every held poll would cost about 100 queries a second at 500 idle agents. This settles the ADR 0001 wake-up item. Governs R11.
- **Environments are named `project/environment` in a token.** Environment names are unique only inside a project. The agent may still give the bare name, which is resolved among the token's environments, so `--environment production` keeps working. Governs R1, R7.
- **The watchdog marks no one offline right after a gap.** After it starts, changes leader or misses passes, it first runs for one heartbeat timeout. Agents then get a fair chance to report before being declared lost, which closes TD-01. Governs R17.
- **Disabling an agent drains it.** The heartbeat answers `drain: true` while the agent is disabled, and a disabled agent is never offered work; enabling it resumes polling. No separate drain switch is needed. Governs R10, R11.
- **Re-registering an existing name takes over that agent.** A valid token that covers the agent's pool keeps the agent id and its history and issues a new secret, as the rotation runbook needs. The takeover is audited and a hold-until-enabled token disables the agent again. Governs R8, R27.
- **Registration tokens always expire and always name a pool.** Expiry is required and at most 365 days away, like API tokens; a missing use limit means unlimited. An empty environment list means the token joins no environment. Governs R1.
- **System capabilities name the tool's path; a user capability wins over a system one.** A demand checks that a capability exists or equals a value, ignoring case. Version detection would mean running every tool at start-up. Governs R14, R23.
- **A claim the agent never received goes back to the queue.** The job never started, so requeueing is safe, and failing it would halt a rolling deployment for a network blip. Governs R15.
- **The server hands out the agent binaries.** The documented cloud-init and user-data scripts download the agent from the server, so the server image carries the Linux and Windows builds of its own version. Governs R26.

### Actors

- A1. **Admin:** creates registration tokens, pools and environments; enables, disables, retags and deletes agents (`regtokens.manage`, `pools.manage`, `agents.manage`, `environments.manage`).
- A2. **Provisioning script:** cloud-init or user-data on a new machine; downloads and configures the agent with a registration token.
- A3. **Agent:** `ci-agent` on the machine; registers once, then heartbeats and polls with its own secret.
- A4. **Server replica:** answers agent calls; one replica at a time is the leader that runs the watchdog.
- A5. **Reader:** any signed-in user with `*.read`; sees pools, agents and environment resources.

### Requirements

**Registration tokens**

- R1. An admin with `regtokens.manage` creates a registration token with a name, the pools it allows (at least one), the environments it allows (each `project/environment`, possibly none), whether it may create a listed pool that does not exist, an expiry at most 365 days away, an optional use limit, and whether agents it registers start disabled. The value (`rt_` prefix) is returned once and stored only as a hash.
- R2. Admins list registration tokens with their scope, uses, expiry and revoked state, never their values, and revoke one. A revoked, expired or used-up token is refused from that moment.

**Pools, agents and environments**

- R3. Pools are global and have unique names. An admin with `pools.manage` creates one. Readers list pools with their agent counts by state: idle, busy, offline, disabled.
- R4. Readers list agents with pool, name, host name, OS, architecture, version, state, last heartbeat, current dispatch, system and user capabilities, and environment memberships, filtered by pool and by state.
- R5. An admin with `agents.manage` enables or disables an agent and replaces its user capabilities. Deleting an agent removes its environment resources, stops its secret working at once, and fails the dispatch it was running with the issue `AgentLost`.
- R6. An admin with `environments.manage` creates an environment in a project, with a name unique in that project. Readers of the project list its environments and their resources. An admin retags a resource or removes it; the agent stays in its pool.

**Registration**

- R7. An agent registers with a token, a name unique in its pool, its pool, the environments to join with their tags, its OS, architecture, version and capabilities. A bad token gets `401`; a pool or environment outside the token's scope gets `403`; a missing pool the token may not create, or a missing environment, gets `404`. Success returns the agent id, a new secret shown once and stored only as a hash, and the heartbeat and poll intervals, and counts one use of the token.
- R8. Registering a name that already exists in the pool re-registers that agent. It keeps its id, gets a new secret (the old one stops working at once), and its environment memberships become the ones requested. A token that holds new agents leaves it disabled.

**Heartbeat and job poll**

- R9. Every later agent call carries the agent secret, which works only on the agent API; user sessions and API tokens do not work there, and the agent secret does not work on the user API. A disabled agent still heartbeats; a deleted agent gets `401`.
- R10. The agent heartbeats every 10 seconds with its state (idle or busy) and current dispatch, and with its capabilities on the first heartbeat after it starts. The server records the time, shows the agent online, and answers with the dispatches it must cancel (canceled, or past their timeout) and `drain: true` while the agent is disabled.
- R11. An idle agent polls for a job and the server holds the request for up to 30 seconds. It answers "no work", or claims exactly one queued dispatch for this agent: same pool, unpinned or pinned to this agent, demands met, agent enabled. Two agents or replicas can never claim the same dispatch, and a matching dispatch queued while an agent waits reaches it within 2 seconds.
- R12. A claim records the agent, the claim time, a job token (`jt_` prefix, stored only as a hash) and the dispatch timeout. The agent receives the dispatch's job message with the job token.
- R13. The agent reports a dispatch complete with a result, using its secret and the dispatch's job token. A job token works only for its own dispatch and only while that dispatch is running.
- R14. A demand `name` needs the capability to exist; `name -equals value` needs it to equal the value, ignoring case. A user capability replaces a system capability of the same name.
- R15. When a heartbeat reports no current dispatch while the agent holds a dispatch it claimed more than 30 seconds earlier, the server puts that dispatch back in the queue, still pinned if it was pinned.

**Watchdog**

- R16. One replica at a time runs the watchdog every 15 seconds. It marks an agent offline when its last heartbeat is older than `CI_HEARTBEAT_TIMEOUT` (default 45 seconds) and fails the dispatch that agent was running with the issue `AgentLost`. It fails a queued dispatch pinned to an agent that has been offline for 5 minutes, puts a dispatch past its timeout in that agent's cancel list, and fails it when it is still running after its cancel grace.
- R17. After a gap in its passes (start-up, a new leader, or no pass for longer than two ticks) the watchdog marks no agent offline until it has run without a gap for one heartbeat timeout.
- R18. An offline agent that heartbeats again is online again.

**The ci-agent command**

- R19. `ci-agent configure` takes `--url`, `--token`, `--pool`, `--name` (default: the host name), `--work` (default `/var/lib/ci-agent` on Linux, `C:\ProgramData\ci-agent\work` on Windows), one `--environment` with its `--tags`, repeatable `--capability key=value` and `--insecure-dev`. It refuses an `http://` URL without `--insecure-dev`, registers, and writes `agent.json` and `credentials.json` to `/etc/ci-agent` or `C:\ProgramData\ci-agent`. On `401`, `403` or `404` it prints the server's message and exits non-zero.
- R20. `ci-agent run` runs the heartbeat and poll loops in the foreground until stopped. Heartbeats continue through failures, with a warning after 3 in a row. The agent polls only when idle, backs off 1 to 60 seconds with jitter on errors, and stops claiming while drained. When its own secret is refused it stops, logs that `configure` must be run again, and exits non-zero.
- R21. Until the executor exists, the agent completes each claimed job at once with result `Failed` and an issue saying this agent build cannot run jobs yet.
- R22. `ci-agent service install` makes the agent a service that starts at boot, and `service uninstall` removes it. On Windows it is the SCM service `ci-agent`, automatic (delayed) start, running as LocalSystem. On Linux it is the systemd unit `ci-agent`, running as the system user `ci-agent`, which is created when missing and owns the work folder and `credentials.json`; the configuration folder and `agent.json` stay owned by root (code review #1, 2026-10-22: install reads the work folder from `agent.json` as root, so the service account must not be able to change it).
- R23. At start the agent detects its system capabilities: `Agent.Name`, `Agent.OS` (`Linux` or `Windows`), `Agent.OSArchitecture` (`X64` or `ARM64`), `Agent.Version`, `Agent.ComputerName`, and each of `git`, `bash`, `sh`, `pwsh`, `powershell`, `python3`, `python`, `docker`, `node`, `npm`, `java`, `dotnet`, `go`, `make`, `curl`, `tar`, `zip`, `unzip` and `psql` found on `PATH`, with its path as the value.
- R24. `credentials.json` is readable only by the service account (Linux, mode `0600`) or by SYSTEM and Administrators (Windows).
- R25. In the foreground and as a Linux service the agent logs to standard error; as a Windows service it logs to the Windows Event Log (Application, source `ci-agent`). `ci-agent version` prints the version.

**Distribution and audit**

- R26. The server serves the Linux and Windows agent binaries of its own version at `/download/ci-agent-linux-amd64` and `/download/ci-agent-windows-amd64.exe` without sign-in.
- R27. The server audits `regtoken.create`, `regtoken.revoke`, `pool.create` (also when a token creates a pool), `agent.register`, `agent.reregister`, `agent.update`, `agent.delete`, `environment.create`, `environment.resource.update` and `environment.resource.remove`. Registration token values and agent secrets never appear in the audit log or the server logs.

### Key Flows

- F1. **Auto-registration.** **Trigger:** a new machine boots with cloud-init or user-data. **Steps:** it downloads the agent from the server (R26), runs `configure` with a registration token (R19, R7), installs and starts the service (R22). **Outcome:** the agent is in its pool and environment, offline until its first heartbeat, then online (R10); disabled if the token holds new agents.
- F2. **Steady state.** **Trigger:** the service starts. **Steps:** the agent detects capabilities (R23), heartbeats every 10 seconds (R10) and, while idle and not drained, holds a job poll (R11). A claimed job is completed (R13, R21) and the agent polls again. **Outcome:** the agent shows idle or busy.
- F3. **Agent lost.** **Trigger:** the machine dies or loses the network. **Steps:** heartbeats stop; within one watchdog tick of the timeout the leader marks it offline and fails its running dispatch (R16). **Outcome:** offline at most 60 seconds after the last heartbeat; it is online again when it comes back (R18).

```mermaid
stateDiagram-v2
    [*] --> Offline: registered
    Offline --> Idle: heartbeat
    Idle --> Busy: claims a dispatch
    Busy --> Idle: completes it
    Idle --> Offline: no heartbeat for 45 s
    Busy --> Offline: no heartbeat for 45 s (dispatch fails AgentLost)
    Idle --> Disabled: admin disables (drain)
    Busy --> Disabled: admin disables (finishes current job)
    Disabled --> Idle: admin enables
```

Disabled is shown in place of idle or busy; a disabled agent still heartbeats and still goes offline when it stops.

### Acceptance Examples

- AE1. **Covers R1, R7.** **Given** a token allowing pool `windows-iis-prod` and environment `platform/production`, **when** an agent registers into pool `linux-docker-prod`, **then** it gets `403`; registering into `windows-iis-prod` with environment `production` succeeds and creates a resource of `platform/production` named after the agent.
- AE2. **Covers R2, R7.** **Given** a token with a use limit of 1, **when** a second machine registers with it, **then** it gets `401`; the same happens at once after an admin revokes a token.
- AE3. **Covers R8.** **Given** agent `web-01` registered in `windows-iis-prod` and enabled, **when** `configure` runs again with the same name and a token that holds new agents, **then** the agent keeps its id, the old secret gets `401`, the agent is disabled, and an `agent.reregister` row is written.
- AE4. **Covers R11, R14.** **Given** a queued dispatch in pool `linux` demanding `docker` and `Agent.OS -equals linux`, **when** an agent without `docker` polls, **then** it gets no work; an agent with `docker` on Linux claims it, and two such agents polling at once claim it exactly once.
- AE5. **Covers R10, R11.** **Given** an enabled idle agent, **when** an admin disables it, **then** its next heartbeat answers `drain: true` and its polls get no work, even for a dispatch pinned to it.
- AE6. **Covers R15.** **Given** a dispatch claimed by agent `orders-03` 40 seconds ago, **when** that agent heartbeats as idle with no current dispatch, **then** the dispatch is queued again and the next matching poll claims it.
- AE7. **Covers R16, R17.** **Given** an online agent, **when** it is killed, **then** it shows offline within 60 seconds and its running dispatch fails with `AgentLost`. **Given** a leader that has just started after a 2-minute database outage, **when** its first watchdog pass runs, **then** no agent is marked offline until 45 seconds of uninterrupted passes have gone by.

### Success Criteria

- The roadmap acceptance holds with the default timers: an agent registers, shows online, is killed, and shows offline within 60 seconds. An automated test runs this against the server and a real agent process in Docker.
- The Windows agent cross-compiles, and tests check the service definition it installs (name, start type, account, arguments) and its Event Log source. A live install on a Windows host is a manual check, because the toolchain runs in Linux Docker and installing a service on the development machine changes that system.
- Concurrent polls from several agents against several server connections never claim one dispatch twice.
- The M4 RBAC matrix test covers every new `/api` route, and `make test` (with the database), `make lint`, `make cross` and the server image build pass.

### Scope Boundaries

- Deferred for later:
  - Creating runs and dispatches, cancel from a run, and linking a dispatch to its run (M7).
  - Running steps, logs, timeline and variables endpoints, and graceful stop mid-step (M8).
  - Job token use on the git proxy (M6) and on artifact calls (M9).
  - Environment checks and approvals (M10).
  - Externals such as MinGit, and checksums of downloaded files (M12).
  - The Pools and agents, Environments and Registration tokens screens (M14).
  - Agent self-update (TD-16), several jobs per agent (TD-19), and a push channel (TD-25).
  - Telling a returning agent to stop a dispatch the server already failed (M8, when the executor can still be running one).
  - Creating an environment at registration, joining several environments from the command line, demand operators beyond `-equals`, ARM64 builds, and an agent log file.
- Not part of this work: deleting pools, editing tokens after creation, and a version handshake between agent and server (they ship together in v1).
- Considered and not built:
  - Rate limiting failed registrations: a 256-bit token cannot be guessed, and each attempt costs one indexed lookup. Revisit if register floods show up in logs.
  - Caps on the number and size of capabilities beyond the existing 1 MiB body limit: only authenticated agents store them.
  - A limit on how often one dispatch's claim can be lost: needs a real executor to show it happens (M7 or M8).
  - A guard against a fleet-wide partition marking every agent offline: tracked as TD-40.
  - Reading the registration token from an environment variable: not requested; `--token` matches the documented scripts.

### Dependencies / Assumptions

- M4 is in place: authentication, the route table and its gates, `rbac.Require`, the store and the audit log. The leader uses advisory lock key 1, already reserved in `internal/server/store/store.go`.
- `golang.org/x/sys`, already on the allowed dependency list and in `go.mod` as an indirect module, provides the Windows service, service manager and Event Log packages.
- The documented fleet operator (`docs/agents.md`) is the user. The smallest version that delivers value is the roadmap acceptance plus the documented provisioning flow; no other evidence was gathered.
- `deploy/ci-agent.service`, `deploy/cloud-init.yaml` and `deploy/user-data.ps1` exist and are updated to match; the `deploy/install-agent.sh` and `deploy/install-agent.ps1` wrappers named in `docs/agents.md` do not exist yet.

### Sources / Research

- `docs/roadmap.md` (M5), `docs/agents.md`, `docs/api/agent-protocol.md`, `docs/api/rest.md` (Environments, Agents and pools, Admin), `docs/environments-and-approvals.md` (section 2), `docs/rbac.md` (permissions and audit events), `docs/security.md` (token table), `docs/configuration.md` (`CI_HEARTBEAT_TIMEOUT`), `docs/web-ui.md` (sections 8 to 10), `docs/tech-debt.md` (TD-01, TD-16, TD-19, TD-25).
- `docs/adr/0001-pull-model-long-poll.md` (wake-up left to M5), `docs/adr/0006-scheduler-leader-skip-locked.md` (leader lock, claim with `SKIP LOCKED`, watchdog grace left to M5).
- M4 code: `internal/server/api/server.go` (route table and gates), `internal/server/store/` (queries, `XactLock`, lock keys), `migrations/0001_init.sql` (seeded permissions), `cmd/ci-agent/main.go` (version stub only).

---

## Planning Contract

Product Contract preservation: requirements, flows and examples unchanged. One item moved to Scope Boundaries' deferred list: telling a returning agent to stop a dispatch the server already failed (M8). The four "Deferred to Planning" questions are resolved by KTD3 (agent secret format), KTD14 (job message fields), KTD17 (end-to-end test timing) and KTD2 (dispatch storage), so that list is removed. Gaps found by flow analysis are recorded as assumptions AS1-AS18 below rather than as edits to the requirements.

### Key Technical Decisions

- KTD1. **Packages follow the server's layering; the agent gets three packages.** New server packages are `internal/server/dispatcher` (demand matching, claim, wake-up hub), `internal/server/leader` (advisory-lock leadership, reused by the M7 scheduler) and `internal/server/watchdog`. `internal/protocol` holds the agent protocol DTOs, as `docs/api/agent-protocol.md` already states. The agent side is `internal/agent` (files, HTTP client, capabilities, loops, placeholder runner), `internal/agent/service` (Windows SCM and Event Log, systemd) and `internal/agent/cli` (commands), mirroring `internal/server/cli`.
- KTD2. **One forward migration, `migrations/0002_agents.sql`, holds every M5 table and the wake-up trigger.** Tables: `pools`, `registration_tokens`, `agents`, `environments`, `environment_resources`, `dispatches`. `dispatches` carries `pool_id`, `pinned_agent_id`, `agent_id`, `status` (`queued`, `running`, `finished`), `result`, `issues jsonb`, `demands text[]`, `timeout_minutes`, `cancel_timeout_minutes`, `message jsonb`, `job_token_hash`, `claimed_at`, `started_at`, `cancel_requested_at`, `timeout_at`, `finished_at`. A timestamp replaces the designed `cancel_requested` boolean, so M7's explicit cancel gets a grace clock without another migration. `agent_id` and `pinned_agent_id` are `ON DELETE SET NULL`; the delete transaction finishes live rows first (AS3). M7 adds the run, stage and job links in its own migration.
- KTD3. **Three new credentials, all `prefix + 43 base64url characters` from 32 random bytes, stored as SHA-256.** Registration token `rt_`, agent secret `cas_`, job token `jt_`. They are built next to `NewToken` in `internal/server/auth/secret.go`. Each side checks only its own prefix, so a `cit_` token is refused on the agent API and a `cas_` secret on the user API without extra code.
- KTD4. **Agent routes live in a second declared table with their own gate.** Each row names an auth kind: `register` (token in the body), `agent` (secret) or `job` (secret plus `X-Job-Token`). The gate reads only the `Authorization` header, so it ignores cookies and needs no CSRF header, and it skips RBAC. A refused agent secret answers `401 unauthorized`; a refused job token answers `401 job_token_invalid` (AS2). The matrix test fails on any mux pattern that is in neither table.
- KTD5. **A claim matches first, then locks.** It reads up to 100 queued candidates of the pool (unpinned or pinned to the agent) without locks and matches their demands in Go. Then, in one transaction, it locks the agent row `FOR SHARE` (it must still exist, carry the same secret hash, and be enabled and online, AS4), picks the oldest match with `FOR UPDATE SKIP LOCKED` and sets it `running`. The job message is built in the same `UPDATE … RETURNING` as the stored `message` merged with the envelope (KTD14). A unique violation on the one-running-per-agent index (AS6) answers "no work".
- KTD6. **One `LISTEN ci_dispatch` connection per replica wakes held polls.** The trigger notifies with the pool id on insert, and on update to `queued`. The hub wakes every waiter of that pool, and wakes all waiters after it reconnects. It uses a dedicated `pgx.Connect` connection, not the pool, and reconnects with a 1-30 s back-off. It waits for notifications in 5 s slices and pings with a 3 s deadline after a quiet slice; a failed ping takes the same reconnect path, so a half-open connection cannot silently stop wake-ups. A poll subscribes before its first claim attempt. Held polls also watch a stop context that `serve` cancels from `http.Server.RegisterOnShutdown`, so they answer `204` and never hold up `Shutdown`, while other in-flight requests finish normally.
- KTD7. **The leader holds `pg_try_advisory_lock(1)` (`store.LockScheduler`) on a dedicated connection.** It retries every 5 s and pings every 5 s with a 3 s deadline. A failed ping closes the connection and cancels the leader's work context. Right after connecting it sets `idle_session_timeout = '15s'` on that session, so PostgreSQL ends a leader that stopped pinging (dead host, lost network) and frees lock 1; another replica takes over within about 20 s. `leader.Run(ctx, fn)` runs `fn` only while leading.
- KTD8. **A watchdog pass is a fixed list of idempotent statements against the database clock.** Order:
  1. Grace check: on the first pass, or when the last fully successful pass is more than two ticks old, set `graceUntil = now + heartbeat timeout` (R17).
  2. Outside grace only: mark offline agents whose last heartbeat is older than the timeout.
  3. Fail every running dispatch whose agent is offline, with `AgentLost` (AS5). This sweep also catches a claim that raced the mark-offline step.
  4. Fail queued dispatches pinned to an agent offline for more than 5 minutes, with `AgentLost`.
  5. Set `cancel_requested_at` on running dispatches past `timeout_at`.
  6. Fail running dispatches past `cancel_requested_at + cancel_timeout_minutes`, with `TimedOut`.

  The tick (15 s), timeout, pinned grace (5 min) and lost-claim age (30 s) are constructor options, so tests can shorten them.
- KTD9. **Demands have one strict grammar: `name` or `name -equals value`.** The operator ignores case, and the value is the rest of the string, trimmed. Capability names and values compare case-insensitively. User capabilities replace system ones with the same name, also ignoring case. A demand that does not parse never matches, and the dispatcher logs it once per dispatch. The parser lives in `internal/server/dispatcher`, so the M7 compiler can reuse it.
- KTD10. **Registration is one transaction in a fixed lock order: token row, then agent row.** Steps:
  1. Lock the token row `FOR UPDATE`, so its use limit holds.
  2. Check the pool, creating it when the token allows.
  3. Resolve environments (AS9).
  4. Upsert the agent on `(pool_id, lower(name))` with `INSERT … ON CONFLICT DO UPDATE … RETURNING (xmax = 0)`, which tells a new agent from a re-registration and locks the row.
  5. On re-registration, fail its running dispatch with `AgentLost`.
  6. Replace its resources.
  7. Count the use and write the audit row with actor 0. Its data holds the token id and the client address, so an admin can find every agent a leaked token registered.
- KTD11. **The agent writes its files atomically, with their final protection from the start.** `configure` checks it can write the config directory before it calls `/register` (AS10). Each file is written to a temporary file and renamed into place. On Linux, `credentials.json` is created with mode `0600` and owned by the `ci-agent` user when that user exists. On Windows it is created with a protected DACL that grants SYSTEM and Administrators only: `D:P(A;;FA;;;SY)(A;;FA;;;BA)`. The service runs as LocalSystem, so on Windows `configure` also sets owner Administrators and the protected inheritable DACL `D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)` on the config and work folders, re-applying it when they already exist. A non-admin user who pre-created a folder then can no longer change `agent.json` or the files the service reads. `CI_AGENT_CONFIG_DIR` overrides the config directory for containers and tests.
- KTD12. **The service definition is plain data built by OS-independent code.** Linux tests check it. The Linux unit text is generated from one template, and a test compares it with `deploy/ci-agent.service`. That file changes to `Restart=on-failure` and `RestartPreventExitStatus=3`. Windows uses `svc/mgr` and `svc/eventlog` from `golang.org/x/sys`, with recovery actions restart after 5 s (3 times, reset after 1 day) and non-crash failure actions off, so exit 3 does not loop. Install and uninstall are idempotent (AS11).
- KTD13. **Agent exit codes are 0 (stopped), 1 (failure), 2 (usage) and 3 (secret refused).** `run` sends a first successful heartbeat before it starts polling, because a claim needs the agent online (AS18). After a claim it sends a `busy` heartbeat naming the dispatch and waits until one is accepted before the runner starts (AS1). Heartbeats carry capabilities until one is accepted (AS14). One warning is logged after 3 failures in a row (R20).
- KTD14. **M5 defines only the job message envelope.** The fields are `protocol`, `dispatchId`, `jobToken`, `timeoutInMinutes` and `cancelTimeoutInMinutes`. Everything else is the dispatch's stored `message`, which M7 fills and M8 reads. The envelope keys override any stored keys of the same name. `internal/protocol.JobMessage` holds only the envelope until M8.
- KTD15. **Two new settings: `CI_HEARTBEAT_TIMEOUT` (default `45s`, already documented) and `CI_AGENT_DIR` (default `/usr/share/ci/agents`).** Every other timer is a fixed default with an `Options` override for tests, not a new environment variable.
- KTD16. **Downloads sit in an outer mux in `serve`, next to the API handler.** They serve the two fixed names with `http.ServeContent`, without sign-in. A missing file answers `404`, so a development server without the image's binaries still starts. The server image builds both agent binaries with the same version stamp into `/usr/share/ci/agents`.
- KTD17. **The roadmap acceptance test runs a real agent binary against an in-process server with the default timers.** It lives in `internal/server/cli`, because `serve` and its `ready` callback are package-internal. It builds `cmd/ci-agent` with `go build` and serves plain HTTP, which the agent allows with `--insecure-dev`. It uses a temporary `CI_AGENT_CONFIG_DIR`, waits out the start-up grace, then kills the agent and asserts offline within 60 s. It takes about 110 s. Faster tests of the same logic use short timers through `Options`.
- KTD18. **The placeholder runner is a marked shortcut.** It completes each claimed job at once with `Failed` and an issue. It carries a `shortcut:` comment and the tech-debt row TD-37; M8 replaces it.

### Assumptions

These are planning bets from the flow analysis. They tighten requirements without changing scope; the units build them.

- AS1. A dispatch is `started` once a heartbeat naming it is accepted, or when it is completed (`started_at`). The agent starts no work on a dispatch until such a heartbeat is accepted. R15 requeues only a dispatch whose `started_at` is null; a started dispatch the agent no longer reports fails with `AgentLost`, so an agent restart mid-deployment (M8) never re-runs it.
- AS2. The agent exits 3 only on `401 unauthorized`. On `401 job_token_invalid` it drops the job and goes idle; this is also the answer to a repeated `complete`.
- AS3. Deleting an agent also fails the queued dispatches pinned to it with `AgentLost`, so they never become claimable by other agents.
- AS4. A claim fails silently (no work) when the agent was disabled, deleted, re-registered or marked offline since the poll began (AE5).
- AS5. `offline_at` is set when an agent is created or re-registered, because it starts offline. Any running dispatch of an offline agent fails with `AgentLost`.
- AS6. A partial unique index allows one running dispatch per agent (until TD-19).
- AS8. Resource names are unique per environment, ignoring case. A registration that would add a second `web-01` to `platform/production` answers `409`.
- AS9. Token creation accepts only `project/environment` entries (`400` otherwise). An agent's bare environment name that matches several entries answers `400` ("qualify the environment as project/name").
- AS10. `configure` checks that it can write the config directory before registering, so a failed write does not spend a token use. A write that still fails after registering says that a rerun spends another use. A retry after a lost register response is a re-registration of the same name and also spends a use; `max_uses` should leave room for that.
- AS11. `service install` does not add the `ci-agent` user to the `docker` group. It changes the owner of the work folder and of `credentials.json` (modes unchanged, links not followed), but of no other contents; the config folder and `agent.json` stay with root. Either order of `configure` and `service install` then leaves the secret readable by the service. Running install again updates the service; uninstalling a missing service exits 0. Missing `systemctl` or `useradd` fails with a hint to use `ci-agent run`.
- AS12. `GET /api/regtokens` needs `regtokens.manage`. Pool and agent lists need `*.read` at global scope. Environment routes are project-scoped: the handler checks the environment's project and answers `404` for an environment the caller cannot read.
- AS13. Re-registration never enables an agent an admin disabled. It keeps user capabilities and replaces system ones.
- AS14. Capability names are case-insensitive. The agent keeps sending capabilities until a heartbeat is accepted.
- AS15. "Offline within 60 s" holds once the watchdog has run without a gap for one heartbeat timeout; the acceptance test waits for that.
- AS16. `complete` takes `{result, outputs, issues}`. `result` must be `Succeeded`, `SucceededWithIssues`, `Failed` or `Canceled`. `issues` is stored on the dispatch; `outputs` is accepted and ignored until M8.
- AS17. An agent's state is `offline` when not online, else `disabled` when not enabled, else `busy` when it has a running dispatch, else `idle`. Pool counts and the `status` filter use the same rule.
- AS18. A claim needs the agent online. An agent that has registered but not yet heartbeated gets no work.

### High-Level Technical Design

Components and connections:

```mermaid
flowchart TB
  admin[Admin / API client] -->|"/api/regtokens, pools, agents, environments"| api
  agent[ci-agent] -->|"/api/agent/v1/*"| agentapi
  script[Provisioning script] -->|"/download/*"| dl[Download handler]
  subgraph replica[ci-server replica]
    api[User API: M4 gates + RBAC]
    agentapi[Agent API: own gate]
    disp[dispatcher: match + claim]
    hub[Wake-up hub]
    lead[leader] --> wd[watchdog]
  end
  agentapi --> disp
  disp --> hub
  api --> db[(PostgreSQL)]
  agentapi --> db
  disp --> db
  hub -. "LISTEN ci_dispatch (dedicated conn)" .- db
  lead -. "pg_try_advisory_lock(1) (dedicated conn)" .- db
  wd --> db
```

Claim and wake-up:

```mermaid
sequenceDiagram
  participant A as ci-agent
  participant P as poll handler
  participant H as hub
  participant D as PostgreSQL
  A->>P: GET jobs/next?wait=30 (cas_ secret)
  P->>D: authenticate secret
  P->>H: subscribe(pool)
  loop until claimed, deadline or shutdown
    P->>D: read up to 100 queued candidates (no locks)
    P->>P: match demands
    P->>D: tx: lock agent FOR SHARE, pick FOR UPDATE SKIP LOCKED, set running
    alt claimed
      P-->>A: 200 JobMessage
    else nothing
      H-->>P: wake (NOTIFY for this pool, or listener reconnected)
    end
  end
  P-->>A: 204
```

Dispatch lifecycle:

```mermaid
stateDiagram-v2
  [*] --> queued: created (tests in M5, scheduler in M7)
  queued --> running: claimed
  running --> queued: lost claim, not started (AS1)
  running --> finished: complete
  running --> finished: AgentLost (offline, re-registered, deleted, started then unreported)
  running --> finished: TimedOut after cancel grace
  queued --> finished: AgentLost (pinned agent offline 5 min or deleted)
```

Watchdog pass:

```mermaid
flowchart TB
  t[tick, leader only] --> g{first pass, or last good pass older than 2 ticks?}
  g -->|yes| s[graceUntil = now + timeout]
  g -->|no| c
  s --> c{now >= graceUntil?}
  c -->|yes| m[mark stale agents offline]
  c -->|no| f
  m --> f[fail running dispatches of offline agents]
  f --> p[fail queued dispatches pinned to agents offline 5 min]
  p --> x[flag running dispatches past timeout_at]
  x --> k[fail flagged dispatches past cancel grace: TimedOut]
  k --> r{all statements ok?}
  r -->|yes| l[lastGoodPass = now]
  r -->|no| e[log; lastGoodPass unchanged]
```

Data model (`migrations/0002_agents.sql`):

```mermaid
erDiagram
  projects ||--o{ environments : has
  environments ||--o{ environment_resources : has
  agents ||--o{ environment_resources : "joins as"
  pools ||--o{ agents : contains
  pools ||--o{ dispatches : queues
  agents |o--o{ dispatches : "runs (agent_id)"
  agents |o--o{ dispatches : "pinned (pinned_agent_id)"
  users |o--o{ registration_tokens : created_by
```

### Output Structure

```text
migrations/0002_agents.sql
internal/protocol/protocol.go
internal/server/dispatcher/   demand.go, claim.go, hub.go (+ tests)
internal/server/leader/       leader.go (+ test)
internal/server/watchdog/     watchdog.go (+ test)
internal/server/store/        pools.go, regtokens.go, agents.go, environments.go, dispatches.go (+ tests)
internal/server/api/          agentapi.go, regtokens.go, pools.go, agents.go, environments.go (+ tests)
internal/agent/               config.go, client.go, capabilities.go, run.go, runner.go (+ tests)
internal/agent/cli/           cli.go, configure.go (+ tests)
internal/agent/service/       service.go, unit.go, service_linux.go, service_windows.go, service_other.go, eventlog_windows.go (+ tests)
```

### Sequencing

U1 first (schema and credentials), then U2 and U4 in either order, U3 after U2, U5 after U2. U6 wires U2, U3 and U5 into `serve`. The agent units U7 and U8 need only `internal/protocol` from U2. U9 needs U6 and U8. U10 closes the milestone.

### System-Wide Impact

- **Auth boundaries:** three new credential kinds and a second gate. The matrix test and the agent-auth tests prove each credential works only on its own side (KTD3, KTD4).
- **Audit:** agent-initiated rows use actor 0. `secretKeys` in `internal/server/store/audit.go` gains `registrationToken`, `agentSecret` and `jobToken` so no value can reach the log (R27).
- **Database connections:** each replica holds two connections outside the pool (listener, leader). A transaction-pooling proxy breaks both; `docs/configuration.md` says so.
- **Shutdown:** held polls end at shutdown (KTD6), so the 10 s shutdown timeout still holds.
- **Server image:** grows by the two agent binaries (KTD16).
- **Lint:** the brand test scans code, SQL and docs; capability names and comments must use neutral words.
- **Dependencies:** `golang.org/x/sys` becomes a direct requirement; `NOTICE` already lists it.

### Risks

| Risk | Mitigation |
|---|---|
| Windows service code is never run by the Linux test run | The service definition is data tested on Linux (KTD12). `GOOS=windows go vet` and `make cross` compile it. A live install is a manual check (Success Criteria). |
| A dead leader host keeps the advisory lock until PostgreSQL ends its session, which stretches the 60 s bound | `idle_session_timeout` on the leader session ends it about 15 s after the last ping (KTD7); `docs/configuration.md` states the resulting worst case. |
| The acceptance test takes about 110 s and depends on wall-clock timing | One default-timer test; the other watchdog tests use short timers. Assertions use database timestamps, not sleeps alone. |
| Snapshot races between claim, disable, delete and the watchdog | Row locks in a fixed order (KTD5, KTD10) plus the offline sweep (KTD8 step 3). Concurrency tests cover disable and delete mid-claim. |

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Schema, credentials and admin-object store | `migrations/0002_agents.sql`, `internal/server/auth/secret.go`, `internal/server/store/{pools,regtokens,agents,environments}.go` | none |
| U2 | Dispatch store, dispatcher and wake-up hub | `internal/protocol/protocol.go`, `internal/server/store/dispatches.go`, `internal/server/dispatcher/*` | U1 |
| U3 | Agent API: register, heartbeat, poll, complete | `internal/server/api/agentapi.go`, `internal/server/api/server.go` | U1, U2 |
| U4 | Admin REST routes and matrix rows | `internal/server/api/{regtokens,pools,agents,environments}.go`, `internal/server/api/matrix_test.go` | U1 |
| U5 | Leader and watchdog | `internal/server/leader/leader.go`, `internal/server/watchdog/watchdog.go` | U1, U2 |
| U6 | Server wiring, settings and image | `internal/server/config/config.go`, `internal/server/cli/serve.go`, `deploy/server.Dockerfile` | U2, U3, U5 |
| U7 | Agent files, client, capabilities and configure | `internal/agent/{config,client,capabilities}.go`, `internal/agent/cli/*`, `cmd/ci-agent/main.go` | U2 |
| U8 | Agent loops, placeholder runner and service install | `internal/agent/{run,runner}.go`, `internal/agent/service/*`, `deploy/ci-agent.service` | U7 |
| U9 | Roadmap acceptance test | `internal/server/cli/agent_e2e_test.go` | U6, U8 |
| U10 | Documentation | `docs/agents.md`, `docs/api/*.md`, `docs/tech-debt.md`, ADRs | U1-U9 |

### U1. Schema, credentials and admin-object store

- **Goal:** the tables, trigger and credential helpers exist, along with the store queries for pools, registration tokens, agents, environments and resources.
- **Requirements:** R1, R2, R3, R4, R5, R6, R7, R8, R27; AS3, AS5, AS8, AS9, AS13, AS17.
- **Dependencies:** none.
- **Files:**
  - `migrations/0002_agents.sql`
  - `internal/server/auth/secret.go`, `internal/server/auth/auth_test.go`
  - `internal/server/store/pools.go`, `regtokens.go`, `agents.go`, `environments.go`, with tests `regtokens_test.go`, `agents_test.go`, `environments_test.go`
  - `internal/server/store/audit.go`, `internal/server/store/audit_test.go`, `internal/server/store/migrate_test.go`
- **Approach:**
  1. Write the migration per KTD2 in the 0001 style: identity ids, `timestamptz` with `now()` defaults, `lower(name)` unique indexes, a comment on each table. Add the partial indexes `(pool_id, id) WHERE status = 'queued'` and the unique `(agent_id) WHERE status = 'running'` (AS6), the unique `(environment_id, lower(name))` on resources (AS8), and the `pg_notify` trigger (KTD6). Add no index on `last_heartbeat_at`.
  2. Add the `NewRegToken`, `NewAgentSecret` and `NewJobToken` helpers (KTD3).
  3. Write the store functions: create, list and revoke tokens; create and list pools with state counts (AS17); list, patch and delete agents. Delete locks the agent row and fails its running and pinned queued dispatches before the delete (AS3). Also create and list environments, and list, retag and remove resources.
  4. Write `Register(ctx, tx, …)` in `agents.go` per KTD10. It returns typed errors that U3 maps to 401, 403, 404, 400 and 409.
  5. Extend `secretKeys` (System-Wide Impact).
- **Patterns to follow:** `internal/server/store/tokens.go` (column const, scan helper, `RETURNING`, DB-clock expiry), `projects.go` (`only` filter), `users.go` (`lockUser`), `conflict`, `affected`, `one`.
- **Test scenarios:**
  - Covers AE2. A token with `max_uses` 1: two concurrent registrations, exactly one succeeds and `uses` ends at 1.
  - Registration with a revoked token, and with an expired one (backdated by SQL), is refused.
  - Covers AE1. A pool outside the token's scope is refused as out of scope. A listed missing pool with `auto_create` is created with `auto_created` true. Without `auto_create` it is reported missing.
  - A bare environment name matching one token entry resolves to it. Matching two entries is reported ambiguous. A qualified name the token does not list is out of scope. A listed environment that does not exist is reported missing.
  - Covers AE3. Re-registering `web-01` as `WEB-01` keeps the id and replaces the secret hash. It replaces resources, keeps user capabilities, and fails the running dispatch with `AgentLost`. With a hold token it sets `enabled` false. An admin-disabled agent stays disabled with a non-hold token (AS13).
  - A second agent named `web-01` from another pool joining the same environment gets a conflict (AS8).
  - A new or re-registered agent has `online` false and `offline_at` set (AS5).
  - Deleting an agent fails its running dispatch and a queued dispatch pinned to it. Afterwards its secret hash finds nothing (AS3).
  - The pool counts report one agent in each state: idle, busy, offline and disabled (AS17).
  - The audit redaction test covers `registrationToken`, `agentSecret` and `jobToken`.
  - The three credential helpers return their prefix plus 43 characters, and their hash equals `Hash(value)`.
- **Verification:** store tests pass against PostgreSQL 16, and the template database picks up `0002_agents.sql`.

### U2. Dispatch store, dispatcher and wake-up hub

- **Goal:** a dispatch can be created (by tests), claimed exactly once by a matching agent, and a held poll wakes when one is queued.
- **Requirements:** R11, R12, R14, R15; AS1, AS4, AS6, AS18; AE4.
- **Dependencies:** U1.
- **Files:**
  - `internal/protocol/protocol.go`
  - `internal/server/store/dispatches.go`, `internal/server/store/dispatches_test.go`
  - `internal/server/dispatcher/demand.go`, `claim.go`, `hub.go`, with tests `demand_test.go`, `claim_test.go`, `hub_test.go`
- **Approach:**
  1. `internal/protocol`: register, heartbeat and complete request and response types, the `JobMessage` envelope (KTD14), the error codes from KTD4, and the issue type.
  2. Store: `CreateDispatch` (used by tests until M7), the candidate read, `Claim` per KTD5, `Complete` (job token, agent and `running` must match; sets `started_at` when empty) and `MarkStarted`. Add the heartbeat helpers for lost-claim requeue and fail (AS1) and for the cancel list (R10).
  3. Dispatcher: demand parsing and matching per KTD9, and a `Claim(agent)` that ties the store calls together.
  4. Hub: per-pool waiter sets, `Subscribe` and `Unsubscribe`, `Wake(pool)`, `WakeAll`, and `Run(ctx, connect)` with the listener loop, the liveness ping and the reconnect back-off (KTD6).
- **Patterns to follow:** store style from U1; `migrate.go` for a dedicated connection that is closed on error.
- **Test scenarios:**
  - Demand parsing: `docker`, `Agent.OS -equals Linux`, `Agent.OS -EQUALS linux` and `java -equals  17 ` (trimmed) parse. `-equals` alone and `a -contains b` do not, and never match.
  - Matching: a user `Docker=no` replaces system `docker`; names and values match regardless of case.
  - Covers AE4. A dispatch demanding `docker` and `Agent.OS -equals linux` is skipped by an agent without `docker` and claimed by one with it.
  - Two agents claim concurrently through separate connections, 50 times with 10 dispatches; every dispatch is claimed exactly once.
  - A dispatch pinned to agent A is never offered to agent B. A is offered it ahead of an older unpinned one only by age order.
  - Covers AE5 (claim side). A claim after the agent is disabled, deleted, re-registered or marked offline returns no work (AS4).
  - An agent with a running dispatch gets no second claim (AS6).
  - The claimed message carries the envelope over a stored message that tries to set `jobToken`.
  - `Complete` with the wrong job token, another agent's secret or an already finished dispatch changes nothing.
  - Hub: a subscriber of pool 1 wakes on a notification for pool 1 and not for pool 2. After the listener connection is killed (`pg_terminate_backend`) and reconnects, every subscriber wakes.
  - A dispatch inserted while a poll waits is claimed within 2 s (R11).
- **Verification:** the dispatcher and store tests pass, also under the race detector.

### U3. Agent API: register, heartbeat, poll, complete

- **Goal:** the four agent endpoints work behind their own gate, and no credential crosses between the user and agent APIs.
- **Requirements:** R7, R8, R9, R10, R11, R12, R13, R15; AS1, AS2, AS14, AS16, AS18; AE3, AE5, AE6.
- **Dependencies:** U1, U2.
- **Files:**
  - `internal/server/api/agentapi.go`, `internal/server/api/agentapi_test.go`
  - `internal/server/api/server.go`, `internal/server/api/errors.go`
  - `internal/server/api/matrix_test.go`, `internal/server/api/helpers_test.go`
- **Approach:**
  1. Add `agentTable()` and its gate (KTD4); register its rows on the same mux.
  2. Add server `Options` for the hub, the poll stop context (KTD6) and the agent timers (heartbeat seconds, poll wait, lost-claim age).
  3. Register maps U1's typed errors to statuses. It answers `{agentId, secret, heartbeatSeconds, pollWaitSeconds}`, passes the client address to the audit row (KTD10), and logs failed attempts at warn with the client address, never the token.
  4. Heartbeat runs one authenticating `UPDATE`, then the lost-claim step (AS1), `MarkStarted` for a reported running dispatch, and the cancel list (R10). It answers `{cancel, drain: !enabled}`. A `status` other than `idle` or `busy` gets `400`.
  5. Poll clamps `wait` to 1..30 (default 30) and runs the subscribe, claim and wait loop until the deadline, the request ends, or the stop context ends (KTD6).
  6. Complete validates `result` (AS16) and answers `204`.
- **Patterns to follow:** `server.go` `table()`, `gates()` and `fail()`; `decode` and `writeJSON`; `store.Audit` with actor 0.
- **Test scenarios:**
  - A `cit_` token, a session cookie and a missing header on each agent route answer `401`. A `cas_` secret on `GET /api/me` and `GET /api/projects` answers `401` (R9).
  - Covers AE3. Re-registering keeps the agent id. The old secret then gets `401 unauthorized` on heartbeat, and an `agent.reregister` audit row with actor 0 holds the token id and client address and no secret value.
  - A disabled agent heartbeats with `200` and `drain: true`. A deleted agent gets `401` (R9).
  - Covers AE5. A poll held while the agent is disabled mid-wait does not claim a newly queued dispatch pinned to it, and ends with `204`.
  - Covers AE6. A dispatch claimed 40 s ago (backdated) and reported idle is queued again, still pinned, and the next poll claims it. The same dispatch with `started_at` set fails with `AgentLost` instead (AS1).
  - A `busy` heartbeat naming a running dispatch of this agent sets its `started_at`; naming another agent's dispatch changes nothing.
  - Complete with a stale job token answers `401 job_token_invalid`, and with a refused secret `401 unauthorized` (AS2). A bad `result` gets `400`.
  - A poll with `wait=0`, `wait=99` and `wait=x` is clamped and answers `204` within the clamped time.
  - Cancelling the stop context ends a held poll with `204` at once.
  - The matrix completeness check fails when a mux pattern is in neither table.
- **Verification:** the API tests pass, and `TestMatrix` still covers every user route.

### U4. Admin REST routes and matrix rows

- **Goal:** admins and readers manage and see tokens, pools, agents, environments and resources through `/api`, with RBAC and audit.
- **Requirements:** R1, R2, R3, R4, R5, R6, R27; AS3, AS9, AS12, AS17; AE1, AE2.
- **Dependencies:** U1.
- **Files:**
  - `internal/server/api/regtokens.go`, `pools.go`, `agents.go`, `environments.go`
  - `internal/server/api/server.go`, `internal/server/api/matrix_test.go`
  - `internal/server/api/admin_agents_test.go`
- **Approach:**
  1. Add these table rows with AS12's permissions: `GET`/`POST /api/regtokens`, `POST /api/regtokens/{id}/revoke`, `GET`/`POST /api/pools`, `GET /api/agents`, `PATCH`/`DELETE /api/agents/{id}`, `GET`/`POST /api/environments`, `GET /api/environments/{id}/resources`, and `PATCH`/`DELETE /api/environments/{id}/resources/{resourceId}`. Shapes follow the Environments and Agents and pools sections of `docs/api/rest.md`. Add a `project(...)` row modifier next to `sessionOnly` and `pending`. `POST /api/regtokens` accepts API tokens, as the rotation runbook and `docs/rbac.md` expect, and calls `c.hold(tx)` like `createToken`.
  2. Validation: pool and environment names use `projectRule`; the expiry must be 1 to 365 days away; token environments must be `project/environment` (AS9); `PATCH /api/agents/{id}` with neither field gets `400`.
  3. Environment handlers load the environment and check `c.p.Can(perm, project)`, answering `404` when the caller cannot read the project (AS12).
  4. Audit each mutation with the R27 action names.
- **Patterns to follow:** `tokens.go` (one-time value, `c.hold`), `projects.go` (`only` filter, conflict mapping), `users.go` (PATCH with pointer fields), matrix `prep` with `f.next()`.
- **Test scenarios:**
  - Matrix rows for every new route, with want strings per AS12. Environment rows prepare an environment in a project the `m.otheradmin` caller cannot manage. The matrix gains a want letter for "hidden" (`404`), used where AS12 answers `404` instead of `403`.
  - Covers AE2 (revoke side). A revoked token is refused at registration at once, and revoking twice answers `204` both times.
  - Token creation with `allowedEnvironments: ["production"]` gets `400`; with an expiry 400 days away, `400`; with no pools, `400`.
  - The token list shows uses, expiry and revoked state, and never a `token` field.
  - Pool creation with a duplicate name gets `409`; `GET /api/pools` returns state counts.
  - The agent list filters by `pool` and `status`, and pages with the cursor.
  - `PATCH` replaces `userCapabilities` as a whole, and an empty map clears them.
  - `DELETE /api/agents/{id}` fails its running and pinned dispatches and writes `agent.delete` (AS3).
  - Resource retag and remove are audited, and the agent stays in its pool.
  - A developer of project `a` gets `404` for an environment of project `b`.
- **Verification:** `TestMatrix` passes with rows for every new route; the admin tests pass.

### U5. Leader and watchdog

- **Goal:** exactly one replica runs the watchdog. It marks silent agents offline after the grace rule and fails the work they held.
- **Requirements:** R16, R17, R18; AS1, AS5, AS15; AE7; F3.
- **Dependencies:** U1, U2.
- **Files:**
  - `internal/server/leader/leader.go`, `internal/server/leader/leader_test.go`
  - `internal/server/watchdog/watchdog.go`, `internal/server/watchdog/watchdog_test.go`
  - `internal/server/store/dispatches.go` (watchdog statements)
- **Approach:**
  1. Leader per KTD7, taking a connect function and the session idle limit so tests can pass `storetest` URLs and a short limit.
  2. Watchdog per KTD8. `Pass(ctx)` is exported for tests; `Run(ctx)` ticks and calls `Pass`. Grace state lives in memory, so a new leader starts in grace.
  3. The store statements each run on their own and compare against `now()` in SQL.
- **Patterns to follow:** `migrate.go` (dedicated connection, `Hijack().Close` on error), the housekeeping loop in `serve.go`.
- **Test scenarios:**
  - Two leaders against one database: exactly one runs `fn`. Killing its backend (`pg_terminate_backend`) hands leadership to the other within the retry interval (short timer).
  - A leader whose pings stop (simulated by blocking its ping) loses its session to `idle_session_timeout`, and the other takes over within the limit plus one retry interval.
  - Covers AE7 (grace). A first pass with an agent whose heartbeat is 2 minutes old marks no one offline. After a pass beyond the grace (short timers), it is offline and its running dispatch has `AgentLost`.
  - Missing two ticks, simulated by calling `Pass` after a gap longer than two ticks, re-enters grace.
  - A pass failure (cancelled context mid-pass) does not update the last good pass.
  - A running dispatch of an agent already offline is failed by the sweep, even during grace (AS5).
  - A queued dispatch pinned to an agent offline for 6 minutes fails; one offline for 4 minutes stays queued.
  - A dispatch past `timeout_at` gets `cancel_requested_at`. Once that is older than the cancel grace, it fails with `TimedOut`.
  - Running `Pass` twice in a row changes nothing the second time.
  - Covers R18. An offline agent that heartbeats is online again.
- **Verification:** the leader and watchdog tests pass with short timers.

### U6. Server wiring, settings and image

- **Goal:** `ci-server serve` runs the hub, leader, watchdog and downloads, ends held polls at shutdown, and the image ships both agent binaries.
- **Requirements:** R11, R16, R26; KTD6, KTD15, KTD16.
- **Dependencies:** U2, U3, U5.
- **Files:**
  - `internal/server/config/config.go`, `internal/server/config/config_test.go`
  - `internal/server/cli/serve.go`, `internal/server/cli/cli_test.go`
  - `deploy/server.Dockerfile`, `deploy/docker-compose.yml`
- **Approach:**
  1. Config: add `HeartbeatTimeout` and `AgentDir` with the existing parse and error style.
  2. `serve`: create the hub and run its listener; run `leader.Run` with the watchdog. Build an outer mux holding `/download/` and the API handler. Pass a poll stop context to the API through `api.Options` and cancel it from `srv.RegisterOnShutdown`; leave `BaseContext` unset. Stop the goroutines when `ctx` ends.
  3. Dockerfile: build `ci-agent` for linux/amd64 and windows/amd64 with the same ldflags, and copy them to `/usr/share/ci/agents`.
- **Patterns to follow:** the housekeeping goroutine and shutdown in `serve.go`, and `config.Load`'s error collection.
- **Test scenarios:**
  - `CI_HEARTBEAT_TIMEOUT=abc` and `0s` are rejected with the documented message; the defaults are `45s` and `/usr/share/ci/agents`.
  - `GET /download/ci-agent-linux-amd64` serves a file from a temporary `CI_AGENT_DIR` without sign-in and honours `Range`. Other names and a missing file get `404`.
  - With a poll held, cancelling `serve`'s context returns well within the 10 s shutdown timeout.
  - A non-poll request in flight when shutdown starts still completes with its normal status.
- **Verification:** the CLI tests pass, the image builds, and a container created from it holds both binaries under `/usr/share/ci/agents`.

### U7. Agent files, client, capabilities and configure

- **Goal:** `ci-agent configure` registers a machine and leaves its files in place with the right protection, and `ci-agent version` still works.
- **Requirements:** R19, R23, R24, R25 (version); AS9, AS10, AS14; KTD11.
- **Dependencies:** U2 (`internal/protocol`).
- **Files:**
  - `internal/agent/config.go`, `client.go`, `capabilities.go`, with tests `config_test.go`, `client_test.go`, `capabilities_test.go`
  - `internal/agent/acl_windows.go`, `internal/agent/acl_other.go`
  - `internal/agent/cli/cli.go`, `internal/agent/cli/configure.go`, `internal/agent/cli/cli_test.go`
  - `cmd/ci-agent/main.go`; `internal/version/version.go` and its test, if `Run` loses its last caller
- **Approach:**
  1. Config: default directories per OS and the `CI_AGENT_CONFIG_DIR` override; `agent.json` and `credentials.json` written per KTD11.
  2. Client: base URL, bearer secret, `X-Job-Token`, decoding of the `{error:{code,message}}` body, and timeouts of `wait + 10 s` for polls and 30 s otherwise.
  3. Capabilities per R23, using `exec.LookPath` only, merged with `--capability` values (AS14).
  4. `configure`:
     1. Validate flags; refuse `http://` without `--insecure-dev`; default `--name` to the host name, checked against the agent name rule.
     2. Create the config and work folders (on Windows with the owner and DACL from KTD11) and preflight the config directory.
     3. Register, retrying network errors and 5xx up to 5 times; `401`, `403`, `404`, `400` and `409` stop with the server's message and exit 1.
     4. Write both files, create the work folder, and chown to `ci-agent` when that user exists.
- **Patterns to follow:** `internal/server/cli/cli.go` (`Run(args, stdout, stderr, getenv) int`, `flag.ContinueOnError`, exit codes), `bootstrap.go` (flag usage).
- **Test scenarios:**
  - `configure` against an `httptest` server writes both files. `credentials.json` has mode `0600` and the secret, and `agent.json` has the URL, id and pool.
  - An `http://` URL without `--insecure-dev` exits 1 before any request.
  - A `403` from the server prints its message and exits 1 with no files written.
  - Two `503` answers, then a `200`: three requests and success. Five `503` answers: exit 1.
  - An unwritable config directory exits 1 before `/register` is called (AS10).
  - The Windows folder security descriptor string and owner are built by testable code and match KTD11; `make cross` compiles the code that applies them.
  - Capability detection with a `PATH` holding fake `git` and `docker` files reports their paths, plus `Agent.OS` `Linux` and `Agent.OSArchitecture` `X64` on amd64.
  - `--capability docker=no` overrides the detected `docker`.
  - A host name such as `bad/name` without `--name` exits 1 with the hint.
  - `ci-agent version` prints `ci-agent dev`; an unknown command prints usage and exits 2.
- **Verification:** the agent tests pass, and `make cross` builds the Windows binary with the ACL code.

### U8. Agent loops, placeholder runner and service install

- **Goal:** `ci-agent run` heartbeats, polls one job at a time, and stops on a refused secret. `service install` and `uninstall` manage the service on Windows and Linux.
- **Requirements:** R10, R20, R21, R22, R25; AS2, AS11, AS14, AS18; KTD12, KTD13, KTD18.
- **Dependencies:** U7.
- **Files:**
  - `internal/agent/run.go`, `internal/agent/runner.go`, `internal/agent/run_test.go`
  - `internal/agent/service/service.go`, `unit.go`, `service_linux.go`, `service_windows.go`, `service_other.go`, `eventlog_windows.go`, `service_test.go`
  - `internal/agent/cli/cli.go`
  - `deploy/ci-agent.service`, `deploy/cloud-init.yaml`, `deploy/user-data.ps1`
- **Approach:**
  1. `run`: load files, detect capabilities, and send the first accepted heartbeat. Then start the heartbeat ticker and the poll loop, sharing `drained` and the current dispatch. After a claim, send a `busy` heartbeat naming the dispatch and wait until one is accepted before the runner starts (AS1). Back off 1 to 60 s with ±20% jitter on errors. On a refused secret (AS2), log and exit 3. On a stop signal or SCM stop, exit 0.
  2. Runner: placeholder per KTD18. It completes with `Failed` and the issue "this agent build cannot run jobs yet". A `job_token_invalid` answer is logged and dropped.
  3. Service:
     1. Service definition data (name, start type, account, arguments, unit text) is built by OS-independent code.
     2. Linux: create the user with `useradd --system` when missing, chown the work folder and `credentials.json` per AS11, write the unit, and run `daemon-reload`.
     3. Windows: `mgr.CreateService` or `UpdateConfig`, recovery actions, and `eventlog.InstallAsEventCreate`. `run` detects `svc.IsWindowsService()` and logs to the Event Log there.
  4. Update `deploy/ci-agent.service` to the generated text. Remove the `chown -R` from `cloud-init.yaml` now that `configure` and `service install` set ownership. Install the Windows binary to `C:\Program Files\ci-agent` in `deploy/user-data.ps1`, a folder only admins can write (KTD11).
- **Patterns to follow:** server `serve` loop shutdown; Windows-only files behind build tags with the SPDX line first.
- **Test scenarios:**
  - Against a fake agent API: the first heartbeat carries capabilities. After a `500`, the next one still carries them. After a `200`, they stop (AS14).
  - No poll is sent before the first accepted heartbeat (AS18).
  - A poll answering a job leads to a `busy` heartbeat naming it, then one `complete` with `Failed` and the issue, then polling resumes. No `complete` is sent before that heartbeat is accepted (AS1).
  - `drain: true` stops polling after the current job; `drain: false` resumes it.
  - A `401 unauthorized` on heartbeat ends `run` with exit 3. A `401 job_token_invalid` on complete keeps the agent running (AS2).
  - Three heartbeat failures in a row log one warning.
  - Poll back-off grows from 1 s to at most 60 s and resets after a success (checked with an injected sleeper).
  - The generated Linux unit equals `deploy/ci-agent.service` for `/usr/local/bin/ci-agent`.
  - The Windows service definition has name `ci-agent`, automatic delayed start, LocalSystem, argument `run`, recovery restart after 5 s, and Event Log source `ci-agent`.
  - Linux install with a fake command runner: `useradd` runs only when the user is missing, `usermod` never runs (AS11), and the unit path and `daemon-reload` are as specified.
  - `configure` with no `ci-agent` user, then install: `credentials.json` ends owned by `ci-agent` with mode `0600`, the config folder and `agent.json` stay owned by root, and a link in place of `credentials.json` is not followed (AS11).
- **Verification:** the agent tests pass; `GOOS=windows go vet ./...` and `make cross` compile the Windows files.

### U9. Roadmap acceptance test

- **Goal:** an automated test proves the M5 roadmap acceptance with default timers: a real agent registers, shows online, is killed, and shows offline within 60 seconds.
- **Requirements:** Success Criteria 1; R7, R10, R16, R17; AE7; KTD17.
- **Dependencies:** U6, U8.
- **Files:** `internal/server/cli/agent_e2e_test.go`
- **Approach:**
  1. Build `cmd/ci-agent` into a temporary directory.
  2. Start `serve` on `127.0.0.1:0` without TLS against a fresh `storetest` database. Bootstrap an admin, then create a pool, an environment and a token through the API.
  3. Run `configure --insecure-dev` with a temporary `CI_AGENT_CONFIG_DIR`, then `run` as a child process.
  4. Wait until the agent is online and the grace period has passed, then kill the process. Then mark a new dispatch `running` for the agent through the store; the live agent would have completed any dispatch it claimed at once (R21).
  5. Poll the database until `online` is false, and assert that `offline_at` is at most 60 s after the kill.
  6. Skip with a clear message when `go` is not on `PATH`.
- **Patterns to follow:** `cli_test.go` (`serve` with `ready`, temporary databases).
- **Test scenarios:**
  - Covers AE7 and F1-F3. Register, online, kill, then offline within 60 s of the kill, with `AgentLost` on the dispatch the test marked running after the kill.
- **Verification:** the test passes in `make test` with the database, in about two minutes.

### U10. Documentation

- **Goal:** the design docs describe what M5 built, with no stale TBDs for the settled items.
- **Requirements:** all R; AS1-AS18.
- **Dependencies:** U1-U9.
- **Files:**
  - `docs/agents.md`, `docs/api/agent-protocol.md`, `docs/api/rest.md`
  - `docs/configuration.md`, `docs/rbac.md`, `docs/security.md`, `docs/architecture.md`
  - `docs/environments-and-approvals.md`, `docs/tech-debt.md`, `docs/roadmap.md`, `README.md`
  - `docs/adr/0013-agent-registration-claims-and-liveness.md`, `docs/adr/0001-pull-model-long-poll.md`
  - `docs/runbooks/rotate-registration-token-and-agent-secret.md`, `docs/runbooks/agent-lost-during-deployment.md`
- **Approach:**
  1. Settle each `docs/agents.md` open item with its R, KTD or AS.
  2. Make capability examples show paths, and token examples show `project/environment`.
  3. Add the error codes, the `issues` field and the started and lost-claim rules to the protocol doc.
  4. Close TD-01, and add TD-37 (placeholder runner), TD-38 (100-candidate cap), TD-39 (wake-all per pool) and TD-40 (fleet-wide partition).
  5. Mark ADR 0013 implemented and record ADR 0001's wake-up decision.
  6. Note that the runbook's "disable, then rotate" leaves the agent disabled until an admin enables it (AS13).
- **Test expectation:** none. Docs only; the brand and SPDX lint tests still run over them.
- **Verification:** no `TBD` remains for an item this milestone settled, and the lint tests pass.

---

## Verification Contract

Every command runs through `scripts/dev.sh` in Git Bash with `MSYS_NO_PATHCONV=1`, with the `pipelines-testdb` container running.

| Gate | Command | Pass |
|---|---|---|
| Format | `scripts/dev.sh sh -c 'gofmt -l .'` | no output |
| Modules | `scripts/dev.sh go mod tidy -diff` | no diff; `golang.org/x/sys` is direct |
| Tests | `scripts/dev.sh make test` | passes with `CI_REQUIRE_DB=1`, including the acceptance test |
| Race | `scripts/dev.sh go test -race ./internal/server/dispatcher/... ./internal/server/store/... ./internal/server/api/... ./internal/agent/...` | passes |
| Lint and cross | `scripts/dev.sh make lint cross` | vet, staticcheck, licence, brand and SPDX pass; both agent binaries build |
| Windows vet | `scripts/dev.sh sh -c 'GOOS=windows go vet ./...'` | passes |
| Image | `docker build -f deploy/server.Dockerfile .` | builds; both agent binaries are under `/usr/share/ci/agents` |

## Definition of Done

- Every unit's verification holds, and every gate above passes in one run.
- Each shortcut in code carries a `shortcut: <limit>, <when to upgrade> (TD-nn)` comment with a matching `docs/tech-debt.md` row; TD-01 is closed.
- No third-party CI product name appears outside `docs/migration/`.
- No code from abandoned approaches is left in the diff.
- The docs in U10 match the code; ADR 0013 is marked implemented.
- Nothing is committed (user direction until M15).
