// SPDX-License-Identifier: Apache-2.0
//
// Diagnostics: a failed call's message next to the action, and each 422 diagnostic as
// "file:line:col  message" with the position in the monospace face.
// Props: error (an ApiError, a string, or null for nothing).

export function Diagnostics({ error }) {
  if (!error) return null;
  const list = error.diagnostics ?? [];
  return (
    <div className="error" role="alert">
      <p>{typeof error === 'string' ? error : error.message}</p>
      {list.length > 0 && (
        <ul className="diagnostics">
          {list.map((d, i) => (
            <li key={i}>
              <span className="mono">{`${d.file}:${d.line}:${d.col}`}</span>
              {'  '}
              {d.message}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
