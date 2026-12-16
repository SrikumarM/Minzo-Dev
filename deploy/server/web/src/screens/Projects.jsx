// SPDX-License-Identifier: Apache-2.0
//
// Projects (plan R13): every project the caller can see, New project in a dialog, and Delete
// project in each row's menu. A new or deleted project reaches the project switcher at once,
// because the session is read again. NewProject is also the dialog of the "No projects yet" page.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { everyPage } from '../lib/dashboard.js';
import { NAME_HINT } from '../lib/names.js';
import { projectDeletionBlocker, projectDeletionItems } from '../lib/pipelines.js';
import { bytes } from '../lib/run.js';
import { useAction, usePoll, useSession } from '../hooks.js';
import { CheckingDelete, DangerDelete } from '../ui/DangerDelete.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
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
  const [removing, setRemoving] = useState(null);
  const toast = useToast();
  const canDelete = session.can('projects.delete');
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
          <Table label="Projects" head={['Name', { label: 'Created', num: true }, '']}>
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
                <td className="w-px text-right whitespace-nowrap">
                  {canDelete && (
                    <OverflowMenu label={`More actions for project ${p.name}`} items={[{ label: 'Delete project', danger: true, onSelect: () => setRemoving(p) }]} />
                  )}
                </td>
              </tr>
            ))}
          </Table>
            )}
          </Pager>
        )}
      </Panel>
      {creating && <NewProject onClose={created} />}
      {removing && (
        <DeleteProject
          project={removing}
          onClose={(done) => {
            setRemoving(null);
            if (!done) return;
            toast(`Project ${removing.name} deleted`);
            projects.reload();
            session.reload();
          }}
        />
      )}
    </>
  );
}

// DeleteProject reads what the project holds first, then asks for its name. Unlike a pool there is
// no plain confirmation even for an empty project: a project delete is the widest destruction in
// the product, so it always confirms by name. Unfinished runs, a run elsewhere still reading its
// artifacts and a missing All-scope permission all block it, and a preview that fails shows its error.
function DeleteProject({ project, onClose }) {
  const session = useSession();
  const path = `/api/projects/${project.id}`;
  const preview = usePoll(() => api(`${path}/delete-preview`), undefined, [path]);
  if (preview.loading) return <CheckingDelete title={`Delete project ${project.name} and everything in it`} label="Delete project" onClose={onClose} />;
  const u = preview.data;
  if (!u) {
    return (
      <Dialog size="sm" title={`Delete project ${project.name}?`} onClose={() => onClose(false)} error={preview.error}>
        <p>What the delete would remove could not be read.</p>
      </Dialog>
    );
  }
  return (
    <DangerDelete
      title={`Delete project ${project.name} and everything in it`}
      name={project.name}
      items={projectDeletionItems(u, bytes)}
      blocker={projectDeletionBlocker(u, (perm, where) => session.scope(perm, where), project.name)}
      path={path}
      label="Delete project"
      onClose={onClose}
    />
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
