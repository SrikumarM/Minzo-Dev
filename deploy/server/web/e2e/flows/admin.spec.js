// SPDX-License-Identifier: Apache-2.0
//
// The administration screens (U10): Users, Roles, Projects, Audit log and My account. A role is
// cloned, trimmed and assigned, and its holder sees only what it reaches (F1); the server's
// refusals (AE4, AE5, AE6) show beside the action that caused them.
import { test, expect, as, firstSignIn, pickOption as pick, shot } from '../setup.mjs';

// find narrows the Users list, which shows ten a page, to the users matching name.
const find = (page, name) => page.getByRole('searchbox', { name: 'Search users' }).fill(name);

const toast = (page, text) => page.getByRole('status').filter({ hasText: text });

test.describe('as admin', () => {
  test.use({ storageState: as('admin'), allowCalls: ['403 /api/users/', '409 /api/users/', '409 /api/roles/'] });

  test('F1: an admin clones Own as Contractor, assigns it in web, and the contractor sees only those screens', async ({ page }) => {
    await page.goto('/user-management/users');
    await page.getByRole('button', { name: 'New user' }).click();
    const create = page.getByRole('dialog', { name: 'New user' });
    await create.getByLabel(/^Username/).fill('contractor.lim');
    // no provider here, so a new user starts with a local password alone
    await expect(create.getByLabel('Local password')).toBeChecked();
    await expect(create.getByLabel('Single sign-on (SSO)')).not.toBeChecked();
    await create.getByRole('button', { name: 'Create user' }).click();
    const once = page.getByRole('dialog', { name: 'User contractor.lim created' });
    const otp = await once.getByLabel('One-time password for contractor.lim').inputValue();
    await expect(once).toContainText(/It works until \d/);
    await once.getByRole('button', { name: 'Close' }).click();
    await find(page, 'contractor.lim');
    await expect(page.getByRole('row', { name: /contractor\.lim/ })).toContainText(/Must change password\s*One-time password expires in 2 days\s*Offline\s*Never/);

    await page.goto('/user-management/roles');
    await page.getByRole('button', { name: 'Clone Own' }).click();
    const dialog = page.getByRole('dialog', { name: 'Clone Own' });
    await dialog.getByLabel(/^Name/).fill('Contractor');
    await expect(dialog.getByLabel(/^Id/)).toHaveValue('contractor');
    await dialog.getByRole('checkbox', { name: 'Start manual stages' }).uncheck();
    const reaches = dialog.getByRole('region', { name: 'Reaches' });
    await expect(reaches).toContainText('Pipelines own items');
    await reaches.scrollIntoViewIfNeeded();
    await shot(page, 'role-editor');
    await dialog.getByRole('button', { name: 'Create role' }).click();
    await expect(toast(page, 'Role Contractor created')).toBeVisible();

    await page.goto('/user-management/users');
    await find(page, 'contractor.lim');
    await page.getByRole('button', { name: 'Edit contractor.lim' }).click();
    const edit = page.getByRole('dialog', { name: 'Edit contractor.lim' });
    await edit.getByRole('button', { name: 'Add a project' }).click();
    await pick(edit, 'Project', 'web');
    await pick(edit, 'Roles in web', 'Contractor');
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(toast(page, 'User contractor.lim saved')).toBeVisible();
    await expect(page.getByRole('row').filter({ hasText: 'contractor.lim' })).toContainText('Contractor in web');
    // Row actions live behind a three-dots menu, each named by its aria-label (rebrand).
    for (const button of await page.getByRole('row').getByRole('button').all()) {
      await expect(button).toHaveAttribute('aria-label', /\S/);
    }
    await shot(page, 'users');

    await firstSignIn(page, 'contractor.lim', otp, '/guide');
    // My account and Guide left the sidebar for the top-right bar (rebrand), so the nav links are only
    // the brand and the screens the role reaches. Templates and Approval requests need a global role.
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link')).toHaveText(['Minzo Dev', 'Dashboard', 'Pipelines']);
  });

  test('a user holds several roles globally and in a project, and they add up (ADR 0072)', async ({ page }) => {
    const create = page.getByRole('dialog', { name: 'New user' });
    await page.goto('/user-management/users');
    await page.getByRole('button', { name: 'New user' }).click();
    await create.getByLabel(/^Username/).fill('many.roles');
    await pick(create, 'Global roles', 'Token owner');
    await pick(create, 'Global roles', 'User');
    await create.getByRole('button', { name: 'Add a project' }).click();
    // roles without a project are not dropped in silence
    await pick(create, 'Roles in the project', 'Viewer');
    await create.getByRole('button', { name: 'Create user' }).click();
    await expect(create.getByText('Pick a project for every row with roles, or remove the row.')).toBeVisible();
    await pick(create, 'Project', 'web');
    await pick(create, 'Roles in web', 'Developer');
    await create.getByRole('button', { name: 'Remove Viewer' }).click();
    await pick(create, 'Roles in web', 'Release Manager');
    await shot(page, 'user-several-roles', [{ width: 1280, height: 800 }, { width: 360, height: 1200 }]);
    await create.getByRole('button', { name: 'Create user' }).click();
    const once = page.getByRole('dialog', { name: 'User many.roles created' });
    const otp = await once.getByLabel('One-time password for many.roles').inputValue();
    await once.getByRole('button', { name: 'Close' }).click();
    await find(page, 'many.roles');
    const row = page.getByRole('row', { name: /many\.roles/ });
    for (const chip of ['Token owner, global', 'User, global', 'Developer in web', 'Release Manager in web']) await expect(row.getByText(chip, { exact: true })).toBeVisible();

    // Edit opens with what was saved; saving it again without one role takes only that one away.
    const edit = page.getByRole('dialog', { name: 'Edit many.roles' });
    await page.getByRole('button', { name: 'Edit many.roles' }).click();
    await edit.getByRole('button', { name: 'Remove User', exact: true }).click();
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(toast(page, 'User many.roles saved')).toBeVisible();
    await expect(row.getByText('User, global')).toHaveCount(0);
    await expect(row.getByText('Token owner, global')).toBeVisible();

    // Tokens comes from the global role; in web, creating a pipeline from one role and deciding from the other.
    await firstSignIn(page, 'many.roles', otp, '/p/web/pipelines');
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Tokens' })).toBeVisible();
    const grants = await page.evaluate(() => fetch('/api/me').then((r) => r.json())).then((me) => me.effective.projects.web);
    expect([grants['pipelines.create'], grants['approvals.decide']]).toEqual(['all', 'all']);
  });

  test('a role for projects only offers no global permission, is listed only where it fits, and cannot be narrowed while held', async ({ page }) => {
    const sizes = [{ width: 1280, height: 800 }, { width: 360, height: 1200 }];
    await page.goto('/user-management/roles');
    await page.getByRole('button', { name: 'New role' }).click();
    const dialog = page.getByRole('dialog', { name: 'New role' });
    const place = (name) => dialog.getByRole('radio', { name, exact: true });
    const users = dialog.getByRole('checkbox', { name: 'View users', exact: true });
    await dialog.getByLabel(/^Name/).fill('Web helper');
    await expect(place('Both')).toBeChecked();
    await expect(users).toHaveAccessibleDescription('Global only');
    await dialog.getByRole('checkbox', { name: 'View pipelines', exact: true }).check();
    await users.check();
    await shot(page, 'role-editor-both', sizes);

    // Project only hides it and says so; switching back before saving brings the tick back.
    await place('Project only').check();
    await expect(users).toHaveCount(0);
    const dropped = dialog.getByText('1 ticked permission works only globally, so the role is saved without it.');
    await expect(dropped).toBeVisible();
    await place('Both').check();
    await expect(users).toBeChecked();
    await expect(dropped).toHaveCount(0);
    await place('Project only').check();
    await place('Project only').scrollIntoViewIfNeeded();
    await shot(page, 'role-editor-project-only', sizes);
    await dialog.getByRole('button', { name: 'Create role' }).click();
    await expect(toast(page, 'Role Web helper created')).toBeVisible();
    const row = page.getByRole('row').filter({ hasText: 'web_helper' });
    const places = (r) => r.getByRole('cell').nth(1);
    await expect(places(row)).toHaveText('Project');
    await expect(places(page.getByRole('row').filter({ hasText: 'release_manager' }))).toHaveText('GlobalProject');
    await shot(page, 'roles-list');

    await page.goto('/user-management/users');
    await page.getByRole('button', { name: 'New user' }).click();
    const create = page.getByRole('dialog', { name: 'New user' });
    await create.getByLabel(/^Username/).fill('helper.goh');
    await create.getByRole('combobox', { name: 'Global roles', exact: true }).click();
    await expect(create.getByRole('option', { name: 'Viewer', exact: true })).toBeVisible();
    await expect(create.getByRole('option', { name: 'Web helper', exact: true })).toHaveCount(0);
    await page.keyboard.press('Escape');
    await create.getByRole('button', { name: 'Add a project' }).click();
    await pick(create, 'Project', 'web');
    await pick(create, 'Roles in web', 'Web helper');
    await create.getByRole('button', { name: 'Create user' }).click();
    await page.getByRole('dialog', { name: 'User helper.goh created' }).getByRole('button', { name: 'Close' }).click();
    await find(page, 'helper.goh');
    await expect(page.getByRole('row', { name: /helper\.goh/ })).toContainText('Web helper in web');

    // A group mapping offers it in a project, and asks for another role when moved to Global.
    await page.goto('/organization/sign-in');
    await page.getByRole('button', { name: 'Add provider' }).first().click();
    const provider = page.getByRole('dialog', { name: 'Add provider' });
    await provider.getByRole('button', { name: 'Add mapping' }).click();
    const role = provider.getByRole('combobox', { name: /^Role/ });
    const project = provider.getByRole('combobox', { name: /^Project/ });
    await expect(role.locator('option', { hasText: 'Web helper' })).toHaveCount(0);
    await project.selectOption('web');
    await role.selectOption({ label: 'Web helper' });
    await project.selectOption('');
    await expect(role).toHaveValue('');
    await expect(role.locator('option', { hasText: 'Web helper' })).toHaveCount(0);
    await provider.getByRole('button', { name: 'Cancel' }).click();

    // helper.goh holds it in web, so it cannot become a global one; the server's message names the holder.
    await page.goto('/user-management/roles');
    await page.getByRole('button', { name: 'Edit Web helper' }).click();
    const edit = page.getByRole('dialog', { name: 'Edit Web helper' });
    await expect(edit.getByRole('radio', { name: 'Project only', exact: true })).toBeChecked();
    await edit.getByRole('radio', { name: 'Global only', exact: true }).check();
    await edit.getByRole('button', { name: 'Save role' }).click();
    await expect(edit.getByRole('alert')).toContainText('helper.goh');
    await edit.getByRole('button', { name: 'Cancel' }).click();
    await expect(places(row)).toHaveText('Project');
  });

  test('AE5: the last Admin cannot set their own global role to Viewer, and nothing changes', async ({ page }) => {
    await page.goto('/user-management/users');
    await find(page, 'admin');
    await page.getByRole('button', { name: 'Edit admin', exact: true }).click();
    const edit = page.getByRole('dialog', { name: 'Edit admin' });
    await edit.getByRole('button', { name: 'Remove Admin' }).click();
    await pick(edit, 'Global roles', 'Viewer');
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(edit.getByRole('alert')).toContainText('This change would leave no enabled user with a global Admin assignment.');
    await edit.getByRole('button', { name: 'Cancel' }).click();
    await page.reload();
    const admin = page.getByRole('row').filter({ has: page.getByText('admin', { exact: true }) });
    await expect(admin).toContainText('Admin, global');
  });

  test('AE6 and R22: Release Manager cannot go while production names it, and Admin says why it is locked', async ({ page }) => {
    await page.goto('/user-management/roles');
    const admin = page.getByRole('row').filter({ hasText: 'Admin holds every permission' });
    await expect(admin).toContainText('It cannot be edited or deleted, so no role change can lock everyone out.');
    await expect(admin.getByRole('button', { name: 'Edit Admin' })).toHaveCount(0);

    await page.getByRole('button', { name: 'Delete Release Manager' }).click();
    const ask = page.getByRole('dialog', { name: 'Delete role Release Manager?' });
    await ask.getByRole('button', { name: 'Delete role' }).click();
    await expect(ask.getByRole('alert')).toContainText('named by the approval check of web/production');
    await ask.getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByRole('row').filter({ hasText: 'release_manager' })).toBeVisible();
    await shot(page, 'roles');
  });

  test('a project created on Projects joins the project switcher', async ({ page }) => {
    await page.goto('/organization/projects');
    await page.getByRole('button', { name: 'New project' }).click();
    const dialog = page.getByRole('dialog', { name: 'New project' });
    await dialog.getByLabel(/^Name/).fill('e2e-admin');
    await dialog.getByRole('button', { name: 'Create project' }).click();
    await expect(toast(page, 'Project e2e-admin created')).toBeVisible();
    await expect(page.getByRole('main').getByRole('link', { name: 'e2e-admin' })).toBeVisible();
    await page.goto('/p/web');
    await page.getByRole('button', { name: 'Project: web' }).click();
    await expect(page.getByRole('list', { name: 'Projects' }).getByRole('link', { name: 'e2e-admin' })).toHaveAttribute('href', '/p/e2e-admin');
    await shot(page, 'projects');
  });

  test('a branding refuses an application name that would make a bad agent name', async ({ page }) => {
    await page.goto('/organization?tab=branding');
    await page.getByRole('button', { name: 'Create branding' }).click();
    const dialog = page.getByRole('dialog', { name: 'Create branding' });
    const name = dialog.getByLabel(/^Application name/);
    const save = dialog.getByRole('button', { name: 'Create branding' });
    await name.fill('Acme Continuous Delivery');
    await expect(dialog.getByRole('alert')).toContainText('at most 20 characters');
    await expect(save).toBeDisabled();
    await name.fill('Acme  CI');
    await expect(dialog.getByRole('alert')).toHaveText('Use only one space or symbol in a row.');
    await expect(save).toBeDisabled();
    await shot(page, 'branding-name');
    await name.fill('Acme CI/CD');
    await expect(dialog.getByRole('alert')).toHaveCount(0);
    await expect(save).toBeEnabled();
  });

  test('Check on the Audit log says nothing was altered, with the count and head', async ({ page }) => {
    await page.goto('/organization/audit');
    await page.getByRole('button', { name: /^Check (now|again)$/ }).click();
    await expect(toast(page, 'Nothing in the audit log was altered')).toBeVisible();
    await expect(page.getByTestId('audit-chain')).toContainText(/^Nothing altered All [\d,]+ entries checked .+\./);
    await expect(page.getByTestId('audit-chain').getByTitle(/^Head [\d,]+, [0-9a-f]{64}, sealed /)).toBeVisible();
    await expect(page.getByRole('region', { name: 'Audit events' })).toBeVisible();
    await shot(page, 'audit');
  });

  test('My account opens as a popup with the password form and the API tokens', async ({ page }) => {
    await page.goto('/');
    await page.getByRole('button', { name: /^Account menu/ }).click();
    await page.getByRole('button', { name: 'My account' }).click();
    const dialog = page.getByRole('dialog', { name: 'My account' });
    await expect(dialog.getByText(/^Signed in as /)).toBeVisible();
    await expect(dialog.getByLabel(/^Current password/)).toBeVisible();
    await expect(dialog.getByRole('heading', { name: 'API tokens' })).toBeVisible();
    await shot(page, 'account');
  });

  test('AE4: assigning a role with a permission the caller lacks shows the server message, and the dialog stays open', async ({ page }) => {
    // lee may edit users and read roles, and holds nothing else.
    await page.goto('/user-management/users');
    const otp = await page.evaluate(async () => {
      const post = (path, body) =>
        fetch(path, { method: 'POST', headers: { 'X-Requested-With': 'minzo', 'Content-Type': 'application/json' }, body: JSON.stringify(body) }).then((r) => r.json());
      await post('/api/roles', { id: 'user_admin', name: 'User admin', grants: { 'users.view': 'all', 'users.edit': 'all', 'roles.view': 'all' } });
      return (await post('/api/users', { username: 'lee', roles: [{ role: 'user_admin', project: null }] })).oneTimePassword;
    });
    await firstSignIn(page, 'lee', otp, '/user-management/users');

    await find(page, 'viewer');
    await page.getByRole('button', { name: 'Edit viewer', exact: true }).click();
    const edit = page.getByRole('dialog', { name: 'Edit viewer' });
    await pick(edit, 'Roles in web', 'Release Manager');
    await edit.getByRole('button', { name: 'Save user' }).click();
    await expect(edit.getByRole('alert')).toContainText(/^You do not hold .*approvals\.decide/);
    await expect(edit).toBeVisible();
  });
  test('deleting a user asks for the username; the first administrator is told why they cannot delete or disable themselves', async ({ page }) => {
    await page.goto('/user-management/users');
    for (const verb of ['Disable', 'Delete']) {
      await page.getByRole('button', { name: `${verb} my account` }).click();
      const warning = page.getByRole('dialog', { name: `You cannot ${verb.toLowerCase()} your own account` });
      await expect(warning).toContainText('first administrator');
      await warning.getByRole('button', { name: 'Close' }).click();
    }
    await page.evaluate(() =>
      fetch('/api/users', { method: 'POST', headers: { 'X-Requested-With': 'minzo', 'Content-Type': 'application/json' }, body: JSON.stringify({ username: 'leaver.ong' }) }),
    );
    await page.reload();
    await find(page, 'leaver.ong');
    await page.getByRole('button', { name: 'Delete leaver.ong' }).click();
    const ask = page.getByRole('dialog', { name: 'Delete leaver.ong?' });
    const submit = ask.getByRole('button', { name: 'Delete user' });
    await expect(submit).toBeDisabled();
    await ask.getByLabel('Type leaver.ong to confirm').fill('leaver.ong');
    await submit.click();
    await expect(page.getByRole('status').filter({ hasText: 'User leaver.ong deleted' })).toBeVisible();
    await expect(page.getByText('leaver.ong', { exact: true })).toHaveCount(0);
  });
});
