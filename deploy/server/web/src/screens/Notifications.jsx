// SPDX-License-Identifier: Apache-2.0
//
// Notifications (docs/web-ui.md section 22): the project's channels (email, chat apps, webhook) and the
// subscriptions that send them run, approval, deployment and agent events. A webhook URL is
// write-only: the edit form shows "Set" with Replace and never a value.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { EVENTS, KINDS, PERSONAL_EVENTS, channelBody, deliveryLine, eventLabel, kindLabel, subscriptionBody, testResult } from '../lib/notifications.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Waiting } from '../ui/Dots.jsx';
import { CHECK, Field, LABEL } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';

// sendsTo is where a channel's messages go, without its secret.
export const sendsTo = (c) => (c.kind === 'email' ? c.recipients.join(', ') : c.kind === 'telegram' ? `Chat ${c.chatId}, bot token: Set` : 'Webhook URL: Set');

const SUB = 'block text-[12.5px] text-ink-2';
const WARN = 'mb-3.5 rounded-ctl bg-warn-tint px-3 py-2 text-sm text-warn';

export default function Notifications({ project, session }) {
  const base = `/api/projects/${encodeURIComponent(project)}/notifications`;
  const channels = usePoll(() => api(`${base}/channels`), 15000, [project]);
  const subs = usePoll(() => api(`${base}/subscriptions`), 15000, [project]);
  // The pipelines narrow a subscription; a caller who cannot list pipelines still manages the project's.
  const pipelines = usePoll(() => allPages(api, `/api/projects/${encodeURIComponent(project)}/pipelines`).catch(() => []), 0, [project]);
  const [editing, setEditing] = useState(null); // a channel, or {} for a new one
  const [deleting, setDeleting] = useState(null);
  const [subscribing, setSubscribing] = useState(null); // a subscription, or {} for a new one
  const [unsubscribing, setUnsubscribing] = useState(null);
  const [tests, setTests] = useState({}); // channel id -> {busy} or {ok, text}
  const toast = useToast();
  const edit = session.can('notifications.edit', project);
  const items = channels.data?.items ?? [];
  const named = (id) => items.find((c) => c.id === id)?.name ?? `Channel ${id}`;
  const [tab, setTab] = useState('channels');
  const TABS = [{ id: 'channels', label: 'Channels' }, { id: 'subscriptions', label: 'Subscriptions' }];
  const newChannel = edit && (
    <button type="button" className="primary" onClick={() => setEditing({})}>
      New channel
    </button>
  );
  const newSubscription = edit && (
    <button type="button" className="primary" disabled={items.length === 0} title={items.length === 0 ? 'Add a channel first' : undefined} onClick={() => setSubscribing({})}>
      New subscription
    </button>
  );

  const test = async (c) => {
    setTests((t) => ({ ...t, [c.id]: { busy: true } }));
    let result;
    try {
      result = testResult(await api(`${base}/channels/${c.id}/test`, { method: 'POST' }));
    } catch (e) {
      result = { ok: false, text: e.message };
    }
    setTests((t) => ({ ...t, [c.id]: result }));
    channels.reload();
  };

  return (
    <>
      <PageHeader
        title="Notifications"
        description={`Tell people when something in ${project} needs them: by email, in Slack, Teams, Discord, Google Chat or Telegram, or in any system that takes a webhook.`}
        actions={tab === 'channels' ? newChannel : newSubscription}
      />
      <Tabs label="Notifications" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'channels' && (
        <Panel
          poll={channels}
          empty={(d) => d.items.length === 0}
          emptyText={`${project} has no channels yet. Add one, then subscribe it to the events it should hear about.`}
        >
          {(d) => (
            <>
              {d.items.some((c) => c.kind === 'email') && !d.emailConfigured && (
                <p className={WARN} role="status">
                  Email is not set up, so email channels cannot send. An administrator configures it in Organization preferences, Email.
                </p>
              )}
              <Table label="Channels" head={['Name', 'Sends to', 'Status', ...(edit ? [''] : [])]}>
                {d.items.map((c) => {
                  const line = deliveryLine(c);
                  const t = tests[c.id];
                  return (
                    <tr key={c.id}>
                      <td>
                        <span className="font-semibold">{c.name}</span>
                        <span className={SUB}>{kindLabel(c.kind)}</span>
                      </td>
                      <td className="max-w-[28ch] break-words">{sendsTo(c)}</td>
                      <td>
                        <span className="grid justify-items-start gap-1">
                          <Chip lamp={c.enabled ? 'succeeded' : 'disabled'}>{c.enabled ? 'Active' : 'Disabled'}</Chip>
                          <span className="text-sm">
                            {line.lamp === 'failed' ? <span className="text-bad">{line.label}</span> : line.label}
                            {line.at && (
                              <>
                                {' '}
                                <Time iso={line.at} />
                              </>
                            )}
                          </span>
                          {line.detail && <span className="font-mono text-xs break-words text-ink-2">{line.detail}</span>}
                          {line.waiting && <span className={SUB}>{line.waiting}</span>}
                          {t && (
                            <span role="status" className={`text-sm ${t.busy ? 'text-ink-2' : t.ok ? 'text-ok' : 'text-bad'}`}>
                              {t.busy ? <Waiting>Sending a test message</Waiting> : t.text}
                            </span>
                          )}
                        </span>
                      </td>
                      {edit && (
                        <td className="text-right whitespace-nowrap">
                          <span className="inline-flex items-center gap-1">
                            <button type="button" className="text" aria-label={`Send a test message to ${c.name}`} disabled={t?.busy} onClick={() => test(c)}>
                              Send test
                            </button>
                            <button type="button" className="text" aria-label={`Edit ${c.name}`} onClick={() => setEditing(c)}>
                              Edit
                            </button>
                            <OverflowMenu label={`More actions for ${c.name}`} items={[{ label: 'Delete', danger: true, onSelect: () => setDeleting(c) }]} />
                          </span>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </Table>
            </>
          )}
        </Panel>
      )}
      {tab === 'subscriptions' && (
        <Panel
          poll={subs}
          empty={(d) => d.items.length === 0}
          emptyText="Nothing is sent yet. A subscription picks the events a channel hears about, for the whole project or for one pipeline."
        >
          {(d) => (
            <Table label="Subscriptions" head={['Channel', 'Applies to', 'Events', ...(edit ? [''] : [])]}>
              {d.items.map((s) => (
                <tr key={s.id}>
                  <td className="font-semibold">{named(s.channelId)}</td>
                  <td>{s.pipeline ? `Pipeline ${s.pipeline}` : `All of ${project}`}</td>
                  <td>
                    <span className="flex flex-wrap gap-1.5">
                      {s.events.map((e) => (
                        <span key={e} className="rounded-chip bg-tint px-[7px] py-px text-xs font-semibold">
                          {eventLabel(e)}
                        </span>
                      ))}
                    </span>
                  </td>
                  {edit && (
                    <td className="text-right whitespace-nowrap">
                      <span className="inline-flex items-center gap-1">
                        <button type="button" className="text" aria-label={`Change the events of the ${named(s.channelId)} subscription`} onClick={() => setSubscribing(s)}>
                          Edit
                        </button>
                        <OverflowMenu
                          label={`More actions for the ${named(s.channelId)} subscription`}
                          items={[{ label: 'Delete', danger: true, onSelect: () => setUnsubscribing(s) }]}
                        />
                      </span>
                    </td>
                  )}
                </tr>
              ))}
            </Table>
          )}
        </Panel>
      )}

      {editing && (
        <ChannelForm
          channel={editing.id ? editing : null}
          path={`${base}/channels`}
          onClose={(name) => {
            setEditing(null);
            if (name) {
              toast(editing.id ? `Channel ${name} saved` : `Channel ${name} created`);
              channels.reload();
            }
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete channel ${deleting.name}?`}
          label="Delete channel"
          path={`${base}/channels/${deleting.id}`}
          text="Its subscriptions and the messages still waiting to be sent are deleted with it. Messages already sent stay where they arrived."
          onClose={(changed) => {
            setDeleting(null);
            if (changed) {
              toast(`Channel ${deleting.name} deleted`);
              channels.reload();
              subs.reload();
            }
          }}
        />
      )}
      {subscribing && (
        <SubscriptionForm
          sub={subscribing.id ? subscribing : null}
          base={base}
          channels={items}
          pipelines={pipelines.data ?? []}
          channelName={named}
          onClose={(done) => {
            setSubscribing(null);
            if (done) {
              toast(subscribing.id ? 'Subscription saved' : 'Subscription created');
              subs.reload();
            }
          }}
        />
      )}
      {unsubscribing && (
        <Confirm
          title="Delete this subscription?"
          label="Delete subscription"
          path={`${base}/subscriptions/${unsubscribing.id}`}
          text={`${named(unsubscribing.channelId)} stops hearing about ${unsubscribing.events.map(eventLabel).join(', ').toLowerCase()}${unsubscribing.pipeline ? ` for ${unsubscribing.pipeline}` : ''}.`}
          onClose={(changed) => {
            setUnsubscribing(null);
            if (changed) {
              toast('Subscription deleted');
              subs.reload();
            }
          }}
        />
      )}
    </>
  );
}

// ChannelForm adds or edits a channel at path (the collection URL). personal: a destination of My
// account, which picks its events and leaves out the generic webhook (ADR 0049).
export function ChannelForm({ channel, path, personal = false, onClose }) {
  const [f, setF] = useState(() => ({
    kind: channel?.kind ?? (personal ? 'email' : 'slack'),
    name: channel?.name ?? '',
    url: '',
    chatId: channel?.chatId ?? '',
    replaceUrl: !channel,
    recipients: (channel?.recipients ?? []).join('\n'),
    enabled: channel?.enabled ?? true,
    ...(personal && { events: channel?.events ?? ['run.failed'] }),
  }));
  const act = useAction();
  const set = (k) => (e) => setF({ ...f, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });
  const toggle = (id) => (e) => setF({ ...f, events: e.target.checked ? [...f.events, id] : f.events.filter((x) => x !== id) });
  const submit = async () => {
    const body = channelBody(channel, f);
    const call = channel ? () => api(`${path}/${channel.id}`, { method: 'PATCH', body }) : () => api(path, { method: 'POST', body });
    if (await act.run(call)) onClose(f.name.trim());
  };
  const kind = KINDS.find((k) => k.id === f.kind);
  const telegram = f.kind === 'telegram';
  const secret = telegram ? 'Bot token' : 'Webhook URL';
  return (
    <Dialog
      title={channel ? `Edit ${channel.name}` : personal ? 'New destination' : 'New channel'}
      onClose={() => onClose(null)}
      onSubmit={submit}
      submitLabel={channel ? 'Save' : personal ? 'Add destination' : 'Create channel'}
      submitDisabled={personal && f.events.length === 0}
      busy={act.busy}
      error={act.error}
    >
      {channel ? (
        <p className="text-ink-2">A {kind?.label ?? f.kind} channel. The kind cannot change.</p>
      ) : (
        <Field label="Kind">
          <select value={f.kind} onChange={set('kind')}>
            {KINDS.filter((k) => !personal || k.personal).map((k) => (
              <option key={k.id} value={k.id}>
                {k.label}
              </option>
            ))}
          </select>
        </Field>
      )}
      <Field label="Name">
        <input required maxLength={100} value={f.name} onChange={set('name')} />
      </Field>
      {f.kind === 'email' ? (
        <Field label="Recipients" hint="Email addresses, one per line. Up to 20.">
          <textarea required rows={4} autoComplete="off" spellCheck={false} value={f.recipients} onChange={set('recipients')} />
        </Field>
      ) : (
        <>
          {f.replaceUrl ? (
            <Field
              label={secret}
              hint={`${telegram ? 'The token @BotFather gives, like 123456789:AAE…' : kind?.hint} It works like a password: it is stored encrypted and never shown again.`}
            >
              <input type="password" required autoComplete="off" value={f.url} onChange={set('url')} />
            </Field>
          ) : (
            <div className="mb-3.5 flex flex-col gap-[5px]">
              <span className={LABEL}>{secret}</span>
              <span className="flex min-h-9 items-center justify-between gap-3 rounded-ctl bg-tint px-2.5 font-semibold">
                Set
                <button type="button" className="text" aria-label={`Replace ${secret.toLowerCase()}`} onClick={() => setF({ ...f, replaceUrl: true })}>
                  Replace
                </button>
              </span>
            </div>
          )}
          {telegram && (
            <Field label="Chat id" hint="Add the bot to the chat, send a message, and read chat.id at api.telegram.org/bot<token>/getUpdates. A group's id is negative; a public channel may be @name.">
              <input required autoComplete="off" spellCheck={false} value={f.chatId} onChange={set('chatId')} />
            </Field>
          )}
        </>
      )}
      {personal && (
        <fieldset className="mb-1 border-0 p-0">
          <legend className={`${LABEL} mb-1.5`}>Send when</legend>
          {PERSONAL_EVENTS.map((e) => (
            <label key={e.id} className={CHECK}>
              <input type="checkbox" checked={f.events.includes(e.id)} onChange={toggle(e.id)} />
              {e.label}
            </label>
          ))}
        </fieldset>
      )}
      <label className={CHECK}>
        <input type="checkbox" checked={f.enabled} onChange={set('enabled')} />
        {personal ? 'Send to this destination' : 'Send to this channel'}
      </label>
    </Dialog>
  );
}

function SubscriptionForm({ sub, base, channels, pipelines, channelName, onClose }) {
  const [f, setF] = useState(() => ({
    channelId: String(sub?.channelId ?? channels[0]?.id ?? ''),
    pipelineId: sub?.pipelineId == null ? '' : String(sub.pipelineId),
    events: sub?.events ?? ['run.failed'],
  }));
  const act = useAction();
  const toggle = (id) => (e) => setF({ ...f, events: e.target.checked ? [...f.events, id] : f.events.filter((x) => x !== id) });
  const whole = f.pipelineId === '';
  const events = EVENTS.filter((e) => whole || e.id !== 'agent.offline');
  const body = subscriptionBody({ ...f, events: f.events.filter((id) => whole || id !== 'agent.offline') });
  const submit = async () => {
    const call = sub ? () => api(`${base}/subscriptions/${sub.id}`, { method: 'PATCH', body: { events: body.events } }) : () => api(`${base}/subscriptions`, { method: 'POST', body });
    if (await act.run(call)) onClose(true);
  };
  return (
    <Dialog
      title={sub ? 'Change events' : 'New subscription'}
      onClose={() => onClose(false)}
      onSubmit={submit}
      submitLabel={sub ? 'Save subscription' : 'Create subscription'}
      submitDisabled={body.events.length === 0}
      busy={act.busy}
      error={act.error}
    >
      {sub ? (
        <p className="text-ink-2">
          {channelName(sub.channelId)}, {sub.pipeline ? `pipeline ${sub.pipeline}` : 'the whole project'}. Delete the subscription to move it to another scope.
        </p>
      ) : (
        <>
          <Field label="Channel">
            <select value={f.channelId} onChange={(e) => setF({ ...f, channelId: e.target.value })}>
              {channels.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Applies to" hint="A channel has one subscription for the whole project and one for each pipeline.">
            <select value={f.pipelineId} onChange={(e) => setF({ ...f, pipelineId: e.target.value })}>
              <option value="">The whole project</option>
              {pipelines.map((p) => (
                <option key={p.id} value={p.id}>
                  Pipeline {p.name}
                </option>
              ))}
            </select>
          </Field>
        </>
      )}
      <fieldset className="mb-1 border-0 p-0">
        <legend className={`${LABEL} mb-1.5`}>Events</legend>
        {events.map((e) => (
          <label key={e.id} className="mb-2 flex items-start gap-2 max-sm:min-h-11 [&>input]:mt-1 [&>input]:size-4 [&>input]:flex-none">
            <input type="checkbox" checked={f.events.includes(e.id)} onChange={toggle(e.id)} />
            <span>
              {e.label}
              <span className="block text-sm text-ink-2">{e.hint}</span>
            </span>
          </label>
        ))}
      </fieldset>
    </Dialog>
  );
}
