// SPDX-License-Identifier: Apache-2.0
//
// Tokens (docs/web-ui.md section 10, plan R33-R35, ADR 0056): every registration token, including
// the ones an autoscaler uses, which were the Robots screen until the token merge. A new or rotated
// value lives only in the shown-once dialog's state and is gone when it closes. Extend expiry moves
// an expiry later and keeps the value, so no agent host is told anything (ADR 0025); Rotate value
// replaces it and resets the expiry to 365 days. A token's detail lists the agents it registered
// (GET /api/agents?registeredBy=<id>).
import { Fragment, useState } from 'react';
import { api } from '../lib/api.js';
import { serverNow } from '../lib/clock.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { ShownOnce } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field, LABEL } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { MultiSelect } from '../ui/Select.jsx';
import { Status } from '../ui/Status.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';
import { agentCommand } from '../lib/identity.js';
import { renewExpiry, tokenState } from '../lib/admin.js';

// listed shows names as quiet chips, or a dash for none.
const listed = (l) =>
  l.length ? (
    <span className="inline-flex flex-wrap gap-1">
      {l.map((n) => (
        <span key={n} className="rounded-chip bg-tint px-[7px] py-px text-xs font-semibold whitespace-nowrap text-ink-2">
          {n}
        </span>
      ))}
    </span>
  ) : (
    <span className="text-ink-2">-</span>
  );
// noMatch is a list's empty search, inside the card its panel draws.
const noMatch = (text) => <Empty>{text}</Empty>;
const usesText = (t) => (t.maxUses == null ? t.uses : `${t.uses} of ${t.maxUses}`);
const counted = (n, noun) => `${n} ${noun}${n === 1 ? '' : 's'}`;
const matches = (t, search) => t.name.toLowerCase().includes(search.trim().toLowerCase());

export default function Tokens({ session }) {
  const list = usePoll(() => everyPage('/api/regtokens'), 15000);
  const [search, setSearch] = useState('');
  const [state, setState] = useState('');
  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState(null);
  const [editing, setEditing] = useState(null);
  const [rotating, setRotating] = useState(null);
  const [revoking, setRevoking] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [renewing, setRenewing] = useState(null);
  const toast = useToast();
  const edit = session.can('regtokens.create');
  const rotate = session.can('regtokens.rotate');
  const revoke = session.can('regtokens.revoke');
  const renew = session.can('regtokens.renew');
  const create = session.can('regtokens.create') && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      Create token
    </button>
  );
  const now = serverNow();
  const keep = (t) => {
    if (!state) return true;
    const st = tokenState(t, now);
    return state === SOON ? st.soon : st.label === state;
  };
  const rows = (list.data?.items ?? []).filter((t) => matches(t, search) && keep(t));
  const shown = list.data?.items.find((t) => t.id === open); // the polled token, so its uses and last use stay current
  return (
    <>
      <PageHeader title="Tokens" description={`Registration tokens register agents with ${agentCommand()} configure and expire within 365 days.`} actions={create} />
      <Toolbar searchLabel="Search tokens" search={search} onSearch={setSearch} count={list.data && counted(rows.length, 'token')}>
        <select aria-label="State" value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">All states</option>
          {['Active', SOON, 'Expired', 'Used up', 'Revoked'].map((s) => (
            <option key={s}>{s}</option>
          ))}
        </select>
      </Toolbar>
      <Panel
        poll={list}
        empty={(d) => d.items.length === 0}
        emptyText="No registration tokens. Create one to register an agent."
      >
        {() =>
          rows.length === 0 ? (
            noMatch('No token matches this search.')
          ) : (
            <Pager items={rows} pkey="tokens">
              {(page) => (
            <Table
              label="Registration tokens"
              head={[
                'Name',
                'State',
                'Allowed pools',
                'Allowed environments',
                { label: 'Uses', num: true },
                'Last used',
                'Expires',
                ...(edit || rotate || revoke || renew ? [''] : []),
              ]}
            >
              {page.map((t) => {
                const { lamp, label, renewable, soon } = tokenState(t, now);
                const on = (perm) => session.canOn(perm, undefined, t.createdBy);
                const menu = [
                  on('regtokens.create') && !t.revokedAt && { label: 'Edit token', onSelect: () => setEditing(t) },
                  on('regtokens.renew') && renewable && { label: 'Extend expiry', onSelect: () => setRenewing(t) },
                  on('regtokens.rotate') && !t.revokedAt && { label: 'Rotate value', onSelect: () => setRotating(t) },
                  on('regtokens.revoke') && !t.revokedAt && { label: 'Revoke token', danger: true, onSelect: () => setRevoking(t) },
                  on('regtokens.revoke') && t.revokedAt && { label: 'Delete token', danger: true, onSelect: () => setDeleting(t) },
                ].filter(Boolean);
                const notes = [t.autoCreate && 'Auto-create', t.startDisabled && 'Hold until enabled', t.ownAgentsOnly && 'Only its own agents']
                  .filter(Boolean)
                  .join(', ');
                return (
                  <tr key={t.id}>
                    <td>
                      <button type="button" className="text font-semibold no-underline hover:underline" onClick={() => setOpen(t.id)}>
                        {t.name}
                      </button>
                      {notes && <div className="text-[12.5px] text-ink-2">{notes}</div>}
                    </td>
                    <td className="whitespace-nowrap">
                      <Chip lamp={lamp}>{label}</Chip>
                      {soon && <span className="ml-1.5 text-[12.5px] font-semibold text-warn">{SOON}</span>}
                    </td>
                    <td>{listed(t.allowedPools)}</td>
                    <td>{listed(t.allowedEnvironments)}</td>
                    <td className="num">{usesText(t)}</td>
                    <td className="text-sm whitespace-nowrap text-ink-2">
                      <Time iso={t.lastUsedAt} />
                    </td>
                    <td className="text-sm whitespace-nowrap text-ink-2">
                      <Time iso={t.expiresAt} />
                    </td>
                    {(edit || rotate || revoke || renew) && (
                      <td className="w-px text-right">{menu.length > 0 && <OverflowMenu label={`More actions for ${t.name}`} items={menu} />}</td>
                    )}
                  </tr>
                );
              })}
            </Table>
              )}
            </Pager>
          )
        }
      </Panel>
      {creating && (
        <CreateToken
          onClose={() => {
            setCreating(false);
            list.reload();
          }}
        />
      )}
      {shown && <TokenDetail token={shown} onClose={() => setOpen(null)} />}
      {editing && (
        <EditToken
          token={editing}
          onClose={(done) => {
            setEditing(null);
            if (done) {
              toast('Token saved');
              list.reload();
            }
          }}
        />
      )}
      {rotating && (
        <RotateToken
          token={rotating}
          onClose={() => {
            setRotating(null);
            list.reload();
          }}
        />
      )}
      {renewing && (
        <RenewToken
          token={renewing}
          onClose={() => setRenewing(null)}
          onStale={list.reload}
          onRenewed={(t) => {
            setRenewing(null);
            toast(`${t.name} renewed until ${day(Date.parse(t.expiresAt))}`);
            list.reload();
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete token ${deleting.name}?`}
          label="Delete token"
          path={`/api/regtokens/${deleting.id}`}
          text={`${deleting.name} leaves the token list for good. Its audit entries stay.`}
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast('Token deleted');
              list.reload();
            }
          }}
        />
      )}
      {revoking && (
        <Confirm
          title={`Revoke token ${revoking.name}?`}
          label="Revoke token"
          path={`/api/regtokens/${revoking.id}/revoke`}
          method="POST"
          text={`No new agent can register with ${revoking.name}. Agents it already registered keep working.`}
          onClose={(done) => {
            setRevoking(null);
            if (done) {
              toast('Token revoked');
              list.reload();
            }
          }}
        />
      )}
    </>
  );
}

// The day presets of a renewal: the create form's default is 365 days and its maximum 365; the server
// takes any whole number from 1 to 365.
const PRESETS = [7, 30, 90, 365];
const DEFAULT_DAYS = 30;
const day = (ms) => new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium' }).format(ms);

const SOON = 'Expiring soon';

// RenewToken sets a token's expiry to now plus the chosen days and keeps its value. A preset that
// would not move the expiry later is unavailable, as the server refuses a renewal that shortens
// (ADR 0025); with none left, Renew is disabled and says why. A 409 (a revoke won the race) stays
// in the dialog and refreshes the list through onStale.
function RenewToken({ token, onClose, onRenewed, onStale }) {
  const [now] = useState(Date.now);
  const current = Date.parse(token.expiresAt);
  const extends_ = (d) => Date.parse(renewExpiry(d, now)) > current;
  const open = PRESETS.filter(extends_);
  const [days, setDays] = useState(open.includes(DEFAULT_DAYS) ? DEFAULT_DAYS : (open[0] ?? null));
  const act = useAction();
  const expired = current <= now;
  const used = token.maxUses != null && token.uses >= token.maxUses;
  const submit = async () => {
    const res = await act.run(async () => {
      try {
        return await api(`/api/regtokens/${token.id}/renew`, { method: 'POST', body: { days } });
      } catch (e) {
        if (e.status === 409) onStale();
        throw e;
      }
    });
    if (res) onRenewed(res.value);
  };
  return (
    <Dialog size="sm" title={`Extend the expiry of ${token.name}`} onClose={onClose} onSubmit={submit} submitLabel="Renew" busy={act.busy} submitDisabled={days == null} error={act.error}>
      <p>The token value does not change, so agents and scripts that use it keep working.</p>
      <fieldset className="mb-3.5 min-w-0" disabled={act.busy}>
        <legend className={`${LABEL} mb-2`}>Renew for</legend>
        <div className="flex gap-1 rounded-ctl border border-edge p-[3px]">
          {PRESETS.map((d) => (
            <label
              key={d}
              className="flex min-h-12 min-w-0 flex-1 cursor-pointer flex-col items-center justify-center rounded-chip leading-tight hover:bg-tint has-checked:bg-brand has-checked:text-on-ink has-checked:hover:bg-brand has-disabled:cursor-not-allowed has-disabled:text-ink-2 has-disabled:opacity-50 has-disabled:hover:bg-transparent has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-live max-sm:min-h-14"
            >
              <input type="radio" name="days" className="sr-only" value={d} checked={days === d} disabled={!extends_(d)} onChange={() => setDays(d)} />
              <span className="text-base font-bold tabular-nums">{d}</span>
              <span className="text-xs">days</span>
            </label>
          ))}
        </div>
      </fieldset>
      <dl className="mb-3.5 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
        <dt className="text-ink-2">{expired ? 'Expired on' : 'Expires on'}</dt>
        <dd>{day(current)}</dd>
        <dt className="text-ink-2">Renewed until</dt>
        <dd className="font-semibold">{days == null ? '-' : day(Date.parse(renewExpiry(days, now)))}</dd>
      </dl>
      {open.length < PRESETS.length && (
        <p className="text-sm text-ink-2">
          {open.length === 0
            ? `No preset extends this token: it already expires on ${day(current)}. Create a new token instead.`
            : `A preset that would not extend this token is unavailable: it already expires on ${day(current)}.`}
        </p>
      )}
      {used && <p className="text-sm text-ink-2">{`This token has used all ${token.maxUses} of its registrations. Renewing changes its date only, so it stays used up.`}</p>}
    </Dialog>
  );
}

// TargetFields are the create dialog's pools, environments, hold and max uses (R34). With autoCreate,
// the pools also take a name that is no pool yet (plan Outstanding Questions default).
const HINT = '-mt-2 mb-3.5 text-sm text-ink-2';
const CHECK = 'mb-3.5 flex items-center gap-2';

function TargetFields({ form, setForm, autoCreate = false }) {
  const [fresh, setFresh] = useState('');
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });
  const add = () => {
    const name = fresh.trim();
    if (name && !form.pools.includes(name)) setForm({ ...form, pools: [...form.pools, name] });
    setFresh('');
  };
  return (
    <>
      <MultiSelect
        label="Allowed pools"
        value={form.pools}
        onChange={(pools) => setForm({ ...form, pools })}
        source="/api/pools"
        toOption={(p) => ({ value: p.name, label: p.name })}
      />
      <p className={HINT}>An agent registers into one of these pools. Choose at least one.</p>
      {autoCreate && (
        <div className="flex items-start gap-2 sm:max-w-[360px] [&>label]:flex-1">
          <Field label="New pool" hint="A pool that does not exist yet; the first agent that names it creates it.">
            <input
              maxLength={64}
              value={fresh}
              onChange={(e) => setFresh(e.target.value)}
              onKeyDown={(e) => {
                if (e.key !== 'Enter') return;
                e.preventDefault(); // adding the name must not submit the dialog
                add();
              }}
            />
          </Field>
          <button type="button" className="mt-[23px]" onClick={add}>
            Add pool
          </button>
        </div>
      )}
      <MultiSelect
        label="Allowed environments"
        value={form.environments}
        onChange={(environments) => setForm({ ...form, environments })}
        source="/api/environments"
        toOption={(e) => ({ value: `${e.project}/${e.name}`, label: `${e.project}/${e.name}` })}
      />
      <p className={HINT}>An agent may join these environments as a deployment target. Leave empty for none.</p>
      <label className={CHECK}>
        <input type="checkbox" checked={form.startDisabled} onChange={set('startDisabled')} />
        Hold until enabled: agents start disabled until an admin enables them
      </label>
      <label className={CHECK}>
        <input type="checkbox" checked={form.ownAgentsOnly} onChange={set('ownAgentsOnly')} />
        Only its own agents: this token can re-register an agent name only when it registered that name itself
      </label>
      <Field label="Max uses" hint="Leave empty for unlimited uses.">
        <input type="number" min={1} value={form.maxUses} onChange={set('maxUses')} />
      </Field>
    </>
  );
}

// targetBody turns the shared fields into the create body.
function targetBody(form) {
  const body = {
    name: form.name,
    allowedPools: form.pools,
    allowedEnvironments: form.environments,
    startDisabled: form.startDisabled,
    ownAgentsOnly: form.ownAgentsOnly,
  };
  if (form.maxUses) body.maxUses = Number(form.maxUses);
  return body;
}

const blankTargets = { name: '', pools: [], environments: [], startDisabled: false, ownAgentsOnly: false, maxUses: '' };

const noPool = (form) => (form.pools.length ? null : 'Choose at least one pool.');

function CreateToken({ onClose }) {
  const [form, setForm] = useState({ ...blankTargets, autoCreate: false, days: '365' });
  const [created, setCreated] = useState(null);
  const [tried, setTried] = useState(false);
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });

  if (created) {
    return (
      <ShownOnce
        title="Registration token created"
        message={`Copy it now: it is shown only once. Set MINZO_TOKEN to this value, then run ${agentCommand()} configure.`}
        label={`Token for ${created.name}`}
        value={created.token}
        onClose={onClose}
      />
    );
  }
  const submit = async () => {
    setTried(true);
    if (noPool(form)) return;
    const body = {
      ...targetBody(form),
      autoCreate: form.autoCreate,
      // a minute under, so 365 days is not past the server's limit by the time it reads this
      expiresAt: new Date(serverNow() + Number(form.days) * 86400000 - 60000).toISOString(),
    };
    const res = await act.run(() => api('/api/regtokens', { method: 'POST', body }));
    if (res) setCreated(res.value);
  };
  return (
    <Dialog title="Create token" onClose={onClose} onSubmit={submit} submitLabel="Create token" busy={act.busy} error={(tried && noPool(form)) || act.error}>
      <Field label="Name" hint="What the token is for, for example iis-prod-fleet-2026-10.">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <label className={CHECK}>
        <input type="checkbox" checked={form.autoCreate} onChange={set('autoCreate')} />
        Auto-create: an agent may name a pool that does not exist, and it is created
      </label>
      <TargetFields form={form} setForm={setForm} autoCreate={form.autoCreate} />
      <Field label="Expires in days" hint="1 to 365.">
        <input type="number" required min={1} max={365} value={form.days} onChange={set('days')} />
      </Field>
    </Dialog>
  );
}

// EditToken replaces the token's name, pools, environments, hold, own-agents-only and max uses (PUT
// /api/regtokens/{id}); agents it already registered keep their pool. The expiry is not here: it
// moves only through Extend expiry, and the server refuses a body that carries one.
function EditToken({ token: t, onClose }) {
  const [form, setForm] = useState({
    name: t.name,
    pools: t.allowedPools,
    environments: t.allowedEnvironments,
    startDisabled: t.startDisabled,
    ownAgentsOnly: t.ownAgentsOnly,
    maxUses: t.maxUses == null ? '' : String(t.maxUses),
  });
  const [tried, setTried] = useState(false);
  const act = useAction();
  const submit = async () => {
    setTried(true);
    if (noPool(form)) return;
    if (await act.run(() => api(`/api/regtokens/${t.id}`, { method: 'PUT', body: targetBody(form) }))) onClose(true);
  };
  return (
    <Dialog
      title={`Edit token ${t.name}`}
      onClose={() => onClose(false)}
      onSubmit={submit}
      submitLabel="Save token"
      busy={act.busy}
      error={(tried && noPool(form)) || act.error}
    >
      <p className="mb-4 max-w-[72ch] text-ink-2">
        The value and the expiry stay the same. Changes apply to agents that register from now on; agents it already registered keep their pool.
      </p>
      <Field label="Name" hint="What the token is for, for example iis-prod-fleet-2026-10.">
        <input required maxLength={100} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
      </Field>
      <TargetFields form={form} setForm={setForm} />
    </Dialog>
  );
}

// RotateToken confirms by name, then shows the new value once; the old value stops at once and the
// expiry is reset to 365 days (ADR 0056).
function RotateToken({ token, onClose }) {
  const [rotated, setRotated] = useState(null);
  const act = useAction();
  if (rotated) {
    return (
      <ShownOnce
        title="Token value rotated"
        message={`Copy it now: it is shown only once. Set MINZO_TOKEN to this value, then run ${agentCommand()} configure. It expires on ${day(Date.parse(rotated.expiresAt))}.`}
        label={`Token for ${rotated.name}`}
        value={rotated.token}
        onClose={onClose}
      />
    );
  }
  const submit = async () => {
    const res = await act.run(() => api(`/api/regtokens/${token.id}/rotate`, { method: 'POST' }));
    if (res) setRotated(res.value);
  };
  return (
    <Dialog size="sm" title={`Rotate the value of ${token.name}?`} onClose={onClose} onSubmit={submit} submitLabel="Rotate value" busy={act.busy} error={act.error} danger>
      <p>
        {`The current value of ${token.name} stops working at once; put the new value wherever the old one is kept. The new value expires in 365 days. Agents it already registered keep working.`}
      </p>
    </Dialog>
  );
}

const KV = 'border-b border-rule px-1.5 py-2.5';

// TokenDetail shows a token's R38 fields and the agents it registered.
function TokenDetail({ token: t, onClose }) {
  const agents = usePoll(() => everyPage(`/api/agents?registeredBy=${t.id}`), 15000, [t.id]);
  const facts = [
    ['Allowed pools', listed(t.allowedPools)],
    ['Allowed environments', listed(t.allowedEnvironments)],
    ['Auto-create pools', t.autoCreate ? 'Yes, a listed pool is created on first use' : 'No'],
    ['Hold until enabled', t.startDisabled ? 'Yes, agents start disabled' : 'No'],
    ['Only its own agents', t.ownAgentsOnly ? 'Yes, it re-registers only the names it registered' : 'No'],
    ['Uses', t.maxUses == null ? `${t.uses}, unlimited` : usesText(t)],
    ['Last used', <Time iso={t.lastUsedAt} />],
    ['Expires', <Time iso={t.expiresAt} />],
    ['Created by', t.createdBy || <span className="text-ink-2">-</span>],
    ['Created', <Time iso={t.createdAt} />],
    ['Rotated', <Time iso={t.rotatedAt} />],
    ['Revoked', <Time iso={t.revokedAt} />],
  ];
  return (
    <Dialog title={t.name} onClose={onClose}>
      <dl className="grid grid-cols-[160px_minmax(0,1fr)] border-t border-rule max-sm:grid-cols-[120px_minmax(0,1fr)]">
        {facts.map(([k, v]) => (
          <Fragment key={k}>
            <dt className={`${KV} font-semibold text-ink-2`}>{k}</dt>
            <dd className={`${KV} [overflow-wrap:anywhere]`}>{v}</dd>
          </Fragment>
        ))}
      </dl>
      <Panel title="Agents it registered" poll={agents} empty={(d) => d.items.length === 0} emptyText="No agent has registered with this token yet." className="mt-[34px]">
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
