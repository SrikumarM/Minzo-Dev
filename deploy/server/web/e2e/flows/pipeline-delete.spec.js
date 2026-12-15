// SPDX-License-Identifier: Apache-2.0
//
// Pipeline delete and disable: a pipeline without runs gets the plain confirmation; one with runs
// gets the danger dialog that lists its history, says it cannot be undone, blocks on unfinished runs
// and enables "Delete pipeline and history" only on the exact name. Disable shows a badge on the
// page and in the list and disables Run pipeline; Resume undoes it. The flow makes its own pipelines
// on team/web, so later flows see the seed.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['403 /api/projects/web/pipelines/'] });

const suffix = Math.random().toString(36).slice(2, 8);

// asAdmin is an API client signed in as admin, with the session the harness made for it.
const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

// newPipeline registers pipeline name on broken.yml of team/web, which fails fast, and returns its id.
async function newPipeline(admin, name) {
  const res = await admin.post('/api/projects/web/pipelines', {
    data: { name, connection: 'web-git', repo: 'team/web', defaultBranch: 'main', yamlPath: 'broken.yml' },
  });
  expect(res.ok(), `create ${name}: ${res.status()} ${await res.text()}`).toBe(true);
  return (await res.json()).id;
}

// without takes perms out of the session admin's effective grants, everywhere, as if a role lacked them.
const without = (page, ...perms) =>
  page.route('**/api/me', async (route) => {
    const res = await route.fetch();
    const me = await res.json();
    for (const m of [me.effective.global, ...Object.values(me.effective.projects ?? {})]) for (const p of perms) delete m[p];
    await route.fulfill({ response: res, json: me });
  });

const openMenu = async (page, name) => page.getByRole('button', { name: `More actions for pipeline ${name}` }).click();

test('a pipeline without runs gets the plain confirmation', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-plain-${suffix}`;
  const id = await newPipeline(admin, name);
  await admin.dispose();
  await page.goto(`/p/web/pipelines/${id}`);
  await openMenu(page, name);
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  const dialog = page.getByRole('dialog', { name: `Delete pipeline ${name}?` });
  await expect(dialog).toContainText('with its triggers and schedules');
  await expect(dialog.getByRole('textbox')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Delete pipeline' }).click();
  await expect(page.getByText(`Pipeline ${name} deleted`)).toBeVisible();
  await expect(page).toHaveURL(/\/p\/web\/pipelines$/);
});

test('a pipeline with runs gets the danger dialog with type-to-confirm and the unfinished-runs blocker', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-history-${suffix}`;
  const id = await newPipeline(admin, name);
  const queued = await admin.post(`/api/projects/web/pipelines/${id}/runs`, { data: {} });
  expect(queued.ok(), `queue: ${queued.status()} ${await queued.text()}`).toBe(true);
  const run = (await queued.json()).id;
  await expect.poll(async () => (await (await admin.get(`/api/runs/${run}`)).json()).status, { timeout: 60_000 }).toBe('completed');
  await admin.dispose();

  // Unfinished runs block it: the preview is held at one active run.
  const preview = `**/pipelines/${id}/delete-preview`;
  await page.route(preview, async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), activeRuns: 1, downstreamActive: 2, finishing: 1 } });
  });
  await page.goto(`/p/web/pipelines/${id}`);
  await openMenu(page, name);
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  let dialog = page.getByRole('dialog', { name: 'Delete pipeline and all its history' });
  await expect(dialog.getByRole('alert')).toContainText('1 run of this pipeline has not finished. Cancel it');
  await expect(dialog.getByRole('alert')).toContainText('2 runs of other pipelines still read its artifacts');
  await expect(dialog.getByRole('alert')).toContainText('has just finished. Try again in a moment.');
  await expect(dialog.getByRole('button', { name: 'Delete pipeline and history' })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await page.unroute(preview);

  await openMenu(page, name);
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  dialog = page.getByRole('dialog', { name: 'Delete pipeline and all its history' });
  await expect(dialog.getByRole('listitem')).toHaveText(['1 run with their logs and test results']);
  await expect(dialog).toContainText('This cannot be undone.');
  const submit = dialog.getByRole('button', { name: 'Delete pipeline and history' });
  const field = dialog.getByRole('textbox', { name: `Type ${name} to confirm` });
  await expect(field).toBeFocused();
  await expect(submit).toBeDisabled();
  await field.fill(name.toUpperCase());
  await expect(submit).toBeDisabled();
  await field.fill(name);
  await expect(submit).toBeEnabled();
  await field.press('Enter');
  await expect(page.getByText(`Pipeline ${name} deleted`)).toBeVisible();
  await expect(page).toHaveURL(/\/p\/web\/pipelines$/);
});

test('without runs.delete at All, a pipeline with runs offers no force delete', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-keep-${suffix}`;
  const id = await newPipeline(admin, name);
  const queued = await admin.post(`/api/projects/web/pipelines/${id}/runs`, { data: {} });
  expect(queued.ok()).toBe(true);
  await admin.dispose();
  await without(page, 'runs.delete');
  await page.goto(`/p/web/pipelines/${id}`);
  await openMenu(page, name);
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  const dialog = page.getByRole('dialog', { name: `Delete pipeline ${name}?` });
  await expect(dialog).toContainText(`${name} has 1 run; deleting it with its history needs runs.delete for every run of the project`);
  await expect(dialog.getByRole('textbox')).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: /delete/i })).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toBeHidden();
});

test('a failed preview shows its error and offers no delete', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-fail-${suffix}`;
  const id = await newPipeline(admin, name);
  await admin.dispose();
  await page.route(`**/pipelines/${id}/delete-preview`, (route) =>
    route.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'missing permission pipelines.delete' } } }),
  );
  await page.goto(`/p/web/pipelines/${id}`);
  await openMenu(page, name);
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  const dialog = page.getByRole('dialog', { name: `Delete pipeline ${name}?` });
  await expect(dialog).toContainText('Missing permission pipelines.delete');
  await expect(dialog.getByRole('button', { name: /delete/i })).toHaveCount(0);
});

test('Disable shows the badge and disables Run pipeline until Resume', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-pause-${suffix}`;
  const id = await newPipeline(admin, name);
  await admin.dispose();
  await page.goto(`/p/web/pipelines/${id}`);
  const run = page.getByRole('button', { name: 'Run pipeline' });
  await expect(run).toBeEnabled();
  await openMenu(page, name);
  await page.getByRole('menuitem', { name: 'Disable' }).click();
  const dialog = page.getByRole('dialog', { name: `Disable pipeline ${name}?` });
  await expect(dialog).toContainText('triggers');
  await expect(dialog).toContainText('does not replay');
  await dialog.getByRole('button', { name: 'Disable pipeline' }).click();
  await expect(page.getByText(`Pipeline ${name} disabled`)).toBeVisible();
  const heading = page.getByRole('heading', { level: 1 });
  await expect(heading).toContainText('Disabled');
  await expect(run).toBeDisabled();
  await expect(run).toHaveAttribute('title', 'The pipeline is disabled. Resume it to run it.');

  await page.goto('/p/web/pipelines?tab=all');
  const row = page.getByRole('listitem').filter({ has: page.getByRole('link', { name, exact: true }) });
  await expect(row).toContainText('Disabled');
  await row.getByRole('button', { name: `More actions for pipeline ${name}` }).click();
  await expect(page.getByRole('menuitem', { name: 'Edit' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Run pipeline' })).toHaveCount(0);
  await page.keyboard.press('Escape');

  await page.goto(`/p/web/pipelines/${id}`);
  await openMenu(page, name);
  await page.getByRole('menuitem', { name: 'Resume' }).click();
  await expect(page.getByText(`Pipeline ${name} resumed`)).toBeVisible();
  await expect(heading).not.toContainText('Disabled');
  await expect(run).toBeEnabled();
});
