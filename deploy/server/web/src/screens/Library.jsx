// SPDX-License-Identifier: Apache-2.0
//
// Library (docs/web-ui.md section 12): variable groups and secure files of the project, created and
// edited in dialogs. A secret variable shows "Secret" and never a value; no route returns one.
import { useState } from 'react';
import { ApiError, api } from '../lib/api.js';
import { bytes, groupBody, groupRows } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field, LABEL } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { everyPage } from '../lib/dashboard.js';

const TABS = [
  { id: 'groups', label: 'Variable groups' },
  { id: 'files', label: 'Secure files' },
];

const dash = <span className="text-ink-2">-</span>;

export default function Library({ project, session }) {
  const [tab, setTab] = useState('groups');
  const [adding, setAdding] = useState(false);
  const can = (perm) => session.can(perm, project);
  const groups = tab === 'groups';
  const add = can(groups ? 'variablegroups.create' : 'securefiles.upload') && (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      {groups ? 'New variable group' : 'Upload file'}
    </button>
  );
  const props = { project, can, adding, added: () => setAdding(false) };
  return (
    <>
      <PageHeader title="Library" description={`Variables, secrets and files that pipelines in ${project} share.`} actions={add} />
      <Tabs label="Library views" tabs={TABS} value={tab} onChange={setTab} />
      {groups ? <Groups {...props} /> : <Files {...props} />}
    </>
  );
}

// useList is the project's slice of a list route, polled, and done(set, text) closes a dialog or
// dialog, toasting text and reloading when it changed something.
function useList(path, project) {
  const list = usePoll(() => everyPage(path), 15000);
  const toast = useToast();
  const done = (set, text) => (changed) => {
    set(null);
    if (changed) {
      toast(text);
      list.reload();
    }
  };
  return { list, done, mine: (d) => d.items.filter((x) => x.project === project) };
}

function Groups({ project, can, adding, added }) {
  const { list, done, mine } = useList('/api/variable-groups', project);
  const [editing, setEditing] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [search, setSearch] = useState('');
  const q = search.trim().toLowerCase();
  const shown = (d) => mine(d).filter((g) => g.name.toLowerCase().includes(q) || Object.keys(g.variables).some((n) => n.toLowerCase().includes(q)));
  return (
    <>
      <Panel
        poll={list}
        empty={(d) => mine(d).length === 0}
        emptyText={`No variable groups in ${project}. Create one to share variables and secrets between pipelines.`}
      >
        {(d) => (
          <>
            <Toolbar searchLabel="Search variable groups" search={search} onSearch={setSearch} count={`${shown(d).length} of ${mine(d).length}`} />
            {shown(d).length === 0 && (
              <div className="border-t-2 border-ink">
                <Empty>No variable group matches {search.trim()}.</Empty>
              </div>
            )}
            {shown(d).map((g) => {
              const vars = Object.entries(g.variables);
              return (
                <section key={g.id} className="mt-[26px] first-of-type:mt-0" aria-label={g.name}>
                  <div className="mb-2 flex flex-wrap items-center justify-between gap-3">
                    <h3 className="text-[14.5px] font-bold">{g.name}</h3>
                    <span className="inline-flex items-center gap-2">
                      {can('variablegroups.edit') && (
                        <button type="button" className="text" aria-label={`Edit variables of ${g.name}`} onClick={() => setEditing(g)}>
                          Edit variables
                        </button>
                      )}
                      {can('variablegroups.delete') && (
                        <OverflowMenu label={`More actions for ${g.name}`} items={[{ label: 'Delete', danger: true, onSelect: () => setDeleting(g) }]} />
                      )}
                    </span>
                  </div>
                  {vars.length === 0 ? (
                    <p className="border-t-2 border-ink px-1.5 py-[11px] text-ink-2">No variables.</p>
                  ) : (
                    <Table label={`Variables of ${g.name}`} head={['Name', 'Value']}>
                      {vars.map(([name, v]) => (
                        <tr key={name}>
                          <td className="font-mono text-[12.5px] font-semibold">{name}</td>
                          <td className="font-mono text-[12.5px] break-all">{v.isSecret ? <span className="font-sans text-ink-2">Secret</span> : v.value || dash}</td>
                        </tr>
                      ))}
                    </Table>
                  )}
                </section>
              );
            })}
          </>
        )}
      </Panel>
      {editing && <GroupForm group={editing} project={project} onClose={done(setEditing, `Variables of ${editing.name} saved`)} />}
      {adding && <GroupForm group={null} project={project} onClose={done(added, 'Variable group created')} />}
      {deleting && (
        <Confirm
          title={`Delete variable group ${deleting.name}?`}
          label="Delete group"
          path={`/api/variable-groups/${deleting.id}`}
          text={`Pipelines that name ${deleting.name} can no longer use its variables, and its secret values cannot be recovered.`}
          onClose={done(setDeleting, `Variable group ${deleting.name} deleted`)}
        />
      )}
    </>
  );
}

function GroupForm({ group, project, onClose }) {
  const [name, setName] = useState('');
  const [rows, setRows] = useState(() => groupRows(group?.variables));
  const act = useAction();
  const edit = (i, patch) => setRows(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const submit = async () => {
    const variables = groupBody(rows);
    const call = group
      ? () => api(`/api/variable-groups/${group.id}`, { method: 'PATCH', body: { variables } })
      : () => api('/api/variable-groups', { method: 'POST', body: { project, name, variables } });
    if (await act.run(call)) onClose(true);
  };
  return (
    <Dialog
      size="lg"
      title={group ? `Variables of ${group.name}` : 'New variable group'}
      onClose={() => onClose(false)}
      onSubmit={submit}
      submitLabel={group ? 'Save variables' : 'Create group'}
      busy={act.busy}
      error={act.error}
    >
      {!group && (
        <Field label="Name" hint="Unique in the project. It cannot change.">
          <input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
      )}
      <fieldset className="m-0 mb-4 min-w-0 border-0 p-0">
        <legend className={`${LABEL} mb-2 p-0`}>Variables</legend>
        {rows.length === 0 && <p className="mb-2 text-ink-2">No variables yet.</p>}
        {rows.map((r, i) => {
          const label = r.name || `variable ${i + 1}`;
          return (
            <div key={i} className="mb-2 grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto_auto] items-center gap-2 max-sm:grid-cols-2">
              <input aria-label="Variable name" readOnly={r.stored} value={r.name} onChange={(e) => edit(i, { name: e.target.value })} />
              {r.stored && r.isSecret && !r.replace ? (
                <span className="flex min-h-9 items-center justify-between gap-2 rounded-ctl bg-tint px-2.5 font-semibold max-sm:min-h-11">
                  Secret
                  <button type="button" className="text" aria-label={`Replace ${label}`} onClick={() => edit(i, { replace: true })}>
                    Replace
                  </button>
                </span>
              ) : (
                <input
                  aria-label={`Value of ${label}`}
                  type={r.isSecret ? 'password' : 'text'}
                  autoComplete="off"
                  value={r.value}
                  onChange={(e) => edit(i, { value: e.target.value })}
                />
              )}
              <label className="flex items-center gap-2 max-sm:min-h-11 [&>input]:size-4 [&>input]:flex-none">
                <input type="checkbox" checked={r.isSecret} onChange={(e) => edit(i, { isSecret: e.target.checked })} />
                Secret
              </label>
              <button type="button" className="text max-sm:justify-self-start" aria-label={`Remove ${label}`} onClick={() => setRows(rows.filter((_, j) => j !== i))}>
                Remove
              </button>
            </div>
          );
        })}
        <button type="button" onClick={() => setRows([...rows, { name: '', value: '', isSecret: false, stored: false, replace: false }])}>
          Add variable
        </button>
      </fieldset>
    </Dialog>
  );
}

// upload posts a secure file as multipart/form-data, which api() does not send.
async function upload(project, name, file) {
  const body = new FormData();
  body.append('project', project);
  body.append('name', name);
  body.append('file', file);
  let res;
  try {
    res = await fetch('/api/secure-files', { method: 'POST', headers: { 'X-Requested-With': 'minzo' }, body });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection, then retry.');
  }
  const data = await res.json().catch(() => null);
  if (res.ok) return data;
  const m = data?.error?.message ?? `the server answered HTTP ${res.status}`;
  throw new ApiError(res.status, data?.error?.code ?? '', m.charAt(0).toUpperCase() + m.slice(1) + '.');
}

function Files({ project, can, adding, added }) {
  const { list, done, mine } = useList('/api/secure-files', project);
  const [deleting, setDeleting] = useState(null);
  const [search, setSearch] = useState('');
  const remove = can('securefiles.delete');
  const q = search.trim().toLowerCase();
  const shown = (d) => mine(d).filter((f) => f.name.toLowerCase().includes(q));
  return (
    <>
      <Panel
        poll={list}
        empty={(d) => mine(d).length === 0}
        emptyText={`No secure files in ${project}. Upload one, such as a certificate or a key, for SecureFileDownload@1.`}
      >
        {(d) => (
          <>
            <Toolbar searchLabel="Search secure files" search={search} onSearch={setSearch} count={`${shown(d).length} of ${mine(d).length}`} />
            <Table label="Secure files" head={['Name', { label: 'Size', num: true }, 'Uploaded by', 'Uploaded', ...(remove ? [''] : [])]}>
              {shown(d).map((f) => (
                <tr key={f.id}>
                  <td className="font-semibold">{f.name}</td>
                  <td className="num">{bytes(f.size)}</td>
                  <td>{f.uploadedBy || dash}</td>
                  <td className="text-sm whitespace-nowrap text-ink-2">
                    <Time iso={f.uploadedAt} />
                  </td>
                  {remove && (
                    <td className="text-right">
                      <OverflowMenu label={`More actions for ${f.name}`} items={[{ label: 'Delete', danger: true, onSelect: () => setDeleting(f) }]} />
                    </td>
                  )}
                </tr>
              ))}
            </Table>
            {shown(d).length === 0 && <Empty>No secure file matches {search.trim()}.</Empty>}
          </>
        )}
      </Panel>
      {adding && <Upload project={project} onClose={done(added, 'File uploaded')} />}
      {deleting && (
        <Confirm
          title={`Delete secure file ${deleting.name}?`}
          label="Delete file"
          path={`/api/secure-files/${deleting.id}`}
          text={`Steps that download ${deleting.name} fail. The file cannot be recovered.`}
          onClose={done(setDeleting, `${deleting.name} deleted`)}
        />
      )}
    </>
  );
}

function Upload({ project, onClose }) {
  const [file, setFile] = useState(null);
  const [name, setName] = useState('');
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => upload(project, name || file?.name || '', file))) onClose(true);
  };
  return (
    <Dialog title="Upload file" onClose={() => onClose(false)} onSubmit={submit} submitLabel="Upload file" busy={act.busy} error={act.error}>
      <Field label="File" hint="At most 1 MiB.">
        <input type="file" required onChange={(e) => setFile(e.target.files[0] ?? null)} />
      </Field>
      <Field label="Name" hint="The file name on the agent. Leave empty to keep the file's own name.">
        <input value={name} placeholder={file?.name} onChange={(e) => setName(e.target.value)} />
      </Field>
    </Dialog>
  );
}
