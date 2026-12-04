// SPDX-License-Identifier: Apache-2.0
//
// Projects (plan R13): every project the caller can see, and New project in a dialog. A new
// project reaches the project switcher at once, because the session is read again. NewProject is
// also the dialog of the "No projects yet" page.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { everyPage } from '../lib/dashboard.js';
import { NAME_HINT } from '../lib/names.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';

export default function Projects({ session }) {
  const projects = usePoll(() => everyPage('/api/projects'), 15000);
  const [search, setSearch] = useState('');
  const [creating, setCreating] = useState(false);
  const toast = useToast();
  const q = search.trim().toLowerCase();
  const shown = (d) => d.items.filter((p) => p.name.toLowerCase().includes(q));
  const newProject = session.can('projects.create') && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      New project
    </button>
  );
  const created = (name) => {
    setCreating(false);
    if (!name) return;
    toast(`Project ${name} created`);
    projects.reload();
    session.reload();
  };
  return (
    <>
      <PageHeader title="Projects" description="Each project holds its own pipelines, environments, connections and library." actions={newProject} />
      <Toolbar searchLabel="Search projects" search={search} onSearch={setSearch} count={projects.data && `${shown(projects.data).length} of ${projects.data.items.length} projects`} />
      <Panel
        poll={projects}
        empty={(d) => shown(d).length === 0}
        emptyText={q ? 'No project matches the search.' : 'No projects yet. Create one to hold pipelines, environments and connections.'}
      >
        {(d) => (
          <Pager items={shown(d)} pkey="projects">
            {(rows) => (
          <Table label="Projects" head={['Name', { label: 'Created', num: true }]}>
            {rows.map((p) => (
              <tr key={p.id}>
                <td>
                  <a className="font-semibold no-underline hover:underline" href={`/p/${encodeURIComponent(p.name)}`}>
                    {p.name}
                  </a>
                </td>
                <td className="num text-sm text-ink-2">
                  <Time iso={p.createdAt} />
                </td>
              </tr>
            ))}
          </Table>
            )}
          </Pager>
        )}
      </Panel>
      {creating && <NewProject onClose={created} />}
    </>
  );
}

export function NewProject({ onClose }) {
  const [name, setName] = useState('');
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/projects', { method: 'POST', body: { name } }))) onClose(name);
  };
  return (
    <Dialog title="New project" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Create project" busy={act.busy} error={act.error}>
      <Field label="Name" hint={`${NAME_HINT} It cannot change.`}>
        <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
    </Dialog>
  );
}
