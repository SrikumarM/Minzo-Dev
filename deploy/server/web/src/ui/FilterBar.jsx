// SPDX-License-Identifier: Apache-2.0
//
// FilterBar is the list filter design (rebrand, docs/web-ui.md): a search box, the screen's own filter
// controls (children), and below them the active filters as removable chips. The controls and the query
// live in the screen, so FilterBar stays generic over what is being filtered.
import { Glyph } from './Glyph.jsx';

export function FilterBar({ searchLabel, search, onSearch, children, chips = [], right }) {
  const active = chips.filter(Boolean);
  return (
    <div className="mb-4 flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        {onSearch && (
          <input
            type="search"
            aria-label={searchLabel}
            placeholder={searchLabel}
            value={search}
            onChange={(e) => onSearch(e.target.value)}
            className="min-w-[200px] grow-0 basis-[260px]"
          />
        )}
        <div className="flex flex-wrap items-center gap-2">{children}</div>
        {right && <div className="ml-auto flex items-center gap-3">{right}</div>}
      </div>
      {active.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          {active.map((c) => (
            <span key={c.key} className="inline-flex items-center gap-1 rounded-full bg-live-tint px-2.5 py-1 text-sm text-live">
              {c.label}
              <button type="button" aria-label={`Remove ${c.label}`} className="inline-flex" onClick={c.onRemove}>
                <Glyph name="close" size={13} />
              </button>
            </span>
          ))}
        </div>
      )}
    </div>
  );
}
