// SPDX-License-Identifier: Apache-2.0
//
// The environment screens (U14): the list shows each environment's last deployment (AE24), the
// environment page pages its deployments, edits its checks as one ordered list with a 422 beside
// the check it names, shows the check execution order read-only to a Viewer (AE25), and keeps
// resource tag edit and remove. The flow makes its own environment release, its approvers and a
// registered target, and deletes that target's agent at the end, so later flows see the seed.
import { test, expect, as, seed, shot } from '../setup.mjs';

const APPROVERS = ['lena', 'tan', 'wong', 'ng', 'ali'];
// One setup for the file: a failed test must not rerun beforeAll, which creates named objects.
test.describe.configure({ mode: 'serial' });
let release; // {id, agentId}

// asAdmin is an API client signed in as admin, with the session the harness made for it.
const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

test.beforeAll(async ({ playwright }) => {
  const admin = await asAdmin(playwright);
  const post = async (path, data) => {
    const res = await admin.post(path, { data });
    expect(res.ok(), `POST ${path}: ${res.status()} ${await res.text()}`).toBe(true);
    return res.json();
  };
  for (const username of APPROVERS) await post('/api/users', { username });
  const { id } = await post('/api/environments', { project: 'web', name: 'release' });
  await post(`/api/environments/${id}/checks`, [
    { kind: 'approval', config: { approverUsers: APPROVERS, timeoutMinutes: 1440 } },
    { kind: 'branch_control', config: { allowedBranches: ['main'] } },
  ]);
  const expiresAt = new Date(Date.now() + 86400_000).toISOString();
  const { token } = await post('/api/regtokens', { name: 'e2e-release', allowedPools: ['spare'], allowedEnvironments: ['web/release'], expiresAt });
  const { agentId } = await post('/api/agent/v1/register', { token, name: 'rel-01', pool: 'spare', environments: [{ name: 'web/release', tags: ['blue'] }], os: 'linux', arch: 'x64' });
  release = { id, agentId };
  await admin.dispose();
});

test.afterAll(async ({ playwright }) => {
  const admin = await asAdmin(playwright);
  if (release) await admin.delete(`/api/agents/${release.agentId}`);
  await admin.dispose();
});

// row is the table row with a cell named name; toast waits for a toast that says text.
const row = (page, name) => page.getByRole('row').filter({ has: page.getByRole('cell', { name, exact: true }) });
// cells reads the first n cells of row; the actions cell also holds its menu's items.
const cells = (row, n) => row.getByRole('cell').allTextContents().then((t) => t.slice(0, n));
const toast = (page, text) => expect(page.getByRole('status').filter({ hasText: text })).toBeVisible();

test.describe('as admin', () => {
  test.use({ storageState: as('admin'), allowCalls: ['422 /api/environments/'] });

  test('Environments shows the build each environment last received, and Never deployed (AE24)', async ({ page }) => {
    await page.goto('/p/web/environments');
    await page.getByRole('button', { name: 'New environment' }).click();
    const dialog = page.getByRole('dialog', { name: 'New environment' });
    await dialog.getByLabel(/^Name/).fill('qa');
    await dialog.getByRole('button', { name: 'Create environment' }).click();
    await toast(page, 'Environment qa created');
    await expect(row(page, 'qa').getByRole('cell').nth(1)).toHaveText('Never deployed');

    // staging's last deployment is a seeded run's Deploy_staging, which succeeded.
    const status = await row(page, 'staging').getByRole('cell').nth(1).textContent();
    const [, build, pipeline] = /^Succeeded, (\S+) on (\S+)$/.exec(status) ?? [];
    expect(Object.values(seed().runs).map((r) => r.buildNumber)).toContain(build);
    await shot(page, 'environments');

    await page.getByRole('link', { name: 'staging', exact: true }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'staging' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Back to environments' })).toHaveAttribute('href', '/p/web/environments');
    const first = page.getByRole('region', { name: 'Deployments' }).getByRole('row').nth(1);
    await expect(first.getByRole('link', { name: build, exact: true })).toHaveAttribute('href', /^\/runs\/\d+$/);
    await expect(first.getByRole('cell').nth(2)).toHaveText(pipeline);
    await shot(page, 'environment-deployments');
  });

  test('Load more adds the next 50 deployments', async ({ page }) => {
    const env = seed().environments.staging;
    const item = (i) => ({
      id: 1000 - i, runId: 1, buildNumber: `20261023.${1000 - i}`, sourceMessage: 'Fix the login redirect', pipeline: 'inbox',
      stage: 'Deploy_staging', job: 'Web', status: 'completed', result: 'Succeeded', requestedBy: 'admin',
      startedAt: '2026-10-23T10:00:00Z', finishedAt: '2026-10-23T10:01:00Z',
    });
    const asked = [];
    await page.route(`**/api/environments/${env}/deployments*`, (route) => {
      const cursor = new URL(route.request().url()).searchParams.get('cursor');
      asked.push(cursor);
      const items = cursor ? [50, 51, 52].map(item) : Array.from({ length: 50 }, (_, i) => item(i));
      return route.fulfill({ json: { items, nextCursor: cursor ? null : 'page-2' } });
    });
    await page.goto(`/p/web/environments/${env}`);
    const rows = page.getByRole('region', { name: 'Deployments' }).getByRole('row');
    await expect(rows).toHaveCount(51); // the header and 50
    await page.getByRole('button', { name: 'Load more' }).click();
    await expect(rows).toHaveCount(54);
    await expect(rows.nth(51)).toContainText('20261023.950');
    await expect(page.getByText('53 deployments')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Load more' })).toHaveCount(0);
    expect(asked).toEqual([null, 'page-2']);
  });

  test('the checks save as one ordered list, and a 422 shows in the dialog of its check', async ({ page }) => {
    await page.goto(`/p/web/environments/${seed().environments.staging}`);
    await page.getByRole('button', { name: 'Approvals and checks' }).click();
    const add = async (kind) => {
      await page.getByRole('button', { name: 'Add new check' }).click();
      await page.getByRole('menuitem', { name: kind }).click();
      return page.getByRole('dialog', { name: `${kind} check of staging` });
    };
    let dialog = await add('Branch control');
    await dialog.getByLabel(/^Allowed branches/).fill('main');
    await dialog.getByRole('button', { name: 'Save check' }).click();
    await toast(page, 'Branch control check saved');
    dialog = await add('Exclusive lock');
    await dialog.getByRole('button', { name: 'Save check' }).click();
    await expect(dialog).toBeHidden();
    await page.getByRole('button', { name: 'More actions for Exclusive lock check' }).click();
    await page.getByRole('menuitem', { name: 'Move up' }).click();
    await toast(page, 'Check order saved');

    await page.reload();
    await page.getByRole('button', { name: 'Approvals and checks' }).click();
    const rows = page.getByRole('region', { name: 'Checks of staging' }).getByRole('row');
    await expect.poll(() => cells(rows.nth(1), 5)).toEqual(['1', 'Exclusive lock', 'Check', '-', '']);
    await expect.poll(() => cells(rows.nth(2), 5)).toEqual(['2', 'Branch control', 'Check', '-', 'main']);

    // An approval with no approver role or user is refused, the refusal sits in its dialog, and the
    // stored list stays as it was.
    dialog = await add('Approval');
    await dialog.getByRole('button', { name: 'Save check' }).click();
    await expect(dialog.getByRole('alert')).toContainText('Name at least one approver');
    await expect(page.getByRole('alert')).toHaveCount(1);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(rows).toHaveCount(3);
  });

  test('Add new offers only the kinds release does not have (AE25)', async ({ page }) => {
    await page.goto(`/p/web/environments/${release.id}`);
    await page.getByRole('button', { name: 'Approvals and checks' }).click();
    await page.getByRole('button', { name: 'Add new check' }).click();
    await expect(page.getByRole('menuitem')).toHaveText(['Required template', 'Exclusive lock']);
    await page.keyboard.press('Escape');
    await shot(page, 'environment-checks');
  });

  test('resource tag edit and remove still work', async ({ page }) => {
    await page.goto(`/p/web/environments/${release.id}`);
    await page.getByRole('button', { name: 'Resources' }).click();
    await expect(row(page, 'rel-01')).toContainText('blue');
    await page.getByRole('button', { name: 'Edit tags of rel-01' }).click();
    const dialog = page.getByRole('dialog', { name: 'Tags of rel-01' });
    await dialog.getByLabel('Tags').fill('blue, canary');
    await dialog.getByRole('button', { name: 'Save tags' }).click();
    await toast(page, 'Tags of rel-01 saved');
    await expect(row(page, 'rel-01').getByRole('cell').nth(3)).toHaveText('blue, canary');
    await shot(page, 'environment-resources');

    await page.getByRole('button', { name: 'More actions for rel-01' }).click();
    await page.getByRole('menuitem', { name: 'Remove' }).click();
    await page.getByRole('dialog', { name: 'Remove rel-01 from release?' }).getByRole('button', { name: 'Remove resource' }).click();
    await toast(page, 'rel-01 removed from release');
    await expect(page.getByText(/^No resources\./)).toBeVisible();
  });
});

test.describe('as viewer, a project Viewer only', () => {
  test.use({ storageState: as('viewer') });

  test('the check execution order is read-only, with four approver initials and +1 (AE25)', async ({ page }) => {
    await page.goto('/p/web/environments');
    await expect(page.getByRole('button', { name: 'New environment' })).toHaveCount(0);
    await page.getByRole('link', { name: 'release', exact: true }).click();
    await page.getByRole('button', { name: 'Approvals and checks' }).click();
    const rows = page.getByRole('region', { name: 'Checks of release' }).getByRole('row');
    await expect(rows).toHaveCount(3);
    await expect(rows.nth(1).getByRole('cell')).toHaveText(['1', 'Approval', 'Approval', '1 day', /LTWN\+1$/]);
    await expect(rows.nth(1).getByText('Approvers: lena, tan, wong, ng, ali')).toBeAttached();
    await expect(rows.nth(2).getByRole('cell')).toHaveText(['2', 'Branch control', 'Check', '-', 'main']);
    await expect(page.getByRole('button', { name: 'Add new check' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^(Edit|More actions)/ })).toHaveCount(0);
    await expect(page.getByRole('textbox')).toHaveCount(0);
  });
});
