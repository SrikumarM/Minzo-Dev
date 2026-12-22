// SPDX-License-Identifier: Apache-2.0
//
// Review: the run page's side panel "Waiting for review" (plan R83, R84). It groups the run's
// pending approvals by environment (a manual approval by its job); each shows its progress and,
// when the user can decide it, a comment box with Reject and Approve (Resume for a ManualPause@1
// step's pause). A refused decision keeps the panel open with the server's message, and every
// decision makes the run poll again at once. Below, the run's decided approvals with decider, time
// and comment. The approve and reject calls and
// canApprove are the server's one eligibility rule (KTD16).
// Props: project (the run's), approvals (every approval of the run, from its poll), onClose,
// onDecided (polls the run again).
import { useState } from 'react';
import { api } from '../../lib/api.js';
import { approvalStatus, approvalWords, everyPage } from '../../lib/dashboard.js';
import { projectPath } from '../../lib/router.js';
import { approvalReason } from '../../lib/status.js';
import { usePoll, useSession } from '../../hooks.js';
import { Dialog } from '../../ui/Dialog.jsx';
import { Dots } from '../../ui/Dots.jsx';
import { Field } from '../../ui/Field.jsx';
import { Icon } from '../../ui/Icon.jsx';
import { Time } from '../../ui/Time.jsx';
import { useToast } from '../../ui/Toast.jsx';

const where = (a) => a.environment || (a.secureFile ? `secure file ${a.secureFile}` : `job ${a.job}`);

export function Review({ project, approvals, onClose, onDecided }) {
  const session = useSession();
  // The environment links need the environments' ids, which only environments.view may read.
  const envs = usePoll(
    () => (session.can('environments.view', project) ? everyPage(`/api/environments?project=${encodeURIComponent(project)}`) : null),
    null,
    [project],
  );
  const [refused, setRefused] = useState(null);
  const pending = approvals.filter((a) => a.status === 'pending');
  const decided = approvals.filter((a) => a.status !== 'pending');
  const groups = Map.groupBy(pending, where);
  const envLink = (name) => {
    const env = envs.data?.items.find((e) => e.name === name);
    return env ? <a href={projectPath(project, `/environments/${env.id}`)}>{name}</a> : name;
  };
  return (
    <Dialog title="Waiting for review" onClose={onClose} error={refused}>
      {pending.length === 0 && <p className="text-ink-2">No approval of this run waits for a decision.</p>}
      {[...groups].map(([name, list]) => (
        <section key={name} className="mb-6 border-t border-rule" aria-label={`Approvals for ${name}`}>
          {list.map((a) => (
            <Pending
              key={a.id}
              a={a}
              target={a.environment ? envLink(a.environment) : a.secureFile ? `Secure file ${a.secureFile}` : `Job ${a.job}`}
              onStart={() => setRefused(null)}
              onRefused={setRefused}
              onDecided={onDecided}
            />
          ))}
        </section>
      ))}
      {decided.length > 0 && (
        <section aria-labelledby="decided-approvals">
          <h3 id="decided-approvals" className="mb-2 text-[14.5px] font-bold">
            Decided
          </h3>
          <ul className="border-t border-rule" aria-label="Decided approvals">
            {decided.map((a) => (
              <Decided key={a.id} a={a} />
            ))}
          </ul>
        </section>
      )}
    </Dialog>
  );
}

function Pending({ a, target, onStart, onRefused, onDecided }) {
  const [comment, setComment] = useState('');
  const [busy, setBusy] = useState(false);
  const toast = useToast();
  const words = approvalWords(a);
  const decide = async (decision) => {
    onStart();
    setBusy(decision);
    try {
      await api(`/api/approvals/${a.id}/${decision}`, { method: 'POST', body: { comment } });
      toast(`${decision === 'approve' ? words.approved : 'Rejected'} ${a.buildNumber} for ${where(a)}`);
    } catch (err) {
      onRefused(err); // the panel keeps it: the reload may move this approval to Decided
    }
    setBusy(false);
    onDecided();
  };
  return (
    <article className="border-b border-rule py-3.5" aria-label={`Approval for ${where(a)}`}>
      <h3 className="flex flex-wrap items-center gap-x-2 text-[14.5px] font-bold">
        <Icon name="held" />
        {words.title}
        <span className="font-semibold">{target}</span>
      </h3>
      <p className="mt-0.5 text-sm text-ink-2">
        {words.waiting}, stage {a.stage}, expires <Time iso={a.expiresAt} />
      </p>
      {a.instructions && <p className="mt-2 border-l-[3px] border-rule pl-2.5 text-sm text-ink-2 whitespace-pre-wrap">{a.instructions}</p>}
      {a.canApprove ? (
        <>
          <div className="mt-2.5">
            <Field label="Comment" hint="Optional to approve, needed to reject. The audit log keeps it.">
              <textarea rows={3} value={comment} onChange={(e) => setComment(e.target.value)} />
            </Field>
          </div>
          <div className="mt-2.5 flex flex-wrap items-center gap-2">
            <button type="button" className="danger" onClick={() => decide('reject')} disabled={busy}>
              {busy === 'reject' && <Dots />}
              Reject
            </button>
            <button type="button" className="primary" onClick={() => decide('approve')} disabled={busy}>
              {busy === 'approve' && <Dots />}
              {words.approve}
            </button>
          </div>
        </>
      ) : (
        <p className="mt-2 text-sm text-ink-2">{approvalReason(a.cannotApproveReason)}</p>
      )}
    </article>
  );
}

function Decided({ a }) {
  const words = approvalWords(a);
  const { label, lamp } = approvalStatus(a.status);
  return (
    <li className="border-b border-rule py-3.5">
      <p className="flex items-center gap-2 font-semibold">
        <Icon name={lamp} />
        <span>
          {a.status === 'approved' ? words.approved : label}, {where(a)}
        </span>
      </p>
      {(a.decisions ?? []).map((d, i) => (
        <p key={i} className="mt-0.5 text-sm text-ink-2">
          {d.decision === 'approve' ? words.approved : 'Rejected'} by {d.user} <Time iso={d.at} />
          {d.comment && `: “${d.comment}”`}
        </p>
      ))}
    </li>
  );
}
