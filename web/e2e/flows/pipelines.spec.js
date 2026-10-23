// SPDX-License-Identifier: Apache-2.0
//
// The Pipelines screen and the pipeline page (plan R59-R70): Recent, All and Runs; Move into a new
// folder (R64); F5, finding the stage a branch broke and its failing job (AE19); and the queue
// dialog: a required parameter starts empty, a 422 keeps every input, and Run new fills the dialog
// from the run it starts from.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['422 /api/projects/web/pipelines/'] });

const tab = (page, name) => page.getByRole('button', { name, exact: true });

test('Recent, All and Runs list the pipelines and their runs', async ({ page }) => {
  const { runs } = seed();
  await page.goto('/p/web/pipelines');
  const recent = page.getByRole('region', { name: 'Recent pipelines' });
  await expect(recent.getByRole('link', { name: 'broken', exact: true })).toBeVisible();
  await expect(recent.getByRole('link', { name: 'platform-app' })).toHaveCount(0);
  await shot(page, 'pipelines-recent');

  await page.getByRole('searchbox', { name: 'Search pipelines' }).fill('deploy');
  await expect(recent.getByRole('link', { name: 'broken', exact: true })).toHaveCount(0);
  await expect(recent.getByRole('link', { name: 'deploy-ok', exact: true })).toBeVisible();
  await expect(page.getByText('3 pipelines')).toBeVisible(); // deploy-ok, deploy-halt and redeploy
  await page.getByRole('searchbox', { name: 'Search pipelines' }).fill('');

  await tab(page, 'All').click();
  await expect(page.getByRole('link', { name: 'params', exact: true })).toBeVisible();
  await shot(page, 'pipelines-all');

  // AE17: a run reads "build number • commit message" with its stage strip (R62, R67).
  await tab(page, 'Runs').click();
  const table = page.getByRole('region', { name: 'Runs' });
  const halt = runs['deploy-halt'];
  await expect(table.getByRole('link', { name: `${halt.buildNumber} • Seed the web pipelines`, exact: true })).toBeVisible();
  const strip = table.getByRole('list', { name: `Stages of ${halt.buildNumber}` });
  await expect(strip.getByRole('listitem')).toHaveText(['Build: Succeeded', 'Deploy_production: Failed']);
  await shot(page, 'pipelines-runs');
});

test('AE7: at 360px a Recent row keeps the lamp, name and time on line 1 and the run title on line 2', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto('/p/web/pipelines');
  const link = page.getByRole('link', { name: 'broken', exact: true });
  const row = page.getByRole('region', { name: 'Recent pipelines' }).getByRole('listitem').filter({ has: link });
  await expect(row.getByRole('link', { name: 'broken', exact: true })).toBeVisible();
  const name = await row.getByRole('link', { name: 'broken', exact: true }).boundingBox();
  const lamp = await row.locator('[data-lamp]').boundingBox();
  const time = await row.locator('time').boundingBox();
  const title = await row.getByRole('link').nth(1).boundingBox(); // the run title, after the name
  const middle = (b) => b.y + b.height / 2;
  expect(Math.abs(middle(lamp) - middle(name))).toBeLessThan(6);
  expect(Math.abs(middle(time) - middle(name))).toBeLessThan(6);
  expect(title.y).toBeGreaterThanOrEqual(name.y + name.height - 1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
});

test('Move puts a pipeline under a new folder in All', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines.params}`);
  await expect(page.getByRole('heading', { level: 1, name: 'params' })).toBeVisible();
  await expect(page.getByText('No folder')).toBeVisible();
  await page.getByRole('button', { name: 'Move', exact: true }).click();
  const sheet = page.getByRole('dialog', { name: 'Move params' });
  await sheet.getByLabel(/^New folder/).fill('checks/nightly');
  await sheet.getByRole('button', { name: 'Move pipeline' }).click();
  await expect(sheet).toBeHidden();
  await expect(page.getByRole('status').filter({ hasText: 'Moved params to checks/nightly' })).toBeVisible();
  await expect(page.getByText('Folder checks/nightly')).toBeVisible();

  await page.getByRole('link', { name: 'Back to pipelines' }).click();
  await tab(page, 'All').click();
  const checks = page.getByRole('listitem').filter({ has: page.getByRole('button', { name: 'checks', exact: true }) });
  const nightly = checks.getByRole('listitem').filter({ has: page.getByRole('button', { name: 'nightly', exact: true }) });
  await expect(nightly.getByRole('link', { name: 'params', exact: true })).toBeVisible();
  await checks.getByRole('button', { name: 'checks', exact: true }).click();
  await expect(checks.getByRole('button', { name: 'checks', exact: true })).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByRole('link', { name: 'params', exact: true })).toHaveCount(0);
});

test('F5: from Recent, the Stages and Branches tabs and the failed stage card reach the failing job', async ({ page }) => {
  const halt = seed().runs['deploy-halt'];
  await page.goto('/p/web/pipelines');
  await page.getByRole('region', { name: 'Recent pipelines' }).getByRole('link', { name: 'deploy-halt', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'deploy-halt' })).toBeVisible();
  await shot(page, 'pipeline');

  await tab(page, 'Stages').click();
  const stage = page.getByRole('region', { name: 'Stages' }).getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'Deploy_production' }) });
  await expect(stage).toContainText('Failed');
  await expect(stage.getByRole('link', { name: `${halt.buildNumber} • Seed the web pipelines` })).toBeVisible();
  await shot(page, 'pipeline-stages');

  await tab(page, 'Analytics').click();
  await expect(page.getByText('Pass rate')).toBeVisible();
  await expect(page.getByText(/^Of the latest 2 runs completed/)).toBeVisible();

  await tab(page, 'Branches').click();
  const main = page.getByRole('region', { name: 'Branches' }).getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'main' }) });
  await main.getByRole('link', { name: `${halt.buildNumber} • Seed the web pipelines` }).click();
  await expect(page).toHaveURL(new RegExp(`/runs/${halt.id}$`));
  // AE19: the failed card lists its jobs with result and duration, and no card offers a rerun (R72).
  const card = page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'Deploy_production' }) }).last();
  await expect(card).toContainText('Failed');
  await card.getByRole('button', { name: 'Jobs of Deploy_production' }).click();
  await expect(card.getByRole('button', { name: 'Jobs of Deploy_production' })).toHaveAttribute('aria-expanded', 'true');
  const jobs = card.getByRole('list', { name: 'Jobs of Deploy_production' });
  await expect(jobs.getByRole('listitem')).toContainText([/Failed, \d/]);
  await expect(page.getByRole('button', { name: /rerun/i })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Run new' })).toBeVisible();
  await shot(page, 'run');

  await jobs.getByRole('button').first().click();
  await expect(tab(page, 'Jobs')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('region', { name: 'Log lines' })).toBeVisible();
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
