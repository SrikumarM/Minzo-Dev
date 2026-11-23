// SPDX-License-Identifier: Apache-2.0
//
// The two chart primitives of the dashboard boards, drawn as inline SVG from the tokens with no
// chart library, and with the maths in lib/spark.js so it can be tested on its own.
// Spark({values, label, tone, format, className}): the small line in a stat tile, the boards' 84x28
// box, normalised to its own readings, no axes and no labels.
// RunTimeChart({points, format, caption}): median and the 95th percentile over a window, the
// boards' 300x120 box. Colour is never the only signal, so the median is solid and the percentile
// is dashed, in the legend as well as the chart, and both series are restated as words under it.
// Neither chart animates, so there is nothing for prefers-reduced-motion to turn off.
import { points as list, says, scale } from '../lib/spark.js';

const STROKE = {
  ok: 'stroke-ok',
  bad: 'stroke-bad',
  wait: 'stroke-wait',
  warn: 'stroke-warn',
  live: 'stroke-live',
  idle: 'stroke-idle',
};

// The boards' sparkline: 84 wide, the line between y 3 and y 25 of a 28-high box.
const S = { w: 84, h: 28, top: 3, bottom: 25 };

export function Spark({ values = [], label, tone, format, className = '' }) {
  const said = `${label ? `${label}. ` : ''}${says(values, format)}`;
  return (
    <svg role="img" aria-label={said} viewBox={`0 0 ${S.w} ${S.h}`} width={S.w} height={S.h} fill="none" className={`block shrink-0 ${STROKE[tone] ?? 'stroke-brand'} ${className}`}>
      <title>{said}</title>
      {scale(values, S).map((run, i) => (
        <polyline key={i} points={list(run)} fill="none" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
      ))}
    </svg>
  );
}

// The boards' run-time chart: a 300x120 box stretched to the panel's width, three rules at 30, 70
// and 110, the series between y 10 and y 110. preserveAspectRatio="none" stretches the box, so
// every stroke carries vector-effect and no mark may be a circle, which would come out an ellipse.
const C = { w: 300, h: 120, top: 10, bottom: 110 };
const RULES = [30, 70, 110];
const SERIES = [
  ['p95', '95th percentile', 'stroke-warn', '2', '5 4'],
  ['median', 'Median', 'stroke-brand', '2.5', undefined],
];

export function RunTimeChart({ points = [], format = String, caption }) {
  const nums = SERIES.flatMap(([key]) => points.map((p) => p[key])).filter((v) => Number.isFinite(v));
  // one scale for both series, from zero: a duration read against a floating floor overstates the
  // change between two windows that are both quick.
  const box = { ...C, lo: 0, hi: Math.max(...nums, 0) || 1 };
  const words = SERIES.map(([key, name]) => `${name}: ${says(points.map((p) => p[key]), format)}`);
  const ticks = points.length > 2 ? [points[0], points[(points.length - 1) >> 1], points[points.length - 1]] : points;
  return (
    <figure className="m-0">
      <figcaption className="mb-2.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-ink-2">
        {SERIES.map(([key, name, stroke, width, dash]) => (
          <span key={key} className="inline-flex items-center gap-1.5">
            <svg width="16" height="4" viewBox="0 0 16 4" aria-hidden="true" className={`block ${stroke}`}>
              <line x1="0" y1="2" x2="16" y2="2" strokeWidth={width} strokeDasharray={dash} strokeLinecap="round" />
            </svg>
            {name}
          </span>
        ))}
      </figcaption>
      <svg role="img" aria-label={`Run time over ${points.length} ${points.length === 1 ? 'day' : 'days'}. ${words.join('. ')}.`} viewBox={`0 0 ${C.w} ${C.h}`} preserveAspectRatio="none" fill="none" className="block h-[140px] w-full">
        <title>{words.join('. ')}</title>
        {RULES.map((y) => (
          <line key={y} x1="0" y1={y} x2={C.w} y2={y} strokeWidth="1" vectorEffect="non-scaling-stroke" className="stroke-rule" />
        ))}
        {SERIES.map(([key, , stroke, width, dash]) =>
          scale(
            points.map((p) => p[key]),
            box,
          ).map((run, i) => <polyline key={`${key}${i}`} points={list(run)} fill="none" strokeWidth={width} strokeDasharray={dash} strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" className={stroke} />),
        )}
      </svg>
      {ticks.length > 0 && (
        <ol className="mt-1 flex justify-between text-xs text-ink-3 tabular-nums" aria-hidden="true">
          {ticks.map((p, i) => (
            <li key={i}>{p.label}</li>
          ))}
        </ol>
      )}
      <p className="mt-2 text-sm text-ink-2">{caption ?? words.join('. ')}</p>
    </figure>
  );
}
