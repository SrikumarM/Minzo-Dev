// SPDX-License-Identifier: Apache-2.0
//
// Retention policy (ADR 0037): Project settings > Retention sets the project's policy, the dry run
// lists the runs it would delete before and after saving, and the storage usage of the project is
// shown per pipeline. The flow makes its own pipeline and finished runs on team/web and removes
// its policy again, so later flows see the seed.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

const suffix = Math.random().toString(36).slice(2, 8);
const name = `e2e-retention-${suffix}`;

const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

let pipeline;
test.describe.configure({ mode: 'serial' });

test.beforeAll(async ({ playwright }) => {
  const admin = await asAdmin(playwright);
  const created = await admin.post('/api/projects/web/pipelines', {
    data: { name, connection: 'web-git', repo: 'team/web', defaultBranch: 'main', yamlPath: 'broken.yml' },
  });
  expect(created.ok(), `create: ${created.status()} ${await created.text()}`).toBe(true);
  pipeline = (await created.json()).id;
  for (let i = 0; i < 3; i++) {
    const res = await admin.post(`/api/projects/web/pipelines/${pipeline}/runs`, { data: {} });
    expect(res.ok(), `queue: ${res.status()} ${await res.text()}`).toBe(true);
    const run = await res.json();
    await expect.poll(async () => (await (await admin.get(`/api/runs/${run.id}`)).json()).status, { timeout: 60_000 }).toBe('completed');
  }
  await admin.dispose();
});

test.afterAll(async ({ playwright }) => {
  const admin = await asAdmin(playwright);
  await admin.put('/api/projects/web/retention', { data: {} });
  await admin.dispose();
});

test('set the project policy, preview what it deletes, see the storage', async ({ page }) => {
  await page.goto('/p/web');
  await page.getByRole('link', { name: 'Retention', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Retention' })).toBeVisible();

  // nothing limits runs yet: the form inherits, and the dry run deletes nothing
  const keep = page.getByLabel('Keep the newest runs');
  await expect(keep).toHaveValue('');
  await expect(keep).toHaveAttribute('placeholder', 'Inherits no limit');
  await expect(page.getByText('Every finished run is kept.')).toBeVisible();
  await page.getByRole('button', { name: 'Preview deletions' }).click();
  await expect(page.getByText('This policy deletes no run now.')).toBeVisible();

  // keep the newest run of each pipeline: the dry run lists the other two runs of our pipeline
  await keep.fill('1');
  await expect(page.getByText('beyond the newest 1 run of its pipeline')).toBeVisible();
  await page.getByRole('button', { name: 'Preview deletions' }).click();
  const listed = page.getByRole('region', { name: 'Runs the policy deletes' });
  await expect(listed.getByRole('row').filter({ hasText: name })).toHaveCount(2);
  await expect(page.getByRole('status').filter({ hasText: /^This policy deletes \d+ runs? now/ })).toBeVisible();

  // a value the server would refuse is named before any call
  await keep.fill('-3');
  await expect(page.getByText(/must be a whole number from 0 to 100000/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save policy' })).toBeDisabled();
  await keep.fill('1');

  await page.getByRole('button', { name: 'Save policy' }).click();
  await expect(page.getByText('Retention policy saved')).toBeVisible();
  await page.reload();
  await expect(page.getByLabel('Keep the newest runs')).toHaveValue('1');

  // storage: the project's figures and one row per pipeline
  const view = (name) => page.getByRole('group', { name: 'Retention views' }).getByRole('button', { name }).click();
  await view('Storage');
  await expect(page.getByRole('heading', { name: 'Storage' })).toBeVisible();
  await expect(page.getByText('Logs, estimated').first()).toBeVisible();
  const usage = page.getByRole('region', { name: 'Storage by pipeline' }).getByRole('row').filter({ hasText: name });
  await expect(usage).toHaveCount(1);
  await expect(usage.getByRole('cell').nth(1)).toHaveText('3');

  // the override can be removed again
  await view('Policy');
  await page.getByRole('button', { name: 'Remove override' }).click();
  await expect(page.getByText('Override removed')).toBeVisible();
  await expect(page.getByLabel('Keep the newest runs')).toHaveValue('');
});

test('the pipeline edit screen carries the pipeline override; the global default is under Organization', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${pipeline}/edit`);
  // The override sits in a dialog behind the Retention button, not under the editor.
  await expect(page.getByText(/Overrides the policy of web for this pipeline/)).toHaveCount(0);
  await page.getByRole('button', { name: 'Retention', exact: true }).click();
  await expect(page.getByRole('dialog').getByRole('heading', { name: 'Retention', exact: true })).toBeVisible();
  await expect(page.getByText(/Overrides the policy of web for this pipeline/)).toBeVisible();

  await page.goto('/organization/retention');
  await expect(page.getByRole('heading', { level: 1, name: 'Retention defaults' })).toBeVisible();
  await expect(page.getByText('MZ_LOG_RETENTION_DAYS', { exact: false })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save policy' })).toBeVisible();
});
