// SPDX-License-Identifier: Apache-2.0
//
// Audit log (docs/web-ui.md section 15, ADR 0046): the chain state and Verify in the header (plan
// R48), a filter bar of per-field popover buttons (actor, action, target type and id, date with quick
// ranges) with removable chips, a search box over the events loaded so far, then the events newest
// first with the time both relative and absolute, a row that opens to the event's details (the changes
// as a before/after table, the other data, the raw JSON), Load more, and Export CSV of everything the
// filters keep. The server matches each text field as a case-insensitive substring (store.likeContains,
// trigram-indexed); an explicit action area (approval.*) and the search are applied by the SPA, to the
// pages loaded. /organization/audit?row=<id> opens the list at that row, the chain's first broken row.
import { Fragment, useEffect, useId, useState } from 'react';
import { api } from '../lib/api.js';
import { auditAction, auditRows, rowCursor } from '../lib/admin.js';
import { RANGES, auditCsv, auditMatches, localInput } from '../lib/audit.js';
import { everyPage } from '../lib/dashboard.js';
import { settings } from '../lib/prefs.js';
import { absolute } from '../lib/time.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { FilterBar, FilterButton } from '../ui/FilterBar.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Details } from './audit/Details.jsx';

const SIZES = [10, 50, 100];

// TextFilter is one free-text audit field in a popover; it applies the (trimmed) value as the popover
// closes or on Enter, so each keystroke does not re-poll. It reseeds from the applied value, so
// removing the field's chip empties the input too.
function TextFilter({ label, field, hint, applied, onApply }) {
  const [v, setV] = useState(applied[field]);
  useEffect(() => setV(applied[field]), [applied, field]);
  return (
    <FilterButton label={label} value={applied[field]} onClose={() => onApply(field, v.trim())}>
      {(close) => (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            onApply(field, v.trim());
            close();
          }}
        >
          <Field label={label} hint={hint}>
            <input autoFocus value={v} onChange={(e) => setV(e.target.value)} placeholder={`Contains…`} autoComplete="off" />
          </Field>
        </form>
      )}
    </FilterButton>
  );
}

const EMPTY = { actor: '', action: '', targetType: '', targetId: '', since: '', until: '' };
const PAGE = 100;
// Export reads pages of EXPORT_PAGE until the filtered history ends or EXPORT_MAX rows are in.
// shortcut: the export is built in the browser from the list route, stop at 20,000 rows; add a
// streaming export route when a log needs more in one file.
const EXPORT_PAGE = 200;
const EXPORT_MAX = 20000;

// query builds the server filters; datetime-local values are the browser's zone, sent as UTC.
function query(f, { limit = PAGE, cursor } = {}) {
  const q = new URLSearchParams({ limit: String(limit) });
  const { action } = auditAction(f.action);
  for (const [k, v] of Object.entries({ actor: f.actor.trim(), action, targetType: f.targetType.trim(), targetId: f.targetId.trim() })) if (v) q.set(k, v);
  if (f.since) q.set('since', new Date(f.since).toISOString());
  if (f.until) q.set('until', new Date(f.until).toISOString());
  if (cursor) q.set('cursor', cursor);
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
          {c.break.rowId != null && <a href={`/organization/audit?row=${c.break.rowId}`}>Show the first broken row</a>} Checked <Time iso={c.checkedAt} />.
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

// download saves text as a CSV file; the byte order mark makes a spreadsheet read it as UTF-8.
function download(name, text) {
  const url = URL.createObjectURL(new Blob(['﻿', text], { type: 'text/csv;charset=utf-8' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export default function Audit({ session, query: params }) {
  const row = Number(params.get('row')) || null;
  const [applied, setApplied] = useState(EMPTY);
  const [size, setSize] = useState(SIZES.includes(settings.pageSize) ? settings.pageSize : 10);
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState(() => new Set());
  const [exported, setExported] = useState(null); // rows read so far while an export runs
  const base = useId();
  const qs = query(applied, { limit: size, cursor: row && rowCursor(row) });
  const { area } = auditAction(applied.action);
  const first = usePoll(() => api(`/api/audit?${qs}`), 15000, [qs]);
  const chain = usePoll(() => api('/api/audit/chain'), 15000);
  const actors = usePoll(() => (session.can('users.view') ? everyPage('/api/users') : null), null);
  const [more, setMore] = useState({ qs: '', pages: [], cursor: null });
  const act = useAction();
  const verify = useAction();
  const save = useAction();
  const toast = useToast();
  const extra = more.qs === qs ? more : { pages: [], cursor: null };
  const next = extra.pages.length ? extra.cursor : first.data?.nextCursor;
  const rows = (d) => auditRows([d.items, ...extra.pages], area).filter((e) => auditMatches(e, search));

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
  const exportCsv = async () => {
    const res = await save.run(async () => {
      const all = [];
      let cursor = null;
      do {
        const page = await api(`/api/audit?${query(applied, { limit: EXPORT_PAGE, cursor })}`);
        all.push(...page.items);
        cursor = page.nextCursor;
        setExported(all.length);
      } while (cursor && all.length < EXPORT_MAX);
      return { events: auditRows([all], area).filter((e) => auditMatches(e, search)), cut: cursor != null };
    });
    setExported(null);
    if (!res) return;
    const { events, cut } = res.value;
    download(`audit-${new Date().toISOString().slice(0, 16).replace(/[-:]/g, '').replace('T', '-')}.csv`, auditCsv(events));
    toast(`Exported ${n(events.length)} events${cut ? `, the newest ${n(EXPORT_MAX)}; narrow the filters for the rest` : ''}`);
  };
  const apply = (f) => {
    setApplied(f);
    setOpen(new Set());
  };
  const applyField = (field, val) => apply({ ...applied, [field]: val });
  const range = (ms) => apply({ ...applied, since: localInput(Date.now() - ms), until: '' });
  const toggle = (id) =>
    setOpen((s) => {
      const t = new Set(s);
      t.has(id) ? t.delete(id) : t.add(id);
      return t;
    });

  const filtered = Object.values(applied).some(Boolean);
  const CHIP = { actor: 'Actor', action: 'Action', targetType: 'Target type', targetId: 'Target id' };
  const chips = [
    ...['actor', 'action', 'targetType', 'targetId'].filter((k) => applied[k]).map((k) => ({ key: k, label: `${CHIP[k]}: ${applied[k]}`, onRemove: () => applyField(k, '') })),
    (applied.since || applied.until) && { key: 'date', label: 'Date range', onRemove: () => apply({ ...applied, since: '', until: '' }) },
  ];
  const moreButton = next && (
    <button type="button" disabled={act.busy} onClick={loadMore}>
      {act.busy ? 'Loading' : 'Load more'}
    </button>
  );
  const verifyButton = session.can('audit.verify') && (
    <button type="button" className="primary" disabled={verify.busy} onClick={runVerify}>
      {verify.busy ? 'Verifying' : 'Verify'}
    </button>
  );
  return (
    <>
      <PageHeader title="Audit log" description={<Chain chain={chain} />} actions={verifyButton} />
      <Diagnostics error={verify.error} />
      <FilterBar
        searchLabel="Search loaded events"
        search={search}
        onSearch={setSearch}
        chips={chips}
        onClear={() => apply(EMPTY)}
        right={
          <>
            {first.data && <span className="text-sm text-ink-2">{`${rows(first.data).length} events${next ? ' loaded, more available' : ''}`}</span>}
            <label className="flex items-center gap-2 whitespace-nowrap text-sm text-ink-2">
              Rows
              <select value={size} onChange={(e) => setSize(Number(e.target.value))} aria-label="Rows per page">
                {SIZES.map((s) => (
                  <option key={s} value={s}>
                    {s}
                  </option>
                ))}
              </select>
            </label>
            <button type="button" disabled={save.busy || !first.data} onClick={exportCsv}>
              <Glyph name="export" />
              {save.busy ? `Exporting ${n(exported ?? 0)} events` : 'Export CSV'}
            </button>
          </>
        }
      >
        {actors.data ? (
          <FilterButton label="Actor" value={applied.actor}>
            {(close) => (
              <Field label="Actor" hint="Who did it. Leave empty for every actor.">
                <select
                  autoFocus
                  value={applied.actor}
                  onChange={(e) => {
                    applyField('actor', e.target.value);
                    close();
                  }}
                >
                  <option value="">Every actor</option>
                  {actors.data.items.map((u) => (
                    <option key={u.username} value={u.username}>
                      {u.username}
                    </option>
                  ))}
                </select>
              </Field>
            )}
          </FilterButton>
        ) : (
          <TextFilter label="Actor" field="actor" hint="Who did it. Matches part of the name." applied={applied} onApply={applyField} />
        )}
        <TextFilter label="Action" field="action" hint="An action such as role.update, or an area such as approval." applied={applied} onApply={applyField} />
        <TextFilter label="Target type" field="targetType" hint="Such as user, role or run." applied={applied} onApply={applyField} />
        <TextFilter label="Target id" field="targetId" hint="The id of the target." applied={applied} onApply={applyField} />
        <FilterButton label="Date" value={applied.since || applied.until ? 'range' : ''}>
          {(close) => (
            <div className="flex flex-col gap-3">
              <Field label="From">
                <input type="datetime-local" value={applied.since} onChange={(e) => apply({ ...applied, since: e.target.value })} />
              </Field>
              <Field label="To">
                <input type="datetime-local" value={applied.until} onChange={(e) => apply({ ...applied, until: e.target.value })} />
              </Field>
              <div className="flex flex-wrap gap-2">
                {RANGES.map((r) => (
                  <button
                    key={r.label}
                    type="button"
                    onClick={() => {
                      range(r.ms);
                      close();
                    }}
                  >
                    {r.label}
                  </button>
                ))}
              </div>
            </div>
          )}
        </FilterButton>
      </FilterBar>
      <Diagnostics error={save.error} />
      {row && (
        <p className="mb-3 text-ink-2">
          Showing events from row {row} down. <a href="/organization/audit">Show the newest</a>
        </p>
      )}
      <Panel
        poll={first}
        shape="table"
        empty={(d) => rows(d).length === 0}
        emptyText={
          next ? 'No event in the loaded pages matches. Load more to search older events.' : filtered || search.trim() ? 'No events match these filters.' : 'No events yet.'
        }
        emptyAction={moreButton}
      >
        {(d) => (
          <>
            <Table label="Audit events" head={['Time', 'Actor', 'Action', 'Target', 'Details']}>
              {rows(d).map((e) => {
                const shown = open.has(e.id);
                const panelId = `${base}-e${e.id}`;
                return (
                  <Fragment key={e.id}>
                    <tr className={e.id === row ? '[&>td]:bg-tint' : undefined}>
                      <td className="text-sm whitespace-nowrap">
                        <Time iso={e.at} />
                        <span className="block text-xs text-ink-2">{absolute(e.at)}</span>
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
                        <button type="button" aria-expanded={shown} aria-controls={shown ? panelId : undefined} aria-label={`${shown ? 'Hide' : 'Show'} details of ${e.action} on ${e.targetType} ${e.targetId}`} onClick={() => toggle(e.id)}>
                          <Glyph name={shown ? 'chevron' : 'next'} />
                          Details
                        </button>
                      </td>
                    </tr>
                    {shown && (
                      <tr>
                        <td colSpan={5} className="bg-tint">
                          <Details event={e} id={panelId} />
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </Table>
            {moreButton && <div className="mt-3.5 flex gap-2">{moreButton}</div>}
            <Diagnostics error={act.error} />
          </>
        )}
      </Panel>
    </>
  );
}
