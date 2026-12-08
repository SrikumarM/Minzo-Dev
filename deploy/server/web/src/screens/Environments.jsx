// SPDX-License-Identifier: Apache-2.0
//
// Environments (docs/web-ui.md section 8): one row per environment of the project with the build
// it last received (plan R87), and New environment in a dialog.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { projectPath } from '../lib/router.js';
import { statusOf } from '../lib/status.js';
import { useAction, usePoll } from '../hooks.js';
import { Confirm } from '../ui/Confirm.jsx';
import { DangerDelete } from '../ui/DangerDelete.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { Icon } from '../ui/Icon.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { everyPage } from '../lib/dashboard.js';
import { NAME_HINT } from '../lib/names.js';

export default function Environments({ project, session }) {
  const list = usePoll(() => everyPage(`/api/environments?project=${encodeURIComponent(project)}`), 15000, [project]);
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState(null);
  const [search, setSearch] = useState('');
  const toast = useToast();
  const canDelete = session.can('environments.delete', project);
  const deleted = (ok) => {
    const name = removing?.name;
    setRemoving(null);
    if (ok) {
      toast(`Environment ${name} deleted`);
      list.reload();
    }
  };
  const add = session.can('environments.create', project) && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      New environment
    </button>
  );
  const q = search.trim().toLowerCase();
  const shown = (d) => d.items.filter((e) => e.name.toLowerCase().includes(q));
  return (
    <>
      <PageHeader title="Environments" description={`Where pipelines in ${project} deploy, and the build each one last received.`} actions={add} />
      <Panel
        poll={list}
        empty={(d) => d.items.length === 0}
        emptyText={`No environments in ${project}. Create one to gate deployments with checks.`}
      >
        {(d) => (
          <>
            <Toolbar searchLabel="Search environments" search={search} onSearch={setSearch} count={`${shown(d).length} of ${d.items.length}`} />
            <Pager items={shown(d)} pkey="environments">
              {(rows) => (
            <Table label="Environments" head={['Name', 'Last deployment', 'Deployed', { label: 'Resources', num: true }, ...(canDelete ? [''] : [])]}>
              {rows.map((e) => (
                <tr key={e.id}>
                  <td>
                    <a className="font-bold no-underline hover:underline" href={projectPath(project, `/environments/${e.id}`)}>
                      {e.name}
                    </a>
                  </td>
                  <td>
                    <LastDeployment d={e.lastDeployment} />
                  </td>
                  <td className="text-sm whitespace-nowrap text-ink-2">
                    <Time iso={e.lastDeployment?.finishedAt ?? e.lastDeployment?.startedAt} />
                  </td>
                  <td className="num">{e.resources}</td>
                  {canDelete && (
                    <td className="w-px text-right">
                      <OverflowMenu label={`More actions for ${e.name}`} items={[{ label: 'Delete', danger: true, onSelect: () => setRemoving(e) }]} />
                    </td>
                  )}
                </tr>
              ))}
            </Table>
              )}
            </Pager>
            {shown(d).length === 0 && <Empty>No environment matches {search.trim()}.</Empty>}
          </>
        )}
      </Panel>
      {creating && (
        <NewEnvironment
          project={project}
          onClose={(name) => {
            setCreating(false);
            if (name) {
              toast(`Environment ${name} created`);
              list.reload();
            }
          }}
        />
      )}
      {removing &&
        (removing.resources > 0 ? (
          <DangerDelete
            title={`Delete environment ${removing.name}?`}
            name={removing.name}
            items={[
              `${removing.resources} ${removing.resources === 1 ? 'resource is' : 'resources are'} detached — their agents stay in their pools`,
              'The environment and its checks are removed',
            ]}
            path={`/api/environments/${removing.id}`}
            label="Delete environment"
            onClose={deleted}
          />
        ) : (
          <Confirm
            title={`Delete environment ${removing.name}?`}
            label="Delete environment"
            path={`/api/environments/${removing.id}`}
            text={`The environment ${removing.name} and its checks are removed. Past deployments stay in the run history.`}
            onClose={deleted}
          />
        ))}
    </>
  );
}

// LastDeployment is the R87 status: the result lamp with "<label>, <build> on <pipeline>".
function LastDeployment({ d }) {
  if (!d) return <span className="text-ink-2">Never deployed</span>;
  const { label, lamp } = statusOf(d);
  return (
    <span className="inline-flex items-center gap-[7px]">
      <Icon name={lamp} />
      <span>
        {label}, {d.buildNumber} on {d.pipeline}
      </span>
    </span>
  );
}

function NewEnvironment({ project, onClose }) {
  const [name, setName] = useState('');
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/environments', { method: 'POST', body: { project, name } }))) onClose(name);
  };
  return (
    <Dialog title="New environment" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Create environment" busy={act.busy} error={act.error}>
      <Field label="Name" hint={NAME_HINT}>
        <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
    </Dialog>
  );
}
