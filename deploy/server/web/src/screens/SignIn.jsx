// SPDX-License-Identifier: Apache-2.0
//
// Administration > Users > SSO (ADR 0048, ADR 0052): the single sign-on providers and the sign-in
// settings; /admin/sign-in redirects here.
// Design: the Backups pattern, nothing new: a page header with the add button, the settings as a
// short panel of two checkboxes, one table of providers with Test, Edit and Delete as icon buttons, and
// the provider form in a Dialog. The redirect URI sits in the header's description with Copy,
// because it is the one value an admin must carry to the provider's console.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { CopyButton } from '../ui/Copy.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { useToast } from '../ui/Toast.jsx';
import { USERS_HEADER, UserTabs } from './Users.jsx';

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
      <PageHeader title="Users" description={USERS_HEADER} actions={add} />
      <UserTabs current="sso" session={session} />
      <Settings manage={manage} />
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

function Settings({ manage }) {
  const poll = usePoll(() => api('/api/auth/settings'), null);
  const act = useAction();
  const toast = useToast();
  const save = async (change) => {
    const body = { ...poll.data, ...change };
    if (await act.run(() => api('/api/auth/settings', { method: 'PUT', body }))) {
      toast('Sign-in settings saved');
      poll.reload();
    }
  };
  const d = poll.data;
  return (
    <Panel title="Settings" poll={poll}>
      {() => (
        <div className="border-t-2 border-ink px-1.5 pt-3.5">
          <label className={CHECK}>
            <input type="checkbox" disabled={!manage || act.busy} checked={d.requireSso} onChange={(e) => save({ requireSso: e.target.checked })} />
            Require single sign-on for everyone but global Admins
          </label>
          <p className="-mt-2 mb-3.5 ml-6 max-w-[72ch] text-sm text-ink-2">
            While a provider is enabled, other users cannot sign in with a password. Admins keep their password for when the provider is down.
          </p>
          <label className={CHECK}>
            <input type="checkbox" disabled={!manage || act.busy} checked={d.requireMfa} onChange={(e) => save({ requireMfa: e.target.checked })} />
            Require two-step sign-in for local accounts
          </label>
          <p className="-mt-2 mb-3.5 ml-6 max-w-[72ch] text-sm text-ink-2">
            Users who sign in with a password must set up an authenticator app before anything else. Single sign-on users are not asked: their provider decides.
          </p>
          <Diagnostics error={act.error} />
        </div>
      )}
    </Panel>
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
