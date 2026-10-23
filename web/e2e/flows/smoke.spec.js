// SPDX-License-Identifier: Apache-2.0
//
// R44: as a global Admin, every navigation screen (docs/web-ui.md section 1) opens on project web
// with its heading and no error panel, at desktop and phone sizes. AE6: the same Admin is a Viewer
// in platform, so a platform run offers no action, while the global admin screens keep theirs.
import { test, expect, as, seed, shot } from '../setup.mjs';

const SCREENS = [
  ['Dashboard', '/p/web'],
  ['Pipelines', '/p/web/pipelines'],
  ['Approvals', '/approvals'],
  ['Environments', '/p/web/environments'],
  ['Pools and agents', '/agents'],
  ['Registration tokens', '/admin/regtokens'],
  ['Connections', '/p/web/connections'],
  ['Library', '/p/web/library'],
  ['Tasks', '/tasks'],
  ['Users and roles', '/admin/users'],
  ['Audit log', '/admin/audit'],
];

test.use({ storageState: as('admin') });

test('admin opens every navigation screen at both sizes', async ({ page }) => {
  for (const [title, path] of SCREENS) {
    await page.goto(path);
    for (const size of [{ width: 1280, height: 800 }, { width: 360, height: 740 }]) {
      await page.setViewportSize(size);
      await expect(page.getByRole('heading', { level: 1, name: title, exact: true })).toBeVisible();
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      await expect(page.getByRole('alert')).toHaveCount(0);
    }
    await page.setViewportSize({ width: 1280, height: 800 });
    await shot(page, title.toLowerCase().replaceAll(' ', '-'));
  }
});

test('AE6: a platform run offers the Admin no action, the admin screens still do', async ({ page }) => {
  const run = seed().runs['platform-app'];
  await page.goto(`/runs/${run.id}`);
  await expect(page.getByRole('heading', { level: 1, name: run.buildNumber })).toBeVisible();
  // The pipeline's name shows once the pipeline list loaded, which Run new also waits for.
  await expect(page.getByRole('link', { name: 'platform-app', exact: true })).toBeVisible();
  for (const name of ['Cancel', 'Redeploy', 'Run new']) await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);

  await page.goto('/admin/users');
  for (const name of ['New user', 'New project', 'Edit admin', 'Reset password of relmgr']) {
    await expect(page.getByRole('button', { name, exact: true })).toBeVisible();
  }
});
