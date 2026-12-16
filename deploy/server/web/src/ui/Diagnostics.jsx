// SPDX-License-Identifier: Apache-2.0
//
// Diagnostics: a failed call's message next to the action, and each 422 diagnostic as
// "file:line:col  message" with the position in the monospace face.
// A change that was sent for approval is no failure, so it shows as a note.
// Props: error (an ApiError, a string, or null for nothing).
import { SentForApproval } from './SentForApproval.jsx';

export function Diagnostics({ error }) {
  if (!error) return null;
  if (error.request) {
    return (
      <div className="my-3 rounded-ctl bg-live-tint px-3.5 py-3">
        <SentForApproval request={error.request} />
      </div>
    );
  }
  const list = error.diagnostics ?? [];
  return (
    <div className="my-3 rounded-ctl border border-bad bg-bad-tint px-3.5 py-3 text-bad" role="alert">
      <p>{typeof error === 'string' ? error : error.message}</p>
      {list.length > 0 && (
        <ul className="mt-1">
          {list.map((d, i) => (
            <li key={i} className="whitespace-pre-wrap [overflow-wrap:anywhere]">
              <span className="font-mono text-xs">{`${d.file}:${d.line}:${d.col}`}</span>
              {'  '}
              {d.message}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
