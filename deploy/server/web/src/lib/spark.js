// SPDX-License-Identifier: Apache-2.0
//
// The scale behind the sparkline and the run-time chart (ui/Spark.jsx). A series is numbers, and a
// window with nothing to measure is null rather than 0: a percentile over a day with no run is not
// "no time", it is nothing. So scale returns runs of points, one per unbroken stretch of readings,
// and a null is the gap between two runs; a lone reading is a run of one, which the component draws
// as a dot. x is the index over the whole series, so a gap keeps its place in time.
// scale(values, {w, top, bottom, lo, hi}): maps lo..hi onto bottom..top across width w. lo and hi
// left out are read from the readings, and a series with no spread then sits on the middle line
// rather than on the floor, which would read as the lowest value it ever had. Given lo and hi, a
// flat series sits on the floor, because the floor is a real value the caller chose.
export function scale(values, { w, top, bottom, lo, hi }) {
  const nums = values.filter((v) => Number.isFinite(v));
  if (nums.length === 0) return [];
  const auto = lo == null || hi == null;
  const min = auto ? Math.min(...nums) : lo;
  const max = auto ? Math.max(...nums) : hi;
  const range = max - min;
  const step = values.length > 1 ? w / (values.length - 1) : 0;
  const x0 = values.length > 1 ? 0 : w / 2;
  const runs = [];
  let run = null;
  values.forEach((v, i) => {
    if (!Number.isFinite(v)) {
      run = null;
      return;
    }
    // shortcut: a reading outside a caller's lo..hi is drawn on the edge, not outside the box;
    // give the chart a wider lo..hi when one is expected to sit off the scale.
    const y = range === 0 ? (auto ? (top + bottom) / 2 : bottom) : bottom - ((v - min) / range) * (bottom - top);
    if (!run) runs.push((run = []));
    run.push([round(x0 + i * step), round(Math.min(bottom, Math.max(top, y)))]);
  });
  return runs;
}

const round = (n) => Math.round(n * 10) / 10;

// points turns one run into an SVG points list. A run of one reading is written twice, so a round
// stroke-linecap draws it as a dot: a single reading must show, not vanish for want of a segment.
export const points = (run) => (run.length === 1 ? [run[0], run[0]] : run).map(([x, y]) => `${x},${y}`).join(' ');

// says restates a series as words, because colour and a line are never the only signal. format
// turns one reading into the words the tile uses for it (a duration, a rate), and defaults to the
// number itself.
export function says(values, format = String) {
  const nums = values.filter((v) => Number.isFinite(v));
  const gaps = values.length - nums.length;
  if (nums.length === 0) return 'No data';
  const missing = gaps ? `, ${gaps} with no data` : '';
  if (nums.length === 1) return `One reading, ${format(nums[0])}${missing}`;
  const low = format(Math.min(...nums));
  const high = format(Math.max(...nums));
  const spread = low === high ? `, level at ${low}` : `, lowest ${low}, highest ${high}`;
  return `${nums.length} readings, ${format(nums[0])} to ${format(nums[nums.length - 1])}${spread}${missing}`;
}
