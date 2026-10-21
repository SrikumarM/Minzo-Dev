# Tech-debt register

> Status: design specification (Phase A). Not implemented yet.

This page records every deliberate shortcut, deferral and known design gap in the platform,
scores it, and says when it will be paid down. It is for maintainers deciding what to fix next
and for reviewers checking that a `shortcut:` comment is tracked.

## Scoring

Each item is scored from 1 to 5 on three axes.

| Score | Impact (cost to users or operators while unfixed) | Risk (chance it causes an incident, security exposure or rework) | Effort (work to fix) |
|---|---|---|---|
| 1 | Cosmetic, or affects very few users | Unlikely to matter | Less than a day |
| 2 | Minor workaround needed | Possible in edge cases | A few days |
| 3 | Noticeable for many users or operators | Plausible within a year | 1–2 weeks |
| 4 | Limits adoption or operations | Likely, or a security weakness | Several weeks |
| 5 | Blocks adoption, or risks data loss or outage | Expected soon, or a direct exposure | A quarter or more |

**Priority = (Impact + Risk) x (6 − Effort).** Range 2 to 50. High impact and risk with low
effort comes first.

Categories: **code**, **architecture**, **test**, **dependency**, **documentation**,
**infrastructure**.

Planned milestone: `M1`–`M15` are the v1 milestones in [roadmap.md](roadmap.md). `H1` and `H2` are
the post-v1 phases defined in [Remediation phases](#remediation-phases).

## Register

Sorted by priority, highest first.

| ID | Item | Category | Impact | Risk | Effort | Priority | Justification | Planned milestone |
|---|---|---|---|---|---|---|---|---|
| TD-01 | Watchdog has no grace period after a server or database outage | architecture | 4 | 3 | 1 | 35 | Found in design review. After an outage longer than 45 s, every `last_heartbeat_at` is stale at once; the first watchdog pass could mark the whole fleet offline and fail every running dispatch with `AgentLost`, halting all rolling deploys. A grace period of one heartbeat timeout after leader start-up is a small fix. See [architecture.md](architecture.md#failure-modes). | M5 |
| TD-02 | No metrics or tracing | infrastructure | 4 | 4 | 2 | 32 | Queue depth, dispatch wait, agents online, approval age and leader health are invisible, so incidents are found by users. Suggested metrics and alerts are in [architecture.md](architecture.md#11-monitoring-and-alerting-to-add). Exposition format TBD. | H1 |
| TD-03 | Secret masking gaps: partial or transformed secrets, and `##ci` command payloads | code | 4 | 3 | 2 | 28 | The masker matches whole secret values plus their base64 and URL-encoded forms. A substring of a secret, or another encoding, is not masked. The agent runs the `##ci` parser before the masker, so values carried inside `##ci[...]` commands (issue messages, build number, tags, uploaded summaries) need their own masking; confirm the behaviour in M8 and document it in [logging-commands.md](logging-commands.md). | M8, M11 |
| TD-04 | Redeploy depends on the pinned template-repo SHA still existing on the mirror (O3) | architecture | 4 | 3 | 2 | 28 | A force-push and garbage collection on the template repo makes historic redeploys fail exactly when a rollback is needed. Options: keep a ref per pinned SHA on the mirror so it is never pruned, or decide O3 for "zero git on redeploy". See [ADR 0005](adr/0005-redeploy-guard-plan-rewrite.md). | M9 |
| TD-07 | Master key from an environment variable; no KMS, no rotation | infrastructure | 4 | 4 | 3 | 24 | `CI_MASTER_KEY` sits in the process environment; anyone who reads it decrypts every secret. There is no key rotation, and losing the key loses every secret. Add a KMS-backed key provider and envelope re-encryption. | H1 |
| TD-08 | Git mirror cache is per server replica | architecture | 3 | 3 | 2 | 24 | With several replicas, a git proxy request can reach a replica that has not fetched the pinned SHA. Fetch-on-demand or dispatch-affine routing must be chosen. See [ADR 0002](adr/0002-git-creds-job-token-proxy.md). | M6 |
| TD-09 | Logs stored in PostgreSQL (`log_lines`) | architecture | 4 | 3 | 3 | 21 | Estimated ~1.5 GB/day at target scale; table bloat, vacuum load and backup size grow with retention. Move to compressed chunks in object storage with an index in PostgreSQL. | H1 |
| TD-10 | Session authentication only; no OIDC / SSO | architecture | 4 | 3 | 3 | 21 | A separate user store with local passwords; no central offboarding. OIDC provider support is planned as an add-on. | H1 |
| TD-33 | No automated dependency license check | dependency | 2 | 2 | 1 | 20 | `make lint` runs `go vet` and `staticcheck` but not `go-licenses`, which the roadmap's static checks list. M1–M3 add one dependency (`go.yaml.in/yaml/v3`, MIT and Apache-2.0), checked by hand. Add the check when the server milestones add more dependencies, and `license-checker` with the SPA. | M4, M14 |
| TD-05 | Bundled Node runtime must track a supported LTS line | dependency | 2 | 3 | 2 | 20 | Node plugins (post-v1) run on a bundled runtime. The design now names `node24` (LTS until April 2028) instead of node20 (end-of-life April 2026). Re-check the line when the plugin SDK is built, and every year after. | Post-v1 |
| TD-11 | Approval notifications only in the UI inbox | architecture | 3 | 2 | 2 | 20 | Release Managers must watch the inbox; approvals expire unnoticed. Email or webhook notification is an optional add-on. | H1 |
| TD-12 | Documentation written ahead of code (Phase A) | documentation | 3 | 3 | 3 | 18 | Every doc describes intended behaviour. Until code catches up, docs and implementation can drift. Each milestone updates the docs it touches; M15 reconciles the full set and removes the Phase A status line. | M1–M15, M15 |
| TD-13 | Windows paths are not in the automated end-to-end run | test | 3 | 3 | 3 | 18 | The compose end-to-end run uses Linux agents only. Windows service install and IIS tasks are verified on one machine, or skipped without IIS. Add a Windows runner with a test IIS site. | M12, H1 |
| TD-14 | In-house migrations runner instead of a migration library | dependency | 2 | 2 | 2 | 16 | About 40 lines, forward-only. Two replicas running `migrate` at once need a lock; there is no down-migration. Revisit if migrations become complex. | M4 |
| TD-15 | No multipart artifact upload; artifacts are limited to 5 GB | code | 2 | 2 | 2 | 16 | One presigned PUT per artifact. Large packages or images fail. Add presigned multipart upload. | H2 |
| TD-16 | No agent self-update | infrastructure | 3 | 2 | 3 | 15 | Fleet upgrades are manual. Tasks with a higher `minimumAgentVersion` fail on old agents. | H1 |
| TD-32 | `scripts/dev.sh` does not mirror deletions | infrastructure | 1 | 2 | 1 | 15 | The script streams the tree into the Go container with `tar` and streams back only files the command created or changed, because Docker Desktop on the first development host does not share the repository drive. A file the command deletes (for example a stale expected Plan) stays on the host until removed by hand, and symlinks and empty directories are not copied back. Switch to a bind mount once every developer host shares the drive. | H1 |
| TD-31 | `ms-git-repos`: pull requests from forks are not polled; pull request statuses have no iteration | code | 2 | 3 | 3 | 15 | Polling builds a pull request from its source branch, so a pull request from a fork gets no run from a poll. Whether the host exposes fetchable pull request refs is TBD. Pull request statuses are posted without an iteration, so a pass from an earlier push can complete a pull request whose new commits were never built, unless the policy resets on new changes. A late post for an older commit is dropped, but a pass already delivered stays until the new run's `pending` lands. Whether that reset applies to a status without an iteration is TBD. See [git-hosts.md](git-hosts.md#72-requiring-the-check). | M7, H1 |
| TD-35 | Task inputs that are required only under a condition are not enforced | code | 2 | 1 | 2 | 12 | Task manifests record when an input is required (for example `targetType: filePath` needs `filePath`), but the compiler checks only inputs that are always required. A missing conditional input fails when the task runs, not at compile time. Enforce the conditions when the Tier 1 tasks are implemented. | M12 |
| TD-18 | No git LFS | code | 2 | 2 | 3 | 12 | `checkout.lfs` is rejected at compile time; repos with LFS assets cannot build. The git proxy and externals would need LFS support. | H2 |
| TD-19 | One job per agent | architecture | 3 | 1 | 3 | 12 | Build pools need one agent process per concurrent job. Multi-slot agents would need workspace isolation per slot. | H2 |
| TD-20 | Uploaded but uncommitted artifacts leave orphan objects | infrastructure | 1 | 2 | 2 | 12 | A failed upload or a lost agent before `commit` leaves an object with no row. Add a sweep or a bucket lifecycle rule for objects with no row. | M9 |
| TD-21 | No catch-up for missed webhooks in `webhook` mode | architecture | 1 | 2 | 2 | 12 | `poll` and `both` modes now catch up: the next poll starts a run of the newest SHA ([ADR 0010](adr/0010-poll-git-hosts-for-triggers.md), [git-hosts.md](git-hosts.md#4-deduplication)). A connection in `webhook` mode still loses a push made while the server is down, unless the host redelivers or a user queues the run. Workaround: use `both`. The fix reuses the M6 poller, for example one poll after start-up against the refs last seen by webhooks. | M6, H1 |
| TD-22 | Single region; no HA object storage assumed | infrastructure | 3 | 2 | 4 | 10 | A regional outage stops the platform. Accepted for v1 sizing; operators may use replicated storage. | H2 |
| TD-23 | Submodules work only on configured connections | code | 2 | 1 | 3 | 9 | Submodule URLs are rewritten to the proxy; a submodule on an unconfigured host cannot be fetched. | H2 |
| TD-24 | `FileArchive@1` supports zip and tar (gz, none) only | dependency | 1 | 1 | 2 | 8 | tar with bz2 or xz is deferred because the Go standard library has no writers; 7z and wim are dropped. Needs a vetted dependency under an allowed licence. | H2 |
| TD-25 | Long-poll instead of a push channel | architecture | 2 | 1 | 4 | 6 | Cancel and drain wait for the next heartbeat (up to 10 s); one open request per idle agent. Fine at target scale. See [ADR 0001](adr/0001-pull-model-long-poll.md). | H2 |
| TD-26 | Container jobs on Linux agents only (O6) | architecture | 2 | 1 | 4 | 6 | Windows container jobs are rejected at compile time. | H2 (O6) |
| TD-28 | Polling starts runs late and batches pushes | architecture | 2 | 1 | 4 | 6 | In `poll` mode a run starts up to one interval late (60 s by default, plus jitter). Pushes to one branch within one interval start one run of the newest SHA, so the commits in between are not built on their own. See [git-hosts.md](git-hosts.md#34-polling-compared-with-webhooks). Inherent to polling. Where inbound traffic is allowed, a DMZ proxy with `webhook` or `both` mode avoids it ([git-hosts.md](git-hosts.md#8-reaching-the-server-through-a-dmz-proxy)). Without inbound traffic, a fix needs a new way to receive host events. | H2 |
| TD-30 | `generic-git` reports no status | architecture | 2 | 1 | 4 | 6 | Plain git servers have no common status or pull request API, so a run cannot gate a merge there ([git-hosts.md](git-hosts.md#1-capabilities-by-connection-kind)). Runs still start from webhooks and polls. A fix needs a connection kind per server product. | H2 |
| TD-29 | No GitHub check runs | architecture | 1 | 1 | 4 | 4 | GitHub gets commit statuses only: no annotations and no re-run button on the pull request ([ADR 0009](adr/0009-report-run-status-to-git-hosts.md)). The status links to the run page, where a user can re-run. Check runs need a GitHub App registration per installation, app tokens and handling of re-run events. | H2 |
| TD-27 | No canary strategy; no Kubernetes environments | architecture | 2 | 1 | 5 | 3 | `canary` and `resourceType: Kubernetes` are rejected at compile time. Needs traffic-shifting hooks and a new resource type. | H2 |

## Remediation phases

### Phase 1: inside the v1 milestones

| Milestone | Items |
|---|---|
| M3 | TD-17, TD-34 (both resolved) |
| M4 | TD-14, TD-33 (Go dependencies) |
| M5 | TD-01 |
| M6 | TD-08, TD-21 (`poll` and `both` modes catch up, [ADR 0010](adr/0010-poll-git-hosts-for-triggers.md)) |
| M7 | TD-31 (check whether the policy reset covers a status without an iteration) |
| M8 | TD-03 (agent side) |
| M9 | TD-04, TD-20 |
| M11 | TD-03 (server side) |
| M12 | TD-05, TD-13 (unit-level Windows tests), TD-35 |
| M1–M15 | TD-12 (each milestone updates its docs; M15 reconciles) |

### Phase H1: first post-v1 hardening release

TD-02 metrics and tracing, TD-07 KMS and key rotation, TD-09 logs to object storage, TD-10 OIDC,
TD-11 approval notifications, TD-13 Windows end-to-end runner, TD-16 agent self-update, TD-32
deletions in `scripts/dev.sh`, TD-21
catch-up for `webhook`-mode connections, TD-31 `ms-git-repos` iteration statuses and polling of
pull requests from forks.

### Phase H2: scale and reach

TD-15 multipart upload, TD-18 git LFS, TD-19 multi-slot agents, TD-22 multi-region and HA
storage, TD-23 submodules on unconfigured hosts, TD-24 more archive formats, TD-25 push channel,
TD-26 Windows container jobs (O6), TD-27 canary and Kubernetes, TD-28 faster polled triggers,
TD-29 GitHub check runs, TD-30 status on plain git servers.

Re-score H1 and H2 items after the first production quarter, using real numbers from the
metrics added in TD-02.

## Resolved

| ID | Item | Resolved | Change |
|---|---|---|---|
| TD-06 | `go.mod` targets Go 1.23 | 2026-10-21 | M1 commit: `go.mod` targets Go 1.27, the release in the `golang:1.27` toolchain image. |
| TD-17 | `uses` job key is parsed and ignored | 2026-10-21 | M3 commit: `uses` on a job or the root still has no effect, but the compiler reports one warning at the key. |
| TD-34 | Expression evaluation has no total work budget | 2026-10-21 | M3 commit: functions spend one 20 MB budget per compile on every argument they read and every string they build, intermediate ones included, and the expander stops after 1,000,000 `each` iterations and `${{ }}` evaluations. Nested `replace` calls and long scans repeated in a loop stop before they run away. |

## Rules

1. **Every `shortcut:` code comment must have a row here.** Write the comment as
   `shortcut: <the limit>, <when to upgrade> (TD-nn)`. A change that adds a `shortcut:` comment
   without a matching row does not pass review.
2. When a shortcut is removed, delete its comment and mark the row resolved in the same change
   (move it to a "Resolved" table with the date and commit).
3. New items get the next free ID. IDs are never reused.
4. Re-sort the table when scores change. Scores are reviewed at the end of each milestone.
5. Product backlog (Tier 2 and Tier 3 tasks, new features) does not belong here; it belongs in
   [roadmap.md](roadmap.md) and [tasks/README.md](tasks/README.md).
