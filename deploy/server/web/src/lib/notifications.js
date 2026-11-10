// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers of the Notifications screen (docs/web-ui.md section 22): the events and their
// words, the request bodies of the two dialogs, and the delivery line of a channel.

// EVENTS are the events a subscription may name, in the order the dialog lists them.
export const EVENTS = [
  { id: 'run.failed', label: 'Run failed', hint: 'A run of the project ended Failed.' },
  { id: 'run.succeeded', label: 'Run succeeded', hint: 'A run ended Succeeded or Succeeded with issues. Off unless chosen: busy projects send many.' },
  { id: 'approval.waiting', label: 'Approval waiting', hint: 'A stage or a ManualApproval step waits for someone to approve.' },
  { id: 'deployment.finished', label: 'Deployment finished', hint: 'A deployment job to an environment ended, passed or failed.' },
  { id: 'agent.offline', label: 'Agent offline', hint: 'An agent that is a resource of an environment in this project stopped answering. Whole project only.' },
];

export const eventLabel = (id) => EVENTS.find((e) => e.id === id)?.label ?? id;

// KINDS are the channel kinds, in the order the dialog lists them, with where to get each one's
// address (docs/notifications.md). personal: a personal destination may be of that kind.
export const KINDS = [
  { id: 'email', label: 'Email', personal: true },
  { id: 'slack', label: 'Slack', personal: true, hint: 'In Slack, api.slack.com/apps › your app › Incoming Webhooks › Add New Webhook. It starts with https://hooks.slack.com/.' },
  {
    id: 'teams',
    label: 'Microsoft Teams',
    personal: true,
    hint: 'In the Teams channel, ⋯ › Workflows › Post to a channel when a webhook request is received. Copy the URL the workflow shows.',
  },
  { id: 'discord', label: 'Discord', personal: true, hint: 'In Discord, Server Settings › Integrations › Webhooks › New Webhook › Copy Webhook URL.' },
  { id: 'googlechat', label: 'Google Chat', personal: true, hint: 'In the space, Apps & integrations › Webhooks › Add webhook. It starts with https://chat.googleapis.com/.' },
  { id: 'telegram', label: 'Telegram', personal: true },
  { id: 'webhook', label: 'Webhook (JSON)', personal: false, hint: 'Any https address. It gets the event as JSON.' },
];

export const kindLabel = (id) => KINDS.find((k) => k.id === id)?.label ?? id;

// PERSONAL_EVENTS are the events of a personal destination: those of runs the user queued.
export const PERSONAL_EVENTS = [
  { id: 'run.failed', label: 'A run I queued failed' },
  { id: 'run.succeeded', label: 'A run I queued succeeded' },
  { id: 'approval.waiting', label: 'A run I queued is waiting for approval' },
];

// recipientsOf reads the Recipients box: addresses separated by commas, semicolons, spaces or lines.
export const recipientsOf = (text) => text.split(/[\s,;]+/).filter(Boolean);

// channelBody is the request body of the channel dialog. An edit sends only what the user changed:
// the URL or bot token only when replaced, and never the kind. f.events is sent when set (a
// personal destination), in the order of PERSONAL_EVENTS.
export function channelBody(channel, f) {
  const body = { name: f.name.trim(), enabled: f.enabled };
  if (!channel) body.kind = f.kind;
  if (f.kind === 'email') {
    body.recipients = recipientsOf(f.recipients);
  } else if (f.kind === 'telegram') {
    body.chatId = f.chatId.trim();
    if (f.replaceUrl) body.botToken = f.url.trim();
  } else if (f.replaceUrl) {
    body.url = f.url.trim();
  }
  if (f.events) body.events = PERSONAL_EVENTS.map((e) => e.id).filter((id) => f.events.includes(id));
  return body;
}

// subscriptionBody is the request body of a new subscription; events keep the order of EVENTS.
export const subscriptionBody = (f) => ({
  channelId: Number(f.channelId),
  pipelineId: f.pipelineId === '' ? null : Number(f.pipelineId),
  events: EVENTS.map((e) => e.id).filter((id) => f.events.includes(id)),
});

// deliveryLine tells how a channel's messages are doing: {lamp, label, detail}.
export function deliveryLine(c) {
  const d = c.delivery ?? {};
  const waiting = d.pending ? `${d.pending} waiting to be sent` : '';
  if (d.lastOk === false) return { lamp: 'failed', label: 'Last message failed', detail: d.lastError ?? '', waiting };
  if (d.lastOk === true) return { lamp: 'succeeded', label: 'Last message sent', at: d.lastAt, waiting };
  return { lamp: null, label: 'Nothing sent yet', waiting };
}

// testResult words the answer of a test send: {ok, text}.
export const testResult = (r) => (r.ok ? { ok: true, text: 'Test message sent.' } : { ok: false, text: r.error || 'The test message was not sent.' });
