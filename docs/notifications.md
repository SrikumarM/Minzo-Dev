# Notifications

Minzo Dev sends a message when a run fails or succeeds, when an approval is waiting, when a
deployment finishes, or when an agent goes offline. Messages can go to email or to a chat app.
There are two places to set them up:

- **Project channels:** a project's **Notifications** screen. Each channel subscribes to events
  of the whole project or of one pipeline. You need `notifications.edit` in the project.
- **Personal destinations:** **My account › Preferences › Notifications for runs I queued**.
  These get the events of the runs you queued yourself: a run you queued by hand, a redeploy you
  started, and a rerun of either. Any signed-in user can add them.

Both kinds go through the same queue. A failed send is retried for about twenty minutes, then
given up. The screen shows the last result and its error. Design: [ADR 0036](adr/0036-notifications.md)
and [ADR 0049](adr/0049-chat-notifications-and-backups-screen.md). API:
[api/rest.md](api/rest.md#notifications).

## What a message says

Every message carries:

- the event as a title, with a status colour or emoji where the app shows one: red for failed,
  green for succeeded, amber for waiting;
- the project, pipeline, run number and title, branch, result, who queued the run and how long it
  took;
- an **Open in Minzo Dev** link to the run.

The link starts with `MZ_PUBLIC_URL` ([configuration.md](configuration.md)). Set it to the
address people open, or the links will point to the wrong host.

**Send test** posts a test message at once and shows the app's answer. Each user may send 10 tests
a minute.

## Keeping the URLs and tokens secret

A webhook URL and a Telegram bot token work like passwords: anyone who has one can post to your
channel. Minzo Dev protects them as follows:

- They are encrypted with `MZ_MASTER_KEY` before they are stored.
- No screen, API response or audit row shows them. The screen says **set**, and the audit row
  says `***`.
- An error message never repeats them.

To change one, type a new value. If you leave the field empty, the stored value is kept.

Each chat kind accepts only its app's own host, over `https`:

| Kind | Allowed host |
|---|---|
| Slack | `hooks.slack.com` |
| Teams | `*.webhook.office.com`, `*.logic.azure.com`, `*.powerplatform.com` |
| Discord | `discord.com`, `discordapp.com` |
| Google Chat | `chat.googleapis.com` |

The **Webhook** kind takes any `https` URL that does not point at the server itself or at a
link-local address. It is available for project channels only.

## Slack

1. In Slack, open **api.slack.com/apps** and choose **Create New App › From scratch**. Pick the
   workspace.
2. Under **Incoming Webhooks**, turn the feature on and choose **Add New Webhook to Workspace**.
3. Pick the channel and choose **Allow**.
4. Copy the URL. It starts with `https://hooks.slack.com/services/`.
5. In Minzo Dev, add a channel of kind **Slack** and paste the URL.

The message is an attachment with a colour bar and a field for each fact.

## Microsoft Teams

Teams retired its classic connectors, so use a Workflows webhook:

1. In the Teams channel, open **⋯ › Workflows**.
2. Choose **Post to a channel when a webhook request is received**, give it a name, and pick the
   team and channel.
3. Copy the URL the workflow shows. It is on `logic.azure.com` or `powerplatform.com`.
4. In Minzo Dev, add a channel of kind **Teams** and paste the URL.

A tenant that still has an incoming webhook connector on `*.webhook.office.com` can use that URL
instead.

The message is an Adaptive Card with a coloured title, a fact list and an **Open in Minzo Dev**
button.

## Discord

1. In Discord, open **Server Settings › Integrations › Webhooks**.
2. Choose **New Webhook**, pick the channel, and choose **Copy Webhook URL**.
3. In Minzo Dev, add a channel of kind **Discord** and paste the URL.

The message is an embed with a colour, inline fields and a timestamp. It never mentions users or
roles, so a branch name such as `@everyone` pings nobody.

## Google Chat

1. In the Google Chat space, open the space name › **Apps & integrations › Webhooks**. A
   Workspace admin must allow incoming webhooks.
2. Choose **Add webhook**, give it a name, and choose **Save**.
3. Copy the URL. It starts with `https://chat.googleapis.com/v1/spaces/`.
4. In Minzo Dev, add a channel of kind **Google Chat** and paste the URL.

The message is text with a bold title and a link.

## Telegram

1. In Telegram, talk to **@BotFather**. Send `/newbot` and follow the prompts.
2. Copy the token BotFather gives you. It looks like `123456789:AAE…`.
3. Add the bot to the group or channel. In a channel, the bot must be an admin to post.
4. Find the chat id:
   - Send a message in the chat.
   - Open `https://api.telegram.org/bot<token>/getUpdates` in a browser and read
     `"chat":{"id":…}`. A group's id is negative, for example `-1001234567890`.
   - A public channel can use `@channelname` instead.
5. In Minzo Dev, add a channel of kind **Telegram** and fill in **Bot token** and **Chat id**.

The message uses Telegram's HTML formatting. Every name in it is escaped, so a `<` in a branch
name shows as a `<`.

## Email

Email needs the organization's SMTP settings, configured on **Organization preferences > Email**
(the legacy `MZ_SMTP_*` environment variables seed that row once at first start, see
[configuration.md](configuration.md)). Until they are set, an email channel shows a warning, and a
test send says what to set.

## Generic webhook

A **Webhook** channel posts the event itself as JSON:
`{"event": "run.failed", "project": …, "pipeline": …, "runId": …, "url": …, "text": …}`.
Use it to feed another system. It is available for project channels only, because any user can
add a personal destination, and a webhook can point at any host on the server's network.

## Personal destinations

In **My account › Preferences**, under **Notifications for runs I queued**:

1. Choose **Add destination**.
2. Pick a kind (email or a chat app), fill in its fields, and tick the events:
   - **A run I queued failed**
   - **A run I queued succeeded**
   - **A run I queued is waiting for approval**
3. Save. Use **Send test** to check it.

Each destination has its own events. You may have up to 10. A run started by a trigger or a
schedule has no requester, so it never reaches a personal destination.
