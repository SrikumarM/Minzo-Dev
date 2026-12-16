// SPDX-License-Identifier: Apache-2.0
//
// Table: a ruled board inside the card its panel draws, which scrolls sideways when the columns do
// not fit, so the page never does. Rows highlight on hover; no zebra, no band.
// Props: label (accessible name), head (array of column labels, or {label, num: true} for a
// right-aligned numeric column; className goes on its header cell), children (the <tr> rows; give numeric cells className="num"),
// scroll (default on: cap the height so a long table scrolls inside the card, both ways, under a
// sticky head, which keeps the column labels in view; pass scroll={false} to let it grow instead).

// RULE is the card every section and table sits in: the panel surface, a hairline edge and the one
// hairline of depth, which dark mode drops. Panel draws it around its own body; a list that stands
// on the canvas without a Panel carries it itself. ROW is a ruled row of such a list.
export const RULE = 'rounded-panel border border-rule bg-panel px-5 py-4 shadow-card max-sm:px-4';
export const ROW = 'border-b border-rule px-1.5 py-[11px] hover:bg-tint';

const BOARD = [
  'w-full border-collapse text-left',
  '[&_.num]:text-right [&_.num]:tabular-nums [&_.num]:whitespace-nowrap [&_tbody_tr:hover]:bg-tint',
  '[&_td]:border-b [&_td]:border-rule [&_td]:px-1.5 [&_td]:py-[11px] [&_td]:align-middle',
  '[&_tbody_th]:border-b [&_tbody_th]:border-rule [&_tbody_th]:px-1.5 [&_tbody_th]:py-[11px] [&_tbody_th]:font-semibold',
].join(' ');

export function Table({ label, head, children, scroll = true }) {
  // scroll (default): one container scrolls both ways (so the sticky head is not nested inside a
  // second scroller, which would stop it sticking) with a capped height and an opaque head, which
  // keeps the column labels in view on a long table. scroll={false} lets the table grow unbounded.
  // No overscroll-contain: Chrome applies it to a table with nothing to scroll too, so the wheel would
  // not move the page while the pointer is over a row.
  const wrap = scroll
    ? 'max-h-[calc(70vh/var(--zoom))] overflow-auto [&_thead_th]:sticky [&_thead_th]:top-0 [&_thead_th]:z-[1] [&_thead_th]:bg-panel'
    : 'overflow-x-auto';
  return (
    <div className={wrap} role="region" aria-label={label} tabIndex={0}>
      <table className={BOARD}>
        <thead>
          <tr>
            {head.map((h, i) => (
              <th key={i} scope="col" className={`border-b border-rule px-1.5 py-2 text-xs font-semibold whitespace-nowrap text-ink-2 ${h.num ? 'num' : ''} ${h.className ?? ''}`}>
                {h.label ?? h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}
