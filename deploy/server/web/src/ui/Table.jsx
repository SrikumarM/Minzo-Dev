// SPDX-License-Identifier: Apache-2.0
//
// Table: a ruled board under a 2px ink rule, in its own frame, which scrolls sideways when the
// columns do not fit, so the page never does. Rows highlight on hover; no zebra, no band.
// Props: label (accessible name), head (array of column labels, or {label, num: true} for a
// right-aligned numeric column), children (the <tr> rows; give numeric cells className="num").

// The rule above a list, and a ruled row of one.
export const RULE = 'border-t-2 border-ink';
export const ROW = 'border-b border-rule px-1.5 py-[11px] hover:bg-tint';

const BOARD = [
  'w-full border-collapse border-t-2 border-ink text-left',
  '[&_.num]:text-right [&_.num]:tabular-nums [&_tbody_tr:hover]:bg-tint',
  '[&_td]:border-b [&_td]:border-rule [&_td]:px-1.5 [&_td]:py-[11px] [&_td]:align-middle',
  '[&_tbody_th]:border-b [&_tbody_th]:border-rule [&_tbody_th]:px-1.5 [&_tbody_th]:py-[11px] [&_tbody_th]:font-semibold',
].join(' ');

export function Table({ label, head, children }) {
  return (
    <div className="overflow-x-auto" role="region" aria-label={label} tabIndex={0}>
      <table className={BOARD}>
        <thead>
          <tr>
            {head.map((h, i) => (
              <th key={i} scope="col" className={`border-b border-rule px-1.5 py-2 text-xs font-semibold whitespace-nowrap text-ink-2 ${h.num ? 'num' : ''}`}>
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
