// SPDX-License-Identifier: Apache-2.0
//
// ADR 0048 and 0057: an admin adds a single sign-on provider (the harness's fake one) on
// Organization preferences > Single sign-on, tests it, and a new person signs in with its button and gets an
// account. The Policy tab's floors are covered here too, because the screen is the same one. The
// provider is deleted at the end, so the other flows see the sign-in page without buttons.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('an admin adds a provider and a new person signs in with it', async ({ page, browser }) => {
  try {
    // the retired Users tab address of ADR 0052 opens single sign-on under Organization preferences
    await page.goto('/admin/users/sso');
    await expect(page).toHaveURL(/\/organization\/sign-in$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Single sign-on' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Providers' })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('link', { name: 'Two-step' })).toBeVisible();
    await expect(page.getByText('/api/auth/oidc/callback')).toBeVisible();

    // Policy: three groups (Password, Session, API), each saved on its own (rebrand). A number under
    // a floor never leaves its group, and a change inside the range saves. Only the per-user login
    // limit is moved and put back, because the policy is one row every other flow signs in against.
    // The two requirement switches moved off Policy to their own tabs, so they are not here.
    await page.getByRole('link', { name: 'Policy' }).click();
    await expect(page).toHaveURL(/\/organization\/sign-in\/policy$/);
    await expect(page.getByLabel('Require two-step sign-in for local accounts')).toHaveCount(0);
    const shortest = page.getByLabel('Shortest password allowed');
    await expect(shortest).toHaveValue('12');
    await shortest.fill('8');
    await expect(page.getByText('Shortest password allowed must be a whole number from 12 to 128.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save password policy' })).toBeDisabled();
    await shortest.fill('12');
    const attempts = page.getByLabel('Sign-in attempts a minute for one user from anywhere');
    await attempts.fill('60');
    await page.getByRole('button', { name: 'Save session policy' }).click();
    await expect(page.getByText('Session policy saved')).toBeVisible();
    await shot(page, 'sign-in-policy');
    await page.getByLabel('Sign-in attempts a minute for one user from anywhere').fill('50');
    await page.getByRole('button', { name: 'Save session policy' }).click();
    await expect(page.getByRole('link', { name: 'Providers' })).toBeVisible();
    await page.getByRole('link', { name: 'Providers' }).click();
    await expect(page).toHaveURL(/\/organization\/sign-in$/);
    // the header's button; the empty list repeats it
    await page.getByRole('button', { name: 'Add provider' }).first().click();
    const form = page.getByRole('dialog', { name: 'Add provider' });
    await form.getByLabel('Name', { exact: true }).fill('Corp');
    await form.getByLabel('Issuer URL').fill(seed().oidcIssuer);
    await form.getByLabel('Client ID').fill('minzo-e2e');
    await form.getByLabel('Client secret').fill('e2e-secret');
    await form.getByLabel('Create a user on first sign-in').check();
    await form.getByLabel('Allow an issuer on a private or loopback address').check();
    await form.getByRole('button', { name: 'Add provider' }).click();
    await expect(page.getByText('Provider added')).toBeVisible();
    const row = page.getByRole('row', { name: /Corp/ });
    await expect(row.getByText('Enabled')).toBeVisible();
    await expect(row.getByText('Created on first sign-in')).toBeVisible();

    await page.getByRole('button', { name: 'Test Corp' }).click();
    await expect(page.getByText('Corp answered')).toBeVisible();
    await shot(page, 'sign-in-admin');

    // A signed-out browser; the fake provider's certificate is self-signed.
    const context = await browser.newContext({ ignoreHTTPSErrors: true, storageState: { cookies: [], origins: [] } });
    const visitor = await context.newPage();
    await visitor.goto('/login');
    await expect(visitor.getByRole('button', { name: 'Sign in with Corp' })).toBeVisible();
    await shot(visitor, 'login-sso');
    await visitor.getByRole('button', { name: 'Sign in with Corp' }).click();
    // a new account holds no role yet
    await expect(visitor.getByRole('heading', { level: 1, name: 'No projects yet' })).toBeVisible();
    await expect(visitor.getByRole('button', { name: 'Account menu, Sso User' })).toBeVisible();
    await context.close();

    await page.goto('/user-management/users');
    await page.getByRole('searchbox', { name: 'Search users' }).fill('sso.user'); // the list shows 10 users a page
    const user = page.getByRole('row', { name: /sso\.user/ });
    await expect(user).toContainText(/Online\s*Today, \d\d:\d\d\s*Single sign-on/);
    await shot(page, 'users-last-login');
  } finally {
    // the other flows expect a sign-in page without provider buttons
    const list = await (await page.request.get('/api/auth/providers', { headers: { 'X-Requested-With': 'minzo' } })).json();
    for (const p of list.items ?? []) await page.request.delete(`/api/auth/providers/${p.id}`, { headers: { 'X-Requested-With': 'minzo' } });
  }
});
