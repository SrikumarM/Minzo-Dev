// SPDX-License-Identifier: Apache-2.0
//
// The pipeline graph (ADR 0040): the run page's Graph view draws the stages and their jobs with the
// dependsOn edges and the live status in words and colour, a job opens its log; the pipeline page's
// Graph tab draws the plan of the latest run and a job opens that run's log; a job-level dependsOn
// draws an edge inside its stage; the phone never scrolls sideways.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });
test.skip(true, 'The Graph views are turned off (screens/Pipeline.jsx, screens/Run.jsx)');

const view = (page, name) => page.getByRole('button', { name, exact: true });
const graph = (page) => page.getByRole('region', { name: 'Pipeline graph' });
const sideways = (page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test('the run page graph shows stages, jobs, edges and status, and a job opens its log', async ({ page }) => {
  await page.goto(`/runs/${seed().runs.redeploy.id}`);
  await view(page, 'Graph').click();
  const g = graph(page);
  await expect(g.locator('[data-stage="build"]')).toContainText('Build');
  await expect(g.locator('[data-stage="build"]')).toContainText('Succeeded');
  await expect(g.locator('[data-stage="deploy_production"]')).toBeVisible();
  // the stage edge is solid green: Build was reached and Deploy_production passed
  await expect(g.locator('[data-edge="build>deploy_production"]')).toHaveAttribute('data-tone', 'ok');
  await expect(g.locator('[data-stage="deploy_production"]')).toContainText('After Build');
  const compile = g.getByRole('button', { name: /^Job Compile, Succeeded/ });
  await expect(compile).toHaveAttribute('data-lamp', 'succeeded');
  await expect(compile).toContainText('Succeeded');
  await expect(g.getByRole('button', { name: /^Job Web, Succeeded/ })).toBeVisible();
  await shot(page, 'run-graph');

  // keyboard reachable, and Enter opens the log of the job in the Jobs view
  await compile.focus();
  await expect(compile).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(view(page, 'Jobs')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('region', { name: 'Log', exact: true })).toBeVisible();
});

test('a failed run colours the failed job and the page keeps its other views', async ({ page }) => {
  await page.goto(`/runs/${seed().runs.broken.id}`);
  await expect(view(page, 'Stages')).toHaveAttribute('aria-pressed', 'true');
  await view(page, 'Graph').click();
  const job = graph(page).getByRole('button', { name: /^Job Default, Failed/ });
  await expect(job).toHaveAttribute('data-lamp', 'failed');
  await job.click();
  await expect(view(page, 'Jobs')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('region', { name: 'Log', exact: true })).toBeVisible();
});

test('a job-level dependsOn draws an edge inside its stage, and a job with no log yet says so', async ({ page }) => {
  const id = seed().runs.redeploy.id;
  await page.route(new RegExp(`/api/runs/${id}$`), async (route) => {
    const res = await route.fetch();
    const run = await res.json();
    run.plan.stages[0].jobs.push({ ...run.plan.stages[0].jobs[0], name: 'Package', displayName: 'Package', dependsOn: ['Compile'] });
    await route.fulfill({ response: res, json: run });
  });
  await page.goto(`/runs/${id}`);
  await view(page, 'Graph').click();
  const g = graph(page);
  const edge = g.locator('[data-stage="build"] [data-edge="compile>package"]');
  await expect(edge).toHaveAttribute('data-tone', 'rule'); // Package has not started
  const pack = g.getByRole('button', { name: 'Job Package, Queued, after Compile, no log yet' });
  await expect(pack).toHaveAttribute('aria-disabled', 'true');
  await pack.click({ force: true });
  await expect(view(page, 'Graph')).toHaveAttribute('aria-pressed', 'true'); // nothing to open
  // Package sits one column right of Compile
  const [a, b] = await Promise.all([g.getByRole('button', { name: /^Job Compile/ }).boundingBox(), pack.boundingBox()]);
  expect(b.x).toBeGreaterThan(a.x + a.width);
});

test('the pipeline page draws the graph of the latest run, and a job opens that run\'s log', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines.redeploy}`);
  await view(page, 'Graph').click();
  const g = graph(page);
  await expect(g.locator('[data-stage="build"]')).toBeVisible();
  await expect(g.locator('[data-stage="deploy_production"]')).toBeVisible();
  await expect(g.locator('[data-edge="build>deploy_production"]')).toBeAttached();
  await shot(page, 'pipeline-graph');
  await g.getByRole('button', { name: /^Job Compile/ }).click();
  await expect(page).toHaveURL(/\/runs\/\d+#step=\d+&dispatch=\d+$/);
  await expect(page.getByRole('region', { name: 'Log', exact: true })).toBeVisible();
});

test('at 360px the page does not scroll sideways, the graph scrolls inside its own box', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto(`/runs/${seed().runs.redeploy.id}`);
  await view(page, 'Graph').click();
  await expect(graph(page).getByRole('button', { name: /^Job Compile/ })).toBeVisible();
  expect(await sideways(page)).toBeLessThanOrEqual(0);
  const box = await graph(page).evaluate((el) => ({ inner: el.scrollWidth, outer: el.clientWidth }));
  expect(box.inner).toBeGreaterThan(box.outer);
  await shot(page, 'run-graph-phone');
});
