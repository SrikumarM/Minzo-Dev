// SPDX-License-Identifier: Apache-2.0
//
// Time: an API time in the browser's zone, relative under 7 days, the absolute time and zone on hover.
// Props: iso (RFC 3339 or null, which shows a muted "-").
// Duration: elapsed time from start to end, or to now while running. Props: start, end.
import { absolute, elapsed, relative } from '../lib/time.js';

export function Time({ iso }) {
  if (!iso) return <span className="text-ink-2">-</span>;
  return (
    <time dateTime={iso} title={absolute(iso)}>
      {relative(iso)}
    </time>
  );
}

export function Duration({ start, end }) {
  return <span className={start ? 'tabular-nums' : 'text-ink-2 tabular-nums'}>{elapsed(start, end)}</span>;
}
