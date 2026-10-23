// SPDX-License-Identifier: Apache-2.0
//
// Library (docs/web-ui.md section 12): variable groups and secure files of the project. Writes need
// secrets.manage. A secret variable shows "Secret" and never a value; no route returns one.
import { useState } from 'react';
import { ApiError, api } from '../lib/api.js';
import { bytes, groupBody, groupRows } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { everyPage } from '../lib/dashboard.js';

const TABS = [
  { id: 'groups', label: 'Variable groups' },
  { id: 'files', label: 'Secure files' },
];

export default function Library({ project, session }) {
  const [tab, setTab] = useState('groups');
  const manage = session.can('secrets.manage', project);
  return (
    <>
      <h1>Library</h1>
      <div className="sheet">
        <div className="sheet-tabs">
          <Tabs label="Library views" tabs={TABS} value={tab} onChange={setTab} />
        </div>
        {tab === 'groups' ? <Groups project={project} manage={manage} /> : <Files project={project} manage={manage} />}
      </div>
    </>
  );
}

function Groups({ project, manage }) {
  const list = usePoll(() => everyPage('/api/variable-groups'), 15000);
  const [editing, setEditing] = useState(null); // {} for a new group
  const [deleting, setDeleting] = useState(null);
  const mine = (d) => d.items.filter((g) => g.project === project);
  const add = manage && (
    <button type="button" onClick={() => setEditing({})}>
      New variable group
    </button>
  );
  const done = (set) => (changed) => {
    set(null);
    if (changed) list.reload();
  };
  return (
    <>
      <Panel
        title="Variable groups"
        actions={add}
        poll={list}
        empty={(d) => mine(d).length === 0}
        emptyText={`No variable groups in ${project}. Create one to share variables and secrets between pipelines.`}
        emptyAction={add}
      >
        {(d) =>
          mine(d).map((g) => {
            const vars = Object.entries(g.variables);
            return (
              <section key={g.id} className="group" aria-label={g.name}>
                <div className="check-head">
                  <h3>{g.name}</h3>
                  {manage && (
                    <span className="row-actions">
                      <button type="button" aria-label={`Edit variables of ${g.name}`} onClick={() => setEditing(g)}>
                        Edit variables
                      </button>
                      <button type="button" className="danger" aria-label={`Delete ${g.name}`} onClick={() => setDeleting(g)}>
                        Delete
                      </button>
                    </span>
                  )}
                </div>
                {vars.length === 0 ? (
                  <p className="muted">No variables.</p>
                ) : (
                  <Table label={`Variables of ${g.name}`} head={['Name', 'Value']}>
                    {vars.map(([name, v]) => (
                      <tr key={name}>
                        <td>{name}</td>
                        <td className="wrap">{v.isSecret ? <span className="muted">Secret</span> : v.value || <span className="muted">-</span>}</td>
                      </tr>
                    ))}
                  </Table>
                )}
              </section>
            );
          })
        }
      </Panel>
      {editing && <GroupForm group={editing.id ? editing : null} project={project} onClose={done(setEditing)} />}
      {deleting && (
        <Confirm
          title="Delete variable group"
          label="Delete group"
          path={`/api/variable-groups/${deleting.id}`}
          text={`Pipelines that name ${deleting.name} can no longer use its variables, and its secret values cannot be recovered.`}
          onClose={done(setDeleting)}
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
      <fieldset className="fieldset">
        <legend>Variables</legend>
        {rows.length === 0 && <p className="muted">No variables yet.</p>}
        {rows.map((r, i) => {
          const label = r.name || `variable ${i + 1}`;
          return (
            <div key={i} className="var-row">
              <input aria-label="Variable name" readOnly={r.stored} value={r.name} onChange={(e) => edit(i, { name: e.target.value })} />
              {r.stored && r.isSecret && !r.replace ? (
                <span className="secret">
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
              <label className="check">
                <input type="checkbox" checked={r.isSecret} onChange={(e) => edit(i, { isSecret: e.target.checked })} />
                Secret
              </label>
              <button type="button" className="text" aria-label={`Remove ${label}`} onClick={() => setRows(rows.filter((_, j) => j !== i))}>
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
    res = await fetch('/api/secure-files', { method: 'POST', headers: { 'X-Requested-With': 'ci' }, body });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection, then retry.');
  }
  const data = await res.json().catch(() => null);
  if (res.ok) return data;
  const m = data?.error?.message ?? `the server answered HTTP ${res.status}`;
  throw new ApiError(res.status, data?.error?.code ?? '', m.charAt(0).toUpperCase() + m.slice(1) + '.');
}

function Files({ project, manage }) {
  const list = usePoll(() => everyPage('/api/secure-files'), 15000);
  const [uploading, setUploading] = useState(false);
  const [deleting, setDeleting] = useState(null);
  const mine = (d) => d.items.filter((f) => f.project === project);
  const add = manage && (
    <button type="button" onClick={() => setUploading(true)}>
      Upload file
    </button>
  );
  const done = (set) => (changed) => {
    set(null);
    if (changed) list.reload();
  };
  return (
    <>
      <Panel
        title="Secure files"
        actions={add}
        poll={list}
        empty={(d) => mine(d).length === 0}
        emptyText={`No secure files in ${project}. Upload one, such as a certificate or a key, for SecureFileDownload@1.`}
        emptyAction={add}
      >
        {(d) => (
          <Table label="Secure files" head={['Name', { label: 'Size', num: true }, 'Uploaded by', 'Uploaded', ...(manage ? [''] : [])]}>
            {mine(d).map((f) => (
              <tr key={f.id}>
                <td>{f.name}</td>
                <td className="num">{bytes(f.size)}</td>
                <td>{f.uploadedBy || <span className="muted">-</span>}</td>
                <td>
                  <Time iso={f.uploadedAt} />
                </td>
                {manage && (
                  <td className="actions-cell">
                    <button type="button" className="danger" aria-label={`Delete ${f.name}`} onClick={() => setDeleting(f)}>
                      Delete
                    </button>
                  </td>
                )}
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {uploading && <Upload project={project} onClose={done(setUploading)} />}
      {deleting && (
        <Confirm
          title="Delete secure file"
          label="Delete file"
          path={`/api/secure-files/${deleting.id}`}
          text={`Steps that download ${deleting.name} fail. The file cannot be recovered.`}
          onClose={done(setDeleting)}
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
