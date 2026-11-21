# ADR 0036: Project notifications by email and webhook, from a delivery queue

> Status: Accepted 2026-11-01.

## Context

Until now a person learned that a run failed, an approval waited or an agent went offline only by
looking at the web UI ([TD-11](../tech-debt.md#register)). Teams want the news where they already
are: a Teams or Slack channel, a system that takes a webhook, or a mailbox. The server has two
constraints that shape the design. The scheduler and the watchdog run on the leader and hold run
transactions, so a slow or broken receiver must never delay or fail them. And a webhook URL for
Teams or Slack is a credential: whoever has it can post to the channel.

## Decision

**Channels and subscriptions belong to a project.** A channel is an `email` channel (1 to 20
recipients) or a `webhook` channel with a format: `teams` (an Adaptive Card message, which Teams
incoming webhooks and Workflows accept), `slack` (an incoming-webhook message) or `json` (the event
itself, for any other system). A subscription ties a channel to events, for the whole project or
for one pipeline. The events are `run.failed`, `run.succeeded` (nobody gets it unless a
subscription names it), `approval.waiting`, `deployment.finished` and `agent.offline`. Permissions
are `notifications.view` and `notifications.edit`, judged in the project and not ownable; the
migration grants them to the roles that hold `connections.view` and `connections.edit` at All.
Every change is audited, and a test send is audited with its result.

**Secrets.** A webhook URL is sealed with `MZ_MASTER_KEY` (purpose `notification.url`) and no
route, log line, error text or audit row shows it; the API says `urlSet: true`. An error from the
receiver is stored with the URL, its path and its query replaced by `***`, since a receiver may
echo what it was called on. Email recipients are plain text: they are the visible configuration,
not a credential. The SMTP password comes from the environment only (`MZ_SMTP_*`,
[configuration.md](../configuration.md#environment-variables)) and is never stored or logged.

**Enqueue is one statement inside the event's transaction.** The scheduler writes a notification in
the transaction that finishes a run (`finish`), creates an approval, or completes a deployment job
instance, and the watchdog after it marks agents offline. A single `INSERT ... SELECT` fans the
event out to every enabled channel of the project whose subscription matches, and it runs inside a
savepoint: a failure is logged, rolled back to the savepoint and never fails the reconcile or the
watchdog pass. The row names its subject (run, approval, job instance, agent); the worker reads
the facts it sends when it sends them, so the insert stays cheap and holds no copy of run data. A
rolled-back reconcile rolls its notification back too, so a notification exists only for an event
that happened.

**Delivery reuses the git status outbox pattern** ([git-hosts.md](../git-hosts.md)). Every replica
runs two workers. A claim takes the oldest due row with `FOR UPDATE SKIP LOCKED` and a 60 s lease and
counts the attempt, so one worker at a time sends a row and a dead worker's row is claimed again
when its lease ends. A transient failure (network error, timeout, `408`, `429`, `5xx`, SMTP `4xx`)
waits 10 s, doubling to 10 min, and the 8th failure gives up (about 20 minutes). A refusal that
would repeat (webhook `400`, `404` and other `4xx`, a redirect, SMTP `5xx`, a disabled channel, a
deleted subject) gives up at once with the reason kept on the row. Finished and given-up rows are
deleted after 14 days; the channel shows the state of its newest finished row, the count waiting,
and the reason it was given up.

**Webhook safety.** The URL must be `https` (the rule of connection URLs; there is no `http`
option), at most 2048 characters, without user info or fragment; a query is allowed because Teams
Workflows URLs carry their signature in one. Redirects are never followed: a `3xx` is a failure,
so a receiver cannot send the server to a host nobody named. The dial itself refuses loopback,
link-local (cloud metadata), unspecified and multicast addresses, judged on the address the
resolver returned, so a name that resolves to one is refused too. Private ranges stay allowed:
chat servers inside the company network are the common case. A send times out after 20 s and a body
is at most 64 KiB, with every text field clipped. A user may test-send 10 times a minute.

**Email** uses the standard library's `net/smtp`: `starttls` (default; the send fails when the
server does not offer it), `tls` (implicit, port 465) or `none` (a trusted relay; `PLAIN` login is
then refused unless the server is on the same host). The certificate is checked against
`MZ_SMTP_HOST`. Subject and body are encoded, so a pipeline name with a line break cannot add a
header; recipients are validated twice, at save and at send. Without `MZ_SMTP_HOST` email channels can be
saved and their sends fail with a message that names the setting; the screen warns.

**Agent offline and projects.** Agents and pools are global and a pool has no project, so an
offline agent has no project of its own. The model does tie an agent to projects through
environments: an environment belongs to a project and lists agents as resources. `agent.offline`
therefore goes to the whole-project subscriptions of every project with an environment that lists
the agent as a resource. An agent that is only in a pool, with no environment resource, notifies
nobody; administrators watch the Agents screen for those. The event cannot be narrowed to a
pipeline.

**Events in detail.** `run.failed` is a run that ends `Failed`; `run.succeeded` is `Succeeded` or
`SucceededWithIssues`; a canceled run sends neither. A rerun that reopens and finishes a run
sends again. `approval.waiting` is sent when an environment approval or a `ManualApproval@1` step
creates its approval, not again while it waits. `deployment.finished` is sent for each deployment
job instance that ends `Succeeded`, `SucceededWithIssues` or `Failed`, so a matrix or a rolling
deployment sends one per instance.

## Options considered

| Option | Why not |
|---|---|
| Enqueue from the API layer or a Postgres trigger on `runs` | The scheduler decides when a run ends; a trigger would fire on every status write and could not tell a rerun from a finish. Enqueueing in the scheduler's own transaction is exact and costs one statement |
| Send inline from the scheduler, with a timeout | A receiver's timeout would hold a run lock or the leader's loop. Rejected by the requirement |
| Build the whole message at enqueue | Fatter insert on the scheduler path, and a copy of run data that can go stale. The worker reads the current rows instead |
| One subscription row per event | More rows and more unique-key cases. One row per channel and scope with an `events` array keeps the fan-out a plain `ANY` |
| A dedicated notification service or an external queue | A new moving part for a table of a few rows a minute. The outbox pattern already runs in this server |
| Webhook URL in plain text, masked in the API | A database dump would hold working credentials. Sealing costs one call |
| Allowlist of webhook hosts (`MZ_NOTIFY_HOSTS`) | Strongest SSRF control, but every new chat tool needs a server change. The address guard plus no redirects covers the cases that matter without a setting; see TD-248 |

## Consequences

- The scheduler and the watchdog gain one savepoint and one statement per event, and no new way to fail.
- A receiver that is down delays only its own messages; others pass.
- Messages are at least once: a worker that dies after the receiver accepted a message but before it
  recorded that sends it again when the lease ends. Receivers see an occasional duplicate.
- Order between messages is not guaranteed, because retries and two workers interleave.
- An agent that goes offline just as the leader dies may never be announced, because the mark and the queue
  insert are two statements (TD-246).
- `notifyUsers` of `ManualApproval@1` and `emailRecipients` of `ManualPause@1` are still only shown
  (TD-245); a project subscribes a channel to `approval.waiting` instead.

## Tech debt

| Id | What |
|---|---|
| TD-245 | `notifyUsers` and `emailRecipients` are not wired to email |
| TD-246 | `agent.offline` is queued after the mark, not with it, and a flapping agent sends once per flap |
| TD-247 | SMTP is the minimum: `PLAIN` login, one connection per message, no DKIM, no HTML; the TLS paths are not tested against a TLS mail server |
| TD-248 | The address guard allows private ranges, and a proxy from `HTTPS_PROXY` is dialled instead of the receiver, so the guard does not judge the target |
| TD-249 | No digest or rate limit: a project with many failing pipelines sends one message per run and event |
