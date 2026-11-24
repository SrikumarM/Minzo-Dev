// SPDX-License-Identifier: Apache-2.0
//
// The readings of GET /api/runs/stats, turned into the words and shapes the Overview draws
// (docs/api/rest.md "GET /api/runs/stats", design board 01-overview). The answer carries two
// windows: `days` holds twice the chosen window, oldest first, and `current` and `previous` are the
// totals of its two halves, which is what a tile's delta is measured against.
//
// A null is not a zero anywhere here. `successRate: null` means nothing completed, not that
// everything failed; `medianSeconds: null` means no run finished, not that a run took no time. Each
// reader below answers null or NO_DATA for one, and never a number a reader would believe.
import { span } from './time.js';
import { sameName } from './names.js';
import { path } from './run.js';

// The windows GET /api/runs/stats takes. The board offers 24 hours as well; the route answers only
// 7 and 30, so the Overview offers those two.
export const WINDOWS = [7, 30];
export const NO_DATA = 'No data';

// windowWord names a window in a label ("Last 7 days"); vsWord names the one before it, which is
// what every delta compares against.
export const windowWord = (days) => (days === 7 ? 'Last 7 days' : `Last ${days} days`);
export const vsWord = (days) => (days === 7 ? 'vs last week' : `vs the ${days} days before`);

// rateText reads a success rate, which the route sends as a percentage (92.24), not a fraction. One
// decimal, so a rate that moved by a fifth of a point still shows it.
export const rateText = (rate) => (rate == null ? NO_DATA : `${round1(rate)}%`);

// durText reads a median or a percentile in seconds as the app's own duration words.
export const durText = (seconds) => (seconds == null ? NO_DATA : span(seconds));

// rateTone grades a success rate for the bar beside it: the board's 90 and 80 marks. A rate that is
// not known has no grade, and the words beside the bar say so.
export const rateTone = (rate) => (rate == null ? 'idle' : rate >= 90 ? 'ok' : rate >= 80 ? 'warn' : 'bad');

const round1 = (n) => Math.round(n * 10) / 10;
const signed = (n) => (n > 0 ? `+${n}` : `${n}`);

// countDelta is the change in a count against the window before, as the chip of a stat tile:
// {text, trend}, or null when there is nothing to compare (both windows empty). More runs is
// neither good nor bad news, so the trend of a volume is 'idle' unless the caller names one.
export function countDelta(now, before, days, trend = 'idle') {
  if (!Number.isFinite(now) || !Number.isFinite(before)) return null;
  if (now === 0 && before === 0) return null; // nothing ran in either window: the note says so, a chip would not
  if (now === before) return { text: `no change ${vsWord(days)}`, trend: 'idle' };
  // An empty window before is not growth. A server installed inside the window, or one idle until
  // now, would otherwise read "+28 vs the 30 days before" in the good-news tint for its whole first
  // window, which states a trend from a single reading. Say there is nothing to compare against.
  if (before === 0) return { text: `nothing ${vsWord(days)}`, trend: 'idle' };
  return { text: `${signed(now - before)} ${vsWord(days)}`, trend };
}

// rateDelta is the change in a success rate, in points rather than per cent of a per cent: a rate
// that went from 90 to 92 rose by 2 points, not by 2.2%. Up is good news, down is bad.
export function rateDelta(now, before, days) {
  if (now == null || before == null) return null;
  const d = round1(now - before);
  if (d === 0) return { text: `level ${vsWord(days)}`, trend: 'idle' };
  return { text: `${signed(d)} pt ${vsWord(days)}`, trend: d > 0 ? 'ok' : 'bad' };
}

// durationDelta is the change in a duration, read as the news it is: a run time that fell is
// "52 s faster" and good, one that rose is "52 s slower" and bad. The trend is the reading of the
// change, not the sign of it.
export function durationDelta(now, before, days) {
  if (now == null || before == null) return null;
  const d = now - before;
  // under a second either way is level: span floors, so half a second would read "0 s faster".
  if (Math.abs(d) < 1) return { text: `level ${vsWord(days)}`, trend: 'idle' };
  return { text: `${span(Math.abs(d))} ${d < 0 ? 'faster' : 'slower'}`, trend: d < 0 ? 'ok' : 'bad' };
}

// series pulls one field out of the window's buckets as a sparkline's readings, nulls and all: a
// day with no finished run is a gap in the line, not a zero on the floor. The answer carries twice
// the window so the totals either side can be compared, but a tile's line covers the window its
// value and its note name, and no more: a line silently twice as long as the stated period reads
// as a trend that is half comparison. The delta chip already says what the window before did.
export const series = (days, field, window = days.length) => days.slice(-window).map((d) => (d[field] == null ? null : d[field]));

// trendDays turns the last `count` buckets into the bars of ui/Widgets.jsx TrendChart: succeeded,
// failed, and everything else that was asked for that day (canceled, skipped, still running).
// `date` is a local date, so it is read as local midnight; Date.parse('2026-11-23') is UTC midnight,
// which west of UTC names the day before and would label every bar wrongly.
export function trendDays(days, count = 7) {
  return days.slice(-count).map((d) => ({
    at: localMidnight(d.date),
    ok: d.succeeded,
    failed: d.failed,
    other: Math.max(0, d.runs - d.succeeded - d.failed),
  }));
}

export function localMidnight(date) {
  const [y, m, d] = String(date).split('-').map(Number);
  return new Date(y, m - 1, d).getTime();
}

// activity is the three figures the board sets above its bar chart: how many runs the whole series
// holds, how many of them failed, and the busiest day of it, named as a weekday. busiest is null
// for a series with no run at all, and the panel then shows its empty state instead.
export function activity(days) {
  const runs = days.reduce((n, d) => n + d.runs, 0);
  const failed = days.reduce((n, d) => n + d.failed, 0);
  const top = days.reduce((best, d) => (best && best.runs >= d.runs ? best : d), null);
  return { runs, failed, busiest: top && top.runs > 0 ? weekday(top.date) : null, busiestRuns: top?.runs ?? 0 };
}

const weekday = (date) => new Date(localMidnight(date)).toLocaleDateString('en-GB', { weekday: 'short' });

// runTimes turns the window's buckets into the readings of ui/Spark.jsx RunTimeChart: each day's
// median and 95th percentile, oldest first, under the date the chart's tick row prints. It slices
// to the window the toggle names, as a tile's sparkline does (ADR 0060 rule 3): the answer carries
// twice the window, and a chart quietly covering 14 days under a toggle reading 7 is the very
// disagreement that record was written about. A day on which no run finished is null in both
// series, which the chart draws as a gap rather than a fall to zero.
export const runTimes = (days, window = days.length) =>
  days.slice(-window).map((d) => ({ label: dayDate(d.date), median: d.medianSeconds, p95: d.p95Seconds }));

const dayDate = (date) => new Date(localMidnight(date)).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' });

// failureBars reads the `failures` field of GET /api/runs/stats as the board's bar rows: where in
// the project's pipelines the window's failures happened, worst first as the server orders them,
// at most five. Only the wording is ours. Each bar is a share of the worst row, so the longest row
// is always full and the rest are read against it rather than against a hidden scale; the share
// never falls under 2, because a bar that renders as nothing reads as a row with no failures at
// all. The implicit __default stage of a pipeline without stages is left out of the name
// (lib/run.js path), and a reason the server did not record is absent rather than an empty quote.
export function failureBars(failures) {
  const rows = failures ?? [];
  const worst = Math.max(1, ...rows.map((f) => f.failures));
  return rows.map((f) => ({
    key: `${f.pipelineId}\n${f.stage}`,
    name: path(f.pipeline, f.stage),
    failures: f.failures,
    share: Math.max(2, Math.round((f.failures / worst) * 100)),
    reason: f.reason || null,
  }));
}

// alerts is the row of chips under the heading: what needs a look right now, each with the tone of
// the thing it is about and the words a reader can act on. Nothing wrong anywhere answers [], and
// the row is then left out rather than drawn empty. A count the caller cannot read is undefined,
// not 0, and makes no chip: "no approvals waiting" is a claim we cannot make without the list.
export function alerts({ failing, waiting, pools }) {
  const out = [];
  if (failing > 0) out.push({ key: 'failing', tone: 'bad', lamp: 'failed', text: failing === 1 ? '1 pipeline failing' : `${failing} pipelines failing` });
  if (waiting > 0) out.push({ key: 'waiting', tone: 'wait', lamp: 'held', text: waiting === 1 ? '1 approval waiting for you' : `${waiting} approvals waiting for you` });
  const worst = (pools ?? []).reduce((best, p) => ((p.agents?.offline ?? 0) > (best?.agents?.offline ?? 0) ? p : best), null);
  const off = worst?.agents?.offline ?? 0;
  if (off > 0) out.push({ key: 'offline', tone: 'warn', lamp: 'offline', text: `${off} ${off === 1 ? 'agent' : 'agents'} offline in ${worst.name}`, href: `/agents?pool=${encodeURIComponent(worst.name)}` });
  return out;
}

// projectChip is the one chip beside a project's name on its own Dashboard: the loudest thing that
// needs a person, in the words and the order alerts() and health() already grade a project by, so
// the project row on the Overview and the chip on the project's own screen never disagree.
// `failing` and `waiting` are counts; undefined is a count that has not come back, which is not
// zero, and the chip then says so rather than reading "nothing needs a look" while its polls are
// still in flight; null is a count there is nothing to read (a user who can decide no approval
// anywhere sees no approvals, which is not a claim that none wait for somebody else). `failed`
// says a read came back refused, which is not the same as one still on its way: a chip reading
// "still reading" for ever is a lie about a call that already ended. Anything already known to be
// wrong is still said first, because a count that failed does not make a count that arrived
// untrue. Quiet is the idle tint and never the good-news green: a dashboard with nothing wrong has
// not achieved anything, it has only nothing to report.
export function projectChip({ failing, waiting, failed }) {
  const loudest = alerts({ failing, waiting })[0];
  if (loudest) return { lamp: loudest.lamp, label: loudest.text };
  if (failed) return { lamp: 'unknown', label: 'Could not be read' };
  if (failing === undefined || waiting === undefined) return { lamp: 'unknown', label: 'Still reading' };
  return { lamp: 'skipped', label: 'Nothing needs a look' };
}

// withFigures hangs each project's window figures (runs, success rate, median) on its Overview row.
// Three states, and they must not be confused: a row the answer carries gets its figures, a project
// the answer leaves out had no run in the window and gets null, and no answer at all - the read
// failed, or is on its way - leaves figures undefined, which claims nothing about the project.
// Names ignore case (lib/names.js), so the two sides are matched the way the server compares them.
export function withFigures(rows, projects) {
  if (!projects) return rows;
  return rows.map((r) => ({ ...r, figures: projects.find((p) => sameName(p.project, r.project)) ?? null }));
}

// initials are the project tile's two letters: the first letter of its first two words, splitting on
// the separators a project name may hold (ADR 0025 "Names that ignore case").
export function initials(name) {
  const parts = String(name).split(/[^A-Za-z0-9]+/).filter(Boolean);
  const letters = parts.length > 1 ? parts[0][0] + parts[1][0] : (parts[0] ?? '').slice(0, 2);
  return letters.toUpperCase();
}

// health grades a project row for its chip: a pipeline whose newest run failed is the loudest thing
// about a project, then a review that waits, then its success rate. A project the caller cannot
// read has no grade at all. Quiet needs figures that came back without this project in them
// (null); figures that never came back (undefined) say nothing, so the row is not called quiet
// while the window's read is on its way or after it failed.
export function health(row) {
  if (!row.readable) return { lamp: 'unknown', label: 'No access' };
  if (row.failed > 0) return { lamp: 'failed', label: 'Failing' };
  if (row.waiting > 0) return { lamp: 'held', label: 'Review' };
  if (row.figures?.successRate != null && row.figures.successRate < 80) return { lamp: 'issues', label: 'Shaky' };
  if (row.figures === null) return { lamp: 'skipped', label: 'Quiet' };
  return { lamp: 'succeeded', label: 'Healthy' };
}

// activeWords says what a project has in flight, from the newest run of each of its pipelines.
export const activeWords = (row) => (!row.readable ? NO_DATA : row.active === 0 ? 'Idle' : `${row.active} running or queued`);
