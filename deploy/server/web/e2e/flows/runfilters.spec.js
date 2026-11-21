// SPDX-License-Identifier: Apache-2.0
//
// The Runs tab's filter bar: the filter icon is centred in the text input at its left edge, the clear
// button is enabled only while a filter is set, and the filters live in the address, so a reload keeps
// them and Clear removes them.
import { test, expect, as, pickOption } from '../setup.mjs';

test.use({ storageState: as('admin') });

const box = (page) => page.getByRole('searchbox', { name: 'Filter by pipeline name or run number' });
const clear = (page) => page.getByRole('button', { name: 'Clear filters' });
const runs = (page) => page.getByRole('region', { name: 'Runs', exact: true }).locator('ul > li');

test('the filter icon sits vertically centred at the left edge of the input', async ({ page }) => {
  await page.goto('/p/web/pipelines?tab=runs');
  await expect(box(page)).toBeVisible();
  const input = await box(page).boundingBox();
  const icon = await page.locator('label:has(input[type=search]) > span').first().boundingBox();
  expect(Math.abs(icon.y + icon.height / 2 - (input.y + input.height / 2))).toBeLessThanOrEqual(1.5);
  expect(icon.x).toBeGreaterThanOrEqual(input.x);
  expect(icon.x + icon.width).toBeLessThan(input.x + 32); // the text starts after it
});

test('Clear is enabled only while a filter is set, and clears every control and the address', async ({ page }) => {
  await page.goto('/p/web/pipelines?tab=runs');
  await expect(runs(page).first()).toBeVisible();
  await expect(clear(page)).toBeDisabled();
  await box(page).fill('deploy-halt');
  await pickOption(page, 'State', 'Failed');
  await expect(clear(page)).toBeEnabled();
  await expect(page).toHaveURL(/tab=runs/);
  await expect(page).toHaveURL(/q=deploy-halt/);
  await expect(page).toHaveURL(/state=failed/);

  await clear(page).click();
  await expect(clear(page)).toBeDisabled();
  await expect(box(page)).toHaveValue('');
  await expect(page.getByRole('combobox', { name: 'State', exact: true })).toHaveValue('Any state');
  await expect(page).toHaveURL(/tab=runs/);
  await expect(page).not.toHaveURL(/q=|state=/);
});

test('the filters come back after a reload, and after leaving the page and going Back', async ({ page }) => {
  await page.goto('/p/web/pipelines?tab=runs');
  await expect(runs(page).first()).toBeVisible();
  await box(page).fill('deploy-halt');
  await pickOption(page, 'Branch', 'main');
  await expect(page).toHaveURL(/q=deploy-halt/);
  await expect(page).toHaveURL(/branch=main/);
  await page.reload();
  await expect(box(page)).toHaveValue('deploy-halt');
  await expect(page.getByRole('combobox', { name: 'Branch', exact: true })).toHaveValue('main');
  await expect(runs(page).first()).toBeVisible();
  await expect(runs(page).filter({ hasNotText: 'deploy-halt' })).toHaveCount(0);

  await runs(page).first().getByRole('link').first().click();
  await expect(page).toHaveURL(/\/runs\/\d+/);
  await page.goBack();
  await expect(box(page)).toHaveValue('deploy-halt');
  await expect(page.getByRole('combobox', { name: 'Branch', exact: true })).toHaveValue('main');
});

test('the pickers list the real repositories, requesters and branches of the project', async ({ page }) => {
  const facets = await (await page.request.get('/api/runs/facets?project=web', { headers: { 'X-Requested-With': 'minzo' } })).json();
  expect(facets.repositories.length).toBeGreaterThan(0);
  await page.goto('/p/web/pipelines?tab=runs');
  await expect(runs(page).first()).toBeVisible();
  await page.getByRole('combobox', { name: 'Repository', exact: true }).click();
  for (const repo of facets.repositories) await expect(page.getByRole('option', { name: repo, exact: true })).toBeVisible();
});
