// SPDX-License-Identifier: Apache-2.0
//
// Tip: a tooltip for an icon-only control, drawn by CSS from data-tip (app.css) so no scroller
// around the control can clip it. The one script is aim: on pointer enter and on focus it writes
// where the tip goes (right of the control, centred on it) as two custom properties through CSSOM,
// which the CSP allows. title stays for touch and screen readers. Props: label, children (one
// element that takes data attributes and handlers: an anchor or a button).
import { cloneElement } from 'react';

function aim(e) {
  const el = e.currentTarget;
  const r = el.getBoundingClientRect();
  el.style.setProperty('--tip-x', `${r.right + 8}px`);
  el.style.setProperty('--tip-y', `${r.top + r.height / 2}px`);
}

export function Tip({ label, children }) {
  return cloneElement(children, { 'data-tip': label, title: label, onPointerEnter: aim, onFocus: aim });
}
