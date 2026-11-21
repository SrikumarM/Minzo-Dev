# ADR 0016: The agent runs each step in a killable process tree, spools every masked line to disk, and reports through job-token routes

> Status: accepted; implemented in milestone M8 (`migrations/0005_executor.sql`,
> `internal/agent/executor`, `internal/agent`, `internal/agent/service`, `internal/server/api`,
> `internal/server/store`, `internal/server/retention`, `internal/server/scheduler`).

This record explains how an agent runs a claimed job and how its results reach the server: how a step is started and stopped, how output becomes stored log lines, how step state and runtime variables are reported, and what the server stores. It is for anyone changing the executor, the logging commands, or the agent API job routes. The wire format is in [api/agent-protocol.md](../api/agent-protocol.md); the commands are in [logging-commands.md](../logging-commands.md); the claim and liveness rules are [ADR 0013](0013-agent-registration-claims-and-liveness.md); checkout through the proxy is [ADR 0002](0002-git-creds-job-token-proxy.md).

**Status:** Accepted (2026-10-22)

## Context

- Since M5 an agent claims a job, but a placeholder fails it at once (TD-37). Since M7 the scheduler sends complete job messages: steps, variables, repositories pinned to the git proxy.
- The agent API has four routes. The protocol designs three more for step records, log batches and runtime variables, and `complete` revokes the job token, so every report must land before it.
- A step may print without limit, start background children, ignore signals, or run for hours. The server may be unreachable for a while. The service may be stopped mid-job.
- Agents run on Linux (systemd, user `minzo-client`) and Windows (service, LocalSystem). Tests run in a Linux container.
- Secrets must not leave the agent unmasked, and a value marked secret at runtime is masked from that line on ([security.md](../security.md)).
- Scale: about 500 agents, one job each. Go dependencies: the standard library, `pgx/v5` and `golang.org/x/sys`.

## Decision

**Job control**

- One control object per job carries three one-way signals: `cancel`, `stop` and `kill`. A heartbeat that lists the running dispatch in `cancel`, and the job's own timeout, close `cancel`. The first stop signal closes `stop`. A second stop signal, a Windows `Shutdown` control, and a `401 job_token_invalid` answer on any job route close `kill`.
- `cancel` kills the current step and runs only the remaining steps whose condition holds with `canceled()` true, within `cancelTimeoutInMinutes`; the job completes `Canceled`. `stop` lets the current step finish, runs nothing more, and completes `Failed` with an "agent stopped" error. `kill` ends the tree at once; after a `401` nothing more is sent.
- The executor runs under a context the stop signal does not cancel. The final flush and `complete` have their own deadline, so a stopped agent still reports a finished job instead of leaving it to fail as `AgentLost`. The heartbeat keeps running until that report.

**Process tree**

- On Linux every step process starts in its own process group. A stop sends SIGTERM to the group and SIGKILL 5 s later. The agent signals the group itself rather than through a context-bound command, whose pipe wait would kill the main process before the 5 s grace.
- On Windows every step process starts suspended, is assigned to a Job Object with kill-on-close, and is then resumed, so no child can start outside the job. A stop terminates the job.
- When a step's main process exits, the agent reads its output into the log for 2 s more and then ends the step, so a background child cannot keep the step open. The agent keeps reading the pipes and discards the rest until the job ends, so a child that still writes is not killed by a closed pipe. The child itself lives on, so a service started in one step serves later ones; every step's group or job is killed at job end and on cancel, stop and kill.
- Steps run as the agent's own account. Pipeline code can therefore read the agent's credentials and act as the agent; [security.md](../security.md) states this.

**Output path**

- Both pipes of a step feed one line reader. Each line goes through the `##mz` parser, then the masker, then to a spool file `<work>/_spool/<dispatchId>.jsonl`, in that order. A secret set by a command is added to the masker before its own line is masked.
- Command effects that change variables are buffered and applied after the step, so a step never sees its own changes.
- An uploader goroutine tails the spool and posts one step's lines at a time: up to 200 lines or about 768 KiB of JSON, sent when full, 1 s after the first unsent line, or at step end. A post that fails on the network or with `5xx`, `404`, `405`, `408` or `429` is retried with back-off from the same line number; any other `4xx` but `401` is dropped with one job warning, because the same body would get the same answer. After line 1,000,000 of a dispatch the agent sends one marker line and nothing more. The server keeps the first copy of each `(dispatch, step, line)`, so a resend creates nothing.
- Every line is spooled, not only the backlog of an outage. One path covers the normal and the outage case, order is the file's order, and memory stays flat.

**Reports**

- Step records go to `POST /dispatches/{id}/timeline` when a step starts and when it ends, keyed by `seq`; a resend replaces the record.
- Secret variables a step sets go to `POST /dispatches/{id}/variables` after the step. Non-secret output variables go only in `complete.outputs`, so each value has one source.
- Before `complete`, the agent flushes the spool, the records and the variables.

**Checkout**

- The agent fetches the pinned commit through the proxy with the job token, passed to `git` in `GIT_CONFIG_*` environment variables rather than on the command line, and masks the token in the log.
- `fetchTags: true`, any `fetchFilter`, and `submodules` other than `false` are compile errors, because the proxy serves only the pinned commit.

**Server**

- New tables: `timeline` (step records, key dispatch and seq), `log_lines` (key dispatch, step and line), and `run_variables` (secret values sealed with `MZ_MASTER_KEY`). `dispatches` gains a `requeues` count.
- The three job routes share one gate: a running dispatch of the calling agent whose job token matches, else `401 job_token_invalid`. Each write is one statement whose first part locks that dispatch row (`FOR NO KEY UPDATE`, since the log write also raises the dispatch's line count), so a `complete` that commits first leaves the write nothing to store.
- `GET /api/dispatches/{id}/logs` returns stored lines in pages to readers of the run's project. `GET /api/runs/{id}/timeline` adds each dispatch's step records.
- The leader deletes the log lines of dispatches that finished more than `MZ_LOG_RETENTION_DAYS` ago, once a day.
- A claim that was requeued 3 times without starting fails `AgentLost` on its next loss, so a job message that crashes agents stops cycling through the pool.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Lines in memory, spilled to disk only while posts fail | Medium | Two paths and a hand-over between them where order can break. The spool file is one path. |
| Upload each line as it comes | Low | One request per line; a chatty step floods the API. |
| Kill a step's leftover processes when the step ends | Low | Breaks the common start-a-service-then-use-it pattern; the pipe wait already keeps a step from hanging. |
| Steps as a separate low-privilege user | High | A second account, credential and ACL scheme on each OS, while pipeline code still owns the workspace the agent trusts. |
| Assign the Windows child to the Job Object after a normal start | Low | A child can start a grandchild before the assignment and escape the kill. |
| CTRL_BREAK as a graceful stop on Windows | Medium | A service has no console to send it to. |
| Non-secret outputs also through the variables route | Low | Two sources for one value can disagree. |
| Job token on the `git` command line | Low | Visible in process listings. |
| Step records as a JSON column on `dispatches` | Low | Every record rewrites a growing value; a keyed row is replaced alone. |
| Count requeues from events | Medium | One column in the existing heartbeat statement does it. |

## Consequences

**Positive**

- A stopped or canceled job leaves no process behind on either OS, and its result still reaches the server.
- No log line is lost while the agent runs, however long the server is away, and resends never duplicate a line.
- Secrets set at runtime are masked from their own line on, in log lines and issue messages alike.
- A job message that crashes agents fails after a bounded number of claims.

**Negative**

- `log_lines` becomes the largest table; retention keeps it bounded, and object storage is the next step ([architecture.md](../architecture.md)).
- Every line costs a disk write on the agent.
- Pipeline code can act as the agent.
- Windows steps get no graceful stop signal.
- Tags, fetch filters and submodules cannot be checked out.

## Revisit when

- `log_lines` passes its storage budget: move logs to compressed chunks in object storage.
- The web UI streams live logs (M14): the logs route needs a fan-out to listeners.
- The server scrubs lines before insert (M11): the logs route needs the run's masker.
- Submodules are needed: the server must pin each submodule commit and the proxy must serve it.
- An agent runs more than one job at a time: control and spool are per dispatch already; the loop is not.
