// SPDX-License-Identifier: Apache-2.0
//
// My account (docs/web-ui.md section 4): change password, two-step sign-in (ADR 0048), API tokens and
// preferences. It is a popup (rebrand), not a page: it opens from the account menu in the top bar
// (everyone) and from your own row's three-dots menu on Users (admins). Its parent renders MyAccount
// while open, never the OverflowMenu, whose popover unmounts on select. The inner flows (enrol
// two-step, create token, edit a notification) are their own modals that stack over this one, so the
// shell wraps the body in a div, not a form (Dialog plain). A new token's value lives only in the
// dialog's state and is gone when it closes.
import { useEffect, useState } from 'react';
import { api } from '../lib/api.js';
import { serverNow } from '../lib/clock.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { CopyButton, ShownOnce } from '../ui/Copy.jsx';
import { QrCode } from '../ui/QrCode.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Field } from '../ui/Field.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Preferences, PersonalNotifications } from './Preferences.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';

// PasswordForm changes the signed-in user's password; Choose a password reuses it, without the current
// password (noCurrent) after single sign-on.
export function PasswordForm({ submitLabel, noCurrent = false, onDone }) {
  const [form, setForm] = useState({ current: '', next: '', again: '' });
  const [mismatch, setMismatch] = useState(false);
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });
  const submit = async (e) => {
    e.preventDefault();
    setMismatch(form.next !== form.again);
    if (form.next !== form.again) return;
    const ok = await act.run(() => api('/api/me/password', { method: 'POST', body: { currentPassword: form.current, newPassword: form.next } }));
    if (!ok) return;
    setForm({ current: '', next: '', again: '' });
    onDone();
  };
  return (
    <form className="max-w-[420px]" onSubmit={submit}>
      {!noCurrent && (
        <Field label="Current password">
          <input type="password" autoComplete="current-password" required value={form.current} onChange={set('current')} />
        </Field>
      )}
      <Field label="New password" hint="Must meet the organization's password policy.">
        <input type="password" autoComplete="new-password" required maxLength={256} value={form.next} onChange={set('next')} />
      </Field>
      <Field label="Repeat new password">
        <input type="password" autoComplete="new-password" required value={form.again} onChange={set('again')} />
      </Field>
      <Diagnostics error={mismatch ? 'The new passwords do not match. Type the same password twice.' : act.error} />
      <button type="submit" className="primary" disabled={act.busy}>
        {act.busy && <Dots />}
        {submitLabel}
      </button>
    </form>
  );
}

const TABS = [
  { id: 'account', label: 'Account' },
  { id: 'preferences', label: 'Preferences' },
  { id: 'notifications', label: 'Notifications' },
];

// MyAccount is the popup: the Account tab (password when the account has one, two-step, API tokens), the Preferences tab and
// the Notifications tab (the destinations for the runs the user queues).
export function MyAccount({ session, onClose }) {
  const [tab, setTab] = useState('account');
  return (
    <Dialog plain size="full" title="My account" onClose={onClose}>
      <p className="text-ink-2">Signed in as {session.me.username}.</p>
      <Tabs label="Account views" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'preferences' ? <Preferences session={session} /> : tab === 'notifications' ? <PersonalNotifications /> : <AccountTab me={session.me} />}
    </Dialog>
  );
}

function AccountTab({ me }) {
  const tokens = usePoll(() => everyPage('/api/me/tokens'), 15000);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState(null);
  const toast = useToast();
  const now = serverNow();
  return (
    <>
      {me.localLogin && (
        <Panel title="Password">
          <p className="mb-3.5 max-w-[64ch] text-ink-2">Changing the password signs out your other sessions and turns off your API tokens. Create new tokens for your scripts afterwards.</p>
          <PasswordForm submitLabel="Change password" onDone={() => toast('Password changed. Your other sessions are signed out and your API tokens no longer work.')} />
        </Panel>
      )}
      <TwoStep />
      <Panel
        title="API tokens"
        className="mt-[34px]"
        actions={
          <button type="button" onClick={() => setCreating(true)}>
            Create token
          </button>
        }
        poll={tokens}
        empty={(d) => d.items.length === 0}
        emptyText="No API tokens. Create one for a script that calls the API."
      >
        {(d) => (
          <Table label="API tokens" head={['Name', { label: 'Created', num: true }, { label: 'Expires', num: true }, { label: 'Last used', num: true }, '']}>
            {d.items.map((t) => (
              <tr key={t.id}>
                <td className="font-semibold">{t.name}</td>
                <td className="num text-sm text-ink-2">
                  <Time iso={t.createdAt} />
                </td>
                <td className="num text-sm text-ink-2">{Date.parse(t.expiresAt) <= now ? <Chip lamp="disabled">Expired</Chip> : <Time iso={t.expiresAt} />}</td>
                <td className="num text-sm text-ink-2">
                  <Time iso={t.lastUsedAt} />
                </td>
                <td className="text-right">
                  <button type="button" className="text" aria-label={`Revoke ${t.name}`} onClick={() => setRevoking(t)}>
                    Revoke
                  </button>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {creating && (
        <CreateToken
          onClose={() => {
            setCreating(false);
            tokens.reload();
          }}
        />
      )}
      {revoking && (
        <Confirm
          title={`Revoke token ${revoking.name}?`}
          label="Revoke token"
          path={`/api/me/tokens/${revoking.id}`}
          text={`Scripts that use the token ${revoking.name} stop working at once.`}
          onClose={(done) => {
            setRevoking(null);
            if (!done) return;
            toast(`Token ${revoking.name} revoked`);
            tokens.reload();
          }}
        />
      )}
    </>
  );
}

// TwoStep shows whether the second sign-in step is on, and sets it up, resyncs, resets or turns it off.
function TwoStep() {
  const state = usePoll(() => api('/api/me/mfa'), null);
  const [open, setOpen] = useState(null); // 'enrol', 'off', 'resync' or 'reset'
  const toast = useToast();
  const close = (message) => {
    setOpen(null);
    if (message) toast(message);
    state.reload();
  };
  const d = state.data;
  let text = '';
  let action = null;
  if (d && !d.hasPassword) text = 'You sign in through single sign-on. Your sign-in provider asks for the second step.';
  else if (d?.enabled) {
    text = `On. Signing in asks for a code from your authenticator app after the password. ${d.recoveryCodesLeft} of 10 recovery codes left.`;
    action = (
      <span className="flex flex-wrap gap-2">
        <button type="button" onClick={() => setOpen('resync')}>
          Resync
        </button>
        <button type="button" onClick={() => setOpen('reset')}>
          Reset
        </button>
        {!d.required && (
          <button type="button" onClick={() => setOpen('off')}>
            Turn off
          </button>
        )}
      </span>
    );
  } else if (d) {
    text = 'Off. Add a code from an authenticator app to your password, so a stolen password alone cannot sign in.';
    action = (
      <button type="button" className="primary" onClick={() => setOpen('enrol')}>
        Set up
      </button>
    );
  }
  return (
    <Panel title="Two-step sign-in" className="mt-[34px]">
      <Diagnostics error={state.error} />
      <p className="mb-3.5 max-w-[64ch] text-ink-2">{text}</p>
      {action}
      {open === 'enrol' && (
        <Dialog title="Set up two-step sign-in" onClose={() => close(null)}>
          <EnrolTwoStep onDone={() => close('Two-step sign-in is on')} />
        </Dialog>
      )}
      {open === 'off' && <TurnOff onClose={close} />}
      {open === 'resync' && <ResyncTwoStep title="Resync your authenticator app" path="/api/me/mfa/resync" onClose={(ok) => close(ok && 'Authenticator app resynced')} />}
      {open === 'reset' && (
        <ResetTwoStep
          onClose={(message) => {
            // required: the shell's next load shows Set up two-step sign-in
            if (message && d.required) window.location.reload();
            else close(message);
          }}
        />
      )}
    </Panel>
  );
}

// EnrolTwoStep starts the set-up, shows the QR code and the key, confirms one code, then shows the
// recovery codes once. Set up two-step sign-in reuses it.
export function EnrolTwoStep({ onDone }) {
  const [setup, setSetup] = useState(null);
  const [code, setCode] = useState('');
  const [codes, setCodes] = useState(null);
  const start = useAction();
  const act = useAction();
  useEffect(() => {
    start.run(() => api('/api/me/mfa', { method: 'POST' })).then((r) => r && setSetup(r.value));
  }, []);
  if (codes) {
    return (
      <div>
        <p className="mb-3 max-w-[60ch]">Save these recovery codes somewhere safe, such as a password manager. Each signs you in once if you lose the device. They are not shown again.</p>
        <ul aria-label="Recovery codes" className="mb-3 grid grid-cols-2 gap-x-6 gap-y-1 rounded-ctl bg-tint px-4 py-3 font-mono text-sm">
          {codes.map((c) => (
            <li key={c}>{c}</li>
          ))}
        </ul>
        <p className="mb-4">
          <CopyButton text={codes.join('\n')} label="Copy the recovery codes" />
        </p>
        <button type="button" className="primary" onClick={onDone}>
          I saved the codes
        </button>
      </div>
    );
  }
  // a div, not a form: it also sits inside a Dialog, whose form a nested one would break
  const submit = async () => {
    const r = await act.run(() => api('/api/me/mfa/confirm', { method: 'POST', body: { code: code.trim() } }));
    if (r) setCodes(r.value.recoveryCodes);
  };
  if (!setup) return <Diagnostics error={start.error} />;
  return (
    <div>
      <p className="mb-3 max-w-[60ch]">Scan the code with an authenticator app, then type the 6-digit code it shows.</p>
      <div className="mb-3.5 flex flex-wrap items-start gap-4">
        <QrCode text={setup.uri} label="QR code for your authenticator app" />
        <div className="min-w-0 flex-1 text-sm">
          <p className="mb-1 font-semibold">Cannot scan it?</p>
          <p className="mb-1 text-ink-2">Type this key into the app, as a time-based key:</p>
          <p className="mb-2 font-mono [overflow-wrap:anywhere]" aria-label="Key">
            {setup.secret}
          </p>
          <CopyButton text={setup.secret} label="Copy the key" />
        </div>
      </div>
      <Field label="Code from the app">
        <input
          autoComplete="one-time-code"
          inputMode="numeric"
          maxLength={8}
          value={code}
          onChange={(e) => setCode(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Enter') return;
            e.preventDefault();
            submit();
          }}
        />
      </Field>
      <Diagnostics error={act.error} />
      <button type="button" className="primary" disabled={act.busy || !code.trim()} onClick={submit}>
        {act.busy && <Dots />}
        Turn on
      </button>
    </div>
  );
}

function TurnOff({ onClose }) {
  const [code, setCode] = useState('');
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/me/mfa', { method: 'DELETE', body: { code: code.trim() } }))) onClose('Two-step sign-in is off');
  };
  return (
    <Dialog size="sm" title="Turn off two-step sign-in?" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Turn off" busy={act.busy} error={act.error} danger>
      <p className="mb-3">Signing in then needs only your password. Your recovery codes stop working.</p>
      <Field label="Code from the app, or a recovery code">
        <input autoComplete="one-time-code" required maxLength={32} value={code} onChange={(e) => setCode(e.target.value)} />
      </Field>
    </Dialog>
  );
}

// CodePair asks for two consecutive codes of an authenticator app, for a resync (ADR 0051).
export function CodePair({ code1, code2, onChange }) {
  const input = (value, key) => (
    <input autoComplete="off" inputMode="numeric" required maxLength={6} spellCheck={false} value={value} onChange={(e) => onChange({ code1, code2, [key]: e.target.value.trim() })} />
  );
  return (
    <>
      <Field label="Code shown now">{input(code1, 'code1')}</Field>
      <Field label="Next code" hint="Wait for the app to show a new code, then type it.">
        {input(code2, 'code2')}
      </Field>
    </>
  );
}

// ResyncTwoStep resyncs a drifted authenticator clock from two consecutive codes; Users reuses it
// for an admin who types the codes a user reads out.
export function ResyncTwoStep({ title, path, intro, onClose }) {
  const [codes, setCodes] = useState({ code1: '', code2: '' });
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api(path, { method: 'POST', body: codes }))) onClose(true);
  };
  return (
    <Dialog size="sm" title={title} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Resync" busy={act.busy} error={act.error}>
      <p className="mb-3">{intro ?? 'When codes from the app are refused, its clock may be off. Two codes in a row show the server how far, up to 10 minutes.'}</p>
      <CodePair {...codes} onChange={setCodes} />
    </Dialog>
  );
}

// ResetTwoStep removes the second step for a lost or replaced device. Other sessions end; when an
// administrator requires the step, set-up opens straight after.
function ResetTwoStep({ onClose }) {
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/me/mfa/reset', { method: 'POST', body: { password, code: code.trim() } }))) onClose('Two-step sign-in reset. Set it up again on the new device.');
  };
  return (
    <Dialog size="sm" title="Reset two-step sign-in?" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Reset" busy={act.busy} error={act.error} danger>
      <p className="mb-3">For a lost or replaced device. The app's key and your recovery codes stop working, and your other sessions end. Set it up again afterwards.</p>
      <Field label="Current password">
        <input type="password" autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      <Field label="Code from the app, or a recovery code">
        <input autoComplete="one-time-code" required maxLength={32} value={code} onChange={(e) => setCode(e.target.value)} />
      </Field>
    </Dialog>
  );
}

function CreateToken({ onClose }) {
  const [name, setName] = useState('');
  const [days, setDays] = useState('90');
  const [created, setCreated] = useState(null);
  const act = useAction();

  if (created) {
    return (
      <ShownOnce
        title="Token created"
        message="Copy the token now. It is not shown again."
        label={`Token for ${created.name}`}
        value={created.token}
        onClose={onClose}
      />
    );
  }
  const submit = async () => {
    const res = await act.run(() => api('/api/me/tokens', { method: 'POST', body: { name, expiresInDays: Number(days) } }));
    if (res) setCreated(res.value);
  };
  return (
    <Dialog title="Create token" onClose={onClose} onSubmit={submit} submitLabel="Create token" busy={act.busy} error={act.error}>
      <Field label="Name" hint="What uses the token, for example release script.">
        <input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="Expires in days" hint="1 to 365.">
        <input type="number" required min={1} max={365} value={days} onChange={(e) => setDays(e.target.value)} />
      </Field>
    </Dialog>
  );
}
