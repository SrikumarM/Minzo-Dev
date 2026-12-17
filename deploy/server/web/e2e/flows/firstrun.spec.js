// SPDX-License-Identifier: Apache-2.0
//
// First run: a server with a fresh database and no project at all (the harness's second server,
// seed().emptyURL), where the global Admin must be able to create the first project and a user with
// no role is told to ask an administrator. The flows run in order: the last one creates the project.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.describe.configure({ mode: 'serial' });

const at = (path) => seed().emptyURL + path;
const nav = (page) => page.getByRole('navigation', { name: 'Main' });
const h1 = (page, name) => page.getByRole('heading', { level: 1, name, exact: true });

test.describe('the global Admin, with no project', () => {
  test.use({ storageState: as('void.admin') });

  test('a: Organization lists Projects, which opens the list with New project', async ({ page }) => {
    await page.goto(at('/'));
    await expect(h1(page, 'No projects yet')).toBeVisible();
    const link = nav(page).getByRole('link', { name: 'Projects', exact: true });
    await expect(link).toBeVisible();
    await expect(nav(page).getByRole('heading', { level: 2 })).toHaveText(['Agents', 'User management', 'Approvals', 'Organization', 'Backups']);
    await link.click();
    await expect(page).toHaveURL(at('/organization/projects'));
    await expect(h1(page, 'Projects')).toBeVisible();
    await expect(page.getByText('No projects yet. Create one to hold pipelines')).toBeVisible();
    await expect(page.getByRole('button', { name: 'New project' }).first()).toBeVisible();
    await shot(page, 'firstrun-projects');
  });

  test('b: the landing page says how to proceed and offers New project', async ({ page }) => {
    await page.goto(at('/'));
    await expect(h1(page, 'No projects yet')).toBeVisible();
    await expect(page.getByText('Create a project to start adding pipelines.')).toBeVisible();
    await expect(page.getByText('Ask an administrator')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'New project' })).toBeVisible();
    await shot(page, 'firstrun-landing');
  });

  test('every screen the Admin can reach renders with no project', async ({ page }) => {
    const screens = [
      ['/agents', 'Pools and agents'],
      ['/agents/tokens', 'Tokens'],
      ['/user-management/users', 'Users'],
      ['/organization/sign-in', 'Single sign-on'],
      ['/user-management/roles', 'Roles'],
      ['/organization/projects', 'Projects'],
      ['/organization/audit', 'Audit log'],
      ['/guide', 'Guide'],
    ];
    for (const [path, title] of screens) {
      await page.goto(at(path));
      await expect(h1(page, title), path).toBeVisible();
      await expect(page.getByText(/select a project/i), path).toHaveCount(0);
      await expect(page.getByText('No projects yet', { exact: true }), path).toHaveCount(0);
    }
  });

  test('c: New project on the landing page creates it and lands on its Dashboard', async ({ page }) => {
    await page.goto(at('/'));
    await page.getByRole('button', { name: 'New project' }).click();
    const dialog = page.getByRole('dialog', { name: 'New project' });
    await shot(page, 'firstrun-dialog');
    await dialog.getByLabel(/^Name/).fill('first');
    await dialog.getByRole('button', { name: 'Create project' }).click();
    await expect(page).toHaveURL(at('/p/first'));
    await expect(h1(page, 'first')).toBeVisible(); // a project Dashboard's h1 is the project's name
    await expect(page.getByRole('button', { name: 'Project: first' })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toBeVisible();
    await shot(page, 'firstrun-dashboard');
  });
});

test.describe('a user with no role', () => {
  test.use({ storageState: as('void.user') });

  test('d: sees the ask-an-administrator text and no way to create a project', async ({ page }) => {
    await page.goto(at('/'));
    await expect(h1(page, 'No projects yet')).toBeVisible();
    await expect(page.getByText('Ask an administrator to give your account a role in a project.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'New project' })).toHaveCount(0);
    await expect(nav(page).getByRole('link', { name: 'Projects', exact: true })).toHaveCount(0);
    // My account moved to the account menu at the top-right bar (rebrand), out of the nav.
    await expect(page.getByRole('button', { name: /^Account menu/ })).toBeVisible();
    await shot(page, 'firstrun-noaccess');
  });
});
