# ADR 0035: Git host status checks are named `agenthall/<statusName>`

> Status: Accepted 2026-11-01. Amends [ADR 0009](0009-report-run-status-to-git-hosts.md).

## Context

ADR 0009 made each pipeline report one stable check, `ci/<statusName>`, on every host. The product
is now AgentHall ([ADR 0032](0032-product-name-agenthall.md)), and `ci/` is a generic prefix that
other tools on the same repository can also use.

## Decision

The check context is `agenthall/<statusName>`:

| Host | Field |
|---|---|
| `github` | `context` = `agenthall/<statusName>` |
| `gitlab` | `name` = `agenthall/<statusName>` |
| `ms-git-repos` | `context` = `{"genre": "agenthall", "name": "<statusName>"}` |

`generic-git` still posts nothing. Everything else in ADR 0009 stands: one status per pipeline per
commit, the run page as target URL, pending on queue, start and approval wait, an outbox with retry
and backoff, and a failed post is logged and shown on the run, never failing it. The `gitStatus.name`
the run API returns carries the new name. Wire names (`MZ_*`, `##ci[`, `refs/ci/pr/<n>`) do not change.

## Consequences

- Upgrade: a GitHub branch protection or ruleset, or an ms-git-repos status-check policy, that
  requires `ci/<statusName>` is never satisfied after the upgrade, because the server stops posting
  the old name. Administrators switch the rule to `agenthall/<statusName>` as part of the upgrade
  ([configuration.md](../configuration.md#upgrading-to-the-agenthall-check-name)). GitLab selects no name and needs no change.
- Old statuses on existing commits keep the old name; they are not rewritten.
- No dual posting: it would leave two checks on every commit and keep the old name alive. If a
  migration window is needed later, it is one extra post in `PostStatus` (`gitprovider/kinds.go`).
