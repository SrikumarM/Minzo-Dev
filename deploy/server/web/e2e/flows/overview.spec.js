// SPDX-License-Identifier: Apache-2.0
//
// The all-projects Overview (/overview): the chips and the six window figures that stay on screen,
// and the strip of five sections over them, which is the one a project's Dashboard uses.
import { test, expect, as, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const strip = (page) => page.getByRole('group', { name: 'Overview sections' });
const tile = (page, label) => page.locator('dl > div').filter({ has: page.getByText(label, { exact: true }) });

test('All projects in the switcher opens the overview of every project', async ({ page }) => {
  await page.goto('/p/web');
  await page.getByRole('button', { name: /^Project: web/ }).click();
  await page.getByRole('link', { name: 'All projects' }).click();
  await expect(page).toHaveURL(/\/overview$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Project: all projects' })).toBeVisible();

  // Projects is a tab now, so the table opens from the strip rather than standing under the chart.
  await strip(page).getByRole('button', { name: 'Projects' }).click();
  await expect(page).toHaveURL(/\/overview\?tab=projects$/);
  const table = page.getByRole('table').first();
  await expect(table.getByRole('link', { name: 'web', exact: true })).toBeVisible();
  await expect(table.getByRole('columnheader', { name: 'Success, 7 days' })).toBeVisible();
  await shot(page, 'overview');

  // ?tab= survives a reload, and the row still opens that project's own Dashboard.
  await page.reload();
  await expect(page.getByRole('table').first().getByRole('link', { name: 'web', exact: true })).toBeVisible();
  await page.getByRole('table').first().getByRole('link', { name: 'web', exact: true }).click();
  await expect(page).toHaveURL(/\/p\/web$/);
});

test('the overview shows six figures and five sections, one open at a time', async ({ page }) => {
  await page.goto('/overview');
  for (const label of ['Runs', 'Success rate', 'Median run time', 'In progress', 'Agents online', 'Waiting for review']) {
    await expect(tile(page, label)).toBeVisible();
  }
  await expect(tile(page, 'Runs').locator('dd').first()).toHaveText(/^\d+$/);
  await expect(tile(page, 'Success rate').locator('dd').first()).toHaveText(/^(\d+(\.\d)?%|No data)$/);
  await expect(tile(page, 'Agents online').locator('dd').first()).toHaveText(/^\d+ of \d+$/); // the admin may view pools

  await expect(strip(page).getByRole('button')).toHaveText([/^Run activity/, /^Waiting for your review/, /^Projects/, /^Recent runs/, /^Agent pools/]);
  // the bare /overview is the first section, and the chart draws the window the toggle names
  await expect(strip(page).getByRole('button', { name: 'Run activity' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('img', { name: /^Runs per day, last 7 days\. .*Today: \d+ succeeded, \d+ failed, \d+ other\.$/ })).toBeVisible();
  await page.getByRole('button', { name: '30 days' }).click();
  await expect(page.getByRole('img', { name: /^Runs per day, last 30 days\./ })).toBeVisible();

  // Agent pools is the one section that can bubble, and it carries the offline agents of all pools.
  await strip(page).getByRole('button', { name: /^Agent pools/ }).click();
  await expect(page).toHaveURL(/\/overview\?tab=pools$/);
  const pools = page.getByRole('region', { name: 'Agent pools' });
  await expect(pools.getByRole('listitem').first().getByRole('img')).toBeVisible();
  await expect(pools.getByRole('link').first()).toHaveAttribute('href', /^\/agents\?pool=/);
  await shot(page, 'overview-widgets');

  // Back to the first section and the address is bare again, so the sidebar link and it are one page.
  await strip(page).getByRole('button', { name: 'Run activity' }).click();
  await expect(page).toHaveURL(/\/overview$/);
});
