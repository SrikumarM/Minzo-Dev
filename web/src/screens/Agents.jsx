// SPDX-License-Identifier: Apache-2.0
//
// Pools and agents (docs/web-ui.md section 9). Global: reading needs *.read in a global role, so a
// user with only project roles sees the server's 403 in each panel (KTD5).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { capabilitiesText, parseCapabilities } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { NAME_HINT } from './Environments.jsx';
import { everyPage } from '../lib/dashboard.js';

const STATUSES = ['idle', 'busy', 'offline', 'disabled'];
const total = (a) => a.idle + a.busy + a.offline + a.disabled;

export default function Agents({ session, query: address }) {
  const pools = usePoll(() => everyPage('/api/pools'), 15000);
  const [filter, setFilter] = useState({ pool: address?.get('pool') || '', status: '' });
  const query = new URLSearchParams({ ...Object.fromEntries(Object.entries(filter).filter(([, v]) => v)) }).toString();
  const agents = usePoll(() => everyPage(`/api/agents?${query}`), 15000, [query]);
  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState(null);
  const manageAgents = session.can('agents.manage');
  const newPool = session.can('pools.manage') && (
    <button type="button" onClick={() => setCreating(true)}>
      New pool
    </button>
  );
  const filters = (
    <div className="filters">
      <select aria-label="Pool" value={filter.pool} onChange={(e) => setFilter({ ...filter, pool: e.target.value })}>
        <option value="">All pools</option>
        {pools.data?.items.map((p) => (
          <option key={p.id}>{p.name}</option>
        ))}
      </select>
      <select aria-label="Status" value={filter.status} onChange={(e) => setFilter({ ...filter, status: e.target.value })}>
        <option value="">All statuses</option>
        {STATUSES.map((s) => (
          <option key={s} value={s}>
            {s[0].toUpperCase() + s.slice(1)}
          </option>
        ))}
      </select>
    </div>
  );
  const filtered = filter.pool || filter.status;
  return (
    <>
      <h1>Pools and agents</h1>
      <div className="sheet">
        <Panel
          title="Pools"
          actions={newPool}
          poll={pools}
          empty={(d) => d.items.length === 0}
          emptyText="No pools. Create one, or let a registration token with auto-create make it."
          emptyAction={newPool}
        >
          {(d) => (
            <Table
              label="Pools"
              head={['Name', 'Description', ...['Agents', 'Idle', 'Busy', 'Offline', 'Disabled'].map((label) => ({ label, num: true }))]}
            >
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
                </tr>
              ))}
            </Table>
          )}
        </Panel>
        <Panel
          title="Agents"
          actions={filters}
          poll={agents}
          empty={(d) => d.items.length === 0}
          emptyText={filtered ? 'No agents match these filters.' : 'No agents. An agent appears here when it registers with a registration token.'}
          emptyAction={!filtered && <a href="/admin/regtokens">Registration tokens</a>}
        >
          {(d) => (
            <Table label="Agents" head={['Name', 'Pool', 'Hostname', 'OS and architecture', 'Version', 'Status', 'Last heartbeat', 'Environments']}>
              {d.items.map((a) => (
                <tr key={a.id}>
                  <td>
                    <button type="button" className="text" onClick={() => setOpen(a)}>
                      {a.name}
                    </button>
                  </td>
                  <td>{a.pool}</td>
                  <td>{a.hostname}</td>
                  <td>{`${a.os} ${a.arch}`}</td>
                  <td>{a.version}</td>
                  <td>
                    <Status status={a.status} />
                  </td>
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
                </tr>
              ))}
            </Table>
          )}
        </Panel>
      </div>
      {creating && (
        <NewPool
          onClose={(done) => {
            setCreating(false);
            if (done) pools.reload();
          }}
        />
      )}
      {open && (
        <AgentDetail
          agent={open}
          manage={manageAgents}
          onChanged={() => {
            agents.reload();
            pools.reload();
          }}
          onClose={() => setOpen(null)}
        />
      )}
    </>
  );
}

function NewPool({ onClose }) {
  const [form, setForm] = useState({ name: '', description: '' });
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api('/api/pools', { method: 'POST', body: form }))) onClose(true);
  };
  return (
    <Dialog title="New pool" onClose={() => onClose(false)} onSubmit={submit} submitLabel="Create pool" busy={act.busy} error={act.error}>
      <Field label="Name" hint={`${NAME_HINT} A pool cannot be renamed.`}>
        <input required maxLength={64} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      </Field>
      <Field label="Description">
        <input maxLength={500} value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />
      </Field>
    </Dialog>
  );
}

// AgentDetail shows the capabilities and, with agents.manage, enable or disable, user capabilities and delete.
function AgentDetail({ agent: first, manage, onChanged, onClose }) {
  const [agent, setAgent] = useState(first);
  const [caps, setCaps] = useState(capabilitiesText(first.userCapabilities));
  const [capsError, setCapsError] = useState(null);
  const [deleting, setDeleting] = useState(false);
  const [saved, setSaved] = useState('');
  const act = useAction();
  const patch = async (body, what) => {
    setSaved('');
    const res = await act.run(() => api(`/api/agents/${agent.id}`, { method: 'PATCH', body }));
    if (!res) return;
    setAgent(res.value);
    setSaved(what);
    onChanged();
  };
  const saveCaps = () => {
    const { map, error } = parseCapabilities(caps);
    setCapsError(error);
    if (!error) patch({ userCapabilities: map }, 'User capabilities saved.');
  };
  if (deleting) {
    return (
      <Confirm
        title="Delete agent"
        label="Delete agent"
        path={`/api/agents/${agent.id}`}
        text={`Deleting ${agent.name} also removes its environment resources and stops its secret working at once. A job it runs now fails. To bring it back, register it again.`}
        onClose={(done) => {
          if (!done) return setDeleting(false);
          onChanged();
          onClose();
        }}
      />
    );
  }
  return (
    <Dialog title={agent.name} onClose={onClose}>
      <p className="agent-status">
        <Status status={agent.status} />
        <span className="muted">
          {agent.pool}, {agent.hostname}, registered <Time iso={agent.registeredAt} />
        </span>
      </p>
      <h3>System capabilities</h3>
      <CapsTable label="System capabilities" map={agent.capabilities} />
      <h3>User capabilities</h3>
      {manage ? (
        <>
          <Field label="User capabilities" hint="One name=value per line. Each replaces a reported capability with the same name.">
            <textarea rows={3} value={caps} onChange={(e) => setCaps(e.target.value)} />
          </Field>
          <Diagnostics error={capsError} />
          <div className="actions">
            <button type="button" disabled={act.busy} onClick={saveCaps}>
              Save capabilities
            </button>
            <button type="button" disabled={act.busy} onClick={() => patch({ enabled: !agent.enabled }, agent.enabled ? 'Agent disabled.' : 'Agent enabled.')}>
              {agent.enabled ? 'Disable agent' : 'Enable agent'}
            </button>
            <button type="button" className="danger" onClick={() => setDeleting(true)}>
              Delete agent
            </button>
          </div>
          <Diagnostics error={act.error} />
          <p role="status">{saved}</p>
        </>
      ) : (
        <CapsTable label="User capabilities" map={agent.userCapabilities} />
      )}
    </Dialog>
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
