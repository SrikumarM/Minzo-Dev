// SPDX-License-Identifier: Apache-2.0
//
// Roles (plan R14, R22, R23): every role with its permission and holder counts; create from
// scratch or as a clone, edit and delete. The editor shows the catalogue (GET /api/permissions) by
// menu, screen and action with a scope per ownable grant, where the role can be given, and the
// sidebar it reaches. Admin is locked and the screen says why. The server refuses a grant the caller does not
// hold, and a delete while the role is in use; its message shows where the action was taken.
import { Fragment, useState } from 'react';
import { api } from '../lib/api.js';
import { fitting, grant, heldCount, menus, offered, reach, setPerms } from '../lib/grants.js';
import { roleSlug } from '../lib/names.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Field, LABEL } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';

const ADMIN = 'admin';
const LOCKED = 'Admin holds every permission, including those later releases add. It cannot be edited or deleted, so no role change can lock everyone out.';

// PLACES is where a role can be given, its assignable value.
const PLACES = [
  { id: 'global', label: 'Global only', hint: 'Given for the whole server. It counts in every project.', reaches: 'Held globally.' },
  { id: 'project', label: 'Project only', hint: 'Given in chosen projects. Global permissions are not offered.', reaches: 'Held in a project.' },
  { id: 'both', label: 'Both', hint: 'Given globally or in chosen projects.', reaches: 'Held globally. Held in a project, it does not reach the global screens, such as Users or Audit log.' },
];
const placeOf = (id) => PLACES.find((p) => p.id === id);

// Places shows where a role can be given, one chip for each place.
function Places({ assignable }) {
  return (
    <span className="inline-flex gap-1">
      {[['global', 'Global', 'global'], ['project', 'Project', 'projects']].map(
        ([id, label, icon]) =>
          ['both', id].includes(assignable) && (
            <span key={id} className="inline-flex items-center gap-1 rounded-chip bg-tint px-[7px] py-px text-xs font-semibold whitespace-nowrap text-ink-2">
              <Glyph name={icon} size={12} />
              {label}
            </span>
          ),
      )}
    </span>
  );
}

// screenIds is every permission id shown under one editor screen (across its areas).
const screenIds = (s) => s.areas.flatMap((a) => a.entries.map((e) => e.id));

// Bulk grants every id when any is missing, else clears them all: the "grant whole menu/screen"
// (and whole-role) toggle. Inside the view dialog's disabled fieldset it is disabled with the rest.
function Bulk({ catalogue, grants, ids, setGrants }) {
  const on = heldCount(grants, ids) < ids.length;
  return (
    <button type="button" className="text text-xs font-semibold" onClick={() => setGrants(setPerms(catalogue, grants, ids, on))}>
      {on ? 'Grant all' : 'Clear'}
    </button>
  );
}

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
  const actions = (r) =>
    [
      r.id !== ADMIN && (may('roles.edit') ? { icon: 'rename', label: `Edit ${r.name}`, kind: 'edit' } : { icon: 'view', label: `View ${r.name}`, kind: 'view' }),
      may('roles.create') && { icon: 'clone', label: `Clone ${r.name}`, kind: 'clone' },
      r.id !== ADMIN && may('roles.delete') && { icon: 'trash', label: `Delete ${r.name}`, kind: 'delete', danger: true },
    ].filter(Boolean);

  return (
    <>
      <PageHeader title="Roles" description="Sets of permissions. A user can hold several, globally and in each project, and they add up." actions={newRole} />
      <Toolbar searchLabel="Search roles" search={search} onSearch={setSearch} count={roles.data && `${shown(roles.data).length} of ${roles.data.items.length} roles`} />
      <Panel poll={roles} empty={(d) => shown(d).length === 0} emptyText="No role matches the search.">
        {(d) => (
          <Table label="Roles" head={['Role', 'Can be used', { label: 'Permissions', num: true }, { label: 'Users', num: true }, '']}>
            {shown(d).map((r) => {
              const locked = r.id === ADMIN;
              return (
                <tr key={r.id}>
                  <td>
                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <span className="font-semibold">{r.name}</span>
                      <span className="font-mono text-xs text-ink-2">{r.id}</span>
                      {locked && <Chip lamp="disabled">Locked</Chip>}
                    </span>
                    {r.description && <span className="mt-0.5 block max-w-[72ch] text-[12.5px] text-ink-2">{r.description}</span>}
                    {locked && <span className="mt-0.5 block max-w-[72ch] text-[12.5px] text-ink-2">{LOCKED}</span>}
                  </td>
                  <td>
                    <Places assignable={r.assignable} />
                  </td>
                  <td className="num">{locked ? 'All' : Object.keys(r.grants ?? {}).length}</td>
                  <td className="num">{r.holders?.length ?? 0}</td>
                  <td className="w-px text-right">
                    <span className="inline-flex items-center gap-0.5 whitespace-nowrap">
                      {actions(r).map((a) => (
                        <IconButton key={a.kind} icon={a.icon} label={a.label} danger={a.danger} onClick={() => setOpen({ kind: a.kind, role: r })} />
                      ))}
                    </span>
                  </td>
                </tr>
              );
            })}
          </Table>
        )}
      </Panel>
      {open && open.kind !== 'delete' && <RoleDialog kind={open.kind} role={open.role} catalogue={session.catalogue} onClose={done} />}
      {open?.kind === 'delete' && <DeleteRole role={open.role} onClose={done} />}
    </>
  );
}

// RoleDialog edits a role, or creates one from scratch or as a clone of role (its grants copied
// into the new role, plan R23). In view the fields are read-only.
function RoleDialog({ kind, role, catalogue, onClose }) {
  const [f, setF] = useState(() => {
    if (kind === 'new') return { name: '', id: '', description: '', assignable: 'both', grants: {} };
    const name = kind === 'clone' ? `${role.name} copy` : role.name;
    return { name, id: kind === 'clone' ? roleSlug(name) : role.id, description: role.description, assignable: role.assignable, grants: { ...role.grants } };
  });
  const [idTyped, setIdTyped] = useState(false);
  const act = useAction();
  const creating = kind === 'new' || kind === 'clone';
  const readOnly = kind === 'view';
  // The id follows the name until the person types an id of their own.
  const setName = (name) => setF({ ...f, name, ...(creating && !idTyped ? { id: roleSlug(name) } : {}) });
  const setGrant = (perm, scope) => setF({ ...f, grants: grant(catalogue, f.grants, perm, scope) });
  const setGrants = (grants) => setF({ ...f, grants });
  const shown = offered(catalogue, f.assignable);
  const tree = menus(shown);
  const allIds = shown.map((e) => e.id);
  const grants = fitting(catalogue, f.grants, f.assignable);
  const dropped = Object.keys(f.grants).length - Object.keys(grants).length;

  const submit = async () => {
    const body = { name: f.name, description: f.description, assignable: f.assignable, grants };
    const ok = await act.run(() =>
      creating ? api('/api/roles', { method: 'POST', body: { ...body, id: f.id } }) : api(`/api/roles/${role.id}`, { method: 'PATCH', body }),
    );
    if (ok) onClose(`Role ${f.name} ${creating ? 'created' : 'saved'}`);
  };
  const title = { new: 'New role', clone: `Clone ${role?.name}`, edit: `Edit ${role?.name}`, view: role?.name }[kind];

  return (
    <Dialog
      size="lg"
      title={title}
      onClose={() => onClose(null)}
      onSubmit={readOnly ? undefined : submit}
      submitLabel={creating ? 'Create role' : 'Save role'}
      busy={act.busy}
      error={act.error}
    >
      <fieldset className="m-0 min-w-0 border-0 p-0" disabled={readOnly}>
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
          <p className="mb-3.5 text-sm text-ink-2">
            Id <span className="font-mono text-ink">{role.id}</span>, which approval checks name. It cannot change.
          </p>
        )}
        <Field label="Description">
          <input maxLength={500} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} />
        </Field>
        <fieldset className="mb-3.5 min-w-0">
          <legend className={`${LABEL} mb-1.5`}>Can be used</legend>
          <div className="grid gap-x-5 gap-y-2 sm:grid-cols-3">
            {PLACES.map((p) => (
              <div key={p.id}>
                <label className="flex items-center gap-2 max-sm:min-h-11 [&>input]:size-4 [&>input]:flex-none">
                  <input type="radio" name="assignable" aria-describedby={`place-${p.id}`} checked={f.assignable === p.id} onChange={() => setF({ ...f, assignable: p.id })} />
                  {p.label}
                </label>
                <p id={`place-${p.id}`} className="pl-6 text-sm text-ink-2">
                  {p.hint}
                </p>
              </div>
            ))}
          </div>
          <p role="status" className="mt-2 text-sm text-ink-2">
            {dropped > 0 && `${dropped} ticked ${dropped === 1 ? 'permission works' : 'permissions work'} only globally, so the role is saved without ${dropped === 1 ? 'it' : 'them'}.`}
          </p>
        </fieldset>
        <Reach catalogue={catalogue} grants={grants} hint={placeOf(f.assignable).reaches} />
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-base font-bold">Permissions</h3>
          <Bulk catalogue={catalogue} grants={f.grants} ids={allIds} setGrants={setGrants} />
        </div>
        <p className="mt-0.5 text-sm text-ink-2">
          Grant a whole menu or screen with its toggle, or tick single features. An action also grants the view of its area; clearing a view clears the area. Own limits a
          grant to the user's own items.
        </p>
        {tree.map((m) => {
          const label = m.label ?? m.screens[0].screen;
          const menuIds = m.screens.flatMap(screenIds);
          return (
            <section key={label} className="mt-5">
              <div className="mb-1 flex items-center justify-between gap-2 border-b border-rule pb-1">
                <h4 className="text-sm font-semibold text-ink-2">{label}</h4>
                <Bulk catalogue={catalogue} grants={f.grants} ids={menuIds} setGrants={setGrants} />
              </div>
              {m.screens.map((s) => {
                const sids = screenIds(s);
                return (
                  <fieldset key={s.screen} className="m-0 min-w-0 border-0 border-b border-rule p-0 pb-2">
                    <legend className="flex w-full items-center gap-2 px-1 pt-3 pb-1">
                      <span className="text-ink-2">
                        <Glyph name={s.icon} />
                      </span>
                      <span className="text-[15px] font-bold">{s.screen}</span>
                      <span className="ml-auto flex items-center gap-2.5 text-xs text-ink-2">
                        <span className="tabular-nums">
                          {heldCount(f.grants, sids)}/{sids.length}
                        </span>
                        <Bulk catalogue={catalogue} grants={f.grants} ids={sids} setGrants={setGrants} />
                      </span>
                    </legend>
                    <div className="grid gap-x-6 sm:grid-cols-2">
                      {s.areas.map((a) => (
                        <Fragment key={a.area}>
                          {(s.areas.length > 1 || a.area !== s.screen) && <p className="col-span-full px-1 pt-1.5 text-xs text-ink-2">{a.area}</p>}
                          {a.entries.map((e) => (
                            <Permission key={e.id} entry={e} scope={f.grants[e.id]} globalOnly={f.assignable === 'both' && e.judged === 'global'} onChange={setGrant} />
                          ))}
                        </Fragment>
                      ))}
                    </div>
                  </fieldset>
                );
              })}
            </section>
          );
        })}
      </fieldset>
    </Dialog>
  );
}

// Permission is one catalogue grant: a tick, and for an ownable one that is granted, its scope.
// globalOnly marks one that does nothing where the role is held in a project.
function Permission({ entry, scope, globalOnly, onChange }) {
  return (
    <div className="flex min-h-9 items-center justify-between gap-3.5 rounded-chip px-1 py-1 hover:bg-tint">
      <label className={`flex flex-1 cursor-pointer items-center gap-2.5 ${scope ? '' : 'text-ink-2'}`}>
        <input type="checkbox" aria-describedby={globalOnly ? `${entry.id}-place` : undefined} checked={Boolean(scope)} onChange={(e) => onChange(entry.id, e.target.checked ? 'all' : null)} />
        {entry.label}
      </label>
      {globalOnly && (
        <span id={`${entry.id}-place`} className="text-xs whitespace-nowrap text-ink-2">
          Global only
        </span>
      )}
      {scope && entry.ownable && (
        <select className="min-h-7 w-auto py-0.5 text-sm max-sm:min-h-11" aria-label={`Scope of ${entry.label}`} value={scope} onChange={(e) => onChange(entry.id, e.target.value)}>
          <option value="all">All items</option>
          <option value="own">Own items</option>
        </select>
      )}
    </div>
  );
}

// Reach is the sidebar the role opens, as a user holding it everywhere would see it (plan R23).
function Reach({ catalogue, grants, hint }) {
  const groups = reach(catalogue, grants);
  return (
    <section className="mt-1 mb-6 border-y border-rule py-3" aria-labelledby="reach-title">
      <h3 id="reach-title" className="text-base font-bold">
        Reaches
      </h3>
      <p className="mt-0.5 text-sm text-ink-2">{hint}</p>
      {groups.map((g) => (
        <div key={g.label ?? g.items[0].label} className="mt-2.5">
          {g.label && <p className="mb-1 text-xs text-ink-2">{g.label}</p>}
          <ul className="flex flex-wrap gap-1.5">
            {g.items.map((i) => (
              <li key={i.label} className="inline-flex items-center gap-1.5 rounded-chip bg-tint px-2 py-0.5 text-sm font-semibold">
                <span className="text-ink-2">
                  <Glyph name={i.icon} />
                </span>
                {i.label}
                {i.own && <span className="font-normal text-ink-2"> own items</span>}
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
    <Dialog size="sm" title={`Delete role ${role.name}?`} onClose={() => onClose(null)} onSubmit={submit} submitLabel="Delete role" busy={act.busy} error={act.error} danger>
      <p>The role goes for good. It cannot be deleted while a user holds it or an approval check names it.</p>
    </Dialog>
  );
}
