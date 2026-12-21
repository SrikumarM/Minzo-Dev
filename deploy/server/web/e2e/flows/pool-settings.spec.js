// SPDX-License-Identifier: Apache-2.0
//
// Pool settings (ADR 0074): the row menu's Settings changes what the pool's agents may run, and the
// pool's Info says so. The flow makes its own pool.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('the settings of a pool allow normal jobs on agents of an environment', async ({ page, playwright }) => {
  const { sessions, sessionCookie } = seed();
  const admin = await playwright.request.newContext({
    baseURL: 'http://localhost:8080',
    extraHTTPHeaders: { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` },
  });
  const name = `e2e-settings-${Math.random().toString(36).slice(2, 8)}`;
  expect((await admin.post('/api/pools', { data: { name } })).ok()).toBe(true);
  await admin.dispose();

  await page.goto('/pools');
  const info = async (text) => {
    await page.getByRole('button', { name, exact: true }).click();
    const dialog = page.getByRole('dialog', { name });
    await expect(dialog).toContainText(text);
    await dialog.getByRole('button', { name: 'Close' }).first().click();
    await expect(dialog).toHaveCount(0);
  };
  await info('run only the jobs of stages that deploy to it');

  await page.getByRole('button', { name: `More actions for pool ${name}` }).click();
  await page.getByRole('menuitem', { name: 'Settings' }).click();
  const dialog = page.getByRole('dialog', { name: `Settings of pool ${name}` });
  const allow = dialog.getByRole('checkbox', { name: 'Allow normal jobs on agents that belong to an environment' });
  await expect(allow).not.toBeChecked();
  await allow.check();
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText(`Settings of pool ${name} saved`)).toBeVisible();
  await info('also run normal jobs');
});
