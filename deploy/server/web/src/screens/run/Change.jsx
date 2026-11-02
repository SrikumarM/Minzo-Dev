// SPDX-License-Identifier: Apache-2.0
//
// Change: the commit a run builds, in a dialog (design 5): subject, body, author, short sha, parent
// and up to 200 changed paths from GET /api/runs/{id}/change, with "N more" from totalPaths. The
// server reads only its mirror, so a commit it dropped answers 404 commit_unavailable, shown as a
// calm message. Props: runId, onClose.
import { api } from '../../lib/api.js';
import { usePoll } from '../../hooks.js';
import { CopyButton } from '../../ui/Copy.jsx';
import { Dialog } from '../../ui/Dialog.jsx';
import { ListSkeleton } from '../../ui/Skeleton.jsx';

export function ChangeDialog({ runId, onClose }) {
  const poll = usePoll(() => api(`/api/runs/${runId}/change`), null, [runId]);
  const { data: c, error } = poll;
  let body;
  if (error?.code === 'commit_unavailable') {
    body = <p className="text-ink-2">The server no longer holds this run&apos;s commit, so its change cannot be shown. The run itself is not affected.</p>;
  } else if (error) {
    body = (
      <p role="alert" className="text-bad">
        {error.message}
      </p>
    );
  } else if (!c) {
    body = <ListSkeleton rows={3} />;
  } else {
    body = (
      <>
        <h3 className="text-base font-bold [overflow-wrap:anywhere]">{c.subject}</h3>
        {c.body && <p className="mt-2 text-ink-2 whitespace-pre-wrap [overflow-wrap:anywhere]">{c.body.trim()}</p>}
        <dl className="mt-4 grid grid-cols-[88px_minmax(0,1fr)] border-t-2 border-ink text-sm">
          <dt className="border-b border-rule py-2 font-semibold text-ink-2">Author</dt>
          <dd className="border-b border-rule py-2 [overflow-wrap:anywhere]">{c.author}</dd>
          <dt className="border-b border-rule py-2 font-semibold text-ink-2">Commit</dt>
          <dd className="flex flex-wrap items-center gap-x-3 border-b border-rule py-2">
            <span className="font-mono text-xs" title={c.sha}>
              {c.shortSha}
            </span>
            <CopyButton text={c.sha} label="Copy the commit sha" />
          </dd>
          <dt className="border-b border-rule py-2 font-semibold text-ink-2">Parent</dt>
          <dd className="border-b border-rule py-2 font-mono text-xs" title={c.parent || undefined}>
            {c.parent ? c.parent.slice(0, c.shortSha.length) : <span className="font-sans text-sm text-ink-2">None, this is the first commit</span>}
          </dd>
        </dl>
        <h3 className="mt-5 mb-2 text-[14.5px] font-bold">Changed files{c.totalPaths > 0 && <span className="ml-2 font-semibold text-ink-2 tabular-nums">{c.totalPaths}</span>}</h3>
        {c.paths.length === 0 ? (
          <p className="text-ink-2">This commit changed no files.</p>
        ) : (
          <>
            <ul className="border-t-2 border-ink" aria-label="Changed files">
              {c.paths.map((p) => (
                <li key={p} className="border-b border-rule py-1.5 font-mono text-xs [overflow-wrap:anywhere]">
                  {p}
                </li>
              ))}
            </ul>
            {c.totalPaths > c.paths.length && <p className="mt-2 text-sm text-ink-2">{c.totalPaths - c.paths.length} more not shown.</p>}
          </>
        )}
      </>
    );
  }
  return (
    <Dialog title="Change" size="lg" onClose={onClose}>
      {body}
    </Dialog>
  );
}
