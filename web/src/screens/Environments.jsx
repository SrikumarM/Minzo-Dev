// SPDX-License-Identifier: Apache-2.0
//
// Environments (docs/web-ui.md section 8): the project's environments and New environment.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { projectPath } from '../lib/router.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { everyPage } from '../lib/dashboard.js';

export const NAME_HINT = 'Lowercase letters, digits, dots, underscores and hyphens, starting with a letter or digit.';

export default function Environments({ project, session }) {
  // shortcut: no environment Deployments tab, and no project filter, lastDeployment or checks count on the list (A9, A10), add them when the server ships GET /api/environments/{id}/deployments and ?project= with lastDeployment (TD-82)
  const list = usePoll(() => everyPage('/api/environments'), 15000);
  const [creating, setCreating] = useState(false);
  const add = session.can('environments.manage', project) && (
    <button type="button" onClick={() => setCreating(true)}>
      New environment
    </button>
  );
  const mine = (d) => d.items.filter((e) => e.project === project);
  return (
    <>
      <h1>Environments</h1>
      <div className="sheet">
        <Panel
          actions={add}
          poll={list}
          empty={(d) => mine(d).length === 0}
          emptyText={`No environments in ${project}. Create one to gate deployments with checks.`}
          emptyAction={add}
        >
          {(d) => (
            <Table label="Environments" head={['Name', { label: 'Resources', num: true }]}>
              {mine(d).map((e) => (
                <tr key={e.id}>
                  <td>
                    <a href={projectPath(project, `/environments/${e.id}`)}>{e.name}</a>
                  </td>
                  <td className="num">{e.resources}</td>
                </tr>
              ))}
            </Table>
          )}
        </Panel>
      </div>
      {creating && (
        <NewEnvironment
          project={project}
          onClose={(done) => {
            setCreating(false);
            if (done) list.reload();
          }}
        />
      )}
    </>
  );
}

function NewEnvironment({ project, onClose }) {
  const [name, setName] = useState('');
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/environments', { method: 'POST', body: { project, name } }))) onClose(true);
  };
  return (
    <Dialog title="New environment" onClose={() => onClose(false)} onSubmit={submit} submitLabel="Create environment" busy={act.busy} error={act.error}>
      <Field label="Name" hint={NAME_HINT}>
        <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
    </Dialog>
  );
}
