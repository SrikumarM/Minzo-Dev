// SPDX-License-Identifier: Apache-2.0
//
// Toolbar: the row above a list, with search on the left, filters after it and the item count at
// the right (R6). Props: searchLabel (what it searches, "Search pipelines"; also the field's
// accessible name), search (the text), onSearch(text), count (node, such as "12 pipelines"),
// children (the filters: Select or native select controls).
import { Glyph } from './Glyph.jsx';

export function Toolbar({ searchLabel, search, onSearch, count, children }) {
  return (
    <div className="toolbar">
      <label className="search">
        <Glyph name="search" />
        <span className="sr-only">{searchLabel}</span>
        <input type="search" placeholder={searchLabel} value={search} onChange={(e) => onSearch(e.target.value)} />
      </label>
      {children}
      {count != null && <span className="toolbar-count muted">{count}</span>}
    </div>
  );
}
