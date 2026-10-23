// SPDX-License-Identifier: Apache-2.0
//
// AE7: a user with a one-time password sees only "Choose a password" until they replace it, and
// then lands on their project's Dashboard.
import { test, expect, login, seed } from '../setup.mjs';

test('newcomer chooses a password before anything else loads', async ({ page }) => {
  const calls = [];
  page.on('request', (r) => {
    const path = new URL(r.url()).pathname;
    if (path.startsWith('/api/')) calls.push(path);
  });
  await login(page, 'newcomer');
  await expect(page.getByRole('heading', { level: 1, name: 'Choose a password' })).toBeVisible();
  await expect(page.getByRole('navigation')).toHaveCount(0);
  expect([...new Set(calls)].sort()).toEqual(['/api/auth/login', '/api/me']);

  await page.getByLabel('Current password').fill(seed().users.newcomer);
  await page.getByLabel(/^New password/).fill('newcomer-own-password');
  await page.getByLabel('Repeat new password').fill('newcomer-own-password');
  await page.getByRole('button', { name: 'Save password' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
  await expect(page).toHaveURL(/\/p\/web$/);
});
