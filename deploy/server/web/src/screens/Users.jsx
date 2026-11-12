// SPDX-License-Identifier: Apache-2.0
//
// Users (docs/web-ui.md section 14): every account and the roles it holds, with the tabs Users, MFA
// and SSO (ADR 0052). Create and edit in a dialog with role and project pickers; edit, reset
// password, API tokens, disable or enable, and delete are icon buttons on the row (plan R6, R7,
// R29). The MFA tab lists each user's two-step sign-in with Resync and Reset; the SSO tab is the
// former Administration > Sign-in (SignIn.jsx). Each action shows only with its catalogue
// permission; the server checks every call. A one-time password lives only in its dialog's state
// and is gone when the dialog closes.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { rolesBody, rolesForm } from '../lib/admin.js';
import { everyPage } from '../lib/dashboard.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { ShownOnce } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { DangerDelete } from '../ui/DangerDelete.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { LinkTabs } from '../ui/Tabs.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { ResyncTwoStep } from './Account.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';

function State({ user }) {
  if (user.disabled) return <Chip lamp="disabled">Disabled</Chip>;
  if (user.mustChangePassword) return <Chip lamp="waiting">Must change password</Chip>;
  return <Chip lamp="succeeded">Active</Chip>;
}

// UserTabs: Users and MFA for a holder of users.view, SSO for a holder of auth.view.
export function UserTabs({ current, session }) {
  const tabs = [
    session.can('users.view') && { id: 'users', label: 'Users', href: '/admin/users' },
    session.can('users.view') && { id: 'mfa', label: 'MFA', href: '/admin/users/mfa' },
    session.can('auth.view') && { id: 'sso', label: 'SSO', href: '/admin/users/sso' },
  ].filter(Boolean);
  return tabs.length > 1 ? <LinkTabs label="Users and sign-in" tabs={tabs} value={current} /> : null;
}

export const USERS_HEADER = 'Accounts, the roles they hold, two-step sign-in and single sign-on.';

export default function Users({ session }) {
  const users = usePoll(() => everyPage('/api/users'), 15000);
  const roles = usePoll(() => api('/api/roles'), 15000);
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState(null); // {kind, user}
  const toast = useToast();
  const may = (perm) => session.can(perm);
  const roleList = roles.data?.items ?? [];
  const roleName = (id) => roleList.find((r) => r.id === id)?.name ?? id;
  // done closes the open dialog; a text is the toast of a change, which reloads the list.
  const done = (text) => {
    setOpen(null);
    if (!text) return;
    toast(text);
    users.reload();
  };
  const q = search.trim().toLowerCase();
  const shown = (d) => d.items.filter((u) => [u.username, u.displayName, u.email].some((v) => v.toLowerCase().includes(q)));
  const newUser = may('users.create') && (
    <button type="button" className="primary" onClick={() => setOpen({ kind: 'new' })}>
      New user
    </button>
  );
  const mine = (u) => u.id === session.me.id;
  const actions = (u) =>
    [
      may('users.edit') && { icon: 'rename', label: `Edit ${u.username}`, kind: 'edit' },
      may('users.resetpassword') && { icon: 'reset-password', label: `Reset the password of ${u.username}`, kind: 'reset' },
      may('users.tokens') && { icon: 'tokens', label: `API tokens of ${u.username}`, kind: 'tokens' },
      may('users.disable') &&
        (u.disabled ? { icon: 'enable', label: `Enable ${u.username}`, kind: 'enable' } : { icon: 'ban', label: `Disable ${u.username}`, kind: 'disable', danger: true }),
      may('users.disable') && !mine(u) && { icon: 'trash', label: `Delete ${u.username}`, kind: 'delete', danger: true },
    ].filter(Boolean);

  return (
    <>
      <PageHeader title="Users" description={USERS_HEADER} actions={newUser} />
      <UserTabs current="users" session={session} />
      <Toolbar searchLabel="Search users" search={search} onSearch={setSearch} count={users.data && `${shown(users.data).length} of ${users.data.items.length} users`} />
      <Panel poll={users} empty={(d) => shown(d).length === 0} emptyText={q ? 'No user matches the search.' : 'No users yet. Create one to give someone access.'} emptyAction={!q && newUser}>
        {(d) => (
          <Table label="Users" head={['User', 'Roles', 'State', '']}>
            {shown(d).map((u) => {
              return (
                <tr key={u.id}>
                  <td>
                    <span className="block font-semibold">{u.username}</span>
                    <span className="block text-[12.5px] text-ink-2">{[u.displayName, u.email].filter(Boolean).join(', ') || 'No name or email'}</span>
                  </td>
                  <td>
                    {u.roles.length === 0 && <span className="text-ink-2">No role</span>}
                    <span className="flex flex-wrap gap-1">
                      {u.roles.map((r) => (
                        <span key={r.project ?? ''} className={`rounded-chip bg-tint px-[7px] py-px text-xs font-semibold ${r.project == null ? 'text-ink' : 'text-ink-2'}`}>
                          {r.project == null ? `${roleName(r.role)}, global` : `${roleName(r.role)} in ${r.project}`}
                        </span>
                      ))}
                    </span>
                  </td>
                  <td>
                    <State user={u} />
                  </td>
                  <td className="w-px text-right">
                    <span className="inline-flex items-center gap-0.5 whitespace-nowrap">
                      {actions(u).map((a) => (
                        <IconButton key={a.kind} icon={a.icon} label={a.label} danger={a.danger} onClick={() => setOpen({ kind: a.kind, user: u })} />
                      ))}
                    </span>
                  </td>
                </tr>
              );
            })}
          </Table>
        )}
      </Panel>
      {(open?.kind === 'new' || open?.kind === 'edit') && <UserDialog user={open.user} roles={roleList} session={session} onClose={done} />}
      {open?.kind === 'reset' && <ResetPassword user={open.user} onClose={done} />}
      {open?.kind === 'tokens' && <UserTokens user={open.user} onClose={() => setOpen(null)} />}
      {open?.kind === 'disable' && (
        <Ask
          user={open.user}
          verb="disable"
          danger
          text={`${open.user.username} cannot sign in until enabled again. Their sessions end and their API tokens are deleted.`}
          onClose={done}
        />
      )}
      {open?.kind === 'delete' && (
        <DangerDelete
          title={`Delete ${open.user.username}?`}
          name={open.user.username}
          items={[
            `The account ${open.user.username}: it cannot sign in, and it leaves this list. Runs, approvals and audit entries keep its name.`,
            'Its roles, sessions, API tokens, single sign-on links, two-step sign-in, stars and personal notifications.',
          ]}
          path={`/api/users/${open.user.id}`}
          label="Delete user"
          onClose={(ok) => done(ok ? `User ${open.user.username} deleted` : null)}
        />
      )}
      {open?.kind === 'enable' && <Ask user={open.user} verb="enable" text={`${open.user.username} can sign in again with their password.`} onClose={done} />}
    </>
  );
}

// UserDialog creates a user (then shows the one-time password once) or edits one: profile and
// role assignments, one global and at most one per project (plan R24).
function UserDialog({ user, roles, session, onClose }) {
  const [f, setF] = useState(() => ({
    username: '',
    displayName: user?.displayName ?? '',
    email: user?.email ?? '',
    roles: rolesForm(user?.roles ?? []),
  }));
  const [created, setCreated] = useState(null);
  const projects = usePoll(() => everyPage('/api/projects'), null);
  const act = useAction();
  const set = (k) => (e) => setF({ ...f, [k]: e.target.value });
  const setRoles = (r) => setF({ ...f, roles: { ...f.roles, ...r } });
  const setRow = (i, change) => setRoles({ projects: f.roles.projects.map((row, j) => (j === i ? { ...row, ...change } : row)) });

  if (created) {
    return (
      <ShownOnce
        title="User created"
        message={`Hand this one-time password to ${created.user.username}. It is shown only once: closing this dialog discards it. They choose a new password at their first sign-in.`}
        label={`One-time password for ${created.user.username}`}
        value={created.oneTimePassword}
        onClose={() => onClose(`User ${created.user.username} created`)}
      />
    );
  }
  const submit = async () => {
    const body = { displayName: f.displayName, email: f.email, roles: rolesBody(f.roles) };
    if (!user) {
      const res = await act.run(() => api('/api/users', { method: 'POST', body: { ...body, username: f.username } }));
      if (res) setCreated(res.value);
      return;
    }
    if (!(await act.run(() => api(`/api/users/${user.id}`, { method: 'PATCH', body })))) return;
    if (user.id === session.me.id) session.reload();
    onClose(`User ${user.username} saved`);
  };
  const roleOptions = roles.map((r) => ({ value: r.id, label: r.name }));
  const names = projects.data?.items.map((p) => p.name) ?? [];
  // A project already given a role in another row is not offered again.
  const projectOptions = (row) =>
    [...new Set([...names, row.project])]
      .filter((p) => p && !f.roles.projects.some((other) => other !== row && other.project === p))
      .map((p) => ({ value: p, label: p }));

  return (
    <Dialog
      title={user ? `Edit ${user.username}` : 'New user'}
      onClose={() => onClose(null)}
      onSubmit={submit}
      submitLabel={user ? 'Save user' : 'Create user'}
      busy={act.busy}
      error={act.error}
    >
      {!user && (
        <Field label="Username" hint="Letters, digits, dots, underscores and hyphens. It cannot change.">
          <input required maxLength={64} autoComplete="off" value={f.username} onChange={set('username')} />
        </Field>
      )}
      <Field label="Display name">
        <input maxLength={100} value={f.displayName} onChange={set('displayName')} />
      </Field>
      <Field label="Email">
        <input type="email" maxLength={254} value={f.email} onChange={set('email')} />
      </Field>
      <h3 className="mt-2 text-base font-bold">Roles</h3>
      <p className="mt-0.5 text-sm text-ink-2">Inside a project, its role replaces the global role, except for global-only permissions such as Users and Pools.</p>
      <Select label="Global role" value={f.roles.global} onChange={(global) => setRoles({ global })} options={[{ value: '', label: 'No global role' }, ...roleOptions]} />
      {f.roles.projects.map((row, i) => (
        <div key={i} className="mb-3 grid max-w-[432px] grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-end gap-2 [&>div]:mb-0">
          <Select label="Project" value={row.project} onChange={(project) => setRow(i, { project })} options={projectOptions(row)} />
          <Select label={`Role in ${row.project || 'the project'}`} value={row.role} onChange={(role) => setRow(i, { role })} options={roleOptions} />
          <button
            type="button"
            className="icon"
            aria-label={`Remove the role in ${row.project || 'this row'}`}
            onClick={() => setRoles({ projects: f.roles.projects.filter((_, j) => j !== i) })}
          >
            <Glyph name="close" />
          </button>
        </div>
      ))}
      <button type="button" onClick={() => setRoles({ projects: [...f.roles.projects, { project: '', role: '' }] })}>
        <Glyph name="plus" />
        Add a project role
      </button>
    </Dialog>
  );
}

function ResetPassword({ user, onClose }) {
  const [otp, setOtp] = useState(null);
  const act = useAction();
  if (otp) {
    return (
      <ShownOnce
        title="Password reset"
        message={`Hand this one-time password to ${user.username}. It is shown only once: closing this dialog discards it.`}
        label={`One-time password for ${user.username}`}
        value={otp}
        onClose={() => onClose(`Password of ${user.username} reset`)}
      />
    );
  }
  const submit = async () => {
    const res = await act.run(() => api(`/api/users/${user.id}/password-reset`, { method: 'POST' }));
    if (res) setOtp(res.value.oneTimePassword);
  };
  return (
    <Dialog size="sm" title={`Reset the password of ${user.username}?`} onClose={() => onClose(null)} onSubmit={submit} submitLabel="Reset password" busy={act.busy} error={act.error} danger>
      <p>{user.username} gets a new one-time password, is signed out everywhere, and loses their API tokens.</p>
    </Dialog>
  );
}

// Ask confirms a disable or enable, naming the user, and posts it to its own route.
function Ask({ user, verb, text, danger = false, onClose }) {
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api(`/api/users/${user.id}/${verb}`, { method: 'POST' }))) onClose(`User ${user.username} ${verb}d`);
  };
  const Verb = verb[0].toUpperCase() + verb.slice(1);
  return (
    <Dialog size="sm" title={`${Verb} ${user.username}?`} onClose={() => onClose(null)} onSubmit={submit} submitLabel={`${Verb} user`} busy={act.busy} error={act.error} danger={danger}>
      <p>{text}</p>
    </Dialog>
  );
}

function UserTokens({ user, onClose }) {
  const tokens = usePoll(() => everyPage(`/api/users/${user.id}/tokens`), null, [user.id]);
  const act = useAction();
  const toast = useToast();
  const revoke = async (t) => {
    if (!(await act.run(() => api(`/api/users/${user.id}/tokens/${t.id}`, { method: 'DELETE' })))) return;
    toast(`Token ${t.name} revoked`);
    tokens.reload();
  };
  return (
    <Dialog title={`API tokens of ${user.username}`} onClose={onClose}>
      <Panel poll={tokens} empty={(d) => d.items.length === 0} emptyText={`${user.username} has no API tokens.`}>
        {(d) => (
          <Table label={`API tokens of ${user.username}`} head={['Name', 'Expires', 'Last used', '']}>
            {d.items.map((t) => (
              <tr key={t.id}>
                <td className="font-semibold">{t.name}</td>
                <td className="text-sm text-ink-2">
                  <Time iso={t.expiresAt} />
                </td>
                <td className="text-sm text-ink-2">
                  <Time iso={t.lastUsedAt} />
                </td>
                <td className="text-right">
                  <IconButton icon="trash" label={`Revoke ${t.name}`} danger disabled={act.busy} onClick={() => revoke(t)} />
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      <Diagnostics error={act.error} />
    </Dialog>
  );
}

// UsersMFA: Users > MFA, each user's two-step sign-in: on or off, when it was set up, the recovery
// codes left, and Resync and Reset for a holder of users.resetpassword. Your own row has no action:
// the server refuses the admin paths on your own factor (409 own_account), so My account does it.
export function UsersMFA({ session }) {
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
      <PageHeader title="Users" description={USERS_HEADER} />
      <UserTabs current="mfa" session={session} />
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
