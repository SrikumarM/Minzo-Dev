// SPDX-License-Identifier: Apache-2.0
//
// My account, Preferences tab (docs/web-ui.md section 4, ADR 0045): the signed-in user's own
// settings, kept on the server so they follow the user to any browser. One form, one Save; the
// look (theme, motion) and the displays (times, logs, lists) apply at once after Save. Props:
// session.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll } from '../hooks.js';
import { PERSONAL_EVENTS, deliveryLine, kindLabel, testResult } from '../lib/notifications.js';
import { ChannelForm, sendsTo } from './Notifications.jsx';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { normalize, use as applyPrefs } from '../lib/prefs.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { H2 } from '../ui/Panel.jsx';
import { useToast } from '../ui/Toast.jsx';

const SECTION = 'mb-8 min-w-0';
const PATH = '/api/me/notifications';
const HEAD = `${H2} mb-3 border-t-2 border-ink pt-3`;

function Choice({ label, hint, value, options, onChange }) {
  return (
    <Field label={label} hint={hint}>
      <select value={value} onChange={(e) => onChange(typeof value === 'number' ? Number(e.target.value) : e.target.value)}>
        {options.map(([v, text]) => (
          <option key={v} value={v}>
            {text}
          </option>
        ))}
      </select>
    </Field>
  );
}

function Check({ label, checked, onChange }) {
  return (
    <label className={CHECK}>
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

// zones lists the zone names the browser knows, with UTC first; the saved one is kept even when
// this browser has never heard of it.
const zones = (saved) => {
  const all = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : [];
  return [...new Set(['UTC', ...all, ...(saved ? [saved] : [])])];
};

export function Preferences({ session }) {
  const [saved, setSaved] = useState(session.prefs);
  const [f, setF] = useState(session.prefs);
  const act = useAction();
  const toast = useToast();
  const set = (k) => (v) => setF({ ...f, [k]: v });
  const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const dirty = JSON.stringify(f) !== JSON.stringify(saved);

  const submit = async (e) => {
    e.preventDefault();
    const done = await act.run(() => api('/api/me/preferences', { method: 'PUT', body: f }));
    if (!done) return;
    const next = applyPrefs(normalize(done.value));
    setSaved(next);
    setF(next);
    toast('Preferences saved');
    session.reload();
  };

  return (
    <>
      <form onSubmit={submit} aria-label="Preferences" className="grid items-start gap-x-12 lg:grid-cols-2">
        <section className={SECTION} aria-labelledby="pref-look">
          <h2 id="pref-look" className={HEAD}>
            Appearance
          </h2>
          <Choice
            label="Theme"
            value={f.theme}
            onChange={set('theme')}
            options={[
              ['system', 'Follow the system'],
              ['light', 'Light'],
              ['dark', 'Dark'],
            ]}
          />
          <Choice
            label="Animation"
            hint="Windows with Show animations turned off asks browsers for reduced motion. Choose On to see the running spinner anyway."
            value={f.motion}
            onChange={set('motion')}
            options={[
              ['system', 'Follow the system'],
              ['full', 'On'],
              ['reduce', 'Off'],
            ]}
          />
          <Check label="Start with the sidebar collapsed to icons" checked={f.sidebarCollapsed} onChange={set('sidebarCollapsed')} />
        </section>

        <section className={SECTION} aria-labelledby="pref-time">
          <h2 id="pref-time" className={HEAD}>
            Time and date
          </h2>
          <Choice
            label="Time zone"
            value={f.timeZone}
            onChange={set('timeZone')}
            options={[['', `The browser's zone (${browserZone})`], ...zones(f.timeZone).map((z) => [z, z])]}
          />
          <Choice
            label="Clock"
            value={f.timeFormat}
            onChange={set('timeFormat')}
            options={[
              ['auto', 'Automatic (24-hour)'],
              ['12h', '12-hour'],
              ['24h', '24-hour'],
            ]}
          />
          <Choice
            label="Times in lists"
            hint="Relative reads 12 min ago. The exact time is always on hover."
            value={f.timestamps}
            onChange={set('timestamps')}
            options={[
              ['relative', 'Relative'],
              ['absolute', 'Exact'],
            ]}
          />
          <Choice
            label="Date format"
            value={f.dateFormat}
            onChange={set('dateFormat')}
            options={[
              ['medium', '15 Oct 2026'],
              ['iso', '2026-10-15'],
              ['dmy', '15/10/2026'],
              ['mdy', '10/15/2026'],
            ]}
          />
        </section>

        <section className={SECTION} aria-labelledby="pref-start">
          <h2 id="pref-start" className={HEAD}>
            After sign-in and lists
          </h2>
          <Choice
            label="Landing page"
            value={f.landingPage}
            onChange={set('landingPage')}
            options={[
              ['dashboard', 'Dashboard'],
              ['pipelines', 'Pipelines'],
              ['overview', 'Overview of all projects'],
            ]}
          />
          <Choice
            label="Default project"
            hint="Sign-in opens this project. Without one it opens the project you used last."
            value={f.defaultProject}
            onChange={set('defaultProject')}
            options={[['', 'The last project used'], ...session.projects.map((p) => [p, p])]}
          />
          <Choice
            label="Rows per page in run lists"
            value={f.pageSize}
            onChange={set('pageSize')}
            options={[
              [25, '25'],
              [50, '50'],
              [100, '100'],
            ]}
          />
        </section>

        <section className={SECTION} aria-labelledby="pref-logs">
          <h2 id="pref-logs" className={HEAD}>
            Step logs
          </h2>
          <Check label="Wrap long lines" checked={f.logWrap} onChange={set('logWrap')} />
          <Check label="Show timestamps" checked={f.logTimestamps} onChange={set('logTimestamps')} />
          <Choice
            label="Text size"
            value={f.logFontSize}
            onChange={set('logFontSize')}
            options={[
              ['small', 'Small'],
              ['normal', 'Normal'],
              ['large', 'Large'],
            ]}
          />
        </section>

        <div className="lg:col-span-2">
          <Diagnostics error={act.error} />
          <div className="flex items-center gap-3">
            <button type="submit" className="primary" disabled={act.busy || !dirty}>
              Save preferences
            </button>
            <button type="button" disabled={act.busy || !dirty} onClick={() => setF(saved)}>
              Discard changes
            </button>
          </div>
        </div>
      </form>
      <PersonalNotifications />
    </>
  );
}

// PersonalNotifications lists the user's own destinations (ADR 0049): each gets the chosen events of
// the runs the user queued, through the same queue and retries as a project channel. It sits
// outside the preferences form, since its dialogs are forms of their own.
function PersonalNotifications() {
  const list = usePoll(() => api(PATH), 15000);
  const [editing, setEditing] = useState(null); // a destination, or {} for a new one
  const [deleting, setDeleting] = useState(null);
  const [tests, setTests] = useState({}); // id -> {busy} or {ok, text}
  const toast = useToast();
  const test = async (c) => {
    setTests((t) => ({ ...t, [c.id]: { busy: true } }));
    let result;
    try {
      result = testResult(await api(`${PATH}/${c.id}/test`, { method: 'POST' }));
    } catch (e) {
      result = { ok: false, text: e.message };
    }
    setTests((t) => ({ ...t, [c.id]: result }));
    list.reload();
  };
  const add = (
    <button type="button" onClick={() => setEditing({})}>
      Add destination
    </button>
  );
  return (
    <section className={`${SECTION} mt-4`} aria-labelledby="pref-notify">
      <h2 id="pref-notify" className={HEAD}>
        Notifications for runs I queued
      </h2>
      <p className="mb-3.5 max-w-[72ch] text-sm text-ink-2">
        Runs you queue by hand, redeploys you start, and their reruns. Each destination gets the events you tick. Changes here save at once.
      </p>
      <Panel poll={list} empty={(d) => d.items.length === 0} emptyText="No destinations. Add your email or a chat app to hear when your runs finish." emptyAction={add} actions={list.data?.items.length ? add : null}>
        {(d) => (
          <>
            {d.items.some((c) => c.kind === 'email') && !d.emailConfigured && (
              <p className="mb-3.5 rounded-ctl bg-warn-tint px-3 py-2 text-sm text-warn" role="status">
                This server has no mail settings, so email cannot send. An administrator sets CI_SMTP_HOST and CI_SMTP_FROM.
              </p>
            )}
            <Table label="Notification destinations" head={['Name', 'Sends to', 'When', 'Status', '']}>
              {d.items.map((c) => {
                const line = deliveryLine(c);
                const t = tests[c.id];
                return (
                  <tr key={c.id}>
                    <td>
                      <span className="font-semibold">{c.name}</span>
                      <span className="block text-[12.5px] text-ink-2">{kindLabel(c.kind)}</span>
                    </td>
                    <td className="max-w-[28ch] break-words">{sendsTo(c)}</td>
                    <td className="text-sm">{c.events.map((e) => PERSONAL_EVENTS.find((x) => x.id === e)?.label ?? e).join(', ')}</td>
                    <td>
                      <span className="grid justify-items-start gap-1">
                        <Chip lamp={c.enabled ? 'succeeded' : 'disabled'}>{c.enabled ? 'Active' : 'Disabled'}</Chip>
                        <span className={`text-sm ${line.lamp === 'failed' ? 'text-bad' : ''}`}>
                          {line.label} {line.at && <Time iso={line.at} />}
                        </span>
                        {line.detail && <span className="font-mono text-xs break-words text-ink-2">{line.detail}</span>}
                        {t && (
                          <span role="status" className={`text-sm ${t.busy ? 'text-ink-2' : t.ok ? 'text-ok' : 'text-bad'}`}>
                            {t.busy ? 'Sending a test message...' : t.text}
                          </span>
                        )}
                      </span>
                    </td>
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
                  </tr>
                );
              })}
            </Table>
          </>
        )}
      </Panel>
      {editing && (
        <ChannelForm
          channel={editing.id ? editing : null}
          path={PATH}
          personal
          onClose={(name) => {
            setEditing(null);
            if (name) {
              toast(editing.id ? `Destination ${name} saved` : `Destination ${name} added`);
              list.reload();
            }
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete destination ${deleting.name}?`}
          label="Delete destination"
          path={`${PATH}/${deleting.id}`}
          method="DELETE"
          text="Messages still waiting for it are not sent."
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast('Destination deleted');
              list.reload();
            }
          }}
        />
      )}
    </section>
  );
}
