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

export const FORMATS = [
  { id: 'teams', label: 'Microsoft Teams' },
  { id: 'slack', label: 'Slack' },
  { id: 'json', label: 'Plain JSON' },
];

export const formatLabel = (id) => FORMATS.find((f) => f.id === id)?.label ?? id;

// recipientsOf reads the Recipients box: addresses separated by commas, semicolons, spaces or lines.
export const recipientsOf = (text) => text.split(/[\s,;]+/).filter(Boolean);

// channelBody is the request body of the channel dialog. An edit sends only what the user changed:
// the webhook URL only when replaced, and never the kind.
export function channelBody(channel, f) {
  const body = { name: f.name.trim(), enabled: f.enabled };
  if (!channel) body.kind = f.kind;
  if (f.kind === 'email') {
    body.recipients = recipientsOf(f.recipients);
  } else {
    body.format = f.format;
    if (f.replaceUrl) body.url = f.url.trim();
  }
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
