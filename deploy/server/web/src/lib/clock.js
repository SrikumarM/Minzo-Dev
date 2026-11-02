// SPDX-License-Identifier: Apache-2.0
//
// The page's clock for running durations (docs/web-ui.md section 2, Durations). Start times come from
// the server, so "now" is the browser's clock moved by the skew the server's Date header showed. One
// ticker serves the whole page: a single 1 s interval runs while any running duration is on screen,
// however many there are. Pure: no DOM, so node --test loads it.

let skew = 0; // server time minus browser time, in ms
let ticks = 0;
let timer = null;
const listeners = new Set();

// A Date header has whole seconds, so a skew under this is that rounding and not a wrong clock;
// ignoring it keeps a timer from jumping by a second at each reply.
const NOISE = 1500;

// noteServerTime learns the skew from a reply's Date header, sent at sentAt and received at receivedAt
// (browser ms). The header names a time inside that window, so the window's middle is the best match.
export function noteServerTime(dateHeader, sentAt, receivedAt = Date.now()) {
  const server = Date.parse(dateHeader);
  if (Number.isNaN(server)) return;
  const diff = server - (sentAt + receivedAt) / 2;
  skew = Math.abs(diff) < NOISE ? 0 : Math.round(diff);
}

export const serverNow = () => Date.now() + skew;
export const currentSkew = () => skew;

// liveSeconds is the seconds from start to end, or to now while it runs, never below 0 (a start the
// browser's clock has not reached yet reads 0, not a negative or a jump).
export function liveSeconds(start, end, now = serverNow()) {
  const ms = (end ? Date.parse(end) : now) - Date.parse(start);
  return Math.max(0, Math.floor(ms / 1000));
}

// subscribeTick and getTick are the store of React's useSyncExternalStore: the snapshot is a counter
// that grows once a second while someone listens. The interval starts with the first listener and
// stops with the last.
export function subscribeTick(listener) {
  listeners.add(listener);
  if (!timer) {
    timer = setInterval(() => {
      ticks++;
      for (const l of listeners) l();
    }, 1000);
  }
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && timer) {
      clearInterval(timer);
      timer = null;
    }
  };
}
export const getTick = () => ticks;
export const tickers = () => listeners.size; // for the test
