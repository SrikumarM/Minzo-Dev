// SPDX-License-Identifier: Apache-2.0
//
// Table: a data table in its own frame, which scrolls sideways below 640px so the page never does.
// Props: label (accessible name), head (array of column labels, or {label, num: true} for a
// right-aligned numeric column), children (the <tr> rows; give numeric cells className="num").

export function Table({ label, head, children }) {
  return (
    <div className="table-frame" role="region" aria-label={label} tabIndex={0}>
      <table>
        <thead>
          <tr>
            {head.map((h, i) => (
              <th key={i} scope="col" className={h.num ? 'num' : undefined}>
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
