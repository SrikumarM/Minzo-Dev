// SPDX-License-Identifier: Apache-2.0
//
// My account, Preferences tab (docs/web-ui.md section 4, ADR 0045): the signed-in user's own
// settings, kept on the server so they follow the user to any browser. One form, one Save; the
// look (theme, motion) and the displays (times, logs, lists) apply at once after Save. Props:
// session.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction } from '../hooks.js';
import { normalize, use as applyPrefs } from '../lib/prefs.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { H2 } from '../ui/Panel.jsx';
import { useToast } from '../ui/Toast.jsx';

const SECTION = 'mb-8 min-w-0';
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

      <section className={SECTION} aria-labelledby="pref-notify">
        <h2 id="pref-notify" className={HEAD}>
          Notifications for runs I queued
        </h2>
        <p className="mb-3.5 text-sm text-ink-2">These choices are saved, but nothing is sent to a person yet. Notifications are project channels (Notifications in a project).</p>
        <Check label="When a run fails" checked={f.notifyRunFailed} onChange={set('notifyRunFailed')} />
        <Check label="When a run succeeds" checked={f.notifyRunSucceeded} onChange={set('notifyRunSucceeded')} />
        <Field label="Email address" hint="Where they will go.">
          <input type="email" autoComplete="email" maxLength={254} value={f.notifyEmail} onChange={(e) => set('notifyEmail')(e.target.value)} />
        </Field>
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
  );
}
