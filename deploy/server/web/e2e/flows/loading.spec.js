// SPDX-License-Identifier: Apache-2.0
//
// ADR 0046: a page that is loading shows a skeleton shaped like its content (header, tabs, stage
// cards, log area on the run page) with a shimmer, still under reduced motion, then the content.
// Dots in a pressed button, a delete popup that opens before its preview is there, and the line at
// the top while a page loads.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['409 /api/pools'] });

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

// hold keeps every answer to url pending until the returned function is called.
async function hold(page, url, fulfill) {
  let release;
  const gate = new Promise((r) => (release = r));
  await page.route(url, async (route) => {
    await gate;
    await (fulfill ? route.fulfill(fulfill) : route.continue());
  });
  return release;
}

test('a popup button shows dots while its call runs, and only then', async ({ page }) => {
  const release = await hold(page, '**/api/pools', { status: 409, contentType: 'application/json', body: '{"error":{"code":"conflict","message":"the name is taken"}}' });
  await page.route('**/api/pools', (route) => (route.request().method() === 'POST' ? route.fallback() : route.continue()));
  await page.goto('/pools');
  await page.getByRole('button', { name: 'New pool' }).click();
  const dialog = page.getByRole('dialog', { name: 'New pool' });
  await dialog.getByLabel('Name').fill('e2e-dots');
  const create = dialog.getByRole('button', { name: 'Create pool' });
  await expect(create.locator('.dots')).toHaveCount(0);
  await create.click();
  await expect(create.locator('.dots')).toBeVisible();
  await expect(create).toBeDisabled();
  expect(await create.evaluate((e) => getComputedStyle(e).opacity)).toBe('1');
  release();
  await expect(dialog.getByText('The name is taken.')).toBeVisible();
  await expect(create.locator('.dots')).toHaveCount(0);
  await expect(create).toBeEnabled();
});

test('a delete popup opens at once and becomes the confirmation', async ({ page }) => {
  const id = seed().runs.redeploy.id;
  const release = await hold(page, `**/api/runs/${id}/delete-preview`);
  await page.goto(`/runs/${id}`);
  await page.getByRole('button', { name: 'More actions for this run' }).click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  const dialog = page.getByRole('dialog', { name: /^Delete run #/ });
  await expect(dialog).toContainText('Checking what will be removed');
  await expect(dialog.getByRole('button', { name: 'Delete run' })).toBeDisabled();
  release();
  await expect(dialog).toContainText('This deletes for good:');
  await expect(dialog).toHaveCount(1);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toHaveCount(0);
});

test('the line at the top runs while a page loads its first data, and a refresh does not start it', async ({ page }) => {
  await page.goto('/p/web');
  await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
  const line = page.locator('.page-line');
  await expect(line).toHaveCount(0);
  const release = await hold(page, /\/api\/connections(\?|$)/);
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Connections', exact: true }).click();
  await expect(page).toHaveURL(/\/connections$/);
  await expect(line).toHaveCount(1);
  const width = () => line.locator('i').evaluate((e) => e.getBoundingClientRect().width / innerWidth);
  await expect.poll(width).toBeGreaterThan(0.3);
  expect(await width()).toBeLessThan(0.95); // it does not reach the end before the data does
  release();
  await expect(line).toHaveCount(0);
  // the page reads its list again when the tab is shown, as every poll does: no new line
  const again = page.waitForResponse(/\/api\/connections(\?|$)/);
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await again;
  await page.waitForTimeout(300);
  await expect(line).toHaveCount(0);
});
