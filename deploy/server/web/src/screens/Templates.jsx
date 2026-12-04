// SPDX-License-Identifier: Apache-2.0
//
// Templates (docs/templates.md): the template libraries, each a set of YAML files with a version
// history that pipelines read through a repository resource of type library. A library is global,
// like a pool (ADR 0031), and applies to every project or to the projects it lists. New template
// creates one; a row opens its page (TemplateLibrary.jsx).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { navigate, useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { MultiSelect } from '../ui/Select.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';

export const templatesPath = '/api/templates';

export default function Templates({ session }) {
  const list = usePoll(() => api(templatesPath).then((d) => d.items), 15000, []);
  const [adding, setAdding] = useState(false);
  const add = session.can('templates.create') && (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      New template
    </button>
  );
  return (
    <>
      <PageHeader
        title="Templates"
        description="Pipeline templates kept on the server, with their history. A pipeline of a project a library applies to uses it as a repository resource of type library."
        actions={add}
      />
      <Panel poll={list} empty={(d) => d.length === 0} emptyText="No template libraries yet.">
        {(d) => (
          <Pager items={d} pkey="templates">
            {(rows) => (
          <Table label="Template libraries" head={['Name', 'Applies to', 'Version', 'Changed', 'Synced with']}>
            {rows.map((l) => (
              <tr key={l.id}>
                <th scope="row" className="text-left">
                  <a className="font-semibold" href={`/templates/${l.id}`}>
                    {l.name}
                  </a>
                  {l.description && <p className="mt-0.5 text-sm font-normal text-ink-2">{l.description}</p>}
                </th>
                <td>
                  <AppliesTo l={l} />
                </td>
                <td className="tabular-nums">{l.head > 0 ? `${l.head} · ${l.headId.slice(0, 8)}` : <span className="text-ink-2">None yet</span>}</td>
                <td>
                  <Time iso={l.headAt} />
                </td>
                <td className="font-mono text-[12.5px] break-all">
                  {l.sync ? `${l.sync.repo}@${l.sync.branch}${l.sync.folder ? `/${l.sync.folder}` : ''}` : <span className="font-sans text-ink-2">-</span>}
                </td>
              </tr>
            ))}
          </Table>
            )}
          </Pager>
        )}
      </Panel>
      {adding && <NewLibrary projects={session.projects} onClose={() => setAdding(false)} />}
    </>
  );
}

// AppliesTo shows where library l applies: "All projects", its projects as chips, or "No project".
export function AppliesTo({ l }) {
  if (l.allProjects) return <span className="font-semibold">All projects</span>;
  if (l.projects.length === 0) return <span className="text-ink-2">No project</span>;
  return (
    <span className="flex flex-wrap gap-1">
      {l.projects.map((p) => (
        <span key={p} className="rounded-chip bg-tint px-1.5 py-0.5 text-xs">
          {p}
        </span>
      ))}
    </span>
  );
}

// Applicability edits {allProjects, projects}: an All projects switch, else the projects the
// caller can see, picked by typing.
export function Applicability({ value, onChange, projects }) {
  return (
    <fieldset className="mb-1">
      <legend className="mb-1.5 text-sm font-semibold">Applies to</legend>
      <label className={CHECK}>
        <input type="checkbox" role="switch" checked={value.allProjects} onChange={(e) => onChange({ ...value, allProjects: e.target.checked })} />
        All projects, including projects created later
      </label>
      {!value.allProjects && (
        <>
          <MultiSelect label="Projects" value={value.projects} onChange={(p) => onChange({ ...value, projects: p })} options={projects.map((p) => ({ value: p, label: p }))} />
          <p className="mt-1 mb-3.5 text-sm text-ink-2">Pipelines of these projects can use the library. Leave empty while you prepare it.</p>
        </>
      )}
    </fieldset>
  );
}

function NewLibrary({ projects, onClose }) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [where, setWhere] = useState({ allProjects: false, projects: [] });
  const act = useAction();
  const submit = async () => {
    const res = await act.run(() => api(templatesPath, { method: 'POST', body: { name: name.trim(), description, ...where } }));
    if (res) navigate(`/templates/${res.value.id}`);
  };
  return (
    <Dialog title="New template library" onClose={onClose} onSubmit={submit} submitLabel="Create" busy={act.busy} error={act.error}>
      <Field label="Name" hint="Letters, digits, '.', '_' and '-', unique across every project. Pipelines name the library by it.">
        <input required maxLength={100} pattern="[A-Za-z0-9][A-Za-z0-9._\-]*" value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="Description">
        <input maxLength={1000} value={description} onChange={(e) => setDescription(e.target.value)} />
      </Field>
      <Applicability value={where} onChange={setWhere} projects={projects} />
    </Dialog>
  );
}
