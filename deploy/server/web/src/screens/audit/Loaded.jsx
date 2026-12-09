// SPDX-License-Identifier: Apache-2.0
//
// Load on the Audit log: open an audit log backup (Backups > Audit log backups) for a read-only look.
// LoadDialog picks a stored backup or a file from this computer, with the private key file; the server
// decrypts it and answers its rows (POST /api/audit/exports/{id}/load or /upload). LoadedView shows
// them in place of the live log, under a banner that says so, with a search, details and pages done
// in the browser. Nothing loaded is written to the live log; closing the view drops it.
import { Fragment, useId, useState } from 'react';
import { ApiError, api } from '../../lib/api.js';
import { bytes } from '../../lib/run.js';
import { settings } from '../../lib/prefs.js';
import { absolute } from '../../lib/time.js';
import { matches } from '../../lib/audit.js';
import { useAction, usePoll } from '../../hooks.js';
import { Chip } from '../../ui/Chip.jsx';
import { Dialog } from '../../ui/Dialog.jsx';
import { Field } from '../../ui/Field.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { PageNav } from '../../ui/PageNav.jsx';
import { Table } from '../../ui/Table.jsx';
import { Time } from '../../ui/Time.jsx';
import { Details } from './Details.jsx';

const n = (v) => v.toLocaleString('en');

// upload posts the file and key as multipart/form-data, which api() does not send. The key goes in
// the body, never a header.
async function upload(file, privateKey) {
  const body = new FormData();
  body.append('privateKey', privateKey);
  body.append('file', file);
  let res;
  try {
    res = await fetch('/api/audit/exports/upload', { method: 'POST', headers: { 'X-Requested-With': 'minzo' }, body });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection, then retry.');
  }
  const data = await res.json().catch(() => null);
  if (res.ok) return data;
  const m = data?.error?.message ?? `the server answered HTTP ${res.status}`;
  throw new ApiError(res.status, data?.error?.code ?? '', m.charAt(0).toUpperCase() + m.slice(1) + '.');
}

export function LoadDialog({ onLoaded, onClose }) {
  const [source, setSource] = useState('backup');
  const [runId, setRunId] = useState('');
  const [file, setFile] = useState(null);
  const [key, setKey] = useState('');
  const exportsPoll = usePoll(() => api('/api/audit/exports'), null);
  const act = useAction();
  const items = exportsPoll.data?.items ?? [];
  const chosen = runId || items[0]?.runId || '';
  const pickKey = async (e) => setKey(e.target.files[0] ? await e.target.files[0].text() : '');
  const submit = async () => {
    const res = await act.run(() =>
      source === 'backup' ? api(`/api/audit/exports/${chosen}/load`, { method: 'POST', body: { privateKey: key } }) : upload(file, key),
    );
    if (res) onLoaded(res.value);
  };
  const ready = key && (source === 'backup' ? chosen : file);
  return (
    <Dialog title="Load an audit log backup" onClose={onClose} onSubmit={submit} submitLabel="Load backup" busy={act.busy} submitDisabled={!ready} error={act.error ?? exportsPoll.error}>
      <p className="mb-4 max-w-[72ch] text-sm text-ink-2">The entries open in a read-only view. Nothing is imported into the live audit log.</p>
      <fieldset className="mb-3.5 flex flex-wrap gap-x-5 gap-y-2">
        <legend className="mb-1.5 text-sm font-semibold">Backup</legend>
        <label className="flex items-center gap-2">
          <input type="radio" name="source" checked={source === 'backup'} onChange={() => setSource('backup')} />
          A stored backup
        </label>
        <label className="flex items-center gap-2">
          <input type="radio" name="source" checked={source === 'file'} onChange={() => setSource('file')} />A file from this computer
        </label>
      </fieldset>
      {source === 'backup' ? (
        <Field label="Stored backup" hint={exportsPoll.data && items.length === 0 ? 'No audit log backup has stored a file yet. Add a job under Backups, Audit log backups.' : 'Newest first: the time it was written, its job and the entries it holds.'}>
          <select value={chosen} onChange={(e) => setRunId(e.target.value)} disabled={items.length === 0}>
            {items.map((x) => (
              <option key={x.runId} value={x.runId}>
                {absolute(x.finishedAt)}, {x.job}, entries {n(x.fromSeq)} to {n(x.toSeq)} ({bytes(x.sizeBytes)})
              </option>
            ))}
          </select>
        </Field>
      ) : (
        <Field label="Backup file" hint="A .minzo-audit file copied from the backup destination.">
          <input type="file" accept=".minzo-audit" onChange={(e) => setFile(e.target.files[0] ?? null)} />
        </Field>
      )}
      <Field label="Private key file" hint="The key file of the job's public key. It is used for this view only and not stored.">
        <input type="file" onChange={pickKey} />
      </Field>
    </Dialog>
  );
}

function Target({ e }) {
  return `${e.targetType} ${e.targetId}`;
}

const SIZES = [10, 50, 100];

export function LoadedView({ data, onClose }) {
  const [search, setSearch] = useState('');
  const [size, setSize] = useState(SIZES.includes(settings.pageSize) ? settings.pageSize : 10);
  const [page, setPage] = useState(1);
  const [open, setOpen] = useState(() => new Set());
  const base = useId();
  const rows = search.trim() ? data.items.filter((e) => matches(e, search)) : data.items;
  const pages = Math.max(1, Math.ceil(rows.length / size));
  const at = Math.min(page, pages);
  const shown = rows.slice((at - 1) * size, at * size);
  const toggle = (seq) =>
    setOpen((s) => {
      const t = new Set(s);
      t.has(seq) ? t.delete(seq) : t.add(seq);
      return t;
    });
  return (
    <>
      <div className="mb-4 flex flex-wrap items-start justify-between gap-3 rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn" role="status">
        <p className="max-w-[90ch]">
          Viewing an audit log backup, not the live log. <span className="font-semibold [overflow-wrap:anywhere]">{data.name}</span>, entries {n(data.fromSeq)} to {n(data.toSeq)}, written <Time iso={data.createdAt} />.{' '}
          {data.chain.ok ? (
            <Chip lamp="succeeded">Chain intact</Chip>
          ) : (
            <Chip lamp="failed">
              Chain broken: {data.chain.breakKind} at {n(data.chain.breakSeq)}
            </Chip>
          )}{' '}
          The check covers this file on its own.
        </p>
        <button type="button" onClick={onClose}>
          Close backup
        </button>
      </div>
      <div className="mb-3 flex flex-wrap items-center gap-3">
        <input
          type="search"
          aria-label="Search the backup"
          placeholder="Search the backup"
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setPage(1);
          }}
          className="max-w-[320px]"
        />
        <span className="text-sm text-ink-2">
          {n(rows.length)} {rows.length === 1 ? 'event' : 'events'}
        </span>
        <label className="ml-auto flex items-center gap-2 whitespace-nowrap text-sm text-ink-2">
          Rows
          <select
            value={size}
            onChange={(e) => {
              setSize(Number(e.target.value));
              setPage(1);
            }}
            aria-label="Rows per page"
          >
            {SIZES.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        </label>
      </div>
      {shown.length === 0 ? (
        <p className="text-ink-2">{search.trim() ? 'No events in this backup match the search.' : 'This backup holds no events.'}</p>
      ) : (
        <>
          <Table label="Audit events from the backup" head={[{ label: 'Seq', num: true }, 'Time', 'Actor', 'Action', 'Target', 'Details']}>
            {shown.map((e) => {
              const isOpen = open.has(e.seq);
              const panelId = `${base}-s${e.seq}`;
              return (
                <Fragment key={e.seq}>
                  <tr>
                    <td className="num text-sm">{n(e.seq)}</td>
                    <td className="text-sm whitespace-nowrap">
                      <Time iso={e.at} />
                      <span className="block text-xs text-ink-2">{absolute(e.at)}</span>
                    </td>
                    <td>{e.actor ?? <span className="text-ink-2">system</span>}</td>
                    <td>
                      <span className="font-mono text-[12.5px]">{e.action}</span>
                      {!data.chain.ok && e.seq === data.chain.breakSeq && (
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
                      <button type="button" aria-expanded={isOpen} aria-controls={isOpen ? panelId : undefined} aria-label={`${isOpen ? 'Hide' : 'Show'} details of ${e.action} on ${e.targetType} ${e.targetId}`} onClick={() => toggle(e.seq)}>
                        <Glyph name={isOpen ? 'chevron' : 'next'} />
                        Details
                      </button>
                    </td>
                  </tr>
                  {isOpen && (
                    <tr>
                      <td colSpan={6} className="bg-tint">
                        <Details event={e} id={panelId} />
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </Table>
          <PageNav page={at} pages={pages} onPage={setPage} />
        </>
      )}
    </>
  );
}
