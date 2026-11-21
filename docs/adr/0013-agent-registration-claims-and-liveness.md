# ADR 0013: Agents register with scoped tokens, claim work by matching first, and are declared lost by one leader

> Status: implemented in milestone M5 (`migrations/0002_agents.sql`, `internal/protocol`,
> `internal/server/api`, `internal/server/dispatcher`, `internal/server/leader`,
> `internal/server/watchdog`, `internal/server/store`, `internal/agent`).

This record explains how an agent joins the server, proves who it is, is woken when work arrives, takes exactly one job, and is declared lost when it goes silent. It is for anyone changing the agent protocol, the dispatcher, the watchdog or the scheduler that will fill the queue. The protocol is in [api/agent-protocol.md](../api/agent-protocol.md); the operator view is in [agents.md](../agents.md).

**Status:** Accepted (2026-10-21)

## Context

- Agents only make outbound HTTPS calls and long-poll for work ([ADR 0001](0001-pull-model-long-poll.md)). ADR 0001 left open how a held poll wakes up when work is queued.
- The server runs as several replicas; claims happen on every replica and the watchdog on one leader ([ADR 0006](0006-scheduler-leader-skip-locked.md)). ADR 0006 left open what the watchdog does after an outage (TD-01).
- Target scale: about 500 agents, about 200 concurrent dispatches ([architecture.md](../architecture.md#3-non-functional-requirements-and-assumptions)).
- A job may demand capabilities (`docker`, `Agent.OS -equals Linux`) and a deployment dispatch may be pinned to one agent. An agent that can run a job must not be starved by another agent that cannot.
- Environments are unique only inside a project, but an agent names its environment on the command line.
- Machines register unattended from cloud-init or user-data, so the registration secret sits on the machine for a while; a fleet may register hundreds of agents with one token.
- Go dependencies for this work: the standard library, `pgx/v5` and `golang.org/x/sys` (Windows services).

## Decision

**Identity**

- A registration token is `mz_` plus 43 base64url characters (32 random bytes); the server keeps its SHA-256. It names its allowed pools (at least one), its allowed environments as `project/environment` (possibly none), whether it may create a missing listed pool, whether its agents start disabled, an expiry at most 365 days away, and an optional use limit. Registration locks the token row, so the use limit holds under concurrent registrations.
- An agent registers once with the token and gets its own secret: `mzs_` plus 43 base64url characters, stored as SHA-256. Every later call carries `Authorization: Bearer mzs_…`. The user API accepts only `mzt_` tokens and sessions; the agent API accepts only `mzs_` secrets, so neither credential works on the other side.
- An agent name is unique in its pool, ignoring case. Registering an existing name re-registers that agent: same id, new secret, old secret refused at once, environment memberships replaced by the requested ones, reported capabilities replaced and user capabilities kept. Re-registration never enables an agent an admin disabled, and a token that holds new agents disables it again. A dispatch it was running fails with `AgentLost`, because the old process can no longer complete it. The row is audited as `agent.reregister` with the token's id and name and the client address.
- An environment requested by its bare name is resolved among the token's environments; it must match exactly one. A qualified `project/environment` must be listed as such.
- A claim issues a job token, `mzj_` plus 43 characters, stored as SHA-256 on the dispatch. It is accepted only for that dispatch, by the agent that claimed it, while the dispatch is running.

**Claiming**

- A poll first reads up to 100 queued dispatches of the agent's pool that are unpinned or pinned to it, without locks. It then matches their demands in Go against the agent's capabilities (a user capability replaces a system one of the same name; operators: exists, `-equals` ignoring case). Finally it claims the oldest match in one transaction with `FOR UPDATE SKIP LOCKED` and an update to `running`. That transaction first locks the agent row `FOR SHARE`; the agent must still hold the same secret and be enabled and online, so a disable, delete, re-registration or offline mark that committed during the poll wins. A unique index allows one running dispatch per agent.
- Matching before locking means an agent never holds rows it cannot run. `SKIP LOCKED` on the final pick means two agents racing for one dispatch never block and never both win.
- A held poll keeps no database connection. It subscribes to its pool before its first attempt, then waits up to 30 s for a wake-up.
- An insert or requeue of a dispatch fires `pg_notify('mz_dispatch', pool_id)` from a trigger, so every writer notifies without remembering to. Each replica holds one `LISTEN` connection and wakes every poll waiting on that pool. After the listener reconnects it wakes every poll, because notifications sent while it was disconnected are lost.
- A dispatch is started once a heartbeat naming it is accepted, or when it is completed. The agent runs nothing on a claim before such a heartbeat is accepted. A heartbeat naming a dispatch that no longer runs on the agent lists it in `cancel`, and the agent drops it unrun.
- When a heartbeat does not name a dispatch the agent claimed more than 30 s earlier and never started, the claim response was lost; the dispatch goes back to the queue, still pinned if it was pinned. A heartbeat that does not name a dispatch started more than 30 s earlier fails it with `AgentLost` instead, so no work runs twice.
- A disabled agent is never offered work, and its heartbeat answers `drain: true`. A claim also needs the agent online, so an agent gets no work before its first heartbeat.
- `complete` needs the agent's secret and the dispatch's job token, and is accepted once. A refused secret answers `401 unauthorized`, after which the agent exits; a refused job token answers `401 job_token_invalid`, after which the agent drops the job.

**Liveness**

- The agent heartbeats every 10 s. The heartbeat sets `online` and the time in one statement.
- One replica holds `pg_try_advisory_lock(1)` on a dedicated connection and runs the watchdog every 15 s. A failed ping of that connection ends its leadership; another replica retries every 5 s. The leader session sets `idle_session_timeout = '15s'` and pings every 5 s, so PostgreSQL also ends the session of a leader whose host died, and the lock moves within about 20 s.
- The watchdog marks an agent offline when its last heartbeat is older than `MZ_HEARTBEAT_TIMEOUT` (45 s) and fails its running dispatch with `AgentLost`. It fails queued dispatches pinned to an agent offline for 5 minutes, flags dispatches past their timeout for cancel, and fails those still running after their cancel grace.
- **Grace:** after any gap in its passes (its first pass, a new leader, or no successful pass for more than two ticks) the watchdog marks nobody offline until it has run without a gap for one heartbeat timeout. Agents that kept running through a server or database outage then get time to report. This closes TD-01.
- Every watchdog statement compares with the database clock and is idempotent, so a new leader can repeat a pass safely.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Lock candidates with `SKIP LOCKED` first, then match demands | Low | An agent holds rows it cannot run, and an agent that could run them skips them until its next wake-up. |
| Demand matching in SQL | Medium | The demand syntax would live in SQL and Go (for tests and the compiler); harder to extend. |
| Each held poll re-queries every few seconds | Low | About 100 queries/s at 500 idle agents, and pickup latency equals the interval. |
| Wake-ups only inside one replica | Low | An agent polling replica A would not hear about work queued by replica B. |
| Wake one waiter per notification | Medium | A pinned dispatch or a demand may suit only one specific waiter; picking the right one needs the matching logic in the hub. |
| Grace only after a leader starts | Low | A database outage that the leader's session survives would still mark the whole fleet offline. |
| Refuse re-registration while the agent is online | Low | The rotation runbook stops the service and reconfigures within seconds, while the agent still looks online. |
| Fail a lost claim instead of requeueing it | Low | The job never started; failing it would halt a rolling deployment for a network blip. |
| Environment names unique across projects | Low | Contradicts the per-project environment model and the pipeline YAML that names environments inside a project. |

## Consequences

**Positive**

- Pickup of new work takes one notification round trip on every replica, with no polling load.
- A dispatch is never claimed twice, and claims on different replicas never wait for each other.
- An outage no longer marks the whole fleet offline or halts every rolling deployment.
- A leaked agent secret cannot call the user API, and a leaked user token cannot impersonate an agent.

**Negative**

- Each replica keeps two connections outside the pool (listener and leader attempt); a transaction-pooling proxy breaks both.
- A pool with more than 100 queued dispatches the agent cannot run can delay a matching one behind them until older ones clear ([TD-38](../tech-debt.md#register)).
- Every waiter in a pool reads candidates on each notification for that pool ([TD-39](../tech-debt.md#register)).
- Offline detection is delayed by up to one heartbeat timeout after any watchdog gap.
- A partition that cuts every agent off from every replica, while the watchdog runs normally, still marks the whole fleet offline ([TD-40](../tech-debt.md#register)).
- Whoever holds a token for a pool can take over an existing agent name in it; this is audited as `agent.reregister`, and hold-until-enabled tokens disable the agent again.

## Revisit when

- More than about 100 idle agents wait in one pool; wake a bounded set of waiters per notification.
- Instant cancel or dispatch is needed; a push channel replaces long-poll (TD-25).
- Agents run several jobs at once (TD-19).
