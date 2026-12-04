// SPDX-License-Identifier: Apache-2.0
//
// FilterBar is the list filter design (rebrand, docs/web-ui.md): a search box, a row of per-field
// filter buttons each opening a small Popover to set that field, and below them the active filters as
// removable chips with a "Clear all". Filters apply as they are set — there is no separate Apply.
// A screen composes <FilterButton>s and passes the active filters as `chips`; the field controls and
// the query live in the screen, so FilterBar stays generic over what is being filtered.
import { useRef, useState } from 'react';
import { Glyph } from './Glyph.jsx';
import { Popover } from './Popover.jsx';

// FilterButton is one field: a pill that shows the field name, and its current value when set, and
// opens a popover holding the field's control. `value` is the short text shown on the pill (or falsy
// when the field is unset); `children` is a render prop called with a `close` function.
export function FilterButton({ label, value, onClose, children }) {
  const anchor = useRef(null);
  const [open, setOpen] = useState(false);
  const on = Boolean(value);
  // close runs the screen's onClose (e.g. apply a text draft) once, as the popover shuts.
  const close = () => {
    setOpen(false);
    onClose?.();
  };
  return (
    <>
      <button
        ref={anchor}
        type="button"
        aria-expanded={open}
        onClick={() => (open ? close() : setOpen(true))}
        className={`inline-flex items-center gap-1 rounded-full border px-3 py-1.5 text-sm whitespace-nowrap transition-colors ${
          on ? 'border-live bg-live-tint font-semibold text-live' : 'border-rule text-ink-2 hover:bg-tint'
        }`}
      >
        {on ? `${label}: ${value}` : label}
        <Glyph name="chevron" size={14} />
      </button>
      <Popover open={open} anchor={anchor} onClose={close} align="start" className="rounded-panel border border-rule bg-panel p-3 shadow-card">
        <div className="min-w-[220px]">{children(close)}</div>
      </Popover>
    </>
  );
}

export function FilterBar({ searchLabel, search, onSearch, children, chips = [], onClear, right }) {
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
          <button type="button" className="text text-sm" onClick={onClear}>
            Clear all
          </button>
        </div>
      )}
    </div>
  );
}
