// SPDX-License-Identifier: Apache-2.0
//
// Rollback (ADR 0039): production gets two more builds of the redeploy pipeline, approved by the
// Release Manager, so the pipeline has three successful deployments there. Roll back on the
// Environment page redeploys the one before the live build after a confirm dialog naming both; the
// new run is a redeploy that waits for the production approval, the audit log records the rollback,
// and a Viewer is offered no Roll back. The file leaves no approval pending.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.describe.configure({ mode: 'serial' });

let api; // admin, signed in with the session the harness made
let relmgr;
let first; // the build live before the rollback's source: an earlier success
let live; // the build live now

const client = (playwright, user) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions[user]}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

// approveAndWait approves the production approval of run id as relmgr and waits for the run to end.
async function approveAndWait(id) {
  await expect
    .poll(async () => (await (await api.get(`/api/approvals?runId=${id}`)).json()).items.find((a) => a.status === 'pending')?.id ?? 0, { timeout: 60_000 })
    .toBeGreaterThan(0);
  const approval = (await (await api.get(`/api/approvals?runId=${id}`)).json()).items.find((a) => a.status === 'pending');
  const res = await relmgr.post(`/api/approvals/${approval.id}/approve`, { data: { comment: 'Rollback test' } });
  expect(res.ok(), await res.text()).toBe(true);
  await expect.poll(async () => (await (await api.get(`/api/runs/${id}`)).json()).status, { timeout: 120_000 }).toBe('completed');
  const run = await (await api.get(`/api/runs/${id}`)).json();
  expect(run.result).toBe('Succeeded');
  return run;
}

async function deploy() {
  const res = await api.post(`/api/projects/web/pipelines/${seed().pipelines.redeploy}/runs`, { data: {} });
  expect(res.ok(), await res.text()).toBe(true);
  return approveAndWait((await res.json()).id);
}

test.beforeAll(async ({ playwright }) => {
  api = await client(playwright, 'admin');
  relmgr = await client(playwright, 'relmgr');
  first = await deploy();
  live = await deploy();
});

test.afterAll(async () => {
  await api.dispose();
  await relmgr.dispose();
});

const production = () => `/p/web/environments/${seed().environments.production}`;
const currentRow = (page) =>
  page.getByRole('region', { name: 'Current version by pipeline' }).getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'redeploy', exact: true }) });

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('Roll back confirms the two versions and redeploys the one before the live build', async ({ page }) => {
    await page.goto(production());
    await expect(currentRow(page).getByRole('link', { name: live.buildNumber, exact: true })).toBeVisible();
    await currentRow(page).getByRole('button', { name: 'Roll back redeploy in production' }).click();
    const dialog = page.getByRole('dialog', { name: 'Roll back redeploy in production?' });
    await expect(dialog).toContainText(live.buildNumber);
    await expect(dialog).toContainText(first.buildNumber);
    await shot(page, 'rollback-confirm');
    await dialog.getByRole('button', { name: 'Roll back', exact: true }).click();

    // The new run is a redeploy of the build before the live one, waiting for production's approval.
    await expect(page).toHaveURL(/\/runs\/\d+$/);
    await expect(page.getByRole('link', { name: `Redeploy of ${first.buildNumber}` })).toBeVisible();
    const id = Number(new URL(page.url()).pathname.split('/').at(-1));
    const audit = await (await api.get('/api/audit?action=environment.rollback')).json();
    const row = audit.items.find((e) => e.data.runId === id);
    expect(row, 'an environment.rollback audit row').toBeTruthy();
    expect(row.targetType).toBe('environment');
    expect(row.data).toMatchObject({ environment: 'production', pipeline: 'redeploy', fromRunId: live.id, toRunId: first.id });

    // Once it deploys, it is the live version, and the page says it is a redeploy.
    const done = await approveAndWait(id);
    await page.goto(production());
    await expect(currentRow(page).getByRole('link', { name: done.buildNumber, exact: true })).toBeVisible();
    await expect(currentRow(page)).toContainText(`Redeploy of ${first.buildNumber}`);
    await shot(page, 'environment-after-rollback');
  });

  test('a row of the timeline offers Roll back to this, not on the live version', async ({ page }) => {
    await page.goto(production());
    const board = page.getByRole('region', { name: 'Deployments', exact: true });
    // live was replaced by the redeploy of first, so live is now a rollback target, first is not.
    await expect(board.getByRole('button', { name: `Roll back production to ${live.buildNumber}` })).toBeVisible();
    await expect(board.getByRole('button', { name: `Roll back production to ${first.buildNumber}` })).toHaveCount(0);
    await board.getByRole('button', { name: `Roll back production to ${live.buildNumber}` }).click();
    const dialog = page.getByRole('dialog', { name: 'Roll back redeploy in production?' });
    await expect(dialog).toContainText(live.buildNumber);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });
});

test.describe('as viewer', () => {
  test.use({ storageState: as('viewer') });

  test('a Viewer is offered no Roll back', async ({ page }) => {
    await page.goto(production());
    await expect(page.getByRole('region', { name: 'Current version by pipeline' })).toBeVisible();
    await expect(page.getByRole('button', { name: /^Roll back/ })).toHaveCount(0);
  });
});
