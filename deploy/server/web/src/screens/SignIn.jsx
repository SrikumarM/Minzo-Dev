// SPDX-License-Identifier: Apache-2.0
//
// Administration > Sign-in (ADR 0048, ADR 0057, ADR 0062; it was the SSO tab of Users under ADR
// 0052): one
// screen with the tabs Providers, Two-step and Policy. Providers holds the single sign-on
// providers, Two-step each user's second factor, and Policy the sign-in policy, which was a set of
// constants in the server binary until ADR 0057.
// Design: the Backups pattern, nothing new: a page header with the tab's action, panels, icon
// buttons on a row, and a Dialog for a form. Protocol is the first field of the provider form
// and decides which fields follow it: an OpenID Connect provider is one issuer, an OAuth 2.0
// provider three endpoints and the names of the fields its userinfo response carries. A provider's
// protocol cannot be changed once it is added, so an edit shows it as text. The redirect URI sits above the providers with Copy,
// because it is the one value an admin must carry to the provider's console. The Policy tab is the
// Retention form: labelled number fields and one Save.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { POLICY_GROUPS, policyBody, policyForm } from '../lib/admin.js';
import { everyPage } from '../lib/dashboard.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { CopyButton } from '../ui/Copy.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Dots } from '../ui/Dots.jsx';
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

// KINDS are the protocols a provider can speak (ADR 0062), in the order the dropdown shows them.
// SCOPES is what each one starts with: openid is required of the first and meaningless to the
// second.
const KINDS = [
  { id: 'oidc', label: 'OpenID Connect', hint: 'The provider publishes a discovery document and signs an ID token. Most do: Entra ID, Okta, Google, Keycloak.' },
  { id: 'oauth2', label: 'OAuth 2.0', hint: 'The provider has no discovery document and no ID token. You give its three endpoints, and the account comes from its userinfo response.' },
];
const SCOPES = { oidc: 'openid profile email', oauth2: 'profile email' };
const kindLabel = (id) => KINDS.find((k) => k.id === id)?.label ?? id;

const SIGN_IN_HEADER = 'How people sign in: the single sign-on providers, two-step sign-in and the sign-in policy.';

// SignInTabs: Providers for a holder of auth.view, Two-step for a holder of mfa.view, Policy for a
// holder of security.view, which is what each tab's routes need (rebrand; each tab is its own
// permission now).
function SignInTabs({ current, session }) {
  const tabs = [
    session.can('auth.view') && { id: 'providers', label: 'Providers', href: '/organization/sign-in' },
    session.can('mfa.view') && { id: 'two-step', label: 'Two-step', href: '/organization/sign-in/two-step' },
    session.can('security.view') && { id: 'policy', label: 'Policy', href: '/organization/sign-in/policy' },
  ].filter(Boolean);
  return tabs.length > 1 ? <LinkTabs label="Sign-in" tabs={tabs} value={current} /> : null;
}

// embedded drops the page header and the Sign-in tab bar, so the Providers panel can sit inside an
// Organization preferences tab (rebrand R1); the add button then moves to a row above the panel.
export default function SignIn({ session, embedded }) {
  const list = usePoll(() => api('/api/auth/providers'), 30000);
  const [editing, setEditing] = useState(null); // {} for a new one
  const [deleting, setDeleting] = useState(null);
  const toast = useToast();
  const manage = session.can('auth.manage');
  const test = async (p) => {
    try {
      const r = await api(`/api/auth/providers/${p.id}/test`, { method: 'POST' });
      if (!r.ok) toast(`${p.name} failed the test: ${r.error}`);
      else if (r.fetched) toast(`${p.name} answered: its discovery document names the sign-in, token and key addresses`);
      else toast(`${p.name} is set up with its own endpoints; nothing was fetched, because an OAuth 2.0 provider publishes no discovery document`);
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
      {embedded ? (
        add && <div className="mb-4 flex justify-end">{add}</div>
      ) : (
        <>
          <PageHeader title="Single sign-on" description={SIGN_IN_HEADER} actions={add} />
          <SignInTabs current="providers" session={session} />
        </>
      )}
      <RequireSsoSetting session={session} />
      {redirect && (
        <p className="mt-[34px] mb-2 flex flex-wrap items-center gap-2 text-ink-2">
          Register this redirect URI with each provider:
          <code className="[overflow-wrap:anywhere] text-ink">{redirect}</code>
          <CopyButton text={redirect} label="Copy the redirect URI" />
        </p>
      )}
      <Panel title="Providers" poll={list} empty={(d) => d.items.length === 0} emptyText="No providers. People sign in with local passwords only.">
        {(d) => (
          <Table label="Providers" head={['Name', 'Protocol', 'Address', 'Client ID', 'Users', 'State', ...(manage ? [''] : [])]}>
            {d.items.map((p) => (
              <tr key={p.id}>
                <td className="font-semibold">{p.name}</td>
                <td className="text-sm whitespace-nowrap text-ink-2">{kindLabel(p.kind)}</td>
                <td className="[overflow-wrap:anywhere]">{p.kind === 'oauth2' ? p.userinfoUrl : p.issuer}</td>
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

// SignInPolicy is the Security tab (ADR 0057): the sign-in policy split into Password, Session and API
// groups, each saved on its own. The server refuses a number outside its range whatever the form
// allows; the form's own min and max only save a round trip. The two sign-in requirement switches
// moved out to their own tabs (rebrand): requireSso to Single sign-on, requireMfa to MFA.
export function SignInPolicy({ session, embedded }) {
  const poll = usePoll(() => api('/api/auth/settings'), null);
  const manage = session.can('security.manage');
  return (
    <>
      {!embedded && (
        <>
          <PageHeader title="Single sign-on" description={SIGN_IN_HEADER} />
          <SignInTabs current="policy" session={session} />
        </>
      )}
      {POLICY_GROUPS.map((g, i) => (
        <Panel key={g.id} title={g.title} poll={poll} className={i ? 'mt-9' : ''}>
          {(d) => <PolicyGroupForm key={g.id} group={g} d={d} manage={manage} reload={poll.reload} />}
        </Panel>
      ))}
    </>
  );
}

// PolicyGroupForm saves one group's slice. A partial PUT merges onto the row (api/sso.go), so each
// group saves alone without touching the others.
function PolicyGroupForm({ group, d, manage, reload }) {
  const [form, setForm] = useState(policyForm(d, group.fields));
  const act = useAction();
  const toast = useToast();
  const parsed = policyBody(form, group.fields);
  const submit = async (e) => {
    e.preventDefault();
    if (!parsed.body || !(await act.run(() => api('/api/auth/settings', { method: 'PUT', body: parsed.body })))) return;
    toast(`${group.title} saved`);
    reload();
  };
  const numbers = group.fields.filter((f) => !f.bool);
  const bools = group.fields.filter((f) => f.bool);
  return (
    <form onSubmit={submit} noValidate>
      {group.intro && <p className="mb-3.5 max-w-[72ch] text-ink-2">{group.intro}</p>}
      {numbers.length > 0 && (
        <div className="grid gap-x-6 sm:grid-cols-2">
          {numbers.map((f) => (
            <Field key={f.key} label={f.label} hint={`${f.unit}, ${f.min} to ${f.max}`}>
              <input type="text" inputMode="numeric" disabled={!manage} value={form[f.key]} onChange={(e) => setForm({ ...form, [f.key]: e.target.value })} />
            </Field>
          ))}
        </div>
      )}
      {bools.map((f) => (
        <label key={f.key} className={CHECK}>
          <input type="checkbox" disabled={!manage || act.busy} checked={form[f.key]} onChange={(e) => setForm({ ...form, [f.key]: e.target.checked })} />
          {f.label}
        </label>
      ))}
      {parsed.error && (
        <p className="mt-1 mb-1 max-w-[72ch] text-bad" role="status">
          {parsed.error}
        </p>
      )}
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary mt-1" disabled={act.busy || Boolean(parsed.error)}>
          {act.busy && <Dots />}
          Save {group.title.toLowerCase()}
        </button>
      )}
    </form>
  );
}

// RequireToggle is one sign-in requirement switch, saved on its own with a partial PUT.
function RequireToggle({ field, value, label, hint, manage, reload }) {
  const [on, setOn] = useState(value);
  const act = useAction();
  const toast = useToast();
  const submit = async (e) => {
    e.preventDefault();
    if (on === value || !(await act.run(() => api('/api/auth/settings', { method: 'PUT', body: { [field]: on } })))) return;
    toast('Sign-in settings saved');
    reload();
  };
  return (
    <form onSubmit={submit} noValidate>
      <label className={CHECK}>
        <input type="checkbox" disabled={!manage || act.busy} checked={on} onChange={(e) => setOn(e.target.checked)} />
        {label}
      </label>
      <p className="-mt-2 mb-3.5 ml-6 max-w-[72ch] text-sm text-ink-2">{hint}</p>
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary" disabled={act.busy || on === value}>
          {act.busy && <Dots />}
          Save
        </button>
      )}
    </form>
  );
}

// RequireSsoSetting sits on the Single sign-on tab (rebrand): the requireSso switch that was on the
// old Policy tab.
export function RequireSsoSetting({ session }) {
  const poll = usePoll(() => api('/api/auth/settings'), null);
  return (
    <Panel title="Sign-in requirement" poll={poll} className="mb-9">
      {(d) => (
        <RequireToggle
          key={String(d.requireSso)}
          field="requireSso"
          value={d.requireSso}
          manage={session.can('auth.manage')}
          reload={poll.reload}
          label="Require single sign-on for everyone but global Admins"
          hint="While a provider is enabled, other users cannot sign in with a password. Admins keep their password for when the provider is down."
        />
      )}
    </Panel>
  );
}

// RequireMfaSetting sits on the MFA tab (rebrand): the requireMfa switch that was on the old Policy tab.
export function RequireMfaSetting({ session }) {
  const poll = usePoll(() => api('/api/auth/settings'), null);
  return (
    <Panel title="MFA requirement" poll={poll} className="mb-9">
      {(d) => (
        <RequireToggle
          key={String(d.requireMfa)}
          field="requireMfa"
          value={d.requireMfa}
          manage={session.can('mfa.manage')}
          reload={poll.reload}
          label="Require two-step sign-in for local accounts"
          hint="Users who sign in with a password must set up an authenticator app before anything else. Single sign-on users are not asked: their provider decides."
        />
      )}
    </Panel>
  );
}

// SignInTwoStep is Sign-in > Two-step, each user's two-step sign-in: on or off, when it was set
// up, the recovery codes left, and Resync and Reset for a holder of mfa.manage. Your own
// row has no action: the server refuses the admin paths on your own factor (409 own_account), so
// My account does it.
export function SignInTwoStep({ session, embedded }) {
  // Its own list route and permission (mfa.view), split off users.view so two-step can be
  // administered without the user directory (rebrand); resync and reset need mfa.manage.
  const users = usePoll(() => everyPage('/api/mfa/users'), 15000);
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState(null); // {kind, user}
  const toast = useToast();
  const manage = session.can('mfa.manage');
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
      {!embedded && (
        <>
          <PageHeader title="Single sign-on" description={SIGN_IN_HEADER} />
          <SignInTabs current="two-step" session={session} />
        </>
      )}
      {session.can('mfa.view') && <RequireMfaSetting session={session} />}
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
    kind: 'oidc',
    name: '',
    issuer: '',
    clientId: '',
    clientSecret: '',
    scopes: SCOPES.oidc,
    authUrl: '',
    tokenUrl: '',
    userinfoUrl: '',
    tokenAuth: 'client_secret_basic',
    subClaim: 'sub',
    emailClaim: 'email',
    nameClaim: 'name',
    usernameClaim: 'preferred_username',
    trustEmail: false,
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
  const oauth2 = form.kind === 'oauth2';
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });
  // Changing the protocol swaps the scopes only while they are the other one's default, so a list
  // the admin typed is never thrown away.
  const setKind = (e) => {
    const kind = e.target.value;
    setForm({ ...form, kind, scopes: Object.values(SCOPES).includes(form.scopes) ? SCOPES[kind] : form.scopes });
  };
  const check = (k) => (e) => setForm({ ...form, [k]: e.target.checked });
  const setMap = (i, k) => (e) => setForm({ ...form, groupRoles: form.groupRoles.map((g, j) => (j === i ? { ...g, [k]: e.target.value } : g)) });
  const submit = async () => {
    const { kind, name, issuer, clientId, clientSecret, scopes, buttonLabel, enabled, groupClaim, autoCreate, linkByEmail, allowPrivate } = form;
    const { authUrl, tokenUrl, userinfoUrl, tokenAuth, subClaim, emailClaim, nameClaim, usernameClaim, trustEmail } = form;
    const body = { kind, name, issuer, clientId, clientSecret, scopes, buttonLabel, enabled, groupClaim, autoCreate, linkByEmail, allowPrivate,
      authUrl, tokenUrl, userinfoUrl, tokenAuth, subClaim, emailClaim, nameClaim, usernameClaim, trustEmail,
      allowedDomains: lines(form.domains), groupRoles: form.groupRoles.filter((g) => g.group.trim()) };
    const call = provider.id ? api(`/api/auth/providers/${provider.id}`, { method: 'PUT', body }) : api('/api/auth/providers', { method: 'POST', body });
    if (await act.run(() => call)) onClose(true);
  };
  return (
    <Dialog title={provider.id ? `Edit ${provider.name}` : 'Add provider'} size="lg" onClose={() => onClose(false)} onSubmit={submit} submitLabel={provider.id ? 'Save provider' : 'Add provider'} busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <Field label="Protocol" hint={provider.id ? 'The protocol of a provider cannot be changed. Add a provider of the other protocol instead.' : KINDS.find((k) => k.id === form.kind)?.hint}>
        {provider.id ? (
          <input readOnly value={kindLabel(form.kind)} />
        ) : (
          <select value={form.kind} onChange={setKind}>
            {KINDS.map((k) => (
              <option key={k.id} value={k.id}>
                {k.label}
              </option>
            ))}
          </select>
        )}
      </Field>
      {!oauth2 && (
        <Field label="Issuer URL" hint="The https address that serves /.well-known/openid-configuration, such as https://login.microsoftonline.com/<tenant>/v2.0.">
          <input type="url" required spellCheck={false} value={form.issuer} onChange={set('issuer')} />
        </Field>
      )}
      {oauth2 && (
        <>
          <Field label="Authorization URL" hint="Where the browser is sent to sign in, such as https://portal.example/oauth/authorize.">
            <input type="url" required spellCheck={false} value={form.authUrl} onChange={set('authUrl')} />
          </Field>
          <Field label="Token URL" hint="Where the authorization code is exchanged, such as https://portal.example/oauth/token.">
            <input type="url" required spellCheck={false} value={form.tokenUrl} onChange={set('tokenUrl')} />
          </Field>
          <Field label="Userinfo URL" hint="Where the signed-in account is read with the access token. It also names the accounts this provider has linked, so changing it later makes the next sign-ins new people.">
            <input type="url" required spellCheck={false} value={form.userinfoUrl} onChange={set('userinfoUrl')} />
          </Field>
          <Field label="Client authentication" hint="How the client secret reaches the token endpoint. Use the header unless the provider asks for the form.">
            <select value={form.tokenAuth} onChange={set('tokenAuth')}>
              <option value="client_secret_basic">Authorization header (client_secret_basic)</option>
              <option value="client_secret_post">Form body (client_secret_post)</option>
            </select>
          </Field>
        </>
      )}
      <Field label="Client ID">
        <input required spellCheck={false} value={form.clientId} onChange={set('clientId')} />
      </Field>
      <Field label="Client secret" hint={provider.id ? 'Leave empty to keep the stored secret. It is never shown again.' : 'Stored encrypted; it is never shown again.'}>
        <input type="password" autoComplete="new-password" required={!provider.id} value={form.clientSecret} onChange={set('clientSecret')} />
      </Field>
      <Field label="Scopes" hint={oauth2 ? 'Space-separated, at least one. Ask for whatever the provider needs to answer the fields below, such as profile email.' : 'Space-separated. openid is required; add groups if the provider needs it for the group claim.'}>
        <input required spellCheck={false} value={form.scopes} onChange={set('scopes')} />
      </Field>
      <Field label="Button label" hint={`Empty shows "Sign in with ${form.name || 'name'}".`}>
        <input maxLength={100} value={form.buttonLabel} onChange={set('buttonLabel')} />
      </Field>
      {oauth2 && (
        <fieldset className="mt-2 mb-3 border-t border-rule pt-3">
          <legend className="pr-2 text-sm font-semibold">Userinfo fields</legend>
          <p className="mb-3 max-w-[64ch] text-sm text-ink-2">
            Which fields of the provider's userinfo response carry the account. The names below are the OpenID Connect ones; a provider that uses its own
            names, such as id or mail, needs them here.
          </p>
          <Field label="Account id field" hint="Required. The field that never changes for a person, such as sub or id. A number is read as its digits.">
            <input required spellCheck={false} maxLength={100} value={form.subClaim} onChange={set('subClaim')} />
          </Field>
          <Field label="Email field" hint="Empty: no email is read.">
            <input spellCheck={false} maxLength={100} value={form.emailClaim} onChange={set('emailClaim')} />
          </Field>
          <Field label="Display name field" hint="Empty: no display name is read.">
            <input spellCheck={false} maxLength={100} value={form.nameClaim} onChange={set('nameClaim')} />
          </Field>
          <Field label="Username field" hint="The first username of a created user; empty uses the email instead.">
            <input spellCheck={false} maxLength={100} value={form.usernameClaim} onChange={set('usernameClaim')} />
          </Field>
          <label className={CHECK}>
            <input type="checkbox" checked={form.trustEmail} onChange={check('trustEmail')} />
            Count the email this provider sends as verified
          </label>
          <p className="-mt-2 mb-1 ml-6 max-w-[72ch] text-sm text-ink-2">
            A userinfo response rarely says whether the address is confirmed, and both the allowed domains below and linking to an existing user need a
            verified one. Leave this off unless the provider only ever sends addresses it has confirmed: whoever can set an address at the provider can
            otherwise claim the matching user here.
          </p>
        </fieldset>
      )}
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
        {oauth2 ? 'Allow endpoints on a private or loopback address' : 'Allow an issuer on a private or loopback address'}
      </label>
      <fieldset className="mt-2 border-t border-rule pt-3">
        <legend className="pr-2 text-sm font-semibold">Group mappings</legend>
        <p className="mb-3 max-w-[64ch] text-sm text-ink-2">
          Each sign-in gives the role of the first mapping, per scope, whose group the token names, and removes roles a mapping gave when the group is gone. Roles an admin gave by hand are kept.
        </p>
        <Field label="Group claim" hint={oauth2 ? 'The userinfo field that lists the groups, such as groups or roles.' : 'The ID token claim that lists the groups, such as groups or roles.'}>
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
