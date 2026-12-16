// SPDX-License-Identifier: Apache-2.0
//
// Audit log (docs/web-ui.md section 15, ADR 0046): whether the chain is intact and Check again in the
// header (plan R48), a free-text search, Only changes and Only failed and refused, the other filters
// (who, action, target type and id, dates with quick ranges) in one popover with removable chips, then
// the events newest first (audit/Events.jsx), numbered pages, and Export CSV of everything the filters
// keep. The server pages the result (store.CountAudit/ListAudit) and matches each field and the search
// as a case-insensitive substring. A page is stabilised by an anchor (the newest id when paging began)
// so new events do not shift rows between pages; the "new events" link jumps back to the newest.
// /organization/audit?row=<id> opens the page that holds that row, the chain's first broken row. Load
// backup opens an audit log backup in a read-only view in place of the live log (audit/Loaded.jsx).
import { useEffect, useRef, useState } from 'react';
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
import { FilterBar } from '../ui/FilterBar.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { PageNav } from '../ui/PageNav.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Popover } from '../ui/Popover.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Events } from './audit/Events.jsx';
import { LoadDialog, LoadedView } from './audit/Loaded.jsx';

const SIZES = [10, 50, 100];

const MORE = ['actor', 'action', 'targetType', 'targetId', 'since', 'until'];

// MoreFilters holds the filters beside the search and the two switches. They apply together, as the
// popover closes or on Show events, so each keystroke does not re-poll.
function MoreFilters({ applied, onApply, users }) {
  const anchor = useRef(null);
  const [open, setOpen] = useState(false);
  const [f, setF] = useState(applied);
  useEffect(() => setF(applied), [applied]);
  const close = () => {
    setOpen(false);
    const next = Object.fromEntries(Object.entries(f).map(([k, v]) => [k, v.trim()]));
    if (MORE.some((k) => next[k] !== applied[k])) onApply(next);
  };
  const field = (k) => ({ value: f[k], onChange: (e) => setF({ ...f, [k]: e.target.value }) });
  const text = (label, k, hint) => (
    <Field label={label} hint={hint}>
      <input {...field(k)} placeholder="Contains…" autoComplete="off" />
    </Field>
  );
  return (
    <>
      <button ref={anchor} type="button" aria-expanded={open} onClick={() => (open ? close() : setOpen(true))}>
        More filters
        <Glyph name="chevron" size={14} />
      </button>
      <Popover open={open} anchor={anchor} onClose={close} limit={620} onOpen={(p) => p.querySelector('select, input').focus()} className="w-[min(340px,calc(100vw/var(--zoom)-32px))] p-4">
        <form
          role="group"
          aria-label="More filters"
          onSubmit={(e) => {
            e.preventDefault();
            close();
          }}
        >
          {users ? (
            <Field label="Who">
              <select {...field('actor')}>
                <option value="">Everyone</option>
                {users.map((u) => (
                  <option key={u.username} value={u.username}>
                    {who({ actor: u.username, actorName: u.displayName })}
                  </option>
                ))}
              </select>
            </Field>
          ) : (
            text('Who', 'actor', 'Part of the name.')
          )}
          {text('Action', 'action', 'An action such as role.update, or an area such as approval.')}
          {text('Target type', 'targetType', 'Such as user, role or run.')}
          {text('Target id', 'targetId')}
          <Field label="From">
            <input type="datetime-local" {...field('since')} />
          </Field>
          <Field label="To">
            <input type="datetime-local" {...field('until')} />
          </Field>
          <div className="mb-3.5 flex flex-wrap gap-2">
            {RANGES.map((r) => (
              <button key={r.label} type="button" onClick={() => setF({ ...f, since: localInput(Date.now() - r.ms), until: '' })}>
                {r.label}
              </button>
            ))}
          </div>
          <button type="submit" className="primary">
            Show events
          </button>
        </form>
      </Popover>
    </>
  );
}

const EMPTY = { actor: '', action: '', targetType: '', targetId: '', address: '', only: '', since: '', until: '' };
// Export reads pages of EXPORT_PAGE until the filtered history ends or EXPORT_MAX rows are in.
// shortcut: the export is built in the browser from the list route, stop at 20,000 rows; add a
// streaming export route when a log needs more in one file.
const EXPORT_PAGE = 200;
const EXPORT_MAX = 20000;

// filterParams adds the server filter values (fields, search, dates) to a query string; datetime-local
// values are the browser's zone, sent as UTC.
function filterParams(p, f, q) {
  for (const k of ['actor', 'action', 'targetType', 'targetId', 'address', 'only']) if (f[k]) p.set(k, f[k]);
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

const n = (v) => v.toLocaleString('en');

// Chain is the R48 line: whether the last check found the log as it was written, with a link to the
// first broken row when not, and the rows the sealer has not reached yet.
function Chain({ chain }) {
  if (chain.error) return <span className="text-bad">{chain.error.message}</span>;
  const c = chain.data;
  if (!c) return 'Loading the chain state';
  return (
    <span data-testid="audit-chain" className="leading-7">
      {c.state === 'verified' && (
        <span title={c.head ? `Head ${n(c.head.seq)}, ${c.head.hash}, sealed ${absolute(c.head.at)}` : undefined}>
          <Chip lamp="succeeded">Nothing altered</Chip> All {n(c.count)} entries checked <Time iso={c.checkedAt} />.
        </span>
      )}
      {c.state === 'broken' && (
        <>
          <Chip lamp="failed">Altered</Chip> {c.break.kind[0].toUpperCase() + c.break.kind.slice(1)}
          {c.break.seq != null && ` at sequence ${n(c.break.seq)}`}.{' '}
          {c.break.rowId != null && <a href={`/organization/audit?row=${c.break.rowId}`}>Show the first broken row</a>} Checked <Time iso={c.checkedAt} />.
        </>
      )}
      {c.state === 'unchecked' && (
        <>
          <Chip lamp="unknown">Not yet checked</Chip> Check the log to see whether anything was altered.
        </>
      )}
      {c.unsealed > 0 && (
        <>
          {' '}
          {n(c.unsealed)} newer {c.unsealed === 1 ? 'entry is' : 'entries are'} not sealed yet, the oldest from <Time iso={c.oldestUnsealedAt} />.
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
  const opened = useState(() => new Set()); // the ids of the open rows
  const [exported, setExported] = useState(null); // rows read so far while an export runs
  const [loading, setLoading] = useState(false); // the Load dialog is open
  const [loaded, setLoaded] = useState(null); // a backup's rows, shown in place of the live log

  const qs = pageQuery(applied, q, { page: pageNum, size, anchor, row: jumpRow });
  const first = usePoll(() => api(`/api/audit?${qs}`), 15000, [qs]);
  const chain = usePoll(() => api('/api/audit/chain'), 15000);
  // The people behind the events, and the names of their roles, for the filter and the About card.
  const users = usePoll(() => (session.can('users.view') ? everyPage('/api/users') : null), null);
  const roles = usePoll(() => (session.can('users.view') ? api('/api/roles') : null), null);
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
  const apply = (f) => reset(() => setApplied(f));
  const applyField = (field, val) => apply({ ...applied, [field]: val });
  const toggleOnly = (kind) => applyField('only', applied.only === kind ? '' : kind);
  const chooseSize = (s) => reset(() => setSize(s));
  const toPage = (p) => setPageNum(p);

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
    toast(res.value.state === 'verified' ? 'Nothing in the audit log was altered' : 'The audit log was altered');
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
  const clear = () => {
    setSearch('');
    reset(() => {
      setApplied(EMPTY);
      setQ('');
    });
  };
  const CHIP = { actor: 'Who', action: 'Action', targetType: 'Target type', targetId: 'Target id', address: 'Address' };
  const chips = [
    ...Object.keys(CHIP).filter((k) => applied[k]).map((k) => ({ key: k, label: `${CHIP[k]}: ${applied[k]}`, onRemove: () => applyField(k, '') })),
    (applied.since || applied.until) && { key: 'date', label: 'Date range', onRemove: () => apply({ ...applied, since: '', until: '' }) },
  ];
  const verifyButton = session.can('audit.verify') && (
    <button type="button" className="primary" disabled={verify.busy} onClick={runVerify}>
      {verify.busy && <Dots />}
      {verify.busy ? 'Checking' : chain.data?.state === 'unchecked' ? 'Check now' : 'Check again'}
    </button>
  );
  const exportButton = (
    <button type="button" disabled={save.busy || !data} onClick={exportCsv}>
      {save.busy ? <Dots /> : <Glyph name="export" />}
      {save.busy ? `Exporting ${n(exported ?? 0)} events` : 'Export CSV'}
    </button>
  );
  const onlyButton = (kind, name) => (
    <button type="button" aria-pressed={applied.only === kind} className="aria-pressed:bg-brand aria-pressed:text-on-ink" onClick={() => toggleOnly(kind)}>
      {name}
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
            {exportButton}
            {verifyButton}
          </>
        }
      />
      {loadDialog}
      <Diagnostics error={verify.error} />
      <FilterBar
        searchLabel="Search people, actions, addresses"
        search={search}
        onSearch={setSearch}
        chips={chips}
        right={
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
        }
      >
        {onlyButton('changes', 'Only changes')}
        {onlyButton('failed', 'Only failed and refused')}
        <MoreFilters applied={applied} onApply={apply} users={users.data?.items} />
        {filtered && (
          <button type="button" onClick={clear}>
            Clear filters
          </button>
        )}
      </FilterBar>
      <p aria-live="polite" className="mb-3 text-sm text-ink-2">
        {data && `${n(total)}${data.capped ? '+' : ''} ${total === 1 ? 'event' : 'events'}${data.failed > 0 ? `, ${n(data.failed)} failed or refused` : ''}`}
      </p>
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
            <Events
              label="Audit events"
              events={d.items}
              rowKey="id"
              opened={opened}
              marked={row}
              broken={chain.data?.break?.rowId}
              users={users.data?.items}
              roles={roles.data?.items}
              onAddress={(address) => applyField('address', address)}
            />
            <PageNav page={d.page} pages={pages} onPage={toPage} />
          </>
        )}
      </Panel>
    </>
  );
}
