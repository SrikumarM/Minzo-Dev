// SPDX-License-Identifier: Apache-2.0
//
// Approval requests (ADR 0071): the changes that wait for other people's approval. Waiting lists each
// with what it would do and, for a user who can decide it, Reject and Approve; the last approval makes
// the change. Your own request shows Withdraw request. Closed is the history, where the person who
// asked reads a one-time password or token the change made. Without requests.view the list holds the
// user's own requests. ApprovalSettings is the screen that says which changes need approval and how many.
import { useState } from 'react';
import { absolute } from '../lib/time.js';
import { api } from '../lib/api.js';
import { everyPage } from '../lib/dashboard.js';
import { detailsOf, goesWith, groupsOf, needed, requestStatus, secretOf, titleOf } from '../lib/requests.js';
import { useAction, usePoll } from '../hooks.js';
import { ShownOnce } from '../ui/Copy.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Empty } from '../ui/Empty.jsx';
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
];

export default function ApprovalRequests() {
  const [tab, setTab] = useState('pending');
  return (
    <>
      <PageHeader title="Approval requests" description="An important change waits here until other people approve it. Then it happens automatically." />
      <Tabs label="Approval requests" tabs={TABS} value={tab} onChange={setTab} />
      <Requests key={tab} status={tab} />
    </>
  );
}

function Requests({ status }) {
  const poll = usePoll((signal) => everyPage(`/api/approval-requests?status=${status}`, signal), status === 'pending' ? 15000 : null, [status]);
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
      <Panel poll={poll} empty={(d) => d.items.length === 0} emptyText={status === 'pending' ? 'No change waits for approval.' : 'No approval request has been closed yet.'}>
        {(d) => (
          <Pager items={d.items} pkey={`approval-requests-${status}`}>
            {(rows) => (
              <ul aria-label={status === 'pending' ? 'Waiting approval requests' : 'Closed approval requests'}>
                {rows.map((r) => (
                  <Request key={r.id} r={r} onDecide={(verb) => setDeciding({ r, verb })} reload={poll.reload} />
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
  no_permission: 'You may not decide approval requests.',
  already_decided: 'You approved this already.',
};

function Request({ r, onDecide, reload }) {
  const pending = r.status === 'pending';
  const state = requestStatus(r.status);
  const title = titleOf(r);
  const gone = goesWith(r);
  return (
    <li className="flex flex-wrap items-start gap-x-6 gap-y-3 border-b border-rule px-1.5 py-3.5 last:border-b-0" aria-label={title}>
      <div className="min-w-0 flex-[1_1_320px]">
        <p className="flex flex-wrap items-center gap-x-2 font-semibold [overflow-wrap:anywhere]">
          <Icon name={state.lamp} />
          {pending ? title : `${state.label}: ${title}`}
        </p>
        <p className="mt-0.5 text-sm text-ink-2">
          Requested by {r.requestedBy} <Time iso={r.requestedAt} />
          {r.project && !r.kind.startsWith('project.') && `, project ${r.project}`}
        </p>
        {gone.length > 0 && <p className="mt-0.5 text-sm text-ink-2">Goes with it: {gone.join(', ')}</p>}
        <Details rows={detailsOf(r)} />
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
      <div className="flex flex-wrap gap-2">
        {r.hasSecret && <Secret r={r} reload={reload} />}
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
            <button type="button" className={r.kind.endsWith('.delete') ? 'danger' : 'primary'} onClick={() => onDecide('approve')}>
              Approve
            </button>
          </>
        )}
      </div>
    </li>
  );
}

// Details is what the change sets, the old value beside the new one.
function Details({ rows }) {
  if (!rows.length) return null;
  return (
    <dl className="my-1.5 grid grid-cols-[auto_1fr] gap-x-4 gap-y-0.5 text-sm">
      {rows.map((d, i) => (
        <div key={i} className="contents">
          <dt className="text-ink-2">{d.field}</dt>
          <dd className="min-w-0 [overflow-wrap:anywhere]">
            {d.before !== undefined ? (
              <>
                <span className="text-ink-2">{d.before}</span> to <b>{d.after}</b>
              </>
            ) : (
              d.value
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}

// Secret reads the one-time password or the token that the approved change made. The server gives it
// to the person who asked, once.
function Secret({ r, reload }) {
  const [made, setMade] = useState(null);
  const act = useAction();
  const word = secretOf(r.kind);
  const read = async () => {
    const res = await act.run(() => api(`/api/approval-requests/${r.id}/secret`, { method: 'POST' }));
    if (res) setMade(res.value);
  };
  if (made) {
    const until = made.user?.oneTimePasswordExpiresAt ?? made.oneTimePasswordExpiresAt;
    return (
      <ShownOnce
        title={titleOf(r)}
        message={`This ${word} is shown only once: closing this dialog discards it.${until ? ` Hand it to ${r.name}. It works until ${absolute(until)}.` : ''}`}
        label={`${word === 'token' ? 'Token' : 'One-time password'} for ${r.name}`}
        value={made.oneTimePassword ?? made.token}
        onClose={() => {
          setMade(null);
          reload();
        }}
      />
    );
  }
  return (
    <div>
      <button type="button" className="primary" onClick={read} disabled={Boolean(act.busy)}>
        {act.busy && <Dots />}
        Show {word}
      </button>
      <Diagnostics error={act.error} />
    </div>
  );
}

// Decide asks once more. The last approval makes the change, so it says so.
function Decide({ r, verb, onClose }) {
  const [comment, setComment] = useState('');
  const act = useAction();
  const title = titleOf(r);
  const deletes = r.kind.endsWith('.delete');
  const last = r.minApprovals - r.approvals === 1;
  const submit = async () => {
    const answer = await act.run(() => api(`/api/approval-requests/${r.id}/${verb}`, { method: 'POST', body: verb === 'cancel' ? undefined : { comment } }));
    if (!answer) return;
    const { status } = answer.value;
    onClose({ done: `Done: ${title}`, pending: `Approved. ${needed(answer.value)}`, rejected: `Rejected: ${title}`, canceled: 'Request withdrawn' }[status] ?? status);
  };
  const label = { approve: 'Approve', reject: 'Reject', cancel: 'Withdraw request' }[verb];
  return (
    <Dialog size="sm" title={label} onClose={() => onClose(null)} onSubmit={submit} submitLabel={label} busy={act.busy} submitDisabled={verb === 'reject' && !comment.trim()} error={act.error} danger={verb === 'approve' && deletes}>
      <p className="font-semibold [overflow-wrap:anywhere]">{title}</p>
      {verb === 'approve' && <Details rows={detailsOf(r)} />}
      {verb === 'approve' && (
        <p className={last && deletes ? 'mb-3 font-semibold text-bad' : 'mb-3'}>
          {last ? `This is the last approval, so it happens at once.${deletes ? ' This cannot be undone.' : ''}` : 'Other people must still approve it before it happens.'}
        </p>
      )}
      {verb === 'cancel' && <p>Nothing is changed. You can ask again later.</p>}
      {verb !== 'cancel' && (
        <Field label="Comment" hint={verb === 'reject' ? 'Say why. The person who asked sees it.' : 'Optional.'}>
          <textarea rows={3} value={comment} onChange={(e) => setComment(e.target.value)} />
        </Field>
      )}
    </Dialog>
  );
}

export function ApprovalSettings({ session }) {
  return (
    <>
      <PageHeader title="Approval settings" description="Which changes wait for other people's approval, and how many people must approve." />
      {session.can('requests.manage') ? <Settings /> : <Empty>You do not have permission to change the approval settings. Ask an administrator for a role that allows it.</Empty>}
    </>
  );
}

function Settings() {
  const poll = usePoll(() => api('/api/approval-requests/settings'), null);
  return <Panel poll={poll}>{(d) => <SettingsForm key={JSON.stringify(d)} d={d} reload={poll.reload} />}</Panel>;
}

const COUNTS = [
  ['0', 'Off, changes happen at once'],
  ['1', '1 approval'],
  ['2', '2 approvals'],
  ['3', '3 approvals'],
];

function SettingsForm({ d, reload }) {
  const [approvals, setApprovals] = useState(String(d.approvals));
  const [kinds, setKinds] = useState(d.kinds);
  const act = useAction();
  const toast = useToast();
  const save = async (e) => {
    e.preventDefault();
    if (!(await act.run(() => api('/api/approval-requests/settings', { method: 'PUT', body: { approvals: Number(approvals), kinds } })))) return;
    toast('Approval settings saved');
    reload();
  };
  return (
    <form onSubmit={save} noValidate>
      <p className="mb-4 max-w-[72ch] text-sm text-ink-2">
        Global roles with the permission “Approve or reject other people&apos;s approval requests” decide. Nobody approves their own request. When fewer people can approve than you choose here, all of them must; when
        nobody else can, the change happens at once.
      </p>
      {d.otherApprovers === 0 && (
        <p className="mb-4 max-w-[72ch] rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn">You are the only person who can approve, so your own changes happen at once. Add a second administrator, or give another user a global role with the permission above.</p>
      )}
      <div className="max-w-[560px]">
        <Field label="Approvals needed">
          <select value={approvals} onChange={(e) => setApprovals(e.target.value)} disabled={act.busy}>
            {COUNTS.map(([n, label]) => (
              <option key={n} value={n}>
                {label}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <div className="grid gap-x-8 lg:grid-cols-3">
        {groupsOf(Object.keys(d.available)).map((g) => (
          <fieldset key={g.label} disabled={act.busy || approvals === '0'} className="mt-1 mb-4 min-w-0">
            <legend className="mb-2 text-sm font-semibold">{g.label}</legend>
            {g.kinds.map(([k, text]) => (
              <label key={k} className={CHECK}>
                <input type="checkbox" checked={kinds.includes(k)} onChange={(e) => setKinds(e.target.checked ? [...kinds, k] : kinds.filter((x) => x !== k))} />
                {text}
              </label>
            ))}
          </fieldset>
        ))}
      </div>
      {approvals !== '0' && !kinds.includes('approval.settings') && (
        <p className="mb-4 max-w-[72ch] text-sm text-ink-2">Anyone who may change these settings can still turn approval off alone. Tick “Change these approval settings” to have that approved too.</p>
      )}
      <Diagnostics error={act.error} />
      <button type="submit" className="primary mt-2" disabled={act.busy}>
        {act.busy && <Dots />}
        Save
      </button>
    </form>
  );
}
