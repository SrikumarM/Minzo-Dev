// SPDX-License-Identifier: Apache-2.0
//
// ApprovalNotice: what a delete popup says before the click about delete approval (ADR 0069): that
// other people must approve this delete first, or that nobody else can, so it happens at once. It
// shows nothing for an object that needs no approval. Props: path, the DELETE call of the popup.
import { usePoll, useRoute, useSession } from '../hooks.js';
import { api } from '../lib/api.js';
import { approvalOf, kindOfPath } from '../lib/deletions.js';

export function ApprovalNotice({ path }) {
  const session = useSession();
  const kind = kindOfPath(path);
  const project = useRoute().params.project ?? '';
  const ask = Boolean(kind) && session.can('deletions.view');
  const { data } = usePoll(() => (ask ? api(`/api/delete-requests/settings?project=${encodeURIComponent(project)}`) : Promise.resolve(null)), null, [ask, project]);
  const people = data ? approvalOf(data, kind) : null;
  if (people === null) return null;
  if (people === 0) {
    return (
      <p role="alert" className="mb-3 rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn">
        <b>This is deleted at once.</b> Deletes need approval here, but nobody else can approve. Add a second administrator first if you want it checked.
      </p>
    );
  }
  return <p className="mb-3">Nothing is deleted yet when you continue: {people === 1 ? 'another person' : `${people} other people`} must approve it first.</p>;
}
