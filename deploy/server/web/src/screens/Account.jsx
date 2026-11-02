// SPDX-License-Identifier: Apache-2.0
//
// My account (docs/web-ui.md section 4): change password and API tokens. It needs only a
// signed-in user (plan R17). A new token's value lives only in the dialog's state and is gone when
// the dialog closes.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { ShownOnce } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Preferences } from './Preferences.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';

// PasswordForm changes the signed-in user's password; Choose a password reuses it.
export function PasswordForm({ submitLabel, onDone }) {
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
      <Field label="Current password">
        <input type="password" autoComplete="current-password" required value={form.current} onChange={set('current')} />
      </Field>
      <Field label="New password" hint="12 to 256 characters.">
        <input type="password" autoComplete="new-password" required minLength={12} maxLength={256} value={form.next} onChange={set('next')} />
      </Field>
      <Field label="Repeat new password">
        <input type="password" autoComplete="new-password" required value={form.again} onChange={set('again')} />
      </Field>
      <Diagnostics error={mismatch ? 'The new passwords do not match. Type the same password twice.' : act.error} />
      <button type="submit" className="primary" disabled={act.busy}>
        {submitLabel}
      </button>
    </form>
  );
}

const TABS = [
  { id: 'account', label: 'Account' },
  { id: 'preferences', label: 'Preferences' },
];

// The address /account?tab=preferences opens the Preferences tab.
export default function Account({ session, query }) {
  const [tab, setTab] = useState(query?.get('tab') === 'preferences' ? 'preferences' : 'account');
  return (
    <>
      <PageHeader title="My account" description={`Signed in as ${session.me.username}.`} />
      <Tabs label="Account views" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'preferences' ? <Preferences session={session} /> : <AccountTab />}
    </>
  );
}

function AccountTab() {
  const tokens = usePoll(() => everyPage('/api/me/tokens'), 15000);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState(null);
  const toast = useToast();
  const now = Date.now();
  return (
    <>
      <Panel title="Password">
        <div className="border-t-2 border-ink px-1.5 pt-3.5">
          <p className="mb-3.5 max-w-[64ch] text-ink-2">Changing the password signs out your other sessions; API tokens keep working.</p>
          <PasswordForm submitLabel="Change password" onDone={() => toast('Password changed. Your other sessions are signed out.')} />
        </div>
      </Panel>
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
