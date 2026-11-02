// SPDX-License-Identifier: Apache-2.0
//
// Time: an API time in the browser's zone, relative under 7 days, the absolute time and zone on hover.
// Props: iso (RFC 3339 or null, which shows a muted "-").
// Duration: elapsed time from start to end, or to now while running. Props: start, end.
import { useSyncExternalStore } from 'react';
import { getTick, subscribeTick } from '../lib/clock.js';
import { absolute, elapsed, relative } from '../lib/time.js';

const quiet = () => () => {};

export function Time({ iso }) {
  if (!iso) return <span className="text-ink-2">-</span>;
  return (
    <time dateTime={iso} title={absolute(iso)}>
      {relative(iso)}
    </time>
  );
}

// A running duration (a start and no end) re-reads the page's clock once a second, from the one shared
// ticker; a finished one is the server's final figure and ticks nothing.
export function Duration({ start, end }) {
  useSyncExternalStore(start && !end ? subscribeTick : quiet, getTick);
  return <span className={start ? 'tabular-nums' : 'text-ink-2 tabular-nums'}>{elapsed(start, end)}</span>;
}
