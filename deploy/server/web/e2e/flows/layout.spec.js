// SPDX-License-Identifier: Apache-2.0
//
// ADR 0046: screens fill the window beside the sidebar instead of stopping at a fixed width, and
// still never scroll the page sideways at phone width.
import { test, expect, as } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('a Guide page and the Dashboard use the full width of a wide window', async ({ page }) => {
  await page.setViewportSize({ width: 1800, height: 900 });
  await page.goto('/guide/FileCopy');
  const inputs = page.getByRole('region', { name: 'Inputs' });
  await expect(inputs).toBeVisible();
  const main = await page.getByRole('main').boundingBox();
  const table = await inputs.boundingBox();
  expect(main.width).toBeGreaterThan(1400); // not the old 1380px cap
  expect(table.width).toBeGreaterThan(main.width - 140 - 232 - 252); // the table fills the main area less its and the card's padding, the page tree and the outline beside it

  await page.goto('/p/web/pipelines');
  await expect(page.getByRole('heading', { level: 1, name: 'Pipelines' })).toBeVisible();
  expect((await page.getByRole('main').boundingBox()).width).toBeGreaterThan(1400);
});

test('full-width screens do not scroll sideways at 360px', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  for (const path of ['/guide/FileCopy', '/p/web', '/overview', '/organization/audit']) {
    await page.goto(path);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), path).toBeLessThanOrEqual(0);
  }
});
