// SPDX-License-Identifier: Apache-2.0
//
// Details: the opened row of the Audit log (docs/web-ui.md section 15): the account of the person who
// did it, as it is now; each changed field before and after; the way the request took to the server;
// and the rest of the event's data. Each part shows only when the event carries it: rows written
// before 2026-12-16 hold less. Props: event (an audit row), id (the element id the row's button names
// in aria-controls), user (the actor's row of GET /api/users, when the viewer may read it), roleName.
import { absolute, dateOf, dayOf } from '../../lib/time.js';
import { changes, facts, program, route } from '../../lib/audit.js';
import { Table } from '../../ui/Table.jsx';

const CODE = 'font-mono text-[12.5px] [overflow-wrap:anywhere]';

// About: the account now. The API tells the second factor and the last sign-in only to a viewer who
// may edit users or reset passwords, so those two can be missing.
function About({ user: u, roleName }) {
  const twoStep = u.mfaEnrolledAt ? `On since ${dateOf(Date.parse(u.mfaEnrolledAt))}` : u.recoveryCodesLeft != null && 'Off';
  const rows = [
    ['Roles', u.roles.map((r) => `${roleName(r.role)}${r.project == null ? ', everywhere' : ` in ${r.project}`}`).join('; ') || 'No role'],
    ['Account', u.disabled ? 'Disabled' : 'Active'],
    ['Two-step', twoStep],
    ['Last sign-in', u.lastLoginAt && `${dayOf(u.lastLoginAt)}, ${u.lastLoginVia === 'oidc' ? 'single sign-on' : 'password'}`],
    ['Added', dateOf(Date.parse(u.createdAt))],
  ].filter(([, v]) => v);
  return (
    <section aria-label={`About ${u.displayName || u.username}`} className="rounded-ctl border border-rule bg-panel px-4 py-3.5">
      <h3 className="flex flex-wrap items-baseline gap-x-3 text-sm">
        <span className="font-bold">About {u.displayName || u.username}</span>
        {u.email && <span className="font-normal [overflow-wrap:anywhere]">{u.email}</span>}
        <span className="text-xs font-normal text-ink-2">The account as it is now.</span>
      </h3>
      <dl className="mt-2.5 grid grid-cols-[repeat(auto-fit,minmax(150px,1fr))] gap-x-5 gap-y-2 text-sm">
        {rows.map(([k, v]) => (
          <div key={k}>
            <dt className="text-xs text-ink-2">{k}</dt>
            <dd className="[overflow-wrap:anywhere]">{v}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

// Route: each address the request passed, in order, the one the server trusts marked in words and blue.
function Route({ hops }) {
  return (
    <section>
      <h3 className="mb-1.5 font-bold">Where it came from</h3>
      <ol aria-label="Where it came from" className="flex flex-wrap items-center gap-y-2">
        {[...hops, { address: 'Minzo server', note: 'Received the request' }].map((h, i) => (
          <li key={i} className="flex items-center">
            {i > 0 && (
              <svg width="34" height="10" viewBox="0 0 34 10" aria-hidden="true" className="shrink-0 text-ink-2">
                <path d="M3 5h26M25 1.5L29 5l-4 3.5" fill="none" stroke="currentColor" strokeWidth="1.5" />
              </svg>
            )}
            <div className={`rounded-ctl border px-3 py-1.5 ${h.trusted ? 'border-live bg-live-tint' : 'border-rule bg-panel'}`}>
              <span className={`block ${CODE} font-semibold`}>{h.address}</span>
              <span className="block text-xs text-ink-2">{h.note}</span>
            </div>
          </li>
        ))}
      </ol>
      {hops.some((h) => h.note === 'Reported by the sender') && (
        <p className="mt-1.5 text-[12.5px] text-ink-2">The blue address is the one to trust. The sender reported the ones before it, so treat them as a hint.</p>
      )}
    </section>
  );
}

export function Details({ event: e, id, user, roleName }) {
  const diff = changes(e);
  const hops = route(e);
  const rest = [
    ...facts(e),
    { name: 'Action', value: e.action },
    ...(e.data?.userAgent ? [{ name: 'Browser or program', value: program(e.data.userAgent) }] : []),
    { name: 'Time', value: absolute(e.at) },
    { name: 'Event', value: e.id },
    ...(e.seq ? [{ name: 'Sequence', value: e.seq }] : []),
  ];
  return (
    // w-0 with min-w-full: as wide as the table, and never a reason for it to grow
    <div id={id} className="flex w-0 min-w-full flex-col gap-5 px-2 py-2">
      {user && <About user={user} roleName={roleName} />}
      {diff.length > 0 && (
        <section>
          <h3 className="mb-1.5 font-bold">What changed</h3>
          <div className="rounded-ctl border border-rule bg-panel px-2">
            <Table label="What changed" head={['Field', 'Before', 'After']}>
              {diff.map((d, i) => (
                <tr key={i}>
                  <th scope="row" className="w-[28%] [overflow-wrap:anywhere]">
                    {d.field}
                  </th>
                  <td className={`w-[36%] ${CODE} ${d.kind === 'added' ? 'text-ink-2' : 'bg-bad-tint'}`}>{d.before}</td>
                  <td className={`w-[36%] ${CODE} ${d.kind === 'removed' ? 'text-ink-2' : 'bg-ok-tint'}`}>{d.after}</td>
                </tr>
              ))}
            </Table>
          </div>
        </section>
      )}
      {hops.length > 0 && <Route hops={hops} />}
      <section>
        <h3 className="mb-1.5 font-bold">Details</h3>
        <dl className="grid grid-cols-[minmax(0,9rem)_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-sm">
          {e.targetType === 'run' && (
            <>
              <dt className="text-ink-2">Run</dt>
              <dd>
                <a href={`/runs/${e.targetId}`}>Run {e.targetId}</a>
              </dd>
            </>
          )}
          {rest.map((f, i) => (
            <div key={i} className="contents">
              <dt className="text-ink-2 [overflow-wrap:anywhere]">{f.name}</dt>
              <dd className="[overflow-wrap:anywhere]">{f.value}</dd>
            </div>
          ))}
        </dl>
      </section>
    </div>
  );
}
