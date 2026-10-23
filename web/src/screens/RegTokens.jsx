// SPDX-License-Identifier: Apache-2.0
//
// Registration tokens (docs/web-ui.md section 10). Every route needs regtokens.manage in a global
// role. A new token's value lives only in the dialog's state and is gone when the dialog closes.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { splitList } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { ShownOnce } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { everyPage } from '../lib/dashboard.js';

const yes = (b) => (b ? 'Yes' : 'No');
const listed = (l) => (l.length ? l.join(', ') : <span className="muted">-</span>);

export default function RegTokens({ session }) {
  const list = usePoll(() => everyPage('/api/regtokens'), 15000);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState(null);
  const manage = session.can('regtokens.manage');
  const create = manage && (
    <button type="button" onClick={() => setCreating(true)}>
      Create token
    </button>
  );
  const now = Date.now();
  return (
    <>
      <h1>Registration tokens</h1>
      <div className="sheet">
        <Panel
          actions={create}
          poll={list}
          empty={(d) => d.items.length === 0}
          emptyText="No registration tokens. Create one to register an agent."
          emptyAction={create}
        >
          {(d) => (
            <Table
              label="Registration tokens"
              head={['Name', 'Allowed pools', 'Allowed environments', 'Auto-create', 'Hold until enabled', { label: 'Uses', num: true }, 'Expires', 'Revoked', ...(manage ? [''] : [])]}
            >
              {d.items.map((t) => (
                <tr key={t.id}>
                  <td>{t.name}</td>
                  <td>{listed(t.allowedPools)}</td>
                  <td>{listed(t.allowedEnvironments)}</td>
                  <td>{yes(t.autoCreate)}</td>
                  <td>{yes(t.startDisabled)}</td>
                  <td className="num">{t.maxUses == null ? t.uses : `${t.uses} of ${t.maxUses}`}</td>
                  <td>{Date.parse(t.expiresAt) <= now ? <span className="muted">Expired</span> : <Time iso={t.expiresAt} />}</td>
                  <td>
                    <Time iso={t.revokedAt} />
                  </td>
                  {manage && (
                    <td className="actions-cell">
                      {!t.revokedAt && (
                        <button type="button" className="danger" aria-label={`Revoke ${t.name}`} onClick={() => setRevoking(t)}>
                          Revoke
                        </button>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </Table>
          )}
        </Panel>
      </div>
      {creating && (
        <CreateToken
          onClose={() => {
            setCreating(false);
            list.reload();
          }}
        />
      )}
      {revoking && (
        <Confirm
          title="Revoke token"
          label="Revoke token"
          path={`/api/regtokens/${revoking.id}/revoke`}
          method="POST"
          text={`No new agent can register with ${revoking.name}. Agents it already registered keep working.`}
          onClose={(done) => {
            setRevoking(null);
            if (done) list.reload();
          }}
        />
      )}
    </>
  );
}

function CreateToken({ onClose }) {
  const [form, setForm] = useState({ name: '', pools: '', environments: '', autoCreate: false, startDisabled: false, days: '7', maxUses: '' });
  const [created, setCreated] = useState(null);
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });

  if (created) {
    return (
      <ShownOnce
        title="Registration token created"
        message="This token is shown only once. Copy it now: closing this dialog discards it."
        label={`Token for ${created.name}`}
        value={created.token}
        onClose={onClose}
      />
    );
  }
  const submit = async () => {
    const body = {
      name: form.name,
      allowedPools: splitList(form.pools),
      allowedEnvironments: splitList(form.environments),
      autoCreate: form.autoCreate,
      startDisabled: form.startDisabled,
      expiresAt: new Date(Date.now() + Number(form.days) * 86400000).toISOString(),
    };
    if (form.maxUses) body.maxUses = Number(form.maxUses);
    const res = await act.run(() => api('/api/regtokens', { method: 'POST', body }));
    if (res) setCreated(res.value);
  };
  return (
    <Dialog title="Create token" onClose={onClose} onSubmit={submit} submitLabel="Create token" busy={act.busy} error={act.error}>
      <Field label="Name" hint="What the token is for, for example iis-prod-fleet-2026-10.">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <Field label="Allowed pools" hint="Pool names, separated by commas. An agent registers into one of them.">
        <input required value={form.pools} onChange={set('pools')} />
      </Field>
      <Field label="Allowed environments" hint="project/environment entries, separated by commas. Leave empty to join no environment.">
        <input value={form.environments} onChange={set('environments')} />
      </Field>
      <label className="check">
        <input type="checkbox" checked={form.autoCreate} onChange={set('autoCreate')} />
        Auto-create: create a listed pool that does not exist
      </label>
      <label className="check">
        <input type="checkbox" checked={form.startDisabled} onChange={set('startDisabled')} />
        Hold until enabled: agents start disabled until an admin enables them
      </label>
      <Field label="Expires in days" hint="1 to 365.">
        <input type="number" required min={1} max={365} value={form.days} onChange={set('days')} />
      </Field>
      <Field label="Max uses" hint="Leave empty for no limit.">
        <input type="number" min={1} value={form.maxUses} onChange={set('maxUses')} />
      </Field>
    </Dialog>
  );
}
