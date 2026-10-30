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
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { H3, Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';
import { AgentTabs, STATUSES } from './Pools.jsx';

const STATUS_TABS = [{ id: '', label: 'All' }, ...STATUSES.map((s) => ({ id: s, label: s[0].toUpperCase() + s.slice(1) }))];
const SUB = 'text-[12.5px] text-ink-2';

export default function Agents({ session, query: address }) {
  // the pool filter lists the pools only for a caller who may read them
  const pools = usePoll(() => (session.can('pools.view') ? everyPage('/api/pools') : null), 15000);
  const [filter, setFilter] = useState({ pool: address?.get('pool') || '', status: '' });
  const [search, setSearch] = useState('');
  const query = new URLSearchParams(Object.entries(filter).filter(([, v]) => v)).toString();
  const polled = usePoll(() => everyPage(`/api/agents?${query}`), 15000, [query]);
  // A filter change restarts the poll with no data, which would swap the panel's body, filters
  // included, for "Loading" and drop keyboard focus; the previous list stays until the new one lands.
  const last = useRef(undefined);
  if (polled.data) last.current = polled.data;
  const agents = { ...polled, data: polled.data ?? (polled.error ? undefined : last.current) };
  const [open, setOpen] = useState(null);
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
  const more = (a) =>
    [
      canUpdate && a.updateAvailable && { label: 'Update agent', onSelect: async () => {
        setFailed(null);
        try {
          await api(`/api/agents/${a.id}/update`, { method: 'POST' });
          toast(`Update requested for ${a.name}`);
        } catch (e) { setFailed(e); }
        changed();
      } },
      edit && { label: a.enabled ? 'Disable agent' : 'Enable agent', onSelect: () => toggle(a) },
      remove && { label: 'Delete agent', danger: true, onSelect: () => setDeleting(a) },
    ].filter(Boolean);
  const term = search.trim().toLowerCase();
  const rows = (agents.data?.items ?? []).filter((a) => `${a.name} ${a.hostname}`.toLowerCase().includes(term));
  const poolOptions = [{ value: '', label: 'All pools' }, ...(pools.data?.items ?? []).map((p) => ({ value: p.name, label: p.name }))];
  const filtered = Boolean(filter.pool || filter.status || term);
  return (
    <>
      <PageHeader title="Pools and agents" description="A job runs on an idle agent of the pool its pipeline names." />
      <AgentTabs session={session} current="agents" />
      <Panel
        title="Agents"
        count={agents.data && rows.length}
        poll={agents}
        empty={(d) => !filtered && d.items.length === 0}
        emptyText="No agents. An agent appears here when it registers with a token or a robot."
        emptyAction={<a href="/admin/regtokens">Tokens</a>}
      >
        {() => (
          <>
            <Toolbar searchLabel="Search agents" search={search} onSearch={setSearch}>
              <div className="flex-[0_1_200px] max-sm:flex-[1_1_160px] [&>div]:mb-0">
                <Select label="Pool" hideLabel value={filter.pool} onChange={(pool) => setFilter({ ...filter, pool })} options={poolOptions} />
              </div>
            </Toolbar>
            <Tabs label="Status" tabs={STATUS_TABS} value={filter.status} onChange={(status) => setFilter({ ...filter, status })} />
            <Diagnostics error={failed} />
            {rows.length === 0 && (
              <div className="border-t-2 border-ink">
                <Empty>No agents match this search and these filters.</Empty>
              </div>
            )}
            {rows.length > 0 && (
              <Table label="Agents" head={['Name', 'Status', 'Pool', 'Version', 'Update', 'Last heartbeat', 'Environments', ...(edit || remove || canUpdate ? [''] : [])]}>
                {rows.map((a) => (
                  <tr key={a.id}>
                    <td className="whitespace-nowrap">
                      <button type="button" className="text no-underline hover:underline" onClick={() => setOpen(a)}>
                        {a.name}
                      </button>
                      <div className={SUB}>{[a.hostname, `${a.os} ${a.arch}`].filter(Boolean).join(', ')}</div>
                    </td>
                    <td>
                      <Status status={a.status} />
                    </td>
                    <td className="font-mono text-[12.5px]">{a.pool}</td>
                    <td className="font-mono text-[12.5px]">{a.version}</td>
                    <td className="text-sm">
                      {a.updateStatus ? <span className={a.updateStatus === 'failed' ? 'font-semibold text-bad' : 'text-ink-2'}>{{ pending: 'Pending', updating: 'Updating', done: 'Updated', failed: 'Failed' }[a.updateStatus] ?? a.updateStatus}</span> : a.updateAvailable ? <span className="text-ink-2">Available</span> : <span className="text-ink-2">Current</span>}
                      {a.updateError && <div className="max-w-64 text-xs text-bad">{a.updateError}</div>}
                    </td>
                    <td className="text-sm whitespace-nowrap text-ink-2">
                      <Time iso={a.lastHeartbeatAt} />
                    </td>
                    <td className="text-sm">
                      {a.environments.length === 0 && <span className="text-ink-2">-</span>}
                      {a.environments.map((m) => (
                        <div key={`${m.project}/${m.environment}`} className="whitespace-nowrap">
                          {`${m.project}/${m.environment}`}
                          {m.tags.length > 0 && <span className="text-ink-2">{` (${m.tags.join(', ')})`}</span>}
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
          </>
        )}
      </Panel>
      {open && <AgentDetail agent={open} edit={edit} onSaved={changed} onClose={() => setOpen(null)} />}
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

// AgentDetail shows the capabilities and, with agents.edit, saves the user capabilities.
function AgentDetail({ agent, edit, onSaved, onClose }) {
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
  return (
    <Dialog title={agent.name} onClose={onClose} onSubmit={edit ? save : undefined} submitLabel="Save capabilities" busy={act.busy} error={act.error}>
      <p className="mb-5 flex flex-wrap items-center gap-x-[22px] gap-y-1.5 text-sm text-ink-2">
        <Status status={agent.status} />
        <span>
          Pool <b className="font-semibold text-ink">{agent.pool}</b>
        </span>
        <span>{agent.hostname || 'no hostname'}</span>
        <span>
          Registered <Time iso={agent.registeredAt} />
        </span>
      </p>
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
    </Dialog>
  );
}

function CapsTable({ label, map }) {
  const entries = Object.entries(map ?? {});
  if (entries.length === 0) return <p className="border-t-2 border-ink py-2.5 text-ink-2">None.</p>;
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
