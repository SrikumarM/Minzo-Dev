// SPDX-License-Identifier: Apache-2.0
//
// Tokens (docs/web-ui.md section 10, plan R33-R35): registration tokens that expire within 365
// days. A new token's value lives only in the shown-once dialog's state and is gone when it closes.
// Renew moves an expiry later and keeps the value, so no agent host is told anything (ADR 0025).
// TargetFields and usesText are shared with Robots.jsx, whose create dialog picks the same targets.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { ShownOnce } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field, LABEL } from '../ui/Field.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { MultiSelect } from '../ui/Select.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';
import { everyPage } from '../lib/dashboard.js';
import { renewExpiry, tokenState } from '../lib/admin.js';

// listed shows names as quiet chips, or a dash for none.
export const listed = (l) =>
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
// noMatch is a list's empty search, under the board's rule.
export const noMatch = (text) => (
  <div className="border-t-2 border-ink">
    <Empty>{text}</Empty>
  </div>
);
export const usesText = (t) => (t.maxUses == null ? t.uses : `${t.uses} of ${t.maxUses}`);
export const counted = (n, noun) => `${n} ${noun}${n === 1 ? '' : 's'}`;
export const matches = (t, search) => t.name.toLowerCase().includes(search.trim().toLowerCase());

export default function Tokens({ session }) {
  const list = usePoll(() => everyPage('/api/regtokens'), 15000);
  const [search, setSearch] = useState('');
  const [state, setState] = useState('');
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState(null);
  const [renewing, setRenewing] = useState(null);
  const toast = useToast();
  const revoke = session.can('regtokens.revoke');
  const renew = session.can('regtokens.renew');
  const create = session.can('regtokens.create') && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      Create token
    </button>
  );
  const now = Date.now();
  const rows = (list.data?.items ?? []).filter((t) => matches(t, search) && (!state || tokenState(t, now).label === state));
  return (
    <>
      <PageHeader title="Tokens" description="Registration tokens register agents with agenthall-client configure --token and expire within 365 days." actions={create} />
      <Toolbar searchLabel="Search tokens" search={search} onSearch={setSearch} count={list.data && counted(rows.length, 'token')}>
        <select aria-label="State" value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">All states</option>
          {['Active', 'Expired', 'Used up', 'Revoked'].map((s) => (
            <option key={s}>{s}</option>
          ))}
        </select>
      </Toolbar>
      <Panel
        poll={list}
        empty={(d) => d.items.length === 0}
        emptyText="No registration tokens. Create one to register an agent."
        emptyAction={create}
      >
        {() =>
          rows.length === 0 ? (
            noMatch('No token matches this search.')
          ) : (
            <Table
              label="Registration tokens"
              head={['Name', 'State', 'Allowed pools', 'Allowed environments', { label: 'Uses', num: true }, 'Expires', ...(revoke || renew ? [''] : [])]}
            >
              {rows.map((t) => {
                const { lamp, label, renewable } = tokenState(t, now);
                const menu = [
                  renew && renewable && { label: 'Renew token', onSelect: () => setRenewing(t) },
                  revoke && !t.revokedAt && { label: 'Revoke token', danger: true, onSelect: () => setRevoking(t) },
                ].filter(Boolean);
                const notes = [t.autoCreate && 'Auto-create', t.startDisabled && 'Hold until enabled'].filter(Boolean).join(', ');
                return (
                  <tr key={t.id}>
                    <td>
                      <div className="font-semibold">{t.name}</div>
                      {notes && <div className="text-[12.5px] text-ink-2">{notes}</div>}
                    </td>
                    <td>
                      <Chip lamp={lamp}>{label}</Chip>
                    </td>
                    <td>{listed(t.allowedPools)}</td>
                    <td>{listed(t.allowedEnvironments)}</td>
                    <td className="num">{usesText(t)}</td>
                    <td className="text-sm whitespace-nowrap text-ink-2">
                      <Time iso={t.expiresAt} />
                    </td>
                    {(revoke || renew) && (
                      <td className="w-px text-right">{menu.length > 0 && <OverflowMenu label={`More actions for ${t.name}`} items={menu} />}</td>
                    )}
                  </tr>
                );
              })}
            </Table>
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

// The day presets of a renewal: the create form's default is 7 days and its maximum 365; the server
// takes any whole number from 1 to 365.
const PRESETS = [7, 30, 90, 365];
const DEFAULT_DAYS = 30;
const day = (ms) => new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium' }).format(ms);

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
    <Dialog size="sm" title={`Renew token ${token.name}`} onClose={onClose} onSubmit={submit} submitLabel="Renew" busy={act.busy} submitDisabled={days == null} error={act.error}>
      <p>The token value does not change, so agents and scripts that use it keep working.</p>
      <fieldset className="mb-3.5 min-w-0" disabled={act.busy}>
        <legend className={`${LABEL} mb-2`}>Renew for</legend>
        <div className="flex gap-1 rounded-ctl border border-edge p-[3px]">
          {PRESETS.map((d) => (
            <label
              key={d}
              className="flex min-h-12 min-w-0 flex-1 cursor-pointer flex-col items-center justify-center rounded-chip leading-tight hover:bg-tint has-checked:bg-ink has-checked:text-on-ink has-checked:hover:bg-ink has-disabled:cursor-not-allowed has-disabled:text-ink-2 has-disabled:opacity-50 has-disabled:hover:bg-transparent has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-live max-sm:min-h-14"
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

export function TargetFields({ form, setForm, autoCreate = false }) {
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
      <Field label="Max uses" hint="Leave empty for unlimited uses.">
        <input type="number" min={1} value={form.maxUses} onChange={set('maxUses')} />
      </Field>
    </>
  );
}

// targetBody turns the shared fields into the create body.
export function targetBody(form) {
  const body = { name: form.name, allowedPools: form.pools, allowedEnvironments: form.environments, startDisabled: form.startDisabled };
  if (form.maxUses) body.maxUses = Number(form.maxUses);
  return body;
}

export const blankTargets = { name: '', pools: [], environments: [], startDisabled: false, maxUses: '' };

export const noPool = (form) => (form.pools.length ? null : 'Choose at least one pool.');

function CreateToken({ onClose }) {
  const [form, setForm] = useState({ ...blankTargets, autoCreate: false, days: '7' });
  const [created, setCreated] = useState(null);
  const [tried, setTried] = useState(false);
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });

  if (created) {
    return (
      <ShownOnce
        title="Registration token created"
        message="Copy it now: it is shown only once. Register an agent with agenthall-client configure --token and this value."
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
      expiresAt: new Date(Date.now() + Number(form.days) * 86400000).toISOString(),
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
