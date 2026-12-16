// SPDX-License-Identifier: Apache-2.0
//
// Confirm: a danger dialog that sends one call and closes with onClose(true) when it succeeds,
// onClose(false) on Cancel, or after a change that other people must approve first (Dialog shows that).
// Props: title, label (submit), path, method (default DELETE), text.
import { useAction } from '../hooks.js';
import { api } from '../lib/api.js';
import { ApprovalNotice } from './ApprovalNotice.jsx';
import { Dialog } from './Dialog.jsx';

export function Confirm({ title, label, path, method = 'DELETE', text, onClose }) {
  const act = useAction();
  const submit = async () => {
    if (await act.run(() => api(path, { method }))) onClose(true);
  };
  return (
    <Dialog size="sm" title={title} onClose={() => onClose(false)} onSubmit={submit} submitLabel={label} busy={act.busy} error={act.error} danger>
      <p className="mb-3">{text}</p>
      <ApprovalNotice path={path} method={method} />
    </Dialog>
  );
}
