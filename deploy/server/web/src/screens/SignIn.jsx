// SPDX-License-Identifier: Apache-2.0
//
// Administration > Sign-in (ADR 0048, ADR 0057; it was the SSO tab of Users under ADR 0052): one
// screen with the tabs Providers, Two-step and Policy. Providers holds the single sign-on
// providers, Two-step each user's second factor, and Policy the sign-in policy, which was a set of
// constants in the server binary until ADR 0057.
// Design: the Backups pattern, nothing new: a page header with the tab's action, panels, icon
// buttons on a row, and a Dialog for a form. The redirect URI sits above the providers with Copy,
// because it is the one value an admin must carry to the provider's console. The Policy tab is the
// Retention form: labelled number fields and one Save.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { POLICY_FIELDS, policyBody, policyForm } from '../lib/admin.js';
import { everyPage } from '../lib/dashboard.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { CopyButton } from '../ui/Copy.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { LinkTabs } from '../ui/Tabs.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { ResyncTwoStep } from './Account.jsx';
import { useToast } from '../ui/Toast.jsx';

const SIGN_IN_HEADER = 'How people sign in: the single sign-on providers, two-step sign-in and the sign-in policy.';

// SignInTabs: Providers and Policy for a holder of auth.view, Two-step for a holder of users.view,
// which is what the two tabs' routes need (ADR 0057).
function SignInTabs({ current, session }) {
  const tabs = [
    session.can('auth.view') && { id: 'providers', label: 'Providers', href: '/admin/sign-in' },
    session.can('users.view') && { id: 'two-step', label: 'Two-step', href: '/admin/sign-in/two-step' },
    session.can('auth.view') && { id: 'policy', label: 'Policy', href: '/admin/sign-in/policy' },
  ].filter(Boolean);
  return tabs.length > 1 ? <LinkTabs label="Sign-in" tabs={tabs} value={current} /> : null;
}

export default function SignIn({ session }) {
  const list = usePoll(() => api('/api/auth/providers'), 30000);
  const [editing, setEditing] = useState(null); // {} for a new one
  const [deleting, setDeleting] = useState(null);
  const toast = useToast();
  const manage = session.can('auth.manage');
  const test = async (p) => {
    try {
      const r = await api(`/api/auth/providers/${p.id}/test`, { method: 'POST' });
      toast(r.ok ? `${p.name} answered: its discovery document names the sign-in, token and key addresses` : `${p.name} failed the test: ${r.error}`);
    } catch (e) {
      toast(e.message);
    }
  };
  const add = manage && (
    <button type="button" className="primary" onClick={() => setEditing({})}>
      Add provider
    </button>
  );
  const redirect = list.data?.redirectUri;
  return (
    <>
      <PageHeader title="Sign-in" description={SIGN_IN_HEADER} actions={add} />
      <SignInTabs current="providers" session={session} />
      {redirect && (
        <p className="mt-[34px] mb-2 flex flex-wrap items-center gap-2 text-ink-2">
          Register this redirect URI with each provider:
          <code className="[overflow-wrap:anywhere] text-ink">{redirect}</code>
          <CopyButton text={redirect} label="Copy the redirect URI" />
        </p>
      )}
      <Panel title="Providers" poll={list} empty={(d) => d.items.length === 0} emptyText="No providers. People sign in with local passwords only." emptyAction={add}>
        {(d) => (
          <Table label="Providers" head={['Name', 'Issuer', 'Client ID', 'Users', 'State', ...(manage ? [''] : [])]}>
            {d.items.map((p) => (
              <tr key={p.id}>
                <td className="font-semibold">{p.name}</td>
                <td className="[overflow-wrap:anywhere]">{p.issuer}</td>
                <td className="[overflow-wrap:anywhere]">{p.clientId}</td>
                <td className="text-sm text-ink-2">{[p.autoCreate && 'Created on first sign-in', p.linkByEmail && 'Linked by email', p.groupRoles.length > 0 && `${p.groupRoles.length} group mappings`].filter(Boolean).join(', ') || 'Existing links only'}</td>
                <td>{p.enabled ? <Chip lamp="succeeded">Enabled</Chip> : <Chip lamp="disabled">Disabled</Chip>}</td>
                {manage && (
                  <td className="w-px text-right">
                    <span className="inline-flex items-center gap-0.5 whitespace-nowrap">
                      <IconButton icon="resync" label={`Test ${p.name}`} onClick={() => test(p)} />
                      <IconButton icon="rename" label={`Edit ${p.name}`} onClick={() => setEditing(p)} />
                      <IconButton icon="trash" label={`Delete ${p.name}`} danger onClick={() => setDeleting(p)} />
                    </span>
                  </td>
                )}
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {editing && (
        <ProviderForm
          provider={editing}
          session={session}
          onClose={(saved) => {
            setEditing(null);
            if (saved) {
              toast(editing.id ? 'Provider saved' : 'Provider added');
              list.reload();
            }
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete provider ${deleting.name}?`}
          label="Delete provider"
          path={`/api/auth/providers/${deleting.id}`}
          method="DELETE"
          text="Its button leaves the sign-in page. The users it created stay and keep their roles; they need a password or another provider to sign in."
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast('Provider deleted');
              list.reload();
            }
          }}
        />
      )}
    </>
  );
}

// SignInPolicy is Sign-in > Policy: the two switches and the policy numbers, each group saved
// together by its own button. The server refuses a number outside its range whatever the form
// allows (ADR 0057); the form's own min and max only save a round trip.
export function SignInPolicy({ session }) {
  const poll = usePoll(() => api('/api/auth/settings'), null);
  const manage = session.can('auth.manage');
  return (
    <>
      <PageHeader title="Sign-in" description={SIGN_IN_HEADER} />
      <SignInTabs current="policy" session={session} />
      <Panel title="Settings" poll={poll}>
        {(d) => <Switches key={`${d.requireSso}${d.requireMfa}`} d={d} manage={manage} reload={poll.reload} />}
      </Panel>
      <Panel title="Policy" poll={poll} className="mt-9">
        {(d) => <PolicyForm key={JSON.stringify(d)} d={d} manage={manage} reload={poll.reload} />}
      </Panel>
    </>
  );
}

function Switches({ d, manage, reload }) {
  const [form, setForm] = useState({ requireSso: d.requireSso, requireMfa: d.requireMfa });
  const act = useAction();
  const toast = useToast();
  const dirty = form.requireSso !== d.requireSso || form.requireMfa !== d.requireMfa;
  const submit = async (e) => {
    e.preventDefault();
    if (!dirty || !(await act.run(() => api('/api/auth/settings', { method: 'PUT', body: form })))) return;
    toast('Sign-in settings saved');
    reload();
  };
  return (
    <form onSubmit={submit} noValidate>
      <label className={CHECK}>
        <input type="checkbox" disabled={!manage || act.busy} checked={form.requireSso} onChange={(e) => setForm({ ...form, requireSso: e.target.checked })} />
        Require single sign-on for everyone but global Admins
      </label>
      <p className="-mt-2 mb-3.5 ml-6 max-w-[72ch] text-sm text-ink-2">
        While a provider is enabled, other users cannot sign in with a password. Admins keep their password for when the provider is down.
      </p>
      <label className={CHECK}>
        <input type="checkbox" disabled={!manage || act.busy} checked={form.requireMfa} onChange={(e) => setForm({ ...form, requireMfa: e.target.checked })} />
        Require two-step sign-in for local accounts
      </label>
      <p className="-mt-2 mb-3.5 ml-6 max-w-[72ch] text-sm text-ink-2">
        Users who sign in with a password must set up an authenticator app before anything else. Single sign-on users are not asked: their provider decides.
      </p>
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary" disabled={act.busy || !dirty}>
          Save settings
        </button>
      )}
    </form>
  );
}

function PolicyForm({ d, manage, reload }) {
  const [form, setForm] = useState(policyForm(d));
  const act = useAction();
  const toast = useToast();
  const parsed = policyBody(form);
  const submit = async (e) => {
    e.preventDefault();
    if (!parsed.body || !(await act.run(() => api('/api/auth/settings', { method: 'PUT', body: parsed.body })))) return;
    toast('Sign-in policy saved');
    reload();
  };
  return (
    <form onSubmit={submit} noValidate>
      <p className="mb-3.5 max-w-[72ch] text-ink-2">
        These apply to every account at once, from the next request. Each has a smallest and largest value the server accepts: they replaced fixed values, and
        none of them can be switched off.
      </p>
      <div className="grid gap-x-6 sm:grid-cols-2">
        {POLICY_FIELDS.map((f) => (
          <Field key={f.key} label={f.label} hint={`${f.unit}, ${f.min} to ${f.max}`}>
            <input
              type="text"
              inputMode="numeric"
              disabled={!manage}
              value={form[f.key]}
              onChange={(e) => setForm({ ...form, [f.key]: e.target.value })}
            />
          </Field>
        ))}
      </div>
      {parsed.error && (
        <p className="mb-1 max-w-[72ch] text-bad" role="status">
          {parsed.error}
        </p>
      )}
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary" disabled={act.busy || Boolean(parsed.error)}>
          Save policy
        </button>
      )}
    </form>
  );
}

// SignInTwoStep is Sign-in > Two-step, each user's two-step sign-in: on or off, when it was set
// up, the recovery codes left, and Resync and Reset for a holder of users.resetpassword. Your own
// row has no action: the server refuses the admin paths on your own factor (409 own_account), so
// My account does it.
export function SignInTwoStep({ session }) {
  const users = usePoll(() => everyPage('/api/users'), 15000);
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState(null); // {kind, user}
  const toast = useToast();
  const manage = session.can('users.resetpassword');
  const done = (text) => {
    setOpen(null);
    if (!text) return;
    toast(text);
    users.reload();
  };
  const q = search.trim().toLowerCase();
  const shown = (d) => d.items.filter((u) => [u.username, u.displayName].some((v) => v.toLowerCase().includes(q)));
  const on = (d) => d.items.filter((u) => u.mfaEnabled).length;
  return (
    <>
      <PageHeader title="Sign-in" description={SIGN_IN_HEADER} />
      <SignInTabs current="two-step" session={session} />
      <Toolbar searchLabel="Search users" search={search} onSearch={setSearch} count={users.data && `${on(users.data)} of ${users.data.items.length} users use two-step sign-in`} />
      <Panel poll={users} empty={(d) => shown(d).length === 0} emptyText="No user matches the search.">
        {(d) => (
          <Table label="Two-step sign-in of each user" head={['User', 'Two-step sign-in', 'Set up', 'Recovery codes left', '']}>
            {shown(d).map((u) => (
              <tr key={u.id}>
                <td>
                  <span className="block font-semibold">{u.username}</span>
                  {u.displayName && <span className="block text-[12.5px] text-ink-2">{u.displayName}</span>}
                </td>
                <td>{u.mfaEnabled ? <Chip lamp="succeeded">On</Chip> : <Chip lamp="disabled">Off</Chip>}</td>
                <td className="text-sm text-ink-2">{u.mfaEnrolledAt ? <Time iso={u.mfaEnrolledAt} /> : '-'}</td>
                <td className="text-sm tabular-nums">{u.recoveryCodesLeft ?? '-'}</td>
                <td className="w-px text-right">
                  {manage && u.mfaEnabled && u.id !== session.me.id && (
                    <span className="inline-flex items-center gap-0.5 whitespace-nowrap">
                      <IconButton icon="resync" label={`Resync two-step sign-in of ${u.username}`} onClick={() => setOpen({ kind: 'resync', user: u })} />
                      <IconButton icon="mfa-off" label={`Reset two-step sign-in of ${u.username}`} danger onClick={() => setOpen({ kind: 'mfa', user: u })} />
                    </span>
                  )}
                  {u.mfaEnabled && u.id === session.me.id && <span className="text-[12.5px] whitespace-nowrap text-ink-2">On My account</span>}
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {open?.kind === 'resync' && (
        <ResyncTwoStep
          title={`Resync two-step sign-in of ${open.user.username}?`}
          path={`/api/users/${open.user.id}/mfa-resync`}
          intro={`Ask ${open.user.username} to read out the code their app shows now, then the next one. Check who is asking first.`}
          onClose={(ok) => done(ok ? `Two-step sign-in of ${open.user.username} resynced` : null)}
        />
      )}
      {open?.kind === 'mfa' && (
        <Confirm
          title={`Reset two-step sign-in of ${open.user.username}?`}
          label="Reset two-step sign-in"
          path={`/api/users/${open.user.id}/mfa-reset`}
          method="POST"
          text={`This turns two-step sign-in off: ${open.user.username} signs in with the password alone until they set up an authenticator app again, and their sessions end. Do this only after checking who is asking, for a user who lost the device and the recovery codes.`}
          onClose={(ok) => done(ok ? `Two-step sign-in of ${open.user.username} reset` : null)}
        />
      )}
    </>
  );
}

const lines = (s) =>
  s
    .split(/[\n,]/)
    .map((x) => x.trim())
    .filter(Boolean);

function ProviderForm({ provider, session, onClose }) {
  const [form, setForm] = useState({
    name: '',
    issuer: '',
    clientId: '',
    clientSecret: '',
    scopes: 'openid profile email',
    buttonLabel: '',
    enabled: true,
    groupClaim: '',
    autoCreate: false,
    linkByEmail: false,
    allowPrivate: false,
    ...provider,
    domains: (provider.allowedDomains ?? []).join(', '),
    groupRoles: provider.groupRoles ?? [],
  });
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });
  const check = (k) => (e) => setForm({ ...form, [k]: e.target.checked });
  const setMap = (i, k) => (e) => setForm({ ...form, groupRoles: form.groupRoles.map((g, j) => (j === i ? { ...g, [k]: e.target.value } : g)) });
  const submit = async () => {
    const { name, issuer, clientId, clientSecret, scopes, buttonLabel, enabled, groupClaim, autoCreate, linkByEmail, allowPrivate } = form;
    const body = { name, issuer, clientId, clientSecret, scopes, buttonLabel, enabled, groupClaim, autoCreate, linkByEmail, allowPrivate,
      allowedDomains: lines(form.domains), groupRoles: form.groupRoles.filter((g) => g.group.trim()) };
    const call = provider.id ? api(`/api/auth/providers/${provider.id}`, { method: 'PUT', body }) : api('/api/auth/providers', { method: 'POST', body });
    if (await act.run(() => call)) onClose(true);
  };
  return (
    <Dialog title={provider.id ? `Edit ${provider.name}` : 'Add provider'} size="lg" onClose={() => onClose(false)} onSubmit={submit} submitLabel={provider.id ? 'Save provider' : 'Add provider'} busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <Field label="Issuer URL" hint="The https address that serves /.well-known/openid-configuration, such as https://login.microsoftonline.com/<tenant>/v2.0.">
        <input type="url" required spellCheck={false} value={form.issuer} onChange={set('issuer')} />
      </Field>
      <Field label="Client ID">
        <input required spellCheck={false} value={form.clientId} onChange={set('clientId')} />
      </Field>
      <Field label="Client secret" hint={provider.id ? 'Leave empty to keep the stored secret. It is never shown again.' : 'Stored encrypted; it is never shown again.'}>
        <input type="password" autoComplete="new-password" required={!provider.id} value={form.clientSecret} onChange={set('clientSecret')} />
      </Field>
      <Field label="Scopes" hint="Space-separated. openid is required; add groups if the provider needs it for the group claim.">
        <input required spellCheck={false} value={form.scopes} onChange={set('scopes')} />
      </Field>
      <Field label="Button label" hint={`Empty shows "Sign in with ${form.name || 'name'}".`}>
        <input maxLength={100} value={form.buttonLabel} onChange={set('buttonLabel')} />
      </Field>
      <Field label="Allowed email domains" hint="Optional, comma-separated. When set, only a verified email in one of them signs in.">
        <input spellCheck={false} value={form.domains} onChange={set('domains')} />
      </Field>
      <label className={CHECK}>
        <input type="checkbox" checked={form.enabled} onChange={check('enabled')} />
        Show on the sign-in page
      </label>
      <label className={CHECK}>
        <input type="checkbox" checked={form.autoCreate} onChange={check('autoCreate')} />
        Create a user on first sign-in
      </label>
      <label className={CHECK}>
        <input type="checkbox" checked={form.linkByEmail} onChange={check('linkByEmail')} />
        Link to an existing user with the same verified email
      </label>
      <label className={CHECK}>
        <input type="checkbox" checked={form.allowPrivate} onChange={check('allowPrivate')} />
        Allow an issuer on a private or loopback address
      </label>
      <fieldset className="mt-2 border-t border-rule pt-3">
        <legend className="pr-2 text-sm font-semibold">Group mappings</legend>
        <p className="mb-3 max-w-[64ch] text-sm text-ink-2">
          Each sign-in gives the role of the first mapping, per scope, whose group the token names, and removes roles a mapping gave when the group is gone. Roles an admin gave by hand are kept.
        </p>
        <Field label="Group claim" hint="The ID token claim that lists the groups, such as groups or roles.">
          <input spellCheck={false} value={form.groupClaim} onChange={set('groupClaim')} />
        </Field>
        {form.groupRoles.map((g, i) => (
          <div key={i} className="mb-2 flex flex-wrap items-end gap-2">
            <Field label="Group">
              <input spellCheck={false} value={g.group} onChange={setMap(i, 'group')} />
            </Field>
            <Field label="Role">
              <select value={g.role} onChange={setMap(i, 'role')}>
                {session.roles.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Project">
              <select value={g.project} onChange={setMap(i, 'project')}>
                <option value="">Global</option>
                {session.projects.map((p) => (
                  <option key={p} value={p}>
                    {p}
                  </option>
                ))}
              </select>
            </Field>
            <button type="button" className="text mb-3.5" aria-label={`Remove mapping ${i + 1}`} onClick={() => setForm({ ...form, groupRoles: form.groupRoles.filter((_, j) => j !== i) })}>
              Remove
            </button>
          </div>
        ))}
        <button type="button" onClick={() => setForm({ ...form, groupRoles: [...form.groupRoles, { group: '', role: session.roles[0]?.id ?? '', project: '' }] })}>
          Add mapping
        </button>
      </fieldset>
    </Dialog>
  );
}
