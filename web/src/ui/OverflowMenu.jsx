// SPDX-License-Identifier: Apache-2.0
//
// OverflowMenu: a row's further actions behind one button, so a row never carries a row of
// buttons. The menu is a popover, so a table frame that scrolls cannot clip it; it opens
// below its button, or above when there is no room. Keyboard: the first item takes focus on open,
// Up and Down move (wrapping), Home and End jump, Escape closes and returns focus to the button,
// Tab closes it.
// Props: label (the button's accessible name, "More actions for <object>"), items
// ([{label, onSelect} or {label, href}; danger: true for a destructive one]), trigger (node shown
// in the button instead of the "more" glyph, such as the user row), className (of the button).
import { useEffect, useId, useRef, useState } from 'react';
import { Glyph } from './Glyph.jsx';

const ITEM = 'flex min-h-9 w-full items-center justify-start rounded-chip border-0 px-3 text-left font-medium no-underline hover:bg-tint focus-visible:bg-tint';

export function OverflowMenu({ label, items, trigger, className = 'icon' }) {
  const id = useId();
  const button = useRef(null);
  const menu = useRef(null);
  const [open, setOpen] = useState(false);

  useEffect(() => {
    const m = menu.current;
    const toggled = (e) => {
      const opened = e.newState === 'open';
      setOpen(opened);
      if (!opened) return;
      // CSSOM writes, which the CSP allows; a style attribute in markup it would refuse
      const b = button.current.getBoundingClientRect();
      const below = b.bottom + 4 + m.offsetHeight <= innerHeight;
      m.style.top = `${below ? b.bottom + 4 : Math.max(8, b.top - 4 - m.offsetHeight)}px`;
      m.style.left = `${Math.max(8, Math.min(b.right, innerWidth - 8) - m.offsetWidth)}px`;
      m.querySelector('[role="menuitem"]')?.focus();
    };
    m.addEventListener('toggle', toggled);
    return () => m.removeEventListener('toggle', toggled);
  }, []);

  const close = (refocus) => {
    menu.current.hidePopover();
    if (refocus) button.current.focus();
  };

  const keys = (e) => {
    const all = [...menu.current.querySelectorAll('[role="menuitem"]')];
    const at = all.indexOf(document.activeElement);
    const go = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: all.length - 1 }[e.key];
    if (go !== undefined) {
      e.preventDefault();
      all[(go + all.length) % all.length].focus();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      close(true);
    } else if (e.key === 'Tab') {
      close(false);
    }
  };

  return (
    <>
      <button ref={button} type="button" className={className} aria-label={label} aria-haspopup="menu" aria-expanded={open} popoverTarget={id}>
        {trigger ?? <Glyph name="more" />}
      </button>
      <div
        ref={menu}
        id={id}
        className="fixed inset-auto m-0 min-w-44 rounded-ctl border border-rule bg-panel p-1 text-ink shadow-float transition-opacity duration-[120ms] starting:open:opacity-0"
        popover="auto"
        role="menu"
        aria-label={label}
        onKeyDown={keys}
      >
        {items.map((it) =>
          it.href ? (
            <a key={it.label} role="menuitem" href={it.href} tabIndex={-1} className={ITEM}>
              {it.label}
            </a>
          ) : (
            <button
              key={it.label}
              type="button"
              role="menuitem"
              tabIndex={-1}
              className={`${ITEM} ${it.danger ? 'text-bad hover:text-bad' : ''}`}
              onClick={() => {
                close(true);
                it.onSelect();
              }}
            >
              {it.label}
            </button>
          ),
        )}
      </div>
    </>
  );
}
