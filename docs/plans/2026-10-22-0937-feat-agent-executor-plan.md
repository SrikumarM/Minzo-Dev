---
title: Agent Executor - Plan
type: feat
date: 2026-10-22
topic: agent-executor
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
deepened: 2026-10-22
---

# Agent Executor - Plan

## Goal Capsule

- **Objective:** A pipeline run that reaches an agent does its work there: the steps run, their output is readable on the server, and the run gets an honest result. Today every job an agent claims fails at once.
- **Means:** an executor package inside the agent that runs each step in a killable process tree and spools every masked line to disk, plus three job-token routes and three tables on the server (KTD1, KTD2, [ADR 0016](../adr/0016-agent-executor-spool-and-job-reports.md)).
- **Product authority:** docs/roadmap.md "M8: Agent executor" (items 1 to 7 and its Accept-when), with the design pages listed under Sources. Decisions those pages left open are settled here from the docs, because the user directed the run to proceed without questions. M9 and later milestones are not active scope.
- **Execution profile:** work on `main`, no commits until M15 or until the user asks (user-directed). Build and test only through `scripts/dev.sh` in the `golang:1.27` container. Every local data folder stays under `bin/` in the repo.
- **Stop conditions:** a gate in the Verification Contract fails and cannot be fixed inside this plan's scope; or a fix would need a Go dependency outside stdlib, `pgx/v5`, `golang.org/x/crypto` and `golang.org/x/sys`.
- **Open blockers:** none.

---

## Product Contract

Product Contract preservation: changed: R27 (`<work>/_spill` renamed `<work>/_spool`, matching ADR 0016), R37 (the current step gets a 4-minute grace, because systemd kills the service at 300 s and Windows cannot send a second stop), R5 (names that make shells, interpreters, git or the network stack run code or redirect traffic are not mapped from variables), R35 and Success Criteria bullet 2 (a process that leaves its process group with `setsid` is outside the agent's reach on Linux, and background processes live until the job ends rather than the step); added R43-R46 and AE16-AE20 from the flow analysis and review. No other scope change.

### Summary

The agent gets an executor that runs a job's checkout and task steps, parses `##ci` commands, masks secrets, uploads logs with disk spill, reports step records and variables, and enforces timeouts, retries and cancel with a process-tree kill on Linux and Windows. The server gains the routes and tables that receive those reports, a paged log read, and a cap on lost-claim requeues.

### Problem Frame

Since M5 an agent registers, heartbeats and claims jobs, and since M7 the scheduler sends it real job messages. The agent then runs `agent.Placeholder`, which fails every job with "this agent build cannot run jobs yet" (TD-37). No pipeline can build or deploy anything.

The server side is just as empty. The agent API has four routes: register, heartbeat, claim and complete. The routes the protocol designs for step records, log batches and runtime variables do not exist, and no table holds log lines or step records. The run timeline stops at dispatches.

The M5 review also left four executor follow-ups. A stop signal cancels the agent's own completion report, so a finished job is failed as `AgentLost`. A heartbeat `cancel` is only logged. A job message that crashes the agent before its start heartbeat cycles through the pool for ever. And nobody has decided which account runs pipeline code.

### Key Decisions

- **Steps run as the agent's service account; the docs say so.** A separate step user needs a second account, credential handling and file ACLs on two OSes for little gain: pipeline code already controls the work folder the agent trusts. Governs R39.
- **M8 stores what the agent reports; streaming and the server-side scrub stay with their milestones.** The live log stream belongs to the web UI (M14) and the second masking pass to secrets (M11). Governs R28, R29, R30.
- **Non-secret output variables travel only in `complete`; the variables route carries secret variables only.** One source per value keeps dependency outputs from disagreeing. Governs R25, R30.
- **The agent treats a heartbeat cancel and its own job timeout alike.** It cannot tell a run cancel from a timeout or a stopped dispatch, and the server already turns a timed-out `Canceled` into `Failed` with `TimedOut`. Governs R36.
- **A graceful stop fails the job instead of canceling it.** `Failed` lets `failed()` conditions and the halt rule react; `Canceled` would read as a user's choice. Governs R37, R45.
- **Checkout options the git proxy cannot serve are compile errors.** Failing at run creation beats a checkout step that fails on every agent. Governs R18.
- **Recognised logging commands that need later milestones warn and do not fail the step.** Scripts written for the full command set still run. Governs R21.
- **The Windows half of the acceptance runs the real agent binary on this Windows host.** Tests run in a Linux container, so only a cross-compiled agent can prove the Job Object, `cmd.exe` and PowerShell paths. Governs R42.

### Actors

- A1. **Agent:** the `ci-agent` process that claims a job, runs its steps and reports back.
- A2. **Step process:** the shell, interpreter or `git` the agent starts for one step, with its children.
- A3. **Server:** the `ci-server` replicas that hold dispatches, receive reports and serve them.
- A4. **Reader:** a user with `*.read` in the run's project who opens a run's timeline or a dispatch's logs.
- A5. **Operator:** the person who stops, restarts or upgrades the agent service.

### Requirements

**Step loop**

- R1. The agent runs a claimed job's steps in `seq` order and completes the dispatch with the job result; `agent.Placeholder` and TD-37 are gone.
- R2. Before each step the agent evaluates the step's `condition` (default `succeeded()`) with the status functions of docs/expressions.md; a false condition records the step `Skipped`.
- R3. The agent expands `$(name)` macros in task inputs and `env` values just before the step runs; a name it does not know stays as written.
- R4. The agent adds the `Agent.*` and folder variables of docs/variables.md, with `Agent.TempDirectory` at `<work>/_temp` and `Agent.ToolsDirectory` at `<work>/_tool`.
- R5. A step process gets the non-secret variables as environment variables, upper-cased with every character other than `A`-`Z`, `0`-`9` and `_` replaced by `_`, then the step's `env` map, then `PATH` prepends; secrets reach it only through `env`, and the names KTD9 lists are set only through `env`, each skipped mapping giving one warning.
- R6. A variable set by a step is visible from the next step on, never to the step that set it.
- R7. The job result is the worst step result, where `continueOnError: true` turns a step's `Failed` into `SucceededWithIssues`; `Agent.JobStatus` holds that result so far.
- R8. Deployment hook steps carry `Strategy.CycleName` derived from their `hook`, as docs/api/agent-protocol.md states.

**Tasks**

- R9. `CommandLine@1`, `BashScript@1`, `PowerShellScript@1` and `PythonRun@1` behave as their pages in docs/tasks/ state, on Linux and Windows.
- R10. A task this agent does not implement fails its step with an error that names the task and version.
- R11. On Windows, `BashScript@1` uses the `bash.exe` of Git for Windows when it is installed, else the first `bash` on `PATH`.
- R12. Script text is written to a temporary file under `Agent.TempDirectory`, which the agent empties at the start and end of every job.

**Checkout**

- R13. A `checkout` step fetches the pinned commit through the git proxy with the job token and never with stored git credentials.
- R14. `fetchDepth` defaults to `1`, and `0` fetches the full history.
- R15. `clean` defaults to `false`; `true` removes untracked and ignored files and local changes before the checkout.
- R16. One checkout goes to `s/` and several go to `s/<alias>`, and a `path` that resolves outside `Pipeline.Workspace` fails the step.
- R17. `persistCredentials`, `sparseCheckoutDirectories` (cone mode), `sparseCheckoutPatterns` (non-cone mode), `workspaceRepo` and the job's `workspace.clean` work as docs/yaml-reference.md and docs/agents.md describe.
- R18. `fetchTags: true`, any `fetchFilter`, and `submodules` other than `false` are compile errors, because the proxy serves only the pinned commit.

**Logging commands and masking**

- R19. Every line a step writes to stdout or stderr goes through the `##ci` parser, then the masker, then the log, in that order.
- R20. Command areas, actions and property names are case-insensitive, and whitespace before `##ci[` or `##[` is allowed.
- R21. The agent implements `task.setvariable`, `task.setsecret`, `task.logissue`, `task.complete`, `task.prependpath`, `task.setprogress` and the formatting commands; every other command of docs/logging-commands.md adds one "not supported yet" warning per step and per command.
- R22. A malformed or unknown command line stays in the log as text and adds one warning per step.
- R23. After `task.complete` the step process keeps running, and the last result it reported replaces the result from its exit code.
- R24. The masker hides every secret of the job message, every `task.setsecret` value and every `isSecret` variable, plus their base64 and URL-encoded forms, from the line that sets it on, in log lines and in issue messages alike.
- R25. `task.setvariable isOutput=true` needs a step `name`; non-secret outputs go into `complete.outputs` keyed `<name>.<variable>`, and the agent drops them all with an `OutputsDropped` warning when their JSON exceeds 64 KiB.
- R26. `##[debug]` lines appear only when `System.Debug` is `true`; `##[warning]` and `##[error]` format a line and create no issue.

**Reports to the server**

- R27. The agent sends each step's log lines in batches every 1 s or 200 lines, numbered from 1, and spools the backlog to `<work>/_spool` while the server is unreachable, sending it later in order.
- R28. The server stores log lines once per `(dispatch, step, line)`, and `GET /api/dispatches/{id}/logs` returns them in pages to readers of the run's project.
- R29. The agent sends a step record when a step starts and when it ends, and `GET /api/runs/{id}/timeline` lists each dispatch's step records with their result and issues, including `sourcePath` and `lineNumber`.
- R30. The server stores the secret variables an agent reports encrypted, for M11 to use.
- R31. Log lines older than `CI_LOG_RETENTION_DAYS` (default `30`, `0` keeps them for ever) are deleted once a day.
- R32. A `401 job_token_invalid` answer on any job route stops the job at once without a further report.

**Timeouts, retries and cancel**

- R33. A step that passes its `timeoutInMinutes` is stopped and fails with a timeout issue.
- R34. `retryCountOnTaskFailure` runs a failed task step again up to its count, at most 10 (a compile error above that), and never after a cancel or timeout.
- R35. A stop kills the step's process tree: on Linux the step runs in its own process group, which gets SIGTERM and then SIGKILL after 5 s; on Windows it runs in a Job Object with kill-on-close. Background processes a step leaves running live until the job ends, then are killed the same way.
- R36. When a heartbeat lists the running dispatch in `cancel`, or the job passes its `timeoutInMinutes`, the agent stops the current step, runs the remaining steps whose condition holds with `canceled()` true within `cancelTimeoutInMinutes`, and completes `Canceled`.
- R37. On the first stop signal the agent lets the current step run for up to 4 minutes, runs no further step, and completes the job `Failed` with an error that the agent stopped; a second stop signal, or the end of the grace, kills the process tree.
- R38. The agent sends its final report through a context the stop signal does not cancel, bounded by its own timeout.

**Server protections**

- R39. docs/security.md and docs/agents.md record that pipeline code runs as the agent's service account (LocalSystem on Windows) and can act as the agent for every later job it runs, in any project, so pools and hosts are the trust boundary between projects; an authorized fork run's code has the same reach, so fork runs belong on a pool that never runs secret-bearing jobs.
- R40. After a dispatch's claim was requeued 3 times without starting, its next lost claim fails it with `AgentLost` instead of putting it back in the pool.

**Limits and guards**

- R43. A dispatch stores at most 1,000,000 log lines: the agent sends 999,999 lines, then one marker line, adds a warning, and lets the step run on; the server refuses lines past the cap.
- R44. `task.setvariable` refuses, with a warning, a variable the YAML marked `readonly: true` and any predefined name (`Agent.`, `Build.`, `System.` other than `System.Debug`, `Pipeline.`, `Environment.`, `Strategy.`, `resources.`).
- R45. A stop signal that arrives between the claim and the start heartbeat completes the job `Failed` with "the agent stopped before the job started" instead of leaving it to fail as `AgentLost`.
- R46. A NUL byte in any text the server stores is replaced, and one line, record or batch the server refuses with `400`, `413` or `422` is dropped with a warning instead of blocking the job.

**Acceptance**

- R41. The hello-world pipeline runs end to end on a Linux agent against a real server and database, with its logs, step records and `greeting` variable visible.
- R42. The same pipeline runs end to end on a Windows agent: the cross-compiled `ci-agent.exe` on this Windows host, against the server in Docker.

### Key Flows

- F1. A job runs
  - **Trigger:** the agent claims a dispatch and its start heartbeat is accepted.
  - **Actors:** A1, A2, A3
  - **Steps:** prepare folders and variables; for each step evaluate the condition, expand macros, start the process, read lines through parser and masker into the spool, end the step record; then drain the spool, send records and secret variables, and complete with result and outputs.
  - **Covered by:** R1-R8, R19-R30

- F2. A job is canceled
  - **Trigger:** a heartbeat lists the dispatch in `cancel`, or the job timeout passes.
  - **Actors:** A1, A2, A3
  - **Steps:** kill the current step's process tree; post its canceled record; run the remaining steps whose condition holds under `canceled()`; complete `Canceled`. A `401` at any point ends the job without a report.
  - **Covered by:** R32, R35, R36

- F3. The service stops
  - **Trigger:** the operator stops the agent service.
  - **Actors:** A5, A1, A3
  - **Steps:** the current step runs to its end or to the grace; no further step starts; the agent completes `Failed` through a context the stop does not cancel; a second stop kills the tree.
  - **Covered by:** R37, R38, R45

- F4. The server is unreachable
  - **Trigger:** a log batch post fails with a network error or `5xx`.
  - **Actors:** A1, A3
  - **Steps:** later lines keep going to the spool; the agent keeps running the job; when posts work again the spooled lines are sent in order.
  - **Covered by:** R27, R28

### Acceptance Examples

- AE1. **Covers R1, R6, R41.** **Given** the hello-world pipeline on a Linux agent, **when** it runs, **then** the run succeeds, step 4's log shows `greeting is hello`, and the timeline lists four step records.
- AE2. **Covers R2, R7.** **Given** a job whose step 2 fails, **when** step 3 has no condition and step 4 has `condition: failed()`, **then** step 3 is `Skipped`, step 4 runs, and the job is `Failed`.
- AE3. **Covers R7.** **Given** a failing step with `continueOnError: true`, **when** the job ends, **then** the job is `SucceededWithIssues` and later default-condition steps ran.
- AE4. **Covers R24.** **Given** a step that prints `##ci[task.setsecret]s3cr3t` and then `token=s3cr3t` and its base64 form, **when** the logs are read, **then** every occurrence shows `***`.
- AE5. **Covers R33, R34.** **Given** a step with `timeoutInMinutes: 1` and `retryCountOnTaskFailure: 2` that sleeps for 5 minutes, **when** it runs, **then** it fails once with a timeout issue and is not retried.
- AE6. **Covers R34.** **Given** a step that fails twice and then succeeds, with `retryCountOnTaskFailure: 2`, **when** it runs, **then** the step is `Succeeded` and its log shows three attempts.
- AE7. **Covers R35, R36.** **Given** a running step that starts a child process, **when** the run is canceled, **then** the step and its child are gone within 6 s of SIGTERM, a later `condition: always()` step runs, and the dispatch ends `Canceled`.
- AE8. **Covers R37, R38.** **Given** a job in its second of four steps, **when** the service gets one stop signal, **then** step 2 finishes, steps 3 and 4 do not run, and the dispatch ends `Failed` with the agent-stopped error rather than `AgentLost`.
- AE9. **Covers R27, R28.** **Given** the server is unreachable for 30 s while a step prints 1,000 lines, **when** it comes back, **then** all 1,000 lines are stored once, in order, numbered 1 to 1,000.
- AE10. **Covers R32.** **Given** the server already failed the dispatch, **when** the agent's next log post gets `401 job_token_invalid`, **then** the agent kills the step and claims new work without calling `complete`.
- AE11. **Covers R40.** **Given** a job message that crashes the agent before its start heartbeat, **when** the claim is requeued for the third time, **then** the next lost claim fails the dispatch with `AgentLost` instead of requeuing it.
- AE12. **Covers R18.** **Given** a pipeline with `checkout: self` and `fetchTags: true`, **when** a run is created, **then** it fails to compile with a positioned error on `fetchTags`.
- AE13. **Covers R25.** **Given** a named step that sets 70 KiB of output variables, **when** the job completes, **then** the dispatch has no outputs and an `OutputsDropped` warning.
- AE14. **Covers R21, R22.** **Given** a step that prints `##ci[build.addbuildtag]x` and `##ci[nope.nope]y`, **when** it runs, **then** both lines stay in the log, the step has two warnings, and its result is unchanged.
- AE15. **Covers R42, R11, R35.** **Given** the hello-world pipeline on the Windows agent with Git for Windows installed, **when** it runs, **then** the bash step runs under Git Bash and the run succeeds; canceling a running `CommandLine@1` step there kills its child `ping`.
- AE16. **Covers R46, R27.** **Given** a step that prints a NUL byte and 600 KiB of `<tag>` lines, **when** it runs, **then** the step succeeds and every line is stored.
- AE17. **Covers R17, R13.** **Given** a run with `persistCredentials: true`, **when** a later run checks out into the same workspace, **then** its checkout succeeds.
- AE18. **Covers R24.** **Given** a step that sets a secret `p;w%d` with `##ci[task.setvariable variable=pw;isSecret=true]p%3Bw%25d`, **when** the log is read, **then** neither the decoded nor the escaped value appears.
- AE19. **Covers R36, R32.** **Given** the server failed a dispatch as `AgentLost` during a heartbeat outage, **when** the next heartbeat lists it in `cancel`, **then** the agent kills the step and runs no `always()` step.
- AE20. **Covers R37.** **Given** a step that runs for 10 minutes, **when** the service gets one stop signal, **then** the step is killed after 4 minutes and the dispatch ends `Failed` with the agent-stopped error.

### Success Criteria

- The hello-world pipeline passes on both agents (R41, R42), and every acceptance example above has an automated test except AE15, which is a recorded manual run on this host.
- A canceled or finished job leaves no process behind in its steps' process groups or Job Objects on either OS; a Linux process that left its group with `setsid` is outside this (TD-55).
- Log upload adds no step latency: a step that prints 10,000 lines finishes within 2 s of the same script run outside the agent.

### Scope Boundaries

**Deferred for later**

- The live log stream `GET /api/dispatches/{id}/logs?stream=1` (M14, with the log viewer).
- The server's second masking pass before log insert, secrets in the job message, and secret outputs reaching later jobs (M11).
- `artifact.upload`, `task.uploadfile`, `task.addattachment`, `task.uploadsummary`, `build.updatebuildnumber`, `build.addbuildtag` and `build.uploadlog` (M9 and later; R21 warns).
- Submodule checkout, which needs every submodule commit pinned and served by the proxy (post-v1, TD-54).
- `CmdScript@1`, `ShScript@1` and the other task tiers; task bundle and plugin handler downloads; container jobs and services.
- Running steps as a user other than the agent's.

**Outside this milestone**

- Artifacts and the redeploy guard (M9), environment checks and approvals (M10), the secrets store (M11), IIS and other deploy tasks (M12).

**Considered and not built**

- A cgroup sweep or subreaper to catch processes that leave their group with `setsid` on Linux: pipeline code already runs as the agent account (R39), so a deliberate escape gains nothing a step could not do directly, and killing the agent's cgroup outside systemd would hit the operator's own session; systemd's cgroup kill at service stop catches leftovers. Revisit when a user reports one or steps get their own account (TD-55).
- A graceful console signal for Windows steps: a service has no console; revisit if a task needs clean shutdown on cancel.
- Retrying a `400`, `413` or `422` report: the same body gets the same answer (R46); `404`, `405`, `408` and `429` are retried (KTD5).
- A per-dispatch log byte budget below the 1,000,000-line cap times the 32 KiB line cut: no evidence yet of jobs near it; revisit with the object-storage move or when `log_lines` growth alerts.
- Per-step log caps or rate limits beyond R43: no evidence a lower bound is needed.

### Dependencies / Assumptions

- The M7 job message already carries every field the executor needs except the job's `workspace` options and the read-only variable names, which planning adds.
- `expr.ExpandMacros` and `expr.Eval` from internal/pipeline/expr import nothing from the server and run on the agent unchanged.
- The git proxy serves only protocol v2 fetches of the pinned commit, so tags, filters and submodules cannot pass through it (R18).
- This Windows host has Git for Windows (`HKLM\SOFTWARE\GitForWindows` `InstallPath` = `C:\Program Files\Git`) and Windows PowerShell 5.1, and Docker can publish the server's port to it, for R42.
- `log_lines` growth is acceptable in PostgreSQL at v1 scale; moving logs to object storage stays on docs/architecture.md's list.

### Sources / Research

- docs/roadmap.md "M8: Agent executor"; docs/tech-debt.md TD-03 and TD-37.
- docs/api/agent-protocol.md: JobMessage step fields, timeline, logs, variables and complete routes, cancel and timeout, git proxy, open TBDs.
- docs/logging-commands.md; docs/tasks/CommandLine.md, BashScript.md, PowerShellScript.md, PythonRun.md.
- docs/yaml-reference.md step and checkout keys; docs/variables.md agent variables, environment mapping and secrets; docs/expressions.md status functions.
- docs/agents.md workspace layout and running jobs; docs/configuration.md `CI_LOG_RETENTION_DAYS` and the folder TBDs; docs/security.md masking; docs/api/rest.md timeline and logs; docs/adr/0002, 0008 and 0016.
- Code: internal/agent/run.go (`Placeholder`, `beat`, `run`), internal/agent/client.go, internal/server/api/agentapi.go (four routes), internal/server/store/agents.go `Heartbeat` (lost-claim requeue), internal/server/scheduler/message.go, internal/server/gitproxy/proxy.go, internal/pipeline/expr/macro.go and eval.go, examples/hello-world/pipeline.yml.

---

## Planning Contract

### Key Technical Decisions

- KTD1. **One executor package, `internal/agent/executor`, that imports only `internal/protocol` and `internal/pipeline/expr`.** It talks to the server through a small reporter interface that `agent.Client` satisfies, so its tests run against a fake. The loop in `internal/agent/run.go` stays the owner of claim, heartbeat and the final `complete`.
- KTD2. **One forward migration, `migrations/0005_executor.sql`.** It adds:
  - `timeline` (key `dispatch_id, seq`; `status` `running` or `completed`; `result` including `Skipped`; `issues jsonb`);
  - `log_lines` (key `dispatch_id, step_seq, line_no`; `ts`, `text`);
  - `run_variables` (key `dispatch_id, step_name, name`, with `name` stored lower-cased so case variants are one row; `run_id` copied from the dispatch row, `is_output`, `sealed bytea`);
  - `dispatches.requeues int NOT NULL DEFAULT 0`, `dispatches.log_line_count int NOT NULL DEFAULT 0`, `dispatches.logs_purged_at timestamptz`, and a partial index on `dispatches (finished_at)` where finished and not purged.
  All three tables cascade from `dispatches`. The migration is forward-only: once applied, an older server binary refuses to start, so servers are upgraded before agents.
- KTD3. **Job control is three one-way signals per job: `cancel`, `stop`, `kill`** ([ADR 0016](../adr/0016-agent-executor-spool-and-job-reports.md)). The table in High-Level Technical Design is the rule for every state; units cite it. Numbers:
  - stop grace for the current step: 4 minutes (R37);
  - cancel budget: `cancelTimeoutInMinutes` minus 30 s from the moment the agent sees the cancel, so the report lands before the server's `TimedOut` (R36);
  - a cancel-time step's own timeout is the smaller of its `timeoutInMinutes` and the remaining budget;
  - process stop: SIGTERM to the group, SIGKILL 5 s later; Windows `TerminateJobObject` (R35).
- KTD4. **Final report order and bounds.** Close the uploader, drain the spool, post unsent records, post secret variables, then `complete`. Nothing is posted after `complete`, and a late `401` after a `204` is ignored.
  - Without a stop: retry each post with the existing `Backoff` until it succeeds, gets `401`, or the token's longest life has passed (message receipt plus `timeoutInMinutes` plus `cancelTimeoutInMinutes`).
  - Under a stop: the report ends at a fixed deadline, the first stop signal plus 290 s, whatever the step and its kill took; when 15 s remain before it and the drain is not done, send `complete` with a warning "N log lines were not uploaded".
  - On kill: no drain; one `complete` attempt bounded by 5 s.
- KTD5. **Every masked line is spooled** to `<work>/_spool/<dispatchId>.jsonl` and an uploader goroutine tails it (ADR 0016). Batches hold one step's lines and close at 200 lines, at about 768 KiB of encoded JSON (HTML escaping off), at 1 s after their first line, or at step end. The uploader reads only whole JSON lines. A network error, `5xx`, `404`, `405`, `408` or `429` retries the same batch with back-off; a `404` or `405` also covers an older server replica during a rolling upgrade. `400`, `413` and `422` drop the batch with one job warning (R46).
- KTD6. **Line reading and masking order.** A custom line splitter per pipe (not `bufio.Scanner`, which stops on long lines) feeds one channel. Each line: decode `##ci` command, apply its effects, mask, cut to 32 KiB, spool. NUL is left to the server (R46). The masker:
  - holds each non-empty secret value, its standard base64 form, its `url.QueryEscape` and `url.PathEscape` forms, and the escaped form a `##ci` command carried it in;
  - adds each line of a multi-line value, skipping lines that are blank after trimming;
  - holds the job token and the agent's own secret from job start;
  - is a `strings.Replacer` rebuilt on each addition with the longest values first, and never shrinks;
  - masks every string the agent sends: log lines, issue messages, `sourcePath`, `code`, record names, `complete.issues` and every `complete.outputs` value, so a runtime secret never reaches a later job as a plain variable; the 64 KiB outputs check (R25) runs after masking.
- KTD7. **Step results and retries.**
  - A step's result comes from, in order: an explicit `task.complete` result (default `Succeeded`, invalid values are malformed), then `failOnStderr`, then the exit code.
  - A step timeout gives `Failed` with a timeout issue and is not retried; a kill gives `Canceled` and is not retried; `continueOnError` turns either `Failed` into `SucceededWithIssues`.
  - Retries continue line numbers and start each attempt with a marker line. Only the last attempt's variable, output and `PATH` effects apply; each failed attempt adds one warning to the record.
  - Effects apply whatever the step's result, so `always()` cleanup steps can read them.
  - `failed()` is true once any step ended `Failed` after `continueOnError`, cancel or not. `Agent.JobStatus` is `Canceled` once the job is canceled, else the worst result so far (R7).
- KTD8. **Step conditions are shared code.** `stepCondition` and `stepStatus` move out of `internal/server/scheduler/server.go` into `internal/pipeline/expr` as an exported step-condition helper. The helper takes the job status, the failed flag and the canceled flag. Server jobs and the agent then use one implementation and one test.
- KTD9. **Variables.**
  - Lookup is case-insensitive over the message variables, the agent variables, then variables set by earlier steps; a later set wins.
  - `Agent.OS` is `Linux`, `Windows` or `Darwin` as docs/variables.md states.
  - The workspace is `<work>/<System.DefinitionId>`.
  - Secret is sticky: once a name is secret in a job, later sets stay secret, and a secret set of an output key removes it from `complete.outputs`.
  - An `isOutput` set in a step without `name` gives a warning and sets a plain job variable.
  - An output is readable as `$(<name>.<var>)` in later steps of the job, and as env `<NAME>_<VAR>` when non-secret.
  - The environment mapping sorts names so collisions resolve the same way every time (last wins). It never maps a variable onto these names, compared after upper-casing, and warns once per skipped name: `PATH`, `PATHEXT`, `COMSPEC`, `BASH_ENV`, `ENV`, `SHELLOPTS`, `BASHOPTS`, `PS4`, `LD_*`, `DYLD_*`, `GIT_*`, `NODE_OPTIONS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `NODE_EXTRA_CA_CERTS`, `PYTHONSTARTUP`, `PYTHONWARNINGS`, `PYTHONPATH`, `PYTHONHOME`, `BROWSER`, `PERL5OPT`, `PERL5LIB`, `RUBYOPT`, `JAVA_TOOL_OPTIONS`, `_JAVA_OPTIONS`, `JDK_JAVA_OPTIONS`, `PSMODULEPATH`, `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, `CURL_CA_BUNDLE`, `REQUESTS_CA_BUNDLE`. A queue-time variable needs only `runs.queue`, and these names make shells, interpreters and git run code or send traffic through another proxy. A step's explicit `env:` still sets them, because it comes from reviewed YAML.
- KTD10. **Job message additions** in `internal/server/scheduler/message.go`, both `omitempty` so the existing message tests stay exact: `job.workspace` from `plan.Job.Workspace`, and `readOnlyVariables`, the names of `plan.Variable`s with `Readonly` (R44).
- KTD11. **Process start.**
  - Linux and other unix: `SysProcAttr.Setpgid`, in a `//go:build !windows` file named `*_other.go` (a `_unix.go` suffix is not a build constraint).
  - Windows: `CREATE_SUSPENDED | CREATE_NEW_PROCESS_GROUP`, then `AssignProcessToJobObject` to a job with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, then `NtResumeProcess` from ntdll through `windows.NewLazySystemDLL`. If assignment fails, the step fails rather than run outside a job. No `BREAKAWAY_OK`.
  - Both: `cmd.Cancel` signals the whole group; `cmd.WaitDelay` bounds pipe draining, so a background child holding stdout cannot keep a step open. Cleanup is job-scoped: each step's group or Job Object stays alive after its main process exits, so a service started in one step serves later ones; all of them are killed at job end and on cancel, stop and kill.
- KTD12. **Task command lines** follow docs/tasks/ with three research-driven deltas:
  - on Windows, `CommandLine@1` sets `SysProcAttr.CmdLine` to the exact docs/tasks/CommandLine.md string, built by hand, because Go's argument quoting produces `\"`, which `cmd.exe` does not understand;
  - PowerShell runs `-Command "$ErrorActionPreference='Stop'; . '<tmp>.ps1'; if (Test-Path -LiteralPath variable:\LASTEXITCODE) { exit $LASTEXITCODE }"`, because an `exit N` inside a dot-sourced file reaches the process as `1` otherwise (measured on PowerShell 5.1);
  - one bash resolver serves both steps and the capability scan: Git for Windows `InstallPath` from `HKLM\SOFTWARE\GitForWindows` plus `\bin\bash.exe`, else `%ProgramFiles%\Git\bin\bash.exe`, else `bash` on `PATH` unless it is `System32\bash.exe` or under `WindowsApps` (R11).
- KTD13. **Checkout sequence**, per step:
  1. Resolve the folder under `Pipeline.Workspace` (rules in U11).
  2. Delete `.git/*.lock` left by a killed run.
  3. `git init` when there is no `.git`; with `clean: true` and no `.git`, empty the folder first.
  4. With `clean: true`: `git reset --hard` and `git clean -ffdx`.
  5. `git config --unset-all http.extraheader` (exit 5 is fine).
  6. `git fetch --no-tags --no-recurse-submodules --depth=<n> <proxyUrl> <sha>`; depth 0 is a full fetch, or `--depth=99999999` when `.git/shallow` exists.
  7. Sparse checkout with `--cone` or `--no-cone` when set, else `git sparse-checkout disable` when it was on; `sparseCheckoutPatterns` wins when both are set.
  8. `git -c advice.detachedHead=false checkout --force --detach <sha>`.
  9. With `persistCredentials: true`, write `http.extraheader` into `.git/config`.
  - The token reaches git only through `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n`, with `GIT_TERMINAL_PROMPT=0`, `GIT_CONFIG_NOSYSTEM=1` and `protocol.version=2`, copying the env builder of `internal/server/gitprovider/mirror.go` (not importing it). Checkout's git gets the agent's own environment minus inherited `GIT_*`, never the mapped pipeline variables. Every git call also sets `core.hooksPath` to an empty agent-owned folder and `core.fsmonitor=false`, so a hook an earlier run (a fork's, for example) planted in the reused `.git` never runs. Git 2.31 or later is required for every checkout (`GIT_CONFIG_COUNT`), and 2.35 only for a step that sets a sparse key; an older git fails that step with the required version.
- KTD14. **Server routes.** One job-token gate for timeline, logs and variables. Each write is one statement:
  - an `auth` CTE selects the dispatch row by `id`, `agent_id`, `job_token_hash`, `status = 'running'` and `started_at IS NOT NULL`, `FOR SHARE`, so a finish that commits first empties it and no write lands after `complete` or a server-side failure;
  - the insert or upsert selects from `auth`, and `run_id` comes from `auth`, never from the body;
  - the statement returns whether `auth` found the row; only an empty `auth` is `ErrNotFound` (`401`), so a resent batch that inserts nothing, or a stale record the upsert skips, still answers `204`;
  - SQLSTATE classes 22 and 54 map to `400`, so an oversized key or bad value is dropped by R46 instead of retried.
  - `timeline`: at most 1,000 records; `seq` at most the message's step count; an upsert that never turns `completed` back into `running`; at most 100 issues per record, each message cut to 4 KiB, names cut to 256 characters.
  - `logs`: at most 1,000 lines, `stepSeq` within the step count, `fromLine >= 1`, each `text` cut to 32 KiB; one `INSERT … SELECT FROM unnest(…) WITH ORDINALITY … ON CONFLICT DO NOTHING` that also adds the inserted count to `dispatches.log_line_count`, and `413` once that count would pass 1,000,000 (R43). Step code can read the job token (R39), so these limits hold on the server, not only in the agent.
  - `variables`: at most 1,000 rows per dispatch, else `413`.
  - The agent applies the same record limits before it posts (first 100 issues, messages cut to 4 KiB, names to 256 characters) and splits timeline and variables posts so each encoded body stays under 768 KiB, as KTD5 does for logs.
  - `variables`: every entry must be `isSecret: true` (KD); `name` and `stepName` at most 256 characters, value at most 64 KiB; sealed with purpose `runVariable.value`, upserted.
  - The server replaces NUL in every text it stores on these routes and on `complete` (R46).
  - `GET /api/dispatches/{id}/logs`: resolves dispatch, run and project in one query; `*.read` in that project, else 404, and a dispatch without a run is 404 with the same body; items `{stepSeq, lineNo, ts, text}`; cursor is base64url of `{"s":seq,"l":line}` as docs/api/rest.md shows; `limit` default 1,000, at most 5,000.
  - The timeline adds `steps` to each dispatch from one query per run; a `running` record of a finished dispatch shows as `completed` with no result.
- KTD15. **Requeue cap** in `store.Heartbeat`: after the canceled-claim statement and before the requeue, a `failWhere` with `IssueAgentLost` and "the job was claimed 4 times and never started" for lost unstarted claims with `requeues >= 3`; the requeue adds 1 to `requeues` (R40).
- KTD16. **Retention.** A leader-term goroutine runs at term start and every 24 h. It takes finished, unpurged dispatches older than `CI_LOG_RETENTION_DAYS` from the partial index, one at a time:
  1. delete its `log_lines` in 10,000-row chunks, each in its own short transaction;
  2. delete its `run_variables` only when it has no run or its run is `completed`, because a run waiting at a manual stage still needs its secret outputs;
  3. set `logs_purged_at` once both are done, so later passes never revisit it.
  `CI_LOG_RETENTION_DAYS` is loaded in `config.Load` (integer 0 to 3650, default 30).
- KTD17. **`OutputsDropped` leaves `protocol.ServerIssueCodes`.** Only `AgentDisabled` drives server behaviour (`scheduler/deploy.go`), so an agent-set `OutputsDropped` code is harmless and AE13 needs it kept.
- KTD18. **Agent signals and services.**
  - `ci-agent run` in a console uses its own `signal.Notify` channel: the first SIGINT or SIGTERM is stop, the second is kill.
  - The Windows service maps `Stop` to stop and sends StopPending every 10 s with a 30 s wait hint until the job is reported; `Shutdown` is kill.
  - The systemd unit keeps `KillMode=mixed` and `TimeoutStopSec=300`. The 4-minute grace, the 5 s kill and the report all end by the stop's 290 s deadline (KTD4), 10 s before systemd's SIGKILL.
  - The heartbeat goroutine runs on a context that only the end of the loop cancels, so a stopping agent keeps heartbeating until its report is done.
  - At start the agent empties `<work>/_temp` and `<work>/_spool`; a locked file gives a warning.
- KTD19. **Compile rules** in `internal/pipeline/schema/decode.go`: `fetchFilter` moves to `rejected`; `fetchTags: true` and `submodules` other than `false` are positioned errors in `b.checkout()`; `retryCountOnTaskFailure` above `MaxRetryCountOnTaskFailure = 10` is a positioned error.
- KTD20. **Test harness.**
  - Executor tests run real processes (`sh`, `bash` and `git` exist in the `golang:1.27` image; `pwsh` and Python are not assumed) against a fake reporter that can fail, delay and answer `401` on cue.
  - The Linux end-to-end test runs `agent.Loop` with the real executor in-process against `startServe` and a `gittest` repository holding the hello-world pipeline.
  - Windows code is vetted with `GOOS=windows go vet` and exercised by the manual R42 run.

### High-Level Technical Design

Component flow inside the agent and across to the server:

```mermaid
flowchart TB
  HB[heartbeat goroutine] -- cancel ids --> CTL[job control: cancel / stop / kill]
  SIG[stop signals, service control] --> CTL
  LOOP[poll loop: claim, start heartbeat] --> EX[executor step loop]
  CTL --> EX
  EX --> PROC[step process tree: pgid or Job Object]
  PROC -- stdout, stderr --> LR[line reader]
  LR --> PARSE[##ci parser and effects]
  PARSE --> MASK[masker]
  MASK --> SPOOL[(spool file per dispatch)]
  SPOOL --> UP[uploader goroutine]
  UP -- POST logs --> API[agent API, job-token gate]
  EX -- POST timeline, variables --> API
  LOOP -- POST complete --> API
  API --> DB[(timeline, log_lines, run_variables)]
  DB --> REST[GET logs, GET run timeline]
```

Job states and what each event does (the rule KTD3 and KTD4 cite):

```mermaid
stateDiagram-v2
  [*] --> PreStart: claimed
  PreStart --> Dropped: start heartbeat lists cancel
  PreStart --> Finalizing: stop signal (R45, result Failed)
  PreStart --> Running: start heartbeat accepted
  Running --> Canceling: heartbeat cancel or job timeout
  Running --> Stopping: first stop
  Running --> Finalizing: last step ended
  Canceling --> Finalizing: cancel-time steps done or budget spent
  Stopping --> Finalizing: current step ended or 4 min grace (then kill)
  Running --> Killed: second stop, Shutdown or 401
  Canceling --> Killed: second stop, Shutdown or 401
  Stopping --> Killed: second stop, Shutdown or 401
  Finalizing --> Done: complete 204
  Finalizing --> Dropped: 401
  Killed --> Done: one bounded complete
  Killed --> Dropped: 401
```

| State | Heartbeat cancel | Job timeout | First stop | Second stop, Shutdown | 401 |
|---|---|---|---|---|---|
| Running | kill step, post its `Canceled` record (a 401 here is kill, AE19), go to Canceling | as cancel | go to Stopping | kill | kill, no report |
| Canceling | ignored | ignored | current cancel-time step finishes, no more, result `Canceled` | kill | kill, no report |
| Stopping | kill step now, result `Canceled` | as cancel | ignored | kill | kill, no report |
| Finalizing | ignored | ignored | report bound shrinks to the stop budget (KTD4) | skip drain, `complete` only | drop the rest |

One step attempt:

```mermaid
flowchart TB
  C{condition} -- false --> SK[record Skipped]
  C -- error --> F[Failed with the condition error]
  C -- true --> A[start attempt n, marker line]
  A --> E{how it ended}
  E -- step timeout --> T[Failed, timeout issue, no retry]
  E -- killed --> X[Canceled, no retry]
  E -- exited --> R{result per KTD7}
  R -- Failed and n <= retries --> A
  R -- final --> COE{continueOnError and Failed}
  COE -- yes --> SWI[SucceededWithIssues]
  COE -- no --> D[step result; apply effects; JobStatus = worst]
```

### Output Structure

```text
internal/agent/executor/
  executor.go        step loop, job result, final drain (U6)
  message.go         full job message
  vars.go            variables, agent variables, env mapping
  control.go         cancel / stop / kill signals
  logcmd.go          ##ci and ##[ ] parser (U8)
  mask.go            masker (U8)
  lines.go           line splitter (U7)
  proc.go            step process start, wait, kill (U7)
  proc_other.go      process group, //go:build !windows (U7)
  proc_windows.go    Job Object (U7)
  spool.go           spool file and uploader (U9)
  report.go          step records and secret variables (U9)
  tasks.go           the four script tasks (U10)
  bash_windows.go    Git for Windows bash resolver (U10)
  bash_other.go      PATH bash resolver, //go:build !windows (U10)
  checkout.go        checkout through the proxy (U11)
internal/agent/service/service_windows.go   stop checkpoints, Shutdown as kill (U12)
migrations/0005_executor.sql
internal/server/store/{timeline,logs,runvars}.go
internal/server/api/{jobroutes,logs,timeline}.go
internal/server/retention/retention.go
```

### Assumptions

- AS1. The 4-minute stop grace fits every installed service manager: systemd's `TimeoutStopSec=300` and a Windows service that keeps sending StopPending (R37).
- AS2. Log line numbers start at 1, and line `i` of a batch is `fromLine + i`; the protocol's open item is settled that way.
- AS3. A dispatch requeued before it started never has log lines or records, because the agent posts nothing before its start heartbeat; the next agent starts at line 1.
- AS4. Retention keys on the dispatch's `finished_at`, so earlier jobs of a run still waiting (a long manual stage) can lose their logs; the step records stay.
- AS5. `task.setprogress` is accepted and ignored: no field holds progress yet.
- AS6. stdout and stderr lines interleave in read order; a `setsecret` on stderr does not mask a stdout line read before it.
- AS7. `CI_MASTER_KEY` is always set on `serve` (`config.LoadServe`), so the variables route can always seal.
- AS8. The R42 server stack runs in Docker with every bind mount under `bin/`, never elsewhere on the host. Its git source is a local TLS git host in the same Docker network, which the server trusts through `SSL_CERT_FILE` (Go reads it on Linux); no external git host and no user token are involved. The server runs over http with `CI_PUBLIC_URL=http://localhost:<port>`, the agent is configured with `--insecure-dev`, and it registers in pool `linux-docker-builds`, the pool hello-world names. If that stack cannot be reached from this host, R42 is recorded as open for the M15 sign-off rather than faked.

### Sequencing

```mermaid
flowchart TB
  U1[U1 protocol, shared step conditions] --> U6
  U2[U2 compile rules, message fields] --> U6
  U3[U3 migration and store] --> U4[U4 job routes and REST reads]
  U3 --> U5[U5 retention and config]
  U7[U7 process runner] --> U6[U6 executor core]
  U8 --> U9
  U8[U8 parser and masker] --> U6
  U9[U9 spool, uploader, reporter] --> U6
  U6 --> U10[U10 script tasks]
  U6 --> U11[U11 checkout]
  U10 --> U12[U12 loop, signals, services]
  U11 --> U12
  U4 --> U13[U13 acceptance]
  U5 --> U13
  U12 --> U13
  U13 --> U14[U14 documentation]
```

Server units (U3-U5) and agent leaf units U7 and U8 can proceed in parallel after U1 and U2; U9 follows U8.

### System-Wide Impact

- **Agent operators:** stopping the service can now take up to 5 minutes while a step finishes; the systemd unit already allows it, and the Windows service reports progress.
- **Database:** `log_lines` becomes the largest table; retention bounds it. The server has no metrics registry yet, so `ci_log_lines_ingested_total` (docs/architecture.md) waits for the milestone that adds metrics.
- **Security:** pipeline code runs as the agent account and can read its credentials (R39). The job token is masked and never on a command line.
- **Shared code:** step conditions move to `internal/pipeline/expr` (KTD8); server jobs keep their behaviour.
- **Brand lint:** no executor identifier may use the tokens the brand lint bans; the logging prefix stays `##ci[`.

### Risks

| Risk | Mitigation |
|---|---|
| The Windows Job Object start sequence cannot be compiled or run in the Linux container | `GOOS=windows go vet` in every gate run; the R42 manual run exercises it on this host; a failed assignment fails the step loudly |
| A slow or flaky test from real processes and timers | Short timeouts set through options in tests; no sleeps longer than the behaviour needs; race run over the executor |
| `log_lines` insert load at 500 agents | One statement per batch; batches capped at 200 lines; measured in U13 with the 10,000-line criterion |
| Old git on an agent | Version check before the first git command, failing the step with the required version |
| A secret leaks through a path the masker does not see | Every agent-sent string, outputs included, goes through one masking function (KTD6), with a test per field |
| Migration 0005 is forward-only | An older server refuses to start after it; upgrade servers before agents, and agents retry `404` during the rolling upgrade (KTD2, KTD5) |
| Pipeline code acts as the agent, across projects that share an agent | Stated in security.md and agents.md (R39); projects that must not trust each other get separate pools |
| The server-side masking pass the docs promise does not exist until M11 | U14 rewrites those lines to say M11, and TD-03 keeps its server side open |

### Research That Shaped These Decisions

- Flow analysis of the requirements against the code: stop grace (KTD3), report order and bounds (KTD4), poison batches (KTD5, R46), escaped secrets and mask-before-cut (KTD6), the cancel ownership probe (AE19), retry effects (KTD7), checkout hygiene (KTD13), `OutputsDropped` clearing (KTD17).
- Repo patterns: the `complete` token predicate (`internal/server/store/dispatches.go`), the git env builder (`internal/server/gitprovider/mirror.go`), `stepCondition` in `internal/server/scheduler/server.go`, the unnest inserts in `internal/server/store/jobs.go`, the leader term in `internal/server/cli/serve.go`, the fake agent server in `internal/agent/run_test.go`, `startServe` and `gittest` for end-to-end tests.
- Go and Windows research: no Job Object field in Go's Windows `SysProcAttr` (golang/go#32404 open), so suspended start plus `NtResumeProcess` (KTD11); the PowerShell exit-code wrapper and the WSL `bash.exe` on `PATH`, both measured on this host (KTD12); `GIT_CONFIG_COUNT` since git 2.31 and `sparse-checkout --cone` behaviour (KTD13).

---

## Implementation Units

| U-ID | Title | Key files | Depends on |
|---|---|---|---|
| U1 | Protocol and shared step conditions | internal/protocol/protocol.go, internal/pipeline/expr/stepcond.go, internal/server/scheduler/server.go | none |
| U2 | Compile rules and job message fields | internal/pipeline/schema/decode.go, keys.go, internal/server/scheduler/message.go | none |
| U3 | Migration and store | migrations/0005_executor.sql, internal/server/store/{timeline,logs,runvars,agents,dispatches}.go | none |
| U4 | Job routes and REST reads | internal/server/api/{agentapi,jobroutes,logs,timeline,server}.go | U3 |
| U5 | Retention and config | internal/server/retention/, internal/server/config/config.go, internal/server/cli/serve.go | U3 |
| U6 | Executor core | internal/agent/executor/{executor,message,vars,control}.go | U1, U2, U7, U8, U9 |
| U7 | Process runner | internal/agent/executor/{proc,proc_other,proc_windows,lines}.go | none |
| U8 | Logging command parser and masker | internal/agent/executor/{logcmd,mask}.go | none |
| U9 | Spool, uploader and reporter | internal/agent/executor/{spool,report}.go, internal/agent/client.go | U8 |
| U10 | Script tasks | internal/agent/executor/{tasks,bash_windows}.go, internal/agent/capabilities.go | U6 |
| U11 | Checkout | internal/agent/executor/checkout.go | U6 |
| U12 | Loop, signals and services | internal/agent/run.go, internal/agent/cli/cli.go, internal/agent/service/ | U10, U11 |
| U13 | Acceptance | internal/server/cli/executor_e2e_test.go, bin/ (local only) | U4, U5, U12 |
| U14 | Documentation | docs/ | U13 |

### U1. Protocol and shared step conditions

**Goal:** the shared types and the one step-condition implementation that both sides use.

**Requirements:** R2, R7, R25, R29; KTD8, KTD17.

**Dependencies:** none.

**Files:**
- internal/protocol/protocol.go
- internal/pipeline/expr/stepcond.go, internal/pipeline/expr/stepcond_test.go
- internal/server/scheduler/server.go, internal/server/scheduler/server_test.go

**Approach:**
1. `protocol.Issue` gains `SourcePath` and `LineNumber`, both `omitempty`; add the timeline record, log batch and variable request types the routes share.
2. Remove `IssueOutputsDropped` from `ServerIssueCodes` (KTD17).
3. Move `stepCondition` and `stepStatus` into `expr` as an exported helper taking job status, failed flag and canceled flag; the scheduler's server jobs call it with failed = job status `Failed`.

**Patterns to follow:** `internal/server/scheduler/server.go` `stepCondition`; `conditionError` text in `internal/server/scheduler/context.go`.

**Test scenarios:**
- `succeeded()` is true for `Succeeded` and `SucceededWithIssues` and false once canceled.
- `failed()` is true when the failed flag is set even if the job is canceled.
- `succeededOrFailed()` is false once canceled; `always()` is always true; `canceled()` follows the flag.
- A status function with names is an error.
- `variables['X']` reads a variable case-insensitively; an unknown variable is falsy.
- Server-job step conditions behave as before (existing scheduler tests stay green).
- An `Issue` without the new fields marshals exactly as before.

**Verification:** scheduler and expr tests pass; no scheduler file still defines its own step status.

### U2. Compile rules and job message fields

**Goal:** reject checkout options the proxy cannot serve, cap retries, and send the workspace and read-only names to the agent.

**Requirements:** R17, R18, R34, R44; KTD10, KTD19; AE12.

**Dependencies:** none.

**Files:**
- internal/pipeline/schema/decode.go, internal/pipeline/schema/keys.go
- internal/server/compiler/testdata/negative/checkout-proxy/self/pipeline.yml and want.txt
- internal/server/compiler/testdata/negative/retry-count/self/pipeline.yml and want.txt
- internal/server/compiler/compiler_test.go
- internal/server/scheduler/message.go, internal/server/scheduler/message_test.go

**Approach:**
1. Move `fetchFilter` to `rejected`; add value checks for `fetchTags` and `submodules` in `b.checkout()` and the retry bound after the step decode (KTD19).
2. Add `job.workspace` and `readOnlyVariables` to the stored message, both `omitempty` (KTD10).

**Patterns to follow:** `timeouts()` in decode.go; the `job-timeouts` negative case; `TestStoredMessage`.

**Test scenarios:**
- Covers AE12. `fetchTags: true` is an error at the value; `fetchTags: false` compiles.
- `fetchFilter: tree:0` is "not supported" at the key.
- `submodules: true` and `submodules: recursive` are errors; `submodules: false` compiles.
- `retryCountOnTaskFailure: 11` is an error; `10` compiles.
- A job with `workspace: {clean: all}` sends `job.workspace.clean = all`; a job without it sends no `workspace` key.
- A `readonly: true` variable appears in `readOnlyVariables`; a message without one has no such key.
- Golden plans and existing examples still compile unchanged.

**Verification:** `TestNegative`, compiler and scheduler message tests pass.

### U3. Migration and store

**Goal:** the tables and store functions behind the job routes, the requeue cap, and NUL-safe writes.

**Requirements:** R28, R29, R30, R40, R43, R46; KTD2, KTD14, KTD15; AE11.

**Dependencies:** none.

**Files:**
- migrations/0005_executor.sql
- internal/server/store/timeline.go, timeline_test.go
- internal/server/store/logs.go, logs_test.go
- internal/server/store/runvars.go, runvars_test.go
- internal/server/store/agents.go, internal/server/store/dispatches.go, internal/server/store/dispatches_test.go

**Approach:**
1. Migration per KTD2, with the 0004 header style.
2. Store writes take dispatch id, agent id and token hash and fold the authorization into the statement (KTD14); 0 rows is `ErrNotFound`.
3. Reads: steps of a run grouped by dispatch; a page of log lines after a `(seq, line)` cursor.
4. `Heartbeat` gets the requeue cap (KTD15).
5. One NUL-replacing helper used by these writes and by `Complete`'s issues and outputs.

**Patterns to follow:** `CreateJobs` unnest insert; `Complete`'s predicate; `failWhere`; the `ON CONFLICT DO NOTHING` in `events.go`.

**Test scenarios:**
- Inserting lines 1-200, then resending 101-300, stores 300 lines once, in order.
- A write with the wrong token, another agent, a finished dispatch, or a dispatch not yet started changes nothing and returns `ErrNotFound`.
- A resent batch whose lines all exist returns success, not `ErrNotFound`.
- A `completed` record is not replaced by a later `running` record of the same `seq`, and that write still returns success; a later `completed` record replaces it.
- Two connections: a finish commits while a log write waits on the dispatch row; the write then returns `ErrNotFound` and stores nothing.
- `Token` then `TOKEN` set by the same step is one `run_variables` row; its `run_id` matches the dispatch.
- A variable name over 256 characters is a validation error, not a database error.
- A NUL inside a line or an issue message is stored as U+FFFD.
- A 100 KiB line is stored cut to 32 KiB.
- A batch that would take a dispatch past 1,000,000 stored lines is refused and stores nothing; `log_line_count` counts only inserted lines, so resends do not raise it.
- The 1,001st variable of a dispatch is refused.
- Covers AE11. A claim requeued 3 times is failed `AgentLost` on its fourth loss; a claim of a canceled run still ends `Canceled`; the requeue count rises by 1 per requeue.
- A started lost claim is still `AgentLost` with the existing message.
- Log pages return items in `(step, line)` order and a cursor that continues exactly after the last item.

**Verification:** store tests pass against PostgreSQL 16 with `CI_REQUIRE_DB=1`; `TestMigrate` sees no gap.

### U4. Job routes and REST reads

**Goal:** agents can report steps, logs and secret variables, and readers can see them.

**Requirements:** R28, R29, R30, R32, R46; KD on outputs; KTD14.

**Dependencies:** U3.

**Files:**
- internal/server/api/agentapi.go, internal/server/api/jobroutes.go, internal/server/api/jobroutes_test.go
- internal/server/api/logs.go, internal/server/api/logs_test.go
- internal/server/api/timeline.go, internal/server/api/timeline_test.go
- internal/server/api/server.go, internal/server/api/matrix_test.go, internal/server/api/agentapi_test.go

**Approach:**
1. Three agent-table rows; a shared parse of `{id}` and the job token header that every handler uses before its store call.
2. Validation limits and the secret-only rule per KTD14; sealing through `Options.Sealer` with purpose `runVariable.value`.
3. `GET /api/dispatches/{id}/logs` in the REST table with `project(...)`, the run's project checked with `inProject`.
4. Timeline adds `steps` per dispatch from one store read.

**Patterns to follow:** `complete` in agentapi.go; `pathRun` and `inProject`; `TestCompleteOutputs` fixture; `TestAgentCredentials` path list; `newEnvWith(t, Options{Sealer: …})`.

**Test scenarios:**
- A valid log batch returns 204 and the lines read back; the same batch again returns 204 with no duplicate.
- A batch over 1,000 lines, a `stepSeq` beyond the step count, `fromLine` 0, or a line number past 1,000,000 is `400`.
- A wrong or missing job token, or a finished dispatch, is `401 job_token_invalid` on all three routes.
- A user credential on the new agent paths is `401` (`TestAgentCredentials`).
- A non-secret entry on the variables route is `400`; a secret entry is stored sealed and opens with the right purpose.
- A record with 150 issues stores 100; a 10 KiB message is cut to 4 KiB.
- Logs read: a reader of the project gets pages with `nextCursor` until the end; a user without read on the project gets 404; an unknown dispatch and a dispatch without a run are 404 with the same body.
- The run timeline lists records under their dispatch; a `running` record of a finished dispatch shows `completed` with no result.
- The matrix test has rows for every new REST route.

**Verification:** api tests and the matrix test pass.

### U5. Retention and config

**Goal:** old log lines and sealed variables disappear on schedule.

**Requirements:** R31; KTD16.

**Dependencies:** U3.

**Files:**
- internal/server/retention/retention.go, internal/server/retention/retention_test.go
- internal/server/config/config.go, internal/server/config/config_test.go
- internal/server/cli/serve.go

**Approach:** a leader-term goroutine shaped like `watchdog.Run` (pass at start, then on its ticker), with the row-batched delete of KTD16; `0` disables it.

**Patterns to follow:** `watchdog.Run`, `cronrunner.Run`, the leader term in serve.go, `CI_GIT_POLL_WORKERS` loading.

**Test scenarios:**
- Lines of a dispatch finished 31 days ago are deleted; those of one finished 29 days ago and of a running dispatch stay.
- `run_variables` of a 31-day-old dispatch in a completed run are deleted; those of one in a still-running run stay.
- 25,000 old lines are deleted across several statements, and the dispatch is marked purged.
- A second pass right after the first deletes nothing and visits no purged dispatch.
- `CI_LOG_RETENTION_DAYS=0` deletes nothing; `-1` and `abc` are config errors; unset gives 30.

**Verification:** retention and config tests pass; serve starts and stops within its existing limit.

### U6. Executor core

**Goal:** the step loop that turns a job message into step records, a job result and outputs.

**Requirements:** R1-R8, R25, R33, R34, R36, R37, R44, R45; KTD1, KTD3, KTD4, KTD7, KTD9; AE2, AE3, AE5, AE6, AE13.

**Dependencies:** U1, U2, U7, U8, U9.

**Files:**
- internal/agent/executor/executor.go, executor_test.go
- internal/agent/executor/message.go
- internal/agent/executor/vars.go, vars_test.go
- internal/agent/executor/control.go, control_test.go

**Approach:**
1. Decode the full message; an unreadable one completes `Failed` with "the job message could not be read", never a crash.
2. Prepare folders (`_temp` emptied, `_tool`, workspace with `a/` and `TestResults/` recreated, `workspace.clean` applied) and variables (KTD9); empty `_temp` again when the job ends (R12).
3. For each step: condition (KTD8 helper), macros, env, running record, task handler through an interface, effects, completed record, secret variables.
4. Control per KTD3 and the state table; the job timeout counts from message receipt.
5. Final drain and outputs per KTD4 and R25.

**Execution note:** start with a fake task handler and fake reporter so the state table is proven before real processes exist.

**Patterns to follow:** the `Runner` contract in run.go; `ExpandMacros`; the fake server in run_test.go.

**Test scenarios:**
- Covers AE2. Step 2 fails, step 3 (default condition) is `Skipped`, step 4 (`failed()`) runs, job `Failed`.
- Covers AE3. A failing step with `continueOnError` gives `SucceededWithIssues` and later steps run.
- Covers AE5. A step timeout gives `Failed` with a timeout issue and no retry.
- Covers AE6. Two failures then success with 2 retries gives `Succeeded`, three marker lines, two warnings.
- Covers AE13. 70 KiB of outputs are dropped with an `OutputsDropped` warning.
- A variable set in step 1 is visible in step 2's macros and env, not in step 1.
- A retried step keeps only the last attempt's variables.
- A secret set makes the name sticky and removes an earlier output of that key.
- Setting a `readOnlyVariables` name or `Build.BuildNumber` warns and changes nothing; `System.Debug` can be set.
- An `isOutput` set in an unnamed step warns and sets a plain variable.
- An output whose value contains a `setsecret` value is sent in `complete.outputs` as `***`.
- Queue-time variables `BASH_ENV`, `HTTPS_PROXY` and `PYTHONWARNINGS` are not in a step's environment and each gives one warning; the same names in the step's `env:` are set.
- A script file a step wrote to `Agent.TempDirectory` is gone after the job.
- Cancel during step 2: step 2 `Canceled`, an `always()` step runs, a default step is `Skipped`, job `Canceled`.
- Cancel whose record post gets 401: no further step, no `complete`.
- Stop during step 2: step 2 finishes, later steps get no record, job `Failed` with the agent-stopped error.
- A cancel budget that runs out kills the cancel-time step and the job is still `Canceled`.
- `Agent.JobStatus` is `Canceled` after a cancel; `failed()` stays true after an earlier failure.
- An unreadable message gives `Failed` with the read error.

**Verification:** executor tests pass under `-race`.

### U7. Process runner

**Goal:** start a step process whose whole tree can be stopped, and read its output line by line.

**Requirements:** R33, R35; KTD11; AE7.

**Dependencies:** none.

**Files:**
- internal/agent/executor/proc.go, proc_test.go
- internal/agent/executor/proc_other.go
- internal/agent/executor/proc_windows.go
- internal/agent/executor/lines.go, lines_test.go

**Approach:**
1. One start function that takes the command, folder and environment and returns a handle with wait and stop.
2. Platform files per KTD11; the Windows file uses `golang.org/x/sys/windows` and the ntdll resume.
3. A line splitter writer per pipe: cuts at 32 KiB plus the longest secret (KTD6), drops a trailing `\r`, never stops reading.

**Patterns to follow:** `cmd.WaitDelay` in `internal/server/gitprovider/mirror.go`; `acl_other.go` / `acl_windows.go` build tags.

**Test scenarios:**
- Covers AE7. A shell that starts `sleep 300 &` and then sleeps is stopped: both processes are gone within 6 s.
- A process that ignores SIGTERM is gone after SIGKILL at 5 s.
- A background child that keeps stdout open does not hang its step, survives into the next step, and is gone after the job ends.
- A 1 MiB line without a newline is cut, and the next line still arrives.
- `\r\n` endings produce clean lines.
- The exit code of a failing process is reported.

**Verification:** process tests pass under `-race` on Linux; `GOOS=windows go vet ./internal/agent/...` is clean.

### U8. Logging command parser and masker

**Goal:** turn `##ci` lines into effects and keep every secret out of what leaves the agent.

**Requirements:** R19-R24, R26, R43; KTD6; AE4, AE14, AE18.

**Dependencies:** none.

**Files:**
- internal/agent/executor/logcmd.go, logcmd_test.go
- internal/agent/executor/mask.go, mask_test.go

**Approach:**
1. Parse `##ci[area.action k=v;k=v]message` and `##[name]message` after leading whitespace; names case-insensitive; escapes per docs/logging-commands.md.
2. Return a typed command or "malformed", leaving effect application to the executor.
3. The masker per KTD6.

**Patterns to follow:** docs/logging-commands.md syntax and escape table.

**Test scenarios:**
- `##CI[Task.SetVariable Variable=x]1` parses as `task.setvariable` with `variable=x`.
- `  ##ci[task.logissue type=error;sourcepath=a.ps1;linenumber=11]bad` gives an error issue with path and line.
- `%3B`, `%0D`, `%0A`, `%5D`, `%25` decode in values and message.
- Covers AE14. `build.addbuildtag` is "not supported yet"; `nope.nope` and `##ci[task.setvariable` without `]` are malformed.
- `task.complete result=Canceled` is malformed; no `result` means `Succeeded`.
- Covers AE4. A secret, its base64 and its URL-encoded forms are masked.
- Covers AE18. The escaped form on the setter line is masked.
- A secret spanning the 32 KiB cut is masked before the cut.
- A multi-line secret masks each line; a blank line of it masks nothing.
- `##[debug]` is dropped unless `System.Debug` is `true`.

**Verification:** parser and masker tests pass.

### U9. Spool, uploader and reporter

**Goal:** every line reaches the server once and in order, and step records and secret variables follow it.

**Requirements:** R27, R29, R30, R32, R43, R46; KTD4, KTD5; AE9, AE10, AE16.

**Dependencies:** U8.

**Files:**
- internal/agent/executor/spool.go, spool_test.go
- internal/agent/executor/report.go, report_test.go
- internal/agent/client.go, internal/agent/client_test.go

**Approach:**
1. Client methods `Timeline`, `Logs` and `Variables` on the existing `do`, with HTML escaping off for log bodies.
2. Spool writer and tailing uploader per KTD5; the 1,000,000-line cap with its marker (R43).
3. Reporter keeps unsent records per `seq` (latest wins) and sends them with the next post.
4. A `401` from any post triggers kill; the other answers follow KTD5; timeline and variables posts follow KTD14's agent-side limits and splitting.

**Patterns to follow:** `Complete` in client.go; `Backoff` in run.go; the fake server in run_test.go.

**Test scenarios:**
- Covers AE9. A fake server down for 30 s while 1,000 lines are written receives all 1,000 once, in order, numbered 1-1,000.
- A resend after a timeout sends the same `fromLine`.
- Covers AE16. A NUL and 600 KiB of `<tag>` lines are sent in batches under 1 MiB and none is dropped.
- Covers AE10. A `401` on a log post closes the kill signal.
- A `400` on one batch drops it, adds a warning and lets later batches through.
- A `404` or `429` on a batch is retried, not dropped.
- After 999,999 lines the marker is sent as line 1,000,000 with one warning, and no later line is sent.
- A step with 500 issues of 32 KiB still stores its completed record: the agent keeps the first 100, cuts each to 4 KiB, and splits posts so every body stays under 768 KiB.
- A partial JSON line at the end of the spool is not sent until complete.
- Records sent while the server is down are posted later with their latest state.

**Verification:** spool and report tests pass under `-race`.

### U10. Script tasks

**Goal:** the four script tasks run as their docs state on both OSes.

**Requirements:** R9-R12; KTD12; AE15.

**Dependencies:** U6.

**Files:**
- internal/agent/executor/tasks.go, tasks_test.go
- internal/agent/executor/bash_windows.go, bash_other.go
- internal/agent/capabilities.go, internal/agent/capabilities_test.go

**Approach:**
1. One handler per task: inputs to a temporary script file and an argument list, per docs/tasks/ and KTD12.
2. `failOnStderr` marks the attempt; `workingDirectory` defaults as each doc states.
3. The capability scan reports `bash` from the same resolver.
4. An unknown task or version fails with its name (R10).

**Patterns to follow:** docs/tasks/CommandLine.md, BashScript.md, PowerShellScript.md, PythonRun.md command lines.

**Test scenarios:**
- `CommandLine@1` runs a multi-line script with `bash -e`, stops at the first failing line, and reports its exit code.
- `BashScript@1` inline uses `pipefail`: `false | true` fails.
- `BashScript@1` file mode without the exec bit warns and runs through `bash`.
- `failOnStderr: true` fails a step that writes to stderr and exits 0.
- `PythonRun@1` with no interpreter found fails with "No interpreter found" (skipped when Python is absent, run when present).
- `PowerShellScript@1` is tested only when `pwsh` exists; otherwise its command line is checked.
- `workingDirectory` defaults to `Build.SourcesDirectory`, and to `System.DefaultWorkingDirectory` for `PythonRun@1`.
- `Unknown@1` fails with its name.
- The Windows `CommandLine@1` command line for a temp path such as `C:\w\_temp\a b.cmd` is exactly `cmd.exe /D /E:ON /V:OFF /S /C "CALL "C:\w\_temp\a b.cmd""` (a pure string test that runs on Linux).
- On Windows (by `GOOS=windows` vet and the R42 run): the bash resolver prefers Git for Windows over `System32\bash.exe`.

**Verification:** task tests pass on Linux; Windows files vet clean.

### U11. Checkout

**Goal:** check out the pinned commit through the proxy into the right folder, again and again.

**Requirements:** R13-R17; KTD13; AE17.

**Dependencies:** U6.

**Files:**
- internal/agent/executor/checkout.go, checkout_test.go

**Approach:**
1. Folder rules: `s/` for one checkout, `s/<alias>` for several distinct aliases, `path` resolved under `Pipeline.Workspace`; refuse absolute and volume paths, `..` escapes, `.`, `a`, `b`, `TestResults`, and a path inside another checkout of the job; `workspaceRepo: true` sets `System.DefaultWorkingDirectory`.
2. A fork run's alias the run did not pin fails with "repository <alias> is not available to this run".
3. The sequence of KTD13, with the git version check first.

**Patterns to follow:** the env builder in `internal/server/gitprovider/mirror.go`; `gittest.New` for a real authenticated git host.

**Test scenarios:**
- A checkout of a `gittest` repository with the required Authorization header lands the pinned SHA in `s/`.
- The token never appears in the step's log or in a process argument list.
- A pipeline variable `GIT_CONFIG_COUNT` does not reach checkout's git.
- A `post-checkout` hook planted in `.git/hooks` by an earlier run does not run.
- A git older than 2.35 (simulated through the version probe) fails only a step that sets a sparse key; a git older than 2.31 fails every checkout with the required version.
- `fetchDepth` unset gives a one-commit history; `fetchDepth: 0` after a shallow run gives the full history.
- `clean: true` removes an untracked file; `clean: false` keeps it.
- Covers AE17. A `persistCredentials: true` run followed by a normal run both succeed.
- A stale `.git/index.lock` does not fail the next checkout.
- `path: ../x` and `path: a` fail the step.
- Two aliases go to `s/<alias>`; one goes to `s/`.
- `sparseCheckoutDirectories: src` leaves only `src` and root files.

**Verification:** checkout tests pass with git in the container.

### U12. Loop, signals and services

**Goal:** the agent runs the executor for real and stops cleanly.

**Requirements:** R1, R32, R36-R38, R45; KTD3, KTD4, KTD18; AE8, AE19, AE20.

**Dependencies:** U10, U11.

**Files:**
- internal/agent/run.go, internal/agent/run_test.go
- internal/agent/cli/cli.go, internal/agent/cli/cli_test.go
- internal/agent/service/service_windows.go
- internal/agent/config.go
- deploy/ci-agent.service (comment only if the numbers change)

**Approach:**
1. The `Runner` contract gains the control handle; `Placeholder` and its shortcut go (TD-37 resolved).
2. `beat()` closes `cancel` for the current dispatch; the heartbeat runs on its own context (KTD18).
3. `run()` follows KTD4 for `complete`; a stop before the start heartbeat completes `Failed` (R45).
4. The CLI passes `Work` to the executor and owns the signal channel; the Windows service sends StopPending checkpoints and maps `Shutdown` to kill.
5. Agent start empties `_temp` and `_spool`.

**Patterns to follow:** the existing Loop tests and fake server.

**Test scenarios:**
- A heartbeat listing the current dispatch closes the job's cancel signal.
- Covers AE19. A cancel whose record post gets 401 ends the job with no `always()` step and no `complete`.
- Covers AE8. One stop during step 2 of 4 reports `Failed` with the agent-stopped error after step 2 ends, and the loop then exits.
- Covers AE20. A step longer than the grace (shortened in tests) is killed and the job still reports `Failed`, before the stop's fixed deadline.
- With a slow server, `complete` is sent when 15 s remain before the stop deadline, with the lines-not-uploaded warning.
- A second stop kills the step at once and sends one bounded `complete`.
- A stop before the start heartbeat reports `Failed` with "the agent stopped before the job started".
- `complete` keeps retrying through a 2-minute server outage when no stop arrived.
- Heartbeats continue while a stopping agent reports.

**Verification:** agent tests pass under `-race`; `GOOS=windows go vet` is clean.

### U13. Acceptance

**Goal:** prove the hello-world pipeline end to end on both agents.

**Requirements:** R41, R42; Success Criteria; AE1, AE15.

**Dependencies:** U4, U5, U12.

**Files:**
- internal/server/cli/executor_e2e_test.go
- bin/agent-win/ (local, gitignored: agent config, work folder, run notes)

**Approach:**
1. Linux: `startServe` plus a `gittest` repository holding examples/hello-world/pipeline.yml, pool `linux-docker-builds`, an in-process `agent.Loop` with the executor; assert run result, step records, log text and the `greeting` line.
2. Throughput: a step printing 10,000 lines finishes within 2 s of the bare script.
3. Windows: build `bin/ci-agent-windows-amd64.exe` with `make cross`; run the server, database and a local TLS git host holding the hello-world pipeline in Docker as AS8 states; configure the agent with `CI_AGENT_CONFIG_DIR` and `--work` under `bin/agent-win/`; run hello-world and a cancel of a `ping` step; record the outcome in the U14 docs and the final report.

**Execution note:** the Windows run is manual on this host; capture the run id, results and any deviation.

**Test scenarios:**
- Covers AE1. Hello-world on Linux succeeds with four step records and `greeting is hello` in step 4's log.
- The `Agent.Name`, branch and SHA macros in step 2 are expanded in its log.
- The 10,000-line step meets the 2 s criterion.
- Covers AE15. Manual: hello-world on the Windows agent succeeds with the bash step under Git Bash; a canceled `CommandLine@1` step leaves no `ping` process.

**Verification:** the Linux test passes in the full suite; the Windows run is recorded.

### U14. Documentation

**Goal:** the docs describe what M8 built and close its TBDs.

**Requirements:** R39 and every R the docs mention; TD-37 and TD-03 (agent side).

**Dependencies:** U13.

**Files:**
- docs/api/agent-protocol.md (timeline status values, line numbers from 1, variables carry secrets only, `job.workspace`, `readOnlyVariables`, cancel behaviour, the open TBDs)
- docs/logging-commands.md (case rules, unknown commands, `task.complete`, debug and formatting rules, masking of escaped forms)
- docs/tasks/BashScript.md, PowerShellScript.md, CommandLine.md, PythonRun.md (Windows bash detection, PowerShell wrapper)
- docs/yaml-reference.md (checkout defaults and compile errors, `s/<alias>`, retry maximum 10)
- docs/variables.md (temp and tools folders, env mapping, masking from the setter line)
- docs/expressions.md (`failed()` after cancel)
- docs/agents.md (running jobs, stop grace, step account, folders, `setsid` limit, job-scoped cleanup of background processes, git 2.31 minimum and 2.35 for sparse checkout, fork runs on their own pool)
- docs/configuration.md (`CI_LOG_RETENTION_DAYS` default 30, folder locations)
- docs/security.md (R39, token and agent secret masking, no token on command lines, variables the agent does not map; `strings.Replacer` instead of "Aho-Corasick", masking "from the setter line on"; the server's second pass marked M11)
- docs/api/agent-protocol.md, docs/variables.md and docs/rbac.md lines that promise a server-side scrub: marked M11, with TD-03's server side left open
- docs/api/rest.md and docs/rbac.md (logs route, timeline steps, retention note)
- docs/architecture.md, docs/roadmap.md (M8 done), docs/tech-debt.md (TD-37 and TD-03 agent side resolved; TD-54 submodules, TD-55 Linux `setsid` escape), README.md, docs/adr/0016 status line

**Approach:** edit each page where its TBD or rule changed; keep the brand-lint rules; mark ADR 0016 implemented.

**Test expectation:** none -- documentation; the brand, SPDX and link lints in the test suite cover it.

**Verification:** lint tests pass; no M8 TBD named in the plan remains in the docs.

---

## Verification Contract

| Gate | Command (through `MSYS_NO_PATHCONV=1 scripts/dev.sh`) | Proves |
|---|---|---|
| Format | `gofmt -l .` prints nothing | formatting |
| Modules | `go mod tidy -diff` prints nothing | no new dependency |
| Lint and cross | `make lint cross` | vet, staticcheck, both agent binaries build |
| Windows vet | `env GOOS=windows go vet ./...` | Job Object, service and resolver code compile |
| Tests | `go test ./...` with `CI_REQUIRE_DB=1` (set by dev.sh with `pipelines-testdb`) | every unit's scenarios, brand and SPDX lint |
| Race | `go test -race ./internal/agent/... ./internal/server/api/... ./internal/server/store/... ./internal/server/scheduler/... ./internal/server/retention/... ./internal/server/cli/...` | no data races in the new concurrency |
| Server image | `docker build -f deploy/server.Dockerfile .` and `version` | the server still ships |
| Windows acceptance | manual run of U13 step 3 on this host | R42, AE15 |

## Definition of Done

- Every unit's test scenarios exist and pass; every gate above is green.
- AE1-AE20 are covered as each unit states; AE15 has a recorded manual run.
- `agent.Placeholder` and TD-37 are gone; TD-54 and TD-55 rows exist with their `shortcut:` comments.
- ADR 0016 is marked implemented, and the docs listed in U14 carry no M8 TBD.
- No abandoned experiment code, debug output or unused helper is left in the diff.
- Nothing is committed (user-directed); data folders created for the Windows run live only under `bin/`.
