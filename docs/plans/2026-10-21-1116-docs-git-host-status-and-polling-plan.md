---
title: Git host status reporting and trigger polling - Plan
type: docs
date: 2026-10-21
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-plan-bootstrap
execution: code
---

# Git host status reporting and trigger polling - Plan

## Goal Capsule

- **Objective:** A team on GitHub, GitLab or an `ms-git-repos` host can require a platform run to pass before a pull request merges, and pushes and pull requests start runs even when the git host cannot reach the server. The design docs say exactly how, so M6 and M7 can build it without new design decisions.
- **Means:** The server posts run states to each host's status API from an outbox (KTD1, KTD2), and a per-connection poller detects ref and pull request changes over outbound HTTPS (KTD6, KTD7). Both are documented in one design doc and two ADRs.
- **Authority:** the user's request in this session, then this plan, then the existing design docs. Where this plan changes an existing doc's behavior, this plan wins and the doc is updated.
- **Stop conditions:** a host API fact that cannot be verified is written as **TBD** in the docs with what is known, never as fact.
- **Execution profile:** documentation only. No Go, SQL or SPA code.
- **Finishes and ships:** `ce-work` writes the docs; `ce-code-review` reviews; one local commit on `main`; no push.

---

## Product Contract

### Summary

Add the two connector features the platform lacks for working across git hosts: run status reported back to the host so it can gate merges, and polling so triggers work when inbound webhooks are impossible. Document them as a new design doc, two ADRs, and the updates they cause in the API, configuration, security, variables, web UI, architecture, roadmap and tech-debt docs.

### Problem Frame

The platform is meant to be a self-hosted CI/CD server that works with any git host, using one pipeline language. Two gaps stop that today.

First, nothing reports a run's result back to the git host. A pull request page shows no pass or fail, so teams cannot make a run a required check before merging, which is how most teams gate merges.

Second, triggers depend only on webhooks, and webhooks need the host to reach `CI_PUBLIC_URL` ([docs/configuration.md](../configuration.md)). A server on an internal network is unreachable from cloud-hosted git, so pushes never start runs. The same dependence is why missed webhooks are lost today (TD-21 in [docs/tech-debt.md](../tech-debt.md)).

### Requirements

**Status reporting**

- R1. For `github`, `gitlab` and `ms-git-repos` connections, the server reports every run's state to the git host: pending while queued, running or waiting, then the final result.
- R2. A pull request run reports on the pull request's source head commit; a push run reports on the commit it built.
- R3. Each pipeline reports under one stable check name, `ci/<statusName>`, the same on every host, so branch protection can require it. Renaming a pipeline does not change it.
- R4. Each status links to the run page and carries a short description; the description never contains variable values or log text.
- R5. A pull request that the pipeline's `pr` path filters exclude gets a neutral-pass status, so a required check does not block it forever.
- R6. A pipeline that fails to compile on a trigger reports a failure that links to the diagnostics.
- R7. Reporting never delays or changes a run. Failed posts are retried, and a post that still fails is visible on the run page and the connection.
- R8. Admins can switch reporting off per connection. `generic-git` has no status API and never reports.

**Triggers without inbound webhooks**

- R9. Each connection has a trigger mode: `webhook` (default), `poll`, or `both`.
- R10. Polling detects branch and tag changes on all four connection kinds using outbound git only, and starts the same runs a webhook would, with the same trigger, branch, path and tag filters.
- R11. Polling detects new and updated pull requests on `github`, `gitlab` and `ms-git-repos` through the host API. On `generic-git` it detects branches and tags only.
- R12. A change seen by both a webhook and a poll starts one run, not two. Turning polling on starts no runs for changes made before it was on.
- R13. The poll interval is set per connection, with a floor, and polling stays inside each host's documented rate limits.
- R14. In `both` mode, polling catches up pushes whose webhooks were lost.
- R15. The docs give the alternative for teams that can allow inbound traffic: publish only the webhook path through a reverse proxy in a DMZ, restricted to the host's published source addresses.

**Documentation**

- R16. One design doc and two ADRs own the behavior; other docs link to them instead of restating it. No third-party CI product name appears outside `docs/migration/` ([docs/TRADEMARKS.md](../TRADEMARKS.md)).

### Key Decisions

- **Pipelines keep the platform's own pipeline language on every host.** (session-settled: user-approved — chosen over running each host's native CI files: one language plus a connector per host is the model the user wants to replace.) Governs R10, R11.
- **One pass/fail status per pipeline per commit; a run waiting at an approval stays pending.** (session-settled: user-approved — chosen over one status per stage: one stable name is what branch protection can require.) Governs R1, R3.
- **Webhooks stay the default; polling is opt-in per connection with a 60 s default interval.** (session-settled: user-approved — chosen over polling by default: webhooks are instant and cost no API calls.) Governs R9, R13.
- **A DMZ reverse proxy is the preferred fix where inbound is allowed; polling is the fallback.** (session-settled: user-approved — chosen over polling-only guidance: the proxy keeps triggers instant.) Governs R15.
- **Pull requests are found through each host's API, so poll tokens need pull request read access.** (session-settled: user-approved — chosen over branch-only polling: pull request runs are what required checks gate.) Governs R11.

### Scope Boundaries

- Not building: support for the GitHub Checks API (annotations, re-run buttons). It needs a GitHub App registration per install. Recorded as tech debt.
- Not building: pull request comments from the server. The existing `PullRequestComment@1` task covers that as a pipeline step.
- Not building: a "poll now" API or button. The first poll happens within one interval; add it if operators ask.
- Not building: status reporting for `generic-git`. There is no common status API.
- Out of scope: fork pull requests on `ms-git-repos` under polling, and the secret policy for fork runs (already open in [docs/yaml-reference.md](../yaml-reference.md)).

---

## Planning Contract

### Key Technical Decisions

- KTD1. **The server reports status, not a pipeline step.** The server already holds host credentials ([ADR 0002](../adr/0002-git-creds-job-token-proxy.md)) and sees every state change, including approvals, cancels and compile failures that no step could observe. The reference product's task catalogue confirms this split: its only git-host tasks post comments and releases, and they are already mapped (`PullRequestComment@1`, `GitReleaseManage@1`).
- KTD2. **Per-host status API.** Verified on 2026-10-21:
  - GitHub: commit statuses, `POST /repos/{owner}/{repo}/statuses/{sha}`, states `pending`, `success`, `failure`, `error`. A personal access token can post them; check runs need a GitHub App. Branch protection matches by `context` and needs a pass on the latest commit.
  - GitLab: `POST /projects/:id/statuses/:sha`, states `pending`, `running`, `success`, `failed`, `canceled`, `skipped`. A post creates an external pipeline, which "Pipelines must succeed" counts. A `409` means retry.
  - `ms-git-repos`: the merge policy reads pull request statuses only, so pull request runs post to `pullRequests/{id}/statuses` **and** to the commit; push runs post to `commits/{sha}/statuses`. Context is genre `ci` and name `<statusName>`, so the policy is configured as `ci/<statusName>`.
- KTD3. **State mapping** (owned by the design doc's table): queued, running, waiting for approval or lock → pending (GitLab `running` while a job runs); `Succeeded` and `SucceededWithIssues` → success; `Failed` → failure; `Canceled` → `error` on GitHub, `canceled` on GitLab, `error` on `ms-git-repos`; R5's neutral pass → `success` on GitHub and GitLab, `notApplicable` on `ms-git-repos`, with a description saying no changed path matched the filters. GitLab `skipped` is not used: with "Pipelines must succeed" on, a skipped pipeline blocks the merge unless a maintainer also allows skipped pipelines. A pull request run in which an approval expired reports `failure` ("approval expired"), so waiting out an approval never turns the required check green; push runs report their result as usual.
- KTD4. **`statusName` is a pipeline field**, defaulting to the pipeline name at creation and editable with `pipelines.manage`. The posted name is always `ci/<statusName>`. It is unique among the pipelines that build the same host repository through a `github`, `gitlab` or `ms-git-repos` connection, whether or not that connection reports, with repositories compared after normalizing; a create or edit that collides returns `409 conflict`, so two pipelines never overwrite one required check, even after reporting is switched on later.
- KTD5. **Outbox delivery.** `git_status_outbox` has one row per connection, repo, commit, `statusName` and target (commit or pull request), not per run. A pull request run outranks any other run of the pipeline on the same commit; among runs of the same rank, the newest started run owns the row, so a re-run can clear an earlier failure. A state change from a run that does not own the row is ignored. Each upsert stores the newest state and increments `state_version`. Workers on every replica claim due rows with `FOR UPDATE SKIP LOCKED` ([ADR 0006](../adr/0006-scheduler-leader-skip-locked.md) pattern), set a lease (`claimed_until`) and commit before the HTTP post, so no row lock is held while the host answers and run-state writes never wait on it. After the post, the row is marked delivered only if `state_version` is unchanged; otherwise it stays due. `409`, `429`, `5xx`, and a GitHub `403` carrying `x-ratelimit-remaining: 0` or `retry-after` (a rate limit, not a permission error) retry after `retry-after`, else `x-ratelimit-reset`, else 60 s, with backoff. Other `4xx` stop retrying and record the error on the run and connection. Coalescing keeps posts far under GitHub's 1,000 statuses per commit and context.
- KTD6. **Ref polling with `git ls-remote --heads --tags`** using the connection's credentials, over outbound HTTPS only. The result is compared with stored `repo_refs`. A changed ref fetches the mirror and enters the same trigger path as a webhook.
- KTD7. **Pull request polling through the host API**: GitHub `GET /repos/{o}/{r}/pulls` with `If-None-Match`, since an authenticated `304` is free; GitLab `GET /projects/:id/merge_requests?state=opened`; `ms-git-repos` `GET .../pullrequests?searchCriteria.status=active`. A pull request event is a new pull request, a new head SHA, a draft marked ready, or a new target branch. The source commit is fetched through `refs/pull/<n>/head` (GitHub), `refs/merge-requests/<iid>/head` (GitLab), or the source branch (`ms-git-repos`, same-repository pull requests only; whether its pull request refs are fetchable is TBD).
- KTD8. **Dedup through `repo_refs`, work through `trigger_events`.** Webhook and poller handle each sighting in one transaction that locks the ref's `repo_refs` row. A sighting equal to the stored state (SHA, or deleted; for a pull request, head SHA, draft flag and target branch, or closed) is a duplicate. A webhook whose new SHA is an ancestor of the stored SHA is late and dropped. Any other sighting updates `repo_refs` and inserts a `trigger_events` row, so a rollback or a re-pushed tag is a new change. `trigger_events` is claimed with `FOR UPDATE SKIP LOCKED` and a lease, and a run is unique per event and pipeline, so a crash neither loses nor duplicates runs. (Changed after code review: a time-window key lost rollbacks and let two replicas process one row.)
- KTD9. **Baseline on first poll.** The first poll of a repo records refs and open pull requests and starts no runs.
- KTD10. **Poll scheduling** with `repo_poll_state` rows (`next_poll_at`) claimed by any replica with `SKIP LOCKED`, plus ±10 % jitter. `pollIntervalSeconds` defaults to 60 with a floor of 30. Per-replica concurrency comes from `CI_GIT_POLL_WORKERS` (default 4). The poll set is every repo whose connection has `triggerMode` `poll` or `both` and that a pipeline, or a repository resource with a `trigger`, uses. A rate-limited response (KTD5's rule) moves the repo's `next_poll_at` past the reset time.
- KTD11. **Polling semantics.** Several pushes within one interval start one run of the newest SHA, with `Build.Reason` `IndividualCI`. Push path filters use the files changed between the last seen SHA and the new one. On a new branch or a force push, they use the merge base with the default branch; if there is none, every path matches. Pull request path filters, and so R5's neutral pass, always use the whole pull request diff (merge base with the target branch to the head commit), under webhooks and polling alike; otherwise a docs-only push on top of a failing commit would turn the required check green.
- KTD12. **A compile failure on a trigger records a failed run with its diagnostics**, so R6's status has a page to link to.
- KTD13. **New variable `System.PullRequest.SourceCommitId`**: the pull request's head commit, the commit R2 reports on.

### High-Level Technical Design

```mermaid
flowchart TB
  subgraph Host[Git host]
    H1[Webhook] 
    H2[Refs and PR API]
    H3[Status API]
  end
  H1 -->|POST /api/hooks| E[trigger_events dedup]
  P[Poller - any replica, SKIP LOCKED] -->|ls-remote, PR list| H2
  P --> E
  E -->|new event| C[Compiler and run]
  C -->|state change| O[git_status_outbox]
  O --> W[Status workers - any replica]
  W -->|post newest state| H3
```

Run state to status, per host (directional; the design doc owns the final table):

```mermaid
stateDiagram-v2
  [*] --> pending: run queued
  pending --> pending: running, waiting approval or lock
  pending --> success: Succeeded, SucceededWithIssues
  pending --> failure: Failed or compile error
  pending --> canceled: Canceled
  [*] --> neutral: PR excluded by path filters
```

---

## Implementation Units

### U1. Git hosts design doc

- **Goal:** One page that owns trigger modes, polling, dedup, status reporting, per-host mapping, token scopes, host setup and the DMZ option.
- **Requirements:** R1–R15
- **Dependencies:** none
- **Files:** `docs/git-hosts.md` (new)
- **Approach:**
  1. Capability matrix by connection kind (webhook, poll refs, poll pull requests, status).
  2. Trigger modes and polling (KTD6–KTD11), with a sequence diagram. In `poll` mode, `POST /api/hooks/{connectionId}` rejects every delivery, and a connection without a webhook secret never accepts one.
  3. Status reporting (KTD1–KTD5, KTD12): state table per host, check name, description rules, neutral pass, run ownership of a status, retries.
  4. Per-host setup: token type and scopes. GitHub: a fine-grained token limited to the connected repositories, with "Commit statuses: write", "Contents: read", "Pull requests: read". GitLab: a project access token (or a dedicated bot user) with the Developer role, `api` scope or fine-grained "Commit Status" plus read. `ms-git-repos`: `vso.code_status` and `vso.code`. Classic GitHub tokens (which need full `repo` to read a private repository, and so can push) and personal GitLab `api` tokens are not recommended: they can write to every repository the user can reach. Then how to require the check on each host; GitHub's rule that a check is selectable only after it passed once in the last 7 days; and on `ms-git-repos`, the status policy must have "Reset status whenever there are new changes" set, or a stale pass can complete a pull request with commits that were never built.
  5. DMZ option (R15): publish only `/api/hooks/`, allowlist GitHub `/meta` `hooks`, GitLab.com `34.74.90.64/28` and `34.74.226.0/24`, and the `ms-git-repos` host's published inbound ranges; signature checks still apply.
  6. Failure modes, metrics, open items.
- **Patterns to follow:** `docs/environments-and-approvals.md` (status line, contents, tables, open items); vendor-neutral naming per `docs/TRADEMARKS.md`.
- **Test scenarios:** Test expectation: none -- documentation; verified by the link and brand checks in the Verification Contract.
- **Verification:** every R1–R15 is answered in this page; unverified facts are marked TBD.

### U2. ADRs 0009 and 0010

- **Goal:** Record the two decisions with alternatives and consequences.
- **Requirements:** R1, R7, R9, R14, R15
- **Dependencies:** U1
- **Files:** `docs/adr/0009-report-run-status-to-git-hosts.md`, `docs/adr/0010-poll-git-hosts-for-triggers.md` (new)
- **Approach:** 0009 compares the server outbox (chosen), a pipeline step, a GitHub App with check runs, and an external bridge service. 0010 compares per-connection polling (chosen), a DMZ proxy only, a third-party webhook relay, and an in-network relay agent.
- **Patterns to follow:** `docs/adr/0006-scheduler-leader-skip-locked.md` (status line, Context, Decision, Alternatives table, Consequences, Revisit when).
- **Test scenarios:** Test expectation: none -- documentation.
- **Verification:** each ADR links to `docs/git-hosts.md` for mechanics instead of restating them.

### U3. API, configuration and pipeline language

- **Goal:** Expose the new fields and settings where operators and scripts look.
- **Requirements:** R3, R7, R8, R9, R13, R2
- **Dependencies:** U1
- **Files:** `docs/api/rest.md`, `docs/configuration.md`, `docs/variables.md`, `docs/yaml-reference.md`
- **Approach:**
  1. `rest.md`: connection fields `triggerMode`, `pollIntervalSeconds`, `reportStatus`, and read-only `pollState` and `statusState`; pipeline field `statusName` (unique per host repository, `409` on collision); run field `gitStatus`.
  2. `configuration.md`: `CI_GIT_POLL_WORKERS`; outbound HTTPS to git host APIs; a note under Webhooks pointing to the DMZ option.
  3. `variables.md`: `System.PullRequest.SourceCommitId`.
  4. `yaml-reference.md`: one line each under `trigger` and `pr` on behavior under polling, linking to the design doc.
- **Patterns to follow:** the existing `/api/connections` and pipeline sections in `docs/api/rest.md`.
- **Test scenarios:** Test expectation: none -- documentation.
- **Verification:** field names match `docs/git-hosts.md` exactly.

### U4. Security and audit

- **Goal:** Cover the new trust boundaries.
- **Requirements:** R4, R8, R15
- **Dependencies:** U1
- **Files:** `docs/security.md`, `docs/rbac.md`
- **Approach:** threat rows for an over-scoped host token, secrets leaking through status descriptions, and an exposed webhook path; a DMZ note and the `poll`-mode rejection rule in Webhook verification; the hardening checklist item "Git host tokens with read-only scope" replaced by "only the scopes in `docs/git-hosts.md`: read, plus commit-status write when `reportStatus` is on"; an open item on GitLab protected-branch status permissions. In `rbac.md`, note that changes to `triggerMode`, `reportStatus` and `statusName` are recorded by the existing `connection.update` and `pipeline.update` events. No new permissions.
- **Test scenarios:** Test expectation: none -- documentation.
- **Verification:** no new permission names; every new threat has a mitigation.

### U5. Architecture, web UI and index

- **Goal:** Place the poller and status reporter in the system picture and the UI.
- **Requirements:** R7, R9, R14, R16
- **Dependencies:** U1, U2
- **Files:** `docs/architecture.md`, `docs/web-ui.md`, `README.md`
- **Approach:**
  1. `architecture.md`: component rows, storage rows for the four new tables, the git host outage failure mode now recovered by polling, metrics and alerts, trade-off rows, ADR table rows.
  2. `web-ui.md`: connection form fields and poll/status health; pipeline edit `statusName`; run page status delivery line; API additions.
  3. `README.md`: index rows for the design doc and ADRs.
- **Test scenarios:** Test expectation: none -- documentation.
- **Verification:** links resolve.

### U6. Roadmap and tech debt

- **Goal:** Schedule the work and record what stays open.
- **Requirements:** R14, R16
- **Dependencies:** U1, U2
- **Files:** `docs/roadmap.md`, `docs/tech-debt.md`
- **Approach:** M6 gains trigger modes, the poller, dedup and baseline, with a polling acceptance check. M7 gains the status reporter, with an acceptance check against a fake host. TD-21 now points to ADR 0010. New items: `generic-git` has no status; `ms-git-repos` fork pull requests and iteration statuses; polling latency and batching; no GitHub check runs.
- **Patterns to follow:** existing scoring in `docs/tech-debt.md` (priority formula, sorted by priority).
- **Test scenarios:** Test expectation: none -- documentation.
- **Verification:** the register stays sorted by priority; every new TD has a milestone.

---

## Verification Contract

| Check | How | Pass |
|---|---|---|
| Links | The session's markdown link checker over every changed doc | 0 broken links and anchors |
| Brand words | The banned-word check from `docs/TRADEMARKS.md` over changed files outside `docs/migration/` | No matches |
| Single owner | Read each changed doc for restated polling or status rules | Mechanics live only in `docs/git-hosts.md`; other docs link |
| Review | `ce-code-review` on the diff | Verdict Ready to merge, or findings applied |

## Definition of Done

- U1–U6 complete; R1–R16 each traceable to a doc section.
- Every fact from host docs that was not verified is written as TBD.
- No leftover drafts or abandoned sections in the diff.

## Sources

- Host API facts verified on 2026-10-21 against the official GitHub REST docs (commit statuses, branch protection, pulls, rate limits, `/meta`), GitLab API docs (commits statuses, merge requests, rate limits, gitlab.com IP ranges), the `ms-git-repos` host's REST reference (statuses, pull request statuses, status policy, OAuth scopes, rate limits), and the git `ls-remote` and protocol v2 docs.
- The reference task catalogue named by the user (227 tasks): its only git-host tasks are pull request comments and releases, already mapped in `docs/migration/task-map.md`.
- Unverified, carried as TBD: GitHub description and context length limits; GitLab conditional-request (ETag) support on the REST API; whether an `ms-git-repos` commit status satisfies its merge policy; whether `ms-git-repos` exposes fetchable pull request refs; a GitLab report of `403` for Developers posting statuses on protected branches.
