// SPDX-License-Identifier: Apache-2.0
//
// Templates (docs/templates.md): the project's template libraries, each a set of YAML files with a
// version history that pipelines read through a repository resource of type library. New library
// creates one; a row opens its page (TemplateLibrary.jsx).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { projectPath } from '../lib/router.js';
import { navigate, useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';

export const templatesPath = (project) => `/api/projects/${encodeURIComponent(project)}/templates`;

export default function Templates({ project, session }) {
  const list = usePoll(() => api(templatesPath(project)).then((d) => d.items), 15000, [project]);
  const [adding, setAdding] = useState(false);
  const add = session.can('templates.create', project) && (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      New library
    </button>
  );
  return (
    <>
      <PageHeader
        title="Templates"
        description={`Pipeline templates kept in ${project}, with their history. A pipeline uses one as a repository resource of type library.`}
        actions={add}
      />
      <Panel poll={list} empty={(d) => d.length === 0} emptyText={`No template libraries in ${project} yet.`}>
        {(d) => (
          <Table label="Template libraries" head={['Name', 'Version', 'Changed', 'Synced with']}>
            {d.map((l) => (
              <tr key={l.id}>
                <th scope="row" className="text-left">
                  <a className="font-semibold" href={projectPath(project, `/templates/${l.id}`)}>
                    {l.name}
                  </a>
                  {l.description && <p className="mt-0.5 text-sm font-normal text-ink-2">{l.description}</p>}
                </th>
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
      </Panel>
      {adding && <NewLibrary project={project} onClose={() => setAdding(false)} />}
    </>
  );
}

function NewLibrary({ project, onClose }) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const act = useAction();
  const submit = async () => {
    const res = await act.run(() => api(templatesPath(project), { method: 'POST', body: { name: name.trim(), description } }));
    if (res) navigate(projectPath(project, `/templates/${res.value.id}`));
  };
  return (
    <Dialog title="New template library" onClose={onClose} onSubmit={submit} submitLabel="Create" busy={act.busy} error={act.error}>
      <Field label="Name" hint="Letters, digits, '.', '_' and '-'. Pipelines name the library by it.">
        <input required maxLength={100} pattern="[A-Za-z0-9][A-Za-z0-9._\-]*" value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="Description">
        <input maxLength={1000} value={description} onChange={(e) => setDescription(e.target.value)} />
      </Field>
    </Dialog>
  );
}
