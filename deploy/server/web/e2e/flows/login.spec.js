// SPDX-License-Identifier: Apache-2.0
//
// AE7: a user with a one-time password sees only "Choose a password" until they replace it, and
// then lands on their project's Dashboard. Also the sign-in and not-found screenshots (KTD10).
import { test, expect, as, login, seed, shot } from '../setup.mjs';

test('newcomer chooses a password before anything else loads', async ({ page }) => {
  const calls = [];
  page.on('request', (r) => {
    const path = new URL(r.url()).pathname;
    if (path.startsWith('/api/')) calls.push(path);
  });
  await page.goto('/login');
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible();
  await shot(page, 'login');
  await login(page, 'newcomer');
  await expect(page.getByRole('heading', { level: 1, name: 'Choose a password' })).toBeVisible();
  await expect(page.getByRole('navigation')).toHaveCount(0);
  // the sign-in page reads its single sign-on buttons (ADR 0048), the name and look of the
  // installation, and whether it still needs its first administrator
  expect([...new Set(calls)].sort()).toEqual(['/api/auth/login', '/api/auth/sso', '/api/me', '/api/org/identity', '/api/setup']);

  await page.getByLabel('Current password').fill(seed().users.newcomer);
  await page.getByLabel(/^New password/).fill('newcomer-own-password');
  await page.getByLabel('Repeat new password').fill('newcomer-own-password');
  await page.getByRole('button', { name: 'Save password' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
  await expect(page).toHaveURL(/\/p\/web$/);

  // KTD10: the screen for an address the router does not know.
  await page.goto('/p/web/no-such-page');
  await expect(page.getByRole('heading', { level: 1, name: 'Page not found' })).toBeVisible();
  await shot(page, 'not-found');
});

// R4, R17: the remembered project is found in any case; with none remembered the first listed opens.
test('a remembered project in another case still lands, and a project path in another case is spelled as stored', async ({ browser }) => {
  const context = await browser.newContext({ storageState: as('admin') });
  const page = await context.newPage();
  await page.addInitScript(() => localStorage.setItem('ci.lastProject', JSON.stringify('WEB')));
  await page.goto('/');
  await expect(page).toHaveURL(/\/p\/web$/);
  await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
  // AE2: a path typed in another case becomes the stored spelling, query kept.
  await page.goto('/p/PLATFORM/pipelines?x=1');
  await expect(page).toHaveURL(/\/p\/platform\/pipelines\?x=1$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Pipelines' })).toBeVisible();
  await context.close();
});
