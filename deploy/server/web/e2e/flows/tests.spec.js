// SPDX-License-Identifier: Apache-2.0
//
// The run page's Tests tab: the totals, a failed test run whose cases open to their message and
// stack, the coverage table, and the empty state. The seeded runs publish no tests, so the two
// tests routes answer from the page's network layer.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const results = (runId) => ({
  runId,
  testRuns: [
    { id: 1, dispatchId: 5, stage: 'Build', job: 'test', attempt: 1, stepSeq: 2, title: 'integration', format: 'JUnit', passed: 40, failed: 0, skipped: 0, durationMs: 3000, artifact: '', createdAt: '2026-10-28T09:00:00Z' },
    { id: 2, dispatchId: 5, stage: 'Build', job: 'test', attempt: 1, stepSeq: 3, title: 'unit', format: 'TRX', configuration: 'Release', passed: 410, failed: 2, skipped: 5, durationMs: 81234, artifact: 'TestResults_5_3_ABCD', createdAt: '2026-10-28T09:00:00Z' },
  ],
  coverage: [{ id: 7, dispatchId: 5, stage: 'Build', job: 'test', attempt: 1, stepSeq: 4, format: 'Cobertura', files: 1, linesCovered: 1070, linesTotal: 1300, branchesCovered: 110, branchesTotal: 180, artifact: 'Coverage_5_4_ABCD', createdAt: '2026-10-28T09:00:00Z' }],
  truncated: false,
});

test('the Tests tab shows totals, failed cases and coverage', async ({ page }) => {
  const r = seed().runs.redeploy;
  await page.route(`**/api/runs/${r.id}/tests`, (route) => route.fulfill({ json: results(r.id) }));
  await page.route(`**/api/runs/${r.id}/tests/2`, (route) =>
    route.fulfill({
      json: { id: 2, failures: [{ name: 'Divides', class: 'Calc.Tests', message: 'Expected 2, was 3', stack: 'at Calc.Tests.Divides() line 14', durationMs: 20 }] },
    }),
  );
  await page.goto(`/runs/${r.id}`);
  await page.getByRole('button', { name: 'Tests', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Tests', exact: true })).toHaveAttribute('aria-pressed', 'true');

  const summary = page.getByRole('region', { name: 'Test summary' });
  await expect(summary).toContainText(/Total tests\s*457/);
  await expect(summary).toContainText(/Failed\s*2/);
  await expect(summary).toContainText(/Pass rate\s*99\.5%/);

  const runs = page.getByRole('region', { name: /^Test runs/ });
  await expect(runs.getByRole('row').nth(1)).toContainText('unit'); // the failed run comes first
  const show = runs.getByRole('button', { name: 'Show 2 failed tests' });
  await expect(show).toHaveAttribute('aria-expanded', 'false');
  await show.click();
  await expect(runs.getByRole('button', { name: 'Hide failed tests' })).toHaveAttribute('aria-expanded', 'true');
  const failed = page.getByRole('list', { name: 'Failed tests of unit' });
  await expect(page.getByText('Showing the first 1 of 2 failed tests.')).toBeVisible();
  await failed.getByText('Divides', { exact: true }).click();
  await expect(failed).toContainText('Expected 2, was 3');
  await expect(failed).toContainText('at Calc.Tests.Divides() line 14');

  const coverage = page.getByRole('region', { name: 'Code coverage', exact: true });
  await expect(coverage).toContainText('82.3%');
  await expect(coverage).toContainText('1,070 of 1,300');
  await expect(coverage).toContainText('Coverage_5_4_ABCD');
  await shot(page, 'run-tests');
});

test('a run without results says which tasks publish them', async ({ page }) => {
  const r = seed().runs.redeploy;
  await page.goto(`/runs/${r.id}`);
  await page.getByRole('button', { name: 'Tests', exact: true }).click();
  await expect(page.getByText('No step of this run published test results or coverage.')).toBeVisible();
});
