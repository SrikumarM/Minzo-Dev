// SPDX-License-Identifier: Apache-2.0
//
// DangerDelete: the dialog of a delete that destroys more than the object, such as a pipeline with
// its run history, a pool with its agents or a run with its logs. It lists what goes for good and
// says it cannot be undone. With name, its red button is enabled only once the name is typed
// exactly, and it sends DELETE path?force=true with {confirm: name}; without, it sends DELETE path.
// A blocker (such as unfinished runs) shows instead of the field and keeps the button disabled.
// Closes with onClose(true) when the object is deleted; a delete that other people must approve first
// shows DeleteRequested instead, which closes with onClose(false).
// Props: title, name (optional), items (the sentences of what is destroyed), blocker, path, label (submit), onClose.
import { useState } from 'react';
import { useAction } from '../hooks.js';
import { api } from '../lib/api.js';
import { ApprovalNotice } from './ApprovalNotice.jsx';
import { DeleteRequested, requested } from './DeleteRequested.jsx';
import { Dialog } from './Dialog.jsx';
import { Waiting } from './Dots.jsx';
import { Field } from './Field.jsx';

// CheckingDelete: the popup at once on Delete, while the server works out what the delete would
// remove. Its red button is off; the real confirmation then takes its place (Dialog's checking).
// Props: title, label (submit), onClose.
export function CheckingDelete({ title, label, onClose }) {
  return (
    <Dialog size="sm" title={title} onClose={() => onClose(false)} onSubmit={() => {}} submitLabel={label} submitDisabled checking danger>
      <p role="status">
        <Waiting>Checking what will be removed</Waiting>
      </p>
    </Dialog>
  );
}

export function DangerDelete({ title, name, items, blocker, path, label, onClose }) {
  const [typed, setTyped] = useState('');
  const [request, setRequest] = useState(null);
  const act = useAction();
  const submit = async () => {
    const call = () => (name ? api(`${path}?force=true`, { method: 'DELETE', body: { confirm: typed } }) : api(path, { method: 'DELETE' }));
    const done = await act.run(call);
    if (requested(done)) setRequest(requested(done));
    else if (done) onClose(true);
  };
  if (request) return <DeleteRequested request={request} onClose={() => onClose(false)} />;
  return (
    <Dialog
      title={title}
      onClose={() => onClose(false)}
      onSubmit={submit}
      submitLabel={label}
      busy={act.busy}
      submitDisabled={Boolean(blocker) || (name && typed !== name)}
      error={act.error}
      danger
    >
      <p className="font-semibold">This deletes for good:</p>
      <ul className="mb-3 list-disc pl-5 [&>li]:mb-1">
        {items.map((t) => (
          <li key={t}>{t}</li>
        ))}
      </ul>
      <p className="font-semibold text-bad">This cannot be undone.</p>
      {!blocker && <ApprovalNotice path={path} />}
      {blocker ? (
        <p role="alert" className="rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn">
          {blocker}
        </p>
      ) : (
        name && (
          <Field label={`Type ${name} to confirm`}>
            <input autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
          </Field>
        )
      )}
    </Dialog>
  );
}
