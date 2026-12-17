// SPDX-License-Identifier: Apache-2.0
import { test, expect, as, shot } from '../setup.mjs';

// The connection's token is made up, so the git host refuses the branch check that follows a pick.
test.use({ storageState: as('admin'), allowCalls: ['422 /api/projects/Mixed-Case/pipeline-checks'] });

test('repositories fold into project folders that expand and collapse', async ({ page, request }) => {
  const web = await (await request.get('/api/connections?project=web', { headers: { 'X-Requested-With': 'minzo' } })).json();
  const url = web.items.find((c) => c.name === 'web-git').url;
  const made = await request.post('/api/connections', { headers: { 'X-Requested-With': 'minzo' }, data: { project: 'Mixed-Case', name: 'tree-gh', kind: 'github', url, auth: { token: 'x' } } });
  const { id } = await made.json();
  try {
    await page.route(`**/api/connections/${id}/repositories**`, (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ listable: true, nextCursor: null, items: ['OD-IBE/ReportService', 'OD-IBE/CMS-MERN', 'SL-IBE/RosterService', 'LG-Internal/status', 'solo'].map((path) => ({ path, defaultBranch: 'master', description: '' })) }),
      }),
    );
    await page.goto(`/p/Mixed-Case/pipelines/new?step=select&connection=tree-gh`);
    const repos = page.getByRole('list', { name: 'Repositories' });
    await expect(repos.getByRole('button', { name: 'solo' })).toBeVisible();
    const od = repos.getByRole('button', { name: /^OD-IBE [0-9]/ });
    await expect(od).toHaveAttribute('aria-expanded', 'false');
    await expect(page.getByRole('button', { name: 'OD-IBE/CMS-MERN' })).toHaveCount(0);
    await od.click();
    await expect(od).toHaveAttribute('aria-expanded', 'true');
    await expect(page.getByRole('button', { name: 'OD-IBE/CMS-MERN' })).toBeVisible();
    await page.getByRole('button', { name: 'Expand all' }).click();
    await expect(page.getByRole('button', { name: 'SL-IBE/RosterService' })).toBeVisible();
    await shot(page, 'wizard-tree');
    await page.getByRole('button', { name: 'Collapse all' }).click();
    await expect(page.getByRole('button', { name: 'SL-IBE/RosterService' })).toHaveCount(0);
    await od.click();
    await page.getByRole('button', { name: 'OD-IBE/CMS-MERN' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Configure your pipeline' })).toBeVisible();
    await expect(page).toHaveURL(/repo=OD-IBE%2FCMS-MERN&branch=master/);
  } finally {
    await request.delete(`/api/connections/${id}`, { headers: { 'X-Requested-With': 'minzo' } });
  }
});
