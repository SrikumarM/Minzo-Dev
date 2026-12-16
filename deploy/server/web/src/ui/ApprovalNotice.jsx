// SPDX-License-Identifier: Apache-2.0
//
// ApprovalNotice: what a popup says before the click about approval (ADR 0071): that other people
// must approve this change first, or that nobody else can, so it happens at once. It shows nothing for
// a change that needs no approval. Props: path and method (default DELETE), the call of the popup.
import { usePoll, useRoute, useSession } from '../hooks.js';
import { api } from '../lib/api.js';
import { approvalOf, kindOfCall } from '../lib/requests.js';

export function ApprovalNotice({ path, method = 'DELETE' }) {
  const session = useSession();
  const project = useRoute().params.project ?? '';
  const ask = session.can('requests.view');
  const { data } = usePoll(() => (ask ? api(`/api/approval-requests/settings?project=${encodeURIComponent(project)}`) : Promise.resolve(null)), null, [ask, project]);
  const people = data ? approvalOf(data, kindOfCall(data.available, method, path)) : null;
  if (people === null) return null;
  if (people === 0) {
    return (
      <p role="alert" className="mb-3 rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn">
        <b>This happens at once.</b> It needs approval here, but nobody else can approve. Add a second administrator first if you want it checked.
      </p>
    );
  }
  return <p className="mb-3">Nothing happens yet when you continue: {people === 1 ? 'another person' : `${people} other people`} must approve it first.</p>;
}
