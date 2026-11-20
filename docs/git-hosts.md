# Git hosts: triggers and status reporting

> Status: connections, webhooks, polling, deduplication and the trigger queue (sections 1 to 4,
> 7.1 and 8) are implemented in milestone M6. Status reporting (sections 5 and 6) is implemented
> in M7; the approval and lock descriptions are posted since M10. Metrics (section 10) are not
> implemented yet.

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
11. [Listing repositories](#11-listing-repositories)
12. [Open items](#12-open-items)

## 1. Capabilities by connection kind

| Kind | Webhook | Poll branches and tags | Poll pull requests | Report status |
|---|---|---|---|---|
| `github` | Yes | Yes | Yes | Commit status |
| `gitlab` | Yes | Yes | Yes (merge requests) | Commit status, shown as an external pipeline |
| `ms-git-repos` | Yes; pull requests from forks are skipped | Yes | Yes, same-repository pull requests only | Pull request status and commit status |
| `generic-git` | Yes (HMAC), pushes only | Yes | No: there is no common pull request API | No: there is no common status API |

Every kind runs the same pipeline YAML with the same `trigger`, `pr` and resource filters. Only the transport differs.

A connection belongs to one project. Its `url` is the host's base address, `https` only; a pipeline or repository resource names the repository path under it, so one connection serves every repository its token can read:

| Kind | Connection URL | Repository path | Clone URL | Pull request API base |
|---|---|---|---|---|
| `github` | `https://github.com`, or a self-hosted server's address | `owner/repo` | `<url>/<path>.git` | `https://api.github.com` for `github.com`, else `<url>/api/v3` |
| `gitlab` | `https://gitlab.com`, or a self-hosted server's address | `group/app`, subgroups allowed | `<url>/<path>.git` | `<url>/api/v4` |
| `ms-git-repos` | The organization's address | Exactly `project/repo` | `<url>/<project>/_git/<repo>` | `<url>/<project>/_apis/git/repositories/<repo>` |
| `generic-git` | The git server's base address | Any path under it | `<url>/<path>` | None |

On `ms-git-repos` the connection URL carries the organization (`https://dev.azure.com/<organization>`) and the path is only `project/repo`; a path with the organization in it is refused, and a poll with such a path shows that message as Poll health.

A repository path may not be empty or start with `/`, and may not contain `..`, a backslash, `@`, `?`, `#`, `%` or a scheme. The clone URL must keep the connection's host. A repository is identified within its connection by its path without `.git` or slashes at either end, lowercased except on `generic-git`, so `Platform/App` and `platform/app` are one repository on the hosts that ignore case. Two connections that reach one host repository keep separate state and separate mirrors.

Git sends the connection's credentials in an `Authorization` header set through the environment, never in a URL or an argument:

| Kind | `auth` | Header git sends |
|---|---|---|
| `github` | `{"token"}` | Basic `x-access-token:<token>` |
| `gitlab` | `{"token"}` | Basic `oauth2:<token>` |
| `ms-git-repos` | `{"token"}` | Basic with an empty user name and the token |
| `generic-git` | `{"token"}`, `{"username", "password"}`, or nothing for a public repository | Bearer `<token>`, Basic, or none |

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

A `webhook` connection that has a pipeline older than 15 minutes and has never received a verified delivery is flagged "No webhook received" on the Connections screen ([ADR 0044](adr/0044-silent-webhook-connections-warn-and-suggest-poll.md)). It usually means the host cannot reach `CI_PUBLIC_URL`: a cloud host and a server on an internal network. Edit the connection and choose `poll` (or `both`, once the host can reach the server). Poll health then shows the last poll or its error. Remember the baseline ([section 3.3](#33-baseline-on-the-first-poll)): switching from `webhook` to `poll` records the refs as they are and builds nothing, so push again after the first poll.

When the host cannot reach the server, the preferred fix is a reverse proxy that publishes only the webhook path ([section 8](#8-reaching-the-server-through-a-dmz-proxy)). It keeps runs starting within seconds and costs no API calls. Use `poll` only where no inbound path is allowed.

## 3. Polling

### 3.1 What is polled

The poll set is every repository that meets both conditions:

- its connection has `triggerMode` `poll` or `both`;
- a pipeline uses it as its own repository, or a repository resource with a `trigger` uses it ([yaml-reference.md](yaml-reference.md#repository-resources)).

Repository resources count only from the pipeline file on the pipeline's default branch, as stored by the last rules refresh. A branch or pull request therefore cannot add repositories to the poll set and spend the connection's API budget. The server recomputes the set after every connection change, pipeline registration and rules refresh.

Each repository in the set has one `repo_poll_state` row: repository, `baselined`, `next_poll_at`, `claimed_until`, `last_poll_at`, `last_result` (`changed`, `unchanged`, `baseline`, `rate_limited` or `error`), `last_error` and the `etag` of the last pull request list. A repository that leaves the set loses its row; one that enters it starts unbaselined.

### Rules from the default branch

Rules that live outside the pushed commit come from the pipeline file on the default branch: the schedules, the repository-resource triggers, the pipeline-resource triggers and the poll set. `trigger` and `pr` filters come from the file at the changed commit.

- Registering a pipeline queues a `refresh` event. Each push to the default branch refreshes the rules of the pipelines on that repository before it is matched.
- A refresh reads the file at the default branch's SHA in `repo_refs`, or at the head of a fresh fetch while nothing is recorded for that branch. A refresh already at that SHA does nothing. The rules are written only while the branch still holds the SHA that was read; otherwise the refresh starts again at the new SHA. Two refreshes in either order therefore end on the newest file.
- A missing file clears the rules. A file whose trigger keys do not read keeps the previous rules and stores the error. A default branch the host does not have stores an error. A deleted default branch keeps the previous rules.
- An invalid cron, a repository trigger on a missing or non-git connection or with an invalid path, and a repository trigger on the pipeline's own repository are reported in the same error and left out; the other rules apply. An invalid cron stays in the stored list, so the positions of the other schedules do not change.
- A refresh that cannot reach the host is retried; after 10 attempts it stores the error and keeps the previous rules.
- The error shows as `rulesError` on the pipeline ([api/rest.md](api/rest.md#get-apiprojectsppipelines)).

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

1. **Claim.** Any replica claims the most overdue row whose `next_poll_at` has passed and whose connection is not rate limited, with `FOR UPDATE SKIP LOCKED` ([ADR 0006](adr/0006-scheduler-leader-skip-locked.md) pattern). It sets a 2-minute lease (`claimed_until`) and commits. If the replica dies, the lease expires and another replica polls the repository. Each poll runs under a 90 s deadline, inside the lease. An idle poller looks for a due repository again after 1 s.
2. **Branches and tags.** The poller first reads the database time, then runs `git ls-remote --heads --tags <url>` with the connection's credentials. It lists refs and their SHAs and fetches no objects; a tag shows its raw target, which is the tag object of an annotated tag. The result is compared with `repo_refs`. A new, moved or deleted ref is a change.
3. **Pull requests.** On `github`, `gitlab` and `ms-git-repos`, the server lists open pull requests through the host API (table below), reading every page. A pull request change is one of:
   - a new pull request;
   - a new head SHA;
   - a draft marked ready;
   - a new target branch;
   - a pull request missing from the complete list, which is recorded as closed. A reopened pull request then counts as new.

   A poll that cannot read every page records no pull request change in that poll, so it records no closed pull requests either; its branch and tag changes are still recorded, and its result is `error`. A `304` to `If-None-Match` means the list is unchanged. A poll that fails after reading the list keeps the previous `ETag`, so the next poll reads the list in full instead of getting a `304` for changes it never recorded.
4. **Record changes.** Each change is recorded as [section 4](#4-deduplication) describes, in its own transaction. The first poll of a repository records the state without events ([section 3.3](#33-baseline-on-the-first-poll)). A poll that recorded a change wakes the queue workers of its replica. Any replica then processes the new `trigger_events` row: it fetches the mirror and enters the same trigger path as a webhook (read the file at the SHA, match `trigger`, `pr` and resource filters, compile, create runs). A deleted branch or tag, and a closed pull request, start no run.
5. **Finish.** `repo_poll_state` is updated with `last_poll_at`, `last_result` and `last_error`, and the next poll is set to `now + pollIntervalSeconds ± 10 %`. The jitter spreads polls of many repositories over the interval. A rate limit moves the next poll past the time the host gave.

Each host call and each git command runs under the poll's deadline, shorter than the lease, so a hung host frees its worker. A poll that times out counts as a failed poll ([section 9](#9-failure-modes)).

| Host | Pull request list | Fields used | Source commit fetched through |
|---|---|---|---|
| `github` | `GET /repos/{owner}/{repo}/pulls?state=open&per_page=100`; follow the `Link` header to the last page. Only the first page is sent `If-None-Match`, and the `ETag` is kept only when the list fits one page, because a later page can change while the first stays the same | `number`, `head.sha`, `head.ref`, `base.ref`, `draft`, `head.repo`, `base.repo` | `refs/pull/<number>/head` |
| `gitlab` | `GET /projects/:id/merge_requests?state=opened&per_page=100&page=n`, with the project path, without a trailing `.git`, as `:id`; follow `x-next-page` to the last page | `iid`, `sha`, `source_branch`, `target_branch`, `draft`, `source_project_id`, `target_project_id` | `refs/merge-requests/<iid>/head`. GitLab deletes it 14 days after the merge request closes |
| `ms-git-repos` | `GET <url>/<project>/_apis/git/repositories/<repo>/pullrequests?searchCriteria.status=active&$top=100&$skip=n&api-version=7.1`, until a page holds fewer than 100 | `pullRequestId`, `lastMergeSourceCommit`, `sourceRefName`, `targetRefName`, `isDraft`, `forkSource` | The source branch, because the host documents no head ref. Same-repository pull requests only; pull requests from forks are skipped ([TD-31](tech-debt.md#register)). Whether the host exposes fetchable pull request refs is **TBD** |

A pull request is a fork on `github` when its head and base repositories differ, or the head repository is gone; on `gitlab` when the source and target projects differ. The server keeps a pull request's head in its mirror under `refs/ci/pr/<number>`, fetched on demand.

### 3.3 Baseline on the first poll

The first poll of a repository records its refs and open pull requests and starts no runs. Its `last_result` is `baseline`. This happens when a connection switches from `webhook` to `poll` or `both`, when a new pipeline adds a repository to the poll set, and when a connection's `url` changes. So turning polling on never builds changes made before it was on. A switch between `poll` and `both` keeps the recorded state and takes no new baseline. A URL change keeps `repo_refs` but marks the connection's repositories unbaselined, so the next poll takes a new baseline instead of building the whole history.

Branches and tags are baselined separately from pull requests. A first poll whose pull request list fails, for example because the token lacks pull request read access, still records the branch and tag baseline, so later pushes start runs. The open pull requests are baselined, not built, by the first poll that reads the list in full.

In `both` mode, webhooks keep starting runs before and during the baseline. A webhook recorded while the baseline poll runs wins, because the poll's reading is older. One gap remains: a push whose webhook is still in flight when the first poll reads the host is recorded by the baseline, and the late webhook then matches the stored state, so that push starts no run. The window is seconds, and only when polling is switched on. It is not closed; queue the run by hand if a push goes missing at switch-over.

In `poll` mode, deliveries are rejected at once. A push made between the switch and the first poll is therefore recorded in the baseline and not built. To switch from `webhook` to `poll` without that gap, switch to `both`, wait for the first poll, then switch to `poll`.

### 3.4 Polling compared with webhooks

| Aspect | Webhook | Poll |
|---|---|---|
| Latency | Seconds | Up to one interval, plus jitter |
| Several pushes to one branch | One run per push, or one `BatchedCI` run with `batch: true` | Pushes within one interval start one run of the newest SHA, with `Build.Reason` = `IndividualCI` |
| Push path filters | Files changed between the push's `before` and `after` SHAs | Files changed between the last seen SHA and the new one |
| New branch, or a force push whose new SHA does not descend from the old one | Files changed since the merge base with the default branch. With no merge base, or when the default branch already holds the new SHA (a push of the default branch itself, or a tag on it), every path matches | Same |
| Pull request path filters | The whole pull request diff: merge base with the target branch to the head commit | Same |
| Tags | A pushed tag | A new or moved tag |

Pull request path filters always use the whole pull request diff. Without that rule, a push that changes only an excluded path on top of a failing commit would look excluded. The neutral pass ([section 5.2](#52-when-statuses-are-posted)) would then turn the required check green.

Path filters on a repository resource's `trigger` follow the push rows of the table, except that a new branch or a force push of the resource repository has no merge base to use, so every path matches ([TD-45](tech-debt.md#register)).

### 3.5 Interval and rate limits

- `pollIntervalSeconds` defaults to 60. The floor is 30; the API rejects a lower value.
- `CI_GIT_POLL_WORKERS` (default 4, 1 to 64) caps concurrent polls per replica ([configuration.md](configuration.md)).
- Each poll of a repository costs one `git ls-remote` and, on hosts with pull requests, one pull request list call.

| Host | Budget | Effect at the 60 s default |
|---|---|---|
| `github` | 5,000 REST requests per hour per token. A `304` answer to `If-None-Match` does not count. Self-hosted GitHub servers have rate limits off by default | At most 60 list calls per repository per hour, mostly `304`. 50 repositories on one token fit |
| `gitlab` | 2,000 API requests per minute per user on GitLab.com. Conditional requests (ETag) on the REST API: **TBD**, so assume every call counts | Far under the limit |
| `ms-git-repos` | Throttling by a per-identity usage budget, not a request count. The host sends `Retry-After` | Repositories that share one token share one budget. Raise the interval for large sets (automatic scaling: **TBD**) |

Git protocol traffic (`ls-remote`, fetch) is not part of the REST budgets above. Host limits on git protocol traffic: **TBD**.

A response is rate-limited when it is a `429`, or a `403` that carries `x-ratelimit-remaining: 0` or `retry-after`. The poller then holds back until `retry-after`, else until `x-ratelimit-reset` (or `ratelimit-reset`), else 60 s ahead. A successful answer with `retry-after` holds back the same way. The limit belongs to the token, so the poller sets the connection's `rate_limited_until`: no repository of that connection is polled before then, and the repository's `next_poll_at` moves past it. A poll whose list call was refused records `last_result` `rate_limited`.

## 4. Deduplication

The webhook receiver and the poller record changes the same way, so a change seen by both starts one run.

`repo_refs` holds the last recorded state of each branch, tag and pull request of a repository. For a branch or tag the state is its SHA (for a tag, the raw target, which is the tag object of an annotated tag), or deleted. For a pull request, keyed by its number, it is the head SHA, the draft flag and the target branch, or closed. Each webhook delivery, poll reading and check reading is handled in one transaction that locks that ref's row, inserting it without a state when absent:

1. **Same state.** The new state equals the stored state. This is a duplicate, and nothing happens.
2. **Ambiguous webhook.** A webhook change that does not follow the stored state may be late, a force push or a recreate. The receiver does not guess and never fetches inside the host's request. It queues a `check` event and changes nothing. A worker then asks the host what it holds now (`git ls-remote` of the branch or tag, or of the pull request's head ref, [section 3.2](#32-one-poll)) and records that reading. A webhook change follows the stored state when:
   - for a branch or tag, its `before` equals the stored SHA, or nothing is stored yet. A deleted ref stores no SHA, so a recreate, which has no `before`, follows it;
   - for a pull request, its head equals the stored head (a change of the draft flag, the target or the open state), its `before` equals the stored head, or no open state is stored. `before` is the previous head when the host sends one; `ms-git-repos` never does.
3. **Old reading.** A poll or check reading takes the database time before it asks the host, and is dropped when the row was updated after that time. A webhook that landed during the poll therefore wins, and a reading never moves a ref backwards. A dropped check reading that differs from the stored state queues another `check`, so the stored state always ends at the host's head.
4. **Otherwise.** The stored state becomes the new state, and a `ref` event records the change in `trigger_events`. The first poll of a repository stores the state without an event ([section 3.3](#33-baseline-on-the-first-poll)).

A delivery id is stored in the same transaction as the changes it records, so a delivery that failed can be delivered again within the 10-minute replay window. A webhook delivery looks up only the delivering connection's repositories; a change naming any other path records nothing.

`trigger_events` is also the work queue, with five kinds: `ref` (a recorded change), `check` (an ambiguous delivery to resolve), `refresh` (read one pipeline's default-branch rules, [section 3.1](#rules-from-the-default-branch)), `schedule` (a cron firing) and `run_finished` (a run reached its final status). Any replica claims the oldest unprocessed row with `FOR UPDATE SKIP LOCKED` and a 2-minute lease (`claimed_until`), and renews the lease while it fetches and compiles. Each replica runs two queue workers. An idle worker looks again after 1 s; a webhook, a poll or a new pipeline that queued an event wakes the workers of its own replica at once.

- Each pipeline's run is created in its own transaction, and a run is unique per event, pipeline and branch. If a replica dies mid-way, its lease expires and another replica processes the row; the uniqueness rule stops a second run. This works the same in `webhook` mode.
- A problem inside one pipeline, such as a pin failure, a missing pool or an unreadable template, becomes that pipeline's failed run and never blocks the others.
- A failed event is retried after 10 s, doubling up to 5 min. A `check` retries until the host answers. Any other kind gives up after 10 attempts: when the event's repository is still out of reach, each pipeline it concerns gets a failed run that names the error, so nothing is dropped silently. The event keeps its last error.

A `ref` event of a branch, tag or pull request is matched against:

- every pipeline whose own repository it is, by the `trigger` or `pr` rules of the pipeline file at the changed commit. A push starts an `IndividualCI` run; a pull request starts a `PullRequest` run of its head commit ([yaml-reference.md](yaml-reference.md#pr));
- every pipeline whose default-branch rules hold a repository-resource `trigger` on that repository. Such a run is a `ResourceTrigger` run. Pull requests on a resource repository start nothing.

A deleted branch or tag, a closed pull request, and a commit without the pipeline file start no run. A file that does not parse, or that fails to compile, gives a run that is already finished with result `Failed` and carries the diagnostics.

| Sequence | Result |
|---|---|
| Webhook for `main` at `B`, then a poll sees `B` | One run |
| A poll sees `B`, then the webhook for `B` arrives late | One run (same state) |
| Pushes `B` then `C`; a poll records `C` before the webhook for `B` arrives | One run of `C`. The `B` delivery is ambiguous; its check finds `C`, the same state |
| Webhooks `A`→`B` and `B`→`C` arrive in reverse order | One run, of `C`. `C` is ambiguous and its check records `C`; `B` is then ambiguous and its check finds `C` |
| `B`→`C` arrives first and queues a check; `A`→`B` lands while the check reads the host | Runs of `B` and `C`. The check's reading is older than `B`, so it is dropped and queues another check, which records `C` |
| A poll reads `B`, but a webhook records `C` before the poll writes | The poll records nothing; one run of `C` |
| The webhook is lost; the server was down | In `both` mode, the next poll after restart starts a run of the newest SHA. In `webhook` mode, the push is lost |
| `main` is force-pushed back to an earlier SHA `A`, even within minutes | A run of `A`: the push's `before` is the stored SHA |
| A tag is deleted and pushed again at the same SHA | A run: the deletion was recorded, so the push is a new state |
| A draft pull request is marked ready, same head SHA | A run, when `pr.drafts` is `false` |
| A pull request is pushed to `C`, then a late "ready" delivery carries the old head `B` and no `before` | The head stays at `C`: the delivery is ambiguous and its check reads `C` |
| A pull request is retargeted, then retargeted back | A run each time |
| A delivery signed with one connection's secret names a repository of another connection | Nothing is recorded; the answer is `202` |

## 5. Status reporting

### 5.1 What is reported

For each run on a `github`, `gitlab` or `ms-git-repos` connection with `reportStatus` on, the server posts the run's state to the host. `reportStatus` is on by default and can be switched off per connection with `connections.edit`. `generic-git` never reports; setting `reportStatus` on it returns `400 bad_request`.

| Item | Rule |
|---|---|
| Check name | `minzo/<statusName>`. `statusName` is a pipeline field. It defaults to the pipeline name at creation and cannot be changed afterwards ([TD-79](tech-debt.md#register)) |
| Uniqueness | `statusName` is unique among the pipelines that build the same host repository through a `github`, `gitlab` or `ms-git-repos` connection, whether or not that connection reports. Repositories and names are compared after normalizing: lowercase host, path and `statusName`, no trailing `.git`. A pipeline create, or a connection URL change, that collides returns `409 conflict`, so two pipelines never write one required check, even after reporting is switched on later |
| Commit | A pull request run reports on the pull request's head commit, `System.PullRequest.SourceCommitId` ([variables.md](variables.md)). Every other run reports on the commit it built, `Build.SourceVersion`. A run without a commit, and a redeploy run, is never reported |
| Repository | The pipeline's own repository only. Repository resources get no status |
| Link | `<CI_PUBLIC_URL>/runs/<id>`, the run page of the run that owns the status ([web-ui.md](web-ui.md#6-run)). A neutral pass has no link |
| Description | A fixed template: `Queued`, `Running`, `Waiting for approval: <environment>`, `Waiting for lock: <environment>`, `Succeeded`, `Succeeded with issues`, `Failed: <stage>`, `Failed`, `Canceled`, `Approval expired`, `Compile failed`, `No changed path matched the filters`. Never variable values, parameters or log text. Cut to 140 characters (GitHub's limit: **TBD**; GitLab allows 255). The approval and lock descriptions are posted since M10 |

`statusName` cannot be changed after creation. To rename the check, register a new pipeline and update the branch protection with it.

### 5.2 When statuses are posted

| Run event | Posted state |
|---|---|
| Run queued, or a run from a fork waiting for authorization | pending, `Queued` |
| Run started, no job started yet | pending, `Queued` |
| First job starts | running (pending on GitHub and `ms-git-repos`), `Running` |
| Only waiting manual stages, and the stages after them, are left | pending, `Running` once a job has started, else `Queued` |
| No job of the run is running, and a stage waits for an approval or an exclusive lock | pending, `Waiting for approval: <environment>` when any stage waits for an approval, else `Waiting for lock: <environment>`. The first such stage in plan order names the environment |
| Run completes | The final state ([section 6](#6-status-states-and-apis-per-host)): `Failed: <stage>` names the first failed stage in plan order. A run that failed outside its stages, such as an internal scheduler error, posts plain `Failed` |
| The pipeline fails to compile on a trigger | failure, `Compile failed` |
| A pull request matches `pr` branches, but its path filters exclude it | neutral pass, `No changed path matched the filters` |
| A pull request run in which an environment approval expired completes, and was not canceled | failure, `Approval expired` |

- **First job.** `Running` is posted when the scheduler starts the run's first job, not when an agent claims it, so no status write sits on the claim path.
- **Manual stages.** A run held only by manual stages stays `running` until a user starts them or cancels the run ([yaml-reference.md](yaml-reference.md#stages)). It posts pending, so a required check does not pass while a stage still waits.
- **Compile failure.** The server records a failed run with the diagnostics, so the status links to a page that shows them. If the root file cannot be parsed far enough to read `trigger` or `pr`, the event counts as a match for that pipeline. The author then sees the failure instead of a check that never appears.
- **Neutral pass.** No run is created. The status lets the pull request merge, so a required check does not block a change it does not apply to. A pull request from a fork never gets one, because its filters come from its own head: it gets a run that waits for authorization instead ([security.md](security.md#pull-requests-from-forks)). For status ownership, a neutral pass counts as that pull request's result ([section 5.3](#53-one-status-when-several-runs-share-a-commit)).
- **Expired approval.** An expired approval skips its stage ([environments-and-approvals.md](environments-and-approvals.md#6-reject-and-timeout)). In a pull request run that reports `failure`, so waiting out an approval never turns the required check green. Push runs report their result as usual.
- **Drafts.** With `pr.drafts: false`, a draft pull request gets no run and no status. Marking it ready starts the run.
- **Canceled runs.** A run canceled by a user, or by `pr.autoCancel` after a new push, a close or a merge ([yaml-reference.md](yaml-reference.md#pr)), reports `canceled` once it completes, when it owns its commit's status.

Reporting never delays or changes a run. Runs move on whether or not a post succeeds. When the status cannot be computed, the run is marked and the scheduler computes it again on its next tick.

**Reruns.** A rerun of a stage ([api/rest.md](api/rest.md#post-apirunsidstagesnamererun), since M14e) reopens a completed run. The server computes its status again when it reopens, so the host sees the commit go back to `pending`, and again when the run completes, so it ends on the new result. A host never keeps a result the run no longer has. The commit's owning run is decided as in 5.3, so a newer run that owns the commit is not touched by an older run's rerun. The `run_finished` trigger event, which a pipeline resource trigger waits for, is queued the first time a run completes only; a later completion queues `run_waiting`, so a pipeline never fires twice for one run ([TD-129](tech-debt.md#register)).

### 5.3 One status when several runs share a commit

Several runs of one pipeline can build the same commit: a push run and a pull request run from one push, a manual run, a re-run (a redeploy takes no part). Several pull requests can also share one head commit. On GitHub and GitLab they all write the same `minzo/<statusName>` on that commit, so the server computes one status for it whenever one of those runs changes state:

1. **Pull request result.** For each open pull request whose recorded head is the commit, its result is its newest pull request run of the pipeline on that commit, or its neutral pass when that is newer. A re-run replaces only its own pull request's earlier result, so a re-run can clear an earlier failure.
2. **Pull requests outrank other runs.** When at least one pull request has a result on the commit, the status is the worst of those results: `failed` and `canceled`, then `pending` and `running`, then `succeeded` and the neutral pass. Among equal results, the lowest pull request number owns the status. Push and manual runs on that commit are not posted.
3. **No pull request result.** Otherwise the newest run of the pipeline on the commit owns the status.
4. **Forks.** A run from a fork that no user authorized, whether it still waits, was canceled before authorization or failed to compile, counts only when nothing else on the commit has a result: no other pull request and no other run. An unreviewed fork therefore cannot hold back or fail another pull request's check on a shared head ([security.md](security.md#pull-requests-from-forks)).
5. A state change that does not change the computed state or description is not posted. When only the owner changes, the row moves to the new run without a post, and the host keeps the link it has.

| Example on one commit | Status shows |
|---|---|
| Push run fails, then the pull request run passes | success, from the pull request run |
| Pull request run fails, then a later push run passes | failure, from the pull request run |
| Pull request run fails; a user re-runs it and it passes | success, from the re-run |
| Push run fails; the pull request gets a neutral pass | success, from the neutral pass |
| Two pull requests share the head; one run fails, the other passes later | failure, the worse of the two |
| A fork's pull request run waits for authorization; a push run on the same commit passes | success, from the push run |

The pull request status on `ms-git-repos` belongs to one pull request, so rule 2's worst-of applies only to the commit target there. Each open pull request whose head is the commit and that has a result gets its own pull request status.

Until a pull request run or neutral pass exists, a push run's status on the head commit is what the host sees. In `poll` mode that lasts up to one interval. If a pull request delivery is lost in `webhook` mode, it lasts until the next change ([TD-21](tech-debt.md#register)).

### 5.4 Delivery through an outbox

`git_status_outbox` holds one row per connection, repository, commit, `statusName` and target. The target is the commit, or, on `ms-git-repos`, also each pull request.

1. Each change of the computed state or description upserts the row with the newest state and increments `state_version`. Older states that were never posted are dropped. The upsert also makes a stopped row due again and starts its retries afresh.
2. Two status workers on every replica claim due rows with `FOR UPDATE SKIP LOCKED`, set a 60 s lease (`claimed_until`) and commit. No row lock is held while the host answers, so run-state writes never wait on a slow host. Each post has a 20 s timeout, shorter than the lease, so a post never lands after another worker has taken the row. An idle worker looks again after 1 s; a status change on the same replica wakes it at once. Rows of a connection that is rate limited are not claimed.
3. The worker posts the state. After the post, it marks the row delivered only if `state_version` is unchanged. Otherwise the row stays due and the newer state is posted next.
4. **Pull request targets.** A pull request target row is posted only while its commit is still that pull request's head, as last recorded by a webhook or poll. When a newer head is recorded, the server deletes the undelivered pull request target rows of older commits. Their commit target rows are still posted, and the old commit's status is not computed again. So a late success for an older commit never lands on the pull request after a newer commit was pushed. Only `ms-git-repos` has pull request target rows.
5. Retries:

| Response | Action |
|---|---|
| `2xx` | Delivered |
| GitLab `400` that refuses the state change | Counted as delivered and logged ([section 6](#6-status-states-and-apis-per-host), [TD-49](tech-debt.md#register)) |
| `409` (GitLab: concurrent update), `5xx` | Retry with backoff: 10 s, doubling with each attempt up to 10 min, or later when the answer has `retry-after` |
| `429`, or a `403` with `x-ratelimit-remaining: 0` or `retry-after` (GitHub's rate limit) | Rate limit. Retry after `retry-after`, else `x-ratelimit-reset`, else 60 s, and never sooner than the backoff. Every row of the connection waits until then, because the limit belongs to the token |
| Network error or post timeout | Retry with backoff. Every row of the connection waits until then, so one unreachable host cannot hold both workers while other connections wait |
| Other `4xx` (bad token, missing scope, unknown commit), or a connection whose credentials cannot be opened | Stop. Record the error |
| No success for 24 hours since the first failed attempt for the current `state_version` | Stop. Record the error as `no success for 24 hours: <error>` |

A stopped row becomes due again on the next state change, and when the connection's credentials are replaced (`PATCH` with `auth`).

Coalescing keeps posts far under GitHub's limit of 1,000 statuses per commit and context.

A failed delivery shows in the run's `gitStatus` ([api/rest.md](api/rest.md#get-apirunsid)), the connection's `statusState` ([api/rest.md](api/rest.md#apiconnections)) and on the run page ([web-ui.md](web-ui.md#6-run)). Housekeeping deletes delivered rows older than 30 days.

### 5.5 Switching reporting off

With `reportStatus` off, the server writes no outbox rows for that connection and deletes its undelivered rows, due or stopped. A row that a worker had already claimed is not posted: the worker marks it delivered. Statuses already on the host stay there. A pending status stays pending, so the admin also removes the check from branch protection.

## 6. Status states and APIs per host

| Run state | Platform state (`gitStatus.state`) | `github` | `gitlab` | `ms-git-repos` |
|---|---|---|---|---|
| Queued, waiting for authorization, or waiting for an approval or a lock | `pending` | `pending` | `pending` | `pending` |
| Running | `running` | `pending` | `running` | `pending` |
| `Succeeded`, `SucceededWithIssues` | `succeeded` | `success` | `success` | `succeeded` |
| `Failed`, compile failure, approval expired in a pull request run | `failed` | `failure` | `failed` | `failed` |
| `Canceled` | `canceled` | `error` | `canceled` | `error` |
| Neutral pass | `neutral` | `success` | `success` | `notApplicable` |

GitLab external statuses move only forward: `pending`, then `running`, then a final state. GitLab rejects `running` to `pending` and `pending` to `pending`. So the server posts GitLab `pending` only as the first state. Once `running` has been posted, a later `pending`, such as a run held by a manual stage or, from M10, an approval or a lock, is posted as `running` with the new description. A post whose GitLab state and description equal the last delivered ones is skipped and the row counts as delivered. A GitLab `400` whose message says `Cannot transition status` counts as delivered and is logged: GitLab has stored the new description. These rules were read from GitLab's source, not tested against a live GitLab ([TD-49](tech-debt.md#register)).

GitLab's `skipped` is not used for the neutral pass. With "Pipelines must succeed" on, a skipped pipeline blocks the merge unless a maintainer also turns on "Skipped pipelines are considered successful".

| Host | Call | Name and limits |
|---|---|---|
| `github` | `POST /repos/{owner}/{repo}/statuses/{sha}` with `state`, `target_url`, `description`, `context` | `context` = `minzo/<statusName>`. At most 1,000 statuses per commit and context. Length limits of `description` and `context`: **TBD** |
| `gitlab` | `POST /projects/:id/statuses/:sha` with `state`, `name`, `target_url`, `description`, `ref` | `name` = `minzo/<statusName>`. `ref` = the branch or tag name, without `refs/heads/` or `refs/tags/`; for a pull request run, the pull request's source branch. `name`, `target_url`, `description` and `ref` are at most 255 characters each. Each post creates or updates an external pipeline, which "Pipelines must succeed" counts |
| `ms-git-repos` | The commit target: `POST …/commits/{sha}/statuses`. Each pull request target: `POST …/pullRequests/{id}/statuses`. `api-version=7.1` | `context` = `{"genre": "minzo", "name": "<statusName>"}`, so the policy reads it as `minzo/<statusName>`. The merge policy reads pull request statuses; whether a commit status alone satisfies it: **TBD**. Pull request statuses are posted without an iteration ([TD-31](tech-debt.md#register)) |

## 7. Host setup

### 7.1 Tokens

Give each connection the token with the least reach that still does the job.

| Host | Recommended token | Polling branches and tags | Polling pull requests | Reporting status |
|---|---|---|---|---|
| `github` | Fine-grained personal access token limited to the connected repositories | Contents: read | Pull requests: read | Commit statuses: write |
| `gitlab` | Project access token, or a dedicated bot user with access to only the needed projects. Role: Developer | `read_repository` | `read_api` | `api`, or the fine-grained "Commit Status" permission |
| `ms-git-repos` | Personal access token of a dedicated service account | `vso.code` | `vso.code` | `vso.code_status` |

- The pipeline YAML editor commits through the connection's token, so editing YAML in the web UI needs write access to code as well: Contents: write on `github`, `write_repository` on `gitlab`, `vso.code_write` on `ms-git-repos`. Leave it out and the editor's Save is refused by the host; users then commit the file themselves.
- Do not use classic GitHub tokens. Reading a private repository needs the full `repo` scope, which can also push to every repository the user can reach.
- Do not use a personal GitLab token with `api` scope for a real user. It can write through the API to every project that user can reach.
- On GitLab, Developers reportedly get `403` when posting statuses on protected branches. Whether Maintainer is required there: **TBD**.
- The token used for polling and status reporting stays on the server. The compiler rejects, with a diagnostic, any step input that references a git connection with `reportStatus` on or `triggerMode` `poll` or `both`, and the server never places such a connection in a job: since M7 the scheduler checks the step inputs again when it starts a job, and fails the job when one names such a connection. A pull request author can edit the pipeline YAML, so without this rule a step could carry out a token that forges `minzo/<statusName>`. Pipeline steps that call the host, such as `PullRequestComment@1` and `GitReleaseManage@1`, use a separate connection with only the scopes they need.
- Since Tier 3 batch T3-4 the token of such a separate connection reaches the job. A task input of type `connection:git` takes a `github`, `gitlab` or `ms-git-repos` connection that neither polls nor reports status (a `generic-git` connection has no host API, so the pipeline fails to compile), and the claim delivers its kind, URL and token, as for a registry connection. The claim checks the poll and status rule again, so a connection switched to polling or reporting after the job started fails the job with `ConnectionMissing`. A job of a run from a fork receives no connection ([security.md](security.md#pull-requests-from-forks)). The tasks call the host's API from the agent, so give the connection only what its task needs:

  | Task | `github` (fine-grained token) | `gitlab` | `ms-git-repos` |
  |---|---|---|---|
  | `PullRequestComment@1` | Pull requests: write, or Issues: write | `api` (the narrowest scope that writes notes), on a project access token | `vso.code_write` (pull request threads) |
  | `GitReleaseManage@1` | Contents: write | `api`, on a project access token | Not supported: the host has no releases |
  | `ReleaseAssetDownload@1` | Contents: read | `read_api` | Not supported: the host has no releases |

  Anyone who can change the pipeline file, including a pull request author on a same-repository branch, can run these tasks with that token. Limit it to the repositories the pipelines need.
- A pipeline file can reach every repository its connections' tokens can read. A repository resource names a path under the pipeline's own connection, or under any connection of the same project through `endpoint`, and the server fetches it, pins it and serves it to the run's jobs through the git proxy. Whoever can change the pipeline file, including a pull request author, can therefore read any repository those tokens reach. Limit each token to the repositories its pipelines need, and give repositories that only some pipelines may read a connection of their own, in a project of their own. A pipeline file cannot name a connection of another project.

### 7.2 Requiring the check

Run the pipeline once first, so the host has seen the check name.

| Host | Steps |
|---|---|
| `github` | Branch protection or a ruleset: require status checks, add `minzo/<statusName>`, keep the source as any source. The name appears in the list only after a status with it was posted in the last 7 days. The required check must pass on the latest commit of the pull request |
| `gitlab` | Settings, Merge requests: turn on "Pipelines must succeed". GitLab does not select by name: every status on the head commit must pass |
| `ms-git-repos` | Branch policies, Status checks, add a policy for `minzo/<statusName>` (genre/name). Set: Required; Policy applicability "Apply by default", so a pull request cannot complete before a status arrives; Reset conditions "Reset status whenever there are new changes"; Authorized account = the connection's account, so no other account can satisfy the policy |

The check was named `ci/<statusName>` before [ADR 0035](adr/0035-status-check-context-agenthall.md) and `agenthall/<statusName>` before [ADR 0054](adr/0054-minzo-status-check-context.md); a host rule that still requires either name is never satisfied and must be changed to `minzo/<statusName>` ([configuration.md](configuration.md#upgrading-to-the-minzo-check-name)). Neither old name is posted any more.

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
| Git host down or unreachable | Polls fail and are retried at the next interval. Queued changes are retried with backoff; after 10 attempts each pipeline they concern gets a failed run that names the error. `check` events retry until the host answers. A manual queue answers `502 bad_gateway`. Status posts retry with backoff. Runs already compiled continue from the mirror of a replica that holds their commits; a replica that lacks one answers the git proxy with `404` | Automatic once the host is back. Queue a failed run again by hand |
| Token revoked, expired or missing a scope | Polls and posts get `401` or `403`. Posts stop for that row; the run's `gitStatus` shows `failed` with the error, the connection's `statusState` counts it, and its `pollState` shows the poll error | Replace the token on the connection: its stopped statuses become due again |
| Rate limit reached | Polls and posts wait for the reset time | Automatic. Raise the interval if it repeats |
| Replica dies during a poll, a post or trigger processing | Its lease expires; another replica takes the row. A run is unique per trigger event, pipeline and branch, so no second run starts | Automatic |
| Commit no longer exists on the host (force push) | The post gets `404` or `422` and stops. A replica whose mirror lacks the commit cannot fetch it: the git proxy answers `404` naming the repository and the SHA | None needed |
| Two replicas see the same change | The `repo_refs` row lock orders them; the second sees the same state and records nothing. One run starts | Automatic |
| Pipeline file broken on the default branch | The pipeline keeps its previous schedules and resource triggers and shows the error as `rulesError` | Fix the file; the next push to the default branch reads it again |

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

## 11. Listing repositories

The New pipeline wizard ([web-ui.md](web-ui.md#21-the-new-pipeline-wizard)) lets a user pick a repository instead of typing its path. `GET /api/connections/{id}/repositories` ([api/rest.md](api/rest.md#get-apiconnectionsidrepositories), since M14e) reads the list from the host with the connection's own token. Each kind that has a list call uses it; the server maps the host's paging to one cursor:

| Kind | Call | Authentication | Next page |
|---|---|---|---|
| `github` | `GET <api>/user/repos?sort=full_name&per_page=N&page=P`, where `<api>` is `https://api.github.com` for `github.com`, else `<url>/api/v3` | Bearer token | The `Link` header has `rel="next"` |
| `gitlab` | `GET <url>/api/v4/projects?membership=true&simple=true&order_by=path&sort=asc&per_page=N&page=P` | `Private-Token` header | The `X-Next-Page` header is not empty |
| `ms-git-repos` | `GET <url>/_apis/git/repositories?api-version=7.1` | Basic, with an empty user name and the token | The host answers once with every repository of the organization, and the server slices that answer into pages |
| `generic-git` | None | n/a | n/a |

What the server keeps of each answer:

- The repository path as a pipeline names it: `full_name` on `github`, `path_with_namespace` on `gitlab`, `project/repo` on `ms-git-repos`, with its default branch (`refs/heads/` removed on `ms-git-repos`) and its description. `ms-git-repos` gives no description, and it leaves out disabled repositories.
- Only repositories whose path passes the repository path rule of [section 1](#1-capabilities-by-connection-kind). The others are dropped, so every listed path can be used in a pipeline.
- `generic-git` has no list call and answers an empty list with `listable: false`. The wizard then asks for a typed path and checks it with `git ls-remote`.

**Filter.** A `q` filter is applied by the server, since the hosts' search calls differ. It keeps a repository whose path or description holds the text in any letter case. With a filter the server reads up to 5 host pages of 100, from the page the cursor names, and stops once it has the requested number of matches. A token that sees thousands of repositories may therefore not list them all under a filter; the typed path still works ([TD-131](tech-debt.md#register)).

**Rate limits.** Two limits apply, both answered as `429 rate_limited`:

- The server allows each user 30 list calls a minute, across connections. This protects the host token, which every user of the connection shares.
- When the host itself limits the call, with `429`, or with `403` and `x-ratelimit-remaining: 0` or a `Retry-After` header, the server stops and answers `429` with the time to try again. It does not retry.

A host that does not answer, or refuses the token, is `502 host_unreachable`. The wizard treats any list failure as a reason to show the typed path field, so a user is never blocked by a listing problem.

The listing needs the connection's read token only. It posts nothing and changes nothing on the host, and it adds no permission beyond `pipelines.create` in the connection's project and `connections.view` on the connection ([rbac.md](rbac.md#enforcement)).

## 12. Open items

- **TBD:** GitHub length limits for status `description` and `context`.
- **TBD:** conditional requests (ETag) on the GitLab REST API.
- **TBD:** whether an `ms-git-repos` commit status alone satisfies its merge policy (the design posts both statuses).
- **TBD:** whether `ms-git-repos` exposes fetchable pull request refs. Until then, polling builds from the source branch, and pull requests from forks are skipped ([TD-31](tech-debt.md#register)).
- **TBD:** whether GitLab needs the Maintainer role to post statuses on protected branches.
- **TBD:** the source address ranges of the `ms-git-repos` cloud host.
- **TBD:** whether the `ms-git-repos` pull request list caps `$top` below 100. The poller asks for 100 and stops at the first shorter page.
- **TBD:** whether a status posted to the target project of a GitLab merge request from a fork counts toward "Pipelines must succeed".
- **TBD:** host rate limits on git protocol traffic.
- Settled in M6: the poll set and the other rules outside the pushed commit come from the default-branch file ([section 3.1](#rules-from-the-default-branch)); a pull request run builds the head commit, never a merge result ([yaml-reference.md](yaml-reference.md#pr)).
- Settled in M7: closing or merging a pull request cancels its unfinished runs whose `pr.autoCancel` is on ([yaml-reference.md](yaml-reference.md#pr)); a run from a fork that no user authorized owns a status only when nothing else on the commit has a result ([section 5.3](#53-one-status-when-several-runs-share-a-commit)); the GitLab forward-only rules ([section 6](#6-status-states-and-apis-per-host), [TD-49](tech-debt.md#register)); pull request runs never fire pipeline triggers ([yaml-reference.md](yaml-reference.md#pipeline-resources)).
- Tracked in [tech-debt.md](tech-debt.md#register): TD-21 (webhook-mode catch-up), TD-28 (polling latency and batching), TD-29 (no GitHub check runs), TD-30 (`generic-git` reports no status), TD-31 (`ms-git-repos` fork pull requests and iteration statuses), TD-41 (mirrors never garbage collected), TD-44 (a pull request whose head ref is gone), TD-45 (path filters on new resource branches), TD-49 (a GitLab `400` on a state change counts as delivered), TD-52 (one `statusState` query per connection).
