// SPDX-License-Identifier: Apache-2.0
//
// ApprovalDialog: Approve & Release or Reject one approval, with a comment
// (docs/environments-and-approvals.md section 7). Reject needs a comment, as the server does.
// Props: approval (an item of GET /api/approvals), decision ('approve' or 'reject'), onClose,
// onDone(answer): called with the decided approval on success (the dialog then closes), and with
// null after a 403 or 409, while the dialog shows the server's message, so the list reloads at once (KTD16).
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction } from '../hooks.js';
import { Dialog } from './Dialog.jsx';
import { Field } from './Field.jsx';

export function ApprovalDialog({ approval: a, decision, onClose, onDone }) {
  const [comment, setComment] = useState('');
  const action = useAction();
  const approve = decision === 'approve';
  const label = approve ? 'Approve & Release' : 'Reject';

  const submit = async () => {
    const done = await action.run(async () => {
      try {
        return await api(`/api/approvals/${a.id}/${decision}`, { method: 'POST', body: { comment } });
      } catch (err) {
        if (err.status === 403 || err.status === 409) onDone(null);
        throw err;
      }
    });
    if (done) {
      onDone(done.value);
      onClose();
    }
  };

  return (
    <Dialog title={label} onClose={onClose} onSubmit={submit} submitLabel={label} busy={action.busy} error={action.error} danger={!approve}>
      <p className="decide-subject">
        {a.pipeline} {a.buildNumber}, {a.environment ? `environment ${a.environment}` : `job ${a.job}`}, stage {a.stage}
      </p>
      <Field label="Comment" hint={approve ? 'Optional. The audit log keeps it.' : 'Required. Say why this release stops.'}>
        <textarea rows={3} value={comment} required={!approve} onChange={(e) => setComment(e.target.value)} />
      </Field>
    </Dialog>
  );
}
