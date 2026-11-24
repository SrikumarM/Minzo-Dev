// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { activeWords, activity, alerts, countDelta, durText, durationDelta, failureBars, health, initials, localMidnight, projectChip, rateDelta, rateText, rateTone, runTimes, series, trendDays, withFigures } from './stats.js';

// bucket is one day of GET /api/runs/stats, with the nulls the route really sends for a quiet day.
const bucket = (date, runs = 0, succeeded = 0, failed = 0, extra = {}) => ({
  date,
  runs,
  succeeded,
  failed,
  canceled: 0,
  completed: succeeded + failed,
  successRate: succeeded + failed ? (succeeded / (succeeded + failed)) * 100 : null,
  medianSeconds: succeeded + failed ? 300 : null,
  p95Seconds: null,
  deploys: 0,
  timeToFixSeconds: null,
  ...extra,
});

test('a rate is a percentage, not a fraction, and a null rate is no data', () => {
  assert.equal(rateText(92.24), '92.2%');
  assert.equal(rateText(100), '100%');
  assert.equal(rateText(0), '0%'); // everything that completed failed: a real reading, not a gap
  assert.equal(rateText(null), 'No data');
  assert.equal(rateTone(92.24), 'ok');
  assert.equal(rateTone(90), 'ok');
  assert.equal(rateTone(84), 'warn');
  assert.equal(rateTone(78), 'bad');
  assert.equal(rateTone(null), 'idle');
});

test('a null median is no data, never an instant run', () => {
  assert.equal(durText(425), '7 min 5 s');
  assert.equal(durText(0), '0 s');
  assert.equal(durText(null), 'No data');
});

test('a count delta names the window it compares against and stays neutral', () => {
  assert.deepEqual(countDelta(118, 109, 7), { text: '+9 vs last week', trend: 'idle' });
  assert.deepEqual(countDelta(100, 130, 30), { text: '-30 vs the 30 days before', trend: 'idle' });
  assert.deepEqual(countDelta(12, 12, 7), { text: 'no change vs last week', trend: 'idle' });
  assert.equal(countDelta(0, 0, 7), null); // nothing in either window: no chip
  assert.equal(countDelta(5, null, 7), null);
  assert.deepEqual(countDelta(3, 9, 7, 'bad'), { text: '-6 vs last week', trend: 'bad' });
  // an empty window before is not growth: a fresh install would otherwise claim a rising trend
  // in the good-news tint for its whole first window, from one reading
  assert.deepEqual(countDelta(28, 0, 30), { text: 'nothing vs the 30 days before', trend: 'idle' });
  assert.deepEqual(countDelta(1, 0, 7, 'ok'), { text: 'nothing vs last week', trend: 'idle' });
});

test('a rate delta is in points, and up is the good news', () => {
  assert.deepEqual(rateDelta(92.24, 94.39, 7), { text: '-2.2 pt vs last week', trend: 'bad' });
  assert.deepEqual(rateDelta(94.39, 92.24, 7), { text: '+2.2 pt vs last week', trend: 'ok' });
  assert.deepEqual(rateDelta(90, 90, 7), { text: 'level vs last week', trend: 'idle' });
  assert.equal(rateDelta(null, 94, 7), null); // nothing completed this window: nothing to compare
  assert.equal(rateDelta(94, null, 7), null);
});

test('a duration delta reads as news: faster is good whatever its sign', () => {
  assert.deepEqual(durationDelta(425, 477, 7), { text: '52 s faster', trend: 'ok' });
  assert.deepEqual(durationDelta(477, 425, 7), { text: '52 s slower', trend: 'bad' });
  assert.deepEqual(durationDelta(425, 425.4, 7), { text: 'level vs last week', trend: 'idle' });
  // under a second is level either way: span floors, so this would otherwise read "0 s faster"
  assert.deepEqual(durationDelta(425, 425.6, 7), { text: 'level vs last week', trend: 'idle' });
  assert.deepEqual(durationDelta(425.6, 425, 7), { text: 'level vs last week', trend: 'idle' });
  assert.deepEqual(durationDelta(425, 426.2, 7), { text: '1 s faster', trend: 'ok' });
  assert.equal(durationDelta(null, 477, 7), null);
  assert.equal(durationDelta(425, null, 7), null);
});

test('a series keeps a quiet day as a gap, not as a zero', () => {
  const days = [bucket('2026-11-16', 4, 4, 0), bucket('2026-11-17'), bucket('2026-11-18', 2, 1, 1)];
  assert.deepEqual(series(days, 'runs'), [4, 0, 2]);
  assert.deepEqual(series(days, 'successRate'), [100, null, 50]);
  assert.deepEqual(series(days, 'medianSeconds'), [300, null, 300]);

  // a tile's line covers the window its value names, not the comparison window the answer also
  // carries: the last N buckets, never all 2N
  assert.deepEqual(series(days, 'runs', 2), [0, 2]);
  assert.deepEqual(series(days, 'successRate', 1), [50]);
  assert.deepEqual(series(days, 'runs', 99), [4, 0, 2]); // a window longer than the answer is all of it
});

test('a bucket date is read as local midnight, so its weekday is the local one', () => {
  const t = localMidnight('2026-11-23');
  const d = new Date(t);
  assert.deepEqual([d.getFullYear(), d.getMonth(), d.getDate(), d.getHours()], [2026, 10, 23, 0]);
});

test('trendDays takes the last days as the bar chart wants them, with the rest counted as other', () => {
  const days = Array.from({ length: 14 }, (_, i) => bucket(`2026-11-${String(i + 10).padStart(2, '0')}`, i, i, 0));
  const bars = trendDays(days, 7);
  assert.equal(bars.length, 7);
  assert.equal(bars[0].at, localMidnight('2026-11-17'));
  assert.deepEqual(bars[6], { at: localMidnight('2026-11-23'), ok: 13, failed: 0, other: 0 });
  // 10 runs, 6 succeeded, 2 failed: the other 2 were canceled, skipped or are still going
  assert.deepEqual(trendDays([bucket('2026-11-23', 10, 6, 2)], 7), [{ at: localMidnight('2026-11-23'), ok: 6, failed: 2, other: 2 }]);
  // a count that cannot add up (a run counted twice) never draws a negative bar
  assert.equal(trendDays([bucket('2026-11-23', 1, 1, 1)], 7)[0].other, 0);
});

test('activity counts the whole series and names its busiest day', () => {
  const days = [bucket('2026-11-21', 5, 5, 0), bucket('2026-11-22', 9, 7, 2), bucket('2026-11-23', 3, 3, 0)];
  const a = activity(days);
  assert.deepEqual([a.runs, a.failed, a.busiestRuns], [17, 2, 9]);
  assert.equal(a.busiest, new Date(localMidnight('2026-11-22')).toLocaleDateString('en-GB', { weekday: 'short' }));
  assert.deepEqual(activity([bucket('2026-11-23')]), { runs: 0, failed: 0, busiest: null, busiestRuns: 0 });
  assert.deepEqual(activity([]), { runs: 0, failed: 0, busiest: null, busiestRuns: 0 });
});

test('alerts say only what is wrong, and only what the caller can see', () => {
  const pools = [
    { name: 'linux-build', agents: { idle: 2, busy: 5, offline: 1 } },
    { name: 'windows-iis', agents: { idle: 0, busy: 2, offline: 4 } },
  ];
  assert.deepEqual(alerts({ failing: 2, waiting: 3, pools }), [
    { key: 'failing', tone: 'bad', lamp: 'failed', text: '2 pipelines failing' },
    { key: 'waiting', tone: 'wait', lamp: 'held', text: '3 approvals waiting for you' },
    { key: 'offline', tone: 'warn', lamp: 'offline', text: '4 agents offline in windows-iis', href: '/agents?pool=windows-iis' },
  ]);
  assert.deepEqual(alerts({ failing: 1, waiting: 1, pools: [] }), [
    { key: 'failing', tone: 'bad', lamp: 'failed', text: '1 pipeline failing' },
    { key: 'waiting', tone: 'wait', lamp: 'held', text: '1 approval waiting for you' },
  ]);
  // nothing wrong, and counts the caller cannot read: no chip either way
  assert.deepEqual(alerts({ failing: 0, waiting: 0, pools: [{ name: 'spare', agents: { idle: 2 } }] }), []);
  assert.deepEqual(alerts({ failing: 0, waiting: undefined, pools: null }), []);
});

test('withFigures matches names the way the server does, and keeps unread apart from quiet', () => {
  const rows = [{ project: 'IBE-Web', readable: true }, { project: 'spare', readable: true }];
  const got = withFigures(rows, [{ project: 'ibe-web', runs: 118, successRate: 91, medianSeconds: 425 }]);
  assert.equal(got[0].figures.runs, 118);
  assert.equal(got[1].figures, null); // the answer left it out: no run in the window
  // no answer yet, or none at all: undefined, which claims nothing about any project
  assert.equal(withFigures(rows)[0].figures, undefined);
  assert.equal(withFigures(rows, undefined)[1].figures, undefined);
});

test('initials take two letters from a project name', () => {
  assert.equal(initials('payments-api'), 'PA');
  assert.equal(initials('ibe_web'), 'IW');
  assert.equal(initials('platform'), 'PL');
  assert.equal(initials('a'), 'A');
  assert.equal(initials('--'), '');
});

test('health puts the loudest thing about a project first', () => {
  const row = (extra) => ({ project: 'p', readable: true, failed: 0, waiting: 0, active: 0, figures: null, ...extra });
  assert.equal(health(row({ failed: 1, waiting: 2 })).label, 'Failing');
  assert.equal(health(row({ waiting: 2 })).label, 'Review');
  assert.equal(health(row({ figures: { successRate: 78 } })).label, 'Shaky');
  assert.equal(health(row({ figures: { successRate: 97 } })).label, 'Healthy');
  assert.equal(health(row({ figures: { successRate: null } })).label, 'Healthy'); // ran, nothing completed yet
  assert.equal(health(row({})).label, 'Quiet'); // the answer left it out: no run in the window
  // the window's figures were not read: nothing is known, so the project is not called quiet
  assert.equal(health(row({ figures: undefined })).label, 'Healthy');
  assert.equal(health({ project: 'p', readable: true, failed: 0, waiting: 0, active: 0 }).label, 'Healthy');
  assert.deepEqual(health(row({ readable: false })), { lamp: 'unknown', label: 'No access' });
});

test('activeWords says what is in flight without claiming to know what it cannot read', () => {
  assert.equal(activeWords({ readable: true, active: 0 }), 'Idle');
  assert.equal(activeWords({ readable: true, active: 3 }), '3 running or queued');
  assert.equal(activeWords({ readable: false, active: 0 }), 'No data');
});

test('runTimes slices to the window the toggle names, not to the whole answer', () => {
  // the answer carries twice the window; a chart over 14 days under a toggle reading 7 is the
  // disagreement ADR 0060 was written about
  const days = Array.from({ length: 14 }, (_, i) => ({ ...bucket(`2026-11-${String(11 + i).padStart(2, '0')}`), medianSeconds: 60 + i, p95Seconds: 200 + i }));
  const points = runTimes(days, 7);
  assert.equal(points.length, 7);
  assert.deepEqual(
    points.map((p) => [p.median, p.p95]),
    [
      [67, 207],
      [68, 208],
      [69, 209],
      [70, 210],
      [71, 211],
      [72, 212],
      [73, 213],
    ],
  );
  assert.match(points[0].label, /18 Nov/);
  // a window longer than the answer takes what there is, and no window takes all of it
  assert.equal(runTimes(days, 30).length, 14);
  assert.equal(runTimes(days).length, 14);
});

test('runTimes keeps a day with no finished run as a gap in both series', () => {
  const [one] = runTimes([bucket('2026-11-24')], 1);
  assert.equal(one.median, null, 'no run finished is not a run that took no time');
  assert.equal(one.p95, null);
});

test('failureBars reads the worst stage first and measures every bar against it', () => {
  const rows = failureBars([
    { pipeline: 'e2e-booking', pipelineId: 12, stage: 'Test', failures: 9, reason: 'The payment step times out against the sandbox' },
    { pipeline: 'web-deploy', pipelineId: 3, stage: 'Production', failures: 2, reason: null },
    { pipeline: 'broken', pipelineId: 5, stage: '__default', failures: 1, reason: null },
  ]);
  assert.deepEqual(
    rows.map((f) => [f.name, f.failures, f.share, f.reason]),
    [
      ['e2e-booking > Test', 9, 100, 'The payment step times out against the sandbox'],
      ['web-deploy > Production', 2, 22, null],
      // the implicit stage of a pipeline without stages is left out of the name, and a share of a
      // ninth still draws, because a bar that renders as nothing reads as no failures at all
      ['broken', 1, 11, null],
    ],
  );
  assert.equal(new Set(rows.map((f) => f.key)).size, 3, 'each row keys on its own pipeline and stage');
});

test('failureBars treats a field that has not landed as nothing to show', () => {
  assert.deepEqual(failureBars(undefined), []);
  assert.deepEqual(failureBars(null), []);
  assert.deepEqual(failureBars([]), []);
  // an empty reason is an absence, never an empty quotation under the bar
  assert.equal(failureBars([{ pipeline: 'p', pipelineId: 1, stage: 'Test', failures: 1, reason: '' }])[0].reason, null);
});

test('projectChip says the loudest thing, and never a green it has not earned', () => {
  assert.deepEqual(projectChip({ failing: 2, waiting: 1 }), { lamp: 'failed', label: '2 pipelines failing' });
  assert.deepEqual(projectChip({ failing: 0, waiting: 1 }), { lamp: 'held', label: '1 approval waiting for you' });
  assert.deepEqual(projectChip({ failing: 0, waiting: 0 }), { lamp: 'skipped', label: 'Nothing needs a look' });
  // a user who can decide no approval anywhere has nothing to read there, which is not a count
  assert.deepEqual(projectChip({ failing: 0, waiting: null }), { lamp: 'skipped', label: 'Nothing needs a look' });
  // a count still on its way is not a zero, and the chip must not call the project quiet yet
  assert.deepEqual(projectChip({ failing: undefined, waiting: 0 }), { lamp: 'unknown', label: 'Still reading' });
  assert.deepEqual(projectChip({ failing: 0, waiting: undefined }), { lamp: 'unknown', label: 'Still reading' });
  // but something already known to be wrong is said at once, whatever the other count is doing
  assert.deepEqual(projectChip({ failing: 1, waiting: undefined }), { lamp: 'failed', label: '1 pipeline failing' });
  // a read that came back refused is not one still on its way, and must not read as either
  assert.deepEqual(projectChip({ failing: undefined, waiting: 0, failed: true }), { lamp: 'unknown', label: 'Could not be read' });
  assert.deepEqual(projectChip({ failing: 2, waiting: undefined, failed: true }), { lamp: 'failed', label: '2 pipelines failing' });
});
