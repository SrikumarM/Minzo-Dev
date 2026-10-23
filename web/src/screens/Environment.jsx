// SPDX-License-Identifier: Apache-2.0
//
// Environment page (docs/web-ui.md section 8): Resources and Checks tabs. There is no Deployments
// tab yet (TD-82 in Environments.jsx).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { splitList } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import ChecksEditor from './ChecksEditor.jsx';
import { everyPage } from '../lib/dashboard.js';

const TABS = [
  { id: 'resources', label: 'Resources' },
  { id: 'checks', label: 'Checks' },
];

export default function Environment({ project, id, session }) {
  // No route reads one environment, so its name comes from the list.
  const envs = usePoll(() => everyPage('/api/environments'), null, [id]);
  const name = envs.data?.items.find((e) => e.id === id)?.name ?? `Environment ${id}`;
  const [tab, setTab] = useState('resources');
  const manage = session.can('environments.manage', project);
  return (
    <>
      <h1>{name}</h1>
      <div className="sheet">
        <div className="sheet-tabs">
          <Tabs label="Environment views" tabs={TABS} value={tab} onChange={setTab} />
        </div>
        {tab === 'resources' ? <Resources id={id} env={name} manage={manage} /> : <ChecksEditor id={id} manage={manage} roles={session.roles} />}
      </div>
    </>
  );
}

function Resources({ id, env, manage }) {
  const list = usePoll(() => everyPage(`/api/environments/${id}/resources`), 15000, [id]);
  const [tagging, setTagging] = useState(null);
  const [removing, setRemoving] = useState(null);
  const done = (set) => (changed) => {
    set(null);
    if (changed) list.reload();
  };
  return (
    <>
      <Panel
        title="Resources"
        poll={list}
        empty={(d) => d.items.length === 0}
        emptyText="No resources. An agent joins this environment when it registers with --environment and a registration token that allows it."
        emptyAction={<a href="/admin/regtokens">Registration tokens</a>}
      >
        {(d) => (
          <Table label="Resources" head={['Name', 'Agent status', 'Enabled', 'Tags', ...(manage ? [''] : [])]}>
            {d.items.map((r) => (
              <tr key={r.id}>
                <td>{r.name}</td>
                <td>
                  <Status status={r.agentStatus} />
                </td>
                <td>{r.enabled ? 'Yes' : 'No'}</td>
                <td>{r.tags.length ? r.tags.join(', ') : <span className="muted">-</span>}</td>
                {manage && (
                  <td className="actions-cell">
                    <span className="row-actions">
                      <button type="button" aria-label={`Edit tags of ${r.name}`} onClick={() => setTagging(r)}>
                        Edit tags
                      </button>
                      <button type="button" className="danger" aria-label={`Remove ${r.name}`} onClick={() => setRemoving(r)}>
                        Remove
                      </button>
                    </span>
                  </td>
                )}
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {tagging && <EditTags env={id} resource={tagging} onClose={done(setTagging)} />}
      {removing && (
        <Confirm
          title="Remove resource"
          label="Remove resource"
          path={`/api/environments/${id}/resources/${removing.id}`}
          text={`${removing.name} leaves ${env}. The agent stays in its pool, and joins this environment again only when it re-registers with it.`}
          onClose={done(setRemoving)}
        />
      )}
    </>
  );
}

function EditTags({ env, resource, onClose }) {
  const [tags, setTags] = useState(resource.tags.join(', '));
  const act = useAction();
  const submit = async () => {
    const body = { tags: splitList(tags) };
    if (await act.run(() => api(`/api/environments/${env}/resources/${resource.id}`, { method: 'PATCH', body }))) onClose(true);
  };
  return (
    <Dialog title={`Tags of ${resource.name}`} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Save tags" busy={act.busy} error={act.error}>
      <Field label="Tags" hint="Separate tags with commas.">
        <input value={tags} onChange={(e) => setTags(e.target.value)} />
      </Field>
    </Dialog>
  );
}
