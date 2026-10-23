// SPDX-License-Identifier: Apache-2.0
//
// Audit log (docs/web-ui.md section 15): newest first, filtered by the server, except an action
// area (approval.*), which the SPA filters over the pages loaded so far.
import { Fragment, useState } from 'react';
import { api } from '../lib/api.js';
import { auditAction, auditRows } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';

const EMPTY = { actor: '', action: '', targetType: '', targetId: '', since: '', until: '' };

// query builds the server filters; datetime-local values are the browser's zone, sent as UTC.
function query(f) {
  const q = new URLSearchParams({ limit: '100' });
  const { action } = auditAction(f.action);
  for (const [k, v] of Object.entries({ actor: f.actor.trim(), action, targetType: f.targetType.trim(), targetId: f.targetId.trim() })) if (v) q.set(k, v);
  if (f.since) q.set('since', new Date(f.since).toISOString());
  if (f.until) q.set('until', new Date(f.until).toISOString());
  return q.toString();
}

function Target({ e }) {
  if (e.targetType === 'run') return <a href={`/runs/${e.targetId}`}>Run {e.targetId}</a>;
  if (e.targetType === 'approval') return <a href="/approvals">Approval {e.targetId}</a>;
  return `${e.targetType} ${e.targetId}`;
}

export default function Audit() {
  const [draft, setDraft] = useState(EMPTY);
  const [applied, setApplied] = useState(EMPTY);
  const qs = query(applied);
  const { area } = auditAction(applied.action);
  const first = usePoll(() => api(`/api/audit?${qs}`), 15000, [qs]);
  const [more, setMore] = useState({ qs: '', pages: [], cursor: null });
  const [shown, setShown] = useState(null);
  const act = useAction();
  const extra = more.qs === qs ? more : { pages: [], cursor: null };
  const next = extra.pages.length ? extra.cursor : first.data?.nextCursor;
  const rows = (d) => auditRows([d.items, ...extra.pages], area);
  const set = (k) => (e) => setDraft({ ...draft, [k]: e.target.value });

  const loadMore = async () => {
    const res = await act.run(() => api(`/api/audit?${qs}&cursor=${encodeURIComponent(next)}`));
    if (res) setMore({ qs, pages: [...extra.pages, res.value.items], cursor: res.value.nextCursor });
  };
  const moreButton = next && (
    <button type="button" disabled={act.busy} onClick={loadMore}>
      Load more
    </button>
  );
  const filtered = Object.values(applied).some(Boolean);

  return (
    <>
      <h1>Audit log</h1>
      <div className="sheet">
        <section className="panel" aria-label="Filters">
          <form
            className="filters"
            onSubmit={(e) => {
              e.preventDefault();
              setApplied(draft);
            }}
          >
            <Field label="Actor">
              <input value={draft.actor} onChange={set('actor')} />
            </Field>
            <Field label="Action" hint="An action, or an area such as approval.*">
              <input value={draft.action} onChange={set('action')} />
            </Field>
            <Field label="Target type">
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
            <div className="filter-buttons">
              <button type="submit">Apply filters</button>
              {filtered && (
                <button
                  type="button"
                  className="text"
                  onClick={() => {
                    setDraft(EMPTY);
                    setApplied(EMPTY);
                  }}
                >
                  Clear filters
                </button>
              )}
            </div>
          </form>
        </section>
        <Panel
          title="Events"
          poll={first}
          empty={(d) => rows(d).length === 0}
          emptyText={
            next ? 'No event in the loaded pages matches. Load more to search older events.' : filtered ? 'No events match these filters.' : 'No events yet.'
          }
          emptyAction={moreButton}
        >
          {(d) => (
            <>
              <Table label="Audit events" head={['Time', 'Actor', 'Action', 'Target', '']}>
                {rows(d).map((e) => (
                  <Fragment key={e.id}>
                    <tr>
                      <td>
                        <Time iso={e.at} />
                      </td>
                      <td>{e.actor ?? <span className="muted">system</span>}</td>
                      <td>{e.action}</td>
                      <td>
                        <Target e={e} />
                      </td>
                      <td className="actions-cell">
                        {e.data && (
                          <button type="button" className="text" aria-expanded={shown === e.id} onClick={() => setShown(shown === e.id ? null : e.id)}>
                            {shown === e.id ? 'Hide data' : 'Show data'}
                          </button>
                        )}
                      </td>
                    </tr>
                    {shown === e.id && (
                      <tr className="audit-data">
                        <td colSpan={5}>
                          <pre className="mono">{JSON.stringify(e.data, null, 2)}</pre>
                        </td>
                      </tr>
                    )}
                  </Fragment>
                ))}
              </Table>
              <div className="actions">{moreButton}</div>
              <Diagnostics error={act.error} />
            </>
          )}
        </Panel>
      </div>
    </>
  );
}
