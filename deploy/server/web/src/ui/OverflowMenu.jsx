// SPDX-License-Identifier: Apache-2.0
//
// OverflowMenu: a row's further actions behind one button, so a row never carries a row of
// buttons. The menu is a Popover, so a table frame that scrolls cannot clip it; it opens below its
// button, or above when there is more room there, and closes on an outside click, focus leaving,
// Escape (focus returns to the button) and navigation. A click on the button while it is open closes
// it. Keyboard: the first item takes focus on open, Up and Down move (wrapping), Home and End jump,
// Tab closes it.
// Props: label (the button's accessible name, "More actions for <object>"), items
// ([{label, onSelect} or {label, href, newTab?}; danger: true for a destructive one; disabled: true with
// a title for one that cannot run now, which stays focusable and says why]), trigger (node shown
// in the button instead of the "more" glyph, such as the user row), className (of the button), anchor (a
// ref the menu opens under instead of the button, as wide as it: a split button's whole group).
import { useId, useRef, useState } from 'react';
import { Glyph } from './Glyph.jsx';
import { Popover } from './Popover.jsx';

const ITEM = 'flex min-h-9 w-full items-center justify-start rounded-chip border-0 px-3 text-left font-medium no-underline hover:bg-tint focus-visible:bg-tint';

export function OverflowMenu({ label, items, trigger, className = 'icon', anchor }) {
  const id = useId();
  const button = useRef(null);
  const [open, setOpen] = useState(false);

  const close = (why) => {
    setOpen(false);
    if (why === 'escape' || why === 'select') button.current.focus();
  };

  const keys = (e) => {
    const all = [...e.currentTarget.querySelectorAll('[role="menuitem"]')];
    const at = all.indexOf(document.activeElement);
    const go = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: all.length - 1 }[e.key];
    if (go !== undefined) {
      e.preventDefault();
      all[(go + all.length) % all.length].focus();
    } else if (e.key === 'Tab') {
      setOpen(false);
    }
  };

  return (
    <>
      <button ref={button} type="button" className={className} aria-label={label} aria-haspopup="menu" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
        {trigger ?? <Glyph name="more" />}
      </button>
      <Popover
        id={id}
        role="menu"
        aria-label={label}
        open={open}
        anchor={anchor ?? button}
        matchWidth={!!anchor}
        onClose={close}
        align="end"
        className="min-w-44 p-1"
        onKeyDown={keys}
        onOpen={(p) => p.querySelector('[role="menuitem"]')?.focus()}
      >
        {items.map((it) =>
          it.href ? (
            <a key={it.label} role="menuitem" href={it.href} {...(it.newTab ? { target: '_blank', rel: 'noopener' } : {})} tabIndex={-1} className={ITEM}>
              {it.label}
            </a>
          ) : (
            <button
              key={it.label}
              type="button"
              role="menuitem"
              tabIndex={-1}
              className={`${ITEM} ${it.danger ? 'text-bad hover:text-bad' : ''} aria-disabled:cursor-not-allowed aria-disabled:opacity-50`}
              aria-disabled={it.disabled || undefined}
              title={it.title}
              onClick={() => {
                if (it.disabled) return;
                close('select');
                it.onSelect();
              }}
            >
              {it.label}
            </button>
          ),
        )}
      </Popover>
    </>
  );
}
