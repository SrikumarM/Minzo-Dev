// SPDX-License-Identifier: Apache-2.0
//
// Organization preferences (rebrand R2–R4): the one screen that sets the application identity, the
// appearance and regional defaults with their locks, and the brandings. Tabs switch the view in
// place; each is a small form that PUTs the whole settings row (a save merges its slice onto the
// rest) or works the brandings list. A change to the name, logo or active branding is applied to
// the running shell at once by re-reading the public identity endpoint.
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll } from '../hooks.js';
import { appNameProblem, paletteOf } from '../lib/branding.js';
import { apply as applyIdentity } from '../lib/identity.js';
import { use as applyPrefs } from '../lib/prefs.js';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Dots } from '../ui/Dots.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Settings as Approvals } from './ApprovalRequests.jsx';
import { RetentionDefault } from './Retention.jsx';
import SignIn, { SignInPolicy, SignInTwoStep } from './SignIn.jsx';

const THEMES = [['system', 'Follow the system'], ['light', 'Light'], ['dark', 'Dark']];
const FONTS = [['org', 'Branding font'], ['geist', 'Geist'], ['montserrat', 'Montserrat'], ['system', 'System sans']];
const LANDINGS = [['dashboard', 'Dashboard'], ['pipelines', 'Pipelines'], ['overview', 'All projects overview']];
const TEXT_SIZES = [['xsmall', 'Very small'], ['small', 'Small'], ['compact', 'Compact'], ['default', 'Default'], ['large', 'Large']];
const TIME_FORMATS = [['auto', 'Automatic'], ['12h', '12-hour'], ['24h', '24-hour']];
const DATE_FORMATS = [['medium', '15 Oct 2026'], ['iso', '2026-10-15'], ['dmy', '15/10/2026'], ['mdy', '10/15/2026']];
const TIMESTAMPS = [['relative', 'Relative (2 hours ago)'], ['absolute', 'Absolute']];

// refreshIdentity re-reads the public identity so the wordmark, logo, title and branding of the
// running shell match a just-saved change.
const refreshIdentity = () => api('/api/org/identity').then(applyIdentity).catch(() => {});

// LogoThumb shows a logo image, falling back to `fallback` (the mark, or the name's initial) when
// there is no src or the image fails to load, so a branding whose logo is missing shows the mark
// rather than a broken-image icon. The src is keyed so a changed logo retries the load.
function LogoThumb({ src, fallback, className }) {
  const [bad, setBad] = useState(false);
  if (!src || bad) return fallback;
  return <img key={src} src={src} alt="" className={className} onError={() => setBad(true)} />;
}

function Select({ value, onChange, options, disabled }) {
  return (
    <select value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
      {options.map(([v, label]) => (
        <option key={v} value={v}>
          {label}
        </option>
      ))}
    </select>
  );
}

export default function OrgPreferences({ session }) {
  const canOrg = session.can('org.view');
  const canBranding = session.can('branding.view');
  const canAuth = session.can('auth.view');
  const canSecurity = session.can('security.view');
  const canMfa = session.can('mfa.view');
  const canRetention = session.can('retentiondefaults.view');
  const canApprovals = session.can('requests.manage');
  const manage = session.can('org.settings.manage');
  const brandingManage = session.can('branding.manage');
  // Every tab is its own permission now (rebrand), so a role can hold any one apart: Branding on
  // branding.view, Appearance on org.view (the only one that reads the settings row), Single sign-on
  // on auth.view, MFA on mfa.view, Security on security.view, Approvals on requests.manage,
  // Housekeeping on retentiondefaults.view.
  const tabs = [
    canBranding && { id: 'branding', label: 'Branding' },
    canOrg && { id: 'appearance', label: 'Appearance defaults' },
    canOrg && { id: 'email', label: 'Email' },
    canOrg && { id: 'mcp', label: 'MCP' },
    canAuth && { id: 'sso', label: 'Single sign-on' },
    canMfa && { id: 'twostep', label: 'MFA' },
    canSecurity && { id: 'security', label: 'Security' },
    canApprovals && { id: 'approvals', label: 'Approvals' },
    canRetention && { id: 'housekeeping', label: 'Housekeeping' },
  ].filter(Boolean);
  const [tab, setTab] = useState(tabs[0]?.id);
  const settings = usePoll(() => (canOrg ? api('/api/org/settings') : Promise.resolve(null)), null);
  return (
    <>
      <PageHeader title="Organization preferences" description="The identity, defaults, single sign-on, security and housekeeping everyone in this organization shares." />
      <Tabs label="Organization preferences" tabs={tabs} value={tab} onChange={setTab} />
      {tab === 'branding' && <Branding manage={brandingManage} />}
      {tab === 'appearance' && (
        <Panel poll={settings}>{(d) => <Appearance key={JSON.stringify(d.defaults) + JSON.stringify(d.locks)} d={d} manage={manage} reload={settings.reload} />}</Panel>
      )}
      {tab === 'email' && <Email manage={manage} />}
      {tab === 'mcp' && <Mcp manage={manage} />}
      {tab === 'sso' && <SignIn session={session} embedded />}
      {tab === 'twostep' && <SignInTwoStep session={session} embedded />}
      {tab === 'security' && <SignInPolicy session={session} embedded />}
      {tab === 'approvals' && <Approvals />}
      {tab === 'housekeeping' && <RetentionDefault session={session} embedded />}
    </>
  );
}

// putSettings sends the whole row with patch merged in, because PUT replaces.
const putSettings = (d, patch) =>
  api('/api/org/settings', {
    method: 'PUT',
    body: {
      appName: d.appName,
      activeBrandingId: d.activeBrandingId,
      defaultBrandingId: d.defaultBrandingId,
      defaults: d.defaults,
      locks: d.locks,
      ...patch,
    },
  });

function Appearance({ d, manage, reload }) {
  // Seed textSize so a settings row saved before this field existed shows the shipped default
  // (scale 1), not the first option (compact), in the picker.
  const [def, setDef] = useState({ textSize: 'default', ...d.defaults });
  const [locks, setLocks] = useState(d.locks);
  const act = useAction();
  const toast = useToast();
  const set = (k, v) => setDef({ ...def, [k]: v });
  const lock = (k, v) => setLocks({ ...locks, [k]: v });
  const save = async (e) => {
    e.preventDefault();
    // Regional values stay organization-wide (rebrand: folded in here from the Regional tab), so force
    // their locks on top of whatever the appearance rows set.
    const merged = { ...locks, timeZone: true, timeFormat: true, dateFormat: true, timestamps: true };
    if (!(await act.run(() => putSettings(d, { defaults: def, locks: merged })))) return;
    await refreshIdentity();
    // Re-apply the signed-in user's effective preferences so a changed default theme/font/etc. shows
    // at once, without a reload; prefs.use normalizes and sets the root data-theme/font.
    applyPrefs(await api('/api/me/preferences'));
    toast('Defaults saved');
    reload();
  };
  const row = (k, label, options) => (
    <div className="mb-4">
      <Field label={label}>
        <Select value={def[k] ?? options[0][0]} onChange={(v) => set(k, v)} options={options} disabled={!manage || act.busy} />
      </Field>
      <label className={CHECK}>
        <input type="checkbox" disabled={!manage || act.busy} checked={!locks[k]} onChange={(e) => lock(k, !e.target.checked)} />
        Users may change this on their own account
      </label>
    </div>
  );
  return (
    <form onSubmit={save} noValidate className="max-w-[560px]">
      <p className="mb-4 max-w-[72ch] text-sm text-ink-2">The starting look for everyone. Where you allow it, a user can override the value on their own account; where you do not, it stays the organization's.</p>
      {row('theme', 'Default theme', THEMES)}
      {row('font', 'Default font', FONTS)}
      {row('textSize', 'Default text size', TEXT_SIZES)}
      {row('landingPage', 'First landing page', LANDINGS)}
      <div className="mb-4">
        <Field label="Rows per page in lists">
          <Select
            value={String(def.pageSize ?? 10)}
            onChange={(v) => set('pageSize', Number(v))}
            options={[
              ['10', '10'],
              ['50', '50'],
              ['100', '100'],
            ]}
            disabled={!manage || act.busy}
          />
        </Field>
        <label className={CHECK}>
          <input type="checkbox" disabled={!manage || act.busy} checked={!locks.pageSize} onChange={(e) => lock('pageSize', !e.target.checked)} />
          Users may change this on their own account
        </label>
      </div>
      <h3 className="mt-6 mb-1 text-base font-bold">Regional</h3>
      <p className="mb-3.5 max-w-[72ch] text-sm text-ink-2">
        Run timestamps, audit entries and schedules read the same for everyone, so these are organization-wide and users cannot change them.
      </p>
      <Field label="Timezone" hint="An IANA name, or leave it blank to use each browser's zone.">
        <input type="text" value={def.timeZone ?? ''} placeholder="Asia/Kuala_Lumpur" disabled={!manage || act.busy} onChange={(e) => set('timeZone', e.target.value)} />
      </Field>
      <Field label="Time format">
        <Select value={def.timeFormat ?? 'auto'} onChange={(v) => set('timeFormat', v)} options={TIME_FORMATS} disabled={!manage || act.busy} />
      </Field>
      <Field label="Date format">
        <Select value={def.dateFormat ?? 'medium'} onChange={(v) => set('dateFormat', v)} options={DATE_FORMATS} disabled={!manage || act.busy} />
      </Field>
      <Field label="Timestamps">
        <Select value={def.timestamps ?? 'relative'} onChange={(v) => set('timestamps', v)} options={TIMESTAMPS} disabled={!manage || act.busy} />
      </Field>
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary" disabled={act.busy}>
          {act.busy && <Dots />}
          Save defaults
        </button>
      )}
    </form>
  );
}

// --- Email tab ---

const TLS_MODES = [['starttls', 'STARTTLS (port 587)'], ['tls', 'TLS (port 465)'], ['none', 'None']];

// Email is the organization's outgoing-email (SMTP) settings, which every notification email uses.
// It reads and writes GET/PUT /api/org/smtp; the password is write-only and never read back.
function Email({ manage }) {
  const poll = usePoll(() => api('/api/org/smtp'), null);
  return (
    <Panel poll={poll}>{(d) => <EmailForm key={JSON.stringify(d)} d={d} manage={manage} reload={poll.reload} />}</Panel>
  );
}

function EmailForm({ d, manage, reload }) {
  const [host, setHost] = useState(d.host);
  const [port, setPort] = useState(String(d.port));
  const [tls, setTls] = useState(d.tls);
  const [from, setFrom] = useState(d.from);
  const [username, setUsername] = useState(d.username);
  const [password, setPassword] = useState('');
  const [clearPassword, setClearPassword] = useState(false);
  const [to, setTo] = useState('');
  const act = useAction();
  const test = useAction();
  const toast = useToast();
  const disabled = !manage || act.busy;
  const save = async (e) => {
    e.preventDefault();
    const body = { host, port: Number(port), tls, from, username };
    if (clearPassword) body.clearPassword = true;
    else if (password) body.password = password;
    if (!(await act.run(() => api('/api/org/smtp', { method: 'PUT', body })))) return;
    setPassword('');
    setClearPassword(false);
    toast('Email settings saved');
    reload();
  };
  // The test endpoint answers 200 with {ok:false, error} when the message cannot be sent, so turn a
  // non-ok answer into a thrown error for Diagnostics to show.
  const sendTest = async () => {
    const ran = await test.run(async () => {
      const r = await api('/api/org/smtp/test', { method: 'POST', body: { to } });
      if (!r.ok) throw new Error(r.error || 'The test message could not be sent');
      return r;
    });
    if (ran) toast(`Test email sent to ${to}`);
  };
  return (
    <form onSubmit={save} noValidate className="max-w-[560px]">
      <p className="mb-4 max-w-[72ch] text-sm text-ink-2">
        The SMTP server notification emails are sent through. Leave the host blank to turn email off. Changes take effect at once, with no restart.
      </p>
      <Field label="SMTP host" hint="Leave blank to turn email off.">
        <input type="text" value={host} placeholder="smtp.example.internal" disabled={disabled} onChange={(e) => setHost(e.target.value)} />
      </Field>
      <div className="flex gap-4">
        <Field label="Port">
          <input type="number" min="1" max="65535" value={port} disabled={disabled} onChange={(e) => setPort(e.target.value)} className="w-28" />
        </Field>
        <Field label="Encryption">
          <Select value={tls} onChange={setTls} options={TLS_MODES} disabled={disabled} />
        </Field>
      </div>
      <Field label="From address" hint="The address notification emails come from.">
        <input type="email" value={from} placeholder="minzo@example.internal" disabled={disabled} onChange={(e) => setFrom(e.target.value)} />
      </Field>
      <Field label="Username" hint="Leave blank for a server that needs no sign-in.">
        <input type="text" value={username} autoComplete="off" disabled={disabled} onChange={(e) => setUsername(e.target.value)} />
      </Field>
      <Field label="Password" hint={d.hasPassword ? 'A password is stored. Leave blank to keep it.' : 'The password for the username, if any.'}>
        <input type="password" value={password} autoComplete="new-password" disabled={disabled || clearPassword} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      {d.hasPassword && (
        <label className={CHECK}>
          <input type="checkbox" disabled={disabled} checked={clearPassword} onChange={(e) => setClearPassword(e.target.checked)} />
          Remove the stored password (sign in with none)
        </label>
      )}
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary" disabled={act.busy}>
          {act.busy && <Dots />}
          Save email settings
        </button>
      )}
      {manage && (
        <fieldset className="mt-6 border-t border-rule pt-4">
          <legend className="text-sm font-semibold">Send a test email</legend>
          <p className="mb-2 text-sm text-ink-2">Uses the settings last saved. Save first if you have changed anything above.</p>
          <div className="flex flex-wrap items-end gap-3">
            <Field label="To">
              <input type="email" value={to} placeholder="you@example.internal" disabled={test.busy} onChange={(e) => setTo(e.target.value)} />
            </Field>
            <button type="button" disabled={test.busy || !to} onClick={sendTest}>
              {test.busy && <Dots />}
              Send test
            </button>
          </div>
          <Diagnostics error={test.error} />
        </fieldset>
      )}
    </form>
  );
}

// --- MCP tab ---

// Mcp turns the Model Context Protocol endpoint (POST /api/mcp) on or off for the whole server. It
// reads and writes GET/PUT /api/org/mcp; the change applies at once, with no restart.
function Mcp({ manage }) {
  const poll = usePoll(() => api('/api/org/mcp'), null);
  return <Panel poll={poll}>{(d) => <McpForm key={String(d.enabled)} d={d} manage={manage} reload={poll.reload} />}</Panel>;
}

function McpForm({ d, manage, reload }) {
  const [enabled, setEnabled] = useState(d.enabled);
  const act = useAction();
  const toast = useToast();
  const save = async (e) => {
    e.preventDefault();
    if (!(await act.run(() => api('/api/org/mcp', { method: 'PUT', body: { enabled } })))) return;
    toast(enabled ? 'MCP endpoint turned on' : 'MCP endpoint turned off');
    reload();
  };
  return (
    <form onSubmit={save} noValidate className="max-w-[560px]">
      <p className="mb-4 max-w-[72ch] text-sm text-ink-2">
        Lets an assistant such as Claude Code read this server and queue, cancel or rerun work through POST /api/mcp. It takes an API token only, and each call needs the same
        permissions as the matching REST call. Turned off, the endpoint answers 404. Changes take effect at once, with no restart.
      </p>
      <label className={CHECK}>
        <input type="checkbox" disabled={!manage || act.busy} checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        Serve the MCP endpoint
      </label>
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary mt-4" disabled={act.busy || enabled === d.enabled}>
          {act.busy && <Dots />}
          Save
        </button>
      )}
    </form>
  );
}

// --- Branding tab ---

const hex = (h) => /^#[0-9a-fA-F]{6}$/.test(h);
function mix(h, t, up) {
  const n = (i) => parseInt(h.slice(i, i + 2), 16);
  const [r, g, b] = [n(1), n(3), n(5)];
  const f = (c) => Math.round(up ? c + (255 - c) * t : c * (1 - t));
  return `rgb(${f(r)} ${f(g)} ${f(b)})`;
}

function Branding({ manage }) {
  // The list carries the active and default branding ids, so applying a branding needs branding.view
  // alone, never org.view to read the settings row (rebrand).
  const list = usePoll(() => api('/api/org/brandings'), null);
  const [editing, setEditing] = useState(null); // {} for new, a row for edit
  const [deleting, setDeleting] = useState(null);
  const act = useAction();
  const toast = useToast();
  const d = list.data;
  // Applying a branding and setting the default are branding.manage actions on their own narrow
  // routes, not an org-settings PUT (rebrand).
  const apply = async (id, which) => {
    const path = which === 'default' ? '/api/org/default-branding' : '/api/org/active-branding';
    if (!(await act.run(() => api(path, { method: 'PUT', body: { brandingId: String(id) } })))) return;
    if (which !== 'default') await refreshIdentity();
    toast(which === 'default' ? 'Default branding set' : 'Branding applied');
    list.reload();
  };
  return (
    <>
      <div className="mb-4 flex items-center justify-between gap-3">
        <p className="max-w-[72ch] text-sm text-ink-2">Pick the look for everyone, or build your own. Applying a branding re-skins every screen at once; Minzo default is the look shipped with the product.</p>
        {manage && (
          <button type="button" className="primary shrink-0" onClick={() => setEditing({})}>
            Create branding
          </button>
        )}
      </div>
      <Diagnostics error={act.error} />
      <Panel poll={list} plain>
        {(data) => (
          <Table label="Brandings" head={['Branding', 'Look', { label: 'Active', num: true }, { label: 'Default', num: true }, '']}>
            {data.items.map((b) => {
              const active = d && String(b.id) === String(d.activeBrandingId);
              const isDefault = d && String(b.id) === String(d.defaultBrandingId);
              const pal = paletteOf(b);
              return (
                <tr key={b.id}>
                  <th scope="row" className="text-left">
                    <span className="flex items-center gap-3">
                      <span className="grid size-10 shrink-0 place-items-center overflow-hidden rounded-ctl font-bold text-white" style={{ background: pal.brand }}>
                        <LogoThumb src={b.hasLogo ? `/api/org/brandings/${b.id}/logo` : null} fallback={b.name.charAt(0)} className="size-full object-cover" />
                      </span>
                      <span className="flex items-center gap-2 font-semibold">
                        {b.name}
                        {b.isSeeded && <span className="text-sm font-normal text-ink-3">built-in</span>}
                      </span>
                    </span>
                  </th>
                  <td>
                    <span className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
                      {[['Brand', pal.brand], ['Accent', pal.accent]].map(([label, colour]) => (
                        <span key={label} className="inline-flex items-center gap-1.5 whitespace-nowrap">
                          <span className="size-4 rounded-[4px] border border-rule" style={{ background: colour }} />
                          <span className="text-ink-2">{label}</span>
                        </span>
                      ))}
                      <span className="whitespace-nowrap text-ink-2">
                        {b.font === 'montserrat' ? 'Montserrat' : b.font === 'system' ? 'System sans' : 'Geist'}, {b.radius || '10px'} corners
                      </span>
                    </span>
                  </td>
                  <td className="num">
                    <input
                      type="checkbox"
                      role="switch"
                      aria-label={active ? `${b.name} is the active look` : `Apply ${b.name} to everyone`}
                      checked={active}
                      disabled={!manage || act.busy || active}
                      onChange={() => apply(b.id)}
                    />
                  </td>
                  <td className="num">
                    <input
                      type="checkbox"
                      role="switch"
                      aria-label={isDefault ? `${b.name} is the org default` : `Make ${b.name} the org default`}
                      checked={isDefault}
                      disabled={!manage || act.busy || isDefault}
                      onChange={() => apply(b.id, 'default')}
                    />
                  </td>
                  <td className="w-px text-right whitespace-nowrap">
                    {manage && <IconButton icon="rename" label="Edit" onClick={() => setEditing(b)} />}
                    {manage && !b.isSeeded && <IconButton icon="trash" label="Delete" danger onClick={() => setDeleting(b)} />}
                  </td>
                </tr>
              );
            })}
          </Table>
        )}
      </Panel>
      {editing && (
        <BrandingDialog
          row={editing}
          onClose={(result) => {
            const row = editing;
            setEditing(null);
            if (result === 'delete') {
              setDeleting(row);
              return;
            }
            if (result) {
              list.reload();
              refreshIdentity();
            }
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete ${deleting.name}?`}
          label="Delete"
          path={`/api/org/brandings/${deleting.id}`}
          text="The branding is removed. If it is the active or default branding, that falls back to Minzo default."
          onClose={(ok) => {
            setDeleting(null);
            if (ok) {
              toast(`Deleted ${deleting.name}`);
              list.reload();
              refreshIdentity();
            }
          }}
        />
      )}
    </>
  );
}

// BrandingDialog creates or edits a branding from a brand colour, an accent and a font; it derives
// the light and dark token overrides the way the prototype did, so an admin need not hand-pick
// every token. A seeded row is edited in place; a new one starts from these two colours.
function BrandingDialog({ row, onClose }) {
  // A create whose logo upload then fails keeps the new id, so Save retries the logo on that
  // branding instead of creating a second one with the same name.
  const [createdId, setCreatedId] = useState(null);
  const id0 = row.id || createdId;
  const edit = Boolean(id0);
  const [name, setName] = useState(row.name || 'New branding');
  const [appName, setAppName] = useState(row.appName || '');
  // A name saved before the rule stays until it is changed.
  const nameProblem = appName === row.appName ? '' : appNameProblem(appName);
  // An edit starts from the branding's own colours (Minzo default's are the shipped ones); a new
  // branding starts from a magenta and an amber.
  const start = edit ? paletteOf(row) : { brand: '#af0061', accent: '#f7aa54' };
  const [brand, setBrand] = useState(hex(start.brand) ? start.brand : '#af0061');
  const [accent, setAccent] = useState(hex(start.accent) ? start.accent : '#f7aa54');
  const [font, setFont] = useState(row.font || 'montserrat');
  const [radius, setRadius] = useState(row.radius || '8px');
  // The logo is staged here and sent after the branding is saved, because the upload endpoint needs
  // the branding's id (which a new branding gets only on create).
  const fileRef = useRef(null);
  const [logoFile, setLogoFile] = useState(null);
  const [logoCleared, setLogoCleared] = useState(false);
  const act = useAction();
  const toast = useToast();
  const hasExisting = edit && row.hasLogo && !logoCleared;
  const preview = logoFile ? URL.createObjectURL(logoFile) : hasExisting ? `/api/org/brandings/${row.id}/logo` : null;
  // logoProblem is why the server would refuse the picked file (org.go uploadBrandingLogo), said
  // before the save rather than after it.
  const logoProblem = !logoFile
    ? ''
    : !['image/png', 'image/jpeg', 'image/webp'].includes(logoFile.type)
      ? `${logoFile.name} is not a PNG, JPEG or WebP image. Export it as PNG and upload it again.`
      : logoFile.size > 256 * 1024
        ? `${logoFile.name} is ${Math.ceil(logoFile.size / 1024)} KB; the limit is 256 KB. Make it smaller and upload it again.`
        : '';
  const submit = async () => {
    const light = { brand, live: brand, accent, 'live-tint': mix(brand, 0.86, true) };
    const dark = { brand: mix(brand, 0.35, true), live: mix(brand, 0.35, true), accent };
    const body = { name, appName, font, radius, light: { ...(row.light || {}), ...light }, dark: { ...(row.dark || {}), ...dark } };
    const res = await act.run(() => api(edit ? `/api/org/brandings/${id0}` : '/api/org/brandings', { method: edit ? 'PUT' : 'POST', body }));
    if (!res) return;
    const id = edit ? id0 : res.value.id;
    if (!edit) setCreatedId(id);
    if (logoFile) {
      const ok = await act.run(async () => {
        const r = await fetch(`/api/org/brandings/${id}/logo`, { method: 'POST', headers: { 'X-Requested-With': 'minzo', 'Content-Type': logoFile.type }, body: logoFile });
        if (!r.ok) {
          const m = (await r.json().catch(() => ({})))?.error?.message;
          throw new Error(m ? `The branding was saved, but not the logo: ${m}.` : `The branding was saved, but not the logo (HTTP ${r.status}).`);
        }
        return true;
      });
      if (!ok) return; // the branding saved; the logo did not. Keep the dialog open with the error.
    } else if (edit && logoCleared && row.hasLogo) {
      if (!(await act.run(() => api(`/api/org/brandings/${id}/logo`, { method: 'DELETE' })))) return;
    }
    toast(edit ? 'Branding saved' : 'Branding created');
    onClose(true);
  };
  return (
    <Dialog
      title={row.id ? `Edit ${row.name}` : 'Create branding'}
      onClose={() => onClose(Boolean(createdId))}
      onSubmit={submit}
      submitLabel={edit ? 'Save branding' : 'Create branding'}
      busy={act.busy}
      submitDisabled={!name.trim() || !appName.trim() || Boolean(nameProblem || logoProblem)}
      error={act.error}
    >
      <Field label="Name" hint="How this branding is listed here.">
        <input type="text" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field
        label="Application name"
        hint="Shown in the sidebar, on the sign-in page and in the browser tab while this branding is active. Up to 20 characters. New agents are named after it: Acme CI/CD gives acme-ci-cd."
      >
        <input type="text" value={appName} aria-invalid={Boolean(nameProblem)} placeholder="Minzo Dev" onChange={(e) => setAppName(e.target.value)} />
        {nameProblem && (
          <span className="text-sm text-bad" role="alert">
            {nameProblem}
          </span>
        )}
      </Field>
      <fieldset className="mb-3.5">
        <legend className="text-sm font-semibold">Application logo</legend>
        <p className="mb-2 text-sm text-ink-2">Replaces the mark beside the name and the browser-tab icon. PNG, JPEG or WebP, up to 256 KB.</p>
        <div className="flex flex-wrap items-center gap-3">
          <span className="grid size-11 place-items-center overflow-hidden rounded-ctl text-on-ink" style={{ background: hex(brand) ? brand : 'var(--brand)' }}>
            <LogoThumb src={preview} fallback={<Glyph name="mark" />} className="size-full object-cover" />
          </span>
          <button type="button" disabled={act.busy} onClick={() => fileRef.current?.click()}>
            {preview ? 'Replace logo' : 'Upload logo'}
          </button>
          <input
            ref={fileRef}
            type="file"
            accept="image/png,image/jpeg,image/webp"
            hidden
            onChange={(e) => {
              if (e.target.files[0]) {
                setLogoFile(e.target.files[0]);
                setLogoCleared(false);
              }
            }}
          />
          {preview && (
            <button type="button" className="text" disabled={act.busy} onClick={() => { setLogoFile(null); setLogoCleared(true); }}>
              Use the mark
            </button>
          )}
        </div>
        {logoProblem && (
          <p className="mt-2 text-sm text-bad" role="alert">
            {logoProblem}
          </p>
        )}
      </fieldset>
      <div className="flex gap-4">
        <Field label="Brand colour">
          <input type="color" value={hex(brand) ? brand : '#af0061'} onChange={(e) => setBrand(e.target.value)} className="h-9 w-16 p-1" />
        </Field>
        <Field label="Accent colour">
          <input type="color" value={hex(accent) ? accent : '#f7aa54'} onChange={(e) => setAccent(e.target.value)} className="h-9 w-16 p-1" />
        </Field>
      </div>
      <Field label="Font">
        <Select value={font} onChange={setFont} options={[['geist', 'Geist'], ['montserrat', 'Montserrat'], ['system', 'System sans']]} />
      </Field>
      <Field label="Corner radius">
        <Select value={radius} onChange={setRadius} options={[['6px', '6px'], ['8px', '8px'], ['10px', '10px'], ['14px', '14px']]} />
      </Field>
      {row.id && !row.isSeeded && (
        <div className="mt-5 border-t border-rule pt-4">
          <button type="button" className="danger" disabled={act.busy} onClick={() => onClose('delete')}>
            Delete this branding
          </button>
        </div>
      )}
    </Dialog>
  );
}
