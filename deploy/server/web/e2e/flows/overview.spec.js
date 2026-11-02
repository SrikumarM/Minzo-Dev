// SPDX-License-Identifier: Apache-2.0
import { test, expect, as, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('All projects in the switcher opens the overview of every project', async ({ page }) => {
  await page.goto('/p/web');
  await page.getByRole('button', { name: /^Project: web/ }).click();
  await page.getByRole('link', { name: 'All projects' }).click();
  await expect(page).toHaveURL(/\/overview$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
  const table = page.getByRole('table').first();
  await expect(table.getByRole('link', { name: 'web', exact: true })).toBeVisible();
  await expect(table.getByRole('columnheader', { name: 'Waiting for review' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Project: all projects' })).toBeVisible();
  await shot(page, 'overview');
  await table.getByRole('link', { name: 'web', exact: true }).click();
  await expect(page).toHaveURL(/\/p\/web$/);
  await page.reload();
  await page.goto('/overview');
  await expect(page.getByRole('table').first()).toBeVisible();
});

test('the overview shows six figures, the 7-day runs chart and the health of each agent pool', async ({ page }) => {
  await page.goto('/overview');
  const tile = (label) => page.locator('dl > div').filter({ has: page.getByText(label, { exact: true }) });
  for (const label of ['Runs today', 'Success rate', 'Median duration', 'Running or queued', 'Agents online', 'Waiting for review']) {
    await expect(tile(label)).toBeVisible();
  }
  await expect(tile('Runs today').locator('dd').first()).toHaveText(/^\d+$/);
  await expect(tile('Success rate').locator('dd').first()).toHaveText(/^(\d+%|-)$/);
  await expect(tile('Agents online').locator('dd').first()).toHaveText(/^\d+ of \d+$/); // the admin may view pools

  const chart = page.getByRole('img', { name: /^Runs per day, last 7 days\. .*Today: \d+ succeeded, \d+ failed, \d+ other\.$/ });
  await expect(chart).toBeVisible();
  const pools = page.getByRole('region', { name: 'Agent pools' });
  await expect(pools.getByRole('listitem').first().getByRole('img')).toBeVisible();
  await expect(pools.getByRole('link').first()).toHaveAttribute('href', /^\/agents\?pool=/);
  await shot(page, 'overview-widgets');
});
