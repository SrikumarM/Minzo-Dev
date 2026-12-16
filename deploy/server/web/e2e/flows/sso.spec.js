// SPDX-License-Identifier: Apache-2.0
//
// ADR 0048 and 0057: an admin adds a single sign-on provider (the harness's fake one) on
// Organization preferences > Single sign-on, tests it, and a new person signs in with its button and gets an
// account. How each user signs in (ADR 0070) is set on Users: a new user starts with single sign-on,
// and Local and SSO are turned on and off for the person who just signed in. The Policy tab's floors
// are covered here too, because the screen is the same one. The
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
    await page.goto('/user-management/users');
    await page.getByRole('searchbox', { name: 'Search users' }).fill('sso.user'); // the list shows 10 users a page
    const user = page.getByRole('row', { name: /sso\.user/ });
    await expect(user).toContainText(/Online\s*Today, \d\d:\d\d\s*Single sign-on/);
    await expect(user).toContainText('SSO');
    await shot(page, 'users-last-login');

    // A provider is enabled, so a new user starts with single sign-on alone: no one-time password.
    await page.getByRole('button', { name: 'New user' }).click();
    const create = page.getByRole('dialog', { name: 'New user' });
    await expect(create.getByLabel('Single sign-on (SSO)')).toBeChecked();
    await expect(create.getByLabel('Local password')).not.toBeChecked();
    await expect(create.getByText(/^No enabled provider links by email/)).toBeVisible();
    await create.getByLabel(/^Username/).fill('only.sso');
    await create.getByLabel('Email').fill('only.sso@corp.example');
    await shot(page, 'user-sign-in-options');
    await create.getByRole('button', { name: 'Create user' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'User only.sso created' })).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);

    // A local sign-in points the person with single sign-on only to the provider's button; any other
    // refusal does not tell the name from the password.
    const signedOut = await browser.newContext({ ignoreHTTPSErrors: true, storageState: { cookies: [], origins: [] } });
    const other = await signedOut.newPage();
    for (const [name, text] of [
      ['only.sso', 'Your account has no local password. Use the “Sign in with Corp” button above.'],
      ['no.such.user', 'Username or password does not match. Check both and try again.'],
    ]) {
      await other.goto('/login');
      await other.getByLabel('Username').fill(name);
      await other.getByLabel('Password').fill('any password');
      await other.getByRole('button', { name: 'Sign in', exact: true }).click();
      await expect(other.getByRole('alert')).toHaveText(text);
      if (name === 'only.sso') await shot(other, 'login-sso-only');
    }
    await signedOut.close();

    // Local on: a one-time password for the admin, and the password window, without the current
    // password, for the person who is signed in through the provider.
    const edit = page.getByRole('dialog', { name: 'Edit sso.user' });
    await page.getByRole('button', { name: 'Edit sso.user' }).click();
    await expect(edit.getByLabel('Local password')).not.toBeChecked();
    await edit.getByLabel('Local password').check();
    await edit.getByRole('button', { name: 'Save user' }).click();
    const once = page.getByRole('dialog', { name: 'User sso.user saved' });
    await expect(once.getByLabel('One-time password for sso.user')).toHaveValue(/.{12}/);
    await once.getByRole('button', { name: 'Close' }).click();
    await expect(user).toContainText(/Local and SSO\s*Two-step off\s*Must change password/);
    await visitor.reload();
    await expect(visitor.getByRole('heading', { level: 1, name: 'Choose a password' })).toBeVisible();
    await expect(visitor.getByLabel('Current password')).toHaveCount(0);
    await shot(visitor, 'choose-password-sso');
    await visitor.getByLabel(/^New password/).fill('e2e-chosen-password');
    await visitor.getByLabel('Repeat new password').fill('e2e-chosen-password');
    await visitor.getByRole('button', { name: 'Save password' }).click();
    await expect(visitor.getByRole('heading', { level: 1, name: 'No projects yet' })).toBeVisible();

    // SSO off: that session ends, the provider's button says why, and the chosen password works.
    await page.getByRole('button', { name: 'Edit sso.user' }).click();
    await edit.getByLabel('Single sign-on (SSO)').uncheck();
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'User sso.user saved' })).toBeVisible();
    await visitor.goto('/login');
    await visitor.getByRole('button', { name: 'Sign in with Corp' }).click();
    await expect(visitor.getByText('Your account does not use single sign-on.')).toBeVisible();
    await visitor.getByLabel('Username').fill('sso.user');
    await visitor.getByLabel('Password').fill('e2e-chosen-password');
    await visitor.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(visitor.getByRole('heading', { level: 1, name: 'No projects yet' })).toBeVisible();
    await context.close();
  } finally {
    // the other flows expect a sign-in page without provider buttons
    const list = await (await page.request.get('/api/auth/providers', { headers: { 'X-Requested-With': 'minzo' } })).json();
    for (const p of list.items ?? []) await page.request.delete(`/api/auth/providers/${p.id}`, { headers: { 'X-Requested-With': 'minzo' } });
  }
});
