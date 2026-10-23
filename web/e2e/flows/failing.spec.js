// SPDX-License-Identifier: Apache-2.0
//
// F2 / AE3: a failed run is listed under Failing pipelines with its first error; the row opens the
// run, and the run's error opens the step's log at its ##[error] line.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('broken is failing, and its error opens the log at the ##[error] line', async ({ page }) => {
  const run = seed().runs.broken;
  const error = 'Run unit tests: Unit tests failed: 3 of 120';
  await page.goto('/p/web');
  const row = page.getByRole('region', { name: /^Failing pipelines/ }).getByRole('listitem').filter({ hasText: `broken ${run.buildNumber}` });
  await expect(row).toContainText(error);
  await row.getByRole('link', { name: `broken ${run.buildNumber}` }).click();
  await expect(page).toHaveURL(new RegExp(`/runs/${run.id}$`));

  await page.getByRole('button', { name: error }).click();
  // The opened line is marked by style only, so the class is the one handle on it.
  const marked = page.getByRole('region', { name: 'Log lines' }).locator('.log-mark');
  await expect(marked).toHaveCount(1);
  await expect(marked).toContainText('Unit tests failed: 3 of 120');
  await expect(marked).toHaveClass(/log-error/);
});
