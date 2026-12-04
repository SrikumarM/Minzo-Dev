// SPDX-License-Identifier: Apache-2.0
//
// PageNav is the numbered pager for a server-paged list (docs/web-ui.md): Previous, the page numbers
// 1 2 3 … N with the current one marked, then Next. It shows nothing for a single page. The parent
// owns the page number and fetches each page; pageList decides which numbers to print.
import { pageList } from '../lib/audit.js';

export function PageNav({ page, pages, onPage }) {
  const nums = pageList(page, pages);
  if (nums.length === 0) return null;
  return (
    <nav className="mt-3.5 flex flex-wrap items-center gap-1.5" aria-label="Pages">
      <button type="button" className="text" disabled={page <= 1} onClick={() => onPage(page - 1)}>
        Previous
      </button>
      {nums.map((n, i) =>
        n === '…' ? (
          <span key={`gap-${i}`} className="px-1 text-ink-2" aria-hidden="true">
            …
          </span>
        ) : (
          <button key={n} type="button" className={n === page ? 'primary' : ''} aria-current={n === page ? 'page' : undefined} aria-label={`Page ${n}`} onClick={() => onPage(n)}>
            {n}
          </button>
        ),
      )}
      <button type="button" className="text" disabled={page >= pages} onClick={() => onPage(page + 1)}>
        Next
      </button>
    </nav>
  );
}
