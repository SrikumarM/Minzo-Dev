// SPDX-License-Identifier: Apache-2.0
//
// SentForApproval: what Dialog and Diagnostics show for a change the server did not make but asked
// other people to approve (202, ADR 0071; api.js throws it with .request). The link shows to everybody:
// without requests.view the sidebar has no item, but everyone may follow their own requests. Props: request.
import { secretOf, titleOf } from '../lib/requests.js';

export function SentForApproval({ request: r }) {
  return (
    <div role="status">
      <p>
        <b className="[overflow-wrap:anywhere]">{titleOf(r)}</b> is not done yet. {r.minApprovals === 1 ? 'Another person' : `${r.minApprovals} other people`} must approve it first; then it happens automatically.
      </p>
      {secretOf(r.kind) && <p className="mt-2.5">If it makes a {secretOf(r.kind)}, only you can see it, once, under Closed in Approval requests.</p>}
      <p className="mt-2.5">
        <a className="font-semibold text-live" href="/approval-requests">Open approval requests</a>
      </p>
    </div>
  );
}
