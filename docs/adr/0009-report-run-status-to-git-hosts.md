# ADR 0009: The server reports run status to git hosts through an outbox

> Status: design specification (Phase A). Not implemented yet.

This record explains why the server, not a pipeline step, posts each run's state back to the git host, and why it does so through a database outbox. It is for anyone working on connections, the scheduler or branch protection setup. The mechanics are in [git-hosts.md](../git-hosts.md#5-status-reporting).

**Status:** Accepted (2026-10-21)

## Context

- Teams gate merges on a required check: the host blocks a pull request until a named status passes on its head commit. Nothing reports a run's result to the host today, so the platform cannot be that check.
- Three connection kinds have a status API: `github` (commit statuses), `gitlab` (commit statuses, shown as an external pipeline) and `ms-git-repos` (pull request and commit statuses). `generic-git` has none.
- The status must cover states no step can see: queued, waiting for an approval or a lock, canceled, and a pipeline that failed to compile.
- The server already holds the host credentials ([ADR 0002](0002-git-creds-job-token-proxy.md)). Agents never receive them.
- A slow or failing host must not delay runs. Several server replicas run at once ([ADR 0006](0006-scheduler-leader-skip-locked.md)).

## Decision

- The server reports status for every run on a `github`, `gitlab` or `ms-git-repos` connection with `reportStatus` on (the default).
- Each pipeline reports under one stable name, `ci/<statusName>`, on every host. `statusName` is a pipeline field that is unique per host repository.
- One status per pipeline per commit. A run waiting at an approval stays pending. A pull request run outranks other runs on the same commit; otherwise the newest run owns the status.
- Run state changes upsert a row in `git_status_outbox`, keyed by commit, `statusName` and target, not by run. Status workers on every replica claim due rows with `SKIP LOCKED` and a lease, post the newest state, and retry with backoff.
- `generic-git` does not report.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| A pipeline step that posts the status | Low | A step cannot see queued, waiting, canceled or compile-failed states. Every pipeline author would have to add it. The job would need a token that can write statuses, which breaks [ADR 0002](0002-git-creds-job-token-proxy.md). |
| A GitHub App with check runs | High | Needs an app registration per installation and works on one host only. The other hosts still need commit statuses. Kept as tech debt (TD-29) for richer checks later. |
| An external bridge service that reads run events and posts statuses | Medium | Another service to deploy, secure and keep in step with run states. It would need the host credentials too. |
| Post synchronously when the run state changes | Low | A slow host stalls the scheduler, and a failed post is lost on restart. |

## Consequences

**Positive**

- A run can be a required check on all three hosts with one name per pipeline.
- Approvals, cancels and compile failures show on the pull request.
- No host credentials reach agents. A host outage never delays a run.
- Any replica can post, and a dead replica's work is picked up when its lease expires.

**Negative**

- The connection token needs status write access, which widens what a leaked token can do. [git-hosts.md](../git-hosts.md#71-tokens) asks for repository-limited tokens.
- Statuses lag run states by the worker poll and any retry backoff.
- Status names and branch protection must be kept in step by hand when `statusName` changes.
- Commit statuses give no annotations or re-run button. That needs GitHub check runs (TD-29).
- `generic-git` users get no merge gate (TD-26).

## Revisit when

- Teams need line annotations or re-run buttons on the pull request.
- A host retires its commit status API.
- `ms-git-repos` iteration statuses become needed to stop stale passes (TD-27).
