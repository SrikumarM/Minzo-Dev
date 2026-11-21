# ADR 0014: Each replica mirrors on demand, the git proxy serves only pinned commits, and one queue turns git changes into runs

> Status: accepted; implemented in milestone M6 (`migrations/0003_git.sql`,
> `internal/server/secrets`, `internal/server/gitprovider`, `internal/server/gitproxy`,
> `internal/server/runs`, `internal/server/cronrunner`, `internal/server/compiler`,
> `internal/server/api`).

This record explains how the server keeps copies of git repositories, how an agent gets exactly the commits its run pinned, and how a push, a pull request, a schedule or a manual request becomes a run once and only once. It is for anyone changing connections, the git proxy, triggers or run creation. The host-facing rules are in [git-hosts.md](../git-hosts.md); credentials on agents are ruled out by [ADR 0002](0002-git-creds-job-token-proxy.md); polling is [ADR 0010](0010-poll-git-hosts-for-triggers.md).

**Status:** Accepted (2026-10-22)

## Context

- Git credentials live only on the server; agents fetch through a proxy authenticated with the dispatch's job token ([ADR 0002](0002-git-creds-job-token-proxy.md)). ADR 0002 left open what a replica does when it lacks a pinned commit, and how the proxy stops a client asking for any object by SHA.
- The server runs as one to four replicas behind a load balancer with no session affinity. Each has its own disk; nothing shared but PostgreSQL ([architecture.md](../architecture.md#8-storage-choices)).
- A change can arrive by webhook, by poll, or both, on any replica, and late or twice ([git-hosts.md](../git-hosts.md#4-deduplication)). It must start one run per matching pipeline.
- Scale: hundreds of repositories, about 500 agents. Polling at the default 60 s interval for 300 repositories is about 5 host calls per second across the fleet.
- Go dependencies: the standard library, `pgx/v5`, `golang.org/x/crypto`. No Go git library, no cron library. The git CLI (protocol v2) and `git http-backend` ship in the server image.

## Decision

**Secrets**

- Connection credentials and webhook secrets are sealed with AES-256-GCM under `CI_MASTER_KEY` (32 bytes, base64). A sealed value is a version byte, a 12-byte random nonce and the ciphertext; the version byte leaves room for key rotation. The additional data is a purpose string, `connection.auth` or `connection.webhookSecret`, so a value sealed for one column never opens as the other. `ci-server serve` refuses to start without a valid key; `migrate` and `bootstrap-admin` do not need it.
- The API never returns a sealed value. A credential is decrypted only in memory, just before a git or host call.

**Mirrors**

- Each replica keeps one bare repository per known repository at `CI_GIT_CACHE_DIR/<repositoryId>.git`, created with `git init --bare` and `gc.auto=0` so git never deletes a pinned commit's objects. It is built beside its place and renamed, so a crash never leaves a mirror without that setting. Branches and tags are fetched into their own names with `--prune`; a pull request head is fetched on demand into `refs/ci/pr/<number>`, from `refs/pull/<n>/head` on `github`, `refs/merge-requests/<n>/head` on `gitlab`, and the source branch on `ms-git-repos`, which documents no head ref.
- A replica that lacks a commit it needs (to compile, to read a file, or to serve the proxy) fetches it: first every branch and tag, then the run's pull request ref, then the commit by SHA if the host allows it. A commit the host no longer has is an error that names the repository and the SHA, not a silent substitute.
- Every git command runs through the CLI with a timeout (10 min) and a per-repository lock on that replica for fetches. Reads run alongside fetches.
- Credentials reach git only through the environment (`GIT_CONFIG_COUNT`, `http.extraHeader`), never in arguments or URLs, with `GIT_TERMINAL_PROMPT=0`, `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `protocol.version=2` and an empty `credential.helper`. Error text is scrubbed of any URL user info before it is logged or returned. A SHA must be 40 lowercase hex characters, a ref must pass git's ref-name rules with no component starting with `-`, and every command puts `--end-of-options` before revisions and URLs.
- A repository belongs to one connection and is identified by its path without `.git` or slashes at either end, lowercased except on `generic-git`. Two connections that reach one host repository get two rows and two mirrors, so one connection's token never fetches commits that another connection's runs then serve.

**Proxy**

- `/api/agent/v1/git/{dispatchId}/{alias}.git/...` accepts only the job token of that dispatch, as `Authorization: Bearer mzj_…` (scheme in any case), while the dispatch is running and belongs to a run. The allowed commit is the one pinned for `alias` in the dispatch's run. ServeMux cannot match `{alias}.git`, so the route is `/api/agent/v1/git/{dispatchId}/{repo}/{rest...}` and `{repo}` must end in `.git`.
- It requires git protocol v2 (`Git-Protocol: version=2`) and passes only `GET info/refs?service=git-upload-pack` and `POST git-upload-pack`. It answers `ls-refs` itself with an empty list (`0000`), so no branch or tag name leaks.
- It reads the whole request body, inflates gzip, caps it at 10 MiB and parses it as pkt-lines. The command must be `ls-refs` or `fetch`, and the only capabilities allowed are `agent`, `session-id` and `object-format=sha1`. A `fetch` passes only these argument lines:
  - `want <oid>` for the pinned SHA, written as 40 lowercase hex characters; at least one;
  - `have <oid>` and `shallow <oid>`;
  - `deepen <n>` with a plain decimal from 1 to 99,999,999;
  - `done`, `thin-pack`, `ofs-delta`, `no-progress`, `wait-for-done` and `sideband-all`.

  `include-tag` is removed, because a tag is not a pinned commit. Anything else is refused, including `want-ref`, `filter`, `deepen-relative`, `deepen-since`, `deepen-not`, an infinite or hex `deepen`, and every other command such as `object-info`. In protocol v2 any object in the mirror can be fetched by its SHA, and `shallow` with an infinite or relative `deepen` turns another commit's parents into wants; `uploadpack.allow*SHA1InWant` does not apply in v2, so the mirror does not set it and this list is the only control.
- The checked request is passed to `git http-backend` through `net/http/cgi`, on a cloned request with a fixed length and without the `Authorization`, `Cookie` and `Content-Encoding` headers. The backend runs with `GIT_PROJECT_ROOT`, `GIT_HTTP_EXPORT_ALL=1`, `GIT_PROTOCOL=version=2`, `GIT_CONFIG_NOSYSTEM=1`, and `http.getanyfile=false`, `http.receivepack=false` and `http.uploadarchive=false`, so it never serves raw repository files or accepts a push. The server finds `git-http-backend` through `git --exec-path` at start.
- Because every `want` is a pinned commit and the depth stays inside its history, the pack contains only that commit and its history. The self repository of a pull request run fetches the pull request's head ref first when the replica lacks the commit.

**From change to run**

- Webhooks and polls record changes the same way: one transaction locks the `repo_refs` row of that branch, tag or pull request, compares the stored state with the new one, and inserts a `trigger_events` row only for a real change ([git-hosts.md section 4](../git-hosts.md#4-deduplication)).
- The late-delivery rule asks the host instead of the mirror. A webhook branch or tag change is recorded when its `before` equals the stored SHA, or when nothing is stored yet; a deleted ref stores no SHA, so a recreate without `before` follows it. A webhook pull request change is recorded when its head equals the stored head, when its `before` equals the stored head, or when no open state is stored. Any other webhook change may be late, a force push or a recreate. The receiver does not guess: it queues a `check` event and changes nothing, and a worker records what the host holds now (`git ls-remote` of the ref, or of the pull request's head ref).
- A poll or check reading takes the database time before it asks the host, and is dropped when the ref's row was updated after that time. A webhook that landed meanwhile therefore wins. A dropped check reading that differs from the stored state queues another check, so the stored state always ends at the host's head. Neither path can move a ref backwards, and the receiver never fetches inside the host's request.
- `trigger_events` is the work queue for recorded changes (`ref`), checks (`check`), rule refreshes (`refresh`), schedule firings (`schedule`) and finished runs (`run_finished`). Any replica claims a row with `FOR UPDATE SKIP LOCKED` and a 2-minute lease that it renews while it works, fetches, reads each candidate pipeline's file at the commit, matches its filters, and creates the runs. Each pipeline's run commits in its own transaction. Runs are unique on (event, pipeline, source branch), so a replica that dies mid-way and a retry by another replica create nothing twice, and one schedule firing still builds each branch it selects.
- A failed event is retried after 10 s, doubling up to 5 min. A `check` retries until the host answers. Any other kind gives up after 10 attempts; when the event's repository is still out of reach then, each pipeline it concerns gets a failed run that names the error, so nothing is dropped silently.
- Workers do not hold a `LISTEN` connection. An idle worker looks for an event again after 1 s, and a webhook, a poll or a new pipeline wakes the workers of its own replica at once through a channel. A replica keeps two database connections outside its pool, as in M5.
- Every run, whatever started it, is created by one function: compile with the mirror as the file source and a resolver that pins each repository to a SHA, take the next number from the pipeline row under a row lock, count `$(Rev)`, and store the Plan, the pinned resources and the diagnostics. A manual request with compile errors gets `422` and no run; a triggered change with a broken pipeline file gets a failed run so the author sees why. A commit without the pipeline file starts no run.
- Rules that live outside the pushed commit (schedules, repository-resource triggers, pipeline-resource triggers and the poll set) come from the pipeline file at the default branch's current SHA in `repo_refs`. A refresh writes them only while that row still holds the SHA it read, so two refreshes in either order end on the newest file.
- Schedules fire on the leader only, next to the watchdog. Every 15 s the leader reads the minute from the database clock and evaluates each minute since its last pass in this term; on its first pass, only the current minute. It queues one `schedule` event per matching schedule and minute with `dedup_key` = `schedule:<pipelineId>:<scheduleKey>:<minute in RFC 3339 UTC>`, using `ON CONFLICT DO NOTHING`, so a new leader that evaluates the same minute queues nothing twice. The schedule key is the first 16 bytes, in hex, of a SHA-256 over the schedule's cron, branch include and exclude lists, display name and position in the file. Workers on any replica do the git work and apply `always` and `batch` under the pipeline's row lock. Minutes that passed while no leader ran are not replayed.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Route proxy requests to the replica that compiled the run | Medium | Needs session affinity or replica-to-replica forwarding; the deployment has neither. |
| Shared mirror on a network file system | Medium | Git's lock files are unreliable on network file systems, and the store becomes a single point of failure. |
| Proxy relying on `uploadpack.allowReachableSHA1InWant` and hidden refs | Medium | Protocol v2 ignores these settings, and reachability would include every branch of the mirror anyway. |
| Late-delivery check by ancestry on the mirror | Medium | Needs a fetch inside the host's webhook request, which can outlast its timeout, and has no answer after a force push. |
| A temporary repository per run holding only its pinned commits | High | Disk and fetch cost per run, and cleanup on every replica. |
| Credentials in the clone URL or a credential helper script | Low | A URL shows in process lists and git error text; a helper adds a file per call. |
| Webhook replay and dedup in memory | Low | Each replica would see a different set; a delivery retried to another replica would start a second run. |
| A `LISTEN ci_trigger` connection per replica | Low | A third connection outside the pool for at most 1 s of latency between replicas. |
| The leader compiles scheduled runs itself | Low | Hundreds of schedules at one minute would delay the next minutes; queued events spread the work over every replica. |
| Run number from `max(number) + 1` | Low | Two concurrent creations read the same maximum. |
| A Go git library (go-git) | Medium | Outside the dependency budget; the CLI is needed anyway for `http-backend`. |

## Consequences

**Positive**

- A run sees the same commits on every replica, whichever replica compiled it and whichever serves the checkout.
- A leaked job token reads only its run's pinned commits, and only while the dispatch runs; it cannot list branches or fetch another branch's objects.
- Webhook and poll paths cannot disagree: both meet at one row lock and one queue, and the queue survives a replica crash.
- No credential appears in a process list, a log line or an API response.

**Negative**

- The first proxy request on a replica that lacks a commit waits for a fetch from the host; a host outage then fails checkouts of runs compiled on another replica.
- Mirrors grow without bound until garbage collection exists ([TD-41](../tech-debt.md#register)); a commit force-pushed away on the host can still be served from an old mirror, and a fresh replica cannot fetch it at all (redeploys, [ADR 0002](0002-git-creds-job-token-proxy.md) O3).
- Older git clients that cannot speak protocol v2 cannot check out through the proxy. A checkout cannot use a partial-clone `filter` and gets no tags.
- A scheduled minute that falls in a leader gap is skipped.
- Losing `CI_MASTER_KEY` makes every stored credential unreadable; connections must be re-entered.

## Revisit when

- Proxy bandwidth or upload-pack CPU limits a replica; add pack bitmaps, or serve from object storage.
- Mirrors exceed the disk budget; add garbage collection that keeps SHAs pinned by runs a redeploy may still use.
- One event fans out to hundreds of pipelines; split the event into per-pipeline work items.
- `CI_MASTER_KEY` must be rotated; add a second key and re-seal under the version byte.
