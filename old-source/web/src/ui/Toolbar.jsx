// SPDX-License-Identifier: Apache-2.0
//
// Toolbar: the row above a list, with search on the left, filters after it and the item count at
// the right. Props: searchLabel (what it searches, "Search pipelines"; also the field's
// accessible name), search (the text), onSearch(text), count (node, such as "12 pipelines"),
// children (the filters: Select or native select controls).
import { Glyph } from './Glyph.jsx';

export function Toolbar({ searchLabel, search, onSearch, count, children }) {
  return (
    <div className="mb-3.5 flex flex-wrap items-center gap-3">
      <label className="relative flex min-w-0 flex-[1_1_240px] items-center text-ink-2 sm:max-w-[360px]">
        <span className="pointer-events-none absolute left-2.5">
          <Glyph name="search" />
        </span>
        <span className="sr-only">{searchLabel}</span>
        <input type="search" className="pl-8" placeholder={searchLabel} value={search} onChange={(e) => onSearch(e.target.value)} />
      </label>
      {children}
      {count != null && <span className="ml-auto text-sm text-ink-2 tabular-nums">{count}</span>}
    </div>
  );
}
