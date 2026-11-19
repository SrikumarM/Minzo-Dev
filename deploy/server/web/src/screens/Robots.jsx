// SPDX-License-Identifier: Apache-2.0
//
// Robots (plan R33-R39, F2): registration values for autoscaled fleets that never expire and never
// create pools. A new or rotated value lives only in the shown-once dialog's state. Edit changes a
// robot's pools and environments for later registrations; the value stays. A robot's detail lists
// the agents it registered (GET /api/agents?registeredBy=<id>).
import { Fragment, useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { ShownOnce } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Field } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';
import { TargetFields, blankTargets, counted, listed, matches, noMatch, noPool, targetBody, usesText } from './Tokens.jsx';

const WARNING =
  "A robot token never expires: anyone holding it can register agents into its pools until it is revoked or rotated. Keep it in the autoscaler's secret store, not in a VM image.";
const WARN_BOX = 'mb-4 max-w-[72ch] rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn';

export default function Robots({ session }) {
  const list = usePoll(() => everyPage('/api/robots'), 15000);
  const [search, setSearch] = useState('');
  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState(null);
  const [editing, setEditing] = useState(null);
  const [rotating, setRotating] = useState(null);
  const [revoking, setRevoking] = useState(null);
  const toast = useToast();
  const edit = session.can('robots.create');
  const rotate = session.can('robots.rotate');
  const revoke = session.can('robots.revoke');
  const create = session.can('robots.create') && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      Create robot
    </button>
  );
  const rows = (list.data?.items ?? []).filter((r) => matches(r, search));
  const shown = list.data?.items.find((r) => r.id === open); // the polled robot, so its uses and last use stay current
  const more = (r) =>
    [
      edit && { label: 'Edit robot', onSelect: () => setEditing(r) },
      rotate && { label: 'Rotate value', onSelect: () => setRotating(r) },
      revoke && { label: 'Revoke robot', danger: true, onSelect: () => setRevoking(r) },
    ].filter(Boolean);
  return (
    <>
      <PageHeader title="Robots" description="Registration values for autoscaled fleets. A robot never expires and never creates pools." actions={create} />
      <p className={WARN_BOX}>{WARNING}</p>
      <Toolbar searchLabel="Search robots" search={search} onSearch={setSearch} count={list.data && counted(rows.length, 'robot')} />
      <Panel poll={list} empty={(d) => d.items.length === 0} emptyText="No robots. Create one for an autoscaler that registers its VMs." emptyAction={create}>
        {() =>
          rows.length === 0 ? (
            noMatch('No robot matches this search.')
          ) : (
            <Table
              label="Robots"
              head={['Name', 'State', 'Allowed pools', 'Allowed environments', { label: 'Uses', num: true }, 'Last used', 'Expires', ...(edit || rotate || revoke ? [''] : [])]}
            >
              {rows.map((r) => (
                <tr key={r.id}>
                  <td>
                    <button type="button" className="text no-underline hover:underline" onClick={() => setOpen(r.id)}>
                      {r.name}
                    </button>
                  </td>
                  <td>{r.revokedAt ? <Chip lamp="canceled">Revoked</Chip> : <Chip lamp="idle">Active</Chip>}</td>
                  <td>{listed(r.allowedPools)}</td>
                  <td>{listed(r.allowedEnvironments)}</td>
                  <td className="num">{usesText(r)}</td>
                  <td className="text-sm whitespace-nowrap text-ink-2">
                    <Time iso={r.lastUsedAt} />
                  </td>
                  <td className="text-sm whitespace-nowrap text-ink-2">Never expires</td>
                  {(edit || rotate || revoke) && (
                    <td className="w-px text-right">{!r.revokedAt && <OverflowMenu label={`More actions for ${r.name}`} items={more(r)} />}</td>
                  )}
                </tr>
              ))}
            </Table>
          )
        }
      </Panel>
      {creating && (
        <CreateRobot
          onClose={() => {
            setCreating(false);
            list.reload();
          }}
        />
      )}
      {shown && <RobotDetail robot={shown} onClose={() => setOpen(null)} />}
      {editing && (
        <EditRobot
          robot={editing}
          onClose={(done) => {
            setEditing(null);
            if (done) {
              toast('Robot saved');
              list.reload();
            }
          }}
        />
      )}
      {rotating && (
        <RotateRobot
          robot={rotating}
          onClose={() => {
            setRotating(null);
            list.reload();
          }}
        />
      )}
      {revoking && (
        <Confirm
          title={`Revoke robot ${revoking.name}?`}
          label="Revoke robot"
          path={`/api/robots/${revoking.id}/revoke`}
          method="POST"
          text={`No new agent can register with ${revoking.name}, and it cannot be brought back. Agents it already registered keep working.`}
          onClose={(done) => {
            setRevoking(null);
            if (done) {
              toast('Robot revoked');
              list.reload();
            }
          }}
        />
      )}
    </>
  );
}

const shownMessage = `Copy it now: it is shown only once. Register an agent with agenthall-client configure --token and this value. ${WARNING}`;

function CreateRobot({ onClose }) {
  const [form, setForm] = useState(blankTargets);
  const [created, setCreated] = useState(null);
  const [tried, setTried] = useState(false);
  const act = useAction();

  if (created) {
    return <ShownOnce title="Robot created" message={shownMessage} label={`Token for ${created.name}`} value={created.token} onClose={onClose} />;
  }
  const submit = async () => {
    setTried(true);
    if (noPool(form)) return;
    const res = await act.run(() => api('/api/robots', { method: 'POST', body: targetBody(form) }));
    if (res) setCreated(res.value);
  };
  return (
    <Dialog title="Create robot" onClose={onClose} onSubmit={submit} submitLabel="Create robot" busy={act.busy} error={(tried && noPool(form)) || act.error}>
      <p className={WARN_BOX}>{WARNING}</p>
      <Field label="Name" hint="What the robot registers, for example the autoscaler's scale set name.">
        <input required maxLength={100} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      </Field>
      <TargetFields form={form} setForm={setForm} />
    </Dialog>
  );
}

// EditRobot replaces the robot's name, pools, environments, hold and max uses (PUT
// /api/robots/{id}); agents it already registered keep their pool.
function EditRobot({ robot: r, onClose }) {
  const [form, setForm] = useState({
    name: r.name,
    pools: r.allowedPools,
    environments: r.allowedEnvironments,
    startDisabled: r.startDisabled,
    maxUses: r.maxUses == null ? '' : String(r.maxUses),
  });
  const [tried, setTried] = useState(false);
  const act = useAction();
  const submit = async () => {
    setTried(true);
    if (noPool(form)) return;
    if (await act.run(() => api(`/api/robots/${r.id}`, { method: 'PUT', body: targetBody(form) }))) onClose(true);
  };
  return (
    <Dialog title={`Edit robot ${r.name}`} onClose={() => onClose(false)} onSubmit={submit} submitLabel="Save robot" busy={act.busy} error={(tried && noPool(form)) || act.error}>
      <p className="mb-4 max-w-[72ch] text-ink-2">The value stays the same. Changes apply to agents that register from now on; agents it already registered keep their pool.</p>
      <Field label="Name" hint="What the robot registers, for example the autoscaler's scale set name.">
        <input required maxLength={100} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      </Field>
      <TargetFields form={form} setForm={setForm} />
    </Dialog>
  );
}

// RotateRobot confirms by name, then shows the new value once; the old value stops at once (R36).
function RotateRobot({ robot, onClose }) {
  const [rotated, setRotated] = useState(null);
  const act = useAction();
  if (rotated) {
    return <ShownOnce title="Robot value rotated" message={shownMessage} label={`Token for ${rotated.name}`} value={rotated.token} onClose={onClose} />;
  }
  const submit = async () => {
    const res = await act.run(() => api(`/api/robots/${robot.id}/rotate`, { method: 'POST' }));
    if (res) setRotated(res.value);
  };
  return (
    <Dialog size="sm" title={`Rotate robot ${robot.name}?`} onClose={onClose} onSubmit={submit} submitLabel="Rotate value" busy={act.busy} error={act.error} danger>
      <p>{`The current value of ${robot.name} stops working at once; put the new value in the autoscaler's secret store. Agents it already registered keep working.`}</p>
    </Dialog>
  );
}

const KV = 'border-b border-rule px-1.5 py-2.5';

// RobotDetail shows a robot's R38 fields and the agents it registered.
function RobotDetail({ robot: r, onClose }) {
  const agents = usePoll(() => everyPage(`/api/agents?registeredBy=${r.id}`), 15000, [r.id]);
  const facts = [
    ['Allowed pools', listed(r.allowedPools)],
    ['Allowed environments', listed(r.allowedEnvironments)],
    ['Hold until enabled', r.startDisabled ? 'Yes, agents start disabled' : 'No'],
    ['Uses', r.maxUses == null ? `${r.uses}, unlimited` : usesText(r)],
    ['Last used', <Time iso={r.lastUsedAt} />],
    ['Expires', 'Never expires'],
    ['Created by', r.createdBy || <span className="text-ink-2">-</span>],
    ['Created', <Time iso={r.createdAt} />],
    ['Rotated', <Time iso={r.rotatedAt} />],
    ['Revoked', <Time iso={r.revokedAt} />],
  ];
  return (
    <Dialog title={r.name} onClose={onClose}>
      <dl className="grid grid-cols-[160px_minmax(0,1fr)] border-t-2 border-ink max-sm:grid-cols-[120px_minmax(0,1fr)]">
        {facts.map(([k, v]) => (
          <Fragment key={k}>
            <dt className={`${KV} font-semibold text-ink-2`}>{k}</dt>
            <dd className={`${KV} [overflow-wrap:anywhere]`}>{v}</dd>
          </Fragment>
        ))}
      </dl>
      <Panel title="Agents it registered" poll={agents} empty={(d) => d.items.length === 0} emptyText="No agent has registered with this robot yet." className="mt-[34px]">
        {(d) => (
          <Table label="Agents it registered" head={['Name', 'Status', 'Pool', 'Registered']}>
            {d.items.map((a) => (
              <tr key={a.id}>
                <td className="font-semibold">{a.name}</td>
                <td>
                  <Status status={a.status} />
                </td>
                <td>{a.pool}</td>
                <td className="text-sm whitespace-nowrap text-ink-2">
                  <Time iso={a.registeredAt} />
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
    </Dialog>
  );
}
