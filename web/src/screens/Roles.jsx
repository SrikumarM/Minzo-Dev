// SPDX-License-Identifier: Apache-2.0
//
// Roles (plan R14, R22, R23): every role with its permission and holder counts; create from
// scratch or as a clone, edit and delete. The editor shows the catalogue (GET /api/permissions) by
// menu, screen and action with a scope per ownable grant, and beside it the sidebar the role
// reaches. Admin is locked and the screen says why. The server refuses a grant the caller does not
// hold, and a delete while the role is in use; its message shows where the action was taken.
import { useState } from 'react';
import './admin.css';
import { api } from '../lib/api.js';
import { grant, menus, reach, roleId } from '../lib/grants.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Dialog, SideSheet } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';

const ADMIN = 'admin';
const LOCKED = 'Admin holds every permission, including those later releases add. It cannot be edited or deleted, so no role change can lock everyone out.';

export default function Roles({ session }) {
  const roles = usePoll(() => api('/api/roles'), 15000);
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState(null); // {kind: new | clone | edit | view | delete, role}
  const toast = useToast();
  const may = (perm) => session.can(perm);
  const done = (text) => {
    setOpen(null);
    if (!text) return;
    toast(text);
    roles.reload();
    session.reload(); // the caller may hold the role they changed
  };
  const q = search.trim().toLowerCase();
  const shown = (d) => d.items.filter((r) => [r.name, r.id, r.description].some((v) => v.toLowerCase().includes(q)));
  const newRole = may('roles.create') && (
    <button type="button" className="primary" onClick={() => setOpen({ kind: 'new' })}>
      New role
    </button>
  );
  const menu = (r) =>
    [
      may('roles.create') && { label: 'Clone', onSelect: () => setOpen({ kind: 'clone', role: r }) },
      r.id !== ADMIN && may('roles.delete') && { label: 'Delete', danger: true, onSelect: () => setOpen({ kind: 'delete', role: r }) },
    ].filter(Boolean);

  return (
    <>
      <PageHeader title="Roles" description="Sets of permissions. A user holds at most one role globally and one in each project." actions={newRole} />
      <Toolbar searchLabel="Search roles" search={search} onSearch={setSearch} count={roles.data && `${shown(roles.data).length} of ${roles.data.items.length} roles`} />
      <Panel poll={roles} className="flush" empty={(d) => shown(d).length === 0} emptyText="No role matches the search.">
        {(d) => (
          <Table label="Roles" head={['Role', { label: 'Permissions', num: true }, { label: 'Users', num: true }, '']}>
            {shown(d).map((r) => {
              const items = menu(r);
              const locked = r.id === ADMIN;
              return (
                <tr key={r.id}>
                  <td className="two-line">
                    <span className="role-name">
                      <span className="strong">{r.name}</span>
                      <span className="muted">{r.id}</span>
                      {locked && <Chip lamp="disabled">Locked</Chip>}
                    </span>
                    {r.description && <span className="muted">{r.description}</span>}
                    {locked && <span className="muted">{LOCKED}</span>}
                  </td>
                  <td className="num">{locked ? 'All' : Object.keys(r.grants ?? {}).length}</td>
                  <td className="num">{r.holders?.length ?? 0}</td>
                  <td className="actions-cell">
                    <span className="row-actions one-line">
                      {!locked && (
                        <button type="button" className="text" aria-label={`${may('roles.edit') ? 'Edit' : 'View'} ${r.name}`} onClick={() => setOpen({ kind: may('roles.edit') ? 'edit' : 'view', role: r })}>
                          {may('roles.edit') ? 'Edit' : 'View'}
                        </button>
                      )}
                      {items.length > 0 && <OverflowMenu label={`More actions for ${r.name}`} items={items} />}
                    </span>
                  </td>
                </tr>
              );
            })}
          </Table>
        )}
      </Panel>
      {open && open.kind !== 'delete' && <RoleSheet kind={open.kind} role={open.role} catalogue={session.catalogue} onClose={done} />}
      {open?.kind === 'delete' && <DeleteRole role={open.role} onClose={done} />}
    </>
  );
}

// RoleSheet edits a role, or creates one from scratch or as a clone of role (its grants copied
// into the new role, plan R23). In view the fields are read-only.
function RoleSheet({ kind, role, catalogue, onClose }) {
  const [f, setF] = useState(() => {
    if (kind === 'new') return { name: '', id: '', description: '', grants: {} };
    const name = kind === 'clone' ? `${role.name} copy` : role.name;
    return { name, id: kind === 'clone' ? roleId(name) : role.id, description: role.description, grants: { ...role.grants } };
  });
  const [idTyped, setIdTyped] = useState(false);
  const act = useAction();
  const creating = kind === 'new' || kind === 'clone';
  const readOnly = kind === 'view';
  // The id follows the name until the person types an id of their own.
  const setName = (name) => setF({ ...f, name, ...(creating && !idTyped ? { id: roleId(name) } : {}) });
  const setGrant = (perm, scope) => setF({ ...f, grants: grant(catalogue, f.grants, perm, scope) });

  const submit = async () => {
    const body = { name: f.name, description: f.description, grants: f.grants };
    const ok = await act.run(() =>
      creating ? api('/api/roles', { method: 'POST', body: { ...body, id: f.id } }) : api(`/api/roles/${role.id}`, { method: 'PATCH', body }),
    );
    if (ok) onClose(`Role ${f.name} ${creating ? 'created' : 'saved'}`);
  };
  const title = { new: 'New role', clone: `Clone ${role?.name}`, edit: `Edit ${role?.name}`, view: role?.name }[kind];

  return (
    <SideSheet
      title={title}
      onClose={() => onClose(null)}
      onSubmit={readOnly ? undefined : submit}
      submitLabel={creating ? 'Create role' : 'Save role'}
      busy={act.busy}
      error={act.error}
    >
      <fieldset className="plain" disabled={readOnly}>
        <Field label="Name">
          <input required maxLength={100} value={f.name} onChange={(e) => setName(e.target.value)} />
        </Field>
        {creating ? (
          <Field label="Id" hint="Lower-case letters, digits and _, starting with a letter. Approval checks name a role by its id, so it cannot change.">
            <input
              required
              maxLength={64}
              pattern="[a-z][a-z0-9_]*"
              value={f.id}
              onChange={(e) => {
                setIdTyped(true);
                setF({ ...f, id: e.target.value });
              }}
            />
          </Field>
        ) : (
          <p className="hint">
            Id <span className="mono">{role.id}</span>, which approval checks name. It cannot change.
          </p>
        )}
        <Field label="Description">
          <input maxLength={500} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} />
        </Field>
        <Reach catalogue={catalogue} grants={f.grants} />
        <h3>Permissions</h3>
        <p className="hint">An action also grants the view of its area; clearing a view clears the area. Own limits a grant to the user's own items.</p>
        {menus(catalogue).map((m) => (
          <div key={m.label ?? m.screens[0].screen} className="perm-menu">
            {m.label && <h4>{m.label}</h4>}
            {m.screens.map((s) => (
              <fieldset key={s.screen} className="perm-screen">
                <legend>
                  <Glyph name={s.icon} />
                  {s.screen}
                </legend>
                {s.areas.map((a) => (
                  <div key={a.area} className="perm-area">
                    {(s.areas.length > 1 || a.area !== s.screen) && <p className="perm-area-name">{a.area}</p>}
                    {a.entries.map((e) => (
                      <Permission key={e.id} entry={e} scope={f.grants[e.id]} onChange={setGrant} />
                    ))}
                  </div>
                ))}
              </fieldset>
            ))}
          </div>
        ))}
      </fieldset>
    </SideSheet>
  );
}

// Permission is one catalogue grant: a tick, and for an ownable one that is granted, its scope.
function Permission({ entry, scope, onChange }) {
  return (
    <div className="perm">
      <label className="check">
        <input type="checkbox" checked={Boolean(scope)} onChange={(e) => onChange(entry.id, e.target.checked ? 'all' : null)} />
        {entry.label}
      </label>
      {scope && entry.ownable && (
        <select aria-label={`Scope of ${entry.label}`} value={scope} onChange={(e) => onChange(entry.id, e.target.value)}>
          <option value="all">All items</option>
          <option value="own">Own items</option>
        </select>
      )}
    </div>
  );
}

// Reach is the sidebar the role opens, as a user holding it everywhere would see it (plan R23).
function Reach({ catalogue, grants }) {
  const groups = reach(catalogue, grants);
  return (
    <section className="reach" aria-labelledby="reach-title">
      <h3 id="reach-title">Reaches</h3>
      <p className="hint">Held globally. Held in a project, it does not reach the global screens, such as Tasks or Users.</p>
      {groups.map((g) => (
        <div key={g.label ?? g.items[0].label}>
          {g.label && <p className="reach-menu">{g.label}</p>}
          <ul>
            {g.items.map((i) => (
              <li key={i.label}>
                <Glyph name={i.icon} />
                {i.label}
                {i.own && <span className="muted"> own items</span>}
              </li>
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}

function DeleteRole({ role, onClose }) {
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api(`/api/roles/${role.id}`, { method: 'DELETE' }))) onClose(`Role ${role.name} deleted`);
  };
  return (
    <Dialog title={`Delete role ${role.name}?`} onClose={() => onClose(null)} onSubmit={submit} submitLabel="Delete role" busy={act.busy} error={act.error} danger>
      <p>The role goes for good. It cannot be deleted while a user holds it or an approval check names it.</p>
    </Dialog>
  );
}
