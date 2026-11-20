# ADR 0054: Git host status checks are named `minzo/<statusName>`

> Status: Accepted 2026-11-20. Amends [ADR 0035](0035-status-check-context-agenthall.md).

## Context

ADR 0009 made each pipeline report one stable check, and ADR 0035 moved that check from
`ci/<statusName>` to `agenthall/<statusName>` so the prefix named the product rather than CI in
general. The product is now Minzo Dev, so `agenthall/` names something that no longer exists.

## Decision

The check context is `minzo/<statusName>`:

| Host | Field |
|---|---|
| `github` | `context` = `minzo/<statusName>` |
| `gitlab` | `name` = `minzo/<statusName>` |
| `ms-git-repos` | `context` = `{"genre": "minzo", "name": "<statusName>"}` |

`generic-git` still posts nothing. Everything else in ADR 0009 and ADR 0035 stands: one status per
pipeline per commit, the run page as target URL, pending on queue, start and approval wait, an
outbox with retry and backoff, and a failed post is logged and shown on the run, never failing it.
Wire names (`CI_*`, `##ci[`, `refs/ci/pr/<n>`) do not change.

## Consequences

- Upgrade: a host rule that requires `agenthall/<statusName>` is never satisfied again, because the
  server stops posting that name. What that looks like depends on the host, and in no case does the
  server raise an error:
  - A GitHub branch protection or ruleset, and an ms-git-repos status-check policy whose
    applicability is "Apply by default", block every pull request until the rule names the new
    check.
  - An ms-git-repos policy set to "Apply only when status is posted" silently stops applying: a
    pull request that the policy used to gate completes with nothing enforcing the check.
  - GitLab selects no name and needs no change.

  Administrators switch every rule to `minzo/<statusName>` in the same window as the deploy
  ([configuration.md](../configuration.md#upgrading-to-the-minzo-check-name)). GitHub's branch
  protection picker lists a check name only after a status with it was posted in the last 7 days,
  so a rule that must be edited before the first post is edited through the REST API, which takes
  any context string.
- `gitStatus.name` on [`GET /api/runs/{id}`](../api/rest.md#get-apirunsid) carries the new name, and
  the Pipeline and Pipelines screens show it.
- Old statuses on existing commits keep the `agenthall/` name; they are not rewritten. Commits
  carrying both names are the normal state after an upgrade.
- No alias and no dual posting. ADR 0035 left an escape hatch for a migration window — one extra
  post in `PostStatus` (`gitprovider/kinds.go`) — and it is deliberately not taken: it would leave
  two checks on every commit and keep a dead product name alive on the hosts.
- ADR 0035, its text and its file name stay as the record of the previous move, and so does the
  `#upgrading-to-the-agenthall-check-name` section in `configuration.md`. An operator upgrading
  across both renames reads both sections.
