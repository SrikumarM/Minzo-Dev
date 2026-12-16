// SPDX-License-Identifier: Apache-2.0
//
// The run page (design 5): the header and the summary card with its Change and Parameters dialogs
// and "N published", the stage cards joined by a line, collapsing a card, the Repositories table, the
// Environments tab with its Current marker, and the page at 360px with no sideways scroll.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const run = (key) => seed().runs[key];
const card = (page, name) => page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name }) }).last();
const sideways = (page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test('the header and the summary card of a finished run', async ({ page }) => {
  const r = run('redeploy');
  await page.goto(`/runs/${r.id}`);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(`${r.buildNumber} • Seed the web pipelines`);
  await expect(page.getByRole('main').getByRole('link', { name: 'redeploy', exact: true })).toHaveAttribute('href', `/p/web/pipelines/${seed().pipelines.redeploy}`);
  await expect(page.getByRole('button', { name: 'Run new' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Summary', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: 'Environments', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Stages', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: 'Jobs', exact: true })).toBeVisible();

  const summary = page.getByRole('region', { name: 'Run summary' });
  await expect(summary).toContainText('Manually run by');
  await expect(summary.getByRole('button', { name: 'View change' })).toBeVisible();
  await expect(summary.getByRole('button', { name: 'Parameters' })).toBeVisible();
  await expect(summary).toContainText('Repositories');
  await expect(summary).toContainText('team/web');
  await expect(summary).toContainText('Related');

  // "1 published" opens the artifacts of the run with the stage that published them
  await summary.getByRole('button', { name: '1 published' }).click();
  const dialog = page.getByRole('dialog', { name: 'Published artifacts' });
  const row = dialog.getByRole('row').filter({ hasText: 'drop' });
  await expect(row).toContainText('Build');
  await dialog.getByRole('button', { name: 'Close' }).click();

  // "See Resources card" scrolls to the table below without touching the address hash
  await summary.getByRole('link', { name: 'See Resources card for details' }).click();
  await expect(page.getByRole('region', { name: 'Repositories', exact: true })).toBeInViewport();
  expect(new URL(page.url()).hash).toBe('');
  await shot(page, 'run-summary');
});

// The wait is made by moving the run, its first stage and that stage's job 10 minutes back, so the
// agent's steps start 10 minutes after the job did.
test('a stage shows only what ran, and the summary says where the whole time went', async ({ page }) => {
  const r = run('redeploy');
  const back = (o) => (o.startedAt = new Date(Date.parse(o.startedAt) - 600_000).toISOString());
  await page.route(`**/api/runs/${r.id}`, async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    back(json);
    await route.fulfill({ response: res, json });
  });
  await page.route('**/api/runs/*/timeline?*', async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    back(json.stages[0]);
    json.stages[0].jobs.forEach(back);
    await route.fulfill({ response: res, json });
  });
  await page.goto(`/runs/${r.id}`);
  const summary = page.getByRole('region', { name: 'Run summary' });
  await expect(summary).toContainText(/1\d min( \d+ s)? in total/);
  const parts = page.getByTestId('run-parts');
  await expect(parts).toContainText('Running');
  await expect(parts).toContainText(/Waiting for an agent1\d min/);

  const build = card(page, 'Build');
  await expect(build).toContainText('1 job completed');
  await expect(build).not.toContainText('min');
  await build.getByRole('button', { name: 'Jobs of Build' }).click();
  const job = build.getByRole('list', { name: 'Jobs of Build' }).getByRole('listitem');
  const name = await job.getByRole('button').innerText();
  const time = (await job.innerText()).split(', ').at(-1);
  expect(time).toMatch(/^(<1|\d+) s$/);
  await shot(page, 'run-times');

  // the Jobs list shows the same time
  await page.getByRole('button', { name: 'Jobs', exact: true }).click();
  await expect(page.locator('button[data-row]').filter({ hasText: name }).first()).toContainText(time);
});

test('View change shows the commit and its changed files', async ({ page }) => {
  const r = run('redeploy');
  const detail = await (await page.request.get(`/api/runs/${r.id}`, { headers: { 'X-Requested-With': 'minzo' } })).json();
  await page.goto(`/runs/${r.id}`);
  await page.getByRole('button', { name: 'View change' }).click();
  const dialog = page.getByRole('dialog', { name: 'Change' });
  await expect(dialog.getByRole('heading', { name: 'Seed the web pipelines' })).toBeVisible();
  await expect(dialog).toContainText('None, this is the first commit');
  await expect(dialog.locator(`[title="${detail.sourceSha}"]`)).toBeVisible();
  const files = dialog.getByRole('list', { name: 'Changed files' });
  await expect(files.getByRole('listitem').filter({ hasText: 'redeploy.yml' })).toBeVisible();
  await shot(page, 'run-change');
});

test.describe('a commit the server dropped', () => {
  test.use({ allowCalls: ['404 /api/runs/'] });

  test('View change says so calmly', async ({ page }) => {
    await page.route('**/api/runs/*/change', (route) =>
      route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: { code: 'commit_unavailable', message: 'the server no longer holds this run\'s commit' } }) }),
    );
    await page.goto(`/runs/${run('redeploy').id}`);
    await page.getByRole('button', { name: 'View change' }).click();
    const dialog = page.getByRole('dialog', { name: 'Change' });
    await expect(dialog).toContainText('no longer holds this run');
    await expect(dialog.getByRole('alert')).toHaveCount(0);
  });
});

test('Parameters shows what the run was queued with', async ({ page }) => {
  await page.goto(`/runs/${run('params').id}`);
  await page.getByRole('button', { name: 'Parameters' }).click();
  const dialog = page.getByRole('dialog', { name: 'Parameters' });
  await expect(dialog.getByText('target', { exact: true })).toBeVisible();
  await expect(dialog.getByText('web-01', { exact: true })).toBeVisible();
  await expect(dialog.getByText('dryRun', { exact: true })).toBeVisible();
  await shot(page, 'run-parameters');
});

test('the Repositories table lists the pinned repository with its version', async ({ page }) => {
  const r = run('redeploy');
  const detail = await (await page.request.get(`/api/runs/${r.id}`, { headers: { 'X-Requested-With': 'minzo' } })).json();
  await page.goto(`/runs/${r.id}`);
  const table = page.getByRole('region', { name: 'Repositories', exact: true }).getByRole('table');
  await expect(table.getByRole('columnheader')).toHaveText(['Resource name', 'Repository', 'Branch/Tag', 'Version', 'Related']);
  const self = table.getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'self' }) });
  await expect(self).toContainText('team/web');
  await expect(self).toContainText('web-git');
  await expect(self).toContainText('main');
  await expect(self).toContainText(detail.sourceSha.slice(0, 10));
  await expect(self).toContainText('None');
  await expect(self.getByRole('button', { name: `Copy version ${detail.sourceSha.slice(0, 10)}` })).toBeVisible();
});

test('stage cards: counts, a line between them, and a card collapses and expands', async ({ page }) => {
  await page.goto(`/runs/${run('redeploy').id}`);
  const build = card(page, 'Build');
  await expect(build).toContainText('1 job completed');
  await expect(build).toContainText('1 artifact');
  const prod = card(page, 'Deploy_production');
  await expect(prod).toContainText('1 job completed');
  await expect(prod).toContainText('1 check passed');

  const toggle = build.getByRole('button', { name: 'Jobs of Build' });
  const jobs = build.getByRole('list', { name: 'Jobs of Build' });
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(jobs).toBeHidden();
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(jobs.getByRole('listitem')).toContainText(['Compile']);
  await expect(build.getByRole('button', { name: 'Rerun just this stage' })).toBeVisible();
  await shot(page, 'run-stages-expanded');
  await toggle.click();
  await expect(jobs).toBeHidden();

  // the last stage reruns as "Rerun Stage"
  await prod.getByRole('button', { name: 'Jobs of Deploy_production' }).click();
  await expect(prod.getByRole('button', { name: 'Rerun Stage' })).toBeVisible();
  // a line joins each stage to the one it depends on
  await expect(page.locator('svg.pointer-events-none path')).toHaveCount(1);
});

test('Stages and Jobs are two views of the Summary', async ({ page }) => {
  await page.goto(`/runs/${run('redeploy').id}`);
  await page.getByRole('button', { name: 'Jobs', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Jobs', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('list', { name: 'Stages' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Stages', exact: true }).click();
  await expect(page.getByRole('list', { name: 'Stages' })).toBeVisible();
});

test('the Environments tab lists the deployment jobs, the newest successful one as Current', async ({ page }) => {
  const r = run('deploy-ok');
  await page.goto(`/runs/${r.id}`);
  await page.getByRole('button', { name: 'Environments', exact: true }).click();
  const table = page.getByRole('region', { name: 'Deployments', exact: true }).getByRole('table');
  await expect(table.getByRole('columnheader')).toHaveText(['Environment', 'Stage', 'Job', 'Result', 'Agent or targets', 'Started', 'Duration']);
  const row = table.getByRole('row').filter({ has: page.getByRole('rowheader', { name: /production/ }) });
  await expect(row.getByRole('link', { name: 'production' })).toHaveAttribute('href', `/p/web/environments/${seed().environments.production}`);
  await expect(row).toContainText('Deploy_production');
  await expect(row).toContainText('Web');
  await expect(row).toContainText('Succeeded');
  for (const target of ['web-01', 'web-02', 'web-03']) await expect(row).toContainText(target);
  await expect(row.getByText('Current')).toBeVisible();
  await shot(page, 'run-environments');

  // the halted deployment is not the environment's current one
  await page.goto(`/runs/${run('deploy-halt').id}`);
  await page.getByRole('button', { name: 'Environments', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Deployments', exact: true }).getByText('Current')).toHaveCount(0);

  // a run without a deployment job says so
  await page.goto(`/runs/${run('params').id}`);
  await page.getByRole('button', { name: 'Environments', exact: true }).click();
  await expect(page.getByText('This run has no deployment job')).toBeVisible();
});

test.describe('at 360px', () => {
  test.use({ viewport: { width: 360, height: 740 } });

  test('the summary, the stage cards and the tables never scroll the page sideways', async ({ page }) => {
    await page.goto(`/runs/${run('redeploy').id}`);
    await expect(page.getByRole('region', { name: 'Run summary' })).toBeVisible();
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    // the cards stack: each card sits below the one before it
    const a = await card(page, 'Build').boundingBox();
    const c = await card(page, 'Deploy_production').boundingBox();
    expect(c.y).toBeGreaterThan(a.y + a.height - 1);
    await card(page, 'Build').getByRole('button', { name: 'Jobs of Build' }).click();
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await shot(page, 'run-phone');
    await page.getByRole('button', { name: 'Environments', exact: true }).click();
    await expect(page.getByRole('region', { name: 'Deployments', exact: true })).toBeVisible();
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await shot(page, 'run-phone-environments');
  });
});
