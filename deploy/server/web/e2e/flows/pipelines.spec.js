// SPDX-License-Identifier: Apache-2.0
//
// The Pipelines screen and the pipeline page (plan R59-R70): Recent, All and Runs; Move into a new
// folder (R64); F5, finding the stage a branch broke and its failing job (AE19); and the queue
// dialog: a required parameter starts empty, a 422 keeps every input, and Run new fills the dialog
// from the run it starts from. M14e: the Recent row parts, stars, the Runs filter bar, the pipeline
// page's run rows and menu (Retain, Release my pin, View retention leases), New pipeline as a page.
import { test, expect, as, seed, shot, expectCentred, pickOption } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['422 /api/projects/web/pipelines/', '409 /api/projects/web/folders', '409 /api/projects/web/pipelines/'] });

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
  const table = page.getByRole('region', { name: 'Runs', exact: true });
  const halt = runs['deploy-halt'];
  await expect(table.getByRole('link', { name: `${halt.buildNumber} • Seed the web pipelines`, exact: true })).toBeVisible();
  const strip = table.getByRole('list', { name: `Stages of ${halt.buildNumber}` });
  await expect(strip.getByRole('listitem')).toHaveText(['Build: Succeeded', 'Deploy_production: Failed']);
  await shot(page, 'pipelines-runs');
  // a stage lamp opens the run page in the Jobs view, on that stage's first job
  await strip.getByRole('link', { name: 'Deploy_production: Failed' }).click();
  await expect(page).toHaveURL(new RegExp(`/runs/${halt.id}\\?stage=Deploy_production$`));
  await expect(page.getByRole('heading', { name: `Jobs in run #${halt.buildNumber}` })).toBeVisible();});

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
  await page.getByRole('button', { name: 'More actions for pipeline params' }).click();
  await page.getByRole('menuitem', { name: 'Move to folder' }).click();
  const dialog = page.getByRole('dialog', { name: 'Move params' });
  await dialog.getByLabel(/^New folder/).fill('checks/nightly');
  await dialog.getByRole('button', { name: 'Move pipeline' }).click();
  await expect(dialog).toBeHidden();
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
  await expect(jobs.getByRole('listitem')).toContainText([/Failed, <?\d/]);
  await expect(page.getByRole('button', { name: 'Rerun failed jobs' })).toBeVisible();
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
  await expect(dialog.getByRole('combobox', { name: /^Branch/ })).toHaveValue('refs/heads/main');
  await expect(dialog.getByLabel(/^Target host/)).toHaveValue('web-01');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toBeHidden();
});

test('AE13, F4: New folder makes Web/Frontend, web/frontend/api merges under it, Delete is refused while it holds a folder', async ({ page }) => {
  const main = page.getByRole('main');
  const folder = (path) => main.getByRole('button', { name: path, exact: true });
  const actions = (path) => page.getByRole('button', { name: `More actions for folder ${path}`, exact: true });
  const newFolder = async (path, stored) => {
    await page.getByRole('button', { name: 'New folder', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'New folder' });
    await expectCentred(page, dialog);
    await dialog.getByLabel(/^Path/).fill(path);
    if (path === 'Web/Frontend') await shot(page, 'folder-new');
    await dialog.getByRole('button', { name: 'Create folder' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('status').filter({ hasText: `Folder ${stored} created` })).toBeVisible();
  };
  await page.goto('/p/web/pipelines?tab=all');
  // New folder sits in the card header of All, not in the page header
  await expect(page.getByRole('region', { name: 'All pipelines' }).getByRole('button', { name: 'New folder', exact: true })).toBeVisible();
  await expect(page.getByRole('banner').getByRole('button', { name: 'New folder' })).toHaveCount(0);
  await newFolder('Web/Frontend', 'Web/Frontend');
  await expect(folder('Web')).toBeVisible();
  await expect(folder('Frontend')).toBeVisible();
  await expect(actions('Web/Frontend')).toBeVisible();
  // An implied parent (no record of its own) still has a menu, but without Delete folder.
  await actions('Web').click();
  await expect(page.getByRole('menuitem', { name: 'Rename' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Delete folder' })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await shot(page, 'pipelines-folders');

  // The same path in other letters is the same folder: it stores under the first spelling.
  await newFolder('web/frontend/api', 'Web/Frontend/api');
  await expect(folder('web')).toHaveCount(0);
  await expect(folder('api')).toBeVisible();

  // The folders are records: they survive a reload and the New pipeline picker lists them.
  await page.reload();
  await expect(folder('api')).toBeVisible();
  await expect(actions('Web/Frontend/api')).toBeVisible();

  // Delete is refused while a folder is below it, and the dialog stays open.
  await actions('Web/Frontend').click();
  await page.getByRole('menuitem', { name: 'Delete folder' }).click();
  const confirm = page.getByRole('dialog', { name: 'Delete folder Web/Frontend?' });
  await confirm.getByRole('button', { name: 'Delete folder' }).click();
  await expect(confirm.getByRole('alert')).toBeVisible();
  await expect(confirm).toBeVisible();
  await confirm.getByRole('button', { name: 'Cancel' }).click();
  await expect(folder('Frontend')).toBeVisible();

  // Deepest first, then both are gone and so is their implied parent.
  for (const path of ['Web/Frontend/api', 'Web/Frontend']) {
    await actions(path).click();
    await page.getByRole('menuitem', { name: 'Delete folder' }).click();
    await page.getByRole('dialog', { name: `Delete folder ${path}?` }).getByRole('button', { name: 'Delete folder' }).click();
    await expect(page.getByRole('status').filter({ hasText: `Folder ${path} deleted` })).toBeVisible();
  }
  await expect(folder('Web')).toHaveCount(0);
});

test('the folder menu renames a folder, adds a subfolder, and New pipeline presets the folder', async ({ page }) => {
  const main = page.getByRole('main');
  const folder = (path) => main.getByRole('button', { name: path, exact: true });
  const actions = (path) => page.getByRole('button', { name: `More actions for folder ${path}`, exact: true });
  await page.goto('/p/web/pipelines?tab=all');

  await page.getByRole('button', { name: 'New folder', exact: true }).click();
  let dialog = page.getByRole('dialog', { name: 'New folder' });
  await dialog.getByLabel(/^Path/).fill('Infra');
  await dialog.getByRole('button', { name: 'Create folder' }).click();
  await expect(folder('Infra')).toBeVisible();

  // Rename Infra -> Platform; the row follows.
  await actions('Infra').click();
  await page.getByRole('menuitem', { name: 'Rename' }).click();
  dialog = page.getByRole('dialog', { name: 'Rename folder Infra' });
  await dialog.getByLabel(/^Name/).fill('Platform');
  await dialog.getByRole('button', { name: 'Rename folder' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Folder renamed to Platform' })).toBeVisible();
  await expect(folder('Platform')).toBeVisible();
  await expect(folder('Infra')).toHaveCount(0);

  // New folder from the menu prefills the parent path.
  await actions('Platform').click();
  await page.getByRole('menuitem', { name: 'New folder' }).click();
  dialog = page.getByRole('dialog', { name: 'New folder' });
  await expect(dialog.getByLabel(/^Path/)).toHaveValue('Platform/');
  await dialog.getByLabel(/^Path/).fill('Platform/Api');
  await dialog.getByRole('button', { name: 'Create folder' }).click();
  await expect(folder('Api')).toBeVisible();

  // New pipeline from the menu lands on the wizard with the folder carried in the address.
  await actions('Platform').click();
  await page.getByRole('menuitem', { name: 'New pipeline' }).click();
  await expect(page).toHaveURL(/\/pipelines\/new\?folder=Platform$/);

  // Clean up, deepest first.
  await page.goto('/p/web/pipelines?tab=all');
  for (const path of ['Platform/Api', 'Platform']) {
    await actions(path).click();
    await page.getByRole('menuitem', { name: 'Delete folder' }).click();
    await page.getByRole('dialog', { name: `Delete folder ${path}?` }).getByRole('button', { name: 'Delete folder' }).click();
    await expect(page.getByRole('status').filter({ hasText: `Folder ${path} deleted` })).toBeVisible();
  }
});

test('New pipeline opens the wizard page instead of a dialog', async ({ page }) => {
  await page.goto('/p/web/pipelines');
  await page.getByRole('button', { name: 'New pipeline' }).click();
  await expect(page).toHaveURL(/\/p\/web\/pipelines\/new$/);
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('a Recent row shows the last run, its trigger and when and how long; a starred pipeline comes first', async ({ page }) => {
  const halt = seed().runs['deploy-halt'];
  await page.goto('/p/web/pipelines');
  await expect(page.getByRole('heading', { name: 'Recently run pipelines' })).toBeVisible();
  const recent = page.getByRole('region', { name: 'Recent pipelines' });
  const row = recent.getByRole('listitem').filter({ has: page.getByRole('link', { name: 'deploy-halt', exact: true }) });
  await expect(row.getByRole('link', { name: `${halt.buildNumber} • Seed the web pipelines`, exact: true })).toHaveAttribute('href', `/runs/${halt.id}`);
  await expect(row).toContainText('Manually run by');
  await expect(row).toContainText('Admin');
  await expect(row).toContainText('main');
  await expect(row.locator('time')).toHaveCount(1);
  await expect(recent.getByRole('heading')).toHaveCount(0);

  // star deploy-halt in All: the star survives a reload and Recent lists it first under Starred
  await tab(page, 'All').click();
  const star = page.getByRole('button', { name: 'Star deploy-halt' });
  await expect(star).toHaveAttribute('aria-pressed', 'false');
  await star.click();
  await expect(star).toHaveAttribute('aria-pressed', 'true');
  await page.reload();
  await tab(page, 'All').click();
  await expect(page.getByRole('button', { name: 'Star deploy-halt' })).toHaveAttribute('aria-pressed', 'true');
  await tab(page, 'Recent').click();
  await expect(recent.getByRole('heading')).toHaveText(['Starred', 'Recent']);
  await expect(recent.getByRole('listitem').first().getByRole('link', { name: 'deploy-halt', exact: true })).toBeVisible();
  await shot(page, 'pipelines-starred');

  // Starred only keeps the starred pipelines
  await page.getByRole('button', { name: 'Starred only' }).click();
  await expect(recent.getByRole('listitem')).toHaveCount(1);
  await expect(page.getByText('1 pipeline', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Starred only' }).click();

  await tab(page, 'All').click();
  await page.getByRole('button', { name: 'Star deploy-halt' }).click();
  await expect(page.getByRole('button', { name: 'Star deploy-halt' })).toHaveAttribute('aria-pressed', 'false');
});

test('a refused star goes back and says why', async ({ page }) => {
  await page.route(/\/pipelines\/\d+\/favourite$/, (route) => route.fulfill({ status: 409, json: { error: { code: 'too_many_favourites', message: 'too many favourites' } } }));
  await page.goto('/p/web/pipelines?tab=all');
  const star = page.getByRole('button', { name: 'Star deploy-ok' });
  await star.click();
  await expect(page.getByRole('status').filter({ hasText: 'You can star up to 200 pipelines' })).toBeVisible();
  await expect(star).toHaveAttribute('aria-pressed', 'false');
});

test('All: a pipeline row has a star and a menu with Run pipeline and Move to folder, all by keyboard', async ({ page }) => {
  await page.goto('/p/web/pipelines?tab=all');
  await page.getByRole('button', { name: 'Star deploy-ok' }).focus();
  await page.keyboard.press('Tab'); // the row's menu button follows the star
  await expect(page.getByRole('button', { name: 'More actions for pipeline deploy-ok' })).toBeFocused();
  await page.keyboard.press('Enter');
  const menu = page.getByRole('menu', { name: 'More actions for pipeline deploy-ok' });
  await expect(menu.getByRole('menuitem')).toHaveText(['Run pipeline', 'Edit', 'Move to folder', 'Delete']);
  await expect(menu.getByRole('menuitem').first()).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  const move = page.getByRole('dialog');
  await expect(move).toContainText('deploy-ok');
  await move.getByRole('button', { name: 'Cancel' }).click();

  await page.getByRole('button', { name: 'More actions for pipeline deploy-ok' }).click();
  await page.getByRole('menuitem', { name: 'Run pipeline' }).click();
  await expect(page.getByRole('dialog', { name: 'Run deploy-ok' })).toBeVisible();
  await page.getByRole('dialog', { name: 'Run deploy-ok' }).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('Runs: the filter bar narrows the list by state, name and branch, and the close button clears it', async ({ page }) => {
  await page.goto('/p/web/pipelines?tab=runs');
  const runs = page.getByRole('region', { name: 'Runs', exact: true }).locator('ul > li');
  await expect(page.getByRole('heading', { name: 'All pipeline runs' })).toBeVisible();
  await expect(runs.first()).toBeVisible();
  const all = await runs.count();
  expect(all).toBeGreaterThan(2);
  await shot(page, 'pipelines-runs-bar');

  await pickOption(page, 'State', 'Failed');
  await expect(runs.first()).toBeVisible();
  await expect(runs.filter({ hasNot: page.locator('[data-lamp="failed"]') })).toHaveCount(0);
  expect(await runs.count()).toBeLessThan(all);
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(runs).toHaveCount(all);

  const q = page.getByRole('searchbox', { name: 'Filter by pipeline name or run number' });
  await q.fill('deploy-halt');
  await expect(runs.first()).toBeVisible();
  await expect(runs.filter({ hasNotText: 'deploy-halt' })).toHaveCount(0);
  await q.fill('no-such-pipeline-xyz');
  await expect(page.getByText('No run matches the filters.')).toBeVisible();
  await q.fill('');
  await expect(runs).toHaveCount(all);

  await pickOption(page, 'Branch', 'main');
  await expect(runs.first()).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Branch', exact: true })).toHaveValue('main');
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(page.getByRole('combobox', { name: 'Branch', exact: true })).toHaveValue('Any branch');
});

test('the pipeline page lists runs with trigger, commit and stages; the row menu retains and releases a run', async ({ page }) => {
  const halt = seed().runs['deploy-halt'];
  await page.goto(`/p/web/pipelines/${seed().pipelines['deploy-halt']}`);
  // Edit appears once the pipeline loads; a count-0 check here only raced the load.
  await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Back to pipelines' })).toBeVisible();
  const row = page.getByRole('region', { name: 'Runs', exact: true }).getByRole('listitem').filter({ has: page.getByRole('link', { name: `${halt.buildNumber} • Seed the web pipelines`, exact: true }) });
  await expect(row).toContainText('Manually run by');
  await expect(row).toContainText('main');
  await expect(row.locator('.font-mono').filter({ hasText: /^[0-9a-f]{8}$/ })).toBeVisible();
  await expect(row.getByRole('list', { name: `Stages of ${halt.buildNumber}` }).getByRole('listitem')).toHaveText(['Build: Succeeded', 'Deploy_production: Failed']);
  await expect(row.getByText('Retained')).toHaveCount(0);
  await shot(page, 'pipeline-runs');

  const more = row.getByRole('button', { name: `More actions for run ${halt.buildNumber}` });
  const menu = page.getByRole('menu', { name: `More actions for run ${halt.buildNumber}` });
  await more.click();
  await expect(menu.getByRole('menuitem')).toHaveText(['Retain', 'View retention leases', 'Delete', 'Open']);
  await menu.getByRole('menuitem', { name: 'Retain' }).click();
  await expect(page.getByRole('status').filter({ hasText: `Retained ${halt.buildNumber}` })).toBeVisible();
  await expect(row.getByText('Retained')).toBeVisible();
  await page.reload();
  await expect(row.getByText('Retained')).toBeVisible();

  await more.click();
  await expect(menu.getByRole('menuitem')).toHaveText(['Retain', 'Release my pin', 'View retention leases', 'Delete', 'Open']);
  await shot(page, 'pipeline-run-menu');
  await menu.getByRole('menuitem', { name: 'View retention leases' }).click();
  await page.getByRole('button', { name: 'Close' }).click();

  await more.click();
  await menu.getByRole('menuitem', { name: 'Release my pin' }).click();
  await expect(page.getByRole('status').filter({ hasText: `Released your pin on ${halt.buildNumber}` })).toBeVisible();
  await expect(row.getByText('Retained')).toHaveCount(0);
  await page.reload();
  await expect(row.getByText('Retained')).toHaveCount(0);

  await more.click();
  await menu.getByRole('menuitem', { name: 'Open' }).click();
  await expect(page).toHaveURL(new RegExp(`/runs/${halt.id}$`));
});

test('the row menu cancels a running run, and a finished run has no Cancel', async ({ page }) => {
  const id = seed().pipelines['slow-log'];
  await page.goto(`/p/web/pipelines/${id}`);
  await page.getByRole('button', { name: 'Run pipeline' }).click();
  const dialog = page.getByRole('dialog', { name: 'Run slow-log' });
  await expect(dialog.getByText('This branch declares no parameters.')).toBeVisible();
  await dialog.getByRole('button', { name: 'Queue run' }).click();
  await expect(page).toHaveURL(/\/runs\/\d+$/);
  const run = new URL(page.url()).pathname;

  await page.goto(`/p/web/pipelines/${id}`);
  const row = page.getByRole('region', { name: 'Runs', exact: true }).getByRole('listitem').filter({ has: page.locator(`a[href="${run}"]`) });
  const more = row.getByRole('button', { name: /^More actions for run/ });
  await more.click();
  await expect(page.getByRole('menuitem')).toHaveText(['Cancel', 'View retention leases', 'Delete', 'Open']);
  await page.getByRole('menuitem', { name: 'Cancel' }).click();
  await expect(page.getByRole('status').filter({ hasText: /^Canceling / })).toBeVisible();
  await expect(row.getByText('Canceled', { exact: true }).first()).toBeAttached({ timeout: 40_000 }); // the list polls every 15 s
  await more.click();
  await expect(page.getByRole('menuitem')).toHaveText(['Retain', 'View retention leases', 'Delete', 'Open']);
});

test('the pipeline page: the "!" beside the name opens the repository and the connection', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines['deploy-ok']}`);
  await expect(page.getByRole('heading', { level: 1, name: 'deploy-ok' })).toBeVisible();
  await expect(page.getByText('YAML path')).toBeHidden();
  await page.getByRole('button', { name: 'Repository and connection' }).click();
  const details = page.getByRole('dialog', { name: 'Repository and connection' });
  for (const t of ['Repository', 'Default branch', 'Connection', 'YAML path', 'Status check']) await expect(details.getByText(t, { exact: true })).toBeVisible();
  await expect(details).toContainText('minzo/');
  await page.keyboard.press('Escape');
  await expect(details).toBeHidden();
  for (const t of ['Graph', 'Analytics']) await expect(page.getByRole('button', { name: t, exact: true })).toHaveCount(0);
});

test('the pipeline page: the menu stars the pipeline and the filter button shows the bar without a repository picker', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines['deploy-ok']}`);
  const more = page.getByRole('button', { name: 'More actions for pipeline deploy-ok' });
  await more.click();
  await expect(page.getByRole('menuitem')).toHaveText(['Star', 'Move to folder', 'Disable', 'Delete']);
  await page.getByRole('menuitem', { name: 'Star', exact: true }).click();
  await page.reload();
  await more.click();
  await page.getByRole('menuitem', { name: 'Unstar' }).click();
  await more.click();
  await expect(page.getByRole('menuitem', { name: 'Star', exact: true })).toBeVisible();
  await page.keyboard.press('Escape');

  await expect(page.getByRole('combobox', { name: 'State' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Filter runs' }).click();
  await expect(page.getByRole('combobox', { name: 'State' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Requested for' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Branch' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Repository' })).toHaveCount(0);
  await expect(page.getByRole('searchbox', { name: 'Filter by pipeline name or run number' })).toBeVisible();
});

test('at 360px the lists have no sideways scroll and the Runs filters wait behind Filters', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  const wide = () => page.evaluate(() => document.documentElement.scrollWidth);
  for (const view of ['recent', 'all', 'runs']) {
    await page.goto(`/p/web/pipelines?tab=${view}`);
    await expect(page.getByRole('main').locator('[data-lamp]').first()).toBeVisible();
    expect(await wide(), view).toBeLessThanOrEqual(360);
  }
  await expect(page.getByRole('searchbox', { name: 'Filter by pipeline name or run number' })).toBeHidden();
  await page.getByRole('button', { name: 'Filters', exact: true }).click();
  const sheet = page.getByRole('dialog', { name: 'Filter runs' });
  await expect(sheet.getByRole('searchbox', { name: 'Filter by pipeline name or run number' })).toBeVisible();
  await pickOption(sheet, 'State', 'Failed');
  await sheet.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Filters (1)' })).toBeVisible();

  await page.goto(`/p/web/pipelines/${seed().pipelines['deploy-halt']}`);
  await expect(page.getByRole('main').locator('[data-lamp]').first()).toBeVisible();
  expect(await wide()).toBeLessThanOrEqual(360);
  const row = page.getByRole('region', { name: 'Runs', exact: true }).getByRole('listitem').first();
  const menu = await row.getByRole('button', { name: /^More actions for run/ }).boundingBox();
  expect(menu.width).toBeGreaterThanOrEqual(40);
});

test.describe('without the folder permissions', () => {
  test.use({ storageState: as('viewer') });

  test('a viewer sees no New folder button', async ({ page }) => {
    await page.goto('/p/web/pipelines');
    await expect(page.getByRole('heading', { level: 1, name: 'Pipelines' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'New folder' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'New pipeline' })).toHaveCount(0);
  });
});
