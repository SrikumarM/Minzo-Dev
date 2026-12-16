// SPDX-License-Identifier: Apache-2.0
//
// PageLine: the line with a dot at the top edge of the window while a page loads its first data
// (lib/pending.js, app.css .page-line). It starts on every change of path, so once for the first page
// too. Its length is an estimate: nothing says how much is left. Decorative: the new page's title and
// its skeletons tell the same.
import { useEffect, useState } from 'react';
import { pageLine } from '../lib/pending.js';

export function PageLine({ path }) {
  const [line, setLine] = useState(null); // {id, done}; a page opened while the line runs keeps it
  useEffect(
    () =>
      pageLine(
        () => setLine((l) => (l && !l.done ? l : { id: (l?.id ?? 0) + 1, done: false })),
        () => setLine((l) => l && { ...l, done: true }),
      ),
    [path],
  );
  useEffect(() => {
    if (!line?.done) return;
    const t = setTimeout(() => setLine(null), 500); // the fade
    return () => clearTimeout(t);
  }, [line]);
  return (
    line && (
      <div key={line.id} className="page-line" data-done={line.done || undefined} aria-hidden="true">
        <i />
      </div>
    )
  );
}
