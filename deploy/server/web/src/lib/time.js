// SPDX-License-Identifier: Apache-2.0
//
// Times and durations (docs/web-ui.md section 2). The API sends UTC; these show the browser's zone
// (timeZone undefined) in en-GB order, so dates read "15 Oct 2026" everywhere, unless the user chose
// a zone, a date style or a clock in Preferences (lib/prefs.js).

import { serverNow } from './clock.js';
import { settings } from './prefs.js';

const MIN = 60;
const HOUR = 3600;
const DAY = 86400;

// span formats whole seconds as one or two units: "45 s", "4 min 11 s", "17 h 2 min", "2 days 3 h";
// a step that took a fraction of a second is "<1 s", so it does not read as not having run.
export function span(seconds) {
  if (seconds > 0 && seconds < 1) return '<1 s';
  const s = Math.max(0, Math.floor(seconds));
  const two = (a, ua, b, ub) => (b ? `${a} ${ua} ${b} ${ub}` : `${a} ${ua}`);
  if (s < MIN) return `${s} s`;
  if (s < HOUR) return two(Math.floor(s / MIN), 'min', s % MIN, 's');
  if (s < DAY) return two(Math.floor(s / HOUR), 'h', Math.floor((s % HOUR) / MIN), 'min');
  const d = Math.floor(s / DAY);
  return two(d, d === 1 ? 'day' : 'days', Math.floor((s % DAY) / HOUR), 'h');
}

// zone is the user's chosen time zone, or undefined for the browser's; a name Intl does not know
// (the server only checks its shape) is the browser's too.
const known = new Map();
export function zone(name = settings.timeZone) {
  if (!name) return undefined;
  if (!known.has(name)) {
    try {
      new Intl.DateTimeFormat('en-GB', { timeZone: name });
      known.set(name, name);
    } catch {
      known.set(name, undefined);
    }
  }
  return known.get(name);
}

// clockOpts is the hour cycle of the chosen time format; auto is the 24-hour clock.
export const clockOpts = (format = settings.timeFormat) => (format === '12h' ? { hour12: true } : { hourCycle: 'h23' });

const DATE = {
  medium: ['en-GB', { day: 'numeric', month: 'short', year: 'numeric' }],
  iso: ['en-CA', { year: 'numeric', month: '2-digit', day: '2-digit' }],
  dmy: ['en-GB', { year: 'numeric', month: '2-digit', day: '2-digit' }],
  mdy: ['en-US', { year: 'numeric', month: '2-digit', day: '2-digit' }],
};

// dateTime formats t as the chosen date style followed by the time of day (English, so "pm" stays
// "pm"): seconds with the zone's name when full, else without it.
function dateTime(t, timeZone, full) {
  const [locale, date] = DATE[settings.dateFormat] ?? DATE.medium;
  const tz = zone(timeZone);
  const time = { hour: 'numeric', minute: '2-digit', second: '2-digit', ...clockOpts(), ...(full ? { timeZoneName: 'short' } : {}) };
  const day = new Intl.DateTimeFormat(locale, { ...date, timeZone: tz }).format(t);
  return `${day}${settings.dateFormat === 'iso' ? ' ' : ', '}${new Intl.DateTimeFormat('en-GB', { ...time, timeZone: tz }).format(t)}`;
}

// dateOf formats the day of t in the chosen date style.
export function dateOf(t, timeZone = settings.timeZone) {
  const [locale, date] = DATE[settings.dateFormat] ?? DATE.medium;
  return new Intl.DateTimeFormat(locale, { ...date, timeZone: zone(timeZone) }).format(t);
}

// relative reads "12 min ago" or "in 6 h" under 7 days, and a date beyond.
export function relative(iso, now = serverNow(), timeZone = settings.timeZone) {
  const t = Date.parse(iso);
  const s = Math.round((now - t) / 1000);
  const a = Math.abs(s);
  if (a >= 7 * DAY) return dateOf(t, timeZone);
  if (a < MIN) return s >= 0 ? 'just now' : 'in under a minute';
  const d = Math.floor(a / DAY);
  const unit = a < HOUR ? `${Math.floor(a / MIN)} min` : a < DAY ? `${Math.floor(a / HOUR)} h` : `${d} ${d === 1 ? 'day' : 'days'}`;
  return s >= 0 ? `${unit} ago` : `in ${unit}`;
}

// dayOf reads "Today, 14:05", "Yesterday, 17:31" or "5 days ago" under 7 days, counted in calendar
// days of the user's zone, and a date beyond.
export function dayOf(iso, now = serverNow(), timeZone = settings.timeZone) {
  const t = Date.parse(iso);
  const tz = zone(timeZone);
  const dayNumber = (x) => Date.parse(new Intl.DateTimeFormat('en-CA', { ...DATE.iso[1], timeZone: tz }).format(x)) / (DAY * 1000);
  const days = dayNumber(now) - dayNumber(t);
  if (days >= 7) return dateOf(t, timeZone);
  if (days > 1) return `${days} days ago`;
  const clock = new Intl.DateTimeFormat('en-GB', { hour: settings.timeFormat === '12h' ? 'numeric' : '2-digit', minute: '2-digit', ...clockOpts(), timeZone: tz }).format(t);
  return `${days === 1 ? 'Yesterday' : 'Today'}, ${clock}`;
}

// absolute is the full time with its zone, for the hover title; stamp is the same without the
// zone, for a table that shows absolute times.
export const absolute = (iso, timeZone = settings.timeZone) => dateTime(Date.parse(iso), timeZone, true);
export const stamp = (iso, timeZone = settings.timeZone) => dateTime(Date.parse(iso), timeZone, false);

// elapsed runs from start to end, or to now (the server's clock, lib/clock.js) while not finished;
// "-" before it starts, and never negative.
// shortcut: no waitedSeconds on runs, so a list of runs shows one elapsed time; the run page splits its own (lib/runTime.js); split the lists once the server sends waitedSeconds (TD-78)
export function elapsed(start, end, now = serverNow()) {
  if (!start) return '-';
  return span(((end ? Date.parse(end) : now) - Date.parse(start)) / 1000);
}
