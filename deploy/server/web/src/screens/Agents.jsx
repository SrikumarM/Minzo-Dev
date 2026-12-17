// SPDX-License-Identifier: Apache-2.0
//
// Agents (docs/web-ui.md section 9), the default tab of Pools and agents. Global: reading needs
// agents.view in a global role, so a user with only project roles sees the server's 403 in the
// panel (KTD5). /agents?pool=<name> opens it filtered to a pool. An agent's name opens its
// capabilities in a dialog; enable, disable and delete sit in the row's overflow menu (R6).
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { capabilitiesText, parseCapabilities } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { agentsEvery, updateBusy, updateChip } from '../lib/agentUpdate.js';
import { compareVersions, newestFirst } from '../lib/agentVersions.js';
import { Chip } from '../ui/Chip.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { H3, Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';
import { JobsTable } from './AgentJobs.jsx';
import { AgentTabs, STATUSES } from './Pools.jsx';

const STATUS_TABS = [{ id: '', label: 'All' }, ...STATUSES.map((s) => ({ id: s, label: s[0].toUpperCase() + s.slice(1) }))];
const SUB = 'text-[12.5px] text-ink-2';

// ipOf is the address an agent reports; one older than that reports none.
const ipOf = (a) => a.capabilities?.['Agent.IPAddress'] ?? '';

export default function Agents({ session, query: address }) {
  // the pool filter lists the pools only for a caller who may read them
  const pools = usePoll(() => (session.can('pools.view') ? everyPage('/api/pools') : null), 15000);
  const [filter, setFilter] = useState({ pool: address?.get('pool') || '', status: '' });
  const [search, setSearch] = useState('');
  const query = new URLSearchParams(Object.entries(filter).filter(([, v]) => v)).toString();
  const last = useRef(undefined); // the last list read
  const polled = usePoll(async (signal) => (last.current = await everyPage(`/api/agents?${query}`, signal)), agentsEvery(last.current?.items), [query]);
  // A filter change restarts the poll with no data, which would swap the panel's body, filters
  // included, for "Loading" and drop keyboard focus; the previous list stays until the new one lands.
  const agents = { ...polled, data: polled.data ?? (polled.error ? undefined : last.current) };
  const [open, setOpen] = useState(null); // the id of the agent whose dialog is open
  const [updating, setUpdating] = useState(null); // the agent the update dialog asks about
  const [deleting, setDeleting] = useState(null);
  const [failed, setFailed] = useState(null);
  const toast = useToast();
  const edit = session.can('agents.edit');
  const canUpdate = session.can('agents.update');
  const remove = session.can('agents.delete');
  const changed = () => agents.reload();
  const toggle = async (a) => {
    setFailed(null);
    try {
      await api(`/api/agents/${a.id}`, { method: 'PATCH', body: { enabled: !a.enabled } });
      toast(a.enabled ? `Agent ${a.name} disabled` : `Agent ${a.name} enabled`);
    } catch (e) {
      setFailed(e); // errors stay beside the list, not in a toast (docs/web-ui.md section 19)
    }
    changed();
  };
  // requestUpdate asks one agent to update; the list's Update button and its menu call it.
  const requestUpdate = async (a) => {
    setFailed(null);
    try {
      await api(`/api/agents/${a.id}/update`, { method: 'POST' });
      toast(`Update requested for ${a.name}`);
    } catch (e) {
      setFailed(e);
    }
    changed();
  };
  const more = (a) =>
    [
      canUpdate && a.updateAvailable && { label: 'Update agent', onSelect: () => requestUpdate(a) },
      edit && { label: a.enabled ? 'Disable agent' : 'Enable agent', onSelect: () => toggle(a) },
      remove && { label: 'Delete agent', danger: true, onSelect: () => setDeleting(a) },
    ].filter(Boolean);
  const term = search.trim().toLowerCase();
  const rows = (agents.data?.items ?? []).filter((a) => `${a.name} ${a.hostname} ${ipOf(a)}`.toLowerCase().includes(term));
  const poolOptions = [{ value: '', label: 'All pools' }, ...(pools.data?.items ?? []).map((p) => ({ value: p.name, label: p.name }))];
  const filtered = Boolean(filter.pool || filter.status || term);
  return (
    <>
      <PageHeader title="Pools and agents" description="A job runs on an idle agent of the pool its pipeline names." />
      <AgentTabs session={session} current="agents" />
      {/* The search, pool and status controls stay even with no agents, so the filters read the same
          whether a pool has agents or not; the inline empty below says which case it is. */}
      <Panel title="Agents" count={agents.data && rows.length} poll={agents}>
        {() => (
          <>
            <Toolbar searchLabel="Search agents" search={search} onSearch={setSearch}>
              <div className="flex-[0_1_200px] max-sm:flex-[1_1_160px] [&>div]:mb-0">
                <Select label="Pool" hideLabel value={filter.pool} onChange={(pool) => setFilter({ ...filter, pool })} options={poolOptions} />
              </div>
            </Toolbar>
            <Tabs label="Status" tabs={STATUS_TABS} value={filter.status} onChange={(status) => setFilter({ ...filter, status })} />
            <Diagnostics error={failed} />
            {rows.length === 0 &&
              (filtered ? (
                <Empty>No agents match this search and these filters.</Empty>
              ) : (
                <Empty action={<a href="/agents/tokens">Tokens</a>}>No agents. An agent appears here when it registers with a registration token.</Empty>
              ))}
            {rows.length > 0 && (
              <Pager items={rows} pkey="agents">
                {(page) => (
              <Table label="Agents" head={['Name', 'Status', 'Pool', 'Version', 'Update', 'Last heartbeat', 'Environments', ...(edit || remove || canUpdate ? [''] : [])]}>
                {page.map((a) => (
                  <tr key={a.id}>
                    <td className="whitespace-nowrap">
                      <button type="button" className="text no-underline hover:underline" onClick={() => setOpen(a.id)}>
                        {a.name}
                      </button>
                      <div className={SUB}>{[a.hostname, ipOf(a), `${a.os} ${a.arch}`].filter(Boolean).join(', ')}</div>
                    </td>
                    <td>
                      <Status status={a.status} />
                    </td>
                    <td className="font-mono text-[12.5px]">{a.pool}</td>
                    <td className="font-mono text-[12.5px]">{a.version}</td>
                    <td className="text-sm">
                      {(({ lamp, label }) => (lamp ? <Chip lamp={lamp}>{label}</Chip> : <span className="text-ink-2">{label}</span>))(updateChip(a))}
                      {canUpdate && a.updateAvailable && !updateBusy(a) && (
                        <button type="button" className="ml-2 min-h-7 px-2 text-xs" aria-label={`Update ${a.name}`} onClick={() => requestUpdate(a)}>
                          Update
                        </button>
                      )}
                      {a.updateError && <div className="mt-1 max-w-64 text-xs text-bad">{a.updateError}</div>}
                    </td>
                    <td className="text-sm whitespace-nowrap text-ink-2">
                      <Time iso={a.lastHeartbeatAt} />
                    </td>
                    <td className="text-sm">
                      {a.environments.length === 0 && <span className="text-ink-2">-</span>}
                      {a.environments.map((m) => (
                        <div key={`${m.project}/${m.environment}/${m.pool ?? ''}`} className="whitespace-nowrap">
                          {`${m.project}/${m.environment}`}
                          {m.tags.length > 0 && <span className="text-ink-2">{` (${m.tags.join(', ')})`}</span>}
                          {m.pool && <span className="text-ink-2">{` via pool ${m.pool}`}</span>}
                        </div>
                      ))}
                    </td>
                    {(edit || remove || canUpdate) && (
                      <td className="w-px text-right">
                        <OverflowMenu label={`More actions for ${a.name}`} items={more(a)} />
                      </td>
                    )}
                  </tr>
                ))}
              </Table>
                )}
              </Pager>
            )}
          </>
        )}
      </Panel>
      {open && agents.data?.items.some((a) => a.id === open) && (
        <AgentDetail agent={agents.data.items.find((a) => a.id === open)} edit={edit} canUpdate={canUpdate} onUpdate={setUpdating} onSaved={changed} onClose={() => setOpen(null)} />
      )}
      {updating && (
        <UpdateAgent
          agent={updating}
          onClose={(done) => {
            setUpdating(null);
            if (!done) return;
            toast(`Update requested for ${updating.name}`);
            changed();
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete agent ${deleting.name}?`}
          label="Delete agent"
          path={`/api/agents/${deleting.id}`}
          text={`Deleting ${deleting.name} also removes its environment resources and stops its secret working at once. A job it runs now fails. To bring it back, register it again.`}
          onClose={(done) => {
            setDeleting(null);
            if (!done) return;
            toast(`Agent ${deleting.name} deleted`);
            changed();
          }}
        />
      )}
    </>
  );
}

// AgentDetail is the agent's dialog. Info holds the capabilities and, with agents.edit, saves the
// user capabilities; Jobs lists the jobs the agent ran or runs. The header carries the version and,
// with agents.update, the agent's own update: "Update agent" when a newer version is published,
// "Update pending..." while one is asked for, the last error when it failed, else "Current".
function AgentDetail({ agent, edit, canUpdate, onUpdate, onSaved, onClose }) {
  const [tab, setTab] = useState('info');
  const [caps, setCaps] = useState(capabilitiesText(agent.userCapabilities));
  const [capsError, setCapsError] = useState(null);
  const act = useAction();
  const toast = useToast();
  const save = async () => {
    const { map, error } = parseCapabilities(caps);
    setCapsError(error);
    if (error || !(await act.run(() => api(`/api/agents/${agent.id}`, { method: 'PATCH', body: { userCapabilities: map } })))) return;
    toast('User capabilities saved');
    onSaved();
    onClose();
  };
  const pending = updateBusy(agent);
  const failedUpdate = agent.updateStatus === 'failed';
  const button = canUpdate && agent.updateAvailable && !pending && (
    <button type="button" className="min-h-7 px-2 text-xs" onClick={() => onUpdate(agent)}>
      Update agent
    </button>
  );
  return (
    <Dialog title={agent.name} size="lg" onClose={onClose} onSubmit={edit && tab === 'info' ? save : undefined} submitLabel="Save capabilities" busy={act.busy} error={act.error}>
      <p className="mb-5 flex flex-wrap items-center gap-x-[22px] gap-y-1.5 text-sm text-ink-2">
        <Status status={agent.status} />
        <span>
          Pool <b className="font-semibold text-ink">{agent.pool}</b>
        </span>
        <span>{[agent.hostname || 'no hostname', ipOf(agent)].filter(Boolean).join(', ')}</span>
        <span>
          Registered <Time iso={agent.registeredAt} />
        </span>
        <span data-testid="agent-version" className="inline-flex flex-wrap items-center gap-x-2.5 gap-y-1">
          <span>
            Version <b className="font-mono font-semibold text-ink">{agent.version}</b>
          </span>
          {pending && <span>Update pending...</span>}
          {failedUpdate && <span className="text-bad">{agent.updateError || 'The last update failed'}</span>}
          {!pending && !failedUpdate && !agent.updateAvailable && <span>Current</span>}
          {button}
        </span>
      </p>
      <Tabs label="Agent details" tabs={[{ id: 'info', label: 'Info' }, { id: 'jobs', label: 'Jobs' }]} value={tab} onChange={setTab} />
      {tab === 'jobs' ? (
        <JobsTable path={`/api/agents/${agent.id}/jobs`} />
      ) : (
        <>
          <h3 className={H3}>System capabilities</h3>
          <CapsTable label="System capabilities" map={agent.capabilities} />
          <h3 className={`${H3} mt-6`}>User capabilities</h3>
          {edit ? (
            <>
              <Field label="User capabilities" hint="One name=value per line. Each replaces a reported capability with the same name.">
                <textarea rows={4} value={caps} onChange={(e) => setCaps(e.target.value)} />
              </Field>
              <Diagnostics error={capsError} />
            </>
          ) : (
            <CapsTable label="User capabilities" map={agent.userCapabilities} />
          )}
        </>
      )}
    </Dialog>
  );
}

// UpdateAgent asks before it tells one agent to update; the agent restarts when it does. With
// uploaded versions to choose from it is also how an agent is rolled back, so the version is a
// Select defaulting to the newest and the dialog says which direction it is going (ADR 0058).
function UpdateAgent({ agent, onClose }) {
  const act = useAction();
  const versions = usePoll(() => api('/api/agent-versions'), 0);
  // Only versions with a binary for this agent's platform.
  const choices = newestFirst(versions.data?.items).filter((v) =>
    v.files.some((f) => f.kind === 'binary' && f.os === agent.os.toLowerCase() && f.arch === arch(agent.arch)),
  );
  const [version, setVersion] = useState('');
  // an untouched Select shows what the server then installs: its default version, else the newest
  const chosen = version || (choices.find((v) => v.default) ?? choices[0])?.version || '';
  const back = chosen && compareVersions(chosen, agent.version) < 0;
  const submit = async () => {
    const body = version ? { version } : undefined;
    if (await act.run(() => api(`/api/agents/${agent.id}/update`, { method: 'POST', body }))) onClose(true);
  };
  return (
    <Dialog
      size="sm"
      title={choices.length > 1 ? `Update or roll back agent ${agent.name}?` : `Update agent ${agent.name}?`}
      onClose={() => onClose(false)}
      onSubmit={submit}
      submitLabel={back ? 'Roll back agent' : 'Update agent'}
      busy={act.busy}
      error={act.error}
    >
      <p>
        {agent.name} runs {agent.version}. It restarts when it installs the version it is given, and runs no job until then.
      </p>
      {choices.length > 1 && (
        <Field label="Version" hint="The version this server installs by default is chosen. An older one rolls the agent back.">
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
      {back && <p className="text-ink-2">This is older than {agent.version}, so the agent is rolled back.</p>}
    </Dialog>
  );
}

// arch maps what an agent reports to the architecture an uploaded file names.
const arch = (a) => (String(a).toLowerCase() === 'x64' ? 'amd64' : String(a).toLowerCase());

function CapsTable({ label, map }) {
  const entries = Object.entries(map ?? {});
  if (entries.length === 0) return <p className="border-t border-rule py-2.5 text-ink-2">None.</p>;
  return (
    <Table label={label} head={['Name', 'Value']}>
      {entries.map(([k, v]) => (
        <tr key={k}>
          <td className="font-mono text-[12.5px]">{k}</td>
          <td className="font-mono text-[12.5px] break-all">{v}</td>
        </tr>
      ))}
    </Table>
  );
}
