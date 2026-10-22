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
| TD-02 | No metrics or tracing | infrastructure | 4 | 4 | 2 | 32 | Queue depth, dispatch wait, agents online, approval age and leader health are invisible, so incidents are found by users. Suggested metrics and alerts are in [architecture.md](architecture.md#11-monitoring-and-alerting-to-add). Exposition format TBD. | H1 |
| TD-03 | Secret masking gaps: partial or transformed secrets, and no server-side pass | code | 4 | 3 | 2 | 28 | The agent masks whole secret values plus their base64, query-escaped and path-escaped forms. A substring of a secret, or another encoding, is not masked. M8 settled the agent side of `##ci` command payloads: the parser runs first, so a secret set on a line masks that line in its decoded and its escaped form, the whole command line is masked before it is logged, and `task.logissue` fields and output variables are masked before they are sent ([logging-commands.md](logging-commands.md#rules)). The server stores log lines as the agent sent them; its second masking pass comes with secrets in M11. | M11 |
| TD-07 | Master key from an environment variable; no KMS, no rotation | infrastructure | 4 | 4 | 3 | 24 | `CI_MASTER_KEY` sits in the process environment; anyone who reads it decrypts every secret. There is no key rotation, and losing the key loses every secret. Add a KMS-backed key provider and envelope re-encryption. | H1 |
| TD-40 | A network partition between the agents and every server replica marks the whole fleet offline | architecture | 4 | 2 | 2 | 24 | The watchdog's grace (TD-01) covers gaps in its own passes, not agents that go silent while the leader and the database are fine. If every agent loses its route to the server at once, the watchdog marks them all offline after one heartbeat timeout and fails every running dispatch with `AgentLost`, halting all rolling deployments. Hold back when most agents go silent at the same time, if partitions are seen in production. `shortcut:` comment in `internal/server/watchdog/watchdog.go`. | H1 |
| TD-09 | Logs stored in PostgreSQL (`log_lines`) | architecture | 4 | 3 | 3 | 21 | Estimated ~1.5 GB/day at target scale; table bloat, vacuum load and backup size grow with retention. Move to compressed chunks in object storage with an index in PostgreSQL. | H1 |
| TD-10 | Session authentication only; no OIDC / SSO | architecture | 4 | 3 | 3 | 21 | A separate user store with local passwords; no central offboarding. OIDC provider support is planned as an add-on. | H1 |
| TD-33 | No automated license check for the SPA's npm packages | dependency | 2 | 2 | 1 | 20 | Go modules are checked since M4: `internal/lint/license_test.go` fails `make test` when a linked module's license is not Apache-2.0, MIT, BSD or ISC, or `NOTICE` does not name it. The SPA does not exist yet; add `license-checker` (or an equivalent) with it. | M14 |
| TD-05 | Bundled Node runtime must track a supported LTS line | dependency | 2 | 3 | 2 | 20 | Node plugins (post-v1) run on a bundled runtime. The design now names `node24` (LTS until April 2028) instead of node20 (end-of-life April 2026). Re-check the line when the plugin SDK is built, and every year after. | Post-v1 |
| TD-11 | Approval notifications only in the UI inbox | architecture | 3 | 2 | 2 | 20 | Release Managers must watch the inbox; approvals expire unnoticed. Email or webhook notification is an optional add-on. | H1 |
| TD-12 | Documentation written ahead of code (Phase A) | documentation | 3 | 3 | 3 | 18 | Every doc describes intended behaviour. Until code catches up, docs and implementation can drift. Each milestone updates the docs it touches; M15 reconciles the full set and removes the Phase A status line. | M1–M15, M15 |
| TD-13 | Windows paths are not in the automated end-to-end run | test | 3 | 3 | 3 | 18 | The compose end-to-end run uses Linux agents only. Windows service install and IIS tasks are verified on one machine, or skipped without IIS. Add a Windows runner with a test IIS site. | M12, H1 |
| TD-15 | No multipart artifact upload; artifacts are limited to 5 GB | code | 2 | 2 | 2 | 16 | One presigned PUT per artifact. Large packages or images fail. Add presigned multipart upload. | H2 |
| TD-38 | A claim reads at most 100 queued candidates | code | 2 | 2 | 2 | 16 | Each claim attempt reads the 100 oldest queued dispatches of the pool that are unpinned or pinned to the agent, then matches their demands. A matching dispatch behind 100 that this agent cannot run waits until older ones clear. Page through the candidates when pools hold that much unmatched work. `shortcut:` comment in `internal/server/dispatcher/claim.go`. | H1 |
| TD-48 | A job's timeout does not count the time it waits in the queue | code | 2 | 2 | 2 | 16 | A job's `timeoutInMinutes` starts when an agent claims its dispatch. While the dispatch waits in the queue, for example for a pool with no online agent that meets its demands, nothing times it out, so the run stays `running` until a user cancels it. Only a dispatch pinned to an agent can fail sooner, for example a deployment lifecycle dispatch after its agent is offline for 5 minutes, or an outcome hook one job timeout after it was queued. Count queue time toward the job's deadline when runs are seen stuck waiting for agents. `shortcut:` comment in `internal/server/store/dispatches.go` (`Claim`). | H1 |
| TD-53 | A fork run's job can reach an agent that joined an environment after the job started | code | 2 | 2 | 2 | 16 | Until M10, a job of a run from a fork fails when its pool holds an agent that is a resource of any environment ([security.md](security.md#pull-requests-from-forks)). The pool is checked once, when the job starts. An agent of that pool that registers into an environment while the dispatch is queued can still claim it, so fork code can run on an environment's agent in that window. Check again at claim time when M10 adds the environment checks. `shortcut:` comment in `internal/server/scheduler/jobs.go`. | M10 |
| TD-56 | Script tasks add no automatic demands | code | 2 | 2 | 2 | 16 | A task's docs name the capability it needs, such as `bash` for `BashScript@1`, but the compiler adds no demand for it. On a pool that mixes agents with and without that tool, a job can reach an agent that lacks it and fail at the step. List the demand in the job's `pool.demands` until the compiler adds each task's demands from the task catalog. | M12 |
| TD-16 | No agent self-update | infrastructure | 3 | 2 | 3 | 15 | Fleet upgrades are manual. Tasks with a higher `minimumAgentVersion` fail on old agents. | H1 |
| TD-32 | `scripts/dev.sh` does not mirror deletions | infrastructure | 1 | 2 | 1 | 15 | The script streams the tree into the Go container with `tar` and streams back only files the command created or changed, because Docker Desktop on the first development host does not share the repository drive. A file the command deletes (for example a stale expected Plan) stays on the host until removed by hand, and symlinks and empty directories are not copied back. Switch to a bind mount once every developer host shares the drive. | H1 |
| TD-31 | `ms-git-repos`: pull requests from forks start no run; pull request statuses have no iteration | code | 2 | 3 | 3 | 15 | The server builds a pull request from its source branch, because the host documents no head ref, so a pull request from a fork starts no run, by webhook or by poll. Whether the host exposes fetchable pull request refs is TBD. `shortcut:` comment in `internal/server/gitprovider/msgit.go`. Pull request statuses are posted without an iteration, so a pass from an earlier push can complete a pull request whose new commits were never built, unless the policy resets on new changes. A late post for an older commit is dropped, but a pass already delivered stays until the new run's `pending` lands. Whether that reset applies to a status without an iteration is TBD: M7 built the statuses, but checking the reset needs a live host. See [git-hosts.md](git-hosts.md#72-requiring-the-check). | H1 |
| TD-41 | Git mirrors are never garbage collected | infrastructure | 2 | 3 | 3 | 15 | Each mirror is created with `gc.auto=0`, so git never deletes the objects of a commit a run pinned. Mirrors therefore grow without bound, keep every force-pushed commit, and collect loose objects and small packs from each fetch. Size `CI_GIT_CACHE_DIR` for every connected repository and watch its disk use. Add a collection that keeps every commit a run pinned when disk use demands it; since M9 a redeploy's template checkouts rely on those commits. `shortcut:` comment in `internal/server/gitprovider/mirror.go`. | H1 |
| TD-14 | In-house migrations runner: forward-only, no checksums | dependency | 2 | 1 | 2 | 12 | About 100 lines in `internal/server/store/migrate.go`. Since M4 it holds advisory lock 2, so replicas starting together apply each migration once, and it refuses a database with a migration the binary lacks. There is no down-migration, and an applied file edited later is not detected. Add both if a release ever needs a rollback. | H2 |
| TD-35 | Task inputs that are required only under a condition are not enforced | code | 2 | 1 | 2 | 12 | Task manifests record when an input is required (for example `targetType: filePath` needs `filePath`), but the compiler checks only inputs that are always required. A missing conditional input fails when the task runs, not at compile time. Enforce the conditions when the Tier 1 tasks are implemented. | M12 |
| TD-18 | No git LFS | code | 2 | 2 | 3 | 12 | `checkout.lfs` is rejected at compile time; repos with LFS assets cannot build. The git proxy and externals would need LFS support. | H2 |
| TD-19 | One job per agent | architecture | 3 | 1 | 3 | 12 | Build pools need one agent process per concurrent job. Multi-slot agents would need workspace isolation per slot. | H2 |
| TD-21 | No catch-up for missed webhooks in `webhook` mode | architecture | 1 | 2 | 2 | 12 | `poll` and `both` modes catch up since M6: the next poll starts a run of the newest SHA ([ADR 0010](adr/0010-poll-git-hosts-for-triggers.md), [git-hosts.md](git-hosts.md#4-deduplication)). A connection in `webhook` mode still loses a push made while the server is down, unless the host redelivers or a user queues the run. Workaround: use `both`. The fix reuses the M6 poller, for example one poll after start-up against the refs last seen by webhooks. | H1 |
| TD-39 | A new dispatch wakes every agent polling its pool | architecture | 1 | 2 | 2 | 12 | The wake-up hub wakes every poll held on the pool of a queued dispatch, and all but one find nothing, so each new dispatch costs one candidate read per idle agent of the pool. Cheap at the target scale. Wake only as many waiters as there is queued work once pools hold hundreds of idle agents. `shortcut:` comment in `internal/server/dispatcher/hub.go`. See [ADR 0013](adr/0013-agent-registration-claims-and-liveness.md). | H2 |
| TD-47 | The scheduler's 2 s tick reconciles every active run | architecture | 1 | 2 | 2 | 12 | Every 2 s the leader reconciles each unfinished run that does not wait for a person, and each run whose git status is stale, not only the runs with a timer due. Each reconcile is one transaction that reads the run's stages, jobs and dispatches. Cheap at hundreds of active runs; when one tick takes longer than 2 s, every run moves on later. Switch to a sweep of the runs with a due timer when one tick nears 2 s. `shortcut:` comment in `internal/server/store/runs.go`. | H2 |
| TD-49 | A GitLab `400` on a status state change counts as delivered | test | 1 | 2 | 2 | 12 | GitLab external statuses move only forward. A `400` whose message says `Cannot transition status` is counted as delivered and logged, because GitLab has stored the new description ([git-hosts.md](git-hosts.md#6-status-states-and-apis-per-host)). The rule was read from GitLab's source and is not tested against a live GitLab. If a GitLab version behaves otherwise, its check keeps an old state while the run's `gitStatus` shows it delivered. Test against each supported GitLab version when a status is reported stuck there. `shortcut:` comment in `internal/server/gitprovider/statusworker.go`. | H1 |
| TD-55 | A Linux step process that leaves its process group survives cleanup | code | 2 | 2 | 3 | 12 | On Linux the agent kills a step's process group at job end and on cancel, stop and kill. A process that calls `setsid` or `setpgid` leaves that group, so it keeps running after the job, as the agent's account, and can see the next job's workspace. Windows Job Objects do not have this gap. Track a step's descendants with a cgroup once such an escape is seen in practice. `shortcut:` comment in `internal/agent/executor/proc_other.go`. | H1 |
| TD-57 | No run reads another project's artifacts | code | 2 | 1 | 2 | 12 | A download from a run of another project fails with a message that cross-project downloads are not supported, and a pipeline resource on another project's pipeline compiles with a warning that its artifacts cannot be downloaded. M6 pinned such runs without any read check, so M9 fails them closed. Teams that share packages across projects must publish them to a feed or merge the projects. Add a grant on the source project, checked in resolve and presign, when teams need to share artifacts across projects. `shortcut:` comment in `internal/server/api/artifacts.go` (`readableRun`). | H2 |
| TD-58 | Runs carry no tags | code | 2 | 1 | 2 | 12 | `build.addbuildtag` is ignored with a warning, so no run has tags. A `tags` filter on `ArtifactDownload@1` fails with a message that run tags are not supported, and a pipeline resource with `tags` pins no run. Pin by `version` (the build number) or by run id instead. Add run tags with the `build.addbuildtag` command. `shortcut:` comments in `internal/server/api/artifacts.go` (`pickRun`) and `internal/server/runs/create.go` (`finish`). | H2 |
| TD-22 | Single region; no HA object storage assumed | infrastructure | 3 | 2 | 4 | 10 | A regional outage stops the platform. Accepted for v1 sizing; operators may use replicated storage. | H2 |
| TD-44 | A pull request whose head ref the host deleted keeps its stored state | code | 1 | 1 | 1 | 10 | A `check` of a pull request reads the host's head ref (`refs/pull/<n>/head`, `refs/merge-requests/<n>/head`, or the source branch on `ms-git-repos`). When that ref is gone, the check records nothing, so the pull request stays open in `repo_refs` until a poll misses it from the list; on a `webhook`-mode connection it stays open. A later delivery for it is then judged against that state. Record the delivery as closed if hosts are seen deleting the head refs of pull requests that are still open. `shortcut:` comment in `internal/server/gitprovider/record.go`. | H2 |
| TD-52 | Each connection's `statusState` is one more query | code | 1 | 1 | 1 | 10 | The create, list and `PATCH` answers read the `statusState` of each git connection with its own query, so a list page of n connections makes n extra queries. Cheap at tens of connections. Read it in the list query when connection lists grow to hundreds. `shortcut:` comment in `internal/server/api/connections.go`. | H2 |
| TD-23 | Submodules work only on configured connections | code | 2 | 1 | 3 | 9 | Submodule URLs are rewritten to the proxy; a submodule on an unconfigured host cannot be fetched. | H2 |
| TD-50 | A waiting manual stage holds its run open | architecture | 2 | 1 | 3 | 9 | A run whose only unfinished work is a waiting `trigger: manual` stage, and the stages after it, stays `running` with `waitingReason: manual` and a pending git status until a user starts the stage or cancels the run. It holds no agent, and batched CI and schedules treat it as finished, but a pull request's required check stays pending and the run never ends by itself. Keep manual stages out of pull request runs with a condition ([yaml-reference.md](yaml-reference.md#manual-stages)). Let the run end and the stage start later once stage re-runs exist. `shortcut:` comment in `internal/server/scheduler/decide.go`. | H2 |
| TD-54 | Checkout cannot fetch submodules | code | 2 | 1 | 3 | 9 | The git proxy serves only the commit a run pinned, so a submodule commit is unreachable. `submodules` other than `false` is a compile error, and a repository that needs its submodules must fetch them in a script step with its own credentials. Let the server pin each submodule commit when the run is created and let the proxy serve it. Related: TD-23. `shortcut:` comment in `internal/pipeline/schema/decode.go`. | H2 |
| TD-24 | `FileArchive@1` supports zip and tar (gz, none) only | dependency | 1 | 1 | 2 | 8 | tar with bz2 or xz is deferred because the Go standard library has no writers; 7z and wim are dropped. Needs a vetted dependency under an allowed licence. | H2 |
| TD-42 | A run name sees only the compile-time `Build` variables | code | 1 | 1 | 2 | 8 | The build number is expanded before the run row exists, so `name` may use only the `Build.*` variables known at compile time ([variables.md](variables.md#build)). `$(Build.BuildId)` and other run-time values are a diagnostic. Add the run id to the name when a pipeline needs it. `shortcut:` comment in `internal/server/runs/create.go`. | H2 |
| TD-45 | A new branch or a force push of a resource repository matches every path filter | code | 1 | 1 | 2 | 8 | Path filters on a repository resource's `trigger` compare the push's `before` and `after`. A new branch, or a force push whose new commit does not descend from the old one, has no base, because the server does not know that repository's default branch to take a merge base with, so every path matches and the run starts. Read the host's `HEAD` when path-filtered resource triggers start too many runs. `shortcut:` comment in `internal/server/runs/worker.go`. | H2 |
| TD-46 | Each finished run reads the rules of every pipeline | code | 1 | 1 | 2 | 8 | The `run_finished` event of every run that is not a pull request run decodes every row of `pipeline_rules` to find the pipeline triggers that name its pipeline, whatever its result, because a `stages` filter fires on any result. Cheap at hundreds of pipelines. Index pipeline triggers by source pipeline when pipelines number in the thousands. `shortcut:` comment in `internal/server/runs/finished.go`. | H2 |
| TD-51 | A pipeline trigger's `stages` filter is checked when the upstream run finishes | code | 1 | 1 | 2 | 8 | The filter is evaluated on the upstream run's `run_finished` event, not as each listed stage finishes. A later stage, a waiting manual one too, therefore holds the downstream run back even when the listed stages succeeded long before. Check the filter as each stage finishes when teams need the downstream run sooner. `shortcut:` comment in `internal/server/runs/finished.go`. | H2 |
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
| M4 | TD-14 (lock added; down-migrations deferred to H2), TD-33 (Go modules checked) |
| M5 | TD-01 (resolved) |
| M6 | TD-08, TD-36 (both resolved), TD-21 (`poll` and `both` modes catch up, [ADR 0010](adr/0010-poll-git-hosts-for-triggers.md)) |
| M7 | None resolved. TD-31 stays open: checking the policy reset needs a live host. TD-47 to TD-53 were added |
| M8 | TD-37 and the agent side of TD-03 (both resolved; TD-03 stays open for M11). TD-54, TD-55 and TD-56 were added |
| M9 | TD-04, TD-20 and TD-43 (all resolved). TD-15 and TD-41 stay open. TD-57 and TD-58 were added |
| M10 | TD-53 |
| M11 | TD-03 (server side) |
| M12 | TD-05, TD-13 (unit-level Windows tests), TD-35, TD-56 |
| M14 | TD-33 (npm packages) |
| M1–M15 | TD-12 (each milestone updates its docs; M15 reconciles) |

### Phase H1: first post-v1 hardening release

TD-02 metrics and tracing, TD-07 KMS and key rotation, TD-09 logs to object storage, TD-10 OIDC,
TD-11 approval notifications, TD-13 Windows end-to-end runner, TD-16 agent self-update, TD-32
deletions in `scripts/dev.sh`, TD-21
catch-up for `webhook`-mode connections, TD-31 `ms-git-repos` iteration statuses and polling of
pull requests from forks, TD-38 paging through claim candidates, TD-40 a guard against a
fleet-wide partition, TD-41 garbage collection of the git mirrors, TD-48 queue time in job
timeouts, TD-49 GitLab state changes tested against live versions, TD-55 tracking a Linux step's
descendants with a cgroup.

### Phase H2: scale and reach

TD-14 down-migrations, TD-15 multipart upload, TD-18 git LFS, TD-19 multi-slot agents, TD-22 multi-region and HA
storage, TD-23 submodules on unconfigured hosts, TD-24 more archive formats, TD-25 push channel,
TD-26 Windows container jobs (O6), TD-27 canary and Kubernetes, TD-28 faster polled triggers,
TD-29 GitHub check runs, TD-30 status on plain git servers, TD-39 bounded wake-ups, TD-42 the
run id in run names, TD-44 pull requests whose head ref is gone, TD-45 path filters on new
resource branches, TD-46 pipeline triggers indexed by source, TD-47 a due-timer scheduler sweep,
TD-50 runs that end while a manual stage waits, TD-51 stage filters checked as stages finish,
TD-52 `statusState` in the connection list query, TD-54 submodules through the git proxy, TD-57
a grant for cross-project artifacts, TD-58 run tags.

Re-score H1 and H2 items after the first production quarter, using real numbers from the
metrics added in TD-02.

## Resolved

| ID | Item | Resolved | Change |
|---|---|---|---|
| TD-06 | `go.mod` targets Go 1.23 | 2026-10-21 | M1 commit: `go.mod` targets Go 1.27, the release in the `golang:1.27` toolchain image. |
| TD-17 | `uses` job key is parsed and ignored | 2026-10-21 | M3 commit: `uses` on a job or the root still has no effect, but the compiler reports one warning at the key. |
| TD-01 | Watchdog has no grace period after a server or database outage | 2026-10-21 | M5 commit: after any gap in its passes (its first pass on a new leader, or no complete pass for more than two 15 s ticks) the watchdog marks no agent offline until one heartbeat timeout (`CI_HEARTBEAT_TIMEOUT`) has passed, so agents that kept running through an outage report before they are declared lost ([ADR 0013](adr/0013-agent-registration-claims-and-liveness.md)). A partition that silences agents while the watchdog runs normally is TD-40. |
| TD-34 | Expression evaluation has no total work budget | 2026-10-21 | M3 commit: functions spend one 20 MB budget per compile on every argument they read and every string they build, intermediate ones included, and the expander stops after 1,000,000 `each` iterations and `${{ }}` evaluations. Nested `replace` calls and long scans repeated in a loop stop before they run away. |
| TD-08 | Git mirror cache is per server replica | 2026-10-22 | M6 commit: a replica that lacks a pinned commit fetches it from the host before it compiles, reads or serves it: every branch and tag first, then the run's pull request head ref, then the SHA itself. A commit the host no longer has fails with the repository and the SHA named, and the git proxy answers `404`. Requests are not routed by dispatch ([ADR 0014](adr/0014-git-mirrors-proxy-and-trigger-queue.md)). |
| TD-36 | Server image has no git binary | 2026-10-22 | M6 commit: the server image runs on `debian:trixie-slim` with `git` and `ca-certificates`, the same Debian release and git (2.47) as the `golang:1.27` test image, and creates `/var/lib/ci/git` owned by uid 65532, so a fresh `git-cache` volume is writable. |
| TD-37 | The agent cannot run jobs: a placeholder fails every claimed job | 2026-10-22 | M8 commit: the executor in `internal/agent/executor` runs each claimed job: checkout through the git proxy and the script tasks, each step in a killable process tree, with log lines, step records and secret variables reported through the job routes before `complete` ([ADR 0016](adr/0016-agent-executor-spool-and-job-reports.md)). The placeholder runner and its `shortcut:` comment are gone. |
| TD-04 | Redeploy depends on the pinned template-repo SHA still existing on the mirror (O3) | 2026-10-22 | M9 commit: O3 is settled for the pinned-commit checkout. Before a redeploy run is created, the server makes sure each repository its deployment hooks check out has the source run's pinned commit on its mirror, and fetches it from the host when needed. When the host no longer has it, the request fails with `409 conflict`, before anything deploys. Mirrors are never garbage collected, so a commit once fetched stays ([TD-41](#register) is still open). See [ADR 0017](adr/0017-artifact-records-resolve-and-redeploy-runs.md). |
| TD-20 | Uploaded but uncommitted artifacts leave orphan objects | 2026-10-22 | M9 commit: a presigned PUT adds its key to `object_deletions`, due 15 min + max(1 h, the size at 1 MiB/s) later; the commit removes the key. The leader's daily pass deletes objects more than 5 min past due, and pruned artifacts the same way ([ADR 0017](adr/0017-artifact-records-resolve-and-redeploy-runs.md)). |
| TD-43 | A pipeline resource's `version` pins no run | 2026-10-22 | M9 commit: `version` is the source run's build number. The run pins the newest completed run of the source pipeline with that build number that is not a pull request run or a redeploy run; when none exists the run fails to compile with an error naming the resource and the version ([yaml-reference.md](yaml-reference.md#pipeline-resources)). The `shortcut:` comment is gone. |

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
