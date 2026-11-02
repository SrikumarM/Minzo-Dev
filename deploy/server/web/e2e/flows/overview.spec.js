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
