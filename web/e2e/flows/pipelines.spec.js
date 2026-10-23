// SPDX-License-Identifier: Apache-2.0
//
// The queue dialog (docs/web-ui.md section 5): a required parameter starts empty, a 422 keeps every
// input, and Run new fills the dialog from the run it starts from.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['422 /api/projects/web/pipelines/'] });

test('the pipelines list', async ({ page }) => {
  await page.goto('/p/web/pipelines');
  await expect(page.getByRole('link', { name: 'broken', exact: true })).toBeVisible();
  await shot(page, 'pipelines');
});

test('Queue without the required parameter shows the 422 and keeps the inputs', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines.params}`);
  await page.getByRole('button', { name: 'Run pipeline' }).click();
  const dialog = page.getByRole('dialog', { name: 'Run params' });
  const target = dialog.getByLabel(/^Target host/);
  await expect(target).toHaveValue('');
  await expect(dialog.getByText('Required.')).toBeVisible();
  const dryRun = dialog.getByLabel('dryRun');
  await expect(dryRun).toBeChecked();
  await dryRun.uncheck();
  await dialog.getByRole('button', { name: 'Add variable' }).click();
  await dialog.getByLabel('Variable name').fill('extra');
  await dialog.getByLabel('Value of extra').fill('1');
  await shot(page, 'queue-dialog');

  await dialog.getByRole('button', { name: 'Queue run' }).click();
  await expect(dialog.getByRole('alert')).toContainText('target');
  await expect(dialog).toBeVisible();
  await expect(target).toHaveValue('');
  await expect(dryRun).not.toBeChecked();
  await expect(dialog.getByLabel('Variable name')).toHaveValue('extra');
  await expect(dialog.getByLabel('Value of extra')).toHaveValue('1');
  await expect(page).toHaveURL(/\/pipelines\/\d+$/);
});

test('Run new on a finished run opens the dialog with its branch and parameters', async ({ page }) => {
  await page.goto(`/runs/${seed().runs.params.id}`);
  await page.getByRole('button', { name: 'Run new' }).click();
  const dialog = page.getByRole('dialog', { name: 'Run params' });
  await expect(dialog.getByLabel(/^Branch/)).toHaveValue('refs/heads/main');
  await expect(dialog.getByLabel(/^Target host/)).toHaveValue('web-01');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toBeHidden();
});
