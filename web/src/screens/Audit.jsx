// SPDX-License-Identifier: Apache-2.0
//
// Audit log (docs/web-ui.md section 15): the chain state and Verify in the header (plan R48), then
// the events newest first, filtered by the server, except an action area (approval.*) and the
// search box, which the SPA applies to the pages loaded so far. /admin/audit?row=<id> opens the
// list at that row, the chain's first broken row.
import { Fragment, useState } from 'react';
import { api } from '../lib/api.js';
import { auditAction, auditRows, rowCursor } from '../lib/admin.js';
import { everyPage } from '../lib/dashboard.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { SideSheet } from '../ui/Dialog.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';

const EMPTY = { actor: '', action: '', targetType: '', targetId: '', since: '', until: '' };
const MORE = ['action', 'targetType', 'targetId', 'since', 'until']; // the filters in the sheet

// query builds the server filters; datetime-local values are the browser's zone, sent as UTC.
function query(f, row) {
  const q = new URLSearchParams({ limit: '100' });
  const { action } = auditAction(f.action);
  for (const [k, v] of Object.entries({ actor: f.actor, action, targetType: f.targetType.trim(), targetId: f.targetId.trim() })) if (v) q.set(k, v);
  if (f.since) q.set('since', new Date(f.since).toISOString());
  if (f.until) q.set('until', new Date(f.until).toISOString());
  if (row) q.set('cursor', rowCursor(row));
  return q.toString();
}

function Target({ e }) {
  if (e.targetType === 'run')
    return (
      <a className="font-semibold" href={`/runs/${e.targetId}`}>
        Run {e.targetId}
      </a>
    );
  return `${e.targetType} ${e.targetId}`;
}

const n = (v) => v.toLocaleString('en');

// Chain is the R48 line: verified with the count and head, broken with a link to the first broken
// row, or not yet checked; and the rows the sealer has not reached yet.
function Chain({ chain }) {
  if (chain.error) return <span className="text-bad">{chain.error.message}</span>;
  const c = chain.data;
  if (!c) return 'Loading the chain state';
  return (
    <span data-testid="audit-chain" className="leading-7">
      {c.state === 'verified' && (
        <>
          <Chip lamp="succeeded">Verified</Chip> {n(c.count)} sealed rows
          {c.head && (
            <>
              , head {n(c.head.seq)} <span className="font-mono text-[12.5px] text-ink">{c.head.hash.slice(0, 12)}</span> sealed <Time iso={c.head.at} />
            </>
          )}
          . Checked <Time iso={c.checkedAt} />.
        </>
      )}
      {c.state === 'broken' && (
        <>
          <Chip lamp="failed">Broken</Chip> {c.break.kind[0].toUpperCase() + c.break.kind.slice(1)}
          {c.break.seq != null && ` at sequence ${n(c.break.seq)}`}.{' '}
          {c.break.rowId != null && <a href={`/admin/audit?row=${c.break.rowId}`}>Show the first broken row</a>} Checked <Time iso={c.checkedAt} />.
        </>
      )}
      {c.state === 'unchecked' && (
        <>
          <Chip lamp="unknown">Not yet checked</Chip> No verify has run on this chain yet.
        </>
      )}
      {c.unsealed > 0 && (
        <>
          {' '}
          {n(c.unsealed)} newer {c.unsealed === 1 ? 'row waits' : 'rows wait'} for the sealer, the oldest from <Time iso={c.oldestUnsealedAt} />.
        </>
      )}
    </span>
  );
}

export default function Audit({ session, query: params }) {
  const row = Number(params.get('row')) || null;
  const [applied, setApplied] = useState(EMPTY);
  const [filtering, setFiltering] = useState(false);
  const [search, setSearch] = useState('');
  const qs = query(applied, row);
  const { area } = auditAction(applied.action);
  const first = usePoll(() => api(`/api/audit?${qs}`), 15000, [qs]);
  const chain = usePoll(() => api('/api/audit/chain'), 15000);
  const actors = usePoll(() => (session.can('users.view') ? everyPage('/api/users') : null), null);
  const [more, setMore] = useState({ qs: '', pages: [], cursor: null });
  const [shown, setShown] = useState(null);
  const act = useAction();
  const verify = useAction();
  const toast = useToast();
  const extra = more.qs === qs ? more : { pages: [], cursor: null };
  const next = extra.pages.length ? extra.cursor : first.data?.nextCursor;
  const q = search.trim().toLowerCase();
  const rows = (d) =>
    auditRows([d.items, ...extra.pages], area).filter((e) => !q || [e.action, e.actor ?? 'system', e.targetType, e.targetId].some((v) => v.toLowerCase().includes(q)));

  const loadMore = async () => {
    const res = await act.run(() => api(`/api/audit?${qs}&cursor=${encodeURIComponent(next)}`));
    if (res) setMore({ qs, pages: [...extra.pages, res.value.items], cursor: res.value.nextCursor });
  };
  const runVerify = async () => {
    const res = await verify.run(() => api('/api/audit/verify', { method: 'POST' }));
    if (!res) return;
    toast(res.value.state === 'verified' ? 'Audit chain verified' : 'Audit chain verify found a break');
    chain.reload();
  };
  const moreButton = next && (
    <button type="button" disabled={act.busy} onClick={loadMore}>
      Load more
    </button>
  );
  const inSheet = MORE.filter((k) => applied[k]).length;
  const filtered = Object.values(applied).some(Boolean);
  const verifyButton = session.can('audit.verify') && (
    <button type="button" className="primary" disabled={verify.busy} onClick={runVerify}>
      {verify.busy ? 'Verifying' : 'Verify'}
    </button>
  );

  return (
    <>
      <PageHeader title="Audit log" description={<Chain chain={chain} />} actions={verifyButton} />
      <Diagnostics error={verify.error} />
      <Toolbar searchLabel="Search loaded events" search={search} onSearch={setSearch} count={first.data && `${rows(first.data).length} events`}>
        {actors.data && (
          <div className="w-[min(200px,100%)] [&_input]:w-0 [&>div]:mb-0">
            <Select
              label="Actor"
              hideLabel
              value={applied.actor}
              onChange={(actor) => setApplied({ ...applied, actor })}
              options={[{ value: '', label: 'Every actor' }, ...actors.data.items.map((u) => ({ value: u.username, label: u.username }))]}
            />
          </div>
        )}
        <button type="button" onClick={() => setFiltering(true)}>
          {inSheet ? `Filters (${inSheet})` : 'Filters'}
        </button>
        {filtered && (
          <button type="button" className="text" onClick={() => setApplied(EMPTY)}>
            Clear filters
          </button>
        )}
      </Toolbar>
      {row && (
        <p className="mb-3 text-ink-2">
          Showing events from row {row} down. <a href="/admin/audit">Show the newest</a>
        </p>
      )}
      <Panel
        poll={first}
        empty={(d) => rows(d).length === 0}
        emptyText={
          next ? 'No event in the loaded pages matches. Load more to search older events.' : filtered || q ? 'No events match these filters.' : 'No events yet.'
        }
        emptyAction={moreButton}
      >
        {(d) => (
          <>
            <Table label="Audit events" head={['Time', 'Actor', 'Action', 'Target', '']}>
              {rows(d).map((e) => (
                <Fragment key={e.id}>
                  <tr className={e.id === row ? '[&>td]:bg-tint' : undefined}>
                    <td className="text-sm whitespace-nowrap text-ink-2">
                      <Time iso={e.at} />
                    </td>
                    <td>{e.actor ?? <span className="text-ink-2">system</span>}</td>
                    <td>
                      <span className="font-mono text-[12.5px]">{e.action}</span>
                      {e.id === chain.data?.break?.rowId && (
                        <>
                          {' '}
                          <Chip lamp="failed">First break</Chip>
                        </>
                      )}
                    </td>
                    <td>
                      <Target e={e} />
                    </td>
                    <td className="text-right whitespace-nowrap">
                      {e.data && (
                        <button type="button" className="text" aria-expanded={shown === e.id} onClick={() => setShown(shown === e.id ? null : e.id)}>
                          {shown === e.id ? 'Hide data' : 'Show data'}
                        </button>
                      )}
                    </td>
                  </tr>
                  {shown === e.id && (
                    <tr>
                      <td colSpan={5}>
                        <pre className="max-h-[360px] overflow-auto rounded-ctl bg-log px-3.5 py-3 text-[12.5px] leading-relaxed whitespace-pre-wrap break-all text-log-ink">
                          {JSON.stringify(e.data, null, 2)}
                        </pre>
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))}
            </Table>
            {moreButton && <div className="mt-3.5 flex gap-2">{moreButton}</div>}
            <Diagnostics error={act.error} />
          </>
        )}
      </Panel>
      {filtering && (
        <Filters
          value={applied}
          onClose={(f) => {
            setFiltering(false);
            if (f) setApplied(f);
          }}
        />
      )}
    </>
  );
}

// Filters edits the filters that do not fit the toolbar, applied together.
function Filters({ value, onClose }) {
  const [draft, setDraft] = useState(value);
  const set = (k) => (e) => setDraft({ ...draft, [k]: e.target.value });
  return (
    <SideSheet title="Filter events" onClose={() => onClose(null)} onSubmit={() => onClose(draft)} submitLabel="Apply filters">
      <Field label="Action" hint="An action such as role.update, or an area such as approval.*">
        <input value={draft.action} onChange={set('action')} />
      </Field>
      <Field label="Target type" hint="Such as user, role or run.">
        <input value={draft.targetType} onChange={set('targetType')} />
      </Field>
      <Field label="Target id">
        <input value={draft.targetId} onChange={set('targetId')} />
      </Field>
      <Field label="From">
        <input type="datetime-local" value={draft.since} onChange={set('since')} />
      </Field>
      <Field label="To">
        <input type="datetime-local" value={draft.until} onChange={set('until')} />
      </Field>
    </SideSheet>
  );
}
