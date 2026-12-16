// SPDX-License-Identifier: Apache-2.0
//
// DeleteRun: the danger dialog of one run's delete, from the run row menus and the run page's menu.
// It reads the run's delete preview first, lists what is lost, and blocks on an unfinished run, a
// pin or redeploy runs made from it. No name to type: one run is a smaller loss than a pipeline.
// Props: run ({id, number}), onClose(done).
import { usePoll } from '../../hooks.js';
import { api } from '../../lib/api.js';
import { runDeletionBlocker, runDeletionItems } from '../../lib/pipelines.js';
import { bytes } from '../../lib/run.js';
import { CheckingDelete, DangerDelete } from '../../ui/DangerDelete.jsx';
import { Dialog } from '../../ui/Dialog.jsx';
import { useToast } from '../../ui/Toast.jsx';

export function DeleteRun({ run, onClose }) {
  const path = `/api/runs/${run.id}`;
  const preview = usePoll(() => api(`${path}/delete-preview`), undefined, [path]);
  const toast = useToast();
  if (preview.loading) return <CheckingDelete title={`Delete run #${run.number}`} label="Delete run" onClose={onClose} />;
  if (!preview.data) {
    return (
      <Dialog size="sm" title={`Delete run #${run.number}`} onClose={() => onClose(false)} error={preview.error}>
        <p>What the delete would remove could not be read.</p>
      </Dialog>
    );
  }
  return (
    <DangerDelete
      title={`Delete run #${run.number}`}
      items={runDeletionItems(preview.data, bytes)}
      blocker={runDeletionBlocker(preview.data)}
      path={path}
      label="Delete run"
      onClose={(done) => {
        if (done) toast(`Run #${run.number} deleted`);
        onClose(done);
      }}
    />
  );
}
