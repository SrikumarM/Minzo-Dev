// SPDX-License-Identifier: Apache-2.0
//
// Pools (docs/web-ui.md section 9): the pools and how many agents each holds, New pool, and Settings
// and Delete in each pool's menu. A pool opens its agents on the Agents tab (R6). Global: reading needs pools.view in a global role, so a
// user with only project roles sees the server's 403 in the panel (KTD5).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll, useSession } from '../hooks.js';
import { Confirm } from '../ui/Confirm.jsx';
import { CopyButton } from '../ui/Copy.jsx';
import { CheckingDelete, DangerDelete } from '../ui/DangerDelete.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { Icon } from '../ui/Icon.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { LinkTabs, Tabs } from '../ui/Tabs.jsx';
import { useToast } from '../ui/Toast.jsx';
import { newestFirst } from '../lib/agentVersions.js';
import { everyPage } from '../lib/dashboard.js';
import { NAME_HINT } from '../lib/names.js';
import { poolDeletionBlocker, poolDeletionItems, poolInUse } from '../lib/pipelines.js';
import { JobsTable } from './AgentJobs.jsx';
import { Applicability, AppliesTo } from './Templates.jsx';

export const STATUSES = ['idle', 'busy', 'offline', 'disabled'];
const SUB = 'text-[12.5px] text-ink-2';

export function AgentTabs({ session, current }) {
  const tabs = [
    session.can('agents.view') && { id: 'agents', label: 'Agents', href: '/agents' },
    session.can('pools.view') && { id: 'pools', label: 'Pools', href: '/pools' },
  ].filter(Boolean);
  return tabs.length > 0 && <LinkTabs label="Pools and agents" tabs={tabs} value={current} />;
}

// Counts is a pool's agents by status as lamps with bold numbers ("3 idle"), skipping zeros.
function Counts({ agents: c }) {
  const shown = STATUSES.filter((s) => c[s]);
  if (shown.length === 0) return <span className="text-ink-2">No agents</span>;
  return (
    <span className="inline-flex flex-wrap gap-x-3.5 gap-y-1 text-sm">
      {shown.map((s) => (
        <span key={s} className="inline-flex items-center gap-1.5 whitespace-nowrap">
          <Icon name={s} size={14} />
          <span>
            <b className="font-bold tabular-nums">{c[s]}</b> {s}
          </span>
        </span>
      ))}
    </span>
  );
}

export default function Pools({ session }) {
  const pools = usePoll(() => everyPage('/api/pools'), 15000);
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState(null);
  const [updating, setUpdating] = useState(null);
  const [editing, setEditing] = useState(null);
  const [open, setOpen] = useState(null);
  const toast = useToast();
  const canDelete = session.can('pools.delete');
  const canEdit = session.can('pools.create');
  const canUpdate = session.can('agents.update');
  // the agents list and a pool's jobs (GET /api/pools/{id}/jobs) need agents.view, not pools.view
  const viewAgents = session.can('agents.view');
  const newPool = canEdit && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      New pool
    </button>
  );
  return (
    <>
      <PageHeader title="Pools and agents" description="A job runs on an idle agent of the pool its pipeline names." actions={newPool} />
      <AgentTabs session={session} current="pools" />
      <Panel
        title="Pools"
        count={pools.data?.items.length}
        poll={pools}
        empty={(d) => d.items.length === 0}
        emptyText="No pools. Create one, or let a registration token with auto-create make it."
      >
        {(d) => (
          <Pager items={d.items} pkey="pools">
            {(rows) => (
          <Table label="Pools" head={['Name', 'Agents', 'Projects', '']}>
            {rows.map((p) => (
              <tr key={p.id}>
                <td>
                  <span className="inline-flex items-center gap-1.5">
                    <button type="button" className="text font-semibold no-underline hover:underline" onClick={() => setOpen(p)}>
                      {p.name}
                    </button>
                    <CopyButton text={p.name} label={`Copy pool name ${p.name}`} icon />
                  </span>
                  {p.description && <div className={SUB}>{p.description}</div>}
                </td>
                <td>
                  <Counts agents={p.agents} />
                </td>
                <td>
                  <AppliesTo l={p} />
                </td>
                <td className="w-px text-right whitespace-nowrap">
                  {viewAgents && (
                    <a className="font-semibold" href={`/agents?pool=${encodeURIComponent(p.name)}`} aria-label={`Show agents of ${p.name}`}>
                      Show agents
                    </a>
                  )}
                  {(canDelete || canUpdate || canEdit) && (
                    <span className="ml-2 inline-block align-middle">
                      <OverflowMenu label={`More actions for pool ${p.name}`} items={[
                        canEdit && { label: 'Settings', onSelect: () => setEditing(p) },
                        canUpdate && { label: 'Update all agents', onSelect: () => setUpdating(p) },
                        canDelete && { label: 'Delete', danger: true, onSelect: () => setRemoving(p) },
                      ].filter(Boolean)} />
                    </span>
                  )}
                </td>
              </tr>
            ))}
          </Table>
            )}
          </Pager>
        )}
      </Panel>
      {open && <PoolDetail pool={open} jobs={viewAgents} onClose={() => setOpen(null)} />}
      {removing && (
        <DeletePool
          pool={removing}
          onClose={(done) => {
            setRemoving(null);
            if (!done) return;
            toast(`Pool ${removing.name} deleted`);
            pools.reload();
          }}
        />
      )}
      {editing && (
        <PoolSettings
          pool={editing}
          projects={session.projects}
          onClose={(done) => {
            setEditing(null);
            if (!done) return;
            toast(`Settings of pool ${editing.name} saved`);
            pools.reload();
          }}
        />
      )}
      {updating && (
        <UpdateAll
          pool={updating}
          onClose={(n) => {
            setUpdating(null);
            if (n == null) return;
            toast(`Update requested for ${n} ${n === 1 ? 'agent' : 'agents'} in ${updating.name}`);
            pools.reload();
          }}
        />
      )}
      {creating && (
        <NewPool
          onClose={(name) => {
            setCreating(false);
            if (!name) return;
            toast(`Pool ${name} created`);
            pools.reload();
          }}
        />
      )}
    </>
  );
}

// PoolDetail is the pool's dialog: Info (description, agents by status, the projects it serves and
// what its agents may run) and Jobs, the jobs queued for the pool and run by its agents, newest
// first, with the agent that took each (only with jobs, for a holder of agents.view).
function PoolDetail({ pool, jobs, onClose }) {
  const [tab, setTab] = useState('info');
  return (
    <Dialog title={pool.name} size="lg" onClose={onClose}>
      <Tabs label="Pool details" tabs={[{ id: 'info', label: 'Info' }, ...(jobs ? [{ id: 'jobs', label: 'Jobs' }] : [])]} value={tab} onChange={setTab} />
      {tab === 'jobs' ? (
        <JobsTable path={`/api/pools/${pool.id}/jobs`} pool />
      ) : (
        <>
          <p className="mb-3">{pool.description || <span className="text-ink-2">No description.</span>}</p>
          <Counts agents={pool.agents} />
          <p className="mt-3">
            Projects that can use it: <AppliesTo l={pool} />
          </p>
          <p className="mt-3">
            {pool.allowPlainJobs
              ? 'Agents that belong to an environment also run normal jobs.'
              : 'Agents that belong to an environment run only the jobs of stages that deploy to it.'}
          </p>
        </>
      )}
    </Dialog>
  );
}

// DeletePool reads what refers to the pool first. A pool with no agent, no live registration token
// naming it and no queued or running job gets the plain confirmation, which names the tokens that
// go with it; one in use gets the danger dialog that lists what goes and asks for the name. Queued
// or running jobs block either, and so does a permission at All scope the delete needs
// (agents.delete, regtokens.revoke). A preview that fails shows its error.
function DeletePool({ pool, onClose }) {
  const session = useSession();
  const path = `/api/pools/${pool.id}`;
  const preview = usePoll(() => api(`${path}/delete-preview`), undefined, [path]);
  if (preview.loading) return <CheckingDelete title={`Delete pool ${pool.name}?`} label="Delete pool" onClose={onClose} />;
  const u = preview.data;
  if (!u) {
    return (
      <Dialog size="sm" title={`Delete pool ${pool.name}?`} onClose={() => onClose(false)} error={preview.error}>
        <p>What the delete would remove could not be read.</p>
      </Dialog>
    );
  }
  const inUse = poolInUse(u);
  const blocker = poolDeletionBlocker(u, (perm) => session.scope(perm));
  if (!inUse && !blocker) {
    const also = u.deletedTokens.map((t) => `registration token ${t}`);
    return (
      <Confirm
        title={`Delete pool ${pool.name}?`}
        label="Delete pool"
        path={path}
        text={`The pool ${pool.name} goes${also.length ? `, with ${also.join(', ')}, whose only pool it is` : ''}. Pipelines that name it fail their jobs with "pool '${pool.name}' does not exist".`}
        onClose={onClose}
      />
    );
  }
  return (
    <DangerDelete
      title={inUse ? `Delete pool ${pool.name} and its agents` : `Delete pool ${pool.name}?`}
      name={inUse ? pool.name : undefined}
      items={poolDeletionItems(u, pool.name)}
      blocker={blocker}
      path={path}
      label={inUse ? 'Delete pool and agents' : 'Delete pool'}
      onClose={onClose}
    />
  );
}

function NewPool({ onClose }) {
  const [form, setForm] = useState({ name: '', description: '' });
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/pools', { method: 'POST', body: form }))) onClose(form.name);
  };
  return (
    <Dialog title="New pool" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Create pool" busy={act.busy} error={act.error}>
      <Field label="Name" hint={`${NAME_HINT} A pool cannot be renamed.`}>
        <input required maxLength={64} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      </Field>
      <Field label="Description">
        <input maxLength={500} value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />
      </Field>
    </Dialog>
  );
}

// PoolSettings changes the projects the pool serves (ADR 0075) and what its agents may run (ADR 0074).
function PoolSettings({ pool, projects, onClose }) {
  const [form, setForm] = useState({ allowPlainJobs: pool.allowPlainJobs, allProjects: pool.allProjects, projects: pool.projects });
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api(`/api/pools/${pool.id}`, { method: 'PATCH', body: form }))) onClose(true);
  };
  return (
    <Dialog title={`Settings of pool ${pool.name}`} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Save" busy={act.busy} error={act.error}>
      <Applicability
        value={form}
        onChange={setForm}
        projects={projects}
        legend="Projects that can use it"
        hint={
          form.projects.length
            ? 'A job of any other project fails when it starts, and one already waiting for this pool fails too. Running jobs go on.'
            : 'No project is chosen, so no pipeline can use this pool: its waiting jobs fail, and running jobs go on.'
        }
      />
      <label className={CHECK}>
        <input type="checkbox" checked={form.allowPlainJobs} onChange={(e) => setForm({ ...form, allowPlainJobs: e.target.checked })} />
        Allow normal jobs on agents that belong to an environment
      </label>
      <p className="text-sm text-ink-2">
        Such an agent runs only the jobs of stages that deploy to its environment, so the approvals and checks come first.
        Turn this on only for a pool that builds and deployments share: a build then reaches the machine without them.
      </p>
    </Dialog>
  );
}

// UpdateAll asks before it tells every agent of the pool to update; an agent restarts when it
// does. A named version also rolls the pool back, and then every agent not already running it is
// asked, not only the ones that are behind (ADR 0058).
function UpdateAll({ pool, onClose }) {
  const act = useAction();
  const versions = usePoll(() => api('/api/agent-versions'), 0);
  const choices = newestFirst(versions.data?.items).filter((v) => v.files.some((f) => f.kind === 'binary'));
  const [version, setVersion] = useState('');
  // an untouched Select shows what the server then installs: its default version, else the newest
  const chosen = version || (choices.find((v) => v.default) ?? choices[0])?.version || '';
  const submit = async () => {
    const body = version ? { version } : undefined;
    const r = await act.run(() => api(`/api/pools/${pool.id}/agents/update`, { method: 'POST', body }));
    if (r) onClose(r.value?.agents ?? 0);
  };
  return (
    <Dialog
      size="sm"
      title={choices.length > 1 ? `Update or roll back all agents in ${pool.name}?` : `Update all agents in ${pool.name}?`}
      onClose={() => onClose(null)}
      onSubmit={submit}
      submitLabel="Update agents"
      busy={act.busy}
      error={act.error}
    >
      <p>
        {version
          ? `Every agent of the pool ${pool.name} that is not already running ${version} is asked to install it, including the ones running something newer.`
          : `Every agent of the pool ${pool.name} that runs an older version is asked to update to the version this server installs by default.`}
      </p>
      {choices.length > 1 && (
        <Field label="Version" hint="The version this server installs by default is chosen. An older one rolls the pool back.">
          <select value={chosen} onChange={(e) => setVersion(e.target.value)}>
            {choices.map((v) => (
              <option key={v.version} value={v.version}>
                {v.version}
                {v.failed > 0 ? ` - ${v.failed} agents failed on it` : ''}
              </option>
            ))}
          </select>
        </Field>
      )}
    </Dialog>
  );
}
