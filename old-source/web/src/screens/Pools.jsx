// SPDX-License-Identifier: Apache-2.0
//
// Pools (docs/web-ui.md section 9): the pools and how many agents each holds, and New pool. A pool
// opens its agents on the Agents tab (R6). Global: reading needs pools.view in a global role, so a
// user with only project roles sees the server's 403 in the panel (KTD5).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { Icon } from '../ui/Icon.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { LinkTabs } from '../ui/Tabs.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';
import { NAME_HINT } from '../lib/names.js';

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
  const toast = useToast();
  const newPool = session.can('pools.create') && (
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
        emptyAction={newPool}
      >
        {(d) => (
          <Table label="Pools" head={['Name', 'Agents', '']}>
            {d.items.map((p) => (
              <tr key={p.id}>
                <td>
                  <div className="font-semibold">{p.name}</div>
                  {p.description && <div className={SUB}>{p.description}</div>}
                </td>
                <td>
                  <Counts agents={p.agents} />
                </td>
                <td className="w-px text-right whitespace-nowrap">
                  <a className="font-semibold" href={`/agents?pool=${encodeURIComponent(p.name)}`} aria-label={`Show agents of ${p.name}`}>
                    Show agents
                  </a>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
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
