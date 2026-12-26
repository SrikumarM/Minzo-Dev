// SPDX-License-Identifier: Apache-2.0
//
// SecureFile page (docs/web-ui.md section 12, ADR 0076): a back arrow to the Library, the file's name,
// and the tabs Secure file (name, properties, replace content), Pipeline permissions and Approvals
// and checks. Each control shows only to a user who holds its permission.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { FILE_KINDS } from '../lib/checks.js';
import { projectPath } from '../lib/router.js';
import { bytes } from '../lib/run.js';
import { useAction, usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { DropZone } from '../ui/DropZone.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import ChecksEditor from './ChecksEditor.jsx';
import { tooBig } from './Library.jsx';

const TABS = [
  { id: 'file', label: 'Secure file' },
  { id: 'pipelines', label: 'Pipeline permissions' },
  { id: 'checks', label: 'Approvals and checks' },
];

export default function SecureFile({ project, id, session }) {
  const file = usePoll(() => api(`/api/secure-files/${id}`), null, [id]);
  const [tab, setTab] = useState('file');
  const owner = file.data?.uploadedBy;
  const edit = session.canOn('securefiles.edit', project, owner);
  const name = file.data?.name ?? `Secure file ${id}`;
  return (
    <>
      <div className="flex items-start gap-3">
        <a
          className="mt-0.5 inline-flex size-[38px] flex-none items-center justify-center rounded-full border border-edge text-ink no-underline hover:bg-tint"
          href={projectPath(project, '/library?tab=files')}
          aria-label="Back to secure files"
        >
          <Glyph name="back" />
        </a>
        <div className="min-w-0 flex-1">
          <PageHeader title={name} />
        </div>
      </div>
      <Tabs label="Secure file views" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'checks' ? (
        <ChecksEditor
          key={id}
          id={id}
          env={name}
          project={project}
          path={`/api/secure-files/${id}/checks`}
          kinds={FILE_KINDS}
          gate={`No checks. A stage that uses ${name} starts without a gate. Add your first check.`}
          users={`Stages that use ${name}`}
          edit={session.canOn('securefiles.checks.edit', project, owner)}
          roles={session.roles}
        />
      ) : (
        <Panel poll={file} plain>
          {(f) =>
            tab === 'file' ? (
              <Details key={f.name + JSON.stringify(f.properties)} f={f} edit={edit} onSaved={file.reload} />
            ) : (
              <Pipelines f={f} project={project} edit={edit} onSaved={file.reload} />
            )
          }
        </Panel>
      )}
    </>
  );
}

// Details edits the name and the properties, saved together, and replaces the content in a dialog.
function Details({ f, edit, onSaved }) {
  const [name, setName] = useState(f.name);
  const [props, setProps] = useState(() => Object.entries(f.properties ?? {}).map(([k, v]) => ({ k, v })));
  const [replacing, setReplacing] = useState(false);
  const act = useAction();
  const toast = useToast();
  const set = (i, field) => (e) => setProps(props.map((p, j) => (j === i ? { ...p, [field]: e.target.value } : p)));
  const save = async () => {
    const body = { properties: Object.fromEntries(props.filter((p) => p.k.trim()).map((p) => [p.k.trim(), p.v])) };
    if (name.trim() !== f.name) body.name = name.trim();
    if (await act.run(() => api(`/api/secure-files/${f.id}`, { method: 'PATCH', body }))) {
      toast('Secure file saved');
      onSaved();
    }
  };
  // Replace sits outside the form: its dialog's submit would bubble into this form's save.
  return (
    <>
    <form
      className="max-w-[720px]"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <Field label="Name" hint={name.trim() !== f.name ? 'Pipelines that name the old name stop finding the file.' : 'The file name on the agent.'}>
        <input value={name} readOnly={!edit} required onChange={(e) => setName(e.target.value)} />
      </Field>
      <h3 className="mt-5 mb-2 text-[14.5px] font-bold">Properties</h3>
      {props.length === 0 ? (
        <p className="mb-2 text-ink-2">No properties. A property is a note on the file, such as its owner or when it expires.</p>
      ) : (
        <Table label="Properties" head={['Name', 'Value', ...(edit ? [''] : [])]}>
          {props.map((p, i) => (
            <tr key={i}>
              <td>{edit ? <input aria-label={`Name of property ${i + 1}`} value={p.k} onChange={set(i, 'k')} /> : <span className="font-mono">{p.k}</span>}</td>
              <td>{edit ? <input aria-label={`Value of property ${i + 1}`} value={p.v} onChange={set(i, 'v')} /> : p.v}</td>
              {edit && (
                <td className="text-right">
                  <button type="button" className="text" aria-label={`Remove property ${p.k || i + 1}`} onClick={() => setProps(props.filter((_, j) => j !== i))}>
                    Remove
                  </button>
                </td>
              )}
            </tr>
          ))}
        </Table>
      )}
      {edit && (
        <button type="button" className="text" onClick={() => setProps([...props, { k: '', v: '' }])}>
          + Add
        </button>
      )}
      <dl className="mt-5 grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-sm">
        <dt className="text-ink-2">Size</dt>
        <dd>{bytes(f.size)}</dd>
        <dt className="text-ink-2">Uploaded by</dt>
        <dd>{f.uploadedBy || '-'}</dd>
        <dt className="text-ink-2">Uploaded</dt>
        <dd>
          <Time iso={f.uploadedAt} />
        </dd>
      </dl>
      <Diagnostics error={act.error} />
      {edit && (
        <div className="mt-4 flex gap-2">
          <button type="submit" className="primary" disabled={act.busy}>
            Save
          </button>
          <button type="button" onClick={() => setReplacing(true)}>
            Replace file
          </button>
        </div>
      )}
    </form>
      {replacing && (
        <Replace
          f={f}
          onClose={(done) => {
            setReplacing(false);
            if (done) {
              toast(`${f.name} replaced`);
              onSaved();
            }
          }}
        />
      )}
    </>
  );
}

// Replace uploads a new content under the same name; checks and permissions stay.
function Replace({ f, onClose }) {
  const [file, setFile] = useState(null);
  const act = useAction();
  const big = file && tooBig(file);
  const submit = async () => {
    const body = new FormData();
    body.append('file', file);
    if (await act.run(() => api(`/api/secure-files/${f.id}/content`, { method: 'POST', body }))) onClose(true);
  };
  return (
    <Dialog
      title={`Replace ${f.name}`}
      onClose={() => onClose(false)}
      onSubmit={submit}
      submitLabel="Replace file"
      submitDisabled={!file || big}
      busy={act.busy}
      error={act.error}
    >
      <DropZone text="Drag and drop a file here or click Browse to select a file." onFiles={(l) => setFile(l[0])} />
      {file && (
        <p className={big ? 'text-bad' : 'text-ink-2'}>
          {file.name}, {bytes(file.size)}
          {big && ': more than 1 MiB, the most a secure file holds.'}
        </p>
      )}
      <p className="mt-2 text-sm text-ink-2">The file keeps its name, checks and pipeline permissions. Runs from now on download the new content.</p>
    </Dialog>
  );
}

// Pipelines chooses between open access and a list of permitted pipelines of the project. Each change
// saves at once; the reload that follows shows what the server stored.
function Pipelines({ f, project, edit, onSaved }) {
  const act = useAction();
  const toast = useToast();
  const ids = f.pipelines.map((p) => p.id);
  const label = (p) => (p.folder ? `${p.folder}/${p.name}` : p.name);
  const save = async (all, next) => {
    const body = { allPipelines: all, pipelineIds: all ? [] : next };
    if (await act.run(() => api(`/api/secure-files/${f.id}/pipelines`, { method: 'PUT', body }))) {
      toast('Pipeline permissions saved');
      onSaved();
    }
  };
  return (
    <div className="max-w-[720px]">
      <label className="mb-3 flex items-center gap-2">
        <input type="checkbox" checked={f.allPipelines} disabled={!edit || act.busy} onChange={(e) => save(e.target.checked, ids)} />
        Open access: every pipeline of {project} may use this file
      </label>
      {!f.allPipelines && (
        <>
          {edit && (
            <div className="mb-3 max-w-[420px]">
              <Select
                label="Permit a pipeline"
                value=""
                onChange={(id) => !ids.includes(Number(id)) && save(false, [...ids, Number(id)])}
                source={`/api/projects/${encodeURIComponent(project)}/pipelines`}
                toOption={(p) => ({ value: String(p.id), label: label(p) })}
              />
            </div>
          )}
          {f.pipelines.length === 0 ? (
            <p className="text-ink-2">No permitted pipelines. A run that uses this file fails until a pipeline is permitted here.</p>
          ) : (
            <Table label="Permitted pipelines" head={['Pipeline', ...(edit ? [''] : [])]}>
              {f.pipelines.map((p) => (
                <tr key={p.id}>
                  <td className="font-semibold">{label(p)}</td>
                  {edit && (
                    <td className="text-right">
                      <button type="button" className="text" aria-label={`Remove ${label(p)}`} disabled={act.busy} onClick={() => save(false, ids.filter((x) => x !== p.id))}>
                        Remove
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </Table>
          )}
        </>
      )}
      <Diagnostics error={act.error} />
    </div>
  );
}
