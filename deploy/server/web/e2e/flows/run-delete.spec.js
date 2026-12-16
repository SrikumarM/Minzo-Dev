// SPDX-License-Identifier: Apache-2.0
//
// Run delete: the pipeline page's run row menu and the run page's menu open the danger dialog
// "Delete run #n", which lists what is lost, says it cannot be undone and has no name to type. A
// pinned run, an unfinished one or a redeploy source blocks it. The flow makes its own pipeline and
// runs on team/web, so later flows see the seed.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

const suffix = Math.random().toString(36).slice(2, 8);

// asAdmin is an API client signed in as admin, with the session the harness made for it.
const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

// finishedRun queues a run of pipeline id (broken.yml fails fast) and returns it once completed.
async function finishedRun(admin, id) {
  const res = await admin.post(`/api/projects/web/pipelines/${id}/runs`, { data: {} });
  expect(res.ok(), `queue: ${res.status()} ${await res.text()}`).toBe(true);
  const run = await res.json();
  await expect.poll(async () => (await (await admin.get(`/api/runs/${run.id}`)).json()).status, { timeout: 60_000 }).toBe('completed');
  // the run_finished event is handled a moment after completion; until then the delete is refused
  await expect.poll(async () => (await (await admin.get(`/api/runs/${run.id}/delete-preview`)).json()).finishing, { timeout: 60_000 }).toBe(false);
  return run;
}

// without takes perms out of the session admin's effective grants, everywhere, as if a role lacked them.
const without = (page, ...perms) =>
  page.route('**/api/me', async (route) => {
    const res = await route.fetch();
    const me = await res.json();
    for (const m of [me.effective.global, ...Object.values(me.effective.projects ?? {})]) for (const p of perms) delete m[p];
    await route.fulfill({ response: res, json: me });
  });

let pipeline; // {id, name}
test.describe.configure({ mode: 'serial' });

test.beforeAll(async ({ playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-rundel-${suffix}`;
  const res = await admin.post('/api/projects/web/pipelines', {
    data: { name, connection: 'web-git', repo: 'team/web', defaultBranch: 'main', yamlPath: 'broken.yml' },
  });
  expect(res.ok(), `create: ${res.status()} ${await res.text()}`).toBe(true);
  pipeline = { id: (await res.json()).id, name };
  await admin.dispose();
});

test('the run row menu deletes a run after the danger dialog', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const run = await finishedRun(admin, pipeline.id);
  await admin.dispose();
  await page.goto(`/p/web/pipelines/${pipeline.id}`);
  const row = page.getByRole('region', { name: 'Runs' }).getByRole('listitem').filter({ hasText: run.buildNumber });
  await row.getByRole('button', { name: `More actions for run ${run.buildNumber}` }).click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  const dialog = page.getByRole('dialog', { name: `Delete run #${run.number}` });
  await expect(dialog.getByRole('listitem')).toHaveText(['Its logs and test results']);
  await expect(dialog).toContainText('This cannot be undone.');
  await expect(dialog.getByRole('textbox')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Delete run' }).click();
  await expect(page.getByText(`Run #${run.number} deleted`)).toBeVisible();
  await expect(row).toHaveCount(0);
});

test('a pinned run is blocked; the run page deletes it and opens the pipeline', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const run = await finishedRun(admin, pipeline.id);
  await admin.dispose();
  const preview = `**/api/runs/${run.id}/delete-preview`;
  await page.route(preview, async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), retained: true, redeployRuns: [7], downstreamActive: true, finishing: true } });
  });
  await page.goto(`/runs/${run.id}`);
  const more = page.getByRole('button', { name: 'More actions for this run' });
  await more.click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  let dialog = page.getByRole('dialog', { name: `Delete run #${run.number}` });
  await expect(dialog.getByRole('alert')).toContainText('Release the pin first');
  await expect(dialog.getByRole('alert')).toContainText('Redeploy run #7 was made from this run. Delete it first.');
  await expect(dialog.getByRole('alert')).toContainText('Runs of other pipelines still read its artifacts');
  await expect(dialog.getByRole('alert')).toContainText('The run has just finished. Try again in a moment.');
  await expect(dialog.getByRole('button', { name: 'Delete run' })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await page.unroute(preview);

  await more.click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  dialog = page.getByRole('dialog', { name: `Delete run #${run.number}` });
  await dialog.getByRole('button', { name: 'Delete run' }).click();
  await expect(page.getByText(`Run #${run.number} deleted`)).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`/p/web/pipelines/${pipeline.id}$`));
  await expect(page.getByRole('heading', { level: 1 })).toContainText(pipeline.name);
});

test('without runs.delete there is no Delete in the run row menu or the run page menu', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const run = await finishedRun(admin, pipeline.id);
  await admin.dispose();
  await without(page, 'runs.delete');
  await page.goto(`/p/web/pipelines/${pipeline.id}`);
  const row = page.getByRole('region', { name: 'Runs' }).getByRole('listitem').filter({ hasText: run.buildNumber });
  await row.getByRole('button', { name: `More actions for run ${run.buildNumber}` }).click();
  await expect(page.getByRole('menuitem', { name: 'Open' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Delete' })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await page.goto(`/runs/${run.id}`);
  await page.getByRole('button', { name: 'More actions for this run' }).click();
  await expect(page.getByRole('menuitem', { name: 'Edit pipeline' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Delete' })).toHaveCount(0);
});

test('on a disabled pipeline the run page disables Run new', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const run = await finishedRun(admin, pipeline.id);
  expect((await admin.post(`/api/projects/web/pipelines/${pipeline.id}/disable`)).ok()).toBe(true);
  await page.goto(`/runs/${run.id}`);
  const runNew = page.getByRole('button', { name: 'Run new' });
  await expect(runNew).toBeDisabled();
  await expect(runNew).toHaveAttribute('title', 'The pipeline is disabled. Resume it to run it.');
  expect((await admin.post(`/api/projects/web/pipelines/${pipeline.id}/resume`)).ok()).toBe(true);
  await admin.dispose();
  await page.reload();
  await expect(runNew).toBeEnabled();
});
