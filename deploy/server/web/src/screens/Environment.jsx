// SPDX-License-Identifier: Apache-2.0
//
// Environment page (docs/web-ui.md section 8): a back arrow, the name, and the tabs Deployments,
// Approvals and checks, and Resources (plan R88-R92). Resources keeps tag edit and remove. An agent
// joins an environment when it registers (plan R90); a whole pool joins with Add pool (ADR 0067).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { poolAgents, poolChoices, splitList } from '../lib/admin.js';
import { projectPath } from '../lib/router.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Select } from '../ui/Select.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import ChecksEditor from './ChecksEditor.jsx';
import { everyPage } from '../lib/dashboard.js';
import { list } from '../lib/deployments.js';
import { shortSha } from '../lib/pipelines.js';
import { shortBranch } from '../lib/run.js';

const dash = <span className="text-ink-2">-</span>;

export default function Environment({ project, id, session }) {
  // No route reads one environment, so it comes from the project's list.
  const envs = usePoll(() => everyPage(`/api/environments?project=${encodeURIComponent(project)}`), null, [project, id]);
  const env = envs.data?.items.find((e) => e.id === id);
  const name = env?.name ?? `Environment ${id}`;
  const canEdit = session.can('environments.edit', project);
  // Add pool also needs the org's pools.create: it changes how fork runs of every project may use that pool.
  const editResources = session.can('environments.resources.edit', project);
  const tabs = [
    { id: 'deployments', label: 'Deployments' },
    { id: 'checks', label: 'Approvals and checks' },
    { id: 'resources', label: 'Resources' },
    ...(canEdit ? [{ id: 'settings', label: 'Settings' }] : []),
  ];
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
      <Tabs label="Environment views" tabs={tabs} value={tab} onChange={setTab} />
      {tab === 'deployments' && <Deployments key={id} id={id} env={name} />}
      {tab === 'checks' && <ChecksEditor key={id} id={id} env={name} project={project} edit={session.can('environments.checks.edit', project)} roles={session.roles} />}
      {tab === 'resources' && <Resources id={id} env={name} edit={editResources} addPool={editResources && session.can('pools.create')} />}
      {tab === 'settings' && <Settings key={id} id={id} env={env} onSaved={envs.reload} />}
    </>
  );
}

// Settings edits the environment's retention: how many of the newest passing releases to it are
// kept, their history and artifacts, past the time limit (ADR 0061). Empty inherits the production
// default; 0 keeps nothing beyond the other leases. The tab shows only to environments.edit.
function Settings({ id, env, onSaved }) {
  const [keep, setKeep] = useState(env?.keepReleases == null ? '' : String(env.keepReleases));
  const act = useAction();
  const toast = useToast();
  const text = keep.trim();
  const n = Number(text);
  const invalid = text !== '' && (!Number.isInteger(n) || n < 0 || n > 1000);
  const save = async (e) => {
    e.preventDefault();
    if (invalid) return;
    const ok = await act.run(() => api(`/api/environments/${id}`, { method: 'PATCH', body: { keepReleases: text === '' ? null : n } }));
    if (ok) {
      toast('Environment settings saved');
      onSaved?.();
    }
  };
  return (
    <Panel title="Retention">
      <form onSubmit={save} noValidate className="max-w-[48ch]">
        <Field
          label="Keep releases"
          hint="Keep this many of the newest passing releases to this environment — their history and artifacts are kept even past the time limit. Empty inherits the production default; 0 keeps nothing beyond the other leases."
        >
          <input type="text" inputMode="numeric" value={keep} placeholder="Inherit" onChange={(e) => setKeep(e.target.value)} />
        </Field>
        {invalid && (
          <p className="mb-1 text-bad" role="alert">
            Keep releases must be a whole number from 0 to 1000, or empty to inherit.
          </p>
        )}
        <Diagnostics error={act.error} />
        <button type="submit" className="primary" disabled={act.busy || invalid}>
          Save settings
        </button>
      </form>
    </Panel>
  );
}

// usePages reads the first page of a deployment list and the pages Load more adds (cursor paging).
function usePages(path) {
  const first = usePoll(() => api(path), null, [path]);
  const [more, setMore] = useState({ items: [], next: undefined }); // next undefined: take the first page's
  const act = useAction();
  const next = more.next === undefined ? first.data?.nextCursor : more.next;
  const loadMore = async () => {
    const page = await act.run(() => api(`${path}?cursor=${encodeURIComponent(next)}`));
    if (page) setMore({ items: [...more.items, ...page.value.items], next: page.value.nextCursor });
  };
  return { first, more, next, act, loadMore };
}

// Board is the deployment timeline of a page: one row per deployment with its result, run, commit,
// artifacts, who approved and how long it took.
function Board({ label, pages }) {
  const { first, more, next, act, loadMore } = pages;
  const rows = [...first.data.items, ...more.items];
  const head = ['Result', 'Run', 'Pipeline', 'Stage and job', 'Requested by', 'Approved by', 'Commit', 'Artifacts', 'Started', { label: 'Duration', num: true }];
  return (
    <>
      <Table label={label} head={head}>
        {rows.map((r) => (
          <tr key={r.id}>
            <td>
              <Status status={r.status} result={r.result} />
            </td>
            <td>
              <a className="font-mono text-[12.5px] font-semibold no-underline hover:underline" href={`/runs/${r.runId}`}>
                {r.buildNumber}
              </a>
              {r.redeployOfRunId && <span className="block text-[12.5px] text-ink-2">Redeploy of run {r.redeployOfRunId}</span>}
              {r.sourceMessage && <span className="block max-w-[40ch] truncate text-[12.5px] text-ink-2">{r.sourceMessage}</span>}
            </td>
            <td>{r.pipeline}</td>
            <td>
              {r.stage}
              <span className="block text-[12.5px] text-ink-2">{r.job}</span>
            </td>
            <td>{r.requestedBy ?? dash}</td>
            <td>{r.approvers?.length ? r.approvers.join(', ') : dash}</td>
            <td>
              {r.sourceSha ? <span className="font-mono text-[12.5px]">{shortSha(r.sourceSha)}</span> : dash}
              {r.sourceBranch && <span className="block text-[12.5px] text-ink-2">{shortBranch(r.sourceBranch)}</span>}
            </td>
            <td className="text-sm">{list(r.artifacts)}</td>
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
}

// Deployments shows the version live per pipeline above the timeline of every deployment job to
// the environment, newest first, 50 at a time (plan R89, ADR 0038). To go back to an earlier
// version, rerun the deploy stage of that version's run.
function Deployments({ id, env }) {
  const current = usePoll(() => api(`/api/environments/${id}/current`), 15000, [id]);
  const pages = usePages(`/api/environments/${id}/deployments`);
  return (
    <>
      <Panel
        title="Current version"
        poll={current}
        empty={(d) => d.items.length === 0}
        emptyText={`Nothing is live in ${env} yet. A pipeline shows here once a run of it has deployed here and passed.`}
      >
        {(d) => (
          <Table label="Current version by pipeline" head={['Pipeline', 'Version', 'Commit', 'Artifacts', 'Approved by', 'Deployed']}>
            {d.items.map((i) => (
              <tr key={i.pipelineId}>
                <th scope="row">{i.pipeline}</th>
                <td>
                  <a className="font-mono text-[12.5px] font-semibold no-underline hover:underline" href={`/runs/${i.live.runId}`}>
                    {i.live.buildNumber}
                  </a>
                  {i.live.isRedeploy && <span className="block text-[12.5px] text-ink-2">Redeploy of {i.live.redeployOfBuildNumber}</span>}
                  {i.mixed && (
                    <a className="block text-[12.5px]" href={`/runs/${i.mixed.runId}`}>
                      Mixed: {i.mixed.count} of {i.mixed.total} targets on {i.mixed.buildNumber}
                    </a>
                  )}
                  {i.undeployed > 0 && (
                    <span className="block text-[12.5px] text-warn">
                      {i.undeployed} {i.undeployed === 1 ? 'target has' : 'targets have'} no successful deployment
                    </span>
                  )}
                </td>
                <td>
                  <span className="font-mono text-[12.5px]">{shortSha(i.live.sourceSha)}</span>
                  <span className="block text-[12.5px] text-ink-2">{shortBranch(i.live.sourceBranch)}</span>
                </td>
                <td className="text-sm">{list(i.artifacts)}</td>
                <td className="text-sm">{list(i.approvers)}</td>
                <td className="text-sm whitespace-nowrap text-ink-2">
                  <Time iso={i.live.finishedAt} />
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      <Panel
        title="Timeline"
        className="mt-6"
        poll={pages.first}
        empty={(d) => d.items.length === 0}
        emptyText={`No deployments yet. A run deploys here when one of its deployment jobs names ${env}.`}
      >
        {() => <Board label="Deployments" pages={pages} />}
      </Panel>
    </>
  );
}

// ResourceHistory lists the deployments that reached one resource, newest first (ADR 0038).
function ResourceHistory({ env, resource, onClose }) {
  const pages = usePages(`/api/environments/${env}/resources/${resource.id}/deployments`);
  return (
    <Dialog size="lg" title={`Deployments to ${resource.name}`} onClose={onClose}>
      <Panel poll={pages.first} empty={(d) => d.items.length === 0} emptyText={`Nothing has been deployed to ${resource.name} yet.`}>
        {() => <Board label={`Deployments to ${resource.name}`} pages={pages} />}
      </Panel>
    </Dialog>
  );
}

function Resources({ id, env, edit, addPool }) {
  const list = usePoll(() => everyPage(`/api/environments/${id}/resources`), 15000, [id]);
  const [tagging, setTagging] = useState(null);
  const [removing, setRemoving] = useState(null);
  const [history, setHistory] = useState(null);
  const [agents, setAgents] = useState(null);
  const [adding, setAdding] = useState(false);
  const toast = useToast();
  const done = (set, text) => (changed) => {
    set(null);
    if (changed) {
      toast(text);
      list.reload();
    }
  };
  const addButton = addPool && (
    <button type="button" className="ml-auto" onClick={() => setAdding(true)}>
      Add pool
    </button>
  );
  return (
    <>
      <Panel
        poll={list}
        actions={addButton}
        empty={(d) => d.items.length === 0}
        emptyText="No resources. An agent joins this environment when it registers with --environment and a registration token that allows it, or a whole pool joins with Add pool."
        emptyAction={<a href="/agents/tokens">Registration tokens</a>}
      >
        {(d) => (
          <Pager items={d.items} pkey="env-resources">
            {(rows) => (
          <Table label="Resources" head={['Name', 'Agent status', 'Enabled', 'Tags', '']}>
            {rows.map((r) => (
              <tr key={r.id}>
                {r.kind === 'pool' ? (
                  <>
                    <td>
                      <span className="inline-flex items-center gap-2">
                        <button type="button" className="text font-semibold no-underline hover:underline" aria-label={`Agents of pool ${r.name}`} onClick={() => setAgents(r)}>
                          {r.name}
                        </button>
                        <span className="rounded-chip bg-tint px-[7px] py-px text-xs font-semibold text-ink-2">Pool</span>
                      </span>
                    </td>
                    <td className="text-sm">{poolAgents(r)}</td>
                    <td>{dash}</td>
                  </>
                ) : (
                  <>
                    <td className="font-semibold">{r.name}</td>
                    <td>
                      <Status status={r.agentStatus} />
                    </td>
                    <td>{r.enabled ? 'Yes' : 'No'}</td>
                  </>
                )}
                <td>{r.tags?.length ? r.tags.join(', ') : dash}</td>
                <td className="text-right">
                  <span className="inline-flex items-center gap-2">
                    <button type="button" className="text" aria-label={`Deployments to ${r.name}`} onClick={() => setHistory(r)}>
                      History
                    </button>
                    {edit && (
                      <>
                        <button type="button" className="text" aria-label={`Edit tags of ${r.name}`} onClick={() => setTagging(r)}>
                          Edit tags
                        </button>
                        <OverflowMenu label={`More actions for ${r.name}`} items={[{ label: 'Remove', danger: true, onSelect: () => setRemoving(r) }]} />
                      </>
                    )}
                  </span>
                </td>
              </tr>
            ))}
          </Table>
            )}
          </Pager>
        )}
      </Panel>
      {history && <ResourceHistory env={id} resource={history} onClose={() => setHistory(null)} />}
      {agents && <PoolAgents env={id} resource={agents} edit={edit} onClose={() => setAgents(null)} />}
      {adding && (
        <AddPool
          env={id}
          resources={list.data?.items ?? []}
          onClose={(added) => {
            setAdding(false);
            if (!added) return;
            toast(`Pool ${added} added to ${env}`);
            list.reload();
          }}
        />
      )}
      {tagging && (
        <EditTags name={tagging.name} tags={tagging.tags} path={`/api/environments/${id}/resources/${tagging.id}`} onClose={done(setTagging, `Tags of ${tagging.name} saved`)} />
      )}
      {removing && (
        <Confirm
          title={`Remove ${removing.name} from ${env}?`}
          label="Remove resource"
          path={`/api/environments/${id}/resources/${removing.id}`}
          text={
            removing.kind === 'pool'
              ? `The pool resource ${removing.name} leaves ${env}, and the tags its agents have here are dropped. Its agents stay in the pool.`
              : `${removing.name} leaves ${env}. The agent stays in its pool, and joins this environment again only when it re-registers with it.`
          }
          onClose={done(setRemoving, `${removing.name} removed from ${env}`)}
        />
      )}
    </>
  );
}

// AddPool makes one of the organization's pools a resource of the environment, so a deployment
// with resourceType: pool reaches its agents (ADR 0067). The server answers 409 when the pool is
// already there or its name clashes with a resource; that message shows in the dialog.
function AddPool({ env, resources, onClose }) {
  const pools = usePoll(() => everyPage('/api/pools'), null);
  const [pool, setPool] = useState('');
  const [tags, setTags] = useState('');
  const act = useAction();
  const choices = poolChoices(pools.data?.items ?? [], resources);
  const submit = async () => {
    const body = { poolId: pool, tags: splitList(tags) };
    if (await act.run(() => api(`/api/environments/${env}/resources`, { method: 'POST', body }))) onClose(choices.find((c) => c.value === pool)?.label ?? 'pool');
  };
  return (
    <Dialog title="Add pool" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Add pool" busy={act.busy} submitDisabled={!pool} error={act.error ?? pools.error}>
      <Select label="Pool" value={pool} onChange={setPool} options={choices} />
      <Field label="Tags" hint="Separate tags with commas. Every agent of the pool carries these tags here.">
        <input value={tags} onChange={(e) => setTags(e.target.value)} />
      </Field>
      <p className="text-sm text-ink-2">Fork runs can no longer use this pool's agents.</p>
    </Dialog>
  );
}

// PoolAgents lists the agents of a pool resource with the tags each carries in this environment,
// on top of the pool resource's own. The tag editor opens beside this dialog, not inside it,
// because a Dialog is a form and forms do not nest.
function PoolAgents({ env, resource, edit, onClose }) {
  const path = `/api/environments/${env}/resources/${resource.id}/agents`;
  const agents = usePoll(() => api(path), null, [path]);
  const [tagging, setTagging] = useState(null);
  const toast = useToast();
  const shared = resource.tags?.length ? resource.tags.join(', ') : 'none';
  return (
    <>
      <Dialog size="lg" title={`Agents of ${resource.name}`} onClose={onClose}>
        <p className="text-sm text-ink-2">Each agent carries the pool resource's tags ({shared}) plus its own tags here.</p>
        <Panel poll={agents} empty={(d) => d.items.length === 0} emptyText={`Pool ${resource.name} has no agents.`}>
          {(d) => (
            <Pager items={d.items} pkey="pool-agents">
              {(rows) => (
            <Table label={`Agents of ${resource.name}`} head={['Name', 'Status', 'Enabled', 'Own tags', ...(edit ? [''] : [])]}>
              {rows.map((a) => (
                <tr key={a.agentId}>
                  <td className="font-semibold">{a.name}</td>
                  <td>
                    <Status status={a.state} />
                  </td>
                  <td>{a.enabled ? 'Yes' : 'No'}</td>
                  <td>{a.tags?.length ? a.tags.join(', ') : dash}</td>
                  {edit && (
                    <td className="text-right">
                      <button type="button" className="text" aria-label={`Edit tags of ${a.name}`} onClick={() => setTagging(a)}>
                        Edit tags
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </Table>
              )}
            </Pager>
          )}
        </Panel>
      </Dialog>
      {tagging && (
        <EditTags
          name={tagging.name}
          tags={tagging.tags}
          path={`${path}/${tagging.agentId}/tags`}
          method="PUT"
          onClose={(changed) => {
            setTagging(null);
            if (!changed) return;
            toast(`Tags of ${tagging.name} saved`);
            agents.reload();
          }}
        />
      )}
    </>
  );
}

// EditTags replaces the tags of a resource (PATCH) or of one agent inside a pool resource (PUT).
function EditTags({ name, tags: initial, path, method = 'PATCH', onClose }) {
  const [tags, setTags] = useState((initial ?? []).join(', '));
  const act = useAction();
  const submit = async () => {
    const body = { tags: splitList(tags) };
    if (await act.run(() => api(path, { method, body }))) onClose(true);
  };
  return (
    <Dialog title={`Tags of ${name}`} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Save tags" busy={act.busy} error={act.error}>
      <Field label="Tags" hint="Separate tags with commas.">
        <input value={tags} onChange={(e) => setTags(e.target.value)} />
      </Field>
    </Dialog>
  );
}
