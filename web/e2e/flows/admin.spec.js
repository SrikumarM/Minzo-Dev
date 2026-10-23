// SPDX-License-Identifier: Apache-2.0
//
// The administration screens (U10): Users, Roles, Projects, Audit log and My account. A role is
// cloned, trimmed and assigned, and its holder sees only what it reaches (F1); the server's
// refusals (AE4, AE5, AE6) show beside the action that caused them.
import { test, expect, as, shot } from '../setup.mjs';

// pick chooses option in the searchable select labelled label inside scope.
async function pick(scope, label, option) {
  await scope.getByRole('combobox', { name: label, exact: true }).click();
  await scope.getByRole('option', { name: option, exact: true }).click();
}

// firstSignIn signs user in with a one-time password, chooses a new password and lands on next.
async function firstSignIn(page, user, otp, next) {
  const chosen = 'e2e-chosen-password';
  await page.context().clearCookies();
  await page.goto(`/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel('Username').fill(user);
  await page.getByLabel('Password').fill(otp);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await page.getByLabel(/^Current password/).fill(otp);
  await page.getByLabel(/^New password/).fill(chosen);
  await page.getByLabel(/^Repeat new password/).fill(chosen);
  await page.getByRole('button', { name: 'Save password' }).click();
  await expect(page).toHaveURL((url) => url.pathname === next);
}

const toast = (page, text) => page.getByRole('status').filter({ hasText: text });

test.describe('as admin', () => {
  test.use({ storageState: as('admin'), allowCalls: ['403 /api/users/', '409 /api/users/', '409 /api/roles/'] });

  test('F1: an admin clones Own as Contractor, assigns it in web, and the contractor sees only those screens', async ({ page }) => {
    await page.goto('/admin/users');
    await page.getByRole('button', { name: 'New user' }).click();
    const create = page.getByRole('dialog', { name: 'New user' });
    await create.getByLabel(/^Username/).fill('contractor.lim');
    await create.getByRole('button', { name: 'Create user' }).click();
    const once = page.getByRole('dialog', { name: 'User created' });
    const otp = await once.getByLabel('One-time password for contractor.lim').inputValue();
    await once.getByRole('button', { name: 'Close' }).click();

    await page.goto('/admin/roles');
    await page.getByRole('button', { name: 'More actions for Own' }).click();
    await page.getByRole('menuitem', { name: 'Clone' }).click();
    const sheet = page.getByRole('dialog', { name: 'Clone Own' });
    await sheet.getByLabel(/^Name/).fill('Contractor');
    await expect(sheet.getByLabel(/^Id/)).toHaveValue('contractor');
    await sheet.getByRole('checkbox', { name: 'Start manual stages' }).uncheck();
    const reaches = sheet.getByRole('region', { name: 'Reaches' });
    await expect(reaches).toContainText('Pipelines own items');
    await reaches.scrollIntoViewIfNeeded();
    await shot(page, 'role-editor');
    await sheet.getByRole('button', { name: 'Create role' }).click();
    await expect(toast(page, 'Role Contractor created')).toBeVisible();

    await page.goto('/admin/users');
    await page.getByRole('button', { name: 'Edit contractor.lim' }).click();
    const edit = page.getByRole('dialog', { name: 'Edit contractor.lim' });
    await edit.getByRole('button', { name: 'Add a project role' }).click();
    await pick(edit, 'Project', 'web');
    await pick(edit, 'Role in web', 'Contractor');
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(toast(page, 'User contractor.lim saved')).toBeVisible();
    await expect(page.getByRole('row').filter({ hasText: 'contractor.lim' })).toContainText('Contractor in web');
    // One text action and the overflow menu per row: never a row of three or more buttons (R6).
    for (const row of await page.getByRole('row').all()) expect(await row.getByRole('button').count()).toBeLessThan(3);
    await shot(page, 'users');

    await firstSignIn(page, 'contractor.lim', otp, '/account');
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link')).toHaveText(['pipelines', 'Dashboard', 'Pipelines', 'Guide', 'My account']);
  });

  test('AE5: the last Admin cannot set their own global role to Viewer, and nothing changes', async ({ page }) => {
    await page.goto('/admin/users');
    await page.getByRole('button', { name: 'Edit admin' }).click();
    const edit = page.getByRole('dialog', { name: 'Edit admin' });
    await pick(edit, 'Global role', 'Viewer');
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(edit.getByRole('alert')).toContainText('This change would leave no enabled user with a global Admin assignment.');
    await edit.getByRole('button', { name: 'Cancel' }).click();
    await page.reload();
    const admin = page.getByRole('row').filter({ has: page.getByText('admin', { exact: true }) });
    await expect(admin).toContainText('Admin, global');
  });

  test('AE6 and R22: Release Manager cannot go while production names it, and Admin says why it is locked', async ({ page }) => {
    await page.goto('/admin/roles');
    const admin = page.getByRole('row').filter({ hasText: 'Admin holds every permission' });
    await expect(admin).toContainText('It cannot be edited or deleted, so no role change can lock everyone out.');
    await expect(admin.getByRole('button', { name: 'Edit Admin' })).toHaveCount(0);

    await page.getByRole('button', { name: 'More actions for Release Manager' }).click();
    await page.getByRole('menuitem', { name: 'Delete' }).click();
    const ask = page.getByRole('dialog', { name: 'Delete role Release Manager?' });
    await ask.getByRole('button', { name: 'Delete role' }).click();
    await expect(ask.getByRole('alert')).toContainText('named by the approval check of web/production');
    await ask.getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByRole('row').filter({ hasText: 'release_manager' })).toBeVisible();
    await shot(page, 'roles');
  });

  test('a project created on Projects joins the project switcher', async ({ page }) => {
    await page.goto('/admin/projects');
    await page.getByRole('button', { name: 'New project' }).click();
    const sheet = page.getByRole('dialog', { name: 'New project' });
    await sheet.getByLabel(/^Name/).fill('e2e-admin');
    await sheet.getByRole('button', { name: 'Create project' }).click();
    await expect(toast(page, 'Project e2e-admin created')).toBeVisible();
    await expect(page.getByRole('link', { name: 'e2e-admin' })).toBeVisible();
    const nav = page.getByRole('navigation', { name: 'Main' });
    await nav.getByRole('combobox', { name: 'Project' }).click();
    await expect(nav.getByRole('option', { name: 'e2e-admin' })).toBeVisible();
    await page.keyboard.press('Escape');
    await shot(page, 'projects');
  });

  test('Verify on the Audit log shows Verified with the count and head', async ({ page }) => {
    await page.goto('/admin/audit');
    await page.getByRole('button', { name: 'Verify', exact: true }).click();
    await expect(toast(page, 'Audit chain verified')).toBeVisible();
    await expect(page.getByTestId('audit-chain')).toContainText(/^Verified [\d,]+ sealed rows, head [\d,]+ [0-9a-f]{12} sealed .+\. Checked .+\./);
    await expect(page.getByRole('region', { name: 'Audit events' })).toBeVisible();
    await shot(page, 'audit');
  });

  test('My account shows the password form and the API tokens', async ({ page }) => {
    await page.goto('/account');
    await expect(page.getByRole('heading', { level: 1, name: 'My account' })).toBeVisible();
    await expect(page.getByLabel(/^Current password/)).toBeVisible();
    await expect(page.getByRole('heading', { name: 'API tokens' })).toBeVisible();
    await shot(page, 'account');
  });

  test('AE4: assigning a role with a permission the caller lacks shows the server message, and the sheet stays open', async ({ page }) => {
    // lee may edit users and read roles, and holds nothing else.
    await page.goto('/admin/users');
    const otp = await page.evaluate(async () => {
      const post = (path, body) =>
        fetch(path, { method: 'POST', headers: { 'X-Requested-With': 'ci', 'Content-Type': 'application/json' }, body: JSON.stringify(body) }).then((r) => r.json());
      await post('/api/roles', { id: 'user_admin', name: 'User admin', grants: { 'users.view': 'all', 'users.edit': 'all', 'roles.view': 'all' } });
      return (await post('/api/users', { username: 'lee', roles: [{ role: 'user_admin', project: null }] })).oneTimePassword;
    });
    await firstSignIn(page, 'lee', otp, '/admin/users');

    await page.getByRole('button', { name: 'Edit viewer' }).click();
    const edit = page.getByRole('dialog', { name: 'Edit viewer' });
    await pick(edit, 'Role in web', 'Release Manager');
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(edit.getByRole('alert')).toContainText(/^You do not hold .*approvals\.decide/);
    await expect(edit).toBeVisible();
  });
});
