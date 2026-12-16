// SPDX-License-Identifier: Apache-2.0
//
// Events: the Audit log's table, for the live log and for a loaded backup (docs/web-ui.md section 15).
// Each row says when, who, what happened with its first change, the address and the browser. The
// sentence opens the row in place (Details.jsx; several can be open), and the eye opens the event as
// the API sent it, with a copy button. On a phone the address and the browser show only when a row is
// open. Props: label, events, rowKey (the field that names a row), opened (the
// screen's state of open row keys, kept there so that a new query does not close them), marked (the key of a row to
// highlight), broken (the key of the chain's first broken row), users and roles (of GET /api/users and
// /api/roles, when the viewer may read them), onAddress(address) (leave out to show plain text).
import { Fragment, useId, useMemo, useState } from 'react';
import { actorLabel, addressOf, changes, program, sentence } from '../../lib/audit.js';
import { absolute, stamp } from '../../lib/time.js';
import { Chip } from '../../ui/Chip.jsx';
import { CopyButton } from '../../ui/Copy.jsx';
import { Dialog } from '../../ui/Dialog.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { IconButton } from '../../ui/IconButton.jsx';
import { Table } from '../../ui/Table.jsx';
import { Details } from './Details.jsx';

const short = (s) => (s.length > 60 ? `${s.slice(0, 60)}…` : s);

function RawJson({ event: e, onClose }) {
  const raw = JSON.stringify(e, null, 2);
  return (
    <Dialog title={`Raw JSON, event ${e.id}`} size="lg" onClose={onClose} tools={<CopyButton row text={raw} label="Copy JSON" />}>
      <pre tabIndex={0} aria-label="Raw JSON" className="rounded-ctl bg-log px-3.5 py-3 leading-relaxed whitespace-pre-wrap text-log-ink [overflow-wrap:anywhere]">
        {raw}
      </pre>
    </Dialog>
  );
}

export function Events({ label, events, rowKey, opened: [open, setOpen], marked, broken, users = [], roles = [], onAddress }) {
  const [json, setJson] = useState(null); // the event whose raw JSON is open
  const base = useId();
  const byId = useMemo(() => new Map(users.map((u) => [String(u.id), u])), [users]);
  const userName = (id) => byId.get(id)?.displayName || byId.get(id)?.username || '';
  const roleName = (id) => roles.find((r) => r.id === id)?.name ?? id;
  const toggle = (key) =>
    setOpen((s) => {
      const t = new Set(s);
      t.has(key) ? t.delete(key) : t.add(key);
      return t;
    });
  const wide = (text) => ({ label: text, className: 'max-sm:hidden' });
  return (
    <>
      <Table label={label} scroll={false} head={['Time', 'Who', 'What happened', wide('Address'), wide('Browser or program'), 'JSON']}>
        {events.map((e) => {
          const key = e[rowKey];
          const shown = open.has(key);
          const panelId = `${base}-${key}`;
          const { text, target } = sentence(e, userName);
          const [first, ...more] = changes(e);
          const address = addressOf(e);
          return (
            <Fragment key={key}>
              <tr className={`[&>td]:align-top! [&>th]:align-top! ${shown || key === marked ? '[&>*]:bg-live-tint' : ''}`}>
                <td className="text-sm text-ink-2 sm:whitespace-nowrap">
                  <time dateTime={e.at} title={absolute(e.at)}>
                    {stamp(e.at)}
                  </time>
                </td>
                <th scope="row" className="text-left">
                  {actorLabel(e)}
                  {e.actorName && e.actorName !== e.actor && <span className="block text-xs font-normal text-ink-2">{e.actor}</span>}
                </th>
                <td>
                  <button type="button" aria-expanded={shown} aria-controls={shown ? panelId : undefined} className="text w-full items-start justify-start text-left font-normal whitespace-normal no-underline hover:underline max-sm:min-h-11" onClick={() => toggle(key)}>
                    <span className="mt-0.5">
                      <Glyph name={shown ? 'chevron' : 'next'} size={14} />
                    </span>
                    <span className="min-w-0 [overflow-wrap:anywhere]">
                      <span className={e.failed ? 'text-bad' : undefined}>
                        {text}
                        {target && ' '}
                        {target && <strong className="font-semibold">{target}</strong>}
                      </span>
                      {first && (
                        <span className="block text-xs text-ink-2">
                          {first.field}: <span className="font-mono">{short(first.before)}</span> to <span className="font-mono text-ink">{short(first.after)}</span>
                          {more.length > 0 && `, and ${more.length} more`}
                        </span>
                      )}
                    </span>
                  </button>
                  {key === broken && <Chip lamp="failed">First break</Chip>}
                </td>
                <td className="max-sm:hidden">
                  {address && onAddress ? (
                    <button type="button" className="text font-mono text-[12.5px] font-normal underline decoration-ink-2 underline-offset-[3px]" aria-label={`Show only ${address}`} onClick={() => onAddress(address)}>
                      {address}
                    </button>
                  ) : (
                    <span className="font-mono text-[12.5px]">{address}</span>
                  )}
                </td>
                <td className="text-ink-2 max-sm:hidden">{program(e.data?.userAgent)}</td>
                <td className="w-px">
                  <IconButton icon="view" label={`View the raw JSON of event ${e.id}`} onClick={() => setJson(e)} />
                </td>
              </tr>
              {shown && (
                <tr>
                  <td colSpan={6} className="bg-tint">
                    <Details event={e} id={panelId} user={e.actor && users.find((u) => u.username === e.actor)} roleName={roleName} />
                  </td>
                </tr>
              )}
            </Fragment>
          );
        })}
      </Table>
      {json && <RawJson event={json} onClose={() => setJson(null)} />}
    </>
  );
}
