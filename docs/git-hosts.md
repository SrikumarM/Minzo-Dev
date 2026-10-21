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
- A connection without a webhook secret never accepts a delivery, in any mode. The connection form warns when `triggerMode` is `webhook` or `both` and no secret is set.
- In `webhook` mode a delivery that never arrives is lost, unless the host redelivers it or a user queues the run by hand. This is [TD-21](tech-debt.md#register). `both` mode closes the gap.
- A run started from a poll is the same as one started from a webhook: same filters, same `Build.Reason`, same variables. The only differences are latency and batching ([section 3.4](#34-polling-compared-with-webhooks)).

When the host cannot reach the server, the preferred fix is a reverse proxy that publishes only the webhook path ([section 8](#8-reaching-the-server-through-a-dmz-proxy)). It keeps runs starting within seconds and costs no API calls. Use `poll` only where no inbound path is allowed.

## 3. Polling

### 3.1 What is polled

The poll set is every repository that meets both conditions:

- its connection has `triggerMode` `poll` or `both`;
- a pipeline uses it as its own repository, or a repository resource with a `trigger` uses it ([yaml-reference.md](yaml-reference.md#repository-resources)).

Which YAML revision defines the repository resources in the poll set is **TBD**. Until it is settled, only the pipeline file on the default branch should count, so a branch or pull request cannot add repositories to the poll set and spend the connection's API budget.

Each repository in the set has one `repo_poll_state` row: connection, repository, `next_poll_at`, `claimed_until`, last result and last error.

### 3.2 One poll

```mermaid
sequenceDiagram
    autonumber
    participant P as Poller (any replica)
    participant DB as PostgreSQL
    participant H as Git host
    participant W as Trigger worker (any replica)
    participant M as Git mirror
    P->>DB: claim due repo_poll_state row (SKIP LOCKED), set lease
    P->>H: git ls-remote --heads --tags (outbound HTTPS)
    P->>H: list open pull requests (host API)
    loop each ref or pull request whose state differs from repo_refs
        P->>DB: record the change (repo_refs + trigger_events, section 4)
    end
    P->>DB: next_poll_at = now + interval ± 10 %
    W->>DB: claim trigger_events row (SKIP LOCKED), set lease
    W->>M: fetch the ref or pull request head
    W->>DB: compile, match filters, create runs, mark row processed
```

1. **Claim.** Any replica claims a row whose `next_poll_at` has passed, with `FOR UPDATE SKIP LOCKED` ([ADR 0006](adr/0006-scheduler-leader-skip-locked.md) pattern). It sets a lease (`claimed_until`) and commits. If the replica dies, the lease expires and another replica polls the repository.
2. **Branches and tags.** `git ls-remote --heads --tags <url>` with the connection's credentials. It lists refs and their SHAs and fetches no objects. The result is compared with `repo_refs`. A new, moved or deleted ref is a change.
3. **Pull requests.** On `github`, `gitlab` and `ms-git-repos`, the server lists open pull requests through the host API (table below), reading every page. A pull request change is one of:
   - a new pull request;
   - a new head SHA;
   - a draft marked ready;
   - a new target branch;
   - a pull request missing from the complete list, which is recorded as closed. A reopened pull request then counts as new.

   A poll that cannot read every page records no closed pull requests in that poll.
4. **Record changes.** Each change is recorded as [section 4](#4-deduplication) describes. Any replica then processes the new `trigger_events` row: it fetches the mirror and enters the same trigger path as a webhook (compile at the SHA, match `trigger`, `pr` and resource filters, create runs). A deleted branch or tag, and a closed pull request, start no run.
5. **Finish.** `repo_poll_state` is updated and the next poll is set to `now + pollIntervalSeconds ± 10 %`. The jitter spreads polls of many repositories over the interval.

Each host call and each git command has a timeout shorter than the lease, so a hung host frees its worker. A poll that times out counts as a failed poll ([section 9](#9-failure-modes)).

| Host | Pull request list | Fields used | Source commit fetched through |
|---|---|---|---|
| `github` | `GET /repos/{owner}/{repo}/pulls?state=open&per_page=100` with `If-None-Match`; follow the `Link` header to the last page | `number`, `head.sha`, `head.ref`, `base.ref`, `draft`, `head.repo` | `refs/pull/<number>/head` |
| `gitlab` | `GET /projects/:id/merge_requests?state=opened&per_page=100`; follow `x-next-page` to the last page | `iid`, `sha`, `source_branch`, `target_branch`, `draft`, `source_project_id`, `target_project_id` | `refs/merge-requests/<iid>/head` |
| `ms-git-repos` | `GET …/pullrequests?searchCriteria.status=active`, paged with `$top` and `$skip` | `pullRequestId`, `lastMergeSourceCommit`, `sourceRefName`, `targetRefName`, `isDraft`, `forkSource` | The source branch. Same-repository pull requests only; pull requests from forks are skipped. Whether the host exposes fetchable pull request refs is **TBD** |

### 3.3 Baseline on the first poll

The first poll of a repository records its refs and open pull requests and starts no runs. This happens when a connection switches from `webhook` to `poll` or `both`, and when a new pipeline adds a repository to the poll set. So turning polling on never builds changes made before it was on. A switch between `poll` and `both` keeps the recorded state and takes no new baseline. In `both` mode, webhooks keep starting runs before and during the baseline.

In `poll` mode, deliveries are rejected at once. A push made between the switch and the first poll is therefore recorded in the baseline and not built. To switch from `webhook` to `poll` without that gap, switch to `both`, wait for the first poll, then switch to `poll`.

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

The webhook receiver and the poller record changes the same way, so a change seen by both starts one run.

`repo_refs` holds the last recorded state of each branch, tag and open pull request. For a branch or tag the state is its SHA, or deleted. For a pull request it is the head SHA, the draft flag and the target branch, or closed. Each webhook delivery and each poll sighting is handled in one transaction that locks that ref's row, inserting it when absent:

1. **Same state.** The new state equals the stored state. This is a duplicate, and nothing happens.
2. **Late delivery.** A webhook whose `before` SHA differs from the stored SHA, and whose new SHA is an ancestor of the stored SHA on the mirror. For a pull request, `before` is the previous head when the host sends one. The ref has already moved past it, so the delivery is dropped. A late delivery never moves a ref backwards or starts a second run. A rollback still counts, because its `before` equals the stored SHA. When the mirror lacks the stored SHA, the server fetches it first, outside the transaction, then handles the delivery.
3. **Otherwise.** The stored state becomes the new state, and a `trigger_events` row records the change.

`trigger_events` is also the work queue. Any replica claims an unprocessed row with `FOR UPDATE SKIP LOCKED` and a lease (`claimed_until`), and renews the lease while it fetches and compiles. Creating the runs and marking the row processed happen in one transaction, and a run is unique per event and pipeline. If a replica dies mid-way, its lease expires and another replica processes the row; the uniqueness rule stops a second set of runs. This works the same in `webhook` mode.

| Sequence | Result |
|---|---|
| Webhook for `main` at `B`, then a poll sees `B` | One run |
| A poll sees `B`, then the webhook for `B` arrives late | One run (same state) |
| Pushes `B` then `C`; a poll records `C` before the webhook for `B` arrives | One run of `C`. The `B` delivery is late and dropped |
| The webhook is lost; the server was down | In `both` mode, the next poll after restart starts a run of the newest SHA. In `webhook` mode, the push is lost |
| `main` is force-pushed back to an earlier SHA `A`, even within minutes | A run of `A` |
| A tag is deleted and pushed again at the same SHA | A run: the deletion was recorded, so the push is a new state |
| A draft pull request is marked ready, same head SHA | A run, when `pr.drafts` is `false` |
| A pull request is retargeted, then retargeted back | A run each time |

## 5. Status reporting

### 5.1 What is reported

For each run on a `github`, `gitlab` or `ms-git-repos` connection with `reportStatus` on, the server posts the run's state to the host. `reportStatus` is on by default and can be switched off per connection with `connections.manage`. `generic-git` never reports; setting `reportStatus` on it returns `400 bad_request`.

| Item | Rule |
|---|---|
| Check name | `ci/<statusName>`. `statusName` is a pipeline field. It defaults to the pipeline name at creation and is editable with `pipelines.manage`. Renaming the pipeline does not change it |
| Uniqueness | `statusName` is unique among the pipelines that build the same host repository through a `github`, `gitlab` or `ms-git-repos` connection, whether or not that connection reports. Repositories are compared after normalizing: lowercase host and path, no trailing `.git`. A create or edit that collides returns `409 conflict`, so two pipelines never write one required check, even after reporting is switched on later |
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
- **Neutral pass.** No run is created. The status lets the pull request merge, so a required check does not block a change it does not apply to. For status ownership, a neutral pass counts as that pull request's result ([section 5.3](#53-one-status-when-several-runs-share-a-commit)).
- **Expired approval.** An expired approval skips its stage ([environments-and-approvals.md](environments-and-approvals.md#6-reject-and-timeout)). In a pull request run that reports `failure`, so waiting out an approval never turns the required check green. Push runs report their result as usual.
- **Drafts.** With `pr.drafts: false`, a draft pull request gets no run and no status. Marking it ready starts the run.

Reporting never delays or changes a run. Runs move on whether or not a post succeeds.

### 5.3 One status when several runs share a commit

Several runs of one pipeline can build the same commit: a push run and a pull request run from one push, a manual run, a re-run. Several pull requests can also share one head commit. On GitHub and GitLab they all write the same `ci/<statusName>` on that commit, so the server computes one status for it:

1. **Pull request result.** For each open pull request whose head is the commit, its result is its newest started pull request run, or its neutral pass when that is newer. A re-run replaces only its own pull request's earlier result, so a re-run can clear an earlier failure.
2. **Pull requests outrank other runs.** When at least one pull request has a result on the commit, the status is the worst of those results: failure over pending over success. Push and manual runs on that commit are not posted.
3. **No pull request result.** Otherwise the newest started run of the pipeline on the commit owns the status.
4. A state change that does not change the computed status is not posted.

| Example on one commit | Status shows |
|---|---|
| Push run fails, then the pull request run passes | success, from the pull request run |
| Pull request run fails, then a later push run passes | failure, from the pull request run |
| Pull request run fails; a user re-runs it and it passes | success, from the re-run |
| Push run fails; the pull request gets a neutral pass | success, from the neutral pass |
| Two pull requests share the head; one run fails, the other passes later | failure, the worse of the two |

The pull request status on `ms-git-repos` belongs to one pull request, so rule 2's worst-of applies only to the commit target there.

Until a pull request run or neutral pass exists, a push run's status on the head commit is what the host sees. In `poll` mode that lasts up to one interval. If a pull request delivery is lost in `webhook` mode, it lasts until the next change ([TD-21](tech-debt.md#register)).

### 5.4 Delivery through an outbox

`git_status_outbox` holds one row per connection, repository, commit, `statusName` and target. The target is the commit, or for `ms-git-repos` also the pull request.

1. Each change of the computed status upserts the row with the newest state and increments `state_version`. Older states that were never posted are dropped. The upsert also makes a stopped row due again.
2. Status workers on every replica claim due rows with `FOR UPDATE SKIP LOCKED`, set a lease (`claimed_until`) and commit. No row lock is held while the host answers, so run-state writes never wait on a slow host. Each post has a timeout shorter than the lease, so a post never lands after another worker has taken the row.
3. The worker posts the state. After the post, it marks the row delivered only if `state_version` is unchanged. Otherwise the row stays due and the newer state is posted next.
4. **Pull request target on `ms-git-repos`.** A row whose target is a pull request is posted only while its commit is still that pull request's head, as last recorded by a webhook or poll. When a newer head is recorded, the server drops the due pull request target rows of older commits. Their commit target rows are still posted. So a late success for an older commit never lands on the pull request after a newer commit was pushed.
5. Retries:

| Response | Action |
|---|---|
| `2xx` | Delivered |
| `409` (GitLab: concurrent update), `429`, `5xx`, network error | Retry with backoff from 10 s to 10 min, after `retry-after` when present |
| GitHub `403` with `x-ratelimit-remaining: 0` or `retry-after` | Rate limit: retry after `retry-after`, else `x-ratelimit-reset`, else 60 s |
| Other `4xx` (bad token, missing scope, unknown commit) | Stop. Record the error on the run and the connection |
| No success for 24 hours since the first failed attempt for the current `state_version` | Stop. Record the error |

A stopped row becomes due again on the next state change, and when the connection's token is replaced.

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

GitLab external statuses move only forward: `pending`, then `running`, then a final state. GitLab rejects `running` to `pending` and `pending` to `pending`. So the server posts GitLab `pending` only as the first state. Once `running` has been posted, GitLab stays at `running` while the run waits for an approval or a lock, and the description still changes. A post whose GitLab state and description equal the last delivered ones is skipped. This was read from GitLab's source, not tested against every supported version: **TBD**.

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
- The token used for polling and status reporting stays on the server. The compiler rejects, with a diagnostic, any step input that references a connection with `reportStatus` on or `triggerMode` `poll` or `both`, and the server never places such a connection in a job. A pull request author can edit the pipeline YAML, so without this rule a step could carry out a token that forges `ci/<statusName>`. Pipeline steps that call the host, such as `PullRequestComment@1` and `GitReleaseManage@1`, use a separate connection with only the scopes they need.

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
- Forward to the server over TLS and verify its certificate. Do not log request headers. GitLab and `ms-git-repos` deliveries carry their secret in a header.
- The server still verifies every delivery ([security.md](security.md#webhook-verification)). The address allowlist is a second layer, not a replacement.

```nginx
location /api/hooks/ {
    limit_except POST { deny all; }
    allow 34.74.90.64/28;
    allow 34.74.226.0/24;
    deny all;
    client_max_body_size 25m;
    proxy_pass https://ci.example.internal;
    proxy_ssl_verify on;
    proxy_ssl_trusted_certificate /etc/nginx/ci-internal-ca.pem;
    proxy_ssl_server_name on;
    proxy_ssl_name ci.example.internal;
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
| Replica dies during a poll, a post or trigger processing | Its lease expires; another replica takes the row. A run is unique per trigger event and pipeline, so no second run starts | Automatic |
| Commit no longer exists on the host (force push) | The post gets `404` or `422` and stops | None needed |
| Two replicas see the same change | The `repo_refs` row lock orders them; the second sees the same state and records nothing. One run starts | Automatic |

## 10. Metrics and alerts

| Metric | Type | Labels | Notes |
|---|---|---|---|
| `ci_git_polls_total` | counter | `connection`, `outcome` | `outcome`: `changed`, `unchanged`, `rate_limited`, `error` |
| `ci_git_poll_lag_seconds` | gauge | `connection` | Now minus the oldest due `next_poll_at`. Grows when workers cannot keep up |
| `ci_trigger_events_total` | counter | `source`, `outcome` | `source`: `webhook`, `poll`. `outcome`: `new`, `duplicate`, `late` |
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
- **TBD:** the default and largest page size of the `ms-git-repos` pull request list.
- **TBD:** whether a status posted to the target project of a GitLab merge request from a fork counts toward "Pipelines must succeed".
- **TBD:** which YAML revision defines the repository resources in the poll set ([section 3.1](#31-what-is-polled)).
- **TBD:** host rate limits on git protocol traffic.
- **TBD:** whether a pull request run builds the head commit or a merge result. Statuses always go on the head commit.
- **TBD:** whether closing a pull request cancels its running run.
- Tracked in [tech-debt.md](tech-debt.md#register): TD-21 (webhook-mode catch-up), TD-28 (polling latency and batching), TD-29 (no GitHub check runs), TD-30 (`generic-git` reports no status), TD-31 (`ms-git-repos` fork pull requests and iteration statuses).
