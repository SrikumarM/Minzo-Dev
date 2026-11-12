// SPDX-License-Identifier: Apache-2.0
//
// ADR 0048: an admin adds a single sign-on provider (the harness's fake one) on Administration >
// Sign-in, tests it, and a new person signs in with its button and gets an account. The provider is
// deleted at the end, so the other flows see the sign-in page without buttons.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('an admin adds a provider and a new person signs in with it', async ({ page, browser }) => {
  try {
    // the old address opens the SSO tab of Users
    await page.goto('/admin/sign-in');
    await expect(page).toHaveURL(/\/admin\/users\/sso$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Users' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'SSO' })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('link', { name: 'MFA' })).toBeVisible();
    await expect(page.getByText('/api/auth/oidc/callback')).toBeVisible();
    // the header's button; the empty list repeats it
    await page.getByRole('button', { name: 'Add provider' }).first().click();
    const form = page.getByRole('dialog', { name: 'Add provider' });
    await form.getByLabel('Name', { exact: true }).fill('Corp');
    await form.getByLabel('Issuer URL').fill(seed().oidcIssuer);
    await form.getByLabel('Client ID').fill('agenthall-e2e');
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
    await expect(visitor.getByRole('navigation').getByText('Sso User')).toBeVisible();
    await context.close();

    await page.goto('/admin/users');
    await expect(page.getByText('sso.user', { exact: true })).toBeVisible();
  } finally {
    // the other flows expect a sign-in page without provider buttons
    const list = await (await page.request.get('/api/auth/providers', { headers: { 'X-Requested-With': 'ci' } })).json();
    for (const p of list.items ?? []) await page.request.delete(`/api/auth/providers/${p.id}`, { headers: { 'X-Requested-With': 'ci' } });
  }
});
