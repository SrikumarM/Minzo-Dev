// SPDX-License-Identifier: Apache-2.0
//
// Times and durations (docs/web-ui.md section 2). The API sends UTC; these show the browser's zone
// (timeZone undefined) in en-GB order, so dates read "15 Oct 2026" everywhere.

import { serverNow } from './clock.js';

const MIN = 60;
const HOUR = 3600;
const DAY = 86400;

// span formats whole seconds as one or two units: "45 s", "4 min 11 s", "17 h 2 min", "2 days 3 h".
export function span(seconds) {
  const s = Math.max(0, Math.floor(seconds));
  const two = (a, ua, b, ub) => (b ? `${a} ${ua} ${b} ${ub}` : `${a} ${ua}`);
  if (s < MIN) return `${s} s`;
  if (s < HOUR) return two(Math.floor(s / MIN), 'min', s % MIN, 's');
  if (s < DAY) return two(Math.floor(s / HOUR), 'h', Math.floor((s % HOUR) / MIN), 'min');
  const d = Math.floor(s / DAY);
  return two(d, d === 1 ? 'day' : 'days', Math.floor((s % DAY) / HOUR), 'h');
}

// relative reads "12 min ago" or "in 6 h" under 7 days, and a date beyond.
export function relative(iso, now = Date.now(), timeZone) {
  const t = Date.parse(iso);
  const s = Math.round((now - t) / 1000);
  const a = Math.abs(s);
  if (a >= 7 * DAY) return new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeZone }).format(t);
  if (a < MIN) return s >= 0 ? 'just now' : 'in under a minute';
  const d = Math.floor(a / DAY);
  const unit = a < HOUR ? `${Math.floor(a / MIN)} min` : a < DAY ? `${Math.floor(a / HOUR)} h` : `${d} ${d === 1 ? 'day' : 'days'}`;
  return s >= 0 ? `${unit} ago` : `in ${unit}`;
}

// absolute is the full time with its zone, for the hover title.
export const absolute = (iso, timeZone) =>
  new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'long', timeZone }).format(Date.parse(iso));

// elapsed runs from start to end, or to now (the server's clock, lib/clock.js) while not finished;
// "-" before it starts, and never negative.
// shortcut: no waitedSeconds on runs, so a run shows one elapsed time, not "ran · waited"; split it once the server sends waitedSeconds (TD-78)
export function elapsed(start, end, now = serverNow()) {
  if (!start) return '-';
  return span(((end ? Date.parse(end) : now) - Date.parse(start)) / 1000);
}
