// SPDX-License-Identifier: Apache-2.0
//
// The agent dialog's Info and Jobs tabs, the agent's own Update in its dialog and in the list, and
// the Jobs tab of a pool.
import { test, expect, as } from '../setup.mjs';

test.use({ storageState: as('admin') });

const job = (n, extra = {}) => ({
  dispatchId: n, runId: 40 + n, buildNumber: `20261102.${n}`, pipeline: 'deploy-ok', project: 'web', job: `Compile${n}`, instance: '', hook: 'job',
  status: 'finished', result: 'Succeeded', queuedAt: '2026-11-02T09:00:00Z', claimedAt: '2026-11-02T09:00:00Z', startedAt: '2026-11-02T09:00:01Z',
  finishedAt: '2026-11-02T09:00:31Z', agentId: 1, agent: 'spare-01', ...extra,
});

async function jobsApi(page, pattern) {
  await page.route(pattern, (route) => {
    const cursor = new URL(route.request().url()).searchParams.get('cursor');
    const body = cursor
      ? { items: [job(1)], nextCursor: null }
      : { items: [job(3, { claimedAt: '2026-11-02T09:00:30Z', queuedAt: '2026-11-02T09:00:00Z' }), job(2)], nextCursor: 'MQ' };
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
  });
}

test('the agent dialog has Info and Jobs; Jobs lists the agent\'s jobs newest first with Load more', async ({ page }) => {
  await jobsApi(page, '**/api/agents/*/jobs*');
  await page.goto('/agents');
  await page.getByRole('row').filter({ hasText: 'spare-01' }).getByRole('button', { name: 'spare-01', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'spare-01' });
  await expect(dialog.getByRole('button', { name: 'Info', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog.getByText('System capabilities')).toBeVisible();
  await expect(dialog.getByTestId('agent-version')).toContainText('Version');

  await dialog.getByRole('button', { name: 'Jobs', exact: true }).click();
  const table = dialog.getByRole('region', { name: 'Jobs' });
  await expect(table.getByRole('columnheader')).toHaveText(['Status', 'Job', 'Project', 'Queued', 'Waited', 'Duration']);
  const rows = table.getByRole('row');
  await expect(rows).toHaveCount(3); // header and two jobs
  await expect(rows.nth(1)).toContainText('Compile3');
  await expect(rows.nth(1)).toContainText('#20261102.3 • deploy-ok');
  await expect(rows.nth(1)).toContainText('30 s'); // waited, claimed minus queued
  await expect(rows.nth(2)).toContainText('<1s');
  await expect(rows.nth(1).getByRole('link', { name: 'Compile3' })).toHaveAttribute('href', '/runs/43#step=1&dispatch=3');

  await dialog.getByRole('button', { name: 'Load more' }).click();
  await expect(rows).toHaveCount(4);
  await expect(dialog.getByRole('button', { name: 'Load more' })).toHaveCount(0);
});

test('Update agent in the dialog and the Update button in the list ask for the agent\'s update', async ({ page }) => {
  const posts = [];
  await page.route('**/api/agents?*', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    for (const a of body.items) Object.assign(a, { updateAvailable: true, updateStatus: 'done', updateError: '' }); // updated before, and a newer version is there
    await route.fulfill({ response: res, body: JSON.stringify(body) });
  });
  await page.route('**/api/agents/*/update', (route) => {
    posts.push(route.request().url());
    return route.fulfill({ status: 202, body: '' });
  });
  await page.goto('/agents');
  const row = page.getByRole('row').filter({ hasText: 'spare-01' });
  await row.getByRole('button', { name: 'Update spare-01' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Update requested for spare-01' })).toBeVisible();
  expect(posts).toHaveLength(1);

  await row.getByRole('button', { name: 'spare-01', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'spare-01' });
  await dialog.getByRole('button', { name: 'Update agent' }).click();
  const confirm = page.getByRole('dialog', { name: 'Update agent spare-01?' });
  await confirm.getByRole('button', { name: 'Update agent' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Update requested for spare-01' })).toBeVisible();
  expect(posts).toHaveLength(2);
});

test('an update changes state on screen without a reload', async ({ page }) => {
  let updateStatus = '';
  await page.route('**/api/agents?*', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    const done = updateStatus === 'done';
    for (const a of body.items) if (a.name === 'spare-01') Object.assign(a, { status: 'idle', updateStatus, updateAvailable: !done, updateError: '' });
    await route.fulfill({ response: res, body: JSON.stringify(body) });
  });
  await page.route('**/api/agents/*/update', (route) => {
    updateStatus = 'pending';
    return route.fulfill({ status: 202, body: '' });
  });
  await page.goto('/agents');
  const row = page.getByRole('row').filter({ hasText: 'spare-01' });
  await row.getByRole('button', { name: 'Update spare-01' }).click();
  await expect(row).toContainText('Pending');
  await expect(row.getByRole('button', { name: 'Update spare-01' })).toHaveCount(0);
  updateStatus = 'updating';
  await expect(row).toContainText('Updating'); // within the 5 s of an expect, so the fast poll ran
  updateStatus = 'done';
  await expect(row).toContainText('Current');
});

test('a pool opens a dialog with Info and a Jobs tab that adds the Agent column', async ({ page }) => {
  await jobsApi(page, '**/api/pools/*/jobs*');
  await page.goto('/pools');
  await page.getByRole('button', { name: 'spare', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'spare' });
  await dialog.getByRole('button', { name: 'Jobs', exact: true }).click();
  const table = dialog.getByRole('region', { name: 'Jobs' });
  await expect(table.getByRole('columnheader')).toHaveText(['Status', 'Job', 'Project', 'Queued', 'Waited', 'Duration', 'Agent']);
  await expect(table.getByRole('row').nth(1)).toContainText('spare-01');
});
