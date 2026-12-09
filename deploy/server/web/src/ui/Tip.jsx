// SPDX-License-Identifier: Apache-2.0
//
// Tip: a tooltip for an icon-only control, drawn by CSS from data-tip (app.css) so no scroller
// around the control can clip it. The one script is aim: on pointer enter and on focus it writes
// where the tip goes (right of the control, centred on it; left of it near the window's right
// edge, as for a table's row actions) as custom properties through CSSOM,
// which the CSP allows. title stays for touch and screen readers. Props: label, children (one
// element that takes data attributes and handlers: an anchor or a button).
import { cloneElement } from 'react';
import { cssRect } from '../lib/place.js';

function aim(e) {
  const el = e.currentTarget;
  const r = cssRect(el);
  const left = r.right + 240 > document.documentElement.clientWidth;
  el.style.setProperty('--tip-x', `${left ? r.left - 8 : r.right + 8}px`);
  el.style.setProperty('--tip-shift', left ? '-100%' : '0');
  el.style.setProperty('--tip-y', `${r.top + r.height / 2}px`);
}

export function Tip({ label, children }) {
  return cloneElement(children, { 'data-tip': label, title: label, onPointerEnter: aim, onFocus: aim });
}
