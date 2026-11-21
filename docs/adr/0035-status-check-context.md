# ADR 0035: Git host status checks are named `minzo/<statusName>`

> Status: Accepted 2026-11-01. Amends [ADR 0009](0009-report-run-status-to-git-hosts.md). Name
> restated 2026-11-22, when the earlier contexts stopped being posted or accepted.

## Context

ADR 0009 made each pipeline report one stable check, `ci/<statusName>`, on every host. That prefix
is generic: another tool on the same repository can post under it, and a branch rule naming it
cannot tell the two apart. The check is named after the product instead ([ADR 0032](0032-product-name.md)).

## Decision

The check context is `minzo/<statusName>`:

| Host | Field |
|---|---|
| `github` | `context` = `minzo/<statusName>` |
| `gitlab` | `name` = `minzo/<statusName>` |
| `ms-git-repos` | `context` = `{"genre": "minzo", "name": "<statusName>"}` |

`generic-git` still posts nothing. Everything else in ADR 0009 stands: one status per pipeline per
commit, the run page as target URL, pending on queue, start and approval wait, an outbox with retry
and backoff, and a failed post is logged and shown on the run, never failing it. The `gitStatus.name`
the run API returns carries this name.

No other name is posted, and none is accepted as an alias.

## Consequences

- A GitHub branch protection or ruleset, or an ms-git-repos status-check policy, must require
  `minzo/<statusName>`. A rule naming anything else is never satisfied, because nothing else is
  posted.
- On ms-git-repos, a policy set to "Apply only when status is posted" is satisfied by the absence of
  a status, so a repository carrying a policy under another name has no gate at all until the policy
  is changed. That is the failure worth knowing about: it is silent and it is open, not closed.
- GitHub's branch-protection picker lists only checks posted in the last seven days, so the name has
  to be set through
  `PATCH /repos/{owner}/{repo}/branches/{branch}/protection/required_status_checks` until a run has
  posted one.
- No dual posting: it would leave two checks on every commit. If a migration window is ever needed,
  it is one extra post in `PostStatus` (`gitprovider/kinds.go`).
