// SPDX-License-Identifier: Apache-2.0
//
// Widgets for the all-projects Dashboard (ADR 0046): figures, the trend chart as HTML/CSS flex bars
// (its look lives in app.css) and a pool bar as inline SVG, all from the tokens with no chart
// library. Colour is never the only signal: each chart has the counts as text beside it and a
// spoken summary.
// StatTiles({cols, children}): the grid of tiles, a description list; cols is how many stand in a
// row once there is room for them (6 on the all-projects Overview, 5 on a project's Dashboard).
// StatTile({label, value, note, tone, delta, trend, spark, format}): one figure with its label and a
// line under it; tone is 'bad' or 'wait' to colour the value. delta and spark add the boards' second
// row, the change against the window before and the shape of it; trend tints that row, and is the
// caller's reading of the change rather than the sign of it ("52s faster" is good news).
// TrendChart({days, capped}): stacked bars of succeeded, failed and other runs per day, oldest first
// (days from lib/dashboard.js overviewStats). PoolHealth({pools}): one bar per agent pool.
import { Loading, Skeleton } from './Skeleton.jsx';
import { Spark } from './Spark.jsx';

// Tailwind reads the class names out of the source, so the widest row is a lookup of whole classes
// and never a template string: a built `grid-cols-${n}` would compile to no rule at all. Five tiles
// get their row earlier than six, because five fit 1080px at the board's 190px each.
const GRID = {
  5: 'mb-[34px] grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5',
  6: 'mb-[34px] grid grid-cols-2 gap-3 sm:grid-cols-3 min-[1360px]:grid-cols-6',
};

export function StatTiles({ cols = 6, children }) {
  return <dl className={GRID[cols]}>{children}</dl>;
}

export function StatTilesSkeleton({ cols = 6 }) {
  return (
    <Loading label="Loading figures" className={GRID[cols]}>
      {Array.from({ length: cols }, (_, i) => (
        <Skeleton key={i} className="h-[112px] rounded-panel" />
      ))}
    </Loading>
  );
}

const TONE = { bad: 'text-bad', wait: 'text-wait' };
// the delta chip's fill, the same tints Chip.jsx uses for a status
const TREND = {
  ok: 'bg-ok-tint text-ok',
  bad: 'bg-bad-tint text-bad',
  wait: 'bg-wait-tint text-wait',
  warn: 'bg-warn-tint text-warn',
  live: 'bg-live-tint text-live',
  idle: 'bg-tint text-ink-2',
};

export function StatTile({ label, value, note, tone, delta, trend, spark, format }) {
  return (
    <div className="min-w-0 rounded-panel border border-rule bg-panel px-4 py-3.5 shadow-card">
      <dt className="text-sm font-semibold text-ink-2">{label}</dt>
      <dd className={`mt-1.5 text-figure font-extrabold tracking-[-0.015em] tabular-nums [overflow-wrap:anywhere] font-stretch-[116%] ${TONE[tone] ?? ''}`}>{value}</dd>
      {(delta || spark?.length > 0) && (
        <dd className="mt-2 flex flex-wrap items-center justify-between gap-2">
          {delta ? <span className={`rounded-full px-2 py-px text-xs font-semibold ${TREND[trend] ?? TREND.idle}`}>{delta}</span> : <span />}
          {spark?.length > 0 && <Spark values={spark} label={label} tone={trend} format={format} />}
        </dd>
      )}
      <dd className="mt-1 text-sm text-ink-2">{note}</dd>
    </div>
  );
}

// dayName reads "Mon" for a local-midnight time, and "Today" for the last day of the chart.
const dayName = (at, last) => (last ? 'Today' : new Date(at).toLocaleDateString('en-GB', { weekday: 'short' }));
// Over a week a weekday repeats and says nothing, and a label per day does not fit, so a longer
// chart is ticked weekly by date, counting back from today so the last bar is always labelled.
const dayDate = (at, last) => (last ? 'Today' : new Date(at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' }));
const WEEK = 7;
// [data key, word, the token dot shared by the tooltip and the legend, the segment's gradient class]
const SERIES = [
  ['ok', 'succeeded', 'bg-ok', 'trend-seg-ok'],
  ['failed', 'failed', 'bg-bad', 'trend-seg-bad'],
  ['other', 'other', 'bg-idle', 'trend-seg-other'],
];
// Headroom: the busiest day fills 86% of the plot, so its bar meets the dashed peak line (14% from
// the top, in app.css) rather than the panel edge; every other day scales to the same rule.
const FILL = 86;
const cap = (w) => w[0].toUpperCase() + w.slice(1);

// shortcut: days are the browser's calendar days, not the zone chosen in Preferences, change
// overviewStats to take a zone when a user on a VDI in another zone needs the two to agree.
export function TrendChart({ days, capped }) {
  // past a week the label row thins out; the bars themselves scale to the plot's height already.
  const dense = days.length > WEEK;
  const total = (d) => d.ok + d.failed + d.other;
  const peak = Math.max(0, ...days.map(total));
  const scale = FILL / Math.max(1, peak);
  // the spoken summary names a day the same way the labels do, so a weekday never repeats unread
  const says = (d, i) => `${(dense ? dayDate : dayName)(d.at, i === days.length - 1)}: ${d.ok} succeeded, ${d.failed} failed, ${d.other} other`;
  return (
    <figure className="m-0">
      <div className="trend-plot">
        {/* the consolidated reading of every day, for a screen reader and the Overview e2e; the bars
            below carry it again one day at a time, so a keyboard can tab through the days */}
        <span role="img" className="sr-only" aria-label={`Runs per day, last ${days.length} days. ${days.map(says).join('. ')}.`} />
        {peak > 0 && (
          <div className="trend-gridline" aria-hidden="true">
            <span>Peak {peak}</span>
          </div>
        )}
        <div className="trend-baseline" aria-hidden="true" />
        <div className="trend-bars">
          {days.map((d, i) => {
            const last = i === days.length - 1;
            const t = total(d);
            // the tooltip clamps to the plot edge for the first two and last two days
            const side = i < 2 ? 'trend-tip-l' : i >= days.length - 2 ? 'trend-tip-r' : '';
            return (
              <div key={d.at} role="img" tabIndex={0} aria-label={says(d, i)} className={`trend-col ${side} ${last ? 'trend-today' : ''}`}>
                <div className="trend-tip" aria-hidden="true">
                  <b className="mb-1.5 block text-ink">{(dense ? dayDate : dayName)(d.at, last)}</b>
                  {SERIES.map(([key, word, dot]) => (
                    <span key={key} className="flex items-center justify-between gap-4 leading-5">
                      <span className="inline-flex items-center gap-1.5">
                        <i className={`inline-block size-2 shrink-0 rounded-full ${dot}`} />
                        {cap(word)}
                      </span>
                      <b className="font-semibold text-ink tabular-nums">{d[key]}</b>
                    </span>
                  ))}
                </div>
                <div className={`trend-stack${t === 0 ? ' trend-empty' : ''}`} style={{ '--i': i, height: t === 0 ? undefined : `${t * scale}%` }}>
                  {t > 0 && SERIES.map(([key, , , seg]) => (d[key] > 0 ? <div key={key} className={seg} style={{ flex: `${d[key]} 0 0` }} /> : null))}
                </div>
              </div>
            );
          })}
        </div>
      </div>
      <ol className="grid auto-cols-fr grid-flow-col text-center text-xs text-ink-3 tabular-nums" aria-hidden="true">
        {days.map((d, i) => {
          const last = i === days.length - 1;
          // Short chart: every bar carries its weekday and its count. Long chart: a date every
          // seventh bar and no counts, because thirty of either overlap into a grey smear. The
          // reading is in the spoken summary and the per-day tooltip either way.
          const tick = dense ? last || (days.length - 1 - i) % WEEK === 0 : true;
          return (
            <li key={d.at} className={`pt-1.5 ${last ? 'font-bold text-live' : ''}`}>
              {tick && <span className="block">{dense ? dayDate(d.at, last) : dayName(d.at, last)}</span>}
              {!dense && <b className="mt-0.5 block text-sm font-bold text-ink">{total(d)}</b>}
            </li>
          );
        })}
      </ol>
      <figcaption className="mt-3 flex flex-wrap gap-2 text-sm text-ink-2">
        {SERIES.map(([key, word, dot]) => (
          <span key={key} className="inline-flex items-center gap-1.5 rounded-full bg-tint px-2.5 py-1">
            <i className={`inline-block size-2 rounded-full ${dot}`} aria-hidden="true" />
            {cap(word)} <b className="font-bold text-ink tabular-nums">{days.reduce((n, d) => n + d[key], 0)}</b>
          </span>
        ))}
      </figcaption>
      {capped && <p className="mt-2 text-xs text-ink-2">At least one project has more runs than were read, so its older days may be short.</p>}
    </figure>
  );
}

const AGENTS = [
  ['idle', 'fill-ok', 'idle'],
  ['busy', 'fill-live', 'busy'],
  ['offline', 'fill-bad', 'offline'],
  ['disabled', 'fill-idle', 'disabled'],
];

export function PoolHealth({ pools }) {
  return (
    <ul>
      {pools.map((p) => {
        const a = { idle: 0, busy: 0, offline: 0, disabled: 0, ...p.agents };
        const total = AGENTS.reduce((n, [k]) => n + a[k], 0);
        const words = AGENTS.filter(([k]) => a[k] > 0).map(([k, , word]) => `${a[k]} ${word}`);
        let x = 0;
        return (
          <li key={p.id} className="border-b border-rule px-1.5 py-3">
            <div className="flex items-baseline justify-between gap-3">
              <a className="min-w-0 truncate font-semibold" href={`/agents?pool=${encodeURIComponent(p.name)}`}>
                {p.name}
              </a>
              <span className="text-sm whitespace-nowrap text-ink-2 tabular-nums">{total === 0 ? 'No agents' : `${a.idle + a.busy} of ${total} online`}</span>
            </div>
            <svg role="img" aria-label={total === 0 ? `${p.name} has no agents` : `${p.name}: ${words.join(', ')}`} viewBox={`0 0 ${Math.max(total, 1)} 1`} preserveAspectRatio="none" className="mt-2 block h-2.5 w-full rounded-chip bg-tint">
              {AGENTS.map(([key, fill]) => {
                const at = x;
                x += a[key];
                return a[key] > 0 ? <rect key={key} x={at} width={a[key]} height="1" className={fill} /> : null;
              })}
            </svg>
            {total > 0 && <p className="mt-1.5 text-xs text-ink-2">{words.join(', ')}</p>}
          </li>
        );
      })}
    </ul>
  );
}
