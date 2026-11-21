# ADR 0007: Native Go task catalogue and own plugin SDK

> Status: design specification (Phase A). Not implemented yet.

This record explains why built-in tasks are written natively in Go and why plugins use the
platform's own manifest and SDK. It is for anyone adding a task or working on the plugin system.

**Status:** Accepted (2026-10-20). Amended 2026-10-21: v1 ships the native Tier 1 catalogue only; the plugin SDK part of this decision is deferred to post-v1 (see [roadmap](../roadmap.md#post-v1-deferred-2026-10-21)).

## Context

- Pipelines reference tasks as `Name@Major` with `inputs`.
- The project is Apache-2.0 and must not depend on, copy or imitate any third-party task runtime,
  SDK or documentation ([TRADEMARKS.md](../TRADEMARKS.md)).
- Many tasks are thin wrappers around scripts or CLIs; the high-value ones (file copy, archive,
  file transform, artifacts, IIS deploy) need to behave the same on Linux and Windows.
- Teams still need to add their own tasks.

## Decision

- Built-in tasks are implemented natively in Go in the agent (`internal/agent/tasks/`, one file
  per task), plus server-side tasks for `pool: server` (`ManualApproval@1`, `Wait@1`,
  `HttpRequest@1`).
- Every task version starts at `@1`. `Name@Major` resolves to the highest `Major.x.y` and is
  pinned in the Plan.
- Each task has a `task.yaml` manifest. Built-in tasks use `execution.native: {}`.
- Plugins use the same manifest with `node`, `pwsh` or `process` handlers. Inputs reach the task
  as `INPUT_<NAME>` environment variables; outputs come back through `##mz[...]` commands.
- SDKs for Node (`sdk/node`) and PowerShell (`sdk/powershell`), each under 300 lines.
- `ci-server task import <dir|zip>` validates and stores a plugin bundle.
- Amended 2026-10-21: the catalogue now covers all 167 source tasks under platform names, with
  inputs cloned from the latest source versions. Cloud-vendor tasks are a backlog tier
  (provider adapter behind a `cloud` connection). Until then, use scripts with connections and
  secret variables mapped through `env`.
- Details: [tasks/README.md](../tasks/README.md), [plugin-sdk.md](../plugin-sdk.md).

## Alternatives considered

| Alternative | Why rejected |
|---|---|
| Run existing third-party task packages through a compatibility layer | Licence and trademark risk; ties the platform to a foreign runtime contract it does not control. |
| Scripts only, no tasks | Loses typed inputs, defaults, validation and cross-platform behaviour for common operations. |
| Container-based tasks only | Requires Docker on every agent; container jobs are Linux-only in v1. |

## Consequences

**Positive**

- Licence-clean and brand-clean.
- Native tasks behave the same on Linux and Windows and need no runtime besides the agent.
- One manifest schema for built-in and plugin tasks.

**Negative**

- Every task is written from scratch; the v1 catalogue is smaller (Tier 1 only).
- `node24` must be bundled and served as an external for Node plugins; its support window must be
  tracked ([tech-debt.md](../tech-debt.md)).
- Plugin authors learn a new, if small, SDK.

## Revisit when

- Tier 2 and Tier 3 tasks are scheduled.
- Plugin demand shows a need for another handler type.
