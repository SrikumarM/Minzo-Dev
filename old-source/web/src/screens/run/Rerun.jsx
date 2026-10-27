// SPDX-License-Identifier: Apache-2.0
//
// Rerun: the confirmation of a stage rerun (design 6.2, 6.4). POST /api/runs/{id}/stages/{name}/rerun
// with the mode (stage, failed or all). A stage that deploys says that its approval and lock checks
// run again. A refusal (409 run_not_finished, stage_not_rerunnable, no_failed_jobs, rerun_in_progress,
// plan_unavailable...) closes the dialog and shows the server's message as a toast, since the run
// has most likely moved on. Props: runId, stage (name), mode, label (the button's), environments
// (names the stage deploys to), onClose, onDone (after the 202, to read the run again).
import { useState } from 'react';
import { api } from '../../lib/api.js';
import { named } from '../../lib/run.js';
import { Dialog } from '../../ui/Dialog.jsx';
import { useToast } from '../../ui/Toast.jsx';

const WHAT = {
  stage: 'Run this stage again with all of its jobs.',
  all: 'Run every job of this stage again.',
  failed: 'Run the failed jobs of this stage again. Jobs that succeeded keep their result.',
};

export function RerunDialog({ runId, stage, mode, label, environments, onClose, onDone }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const toast = useToast();
  const submit = async () => {
    setBusy(true);
    try {
      const res = await api(`/api/runs/${runId}/stages/${encodeURIComponent(stage)}/rerun`, { method: 'POST', body: { mode } });
      toast(`Rerunning ${named(stage)} as attempt ${res.stage.attempt}`);
    } catch (err) {
      if (err.status < 400 || err.status >= 500) {
        setBusy(false);
        return setError(err); // a network or server error: keep the dialog to retry
      }
      toast(err.message);
    }
    onDone();
    onClose();
  };
  return (
    <Dialog size="sm" title={`${label}?`} onClose={onClose} onSubmit={submit} submitLabel={label} busy={busy} error={error}>
      <p>{WHAT[mode]} The run reopens as a new attempt, and the earlier attempt stays in its history.</p>
      {environments.length > 0 && (
        <p>
          Approval and lock checks of the environment run again. It deploys to <b>{environments.join(', ')}</b>.
        </p>
      )}
    </Dialog>
  );
}
