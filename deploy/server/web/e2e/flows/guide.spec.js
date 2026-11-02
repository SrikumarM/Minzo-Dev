// SPDX-License-Identifier: Apache-2.0
//
// The Guide (U12) and the old Tasks address (M14d): looking up a task (F4), the status of a task with
// and without its manifest (AE14), /tasks opening the Guide (AE12), a link out of the Guide shown as text (AE15), markup in a page shown as text
// (R54), links that stay inside the SPA, and the screenshots of both screens (R9).
import { test, expect, as, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const h1 = (page, name) => page.getByRole('heading', { level: 1, name, exact: true });
const taskRow = (page, name) => page.getByRole('row').filter({ has: page.getByRole('link', { name, exact: true }) });
const noSideScroll = async (page) => {
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  await page.setViewportSize({ width: 1280, height: 800 });
};

test('F4: searching "copy" finds FileCopy@1 as Available, whose page has the inputs table and stays in the Guide', async ({ page }) => {
  await page.goto('/guide');
  await expect(h1(page, 'Guide')).toBeVisible();
  for (const ref of ['Pipeline YAML reference', 'Expressions', 'Variables', 'Logging commands']) {
    await expect(page.getByRole('link', { name: ref, exact: true })).toHaveAttribute('href', /^\/guide\//);
  }
  await expect(page.getByRole('heading', { level: 2, name: /^Utility/ })).toBeVisible();
  await expect(page.getByText('160 of 160 tasks')).toBeVisible();
  await noSideScroll(page);
  await shot(page, 'guide');

  // The page has loaded once; a full page load would drop this mark.
  await page.evaluate(() => (window.spa = true));
  await page.getByRole('searchbox', { name: 'Search tasks' }).fill('copy');
  await expect(page.getByRole('link', { name: 'CloudCli@1', exact: true })).toHaveCount(0);
  const row = taskRow(page, 'FileCopy@1');
  await expect(row.getByRole('cell').last()).toHaveText('Available');
  await row.getByRole('link').click();

  await expect(h1(page, 'FileCopy@1')).toBeVisible();
  await expect(page).toHaveURL('/guide/FileCopy');
  await expect(page.getByTestId('task-status')).toHaveText('Available');
  const inputs = page.getByRole('region', { name: 'Inputs' });
  await expect(inputs.getByRole('columnheader', { name: 'Input', exact: true })).toBeVisible();
  await expect(inputs.getByRole('cell', { name: 'SourceFolder', exact: true })).toBeVisible();
  expect(await page.evaluate(() => window.spa)).toBe(true);
  await noSideScroll(page);
  await shot(page, 'guide-page');

  // A link to a heading on another Guide page opens that page there, still without a page load.
  await page.getByRole('main').getByRole('link', { name: 'Guide', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Search tasks' }).fill('BashScript');
  await page.getByRole('link', { name: 'BashScript@1', exact: true }).click();
  await page.getByRole('link', { name: '../variables.md' }).click();
  await expect(h1(page, 'Variables')).toBeVisible();
  await expect(page).toHaveURL('/guide/variables#environment-variable-mapping');
  const mapping = page.getByRole('heading', { name: 'Environment-variable mapping' });
  await expect(mapping).toBeInViewport();
  await expect(mapping).toBeFocused();

  // A link to a heading on the same page scrolls to it.
  await page.evaluate(() => scrollTo(0, 0));
  await page.getByRole('link', { name: 'Predefined variables', exact: true }).first().click();
  await expect(page).toHaveURL('/guide/variables#predefined-variables');
  await expect(page.getByRole('heading', { name: 'Predefined variables', exact: true })).toBeInViewport();
  expect(await page.evaluate(() => window.spa)).toBe(true);
});

test('AE14: CloudCli@1 is not in v1, and /tasks opens the Guide, which lists FileCopy@1 with its link', async ({ page }) => {
  await page.goto('/guide');
  await page.getByLabel('Availability').selectOption({ label: 'Not in v1' });
  await page.getByLabel('Tier').selectOption('Cloud');
  await expect(page.getByRole('link', { name: 'FileCopy@1', exact: true })).toHaveCount(0);
  const row = taskRow(page, 'CloudCli@1');
  await expect(row.getByRole('cell').nth(1)).toHaveText('Cloud');
  await expect(row.getByRole('cell').last()).toHaveText('Not in v1: provider-pluggable via a cloud connection; backlog');
  await page.getByRole('searchbox', { name: 'Search tasks' }).fill('no task has this');
  await expect(page.getByText('No task matches this search and these filters.')).toBeVisible();
  await page.getByRole('button', { name: 'Clear search and filters' }).click();
  await expect(page.getByText('160 of 160 tasks')).toBeVisible();

  await page.goto('/guide/CloudCli');
  await expect(h1(page, 'CloudCli@1')).toBeVisible();
  await expect(page.getByTestId('task-status')).toHaveText('Not in v1: provider-pluggable via a cloud connection; backlog');

  // AE12: the Tasks screen is gone; its address opens the Guide, whose list has every task.
  await page.goto('/tasks');
  await expect(page).toHaveURL(/\/guide$/);
  await expect(h1(page, 'Guide')).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Tasks' })).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'FileCopy@1', exact: true })).toHaveAttribute('href', '/guide/FileCopy');
  await expect(page.getByText('160 of 160 tasks')).toBeVisible();
  await noSideScroll(page);
  await page.getByRole('link', { name: 'FileCopy@1', exact: true }).click();
  await expect(h1(page, 'FileCopy@1')).toBeVisible();
});

test('AE15 and R54: a link out of the Guide is plain text, and markup in a page is text', async ({ page }) => {
  await page.goto('/guide/FileCopy');
  await expect(page.getByText('See task-map.', { exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'task-map' })).toHaveCount(0);
  await expect(page.locator('a[href*="migration"]')).toHaveCount(0);

  await page.goto('/guide/ConfigTransform');
  await expect(page.getByText('<appSettings>').first()).toBeVisible();
  await expect(page.locator('main appSettings, main configuration')).toHaveCount(0);
});
