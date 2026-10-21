# ADR 0010: Poll git hosts for triggers when webhooks cannot reach the server

> Status: design specification (Phase A). Not implemented yet.

This record explains why each connection can poll its git host for pushes and pull requests, instead of relying only on webhooks. It is for anyone working on connections, triggers or network setup. The mechanics are in [git-hosts.md](../git-hosts.md#3-polling).

**Status:** Accepted (2026-10-21)

## Context

- Triggers depend on webhooks today, and a webhook needs the git host to reach `CI_PUBLIC_URL` ([configuration.md](../configuration.md)).
- Many teams run the server on an internal network while their git host is in the cloud. The host cannot reach the server, so pushes never start runs.
- A webhook that arrives while the server is down is lost unless the host redelivers it ([TD-21](../tech-debt.md#register)).
- Outbound HTTPS from the server to the git host is already required: the server fetches mirrors and serves the git proxy from them ([ADR 0002](0002-git-creds-job-token-proxy.md)).
- `git ls-remote` lists refs without fetching objects. GitHub, GitLab and `ms-git-repos` list open pull requests through their APIs.

## Decision

- Each connection has a `triggerMode`: `webhook` (default), `poll` or `both`.
- Polling uses `git ls-remote --heads --tags` for branches and tags on every connection kind. It lists open pull requests through the host API on `github`, `gitlab` and `ms-git-repos`.
- A poll change enters the same trigger path as a webhook. Webhook and poller record changes through the same `repo_refs` compare and `trigger_events` queue, so a change seen by both starts one run.
- The first poll of a repository records a baseline and starts no runs.
- `pollIntervalSeconds` defaults to 60 with a floor of 30. Any replica claims due repositories with `SKIP LOCKED` ([ADR 0006](0006-scheduler-leader-skip-locked.md)).
- Where inbound traffic is allowed, the documented first choice is a DMZ reverse proxy that publishes only `/api/hooks/` ([git-hosts.md](../git-hosts.md#8-reaching-the-server-through-a-dmz-proxy)). Polling is the fallback.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| DMZ reverse proxy only | Low | The preferred option where allowed, and documented. But many networks allow no inbound path at all, and it does not recover webhooks lost while the server is down. |
| A third-party webhook relay service | Low | Sends source events through an outside service and adds a dependency the platform does not control. Some networks forbid it. |
| An in-network relay agent that holds an outbound connection to a public endpoint | High | A second component and a public endpoint to run and secure. Polling needs neither. |
| Poll by default on every connection | Low | Slower than webhooks and spends host API budget on connections that can receive webhooks. |
| Poll branches only, not pull requests | Low | Pull request runs are what required checks gate, so polling would miss the case that matters most. |

## Consequences

**Positive**

- A server with no inbound path still starts runs from pushes, tags and pull requests on every host kind.
- `both` mode recovers webhooks lost during a server outage.
- No new component: the poller runs inside `ci-server` and reuses the mirror and credentials.

**Negative**

- Runs start up to one interval later than with webhooks.
- Pushes within one interval start one run of the newest SHA, not one run per push (TD-28).
- Polling spends host API budget. Repositories that share a token share its rate limit.
- Poll tokens need pull request read access as well as code read.
- Pull requests from forks on `ms-git-repos` are not polled (TD-31).
- In `webhook` mode, missed deliveries are still lost (TD-21).

## Revisit when

- Operators ask for shorter latency than the 30 s floor.
- API budgets become a limit for large repository sets.
- A host offers an outbound event stream the server could subscribe to.
