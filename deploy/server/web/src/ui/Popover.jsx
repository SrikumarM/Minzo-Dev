// SPDX-License-Identifier: Apache-2.0
//
// Popover: the one floating panel under every menu and select (ADR 0025 "Overlay layer"). It is a
// manual popover, so it lives in the top layer: no dialog body or scrolling table can clip it, and
// it sits above an open dialog. Open and closed are the parent's state (open); the panel closes
// itself through onClose(why) on a pointer-down outside, focus leaving, Escape and navigation
// (useDismiss). The trigger is the anchor, so its own click is its toggle. lib/place.js puts the
// panel under the anchor, or above it when there is more room there; the position is written with
// CSSOM calls, which the CSP allows, and follows resize, scroll and size changes.
// Props: open, anchor (a ref to the trigger or field), onClose(why), matchWidth (as wide as the
// anchor), align ('start' or 'end'), limit (tallest the panel grows, in px; default 256), onOpen(panel)
// (after it is placed), className, and any other attribute for the panel (id, role, aria-*, handlers).
import { useEffect, useLayoutEffect, useRef } from 'react';
import { useDismiss } from '../hooks.js';
import { cssRect, place } from '../lib/place.js';

export function Popover({ open, anchor, onClose, matchWidth = false, align = 'start', limit = 256, onOpen, className = '', children, ...rest }) {
  const panel = useRef(null);
  const live = useRef({});
  live.current = { open, onClose, onOpen };
  useDismiss(open, onClose, [anchor, panel]);

  useEffect(() => {
    // the shell hides every open panel before it navigates, which this closes in the parent too
    const p = panel.current;
    const toggled = (e) => e.newState === 'closed' && live.current.open && live.current.onClose('navigate');
    p.addEventListener('toggle', toggled);
    return () => p.removeEventListener('toggle', toggled);
  }, []);

  useLayoutEffect(() => {
    const p = panel.current;
    if (!open) {
      if (p.matches(':popover-open')) p.hidePopover();
      return;
    }
    if (!p.matches(':popover-open')) p.showPopover();
    const put = () => {
      const a = cssRect(anchor.current);
      p.style.left = '0px';
      p.style.width = matchWidth ? `${a.width}px` : '';
      const r = place({
        anchor: a,
        // the natural size: scrollHeight is the whole content whatever maxHeight was set before
        panel: { width: p.offsetWidth, height: p.scrollHeight + p.offsetHeight - p.clientHeight },
        viewport: { width: document.documentElement.clientWidth, height: innerHeight / (p.currentCSSZoom || 1) },
        align,
        matchWidth,
        limit,
      });
      p.style.top = `${r.top}px`;
      p.style.left = `${r.left}px`;
      p.style.width = `${r.width}px`;
      p.style.maxHeight = `${r.maxHeight}px`;
    };
    put();
    live.current.onOpen?.(p);
    const watch = new ResizeObserver(put);
    watch.observe(p);
    watch.observe(anchor.current);
    addEventListener('resize', put);
    document.addEventListener('scroll', put, true);
    return () => {
      watch.disconnect();
      removeEventListener('resize', put);
      document.removeEventListener('scroll', put, true);
    };
  }, [open, matchWidth, align, limit]);

  return (
    <div
      ref={panel}
      popover="manual"
      className={`fixed inset-auto m-0 overflow-y-auto rounded-ctl border border-edge bg-panel text-ink shadow-float transition-opacity duration-[120ms] starting:open:opacity-0 ${className}`}
      {...rest}
    >
      {children}
    </div>
  );
}
