// SPDX-License-Identifier: Apache-2.0
//
// Connections and Library (U14): a connection is created from a side sheet and appears in the
// list, a stored connection's secrets read Set with Replace and never reach the page, and both
// Library tabs list what the project shares.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('a connection is created from a sheet and appears in the list', async ({ page }) => {
  await page.goto('/p/web/connections');
  await page.getByRole('button', { name: 'New connection' }).click();
  const sheet = page.getByRole('dialog', { name: 'New connection' });
  await sheet.getByLabel('Kind').selectOption('registry');
  await sheet.getByLabel('Name', { exact: true }).fill('e2e-registry');
  await sheet.getByLabel(/^URL/).fill('https://registry.example.internal');
  await sheet.getByLabel('Username').fill('robot');
  await sheet.getByLabel('Password').fill('e2e-registry-password');
  await sheet.getByRole('button', { name: 'Create connection' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Connection e2e-registry created' })).toBeVisible();
  const row = page.getByRole('row').filter({ hasText: 'e2e-registry' });
  await expect(row).toContainText('https://registry.example.internal');
  await expect(row).toContainText('registry');
  expect(await page.content()).not.toContain('e2e-registry-password');
  await shot(page, 'connections');
});

test("a connection's secrets read Set with Replace, and the page never holds them", async ({ page }) => {
  await page.goto('/p/web/connections');
  await page.getByRole('button', { name: 'Edit web-git' }).click();
  const sheet = page.getByRole('dialog', { name: 'Edit web-git' });
  for (const name of ['Replace webhook secret', 'Replace credentials']) {
    // The stored value's place reads "Set" beside its Replace button.
    await expect(sheet.getByRole('button', { name }).locator('..')).toHaveText('SetReplace');
  }
  expect(await page.content()).not.toContain(seed().webhookSecret);
  await shot(page, 'connection-edit');
  await sheet.getByRole('button', { name: 'Cancel' }).click();
});

test('Library lists the variable groups and secure files of the project', async ({ page }) => {
  await page.goto('/p/web/library');
  const variables = { REGION: { value: 'eu-west', isSecret: false }, API_KEY: { value: 'e2e-group-secret', isSecret: true } };
  const status = await page.evaluate(
    async (body) =>
      (await fetch('/api/variable-groups', { method: 'POST', headers: { 'X-Requested-With': 'ci', 'Content-Type': 'application/json' }, body: JSON.stringify(body) })).status,
    { project: 'web', name: 'e2e-shared', variables },
  );
  expect(status).toBe(201);
  await page.reload();
  const group = page.getByRole('region', { name: 'e2e-shared' });
  await expect(group.getByRole('row').filter({ hasText: 'REGION' })).toContainText('eu-west');
  await expect(group.getByRole('row').filter({ hasText: 'API_KEY' })).toContainText('Secret');
  expect(await page.content()).not.toContain('e2e-group-secret');
  await expect(page.getByRole('button', { name: 'New variable group' })).toBeVisible();
  await shot(page, 'library-groups');

  await page.getByRole('button', { name: 'Secure files' }).click();
  await expect(page.getByRole('button', { name: 'Upload file' })).toBeVisible();
  await shot(page, 'library-files');
});
