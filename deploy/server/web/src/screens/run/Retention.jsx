// SPDX-License-Identifier: Apache-2.0
//
// Retention of the run page (ADR 0026): the info bar under the header and the dialog listing every
// lease of a run. A lease is a reason the run keeps its artifacts and logs; the server lists them in
// priority order with GET /api/runs/{id}/leases.
//   <RetentionBanner leases onView />  the first lease's label, "View retention leases" opens the dialog;
//     nothing when the run is not retained.
//   <LeasesDialog runId title onClose onChange />  every lease, Release on the caller's own pin, a
//     Retain control on a finished run (runs.retain), and the pruning sentence. onChange runs after a
//     retain or a release. The pipeline page (U6) uses it too, so it reads the run itself.
import { useState } from 'react';
import { Info } from 'lucide-react';
import { api } from '../../lib/api.js';
import { myPin, retentionText, sortLeases } from '../../lib/run.js';
import { useAction, usePoll, useSession } from '../../hooks.js';
import { Dialog } from '../../ui/Dialog.jsx';
import { Dots } from '../../ui/Dots.jsx';
import { Field } from '../../ui/Field.jsx';
import { Time } from '../../ui/Time.jsx';
import { useToast } from '../../ui/Toast.jsx';
import { ListSkeleton } from '../../ui/Skeleton.jsx';

export function RetentionBanner({ leases, onView }) {
  const text = retentionText(leases);
  if (!text) return null;
  return (
    <div className="mb-5 flex flex-wrap items-center justify-between gap-x-4 gap-y-2.5 rounded-panel border border-rule bg-panel px-4 py-3 shadow-card">
      <p className="flex min-w-0 items-center gap-3">
        <Info size={18} strokeWidth={1.75} aria-hidden="true" className="shrink-0 text-live" />
        <span className="min-w-0 [overflow-wrap:anywhere]">{text}</span>
      </p>
      <button type="button" onClick={onView}>
        View retention leases
      </button>
    </div>
  );
}

const KIND = { pin: 'Pin', environment: 'Environment', environment_keep: 'Kept release', redeploy_source: 'Redeploy', pinned_resource: 'Resource', recent: 'Recent runs' };

export function LeasesDialog({ runId, title, onClose, onChange }) {
  const session = useSession();
  const toast = useToast();
  const data = usePoll(async () => ({ run: await api(`/api/runs/${runId}`), leases: await api(`/api/runs/${runId}/leases`) }), null, [runId]);
  const [note, setNote] = useState('');
  const act = useAction();
  const { run, leases } = data.data ?? {};
  const canRetain = run && run.status === 'completed' && session.can('runs.retain', run.project) && !myPin(leases, session.me.id);

  const done = async (call, text, name) => {
    if (!(await act.run(call, name))) return;
    toast(text);
    setNote('');
    data.reload();
    onChange?.();
  };
  const retain = () => done(() => api(`/api/runs/${runId}/leases`, { method: 'POST', body: note.trim() ? { note: note.trim() } : {} }), 'Run retained', 'retain');
  const release = (l) => done(() => api(`/api/runs/${runId}/leases/${l.id}`, { method: 'DELETE' }), 'Pin released', l.id);

  let body;
  if (data.error) body = <p role="alert" className="text-bad">{data.error.message}</p>;
  else if (!leases) body = <ListSkeleton rows={3} />;
  else
    body = (
      <>
        {leases.items.length === 0 ? (
          <p className="text-ink-2">No lease holds this run. Its artifacts follow the pruning period.</p>
        ) : (
          <ul className="border-t border-rule" aria-label="Retention leases">
            {sortLeases(leases.items).map((l, i) => (
              <li key={l.id ?? `${l.kind}${i}`} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-rule py-3">
                <div className="min-w-0 flex-1">
                  <p className="font-semibold [overflow-wrap:anywhere]">{l.label}</p>
                  <p className="text-sm text-ink-2 [overflow-wrap:anywhere]">
                    {KIND[l.kind] ?? l.kind}
                    {l.createdBy && l.createdAt && (
                      <>
                        , by {l.createdBy} <Time iso={l.createdAt} />
                      </>
                    )}
                    {l.note && `: ${l.note}`}
                    {l.holderRunId && (
                      <>
                        {' '}
                        <a href={`/runs/${l.holderRunId}`}>Open run {l.holder}</a>
                      </>
                    )}
                  </p>
                </div>
                {l.releasable && (
                  <button type="button" onClick={() => release(l)} disabled={act.busy} aria-label={`Release the pin of ${l.createdBy}`}>
                    {act.busy === l.id && <Dots />}
                    Release
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        <p className="mt-3 text-sm text-ink-2">Artifacts are pruned {leases.retentionDays} days after a run unless a lease holds it.</p>
        {canRetain && (
          <div className="mt-4 border-t border-rule pt-4">
            <Field label="Note" hint="Optional, up to 200 characters. Say why the run is kept.">
              <input
                maxLength={200}
                value={note}
                onChange={(e) => setNote(e.target.value)}
                onKeyDown={(e) => e.key === 'Enter' && (e.preventDefault(), act.busy || retain())}
              />
            </Field>
            <button type="button" className="primary" onClick={retain} disabled={act.busy}>
              {act.busy === 'retain' && <Dots />}
              Retain
            </button>
          </div>
        )}
      </>
    );
  return (
    <Dialog title="Retention leases" onClose={onClose} error={act.error}>
      {title && <p className="font-semibold [overflow-wrap:anywhere]">{title}</p>}
      {body}
    </Dialog>
  );
}
