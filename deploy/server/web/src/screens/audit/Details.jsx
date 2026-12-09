// SPDX-License-Identifier: Apache-2.0
//
// Details: the opened row of the Audit log (docs/web-ui.md section 15): who did what to what and
// when, the changes as a before/after table when the event carries an old/new pair, the other data
// as a field/value table, and the raw JSON with a copy button. Props: event (an audit row), id (the
// element id the row's button names in aria-controls).
import { absolute } from '../../lib/time.js';
import { auditDetails, shown } from '../../lib/audit.js';
import { CopyButton } from '../../ui/Copy.jsx';
import { Table } from '../../ui/Table.jsx';

const CODE = 'font-mono text-[12.5px] [overflow-wrap:anywhere]';
const KIND = {
  changed: ['Changed', 'text-warn'],
  added: ['Added', 'text-ok'],
  removed: ['Removed', 'text-bad'],
};

export function Details({ event: e, id }) {
  const { diff, fields } = auditDetails(e.data);
  const raw = JSON.stringify(e.data ?? {}, null, 2);
  return (
    <div id={id} className="grid gap-x-8 gap-y-5 py-2 lg:grid-cols-[minmax(0,20rem)_minmax(0,1fr)]">
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] content-start gap-x-4 gap-y-1.5 text-sm">
        <dt className="text-ink-2">Event</dt>
        <dd className={CODE}>{e.id}</dd>
        <dt className="text-ink-2">Time</dt>
        <dd>
          {absolute(e.at)}
          <span className={`block ${CODE} text-ink-2`}>{e.at}</span>
        </dd>
        <dt className="text-ink-2">Actor</dt>
        <dd>{e.actor ?? 'system'}</dd>
        <dt className="text-ink-2">Action</dt>
        <dd className={CODE}>{e.action}</dd>
        <dt className="text-ink-2">Target</dt>
        <dd className={CODE}>
          {e.targetType} {e.targetId}
        </dd>
      </dl>
      <div className="min-w-0">
        {diff && (
          <div className="mb-4">
            <h3 className="mb-1.5 font-bold">Changes</h3>
            {diff.length === 0 ? (
              <p className="text-ink-2">The old and new values are the same.</p>
            ) : (
              <Table label="Changes" head={['Field', 'Change', 'Before', 'After']}>
                {diff.map((d) => (
                  <tr key={d.path}>
                    <td className={CODE}>{d.path}</td>
                    <td className={`font-semibold whitespace-nowrap ${KIND[d.kind][1]}`}>{KIND[d.kind][0]}</td>
                    <td className={`${CODE} ${d.kind === 'removed' || d.kind === 'changed' ? 'bg-bad-tint' : ''}`}>{shown(d.before)}</td>
                    <td className={`${CODE} ${d.kind === 'added' || d.kind === 'changed' ? 'bg-ok-tint' : ''}`}>{shown(d.after)}</td>
                  </tr>
                ))}
              </Table>
            )}
          </div>
        )}
        {fields.length > 0 && (
          <div className="mb-4">
            <h3 className="mb-1.5 font-bold">{diff ? 'Other details' : 'Details'}</h3>
            <Table label="Event details" head={['Field', 'Value']}>
              {fields.map((f) => (
                <tr key={f.path}>
                  <td className={CODE}>{f.path}</td>
                  <td className={CODE}>{shown(f.value)}</td>
                </tr>
              ))}
            </Table>
          </div>
        )}
        {!diff && fields.length === 0 && <p className="mb-4 text-ink-2">This event carries no extra details.</p>}
        <details>
          <summary className="inline-flex cursor-pointer items-center font-semibold max-sm:min-h-11">Raw JSON</summary>
          <pre tabIndex={0} aria-label="Raw JSON" className="mt-2 max-h-[360px] overflow-auto rounded-ctl bg-log px-3.5 py-3 leading-relaxed whitespace-pre-wrap break-all text-log-ink">
            {raw}
          </pre>
          <p className="mt-2">
            <CopyButton text={raw} label="Copy raw JSON" />
          </p>
        </details>
      </div>
    </div>
  );
}
