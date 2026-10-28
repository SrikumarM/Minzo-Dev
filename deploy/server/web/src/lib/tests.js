// SPDX-License-Identifier: Apache-2.0
//
// The run page's Tests tab (docs/web-ui.md section 6, Tests): totals over the test runs of
// GET /api/runs/{id}/tests, the job a result came from, percentages and short durations.
import { named } from './run.js';

// testTotals sums the counts and durations of test runs.
export function testTotals(runs) {
  const t = { passed: 0, failed: 0, skipped: 0, total: 0, durationMs: 0 };
  for (const r of runs) {
    t.passed += r.passed;
    t.failed += r.failed;
    t.skipped += r.skipped;
    t.durationMs += r.durationMs;
  }
  t.total = t.passed + t.failed + t.skipped;
  return t;
}

// passRate is the share of the tests that ran (passed or failed) that passed, as "97.5%"; "-" when none ran.
export function passRate(t) {
  const ran = t.passed + t.failed;
  return ran === 0 ? '-' : percent(t.passed, ran);
}

// percent is covered out of total with one decimal, "-" for an empty total; it never rounds up to 100%.
export function percent(covered, total) {
  if (!total) return '-';
  const p = Math.floor((1000 * covered) / total) / 10;
  return `${p.toFixed(1)}%`;
}

// resultJob names the stage, job and attempt a test run or coverage summary came from: "Build > test (linux)".
export function resultJob(r) {
  const job = r.instance ? `${named(r.job)} (${r.instance})` : named(r.job);
  const parts = [r.stage && named(r.stage), job].filter(Boolean);
  const where = parts.join(' > ') || `Dispatch ${r.dispatchId}`;
  return r.attempt > 1 ? `${where}, attempt ${r.attempt}` : where;
}

// ms formats a duration in milliseconds: "850 ms" under a second, else the span of seconds with
// one decimal under a minute ("12.4 s"), else minutes and seconds ("4 min 11 s").
export function ms(n) {
  if (n < 1000) return `${Math.max(0, Math.round(n))} ms`;
  if (n < 60000) return `${(Math.floor(n / 100) / 10).toFixed(1)} s`;
  const s = Math.floor(n / 1000);
  return s % 60 ? `${Math.floor(s / 60)} min ${s % 60} s` : `${s / 60} min`;
}

// failedFirst orders test runs with failures first, keeping the server's order otherwise.
export const failedFirst = (runs) => [...runs].sort((a, b) => (b.failed > 0) - (a.failed > 0));
