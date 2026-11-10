# ADR 0049: Chat notification kinds, personal notifications, and one Database backups screen

> Status: Accepted 2026-11-10.

Three gaps were left after ADR 0036, ADR 0045 and ADR 0047:

- A project channel was `email` or `webhook`. A webhook had a `format` (`teams`, `slack` or `json`).
  Discord, Google Chat and Telegram had no message of their own, and the Slack format was a plain
  line of text with no colour.
- My account › Preferences saved "Notifications for runs I queued", but nothing sent them
  (TD-271).
- Administration had two backup items, **Backup destinations** and **Backup jobs**. Neither
  showed how large the database is or which tables make it large.

## Decision

**1. The format becomes the kind.** A channel's `kind` is one of `email`, `slack`, `teams`,
`discord`, `googlechat`, `telegram` and `webhook`. The `format` column is dropped.

- Migration `0031` converts every old webhook. `json` stays `webhook`; `slack` and `teams` become
  those kinds.
- Each kind builds its own body in `notify.Message`:
  - **Slack:** an attachment with a status colour and fields.
  - **Teams:** an Adaptive Card in a `message` attachment, with a coloured title.
  - **Discord:** an embed with a colour, fields and a timestamp. `allowed_mentions` is empty, so no
    name can ping anyone.
  - **Google Chat:** text with `*bold*` and `<url|label>` markup, escaped.
  - **Telegram:** `sendMessage` with HTML parse mode. Every text is escaped with
    `html.EscapeString`.
- Every message carries the pipeline, run number, run title (when it differs from the number),
  status, branch, who queued the run, duration and a link to the run under `CI_PUBLIC_URL`.
- The approval-waiting event carries the stage, environment or job instead of a result.

**2. Secrets stay sealed, and hosts are checked per kind.**

- Each kind's URL is sealed with `CI_MASTER_KEY` under the existing `NotificationURLPurpose`,
  never returned (`urlSet: true`), and audited as `***`.
- Telegram stores no URL from the user. It takes a bot token, checks its shape
  (`digits:[A-Za-z0-9_-]{20,}`, so the token cannot change the path or add a query), and seals the
  built `https://api.telegram.org/bot<token>/sendMessage` URL. `chat_id` is plain and shown.
- `CheckChannelURL` adds an allow-list to the existing checks (https, no user info, no
  loopback or link-local address) for each chat kind:

  | Kind | Allowed hosts |
  |---|---|
  | `slack` | `hooks.slack.com` |
  | `teams` | `webhook.office.com`, `logic.azure.com`, `powerplatform.com` |
  | `discord` | `discord.com`, `discordapp.com` |
  | `googlechat` | `chat.googleapis.com` |

  A match is the host itself or a subdomain after a dot, compared in lower case. Only port 443 is
  allowed.
- The host rule runs when a URL is **set**, not on every send. Migration `0031` cannot read a
  sealed URL, so a converted `slack` channel that points at a Slack-compatible server keeps working
  until someone changes its URL.
- The send path keeps its dial guard (TD-248) and never follows redirects. Error text is redacted
  of the URL, its path and its query, and therefore of the bot token.

**3. Personal notifications are channels with an owner.**

- `notification_channels.project_id` becomes nullable, and a new `user_id` column is added. A
  check requires exactly one of the two.
- A personal channel has one whole-scope subscription that holds its events. The events are
  `run.failed`, `run.succeeded` and `approval.waiting`.
- `EnqueueRunEvent` adds a `UNION` branch: the enabled personal channels of
  `runs.requested_by_user_id`. A personal delivery therefore goes through the same queue, lease,
  retry, give-up and pruning as a project delivery, and needs no second worker.
- The claim and list queries join `projects` with a left join. `Resolve` takes the project name
  from the run.
- Routes `/api/me/notifications` are for a signed-in caller and reach only the caller's own
  channels; any other id is `404`. A user may hold at most 10.
- The generic `webhook` kind is refused for personal channels. Any user can add one, and a
  webhook may name any private host (TD-248).
- Migration `0031` turns each saved preference with an email and at least one event into a
  personal `email` channel. It removes the three `notify*` fields from every preferences document.
  The preferences API no longer accepts them.

**Who queued a run.** `runs.requested_by_user_id` is set by a manual queue and by a redeploy,
which creates a new run. A rerun reopens the same run (ADR 0026), so it keeps the original
requester, and that user gets the notifications of the rerun. A triggered or scheduled run has no
requester and goes to no personal channel.

**"Waiting for my approval" became "a run I queued waits for approval".** Approvers are resolved
from the check's snapshot of users and groups at decision time. Finding them at enqueue time would
need that resolution inside the scheduler's transaction. The personal `approval.waiting` event is
therefore about runs the user queued (TD-281).

**4. One Database backups screen.** The two Administration items become **Database backups** at
`/admin/backups`, with the `LinkTabs` pills **Overview**, **Jobs** and **Destinations**.

- `/admin/backups/jobs` and `/admin/backups/destinations` stay as the addresses of their tabs, so
  old links and bookmarks land on the right tab without a redirect.
- `backups.view` shows the item, as before.
- Overview reads `GET /api/backups/jobs`, which now also returns each job's `nextRun` (UTC cron),
  and a new read-only `GET /api/backups/database` (`backups.view`). That route runs one query over
  `pg_class` of `current_schema()` and returns:
  - the database size and the PostgreSQL version;
  - for each ordinary or partitioned table: total, table and index size, and estimated rows.

  Estimated rows are `reltuples`, or `n_live_tup` while a table has never been analysed. The route
  reads no table data.

## Options considered

- **Keep `webhook` with more formats.** No migration was needed, but every chat kind would have
  needed a format field and a host rule keyed on the format. The kind is already the axis the
  screens, the validation and the messages turn on. Rejected.
- **A separate table and worker for personal destinations.** This would have meant a second queue,
  retry loop and history to keep in step. Reusing the channel row costs one nullable column and a
  `UNION` branch. Rejected.
- **A store of personal choices in the preferences document, sent by `Emit`.** That is the
  TD-271 plan. It allows one email address only, and no retry or history. Rejected.
- **A redirect from the old backup URLs.** The tab addresses are the old URLs, so a redirect
  would add nothing. Rejected.

## Consequences

- API break: the `format` field is gone from channel requests and responses. A script that
  created `{"kind": "webhook", "format": "slack"}` must send `{"kind": "slack"}`.
- TD-271 is paid.
- New debt:
  - TD-281: personal approval events go to the run's requester, not to its approvers.
  - TD-282: table sizes are estimates for one schema.
  - TD-283: the next backup run is found by scanning minutes.
