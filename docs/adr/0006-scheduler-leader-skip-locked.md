# ADR 0006: Single scheduler leader through an advisory lock; claims through SKIP LOCKED

> Status: the leader lock, the watchdog and the claim are implemented in milestone M5
> (`internal/server/leader`, `internal/server/watchdog`, `internal/server/dispatcher`). The cron
> runner is implemented in M6 (`internal/server/cronrunner`), and the scheduler and server tasks
> in M7 (`internal/server/scheduler`, `internal/server/servertasks`; ADR 0015). Checks run in the
> scheduler since M10 (ADR 0018).

This record explains how several `ci-server` replicas share work without double scheduling or
double claiming. It is for anyone working on the scheduler, dispatcher, watchdog or deployment
topology.

**Status:** Accepted (2026-10-20)

## Context

- The server must run as several replicas for availability.
- Scheduling (stage DAG, checks, rolling batches, hooks) is stateful. Two replicas scheduling the
  same run could create duplicate dispatches or skip the rolling halt rule.
- Claiming work happens on every agent poll and must be fast and safe under concurrency.
- PostgreSQL is already the only stateful dependency.

## Decision

- **Leader:** each replica tries `pg_try_advisory_lock(1)`. The holder runs the scheduler, checks,
  watchdog (every 15 s), server tasks and cron runner. Others retry periodically.
- **Wake-up:** the leader reacts to `LISTEN/NOTIFY` events and also ticks every 2 s.
- **Claims:** any replica answers `GET /jobs/next`. It selects a queued dispatch for the agent's
  pool (and for pinned dispatches, the agent itself) with `FOR UPDATE SKIP LOCKED` and updates
  it in the same transaction.
- All scheduler state lives in the database; a new leader resumes with no hand-over.

## Alternatives considered

| Alternative | Why rejected |
|---|---|
| Every replica schedules, with row locks per run | Lock contention and subtle ordering bugs across stages and batches. |
| External coordinator (etcd, Consul, ZooKeeper) | Another system to run and secure. |
| Message broker for dispatches | Two sources of truth (broker and DB); claim and state change no longer atomic. |
| Single replica only | No failover. |

## Consequences

**Positive**

- Safe with N replicas; no duplicate scheduling.
- Claims never block each other and never double-claim.
- No extra infrastructure.

**Negative**

- Scheduling throughput is bounded by one process.
- Failover gap: the lock frees only when the old leader's database session ends.
- The advisory lock is a session lock. The leader must hold it on a dedicated connection; a
  transaction-pooling connection pooler breaks it (and `LISTEN`).
- Every scheduler step must be idempotent, because a new leader may repeat work the old one had
  started.
- After a long database outage, the new leader sees every heartbeat as stale. Since M5 the
  watchdog marks no agent offline for one heartbeat timeout after any gap in its passes
  ([ADR 0013](0013-agent-registration-claims-and-liveness.md)).

## Revisit when

- Scheduler tick time grows with run count and approaches the 2 s tick.
- Deployment needs multiple regions.
