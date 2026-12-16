// SPDX-License-Identifier: Apache-2.0
//
// Time: an API time in the browser's zone (or the one chosen in Preferences), relative under 7 days
// unless the user chose absolute times, the absolute time and zone on hover.
// Props: iso (RFC 3339 or null, which shows a muted "-"), days ("Today, 14:05", "Yesterday, 17:31" or
// "5 days ago" instead of minutes and hours).
// Duration: elapsed time from start to end, or to now while running. Props: start, end.
// useNow: the server's clock in ms, read again once a second while live.
import { useSyncExternalStore } from 'react';
import { getTick, serverNow, subscribeTick } from '../lib/clock.js';
import { absolute, dayOf, elapsed, relative, stamp } from '../lib/time.js';
import { settings } from '../lib/prefs.js';

const quiet = () => () => {};

export function Time({ iso, days }) {
  if (!iso) return <span className="text-ink-2">-</span>;
  return (
    <time dateTime={iso} title={absolute(iso)}>
      {settings.timestamps === 'absolute' ? stamp(iso) : days ? dayOf(iso) : relative(iso)}
    </time>
  );
}

export function useNow(live) {
  useSyncExternalStore(live ? subscribeTick : quiet, getTick);
  return serverNow();
}

// A running duration (a start and no end) re-reads the page's clock once a second, from the one shared
// ticker; a finished one is the server's final figure and ticks nothing.
export function Duration({ start, end }) {
  useNow(start && !end);
  return <span className={start ? 'tabular-nums' : 'text-ink-2 tabular-nums'}>{elapsed(start, end)}</span>;
}
