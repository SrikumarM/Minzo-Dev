// SPDX-License-Identifier: Apache-2.0
//
// The application identity (rebrand R3): the name and logo an admin sets, and the active branding,
// all read from the public GET /api/org/identity so the sign-in page, the browser tab and every
// signed-in render agree. It is the one place the product name and mark come from; no component
// hardcodes "Minzo Dev". Components subscribe so a change (a save, or the server answering at
// bootstrap) repaints the wordmark at once.
import { useSyncExternalStore } from 'react';
import { read, write } from './storage.js';
import { applyBranding } from './branding.js';

const KEY = 'ci.identity';
const DEFAULT = { appName: 'Minzo Dev', logoUrl: null, product: 'minzo' };

let state = { ...DEFAULT };
const subs = new Set();

export function subscribe(fn) {
  subs.add(fn);
  return () => subs.delete(fn);
}
export function snapshot() {
  return state;
}

// useIdentity re-renders a component when the identity changes (a save, or the server answering).
export const useIdentity = () => useSyncExternalStore(subscribe, snapshot, snapshot);

function favicon(url) {
  if (typeof document === 'undefined') return;
  let link = document.querySelector('link[rel="icon"]');
  if (!link) {
    link = document.createElement('link');
    link.rel = 'icon';
    document.head.appendChild(link);
  }
  // Keep the shipped favicon when there is no logo; a logo doubles as the tab icon (browsers scale).
  if (url) link.href = url;
}

// apply makes d the live identity: it repaints the branding, the tab title and the favicon, caches
// the values for the next first paint, and tells subscribers. A falsy d leaves the current values.
export function apply(d) {
  if (!d) return state;
  state = { appName: d.appName || DEFAULT.appName, logoUrl: d.logoUrl || null, product: d.product || DEFAULT.product };
  if (typeof document !== 'undefined') document.title = state.appName;
  favicon(state.logoUrl);
  if (d.branding) applyBranding(d.branding);
  write(KEY, { appName: state.appName, logoUrl: state.logoUrl, product: state.product, branding: d.branding });
  for (const fn of subs) fn();
  return state;
}

// agentCommand is the agent's command as the install scripts name it: <product>-client.
export const agentCommand = () => `${state.product}-client`;

// cached paints the identity the last visit saved, before the server answers, so the page does not
// flash the default name or the shipped look.
export function cached() {
  const c = read(KEY);
  if (c) apply(c);
}
