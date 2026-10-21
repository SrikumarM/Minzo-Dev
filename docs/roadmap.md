# Roadmap

> Status: design specification (Phase A). Not implemented yet.

This page lists the delivery phases of the platform: Phase A (this documentation set), then
milestones M1–M15 with their steps and acceptance criteria, the end-to-end acceptance scenario,
and the open decisions. It is for contributors planning work and reviewers checking that a
milestone is done.

## Working rules for every milestone

- Implementation starts only after the Phase A documents and examples are reviewed and approved.
- Write the tests in the same change as the code. Review, then commit.
- One commit per milestone.
- The commit author uses an `@batikair.com.my` address (open item O5).
- Commits are not pushed as part of a milestone.
- Any deliberate shortcut gets a `shortcut:` code comment and a row in
  [tech-debt.md](tech-debt.md).

## Phase A: documentation and examples (current)

No Go, SPA or SQL code. The output is the design documents and example files.

| File | Content |
|---|---|
| `README.md` | Overview, quick start, documentation index |
| `LICENSE`, `NOTICE`, [TRADEMARKS.md](TRADEMARKS.md) | Licensing and naming rules |
| [architecture.md](architecture.md), [git-hosts.md](git-hosts.md), [adr/](adr/) 0001–0010 | Architecture and decisions |
| [yaml-reference.md](yaml-reference.md), [expressions.md](expressions.md), [variables.md](variables.md), [logging-commands.md](logging-commands.md) | Pipeline language |
| [deployment-strategies.md](deployment-strategies.md), [environments-and-approvals.md](environments-and-approvals.md), [artifacts-and-redeploy.md](artifacts-and-redeploy.md) | Deployments, gates, artifacts |
| [agents.md](agents.md), [rbac.md](rbac.md), [security.md](security.md), [configuration.md](configuration.md) | Operations and security |
| [tasks/README.md](tasks/README.md) and one page per Tier 1 task (20 pages), [plugin-sdk.md](plugin-sdk.md) | Tasks and plugins |
| [api/rest.md](api/rest.md), [api/agent-protocol.md](api/agent-protocol.md) | APIs |
| [migration/README.md](migration/README.md) | Migration tool (the only document that names the third-party format) |
| `roadmap.md`, [tech-debt.md](tech-debt.md) | This page, debt register |
| `examples/**`, `deploy/cloud-init.yaml`, `deploy/user-data.ps1`, `deploy/ci-agent.service` | Example pipelines, templates, scripts, plugin, agent bootstrap |

**Checks**

1. Every `*.yml` / `*.yaml` file parses as YAML (a one-off check; no repo tooling is added).
2. A case-insensitive brand-word grep over everything except `docs/migration/` returns 0 hits.
   `docs/TRADEMARKS.md` names no product, so it is checked too.
3. Cross-references hold: every task used in the examples has a page in `docs/tasks/`, every
   variable used is listed in [variables.md](variables.md), and every YAML key used is in
   [yaml-reference.md](yaml-reference.md).
4. One commit for Phase A, after the author email is confirmed (O5). No push.

**Accept when:** the checks pass and the reviewer approves the documents and examples.

## Milestones

### M1: Scaffold and licensing

1. Create `go.mod`, `cmd/ci-server`, `cmd/ci-agent`, and a `Makefile` with `build`, `test`,
   `lint`, `cross`, `web`.
2. Add `LICENSE` (Apache-2.0), `NOTICE`, `docs/TRADEMARKS.md`, SPDX headers, and
   `internal/lint/brand_test.go`.
3. Add `deploy/docker-compose.yml` (PostgreSQL 16, S3-compatible storage, server).
4. Add the `docs/adr/0001…0010` records.

**Accept when:** `make test` passes and `make cross` builds the Windows and Linux agent binaries.

### M2: Expression engine (`internal/pipeline/expr`)

1. Lexer: literals, identifiers, `[` `]` `.` `,` `(` `)`, `*`.
2. Pratt parser to an AST.
3. Evaluator with a typed `Value` (string, number, bool, null, array, object, version).
4. Coercion rules.
5. All functions, then the status functions through a `StatusProvider` interface.
6. Macro expander for `$(x)`, leaving unknown macros literal.

**Accept when:** 200+ table tests pass, one per function and per coercion edge case.
Reference: [expressions.md](expressions.md).

### M3: Schema, template expander and Plan

1. Typed schema over yaml.v3 nodes, with `file:line:col` errors.
2. Loader through a `FileSource` interface (local directory for tests, git mirror in the
   server).
3. Expander: parameter typing, `if/elseif/else/each/insert`, `@alias`, `@self`, `extends`, and
   the limits.
4. Shorthand-to-task normalization ([ADR 0008](adr/0008-shorthands-compile-to-tasks.md)).
5. Plan JSON.

**Accept when:** all `examples/**` compile to golden Plans, and negative cases produce the
expected diagnostics.

### M4: Database, authentication, RBAC

1. Migrations runner and `0001_init.sql`.
2. pgx query layer.
3. argon2id, sessions, API tokens, and `bootstrap-admin`.
4. `rbac.Require`, the seed roles and permissions, and the audit log.
5. Users and roles API.

**Accept when:** the RBAC matrix test (each route x role → expected 2xx or 403) passes, and
integration tests run against the compose PostgreSQL. Reference: [rbac.md](rbac.md).

### M5: Pools, registration, heartbeat, watchdog; agent connectivity

1. Registration tokens API.
2. `/register`, `/heartbeat`, `/jobs/next` (long-poll with `SKIP LOCKED`, plus demand matching).
3. Environment resources join at registration.
4. Watchdog loop.
5. Agent `configure`, `run`, `service install` (Windows SCM and systemd), the heartbeat and poll
   goroutines, and capability detection.

**Accept when:** an agent registers, shows online, is killed, and shows offline within 60 s
(45 s heartbeat timeout + up to 15 s until the next watchdog pass). The Windows build installs as
a service.

### M6: Connections, git mirror, proxy, webhooks, compiler to runs

1. Connection kinds and encrypted auth.
2. Mirror cache (`git clone --mirror`, `fetch`, `show`, `rev-parse`).
3. Smart-HTTP proxy with job-token auth and a SHA allow-list
   ([ADR 0002](adr/0002-git-creds-job-token-proxy.md)).
4. Webhook verifiers for 4 kinds, with a replay cache.
5. Trigger modes (`webhook`, `poll`, `both`) and the poller, with a baseline on the first poll
   ([git-hosts.md](git-hosts.md#3-polling)).
6. `trigger_events` deduplication shared by webhooks and polls
   ([git-hosts.md](git-hosts.md#4-deduplication)).
7. Trigger, PR, path and tag matching; the schedules cron runner; resource-pipeline triggers.
8. Manual queue with runtime parameters.

**Accept when:** a push to a local bare repo creates a run with pinned SHAs. With
`triggerMode: poll` and no inbound path, a push starts a run within one interval plus jitter. A
change seen by both a webhook and a poll starts one run. The first poll of a repository starts no
runs. Reference: [git-hosts.md](git-hosts.md).

### M7: Scheduler and deployment strategies

1. Stage and job DAG with conditions and dependency contexts.
2. Matrix, parallel and `maxParallel`.
3. `pool: server` tasks.
4. Deployment without a resource; the rolling engine and `runOnce`.
5. Hooks, output variables, `lockBehavior`, cancel cascade.
6. Git status reporter: the outbox, the run that owns a status, and retries
   ([git-hosts.md](git-hosts.md#5-status-reporting)).

**Accept when:** simulation tests with fake agents cover the halt rule, percentage batch sizing,
`AgentLost`, and `on.failure` / `on.success` placement. Against a fake git host, a pull request
run posts pending then success on the pull request head under `ci/<statusName>`, a `5xx` is
retried, and a `401` stops and shows on the run. Reference:
[deployment-strategies.md](deployment-strategies.md), [git-hosts.md](git-hosts.md#5-status-reporting).

### M8: Agent executor

1. Step loop, conditions and macros.
2. `CommandLine@1`, `BashScript@1`, `PowerShellScript@1`, `PythonRun@1`.
3. `##ci` parser and masker.
4. Log batching with disk spill.
5. Checkout through the proxy.
6. Timeouts, retries, process-tree cancel (Linux process group, Windows Job Object).

**Accept when:** end-to-end runs the hello-world pipeline on Linux and Windows agents.

### M9: Artifacts and redeploy guard

1. Presign and commit endpoints, plus insert-only rows.
2. `ArtifactPublish@1`, `ArtifactDownload@1`, and the deploy-hook auto-download.
3. Redeploy endpoint with the plan rewrite ([ADR 0005](adr/0005-redeploy-guard-plan-rewrite.md)).

**Accept when:** guard unit tests pass, and end-to-end a redeploy of run N-2 deploys the N-2
sha256. Reference: [artifacts-and-redeploy.md](artifacts-and-redeploy.md).

### M10: Environment checks and approvals

1. `branch_control`, `required_template`, `approval`, `exclusive_lock`.
2. Approvals API and expiry.

**Accept when:** end-to-end shows that a Developer's approve gets 403, self-approval is refused,
a Release Manager's approve releases the stage, and a feature branch is blocked by branch
control. Reference: [environments-and-approvals.md](environments-and-approvals.md).

### M11: Secrets, library, secure files

1. AES-GCM envelope.
2. Variable groups and secure files.
3. Server-side scrub; job-scoped secret delivery.

**Accept when:** end-to-end, a search for the secret value in `log_lines`, the Plan and the
timeline returns 0 rows. Reference: [security.md](security.md).

### M12: Tier 1 task catalogue

1. Implement the 20 Tier 1 tasks natively in Go, each with its built-in manifest and doc.
2. Task registry with the built-in manifests (no plugin import in v1).

**Accept when:** each task has unit tests (Windows-only IIS tasks run under a `windows`-tagged
test against a temporary site, or are skipped with a reason). Reference:
[tasks/README.md](tasks/README.md).

### M13: (moved to post-v1)

Container jobs were deferred on 2026-10-21. See [Post-v1](#post-v1-deferred-2026-10-21).

### M14: Web UI (React SPA)

1. Apply the brand kit and the front-end design guidelines before writing any markup.
2. Screens (specified in [web-ui.md](web-ui.md)):
   - Login
   - **Dashboard** (home): failing pipelines, pending approvals, what is deployed where, agents
     and recent runs
   - Pipelines (and queue run with the runtime-parameters form)
   - Run: stage graph, per-target dispatch grid by batch, live SSE logs, artifacts,
     **Redeploy**
   - **Approvals inbox**: "Approve & Release", or Reject with a comment
   - Environments: resources, tags, checks editor
   - Pools and agents: status, enable/disable, capabilities
   - Registration tokens
   - Connections
   - Library: variable groups, secure files
   - Tasks
   - Users and roles
   - Audit log
3. Embed the build with `go:embed`.

**Accept when:** the browser test flows pass (see [UI checks](#ui-checks)).

### M15: Examples, docs, end-to-end harness

1. Every example file compiles against the real engine (golden Plans).
2. The `docs/*` set brought in line with the code; `test/e2e/run.sh`.

**Accept when:** the full [end-to-end scenario](#end-to-end-scenario) passes.

## Post-v1 (deferred 2026-10-21)

Deferred because the v1 need (build, then rolling deploys to the IIS and Docker fleets with
approvals and redeploy) does not require them. The docs keep their design so the v1 code leaves
room for them. Until then, the compiler rejects their keys with a "not supported yet" error.

| Item | Design doc | Why it can wait |
|---|---|---|
| Container jobs: `container`, `services`, `resources.containers`, step `target` (old M13) | [yaml-reference.md](yaml-reference.md) | Builds run on agents with the SDK installed; Docker deploys call `docker` from scripts |
| Plugin SDK: `task.yaml` import, node/pwsh/process handlers, `sdk/node`, `sdk/powershell`, node externals | [plugin-sdk.md](plugin-sdk.md) | No third-party tasks exist yet; `script`/`powershell` steps cover custom logic |
| `ci-migrate` tool (old M15 step 1) | [migration/README.md](migration/README.md) | Hand-convert a few pipelines with the mapping tables |
| Tier 2 and Tier 3 tasks | [tasks/README.md](tasks/README.md) | A `script` step does the same; add a task when a team asks for it |
| Cloud, Svc, Gated and Dep tier tasks (93 of the 167) | [tasks/README.md](tasks/README.md), [migration/task-map.md](migration/task-map.md) | Cloud needs provider adapters, Svc needs platform services, Gated breaks the pull model (admin opt-in), Dep is not planned |

## Verification

### Unit tests (`go test ./...`)

- Expressions: every function and coercion rule.
- Templates: `@alias`, `extends`, typed parameters, `each` / `if` / `insert`, limits.
- Golden examples.
- Rolling batches and the halt rule; matrix `maxParallel`.
- Redeploy rewrite.
- Masker: line splits, multiple secrets, runtime secrets, base64 forms.
- RBAC matrix; webhook verifiers; `##ci` parsing and escapes.
- Task input mapping; the brand-word lint.

### Static checks

- `go vet`, `staticcheck`
- `GOOS=windows go build ./cmd/ci-agent`
- `go-licenses check`

### End-to-end scenario

`test/e2e/run.sh` on compose: PostgreSQL, S3-compatible storage, the server, and 3 Linux Docker
agents.

1. Agents auto-register into pool `linux-docker-builds` and environment `production` (tags
   `docker,orders`).
2. Local bare repos for the app and the templates, with a generic connection.
3. A push fires the webhook. The build runs on a build agent and publishes `image-ref`.
4. The production stage reaches **Pending Approval**:
   - the Developer's approve gets 403
   - the requester's self-approve gets 409
   - the Release Manager's approve releases it
5. Rolling with `maxParallel: 1`: agent 2's deploy script fails. Expected: agent 3 skipped,
   `on.failure` ran on agent 2, run failed.
6. Re-run with fixed code, then kill agent 1 mid-step. Expected: `AgentLost` within 60 s and the
   rolling halt.
7. Redeploy the older successful run. Expected: no Build stage, no `checkout: self`, the historic
   sha256 verified, approval required again.
8. The secret value is absent from the log rows, the Plan and the timeline.
9. Feature-branch run: blocked by branch control.

### Windows check

`ci-agent configure --pool windows-iis-prod --environment staging --tags iis`, then
`ci-agent service install`. Run the IIS deploy stage
([examples/templates-repo/stages/deploy-iis.yml](../examples/templates-repo/stages/deploy-iis.yml))
against a local IIS test site, or against a dry-run script variant that needs no
WebAdministration module when IIS is not installed.

### UI checks

Browser tests cover login, the approvals inbox, live logs, redeploy, and the agent list showing
an agent going offline. On the Dashboard they cover a failed run listed under failing pipelines,
a pending approval approved from its panel, and the deployed-where grid after a successful deploy
and after a halted rolling deploy (shown as mixed).

## Open items

| # | Item | Default if not decided |
|---|---|---|
| O1 | Product name (module, SDK package, binaries) | `ci-*` binaries, module `github.com/batikair/pipelines` |
| O2 | Identifier for the `ms-git-repos` connection kind | `ms-git-repos` (allowlisted) |
| O3 | Redeploy: allow template-repo checkout at the pinned SHA, or zero git | Pinned-SHA checkout allowed |
| O4 | Registry mirror hostname in examples | `registry.internal/mirror/*` placeholder |
| O5 | Commit author email `@batikair.com.my` | Must be set before the first commit |
| O6 | Windows container jobs | Later milestone |
