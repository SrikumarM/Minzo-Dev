# ADR 0044: A webhook-only connection that no host has called is flagged

> Status: Accepted 2026-11-02.

A connection defaults to `webhook` mode. When the git host is in the cloud and the server is on an
internal network, the host cannot call `POST /api/hooks/{id}`, so a push never starts a run and
nothing on the screen says why: the Poll health column shows "-" for a webhook connection.

**Decision.** The server records when a verified delivery last reached a connection
(`connections.webhook_last_at`, migration `0027`, written at most once a minute after the signature
check passes). `GET /api/connections` adds `webhookLastAt` and `webhookSilent`. A connection is
`webhookSilent` when its mode is `webhook`, a pipeline is registered on one of its repositories,
that pipeline is older than 15 minutes, and no verified delivery has ever arrived. The Connections
table shows a "No webhook received" chip in the Trigger mode cell that tells the user to choose
`poll`, and the form's Trigger mode hint now says what each mode is for.

**Not changed.** The default stays `webhook`, and `poll` and `both` behave as before: the poller,
the baseline on the first poll and the trigger matching were exercised end to end against a fake
`ms-git-repos` host (`TestMSGitPollStartsARun`: baseline, a push to a new branch, one
`IndividualCI` run, with no `trigger:` section in the file) and need no change.

**Alternatives.** Default new connections to `both`: rejected here because it spends host API
budget and shows a missing-secret warning on connections that only poll. Probing the host for a
webhook subscription: rejected, the kinds have no common API for it. Using `webhook_deliveries`
instead of a column: rejected, a delivery with no id and an ignored event leave no row there, and
the table is trimmed.

**Consequences.** One tiny write per minute per busy connection. A connection used only by
deliveries that fail verification stays flagged, which is right: those runs are not starting.
