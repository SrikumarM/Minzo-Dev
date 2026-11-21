# ADR 0001: HTTPS long-poll pull model

> Status: implemented in milestone M5 (`internal/server/api`, `internal/server/dispatcher`,
> `internal/agent`).

This record explains why agents pull work from the server over outbound HTTPS long-polls instead
of the server pushing into targets. It is for anyone changing the agent protocol or network
model.

**Status:** Accepted (2026-10-20)

## Context

- Deployment targets include production Windows IIS servers and Linux Docker hosts.
- The brief forbids stored SSH keys and WinRM passwords. Tools that push into targets need both,
  plus inbound ports on every target.
- Targets often sit behind NAT or firewalls that allow only outbound HTTPS, sometimes through a
  forward proxy.
- Target scale: about 500 agents, about 200 concurrent dispatches ([architecture.md](../architecture.md#3-non-functional-requirements-and-assumptions)).

## Decision

- Every agent opens outbound HTTPS connections to `ci-server`. Nothing connects to the agent.
- The agent long-polls `GET /api/agent/v1/jobs/next?wait=30`. The server holds the request for
  up to 30 s and answers `204` (no work) or a JobMessage.
- A separate heartbeat every 10 s (`POST /heartbeat`) carries status and returns a cancel list
  and a drain flag.
- On errors the agent backs off from 1 s up to 60 s with jitter.
- **Wake-up (decided in M5):** a held poll keeps no database connection. A trigger on the
  dispatch table sends `NOTIFY mz_dispatch` with the pool id whenever a dispatch is queued. Each
  replica holds one `LISTEN` connection and wakes every poll held on that pool, which then tries
  to claim. After the listener reconnects it wakes every held poll on that replica, because
  notifications sent while it was disconnected are lost. Details and the rejected alternatives
  are in [ADR 0013](0013-agent-registration-claims-and-liveness.md).
- Protocol details: [api/agent-protocol.md](../api/agent-protocol.md).

## Alternatives considered

| Alternative | Why rejected |
|---|---|
| Push over SSH / WinRM from the server | Needs stored credentials and inbound ports on every target, which the brief forbids. |
| Short polling (fixed interval) | Either slow pickup (long interval) or wasted requests (short interval). Long-poll gives near-instant pickup at low request rate. |
| WebSocket or HTTP/2 bidirectional stream | Faster cancel, but connection state is pinned to one replica, some proxies break upgrades, and reconnect logic is harder. Not needed at target scale. |
| Message broker (AMQP, MQTT) | Another stateful system to run and secure; agents would need broker credentials. |

## Consequences

**Positive**

- Targets open no inbound ports. The server holds no credentials for targets.
- Works through NAT and standard HTTP forward proxies.
- Server replicas are interchangeable for agents; any replica can answer a poll.
- Push-into-target tasks (SSH, WinRM file copy, remote PowerShell) are documented but **Gated**:
  the server rejects them unless an admin sets `MZ_ALLOW_REMOTE_LOGIN_TASKS=true`. The preferred
  equivalent is a deployment job on the target's own agent.

**Negative**

- Each idle agent holds one open request: up to ~500 at target scale.
- Cancel and drain reach the agent on the next heartbeat, up to 10 s later.
- Each replica holds one extra database connection for `LISTEN`, and a new dispatch wakes every
  poll held on its pool ([TD-39](../tech-debt.md#register)). A transaction-pooling proxy in front
  of PostgreSQL breaks `LISTEN`.
- Agents need outbound reach to the server URL and, for artifacts, to the object storage endpoint
  ([ADR 0003](0003-presigned-object-storage-urls.md)).

## Revisit when

- Connection count or dispatch pickup latency exceeds the targets in
  [architecture.md](../architecture.md#3-non-functional-requirements-and-assumptions).
- Interactive features (live shell, instant cancel) need a server-to-agent channel.
