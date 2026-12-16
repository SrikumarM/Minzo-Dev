// SPDX-License-Identifier: Apache-2.0
//
// ADR 0046: a page that is loading shows a skeleton shaped like its content (header, tabs, stage
// cards, log area on the run page) with a shimmer, still under reduced motion, then the content.
// Dots in a pressed button, a delete popup that opens before its preview is there, the line at the top
// while a page loads, and the opening page with the application's name.
import { test, expect, as, login, seed } from '../setup.mjs';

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

test('the opening page shows the name before the script runs, and leaves when the session is loaded', async ({ page }) => {
  const script = await hold(page, '**/assets/*.js');
  const me = await hold(page, '**/api/me');
  await page.goto('/p/web', { waitUntil: 'commit' });
  const splash = page.locator('#splash');
  const { appName } = await (await page.request.get('/api/org/identity', { headers: { 'X-Requested-With': 'minzo' } })).json();
  await expect(splash.locator('.splash-name')).toHaveText(appName);
  await expect(splash.locator('.splash-name i')).toHaveCount(appName.replace(/\s/g, '').length);
  await expect(splash.locator('.dots')).toBeVisible();
  const letter = splash.locator('.splash-name i').last();
  expect(await letter.evaluate((e) => getComputedStyle(e).animationName)).toBe('splash-letter');
  const box = await splash.boundingBox();
  expect([box.x, box.y, box.width, box.height]).toEqual([0, 0, ...Object.values(page.viewportSize())]);
  script();
  await page.waitForRequest('**/api/me');
  await expect(splash).toBeVisible(); // the same element goes on while the session loads
  me();
  await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
  await expect(splash).toHaveCount(0);

  // a redirect inside the app, here the name's link to the landing page, does not bring it back
  await page.evaluate(() => {
    window.splashes = 0;
    new MutationObserver((l) => l.forEach((m) => m.addedNodes.forEach((n) => n.id === 'splash' && window.splashes++))).observe(document.body, { childList: true });
  });
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Environments' }).click();
  await expect(page).toHaveURL(/\/environments$/);
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: appName, exact: true }).click();
  await expect(page).toHaveURL(/\/p\/web$/);
  expect(await page.evaluate(() => window.splashes)).toBe(0);
});

test('after a right password the opening page shows until the projects are loaded', async ({ browser }) => {
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await page.goto('/login');
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible();
  await expect(page.locator('#splash')).toHaveCount(0);
  const release = await hold(page, /\/api\/projects(\?|$)/);
  await login(page, 'viewer');
  await expect(page.locator('#splash .splash-name')).not.toBeEmpty();
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toHaveCount(0);
  release();
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible();
  await expect(page.locator('#splash')).toHaveCount(0);
  await context.close();
});
