// SPDX-License-Identifier: Apache-2.0
//
// Pools and agents (docs/web-ui.md section 9). Global: reading needs pools.view and agents.view in
// a global role, so a user with only project roles sees the server's 403 in each panel (KTD5).
// An agent's name opens its capabilities in a side sheet; enable, disable and delete sit in the
// row's overflow menu (R6).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { capabilitiesText, parseCapabilities } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { SideSheet } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';
import { NAME_HINT } from './Environments.jsx';
import { everyPage } from '../lib/dashboard.js';
import './agents.css';

const STATUSES = ['idle', 'busy', 'offline', 'disabled'];
const total = (a) => a.idle + a.busy + a.offline + a.disabled;

export default function Agents({ session, query: address }) {
  const pools = usePoll(() => everyPage('/api/pools'), 15000);
  const [filter, setFilter] = useState({ pool: address?.get('pool') || '', status: '' });
  const [search, setSearch] = useState('');
  const query = new URLSearchParams(Object.entries(filter).filter(([, v]) => v)).toString();
  const agents = usePoll(() => everyPage(`/api/agents?${query}`), 15000, [query]);
  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [failed, setFailed] = useState(null);
  const toast = useToast();
  const edit = session.can('agents.edit');
  const remove = session.can('agents.delete');
  const newPool = session.can('pools.create') && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      New pool
    </button>
  );
  const changed = () => {
    agents.reload();
    pools.reload();
  };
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
      edit && { label: a.enabled ? 'Disable agent' : 'Enable agent', onSelect: () => toggle(a) },
      remove && { label: 'Delete agent', danger: true, onSelect: () => setDeleting(a) },
    ].filter(Boolean);
  const term = search.trim().toLowerCase();
  const rows = (agents.data?.items ?? []).filter((a) => `${a.name} ${a.hostname}`.toLowerCase().includes(term));
  const poolOptions = [{ value: '', label: 'All pools' }, ...(pools.data?.items ?? []).map((p) => ({ value: p.name, label: p.name }))];
  const filtered = Boolean(filter.pool || filter.status || term);
  return (
    <>
      <PageHeader title="Pools and agents" description="A job runs on an idle agent of the pool its pipeline names." actions={newPool} />
      <div className="agents-lists">
        <Panel
          title="Pools"
          count={pools.data?.items.length}
          poll={pools}
          empty={(d) => d.items.length === 0}
          emptyText="No pools. Create one, or let a registration token with auto-create make it."
          emptyAction={newPool}
        >
          {(d) => (
            <Table label="Pools" head={['Name', 'Description', ...['Agents', 'Idle', 'Busy', 'Offline', 'Disabled'].map((label) => ({ label, num: true })), '']}>
              {d.items.map((p) => (
                <tr key={p.id}>
                  <td>{p.name}</td>
                  <td>{p.description || <span className="muted">-</span>}</td>
                  <td className="num">{total(p.agents)}</td>
                  {STATUSES.map((s) => (
                    <td key={s} className="num">
                      {p.agents[s]}
                    </td>
                  ))}
                  <td className="actions-cell">
                    <button type="button" className="text" aria-label={`Show agents of ${p.name}`} onClick={() => setFilter({ ...filter, pool: p.name })}>
                      Show agents
                    </button>
                  </td>
                </tr>
              ))}
            </Table>
          )}
        </Panel>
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
                <div className="agents-pool">
                  <Select label="Pool" hideLabel value={filter.pool} onChange={(pool) => setFilter({ ...filter, pool })} options={poolOptions} />
                </div>
                <select aria-label="Status" value={filter.status} onChange={(e) => setFilter({ ...filter, status: e.target.value })}>
                  <option value="">All statuses</option>
                  {STATUSES.map((s) => (
                    <option key={s} value={s}>
                      {s[0].toUpperCase() + s.slice(1)}
                    </option>
                  ))}
                </select>
              </Toolbar>
              <Diagnostics error={failed} />
              {rows.length === 0 && <Empty>No agents match this search and these filters.</Empty>}
              {rows.length > 0 && (
                <Table label="Agents" head={['Name', 'Status', 'Pool', 'Hostname', 'OS and architecture', 'Version', 'Last heartbeat', 'Environments', ...(edit || remove ? [''] : [])]}>
                  {rows.map((a) => (
                    <tr key={a.id}>
                      <td>
                        <button type="button" className="text" onClick={() => setOpen(a)}>
                          {a.name}
                        </button>
                      </td>
                      <td>
                        <Status status={a.status} />
                      </td>
                      <td>{a.pool}</td>
                      <td>{a.hostname || <span className="muted">-</span>}</td>
                      <td>{`${a.os} ${a.arch}`}</td>
                      <td>{a.version}</td>
                      <td>
                        <Time iso={a.lastHeartbeatAt} />
                      </td>
                      <td>
                        {a.environments.length === 0 && <span className="muted">-</span>}
                        {a.environments.map((m) => (
                          <div key={`${m.project}/${m.environment}`}>
                            {`${m.project}/${m.environment}`}
                            {m.tags.length > 0 && <span className="muted">{` (${m.tags.join(', ')})`}</span>}
                          </div>
                        ))}
                      </td>
                      {(edit || remove) && (
                        <td className="actions-cell">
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
      </div>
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

function NewPool({ onClose }) {
  const [form, setForm] = useState({ name: '', description: '' });
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/pools', { method: 'POST', body: form }))) onClose(form.name);
  };
  return (
    <SideSheet title="New pool" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Create pool" busy={act.busy} error={act.error}>
      <Field label="Name" hint={`${NAME_HINT} A pool cannot be renamed.`}>
        <input required maxLength={64} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      </Field>
      <Field label="Description">
        <input maxLength={500} value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />
      </Field>
    </SideSheet>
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
    <SideSheet title={agent.name} onClose={onClose} onSubmit={edit ? save : undefined} submitLabel="Save capabilities" busy={act.busy} error={act.error}>
      <p className="agent-status">
        <Status status={agent.status} />
        <span className="muted">
          {agent.pool}, {agent.hostname || 'no hostname'}, registered <Time iso={agent.registeredAt} />
        </span>
      </p>
      <h3>System capabilities</h3>
      <CapsTable label="System capabilities" map={agent.capabilities} />
      <h3>User capabilities</h3>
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
    </SideSheet>
  );
}

function CapsTable({ label, map }) {
  const entries = Object.entries(map ?? {});
  if (entries.length === 0) return <p className="muted">None.</p>;
  return (
    <Table label={label} head={['Name', 'Value']}>
      {entries.map(([k, v]) => (
        <tr key={k}>
          <td>{k}</td>
          <td className="wrap">{v}</td>
        </tr>
      ))}
    </Table>
  );
}
