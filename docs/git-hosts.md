# Git hosts: triggers and status reporting

> Status: design specification (Phase A). Not implemented yet.

This document covers how the server works with each git host. It says how pushes and pull requests start runs, through webhooks, polling or both. It also says how run results go back to the host as commit and pull request statuses, so that a run can be a required check before a merge. It is for platform engineers building M6 and M7, and for admins who connect a git host.

The decisions are recorded in [ADR 0009](adr/0009-report-run-status-to-git-hosts.md) (status reporting) and [ADR 0010](adr/0010-poll-git-hosts-for-triggers.md) (polling). This page owns the mechanics; other documents link here.

"Pull request" on this page also means a GitLab merge request.

Related: [architecture.md](architecture.md), [api/rest.md](api/rest.md#apiconnections), [security.md](security.md#webhook-verification), [configuration.md](configuration.md), [yaml-reference.md](yaml-reference.md#trigger), [variables.md](variables.md), [web-ui.md](web-ui.md#11-connections).

## Contents

1. [Capabilities by connection kind](#1-capabilities-by-connection-kind)
2. [Trigger modes](#2-trigger-modes)
3. [Polling](#3-polling)
4. [Deduplication](#4-deduplication)
5. [Status reporting](#5-status-reporting)
6. [Status states and APIs per host](#6-status-states-and-apis-per-host)
7. [Host setup](#7-host-setup)
8. [Reaching the server through a DMZ proxy](#8-reaching-the-server-through-a-dmz-proxy)
9. [Failure modes](#9-failure-modes)
10. [Metrics and alerts](#10-metrics-and-alerts)
11. [Open items](#11-open-items)

## 1. Capabilities by connection kind

| Kind | Webhook | Poll branches and tags | Poll pull requests | Report status |
|---|---|---|---|---|
| `github` | Yes | Yes | Yes | Commit status |
| `gitlab` | Yes | Yes | Yes (merge requests) | Commit status, shown as an external pipeline |
| `ms-git-repos` | Yes | Yes | Yes, same-repository pull requests only | Pull request status and commit status |
| `generic-git` | Yes (HMAC) | Yes | No: there is no common pull request API | No: there is no common status API |

Every kind runs the same pipeline YAML with the same `trigger`, `pr` and resource filters. Only the transport differs.

## 2. Trigger modes

Each connection has a `triggerMode` ([api/rest.md](api/rest.md#apiconnections)).

| Mode | How changes arrive | Use when |
|---|---|---|
| `webhook` (default) | The host calls `POST /api/hooks/{connectionId}`. Runs start within seconds. No API calls. | The host can reach `CI_PUBLIC_URL`. |
| `poll` | The server asks the host every `pollIntervalSeconds`, over outbound HTTPS only. | Nothing inbound is allowed, for example a server on an internal network and a cloud-hosted git host. |
| `both` | Webhooks start runs; polling catches the changes whose webhooks were lost. | Webhooks work, but runs must not be lost while the server is down or a delivery fails. |

Rules:

- In `poll` mode, `POST /api/hooks/{connectionId}` rejects every delivery for that connection with `401 unauthorized`. No host webhook should exist for it.
- A connection without a webhook secret never accepts a delivery, in any mode. `webhook` and `both` need `webhookSecret`. The API rejects such a connection without one (`400 bad_request`).
- In `webhook` mode a delivery that never arrives is lost, unless the host redelivers it or a user queues the run by hand. This is [TD-21](tech-debt.md#register). `both` mode closes the gap.
- A run started from a poll is the same as one started from a webhook: same filters, same `Build.Reason`, same variables. The only differences are latency and batching ([section 3.4](#34-polling-compared-with-webhooks)).

When the host cannot reach the server, the preferred fix is a reverse proxy that publishes only the webhook path ([section 8](#8-reaching-the-server-through-a-dmz-proxy)). It keeps runs starting within seconds and costs no API calls. Use `poll` only where no inbound path is allowed.

## 3. Polling

### 3.1 What is polled

The poll set is every repository that meets both conditions:

- its connection has `triggerMode` `poll` or `both`;
- a pipeline uses it as its own repository, or a repository resource with a `trigger` uses it ([yaml-reference.md](yaml-reference.md#repository-resources)).

Each repository in the set has one `repo_poll_state` row: connection, repository, `next_poll_at`, `claimed_until`, last result and last error.

### 3.2 One poll

```mermaid
sequenceDiagram
    autonumber
    participant P as Poller (any replica)
    participant DB as PostgreSQL
    participant H as Git host
    participant M as Git mirror
    participant C as Compiler
    P->>DB: claim due repo_poll_state row (SKIP LOCKED), set lease
    P->>H: git ls-remote --heads --tags (outbound HTTPS)
    P->>H: list open pull requests (host API)
    P->>DB: compare with repo_refs
    loop each change
        P->>DB: insert trigger_events row (dedup)
        alt new event
            P->>M: fetch the ref or pull request head
            P->>C: same trigger path as a webhook
        end
    end
    P->>DB: update repo_refs, next_poll_at = now + interval ± 10 %
```

1. **Claim.** Any replica claims a row whose `next_poll_at` has passed, with `FOR UPDATE SKIP LOCKED` ([ADR 0006](adr/0006-scheduler-leader-skip-locked.md) pattern). It sets a lease (`claimed_until`) and commits. If the replica dies, the lease expires and another replica polls the repository.
2. **Branches and tags.** `git ls-remote --heads --tags <url>` with the connection's credentials. It lists refs and their SHAs and fetches no objects. The result is compared with `repo_refs`. A new, moved or deleted ref is a change.
3. **Pull requests.** On `github`, `gitlab` and `ms-git-repos`, the server lists open pull requests through the host API (table below). A pull request change is one of:
   - a new pull request;
   - a new head SHA;
   - a draft marked ready;
   - a new target branch.

   A pull request that leaves the open list is dropped from `repo_refs`, so a reopened pull request counts as new.
4. **Start runs.** Each change is inserted into `trigger_events` ([section 4](#4-deduplication)). A new event fetches the mirror and enters the same trigger path as a webhook: compile at the SHA, match `trigger`, `pr` and resource filters, create runs. A deleted branch or tag starts no run.
5. **Finish.** `repo_refs` and `repo_poll_state` are updated and the next poll is set to `now + pollIntervalSeconds ± 10 %`. The jitter spreads polls of many repositories over the interval.

| Host | Pull request list | Fields used | Source commit fetched through |
|---|---|---|---|
| `github` | `GET /repos/{owner}/{repo}/pulls?state=open` with `If-None-Match` | `number`, `head.sha`, `head.ref`, `base.ref`, `draft`, `head.repo` | `refs/pull/<number>/head` |
| `gitlab` | `GET /projects/:id/merge_requests?state=opened` | `iid`, `sha`, `source_branch`, `target_branch`, `draft`, `source_project_id`, `target_project_id` | `refs/merge-requests/<iid>/head` |
| `ms-git-repos` | `GET …/pullrequests?searchCriteria.status=active` | `pullRequestId`, `lastMergeSourceCommit`, `sourceRefName`, `targetRefName`, `isDraft`, `forkSource` | The source branch. Same-repository pull requests only; pull requests from forks are skipped. Whether the host exposes fetchable pull request refs is **TBD** |

### 3.3 Baseline on the first poll

The first poll of a repository records its refs and open pull requests and starts no runs. This happens when a connection switches to `poll` or `both`, and when a new pipeline adds a repository to the poll set. So turning polling on never builds changes made before it was on. In `both` mode, webhooks keep starting runs before and during the baseline.

### 3.4 Polling compared with webhooks

| Aspect | Webhook | Poll |
|---|---|---|
| Latency | Seconds | Up to one interval, plus jitter |
| Several pushes to one branch | One run per push, or one `BatchedCI` run with `batch: true` | Pushes within one interval start one run of the newest SHA, with `Build.Reason` = `IndividualCI` |
| Push path filters | Files changed between the push's `before` and `after` SHAs | Files changed between the last seen SHA and the new one |
| New branch, or a force push whose new SHA does not descend from the old one | Files changed since the merge base with the default branch. With no merge base, every path matches | Same |
| Pull request path filters | The whole pull request diff: merge base with the target branch to the head commit | Same |
| Tags | A pushed tag | A new or moved tag |

Pull request path filters always use the whole pull request diff. Without that rule, a push that changes only an excluded path on top of a failing commit would look excluded. The neutral pass ([section 5.2](#52-when-statuses-are-posted)) would then turn the required check green.

### 3.5 Interval and rate limits

- `pollIntervalSeconds` defaults to 60. The floor is 30; the API rejects a lower value.
- `CI_GIT_POLL_WORKERS` (default 4) caps concurrent polls per replica ([configuration.md](configuration.md)).
- Each poll of a repository costs one `git ls-remote` and, on hosts with pull requests, one pull request list call.

| Host | Budget | Effect at the 60 s default |
|---|---|---|
| `github` | 5,000 REST requests per hour per token. A `304` answer to `If-None-Match` does not count. Self-hosted GitHub servers have rate limits off by default | At most 60 list calls per repository per hour, mostly `304`. 50 repositories on one token fit |
| `gitlab` | 2,000 API requests per minute per user on GitLab.com. Conditional requests (ETag) on the REST API: **TBD**, so assume every call counts | Far under the limit |
| `ms-git-repos` | Throttling by a per-identity usage budget, not a request count. The host sends `Retry-After` | Repositories that share one token share one budget. Raise the interval for large sets (automatic scaling: **TBD**) |

Git protocol traffic (`ls-remote`, fetch) is not part of the REST budgets above. Host limits on git protocol traffic: **TBD**.

A response is rate-limited when it is a `429`, or a GitHub `403` that carries `x-ratelimit-remaining: 0` or `retry-after`. The poller then moves `next_poll_at` past `retry-after`, else past `x-ratelimit-reset`, else 60 s ahead.

## 4. Deduplication

The webhook receiver and the poller share one table, `trigger_events`. Each inserts an event before it starts a run, and only the first insert starts one.

| Event | Key |
|---|---|
| Branch or tag | connection, repository, ref, new SHA |
| Pull request | connection, repository, pull request number, head SHA, draft flag, target branch |

- The key is unique only within the webhook replay window (10 minutes) plus two poll intervals. A second sighting inside that window is a no-op. A ref that returns later to an earlier SHA, such as a rollback of `main` or a deleted tag pushed again, is a new change and starts a run.
- A webhook also advances `repo_refs` when its `before` SHA equals the stored SHA. The next poll then sees no change. A webhook whose `before` does not match leaves `repo_refs` alone, so a late delivery never moves a ref backwards.
- A `trigger_events` row stays unprocessed until its runs are created or no trigger matched. Any replica processes again a row left unprocessed for more than two poll intervals. A crash between the insert and the run therefore does not lose the change.

| Sequence | Result |
|---|---|
| Webhook for `main` at `B`, then a poll sees `B` | One run |
| A poll sees `B`, then the webhook for `B` arrives late | One run |
| The webhook is lost; the server was down | In `both` mode, the next poll after restart starts a run of the newest SHA. In `webhook` mode, the push is lost |
| `main` is force-pushed back to an earlier SHA `A` | A run of `A` |
| A draft pull request is marked ready, same head SHA | A run, when `pr.drafts` is `false` |

## 5. Status reporting

### 5.1 What is reported

For each run on a `github`, `gitlab` or `ms-git-repos` connection with `reportStatus` on, the server posts the run's state to the host. `reportStatus` is on by default and can be switched off per connection with `connections.manage`. `generic-git` never reports; setting `reportStatus` on it returns `400 bad_request`.

| Item | Rule |
|---|---|
| Check name | `ci/<statusName>`. `statusName` is a pipeline field. It defaults to the pipeline name at creation and is editable with `pipelines.manage`. Renaming the pipeline does not change it |
| Uniqueness | `statusName` is unique among the pipelines that build the same host repository (same host URL and repository path), through any connection and whether or not that connection reports. A create or edit that collides returns `409 conflict`, so two pipelines never write one required check, even after reporting is switched on later |
| Commit | A pull request run reports on the pull request's head commit, `System.PullRequest.SourceCommitId` ([variables.md](variables.md)). Every other run reports on the commit it built, `Build.SourceVersion` |
| Repository | The pipeline's own repository only. Repository resources get no status |
| Link | `<CI_PUBLIC_URL>/runs/{id}`, the run page ([web-ui.md](web-ui.md#6-run)) |
| Description | A fixed template: `Queued`, `Running`, `Waiting for approval: <environment>`, `Waiting for lock: <environment>`, `Succeeded`, `Succeeded with issues`, `Failed: <stage>`, `Canceled`, `Approval expired`, `Compile failed`, `No changed path matched the filters`. Never variable values, parameters or log text. Cut to 140 characters (GitHub's limit: **TBD**; GitLab allows 255) |

Changing `statusName` changes the check name on the host. Branch protection that requires the old name then waits forever, so the admin updates both together.

### 5.2 When statuses are posted

| Run event | Posted state |
|---|---|
| Run queued | pending, `Queued` |
| First job starts | pending (GitLab `running`), `Running` |
| Stage waits for an approval or an exclusive lock | pending, `Waiting for approval: production` |
| Run completes | The final state ([section 6](#6-status-states-and-apis-per-host)) |
| The pipeline fails to compile on a trigger | failure, `Compile failed` |
| A pull request matches `pr` branches, but its path filters exclude it | neutral pass, `No changed path matched the filters` |
| An approval expires in a pull request run | failure, `Approval expired` |

- **Compile failure.** The server records a failed run with the diagnostics, so the status links to a page that shows them. If the root file cannot be parsed far enough to read `trigger` or `pr`, the event counts as a match for that pipeline. The author then sees the failure instead of a check that never appears.
- **Neutral pass.** No run is created. The status lets the pull request merge, so a required check does not block a change it does not apply to.
- **Expired approval.** An expired approval skips its stage ([environments-and-approvals.md](environments-and-approvals.md#6-reject-and-timeout)). In a pull request run that reports `failure`, so waiting out an approval never turns the required check green. Push runs report their result as usual.
- **Drafts.** With `pr.drafts: false`, a draft pull request gets no run and no status. Marking it ready starts the run.

Reporting never delays or changes a run. Runs move on whether or not a post succeeds.

### 5.3 One status when several runs share a commit

Several runs of one pipeline can build the same commit: a push run and a pull request run from one push, a manual run, a re-run. They all write `ci/<statusName>` on that commit, so one run owns the status:

1. A pull request run outranks every other run of the pipeline on the same commit.
2. Among runs of the same rank, the newest started run owns the status. A re-run can therefore clear an earlier failure.
3. A state change from a run that does not own the status is not posted.

| Example on one commit | Status shows |
|---|---|
| Push run fails, then the pull request run passes | The pull request run: success |
| Pull request run fails, then a later push run passes | The pull request run: failure |
| Pull request run fails; a user re-runs it and it passes | The re-run: success |

### 5.4 Delivery through an outbox

`git_status_outbox` holds one row per connection, repository, commit, `statusName` and target. The target is the commit, or for `ms-git-repos` also the pull request.

1. Each state change of the owning run upserts the row with the newest state and increments `state_version`. Older states that were never posted are dropped.
2. Status workers on every replica claim due rows with `FOR UPDATE SKIP LOCKED`, set a lease (`claimed_until`) and commit. No row lock is held while the host answers, so run-state writes never wait on a slow host.
3. The worker posts the state. After the post, it marks the row delivered only if `state_version` is unchanged. Otherwise the row stays due and the newer state is posted next.
4. Retries:

| Response | Action |
|---|---|
| `2xx` | Delivered |
| `409` (GitLab: concurrent update), `429`, `5xx`, network error | Retry with backoff from 10 s to 10 min, after `retry-after` when present |
| GitHub `403` with `x-ratelimit-remaining: 0` or `retry-after` | Rate limit: retry after `retry-after`, else `x-ratelimit-reset`, else 60 s |
| Other `4xx` (bad token, missing scope, unknown commit) | Stop. Record the error on the run and the connection |
| No success for 24 hours | Stop. Record the error |

Coalescing keeps posts far under GitHub's limit of 1,000 statuses per commit and context.

A failed delivery shows in the run's `gitStatus` ([api/rest.md](api/rest.md#get-apirunsid)), the connection's `statusState` ([api/rest.md](api/rest.md#apiconnections)) and on the run page ([web-ui.md](web-ui.md#6-run)).

### 5.5 Switching reporting off

With `reportStatus` off, the server writes no outbox rows and drops due rows for that connection. Statuses already on the host stay there. A pending status stays pending, so the admin also removes the check from branch protection.

## 6. Status states and APIs per host

| Run state | `github` | `gitlab` | `ms-git-repos` |
|---|---|---|---|
| Queued, or waiting for an approval or a lock | `pending` | `pending` | `pending` |
| Running | `pending` | `running` | `pending` |
| `Succeeded`, `SucceededWithIssues` | `success` | `success` | `succeeded` |
| `Failed`, compile failure, approval expired in a pull request run | `failure` | `failed` | `failed` |
| `Canceled` | `error` | `canceled` | `error` |
| Neutral pass | `success` | `success` | `notApplicable` |

GitLab's `skipped` is not used for the neutral pass. With "Pipelines must succeed" on, a skipped pipeline blocks the merge unless a maintainer also turns on "Skipped pipelines are considered successful".

| Host | Call | Name and limits |
|---|---|---|
| `github` | `POST /repos/{owner}/{repo}/statuses/{sha}` with `state`, `target_url`, `description`, `context` | `context` = `ci/<statusName>`. At most 1,000 statuses per commit and context. Length limits of `description` and `context`: **TBD** |
| `gitlab` | `POST /projects/:id/statuses/:sha` with `state`, `name`, `target_url`, `description`, `ref` | `name` = `ci/<statusName>`. `ref` = the source branch. `name`, `target_url`, `description` and `ref` are at most 255 characters each. Each post creates or updates an external pipeline, which "Pipelines must succeed" counts |
| `ms-git-repos` | Pull request runs: `POST …/pullRequests/{id}/statuses` **and** `POST …/commits/{sha}/statuses`. Other runs: the commit only. `api-version=7.1` | `context` = `{"genre": "ci", "name": "<statusName>"}`, so the policy reads it as `ci/<statusName>`. The merge policy reads pull request statuses; whether a commit status alone satisfies it: **TBD**. Pull request statuses are posted without an iteration ([TD-31](tech-debt.md#register)) |

## 7. Host setup

### 7.1 Tokens

Give each connection the token with the least reach that still does the job.

| Host | Recommended token | Polling branches and tags | Polling pull requests | Reporting status |
|---|---|---|---|---|
| `github` | Fine-grained personal access token limited to the connected repositories | Contents: read | Pull requests: read | Commit statuses: write |
| `gitlab` | Project access token, or a dedicated bot user with access to only the needed projects. Role: Developer | `read_repository` | `read_api` | `api`, or the fine-grained "Commit Status" permission |
| `ms-git-repos` | Personal access token of a dedicated service account | `vso.code` | `vso.code` | `vso.code_status` |

- Do not use classic GitHub tokens. Reading a private repository needs the full `repo` scope, which can also push to every repository the user can reach.
- Do not use a personal GitLab token with `api` scope for a real user. It can write through the API to every project that user can reach.
- On GitLab, Developers reportedly get `403` when posting statuses on protected branches. Whether Maintainer is required there: **TBD**.
- Keep the token used for polling and status reporting on the server. Pipeline steps that call the host, such as `PullRequestComment@1` and `GitReleaseManage@1`, use a separate connection with only the scopes they need. A job receives every connection its steps reference ([security.md](security.md#secret-handling-end-to-end)). A step given the polling connection would receive a token that can forge `ci/<statusName>`.

### 7.2 Requiring the check

Run the pipeline once first, so the host has seen the check name.

| Host | Steps |
|---|---|
| `github` | Branch protection or a ruleset: require status checks, add `ci/<statusName>`, keep the source as any source. The name appears in the list only after a status with it was posted in the last 7 days. The required check must pass on the latest commit of the pull request |
| `gitlab` | Settings, Merge requests: turn on "Pipelines must succeed". GitLab does not select by name: every status on the head commit must pass |
| `ms-git-repos` | Branch policies, Status checks, add a policy for `ci/<statusName>` (genre/name). Set: Required; Policy applicability "Apply by default", so a pull request cannot complete before a status arrives; Reset conditions "Reset status whenever there are new changes"; Authorized account = the connection's account, so no other account can satisfy the policy |

Without "Reset status whenever there are new changes", a pass from an earlier push can complete a pull request whose new commits were never built. Whether the reset applies to a status posted without an iteration: **TBD** ([TD-31](tech-debt.md#register)).

Two limits apply on every host:

- On GitHub and GitLab, any account with status write access on the repository can post a status with the same name. Only `ms-git-repos` can restrict who posts (Authorized account). On GitHub, tying a check to one poster needs check runs from an app ([TD-29](tech-debt.md#register)). Keep status write access to the connection's account and the repository's maintainers.
- A pull request can change the pipeline YAML that checks it, for example to skip its tests. Require code-owner review on the pipeline files (`pipeline.yml` and local templates) on the host.

## 8. Reaching the server through a DMZ proxy

Where the network allows inbound traffic through a DMZ, publish only the webhook path. Keep the rest of the server internal.

- Publish only `POST /api/hooks/`. Return `404` for every other path and method.
- Allow only the host's published source addresses:

| Host | Source addresses |
|---|---|
| GitHub.com | The `hooks` list from `GET https://api.github.com/meta`. Refresh it daily |
| GitLab.com | `34.74.90.64/28` and `34.74.226.0/24` |
| `ms-git-repos` cloud host | The host's published ranges: **TBD** |
| Self-hosted git server | The server's own egress addresses |

- Cap the request body at 25 MiB, the largest webhook payload GitHub sends.
- Forward to the server over TLS, and do not log request headers. GitLab and `ms-git-repos` deliveries carry their secret in a header.
- The server still verifies every delivery ([security.md](security.md#webhook-verification)). The address allowlist is a second layer, not a replacement.

```nginx
location /api/hooks/ {
    limit_except POST { deny all; }
    allow 34.74.90.64/28;
    allow 34.74.226.0/24;
    deny all;
    client_max_body_size 25m;
    proxy_pass https://ci.example.internal;
}
location / { return 404; }
```

Run the connection in `webhook` mode, or in `both` mode to also catch deliveries lost while the server is down.

## 9. Failure modes

| Failure | Effect | Recovery |
|---|---|---|
| Server down when a push arrives | `webhook` mode: the push is lost unless the host redelivers. `poll` and `both`: the first poll after restart starts a run of each ref's newest SHA | Queue a run by hand in `webhook` mode ([TD-21](tech-debt.md#register)) |
| Git host down or unreachable | Polls fail and are retried at the next interval. Status posts retry with backoff. Runs already compiled continue from the mirror | Automatic once the host is back |
| Token revoked, expired or missing a scope | Polls and posts get `401` or `403`. Posts stop for that row; the connection shows the error | Replace the token on the connection |
| Rate limit reached | Polls and posts wait for the reset time | Automatic. Raise the interval if it repeats |
| Replica dies during a poll or a post | Its lease expires; another replica takes the row | Automatic |
| Commit no longer exists on the host (force push) | The post gets `404` or `422` and stops | None needed |
| Two replicas see the same change | One `trigger_events` insert wins; one run starts | Automatic |

## 10. Metrics and alerts

| Metric | Type | Labels | Notes |
|---|---|---|---|
| `ci_git_polls_total` | counter | `connection`, `outcome` | `outcome`: `changed`, `unchanged`, `rate_limited`, `error` |
| `ci_git_poll_lag_seconds` | gauge | `connection` | Now minus the oldest due `next_poll_at`. Grows when workers cannot keep up |
| `ci_trigger_events_total` | counter | `source`, `outcome` | `source`: `webhook`, `poll`. `outcome`: `new`, `duplicate` |
| `ci_git_status_posts_total` | counter | `kind`, `outcome` | `outcome`: `delivered`, `retry`, `failed` |
| `ci_git_status_outbox_oldest_seconds` | gauge | — | Age of the oldest due outbox row |

| Alert | Condition | Severity |
|---|---|---|
| Polling failing | A connection's polls all failed for 10 min | page |
| Polling behind | `ci_git_poll_lag_seconds` above 2 intervals for 10 min | ticket |
| Status delivery stuck | `ci_git_status_outbox_oldest_seconds` above 15 min | ticket |
| Status rejected | Any `failed` post with `401` or `403` | ticket |

## 11. Open items

- **TBD:** GitHub length limits for status `description` and `context`.
- **TBD:** conditional requests (ETag) on the GitLab REST API.
- **TBD:** whether an `ms-git-repos` commit status alone satisfies its merge policy (the design posts both statuses).
- **TBD:** whether `ms-git-repos` exposes fetchable pull request refs. Until then, polling builds from the source branch, and pull requests from forks are skipped ([TD-31](tech-debt.md#register)).
- **TBD:** whether GitLab needs the Maintainer role to post statuses on protected branches.
- **TBD:** the source address ranges of the `ms-git-repos` cloud host.
- **TBD:** paging of the pull request list for repositories with more than 100 open pull requests.
- **TBD:** host rate limits on git protocol traffic.
- **TBD:** whether a pull request run builds the head commit or a merge result. Statuses always go on the head commit.
- **TBD:** whether closing a pull request cancels its running run.
- Tracked in [tech-debt.md](tech-debt.md#register): TD-21 (webhook-mode catch-up), TD-28 (polling latency and batching), TD-29 (no GitHub check runs), TD-30 (`generic-git` reports no status), TD-31 (`ms-git-repos` fork pull requests and iteration statuses).
