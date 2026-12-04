// SPDX-License-Identifier: Apache-2.0
//
// Pager paginates an already-loaded, already-filtered array in the browser (docs/web-ui.md). The
// default page size is the viewer's resolved `pageSize` preference — itself the organization default
// unless the user overrode it on their account. A per-list choice is remembered for this viewer in
// localStorage. It renders the current page's rows (render prop) followed by a footer: the row range,
// a 10/50/100 selector, and Previous/Next.
import { useEffect, useState } from 'react';
import { settings } from '../lib/prefs.js';
import { read, write } from '../lib/storage.js';

const SIZES = [10, 50, 100];

export function Pager({ items, pkey, children }) {
  const storeKey = `ci.pager.${pkey}`;
  const [size, setSize] = useState(() => {
    const s = read(storeKey);
    return SIZES.includes(s) ? s : SIZES.includes(settings.pageSize) ? settings.pageSize : 10;
  });
  const [page, setPage] = useState(0);
  const total = items.length;
  const pages = Math.max(1, Math.ceil(total / size));
  const current = Math.min(page, pages - 1);

  // Snap back to the first page when the filtered set shrinks past the current page.
  useEffect(() => {
    if (page > pages - 1) setPage(0);
  }, [pages, page]);

  const chooseSize = (s) => {
    setSize(s);
    setPage(0);
    write(storeKey, s);
  };

  const from = total === 0 ? 0 : current * size + 1;
  const to = Math.min(total, (current + 1) * size);

  return (
    <>
      {children(items.slice(current * size, current * size + size))}
      {total > 0 && (
      <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-2 text-sm text-ink-2">
        <span>{`${from}–${to} of ${total}`}</span>
        <label className="ml-auto flex items-center gap-2 whitespace-nowrap">
          Rows per page
          <select value={size} onChange={(e) => chooseSize(Number(e.target.value))} aria-label="Rows per page">
            {SIZES.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        </label>
        {pages > 1 && (
          <div className="flex items-center gap-3">
            <button type="button" className="text" disabled={current === 0} onClick={() => setPage(current - 1)}>
              Previous
            </button>
            <span className="tabular-nums">
              {current + 1} / {pages}
            </span>
            <button type="button" className="text" disabled={current >= pages - 1} onClick={() => setPage(current + 1)}>
              Next
            </button>
          </div>
        )}
      </div>
      )}
    </>
  );
}
