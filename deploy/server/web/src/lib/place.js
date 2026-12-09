// SPDX-License-Identifier: Apache-2.0
//
// place: where a popover panel goes, as a pure function (ADR 0025 "Overlay layer"). The panel opens
// below its anchor when it fits, else above when there is more room there, else below with a
// clamped maxHeight so the list scrolls; it is as wide as the anchor when matchWidth, and its left
// edge is clamped inside the margins. Rects are {top, bottom, left, right, width} for the anchor and
// {width, height} (natural size) for the panel, in viewport pixels.
// Props: anchor, panel, viewport ({width, height}), gap (default 4), margin (default 8), align
// ('start' or 'end'), matchWidth, limit (an upper bound for maxHeight).
// Returns {top, left, width, maxHeight, side: 'below' or 'above'}.
export function place({ anchor, panel, viewport, gap = 4, margin = 8, align = 'start', matchWidth = false, limit = Infinity }) {
  const width = Math.min(matchWidth ? anchor.width : panel.width, viewport.width - 2 * margin);
  const roomBelow = viewport.height - anchor.bottom - gap - margin;
  const roomAbove = anchor.top - gap - margin;
  const below = panel.height <= roomBelow || roomBelow >= roomAbove;
  const maxHeight = Math.min(Math.max(0, below ? roomBelow : roomAbove), limit);
  const height = Math.min(panel.height, maxHeight);
  const top = below ? anchor.bottom + gap : anchor.top - gap - height;
  const left = align === 'end' ? anchor.right - width : anchor.left;
  return {
    top: Math.max(margin, Math.min(top, viewport.height - margin - height)),
    left: Math.max(margin, Math.min(left, viewport.width - margin - width)),
    width,
    maxHeight,
    side: below ? 'below' : 'above',
  };
}

// cssRect is el's getBoundingClientRect in the CSS px that style and SVG coordinates use: the Text
// size preference zooms the page (prefs.js), and the rect answers in screen px.
export function cssRect(el) {
  const z = el.currentCSSZoom || 1;
  const r = el.getBoundingClientRect();
  return { top: r.top / z, bottom: r.bottom / z, left: r.left / z, right: r.right / z, width: r.width / z, height: r.height / z };
}

// cssViewport is the window's size, less a scrollbar, in the CSS px of el. documentElement.clientWidth
// is not used: under root zoom Chrome answers it in screen px on some pages and CSS px on others.
export function cssViewport(el, doc = document, height = innerHeight) {
  const z = el.currentCSSZoom || 1;
  return { width: doc.documentElement.getBoundingClientRect().width / z, height: height / z };
}
