// SPDX-License-Identifier: Apache-2.0
//
// ADR 0046: a page that is loading shows a skeleton shaped like its content (header, tabs, stage
// cards, log area on the run page) with a shimmer, still under reduced motion, then the content.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

// holdRun keeps the run read of the page pending until release() is called.
async function holdRun(page, id) {
  let release;
  const gate = new Promise((r) => (release = r));
  await page.route(`**/api/runs/${id}`, async (route) => {
    await gate;
    await route.continue();
  });
  return release;
}
const sweep = (loc) => loc.first().evaluate((e) => getComputedStyle(e).animationName);

test('the run page shows a skeleton with a shimmer until the run arrives', async ({ page }) => {
  const id = seed().runs.redeploy.id;
  const release = await holdRun(page, id);
  await page.goto(`/runs/${id}`);
  const loading = page.getByRole('status').filter({ hasText: `Loading run ${id}` });
  await expect(loading).toBeVisible();
  expect(await loading.locator('.skeleton').count()).toBeGreaterThan(10);
  expect(await sweep(loading.locator('.skeleton'))).toBe('skeleton-sweep');
  await expect(page.getByRole('heading', { level: 1 })).toHaveCount(0);
  release();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(loading).toHaveCount(0);
});

test('under reduced motion the skeleton is still', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const id = seed().runs.redeploy.id;
  const release = await holdRun(page, id);
  await page.goto(`/runs/${id}`);
  const loading = page.getByRole('status').filter({ hasText: `Loading run ${id}` });
  await expect(loading).toBeVisible();
  expect(await sweep(loading.locator('.skeleton'))).toBe('none');
  release();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
});

test('a list panel loads as rows, not as the word Loading', async ({ page }) => {
  let release;
  const gate = new Promise((r) => (release = r));
  await page.route('**/api/projects/web/pipelines?failing=true*', async (route) => {
    await gate;
    await route.continue();
  });
  await page.goto('/p/web?tab=failing');
  const failing = page.getByRole('region', { name: 'Failing pipelines' });
  await expect(failing.getByRole('status')).toContainText('Loading');
  expect(await failing.locator('.skeleton').count()).toBeGreaterThan(5);
  release();
  await expect(failing.getByRole('status')).toHaveCount(0);
});
