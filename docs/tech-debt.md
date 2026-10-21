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
| TD-05 | Bundled Node runtime must track a supported LTS line | dependency | 2 | 3 | 2 | 20 | Node plugins (post-v1) run on a bundled runtime. The design now names `node24` (LTS until April 2028) instead of node20 (end-of-life April 2026). Re-check the line when the plugin SDK is built, and every year after. | Post-v1 |
| TD-06 | `go.mod` targets Go 1.23 | dependency | 2 | 3 | 1 | 25 | Go supports only the two latest releases; 1.23 is out of support, so toolchain security fixes stop. Pick the current release when `go.mod` is created. | M1 |
| TD-07 | Master key from an environment variable; no KMS, no rotation | infrastructure | 4 | 4 | 3 | 24 | `CI_MASTER_KEY` sits in the process environment; anyone who reads it decrypts every secret. There is no key rotation, and losing the key loses every secret. Add a KMS-backed key provider and envelope re-encryption. | H1 |
| TD-08 | Git mirror cache is per server replica | architecture | 3 | 3 | 2 | 24 | With several replicas, a git proxy request can reach a replica that has not fetched the pinned SHA. Fetch-on-demand or dispatch-affine routing must be chosen. See [ADR 0002](adr/0002-git-creds-job-token-proxy.md). | M6 |
| TD-09 | Logs stored in PostgreSQL (`log_lines`) | architecture | 4 | 3 | 3 | 21 | Estimated ~1.5 GB/day at target scale; table bloat, vacuum load and backup size grow with retention. Move to compressed chunks in object storage with an index in PostgreSQL. | H1 |
| TD-10 | Session authentication only; no OIDC / SSO | architecture | 4 | 3 | 3 | 21 | A separate user store with local passwords; no central offboarding. OIDC provider support is planned as an add-on. | H1 |
| TD-11 | Approval notifications only in the UI inbox | architecture | 3 | 2 | 2 | 20 | Release Managers must watch the inbox; approvals expire unnoticed. Email or webhook notification is an optional add-on. | H1 |
| TD-12 | Documentation written ahead of code (Phase A) | documentation | 3 | 3 | 3 | 18 | Every doc describes intended behaviour. Until code catches up, docs and implementation can drift. Each milestone updates the docs it touches; M15 reconciles the full set and removes the Phase A status line. | M1–M15, M15 |
| TD-13 | Windows paths are not in the automated end-to-end run | test | 3 | 3 | 3 | 18 | The compose end-to-end run uses Linux agents only. Windows service install and IIS tasks are verified on one machine, or skipped without IIS. Add a Windows runner with a test IIS site. | M12, H1 |
| TD-14 | In-house migrations runner instead of a migration library | dependency | 2 | 2 | 2 | 16 | About 40 lines, forward-only. Two replicas running `migrate` at once need a lock; there is no down-migration. Revisit if migrations become complex. | M4 |
| TD-15 | No multipart artifact upload; artifacts are limited to 5 GB | code | 2 | 2 | 2 | 16 | One presigned PUT per artifact. Large packages or images fail. Add presigned multipart upload. | H2 |
| TD-16 | No agent self-update | infrastructure | 3 | 2 | 3 | 15 | Fleet upgrades are manual. Tasks with a higher `minimumAgentVersion` fail on old agents. | H1 |
| TD-17 | `uses` job key is parsed and ignored | code | 1 | 2 | 1 | 15 | Authors may assume it has an effect. At least emit a compile warning. | M3 |
| TD-18 | No git LFS | code | 2 | 2 | 3 | 12 | `checkout.lfs` is rejected at compile time; repos with LFS assets cannot build. The git proxy and externals would need LFS support. | H2 |
| TD-19 | One job per agent | architecture | 3 | 1 | 3 | 12 | Build pools need one agent process per concurrent job. Multi-slot agents would need workspace isolation per slot. | H2 |
| TD-20 | Uploaded but uncommitted artifacts leave orphan objects | infrastructure | 1 | 2 | 2 | 12 | A failed upload or a lost agent before `commit` leaves an object with no row. Add a sweep or a bucket lifecycle rule for objects with no row. | M9 |
| TD-21 | No catch-up for missed webhooks | architecture | 2 | 2 | 3 | 12 | If the server is down when a push arrives, the run is lost unless the git host redelivers. Add a periodic mirror fetch that compares heads against the last seen SHA. | M6, H1 |
| TD-22 | Single region; no HA object storage assumed | infrastructure | 3 | 2 | 4 | 10 | A regional outage stops the platform. Accepted for v1 sizing; operators may use replicated storage. | H2 |
| TD-23 | Submodules work only on configured connections | code | 2 | 1 | 3 | 9 | Submodule URLs are rewritten to the proxy; a submodule on an unconfigured host cannot be fetched. | H2 |
| TD-24 | `FileArchive@1` supports zip and tar (gz, none) only | dependency | 1 | 1 | 2 | 8 | tar with bz2 or xz is deferred because the Go standard library has no writers; 7z and wim are dropped. Needs a vetted dependency under an allowed licence. | H2 |
| TD-25 | Long-poll instead of a push channel | architecture | 2 | 1 | 4 | 6 | Cancel and drain wait for the next heartbeat (up to 10 s); one open request per idle agent. Fine at target scale. See [ADR 0001](adr/0001-pull-model-long-poll.md). | H2 |
| TD-26 | Container jobs on Linux agents only (O6) | architecture | 2 | 1 | 4 | 6 | Windows container jobs are rejected at compile time. | H2 (O6) |
| TD-27 | No canary strategy; no Kubernetes environments | architecture | 2 | 1 | 5 | 3 | `canary` and `resourceType: Kubernetes` are rejected at compile time. Needs traffic-shifting hooks and a new resource type. | H2 |

## Remediation phases

### Phase 1: inside the v1 milestones

| Milestone | Items |
|---|---|
| M1 | TD-06 |
| M3 | TD-17 |
| M4 | TD-14 |
| M5 | TD-01 |
| M6 | TD-08, TD-21 (design the catch-up; build in H1 if large) |
| M8 | TD-03 (agent side) |
| M9 | TD-04, TD-20 |
| M11 | TD-03 (server side) |
| M12 | TD-05, TD-13 (unit-level Windows tests) |
| M1–M15 | TD-12 (each milestone updates its docs; M15 reconciles) |

### Phase H1: first post-v1 hardening release

TD-02 metrics and tracing, TD-07 KMS and key rotation, TD-09 logs to object storage, TD-10 OIDC,
TD-11 approval notifications, TD-13 Windows end-to-end runner, TD-16 agent self-update, TD-21
webhook catch-up (if not done in M6).

### Phase H2: scale and reach

TD-15 multipart upload, TD-18 git LFS, TD-19 multi-slot agents, TD-22 multi-region and HA
storage, TD-23 submodules on unconfigured hosts, TD-24 more archive formats, TD-25 push channel,
TD-26 Windows container jobs (O6), TD-27 canary and Kubernetes.

Re-score H1 and H2 items after the first production quarter, using real numbers from the
metrics added in TD-02.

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
