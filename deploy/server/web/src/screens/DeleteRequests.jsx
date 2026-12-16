// SPDX-License-Identifier: Apache-2.0
//
// Delete requests (ADR 0069): the deletes that wait for other people's approval. Waiting lists each
// with what it would remove and, for a user who can decide it, Reject and Approve; the last approval
// deletes the object. Your own request shows Withdraw request. Closed is the history, and Settings says
// which deletes need approval and how many.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { everyPage } from '../lib/dashboard.js';
import { facts, kindLabel, kindWord, needed, requestStatus } from '../lib/deletions.js';
import { useAction, usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Dots } from '../ui/Dots.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { Icon } from '../ui/Icon.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';

const TABS = [
  { id: 'pending', label: 'Waiting' },
  { id: 'closed', label: 'Closed' },
  { id: 'settings', label: 'Settings' },
];

export default function DeleteRequests({ session }) {
  const [tab, setTab] = useState('pending');
  return (
    <>
      <PageHeader title="Delete requests" description="Deleting something important waits here until other people approve it. Then it is deleted automatically." />
      <Tabs label="Delete requests" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'settings' ? <Settings manage={session.can('deletions.manage')} /> : <Requests key={tab} status={tab} />}
    </>
  );
}

function Requests({ status }) {
  const poll = usePoll((signal) => everyPage(`/api/delete-requests?status=${status}`, signal), 15000, [status]);
  const [deciding, setDeciding] = useState(null); // {r, verb}
  const toast = useToast();
  const done = (text) => {
    setDeciding(null);
    if (!text) return;
    toast(text);
    poll.reload();
  };
  return (
    <>
      <Panel poll={poll} empty={(d) => d.items.length === 0} emptyText={status === 'pending' ? 'No delete waits for approval.' : 'No delete request has been closed yet.'}>
        {(d) => (
          <Pager items={d.items} pkey={`delete-requests-${status}`}>
            {(rows) => (
              <ul aria-label={status === 'pending' ? 'Waiting delete requests' : 'Closed delete requests'}>
                {rows.map((r) => (
                  <Request key={r.id} r={r} onDecide={(verb) => setDeciding({ r, verb })} />
                ))}
              </ul>
            )}
          </Pager>
        )}
      </Panel>
      {deciding && <Decide {...deciding} onClose={done} />}
    </>
  );
}

const WHY = {
  requester: 'You asked for this, so another person must decide.',
  no_permission: 'You may not decide delete requests.',
  already_decided: 'You approved this already.',
};

function Request({ r, onDecide }) {
  const pending = r.status === 'pending';
  const state = requestStatus(r.status);
  const gone = facts(r.details);
  return (
    <li className="flex flex-wrap items-start gap-x-6 gap-y-3 border-b border-rule px-1.5 py-3.5 last:border-b-0" aria-label={`Delete ${kindWord(r.kind)} ${r.name}`}>
      <div className="min-w-0 flex-[1_1_320px]">
        <p className="flex flex-wrap items-center gap-x-2 font-semibold [overflow-wrap:anywhere]">
          <Icon name={state.lamp} />
          {pending ? `Delete ${kindWord(r.kind)} ${r.name}` : `${state.label}: ${kindWord(r.kind)} ${r.name}`}
        </p>
        <p className="mt-0.5 text-sm text-ink-2">
          Requested by {r.requestedBy} <Time iso={r.requestedAt} />
          {r.project && r.kind !== 'project' && `, project ${r.project}`}
        </p>
        {gone.length > 0 && <p className="mt-0.5 text-sm text-ink-2">Goes with it: {gone.join(', ')}</p>}
        {pending && (
          <p className="mt-0.5 text-sm text-ink-2">
            {needed(r)}, expires <Time iso={r.expiresAt} />
          </p>
        )}
        {r.decisions.map((x) => (
          <p key={x.user} className="mt-0.5 text-sm text-ink-2 [overflow-wrap:anywhere]">
            {x.decision === 'approve' ? 'Approved' : 'Rejected'} by {x.user} <Time iso={x.at} />
            {x.comment && `: “${x.comment}”`}
          </p>
        ))}
        {pending && !r.canApprove && <p className="mt-0.5 text-sm text-ink-2">{WHY[r.cannotApproveReason]}</p>}
      </div>
      {(r.canApprove || r.canCancel) && (
        <div className="flex flex-wrap gap-2">
          {r.canCancel && (
            <button type="button" onClick={() => onDecide('cancel')}>
              Withdraw request
            </button>
          )}
          {r.canApprove && (
            <>
              <button type="button" onClick={() => onDecide('reject')}>
                Reject
              </button>
              <button type="button" className="danger" onClick={() => onDecide('approve')}>
                Approve delete
              </button>
            </>
          )}
        </div>
      )}
    </li>
  );
}

// Decide asks once more. The last approval is the delete itself, so it says so.
function Decide({ r, verb, onClose }) {
  const [comment, setComment] = useState('');
  const act = useAction();
  const what = `${kindWord(r.kind)} ${r.name}`;
  const last = r.minApprovals - r.approvals === 1;
  const submit = async () => {
    const answer = await act.run(() => api(`/api/delete-requests/${r.id}/${verb}`, { method: 'POST', body: verb === 'cancel' ? undefined : { comment } }));
    if (!answer) return;
    const { status } = answer.value;
    onClose({ deleted: `Deleted ${what}`, pending: `Approved. ${needed(answer.value)}`, rejected: `Rejected the delete of ${what}`, canceled: 'Request withdrawn' }[status] ?? status);
  };
  const words = {
    approve: [`Approve the delete of ${what}?`, 'Approve delete'],
    reject: [`Reject the delete of ${what}?`, 'Reject'],
    cancel: [`Withdraw the request to delete ${what}?`, 'Withdraw request'],
  }[verb];
  return (
    <Dialog size="sm" title={words[0]} onClose={() => onClose(null)} onSubmit={submit} submitLabel={words[1]} busy={act.busy} submitDisabled={verb === 'reject' && !comment.trim()} error={act.error} danger={verb === 'approve'}>
      {verb === 'approve' && (
        <p className={last ? 'mb-3 font-semibold text-bad' : 'mb-3'}>
          {last ? `This is the last approval: the ${kindWord(r.kind)} is deleted at once. This cannot be undone.` : 'Other people must still approve it before it is deleted.'}
        </p>
      )}
      {verb === 'cancel' && <p>Nothing is deleted. You can ask again later.</p>}
      {verb !== 'cancel' && (
        <Field label="Comment" hint={verb === 'reject' ? 'Say why. The person who asked sees it.' : 'Optional.'}>
          <textarea rows={3} value={comment} onChange={(e) => setComment(e.target.value)} />
        </Field>
      )}
    </Dialog>
  );
}

// Settings is also the Delete approval tab of Organization preferences.
export function Settings({ manage }) {
  const poll = usePoll(() => api('/api/delete-requests/settings'), null);
  return <Panel poll={poll}>{(d) => <SettingsForm key={JSON.stringify(d)} d={d} manage={manage} reload={poll.reload} />}</Panel>;
}

const COUNTS = [
  ['0', 'Off, delete at once'],
  ['1', '1 approval'],
  ['2', '2 approvals'],
  ['3', '3 approvals'],
];

function SettingsForm({ d, manage, reload }) {
  const [approvals, setApprovals] = useState(String(d.approvals));
  const [kinds, setKinds] = useState(d.kinds);
  const act = useAction();
  const toast = useToast();
  const save = async (e) => {
    e.preventDefault();
    if (!(await act.run(() => api('/api/delete-requests/settings', { method: 'PUT', body: { approvals: Number(approvals), kinds } })))) return;
    toast('Delete approval saved');
    reload();
  };
  return (
    <form onSubmit={save} noValidate className="max-w-[560px]">
      <p className="mb-4 max-w-[72ch] text-sm text-ink-2">
        Roles with the permission “Approve or reject other people&apos;s delete requests” decide. Nobody approves their own request. When fewer people can approve than you choose here, all of them
        must; when nobody else can, the delete runs at once.
      </p>
      {d.otherApprovers === 0 && (
        <p className="mb-4 rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn">You are the only person who can approve deletes, so your own deletes run at once. Add a second administrator, or give another user a role with the permission above.</p>
      )}
      <Field label="Approvals needed">
        <select value={approvals} onChange={(e) => setApprovals(e.target.value)} disabled={!manage || act.busy}>
          {COUNTS.map(([n, label]) => (
            <option key={n} value={n}>
              {label}
            </option>
          ))}
        </select>
      </Field>
      <fieldset disabled={!manage || act.busy || approvals === '0'} className="mt-1">
        <legend className="mb-2 text-sm font-semibold">Deletes that need approval</legend>
        {d.available.map((k) => (
          <label key={k} className={CHECK}>
            <input type="checkbox" checked={kinds.includes(k)} onChange={(e) => setKinds(e.target.checked ? [...kinds, k] : kinds.filter((x) => x !== k))} />
            {kindLabel(k)}
          </label>
        ))}
      </fieldset>
      <Diagnostics error={act.error} />
      {manage && (
        <button type="submit" className="primary mt-2" disabled={act.busy}>
          {act.busy && <Dots />}
          Save
        </button>
      )}
    </form>
  );
}
