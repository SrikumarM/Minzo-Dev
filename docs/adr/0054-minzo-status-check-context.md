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
Wire names (`MZ_*`, `##ci[`, `refs/ci/pr/<n>`) do not change.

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

  Administrators move every rule to `minzo/<statusName>` before deploying
  ([configuration.md](../configuration.md#upgrading-to-the-minzo-check-name)). On GitHub that edit
  and the deploy are one window, because a rule requires every check it names, so the old and the
  new name cannot overlap; the branch protection picker also lists a check name only after a status
  with it was posted in the last 7 days, so a rule edited before the first post is edited through
  the REST API, which takes any context string. On ms-git-repos the new policy is added beside the
  old one and the old one is deleted after the first `minzo/` status, so nothing is ungated.
- `gitStatus.name` on [`GET /api/runs/{id}`](../api/rest.md#get-apirunsid) carries the new name, and
  the Pipeline and Pipelines screens show it.
- Old statuses on existing commits keep the `agenthall/` name; they are not rewritten. Commits
  carrying both names are the normal state after an upgrade.
- No alias and no dual posting. ADR 0035 left an escape hatch for a migration window — one extra
  post in `PostStatus` (`gitprovider/kinds.go`) — and it is deliberately not taken: it would leave
  two checks on every commit and keep a dead product name alive on the hosts.
- ADR 0035, its text and its file name stay as the record of the previous move, and so does the
  `#upgrading-to-the-agenthall-check-name` section in `configuration.md`, and so does the text of
  the pre-0032 ADRs, ADR 0009 among them, that still name `ci/<statusName>`. None of it is
  rewritten: each ADR records the decision of its day. An operator upgrading across both renames
  reads both `configuration.md` sections.
