// SPDX-License-Identifier: Apache-2.0
//
// Confirm: a danger dialog that sends one call and closes with onClose(true) when it succeeds,
// onClose(false) on Cancel, or after a delete that other people must approve first (DeleteRequested).
// Props: title, label (submit), path, method (default DELETE), text.
import { useState } from 'react';
import { useAction } from '../hooks.js';
import { api } from '../lib/api.js';
import { ApprovalNotice } from './ApprovalNotice.jsx';
import { DeleteRequested, requested } from './DeleteRequested.jsx';
import { Dialog } from './Dialog.jsx';

export function Confirm({ title, label, path, method = 'DELETE', text, onClose }) {
  const [request, setRequest] = useState(null);
  const act = useAction();
  const submit = async () => {
    const done = await act.run(() => api(path, { method }));
    if (requested(done)) setRequest(requested(done));
    else if (done) onClose(true);
  };
  if (request) return <DeleteRequested request={request} onClose={() => onClose(false)} />;
  return (
    <Dialog size="sm" title={title} onClose={() => onClose(false)} onSubmit={submit} submitLabel={label} busy={act.busy} error={act.error} danger>
      <p className="mb-3">{text}</p>
      {method === 'DELETE' && <ApprovalNotice path={path} />}
    </Dialog>
  );
}
