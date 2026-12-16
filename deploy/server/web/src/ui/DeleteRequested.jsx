// SPDX-License-Identifier: Apache-2.0
//
// DeleteRequested: takes the place of a delete popup when the server did not delete but asked other
// people to approve (202, ADR 0069). requested(answer) is the request in the answer of a DELETE call,
// undefined when the object is gone. Props: request, onClose.
import { useSession } from '../hooks.js';
import { kindWord } from '../lib/deletions.js';
import { Dialog } from './Dialog.jsx';

export const requested = (answer) => answer?.value?.deleteRequest;

export function DeleteRequested({ request: r, onClose }) {
  const session = useSession();
  const people = r.minApprovals === 1 ? 'Another person must' : `${r.minApprovals} other people must`;
  return (
    <Dialog size="sm" title="Sent for approval" onClose={onClose}>
      <p role="status">
        The {kindWord(r.kind)} <b className="[overflow-wrap:anywhere]">{r.name}</b> is not deleted yet. {people} approve it first; then it is deleted automatically.
      </p>
      {session.can('deletions.view') && (
        <p className="mt-2.5">
          <a className="font-semibold text-live" href="/organization/delete-requests">Open delete requests</a>
        </p>
      )}
    </Dialog>
  );
}
