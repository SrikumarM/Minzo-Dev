// SPDX-License-Identifier: Apache-2.0
//
// Approvals: the inbox of every project the user can read (docs/web-ui.md section 7). Pending reads
// every page, oldest request first; Decided reads newest first with Load more (KTD16).
// Props: see the route table in app.jsx.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { allPages, approvalStatus, decidedOnly, expiry, oldestFirst } from '../lib/dashboard.js';
import { approvalReason } from '../lib/status.js';
import { useAction, usePoll } from '../hooks.js';
import { ApprovalDialog } from '../ui/ApprovalDialog.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Icon } from '../ui/Icon.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';

const TABS = [
  { id: 'pending', label: 'Pending' },
  { id: 'decided', label: 'Decided' },
];

export default function Approvals({ session }) {
  const [tab, setTab] = useState('pending');
  const [project, setProject] = useState('');
  const bar = (
    <div className="inbox-bar">
      <Tabs label="Approvals" tabs={TABS} value={tab} onChange={setTab} />
      <label className="inline-field">
        Project
        <select value={project} onChange={(e) => setProject(e.target.value)}>
          <option value="">All projects</option>
          {session.projects.map((p) => (
            <option key={p}>{p}</option>
          ))}
        </select>
      </label>
    </div>
  );
  const List = tab === 'pending' ? Pending : Decided;
  return (
    <>
      <h1>Approvals</h1>
      <div className="sheet inbox">
        <List bar={bar} only={(list) => (project ? list.filter((a) => a.project === project) : list)} me={session.me} />
      </div>
    </>
  );
}

function Pending({ bar, only, me }) {
  const poll = usePoll(async () => oldestFirst(await allPages(api, '/api/approvals?status=pending')), 15000);
  const [deciding, setDeciding] = useState(null);
  return (
    <>
      <Panel actions={bar} poll={poll} empty={(d) => only(d).length === 0} emptyText="No approval waits for a decision.">
        {(d) => (
          <ul className="rows" aria-label="Pending approvals">
            {only(d).map((a) => (
              <ApprovalItem key={a.id} a={a} me={me} full onDecide={(decision) => setDeciding({ approval: a, decision })} />
            ))}
          </ul>
        )}
      </Panel>
      {deciding && <ApprovalDialog {...deciding} onClose={() => setDeciding(null)} onDone={poll.reload} />}
    </>
  );
}

function Decided({ bar, only, me }) {
  const poll = usePoll(() => api('/api/approvals?limit=50'), 15000);
  const [older, setOlder] = useState({ items: [], cursor: undefined });
  const more = useAction();
  const next = older.cursor === undefined ? poll.data?.nextCursor : older.cursor;
  const loadMore = () =>
    more.run(async () => {
      const page = await api(`/api/approvals?limit=50&cursor=${encodeURIComponent(next)}`);
      setOlder((o) => ({ items: [...o.items, ...page.items], cursor: page.nextCursor }));
    });
  const list = (d) => only(decidedOnly(d.items, older.items));
  return (
    <Panel
      actions={bar}
      poll={poll}
      empty={(d) => list(d).length === 0 && !next}
      emptyText="No approval has been decided yet."
    >
      {(d) => (
        <>
          <ul className="rows" aria-label="Decided approvals">
            {list(d).map((a) => (
              <ApprovalItem key={a.id} a={a} me={me} full />
            ))}
          </ul>
          {next && (
            <div className="actions">
              <button type="button" onClick={loadMore} disabled={more.busy}>
                Load more
              </button>
            </div>
          )}
          <Diagnostics error={more.error} />
        </>
      )}
    </Panel>
  );
}

// ApprovalItem is one approval row (docs/environments-and-approvals.md section 7); full adds the
// project and the check's instructions (the inbox). onDecide(decision) opens the dialog.
export function ApprovalItem({ a, me, full = false, onDecide }) {
  const pending = a.status === 'pending';
  const { label, lamp } = approvalStatus(a.status);
  const left = pending && expiry(a.expiresAt);
  return (
    <li className="approval">
      <div>
        <p className="row-title">
          <span className="status">
            <Icon name={lamp} />
            <span className={pending ? 'sr-only' : undefined}>{label}</span>
          </span>
          <a href={`/runs/${a.runId}`}>
            {a.pipeline} {a.buildNumber}
          </a>
          <span>{a.environment ?? `job ${a.job}`}</span>
          {a.isRedeploy && <span className="tag">Redeploy</span>}
        </p>
        <p className="meta">
          {full && `${a.project}, `}
          {a.stage}, {a.sourceBranch.replace(/^refs\/heads\//, '')}
        </p>
        <p className="meta">
          Requested{a.requestedBy && ` by ${a.requestedBy === me.username ? 'you' : a.requestedBy}`} <Time iso={a.requestedAt} />, {a.approvals} of{' '}
          {a.minApprovals} approvals
        </p>
        {left && (
          <p className={left.soon ? 'meta soon' : 'meta'}>
            {left.soon && <Icon name="held" />}
            {left.text}
          </p>
        )}
        {full && a.instructions && <p className="meta instructions">Instructions: {a.instructions}</p>}
        {pending && !a.canApprove && <p className="meta">{approvalReason(a.cannotApproveReason)}</p>}
      </div>
      {pending && a.canApprove && onDecide && (
        <div className="decide">
          <button type="button" className="primary" onClick={() => onDecide('approve')}>
            Approve & Release
          </button>
          <button type="button" className="danger" onClick={() => onDecide('reject')}>
            Reject
          </button>
        </div>
      )}
    </li>
  );
}
