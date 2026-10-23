// SPDX-License-Identifier: Apache-2.0
//
// Users and roles (docs/web-ui.md section 14): users, projects and the four roles. Writes need
// users.manage (projects: projects.manage) in a global role. A one-time password lives only in the
// dialog's state and is gone when the dialog closes.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { rolesBody, rolesForm } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { ShownOnce } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { NAME_HINT } from './Environments.jsx';
import { everyPage } from '../lib/dashboard.js';

const dash = <span className="muted">-</span>;

export default function Users({ session }) {
  const users = usePoll(() => everyPage('/api/users'), 15000);
  const projects = usePoll(() => everyPage('/api/projects'), 15000);
  const [dialog, setDialog] = useState(null); // {kind, user}
  const manage = session.can('users.manage');
  const names = projects.data?.items.map((p) => p.name) ?? session.projects;
  const roleName = (id) => session.roles.find((r) => r.id === id)?.name ?? id;
  const close = (poll) => (changed) => {
    setDialog(null);
    if (changed) poll.reload();
  };
  const newUser = manage && (
    <button type="button" onClick={() => setDialog({ kind: 'new' })}>
      New user
    </button>
  );
  const newProject = session.can('projects.manage') && (
    <button type="button" onClick={() => setDialog({ kind: 'project' })}>
      New project
    </button>
  );
  return (
    <>
      <h1>Users and roles</h1>
      <div className="sheet">
        <Panel title="Users" actions={newUser} poll={users} empty={(d) => d.items.length === 0} emptyText="No users." emptyAction={newUser}>
          {(d) => (
            <Table label="Users" head={['Username', 'Display name', 'Email', 'Roles', 'State', ...(manage ? [''] : [])]}>
              {d.items.map((u) => (
                <tr key={u.id}>
                  <td>{u.username}</td>
                  <td>{u.displayName || dash}</td>
                  <td className="wrap">{u.email || dash}</td>
                  <td>
                    {u.roles.length === 0 && <span className="muted">No role</span>}
                    {u.roles.map((r) => (
                      <div key={r.project ?? ''}>{r.project == null ? `${roleName(r.role)}, global` : `${roleName(r.role)} in ${r.project}`}</div>
                    ))}
                  </td>
                  <td>{u.disabled ? 'Disabled' : u.mustChangePassword ? 'Must change password' : 'Active'}</td>
                  {manage && (
                    <td className="actions-cell">
                      <span className="row-actions">
                        <button type="button" aria-label={`Edit ${u.username}`} onClick={() => setDialog({ kind: 'edit', user: u })}>
                          Edit
                        </button>
                        <button type="button" aria-label={`Reset password of ${u.username}`} onClick={() => setDialog({ kind: 'reset', user: u })}>
                          Reset password
                        </button>
                        <button type="button" aria-label={`API tokens of ${u.username}`} onClick={() => setDialog({ kind: 'tokens', user: u })}>
                          API tokens
                        </button>
                      </span>
                    </td>
                  )}
                </tr>
              ))}
            </Table>
          )}
        </Panel>
        <Panel
          title="Projects"
          actions={newProject}
          poll={projects}
          empty={(d) => d.items.length === 0}
          emptyText="No projects. Create one to hold pipelines, environments and connections."
          emptyAction={newProject}
        >
          {(d) => (
            <Table label="Projects" head={['Name', 'Created']}>
              {d.items.map((p) => (
                <tr key={p.id}>
                  <td>{p.name}</td>
                  <td>
                    <Time iso={p.createdAt} />
                  </td>
                </tr>
              ))}
            </Table>
          )}
        </Panel>
        <Panel title="Roles">
          <p className="muted">The four roles are fixed. A project role replaces the global role inside that project.</p>
          <Table label="Roles" head={['Role', 'Permissions']}>
            {session.roles.map((r) => (
              <tr key={r.id}>
                <td>{r.name}</td>
                <td className="wrap">{r.permissions.join(', ')}</td>
              </tr>
            ))}
          </Table>
        </Panel>
      </div>
      {dialog?.kind === 'new' && <UserForm roles={session.roles} projects={names} onClose={close(users)} />}
      {dialog?.kind === 'edit' && <UserForm user={dialog.user} roles={session.roles} projects={names} onClose={close(users)} />}
      {dialog?.kind === 'reset' && <ResetPassword user={dialog.user} onClose={close(users)} />}
      {dialog?.kind === 'tokens' && <UserTokens user={dialog.user} onClose={() => setDialog(null)} />}
      {dialog?.kind === 'project' && <NewProject onClose={close(projects)} />}
    </>
  );
}

// UserForm creates a user (then shows the one-time password once) or edits one.
function UserForm({ user, roles, projects, onClose }) {
  const [f, setF] = useState(() => ({
    username: '',
    displayName: user?.displayName ?? '',
    email: user?.email ?? '',
    disabled: user?.disabled ?? false,
    roles: rolesForm(user?.roles ?? []),
  }));
  const [created, setCreated] = useState(null);
  const act = useAction();
  const set = (k) => (e) => setF({ ...f, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });
  const setRole = (project, role) =>
    setF({ ...f, roles: project == null ? { ...f.roles, global: role } : { ...f.roles, projects: { ...f.roles.projects, [project]: role } } });

  if (created) {
    return (
      <ShownOnce
        title="User created"
        message={`Hand this one-time password to ${created.user.username}. It is shown only once: closing this dialog discards it. They choose a new password at their first sign-in.`}
        label={`One-time password for ${created.user.username}`}
        value={created.oneTimePassword}
        onClose={() => onClose(true)}
      />
    );
  }
  const submit = async () => {
    const body = { displayName: f.displayName, email: f.email, roles: rolesBody(f.roles) };
    if (user) {
      if (await act.run(() => api(`/api/users/${user.id}`, { method: 'PATCH', body: { ...body, disabled: f.disabled } }))) onClose(true);
      return;
    }
    const res = await act.run(() => api('/api/users', { method: 'POST', body: { ...body, username: f.username } }));
    if (res) setCreated(res.value);
  };
  const options = (none) => [
    <option key="" value="">
      {none}
    </option>,
    ...roles.map((r) => (
      <option key={r.id} value={r.id}>
        {r.name}
      </option>
    )),
  ];
  const listed = [...new Set([...projects, ...Object.keys(f.roles.projects)])];
  return (
    <Dialog
      title={user ? `Edit ${user.username}` : 'New user'}
      onClose={() => onClose(false)}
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
      {user && (
        <>
          <label className="check">
            <input type="checkbox" checked={f.disabled} onChange={set('disabled')} />
            Disabled
          </label>
          <p className="hint">A disabled user cannot sign in. Disabling ends their sessions and deletes their API tokens.</p>
        </>
      )}
      <fieldset className="fieldset">
        <legend>Roles</legend>
        <Field label="Global role" hint="Applies on the global screens and in every project without a project role.">
          <select value={f.roles.global} onChange={(e) => setRole(null, e.target.value)}>
            {options('No global role')}
          </select>
        </Field>
        {listed.map((p) => (
          <Field key={p} label={`Role in ${p}`}>
            <select value={f.roles.projects[p] ?? ''} onChange={(e) => setRole(p, e.target.value)}>
              {options('No project role')}
            </select>
          </Field>
        ))}
      </fieldset>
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
        onClose={() => onClose(true)}
      />
    );
  }
  const submit = async () => {
    const res = await act.run(() => api(`/api/users/${user.id}/password-reset`, { method: 'POST' }));
    if (res) setOtp(res.value.oneTimePassword);
  };
  return (
    <Dialog title="Reset password" onClose={() => onClose(false)} onSubmit={submit} submitLabel="Reset password" busy={act.busy} error={act.error} danger>
      <p>{user.username} gets a new one-time password, is signed out everywhere, and loses their API tokens.</p>
    </Dialog>
  );
}

function UserTokens({ user, onClose }) {
  const tokens = usePoll(() => everyPage(`/api/users/${user.id}/tokens`), null, [user.id]);
  const act = useAction();
  const revoke = async (t) => {
    if (await act.run(() => api(`/api/users/${user.id}/tokens/${t.id}`, { method: 'DELETE' }))) tokens.reload();
  };
  return (
    <Dialog title={`API tokens of ${user.username}`} onClose={onClose}>
      <Panel poll={tokens} className="flush" empty={(d) => d.items.length === 0} emptyText={`${user.username} has no API tokens.`}>
        {(d) => (
          <Table label={`API tokens of ${user.username}`} head={['Name', 'Expires', 'Last used', '']}>
            {d.items.map((t) => (
              <tr key={t.id}>
                <td>{t.name}</td>
                <td>
                  <Time iso={t.expiresAt} />
                </td>
                <td>
                  <Time iso={t.lastUsedAt} />
                </td>
                <td className="actions-cell">
                  <button type="button" className="danger" aria-label={`Revoke ${t.name}`} disabled={act.busy} onClick={() => revoke(t)}>
                    Revoke
                  </button>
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

function NewProject({ onClose }) {
  const [name, setName] = useState('');
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/projects', { method: 'POST', body: { name } }))) onClose(true);
  };
  return (
    <Dialog title="New project" onClose={() => onClose(false)} onSubmit={submit} submitLabel="Create project" busy={act.busy} error={act.error}>
      <Field label="Name" hint={`${NAME_HINT} It cannot change. The project picker lists it after the next page load.`}>
        <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
    </Dialog>
  );
}
