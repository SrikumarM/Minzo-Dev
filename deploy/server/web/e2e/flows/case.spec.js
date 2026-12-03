// SPDX-License-Identifier: Apache-2.0
//
// Names that ignore case (M14d R1 to R4, AE1, AE2): the harness's project Mixed-Case opens from any
// spelling of its path and the address becomes the stored one, a second project, pool or
// environment that differs only by case is refused with the server's message beside the form, and
// the Projects search ignores case.
import { test, expect, as, shot } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['409 /api/projects', '409 /api/pools', '409 /api/environments'] });

// refused submits the open form and expects the 409 beside it, with the dialog still open.
async function refused(page, dialog, submit) {
  await dialog.getByRole('button', { name: submit }).click();
  await expect(dialog.getByRole('alert')).toContainText('names ignore case');
  await expect(dialog).toBeVisible();
}

test('AE2: /p/MIXED-CASE becomes the stored spelling and the project loads', async ({ page }) => {
  await page.goto('/p/MIXED-CASE');
  await expect(page).toHaveURL(/\/p\/Mixed-Case$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Mixed-Case' })).toBeVisible();
  await page.getByRole('button', { name: 'Project: Mixed-Case' }).click();
  const here = page.getByRole('list', { name: 'Projects' }).getByRole('link', { name: 'Mixed-Case', exact: true });
  await expect(here).toHaveAttribute('href', '/p/Mixed-Case');
  await expect(here).toHaveAttribute('aria-current', 'true');
  await page.keyboard.press('Escape');

  // a deeper path and the query survive the replacement
  await page.goto('/p/mixed-CASE/pipelines?tab=all');
  await expect(page).toHaveURL(/\/p\/Mixed-Case\/pipelines\?tab=all$/);
  await expect(page.getByRole('main').getByRole('link', { name: 'mixed-app', exact: true })).toBeVisible();
  await shot(page, 'case-project');
});

test('AE1: a project that differs only by case is refused, and its hint says names ignore case', async ({ page }) => {
  await page.goto('/organization/projects');
  await page.getByRole('button', { name: 'New project' }).click();
  const dialog = page.getByRole('dialog', { name: 'New project' });
  await expect(dialog.getByText('Names ignore case')).toBeVisible();
  await dialog.getByLabel(/^Name/).fill('mixed-case');
  await refused(page, dialog, 'Create project');
  await shot(page, 'case-refused');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('main').getByRole('link', { name: 'mixed-case', exact: true })).toHaveCount(0);
});

test('a pool that differs only by case is refused', async ({ page }) => {
  await page.goto('/pools');
  await page.getByRole('button', { name: 'New pool' }).click();
  const dialog = page.getByRole('dialog', { name: 'New pool' });
  await dialog.getByLabel(/^Name/).fill('LINUX');
  await refused(page, dialog, 'Create pool');
});

test('an environment that differs only by case is refused', async ({ page }) => {
  await page.goto('/p/web/environments');
  await page.getByRole('button', { name: 'New environment' }).click();
  const dialog = page.getByRole('dialog', { name: 'New environment' });
  await dialog.getByLabel(/^Name/).fill('Staging');
  await refused(page, dialog, 'Create environment');
});

test('searching Projects finds Mixed-Case by mixed', async ({ page }) => {
  await page.goto('/organization/projects');
  await page.getByRole('searchbox', { name: 'Search projects' }).fill('mixed');
  const table = page.getByRole('region', { name: 'Projects' });
  await expect(table.getByRole('link')).toHaveText(['Mixed-Case']);
  await page.getByRole('searchbox', { name: 'Search projects' }).fill('MIXED-case');
  await expect(table.getByRole('link')).toHaveText(['Mixed-Case']);
});
