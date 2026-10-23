// SPDX-License-Identifier: Apache-2.0
//
// Diagnostics: a failed call's message next to the action, and each 422 diagnostic as
// "file:line:col  message" with the position in the monospace face.
// Props: error (an ApiError, a string, or null for nothing).

export function Diagnostics({ error }) {
  if (!error) return null;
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
