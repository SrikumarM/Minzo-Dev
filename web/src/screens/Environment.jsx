// SPDX-License-Identifier: Apache-2.0
//
// Environment page (docs/web-ui.md section 8): a back arrow, the name, and the tabs Deployments,
// Approvals and checks, and Resources (plan R88-R92). Resources keeps tag edit and remove; there is
// no Add resource, since an agent joins an environment when it registers (plan R90).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { splitList } from '../lib/admin.js';
import { projectPath } from '../lib/router.js';
import { useAction, usePoll } from '../hooks.js';
import { SideSheet } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import ChecksEditor from './ChecksEditor.jsx';
import { everyPage } from '../lib/dashboard.js';

const TABS = [
  { id: 'deployments', label: 'Deployments' },
  { id: 'checks', label: 'Approvals and checks' },
  { id: 'resources', label: 'Resources' },
];

const dash = <span className="text-ink-2">-</span>;

export default function Environment({ project, id, session }) {
  // No route reads one environment, so its name comes from the project's list.
  const envs = usePoll(() => everyPage(`/api/environments?project=${encodeURIComponent(project)}`), null, [project, id]);
  const name = envs.data?.items.find((e) => e.id === id)?.name ?? `Environment ${id}`;
  const [tab, setTab] = useState('deployments');
  return (
    <>
      <div className="flex items-start gap-3">
        <a
          className="mt-0.5 inline-flex size-[38px] flex-none items-center justify-center rounded-full border border-edge text-ink no-underline hover:bg-tint"
          href={projectPath(project, '/environments')}
          aria-label="Back to environments"
        >
          <Glyph name="back" />
        </a>
        <div className="min-w-0 flex-1">
          <PageHeader title={name} />
        </div>
      </div>
      <Tabs label="Environment views" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'deployments' && <Deployments key={id} id={id} env={name} />}
      {tab === 'checks' && <ChecksEditor key={id} id={id} env={name} edit={session.can('environments.checks.edit', project)} roles={session.roles} />}
      {tab === 'resources' && <Resources id={id} env={name} edit={session.can('environments.resources.edit', project)} />}
    </>
  );
}

// Deployments lists every deployment job to the environment, newest first, 50 at a time (plan R89).
function Deployments({ id, env }) {
  const path = `/api/environments/${id}/deployments`;
  const first = usePoll(() => api(path), null, [id]);
  const [more, setMore] = useState({ items: [], next: undefined }); // next undefined: take the first page's
  const act = useAction();
  const next = more.next === undefined ? first.data?.nextCursor : more.next;
  const loadMore = async () => {
    const page = await act.run(() => api(`${path}?cursor=${encodeURIComponent(next)}`));
    if (page) setMore({ items: [...more.items, ...page.value.items], next: page.value.nextCursor });
  };
  return (
    <Panel
      poll={first}
      empty={(d) => d.items.length === 0}
      emptyText={`No deployments yet. A run deploys here when one of its deployment jobs names ${env}.`}
    >
      {(d) => {
        const rows = [...d.items, ...more.items];
        return (
          <>
            <Table label="Deployments" head={['Result', 'Run', 'Pipeline', 'Stage and job', 'Requested by', 'Started', { label: 'Duration', num: true }]}>
              {rows.map((r) => (
                <tr key={r.id}>
                  <td>
                    <Status status={r.status} result={r.result} />
                  </td>
                  <td>
                    <a className="font-mono text-[12.5px] font-semibold no-underline hover:underline" href={`/runs/${r.runId}`}>
                      {r.buildNumber}
                    </a>
                    {r.sourceMessage && <span className="block max-w-[40ch] truncate text-[12.5px] text-ink-2">{r.sourceMessage}</span>}
                  </td>
                  <td>{r.pipeline}</td>
                  <td>
                    {r.stage}
                    <span className="block text-[12.5px] text-ink-2">{r.job}</span>
                  </td>
                  <td>{r.requestedBy ?? dash}</td>
                  <td className="text-sm whitespace-nowrap text-ink-2">
                    <Time iso={r.startedAt} />
                  </td>
                  <td className="num text-sm text-ink-2">
                    <Duration start={r.startedAt} end={r.finishedAt} />
                  </td>
                </tr>
              ))}
            </Table>
            <div className="mt-3 flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
              <span className="text-sm text-ink-2 tabular-nums">{rows.length === 1 ? '1 deployment' : `${rows.length} deployments`}</span>
              {next && (
                <button type="button" onClick={loadMore} disabled={act.busy}>
                  Load more
                </button>
              )}
            </div>
            <Diagnostics error={act.error} />
          </>
        );
      }}
    </Panel>
  );
}

function Resources({ id, env, edit }) {
  const list = usePoll(() => everyPage(`/api/environments/${id}/resources`), 15000, [id]);
  const [tagging, setTagging] = useState(null);
  const [removing, setRemoving] = useState(null);
  const toast = useToast();
  const done = (set, text) => (changed) => {
    set(null);
    if (changed) {
      toast(text);
      list.reload();
    }
  };
  return (
    <>
      <Panel
        poll={list}
        empty={(d) => d.items.length === 0}
        emptyText="No resources. An agent joins this environment when it registers with --environment and a registration token that allows it."
        emptyAction={<a href="/admin/regtokens">Registration tokens</a>}
      >
        {(d) => (
          <Table label="Resources" head={['Name', 'Agent status', 'Enabled', 'Tags', ...(edit ? [''] : [])]}>
            {d.items.map((r) => (
              <tr key={r.id}>
                <td className="font-semibold">{r.name}</td>
                <td>
                  <Status status={r.agentStatus} />
                </td>
                <td>{r.enabled ? 'Yes' : 'No'}</td>
                <td>{r.tags.length ? r.tags.join(', ') : dash}</td>
                {edit && (
                  <td className="text-right">
                    <span className="inline-flex items-center gap-2">
                      <button type="button" className="text" aria-label={`Edit tags of ${r.name}`} onClick={() => setTagging(r)}>
                        Edit tags
                      </button>
                      <OverflowMenu label={`More actions for ${r.name}`} items={[{ label: 'Remove', danger: true, onSelect: () => setRemoving(r) }]} />
                    </span>
                  </td>
                )}
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {tagging && <EditTags env={id} resource={tagging} onClose={done(setTagging, `Tags of ${tagging.name} saved`)} />}
      {removing && (
        <Confirm
          title={`Remove ${removing.name} from ${env}?`}
          label="Remove resource"
          path={`/api/environments/${id}/resources/${removing.id}`}
          text={`${removing.name} leaves ${env}. The agent stays in its pool, and joins this environment again only when it re-registers with it.`}
          onClose={done(setRemoving, `${removing.name} removed from ${env}`)}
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
    <SideSheet title={`Tags of ${resource.name}`} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Save tags" busy={act.busy} error={act.error}>
      <Field label="Tags" hint="Separate tags with commas.">
        <input value={tags} onChange={(e) => setTags(e.target.value)} />
      </Field>
    </SideSheet>
  );
}
