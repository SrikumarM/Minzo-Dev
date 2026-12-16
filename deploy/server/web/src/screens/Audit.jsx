// SPDX-License-Identifier: Apache-2.0
//
// Audit log (docs/web-ui.md section 15, ADR 0046): the chain state and Verify in the header (plan
// R48), a filter bar of per-field popover buttons (actor, action, target type and id, date with quick
// ranges) with removable chips, a free-text search, then the events newest first with the time both
// relative and absolute, a row that opens to the event's details, numbered pages, and Export CSV of
// everything the filters keep. The server pages the result (store.CountAudit/ListAudit) and matches
// each field and the search as a case-insensitive substring (trigram-indexed). A page is stabilised
// by an anchor (the newest id when paging began) so new events do not shift rows between pages; the
// "new events" link jumps back to the newest. /organization/audit?row=<id> opens the page that holds
// that row, the chain's first broken row. Load backup opens an audit log backup in a read-only view
// in place of the live log (audit/Loaded.jsx).
import { Fragment, useEffect, useId, useState } from 'react';
import { api } from '../lib/api.js';
import { auditRows } from '../lib/admin.js';
import { RANGES, auditCsv, localInput, who } from '../lib/audit.js';
import { settings } from '../lib/prefs.js';
import { absolute } from '../lib/time.js';
import { everyPage } from '../lib/dashboard.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Field } from '../ui/Field.jsx';
import { FilterBar, FilterButton } from '../ui/FilterBar.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { PageNav } from '../ui/PageNav.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Details } from './audit/Details.jsx';
import { LoadDialog, LoadedView } from './audit/Loaded.jsx';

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
// Export reads pages of EXPORT_PAGE until the filtered history ends or EXPORT_MAX rows are in.
// shortcut: the export is built in the browser from the list route, stop at 20,000 rows; add a
// streaming export route when a log needs more in one file.
const EXPORT_PAGE = 200;
const EXPORT_MAX = 20000;

// filterParams adds the server filter values (fields, search, dates) to a query string; datetime-local
// values are the browser's zone, sent as UTC.
function filterParams(p, f, q) {
  for (const [k, v] of Object.entries({ actor: f.actor.trim(), action: f.action.trim(), targetType: f.targetType.trim(), targetId: f.targetId.trim() })) if (v) p.set(k, v);
  if (q.trim()) p.set('q', q.trim());
  if (f.since) p.set('since', new Date(f.since).toISOString());
  if (f.until) p.set('until', new Date(f.until).toISOString());
  return p;
}

// pageQuery builds the numbered-page request: the filters plus the page, size and the stability anchor,
// or row to open the page that holds a given row.
function pageQuery(f, q, { page, size, anchor, row }) {
  const p = new URLSearchParams({ limit: String(size) });
  filterParams(p, f, q);
  if (anchor) p.set('anchor', String(anchor));
  if (row) p.set('row', String(row));
  else p.set('page', String(page));
  return p.toString();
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
  const [q, setQ] = useState(''); // the applied search; `search` is the input, debounced into this
  const [pageNum, setPageNum] = useState(1);
  const [anchor, setAnchor] = useState(null); // the newest id when paging began; null until pinned
  const [jumpRow, setJumpRow] = useState(row); // open the page that holds this row, then clear
  const [open, setOpen] = useState(() => new Set());
  const [exported, setExported] = useState(null); // rows read so far while an export runs
  const [loading, setLoading] = useState(false); // the Load dialog is open
  const [loaded, setLoaded] = useState(null); // a backup's rows, shown in place of the live log
  const base = useId();

  const qs = pageQuery(applied, q, { page: pageNum, size, anchor, row: jumpRow });
  const first = usePoll(() => api(`/api/audit?${qs}`), 15000, [qs]);
  const chain = usePoll(() => api('/api/audit/chain'), 15000);
  const actors = usePoll(() => (session.can('users.view') ? everyPage('/api/users') : null), null);
  const verify = useAction();
  const save = useAction();
  const toast = useToast();

  // Pin the anchor from the first response, and follow the server's page when opening at a row.
  useEffect(() => {
    const d = first.data;
    if (!d) return;
    setAnchor((a) => (a == null ? d.anchor || null : a));
    if (jumpRow != null) {
      setPageNum(d.page);
      setJumpRow(null);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [first.data]);

  // reset re-pins to the newest and returns to page 1, then runs change (a filter/size/search edit).
  const reset = (change) => {
    setAnchor(null);
    setPageNum(1);
    change?.();
  };
  const apply = (f) => {
    reset(() => setApplied(f));
    setOpen(new Set());
  };
  const applyField = (field, val) => apply({ ...applied, [field]: val });
  const range = (ms) => apply({ ...applied, since: localInput(Date.now() - ms), until: '' });
  const chooseSize = (s) => reset(() => setSize(s));
  const toPage = (p) => setPageNum(p);
  const toggle = (id) =>
    setOpen((s) => {
      const t = new Set(s);
      t.has(id) ? t.delete(id) : t.add(id);
      return t;
    });

  // Debounce the search box into the applied query, re-pinning to the newest page.
  useEffect(() => {
    const t = setTimeout(() => {
      if (search.trim() !== q) reset(() => setQ(search.trim()));
    }, 300);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [search]);

  const data = first.data;
  const total = data?.total ?? 0;
  const pages = Math.max(1, Math.ceil(total / size));
  const newer = data?.newer ?? 0;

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
        const p = new URLSearchParams({ limit: String(EXPORT_PAGE) });
        filterParams(p, applied, q);
        if (cursor) p.set('cursor', cursor);
        const page = await api(`/api/audit?${p.toString()}`);
        all.push(...page.items);
        cursor = page.nextCursor;
        setExported(all.length);
      } while (cursor && all.length < EXPORT_MAX);
      return { events: auditRows([all], null), cut: cursor != null };
    });
    setExported(null);
    if (!res) return;
    const { events, cut } = res.value;
    download(`audit-${new Date().toISOString().slice(0, 16).replace(/[-:]/g, '').replace('T', '-')}.csv`, auditCsv(events));
    toast(`Exported ${n(events.length)} events${cut ? `, the newest ${n(EXPORT_MAX)}; narrow the filters for the rest` : ''}`);
  };

  const filtered = Object.values(applied).some(Boolean) || q.trim() !== '';
  const CHIP = { actor: 'Actor', action: 'Action', targetType: 'Target type', targetId: 'Target id' };
  const chips = [
    ...['actor', 'action', 'targetType', 'targetId'].filter((k) => applied[k]).map((k) => ({ key: k, label: `${CHIP[k]}: ${applied[k]}`, onRemove: () => applyField(k, '') })),
    (applied.since || applied.until) && { key: 'date', label: 'Date range', onRemove: () => apply({ ...applied, since: '', until: '' }) },
  ];
  const verifyButton = session.can('audit.verify') && (
    <button type="button" className="primary" disabled={verify.busy} onClick={runVerify}>
      {verify.busy && <Dots />}
      {verify.busy ? 'Verifying' : 'Verify'}
    </button>
  );
  // The server also needs audit.view over every row; a caller without it gets its refusal.
  const loadButton = session.can('backups.view') && (
    <button type="button" onClick={() => setLoading(true)}>
      Load backup
    </button>
  );
  const loadDialog = loading && (
    <LoadDialog
      onClose={() => setLoading(false)}
      onLoaded={(d) => {
        setLoading(false);
        setLoaded(d);
      }}
    />
  );
  if (loaded) {
    return (
      <>
        <PageHeader title="Audit log" description="A backup, read-only." actions={loadButton} />
        <LoadedView data={loaded} onClose={() => setLoaded(null)} />
        {loadDialog}
      </>
    );
  }
  return (
    <>
      <PageHeader
        title="Audit log"
        description={<Chain chain={chain} />}
        actions={
          <>
            {loadButton}
            {verifyButton}
          </>
        }
      />
      {loadDialog}
      <Diagnostics error={verify.error} />
      <FilterBar
        searchLabel="Search events"
        search={search}
        onSearch={setSearch}
        chips={chips}
        onClear={() => {
          setSearch('');
          apply(EMPTY);
        }}
        right={
          <>
            {data && (
              <span className="text-sm text-ink-2">
                {n(total)}
                {data.capped ? '+' : ''} {total === 1 ? 'event' : 'events'}
              </span>
            )}
            <label className="flex items-center gap-2 whitespace-nowrap text-sm text-ink-2">
              Rows
              <select value={size} onChange={(e) => chooseSize(Number(e.target.value))} aria-label="Rows per page">
                {SIZES.map((s) => (
                  <option key={s} value={s}>
                    {s}
                  </option>
                ))}
              </select>
            </label>
            <button type="button" disabled={save.busy || !data} onClick={exportCsv}>
              {save.busy ? <Dots /> : <Glyph name="export" />}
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
                      {who({ actor: u.username, actorName: u.displayName })}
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
      {newer > 0 && (
        <p className="mb-3 text-ink-2">
          {n(newer)} newer {newer === 1 ? 'event has' : 'events have'} arrived since this view opened.{' '}
          <button type="button" className="text" onClick={() => reset()}>
            Show newest
          </button>
        </p>
      )}
      {row && (
        <p className="mb-3 text-ink-2">
          Showing the page with row {row}. <a href="/organization/audit">Show the newest</a>
        </p>
      )}
      <Panel
        poll={first}
        shape="table"
        empty={(d) => d.items.length === 0}
        emptyText={filtered ? 'No events match these filters.' : 'No events yet.'}
      >
        {(d) => (
          <>
            <Table label="Audit events" head={['Time', 'Actor', 'Action', 'Target', 'Details']}>
              {d.items.map((e) => {
                const shown = open.has(e.id);
                const panelId = `${base}-e${e.id}`;
                return (
                  <Fragment key={e.id}>
                    <tr className={e.id === row ? '[&>td]:bg-tint' : undefined}>
                      <td className="text-sm whitespace-nowrap">
                        <Time iso={e.at} />
                        <span className="block text-xs text-ink-2">{absolute(e.at)}</span>
                      </td>
                      <td>
                        {e.actorName || (e.actor ?? <span className="text-ink-2">system</span>)}
                        {e.actorName && e.actorName !== e.actor && <span className="block text-xs text-ink-2">{e.actor}</span>}
                      </td>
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
            <PageNav page={d.page} pages={pages} onPage={toPage} />
          </>
        )}
      </Panel>
    </>
  );
}
