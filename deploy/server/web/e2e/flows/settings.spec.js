// SPDX-License-Identifier: Apache-2.0
//
// Connections and Library (U14): a connection is created from a dialog and appears in the
// list, a stored connection's secrets read Set with Replace and never reach the page, and both
// Library tabs list what the project shares.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('a connection is created from a dialog and appears in the list', async ({ page }) => {
  await page.goto('/p/web/connections');
  await page.getByRole('button', { name: 'New connection' }).click();
  const dialog = page.getByRole('dialog', { name: 'New connection' });
  await dialog.getByLabel('Kind').selectOption('registry');
  await dialog.getByLabel('Name', { exact: true }).fill('e2e-registry');
  await dialog.getByLabel(/^URL/).fill('https://registry.example.internal');
  await dialog.getByLabel('Username').fill('robot');
  await dialog.getByRole('textbox', { name: 'Password' }).fill('e2e-registry-password');
  await dialog.getByRole('button', { name: 'Create connection' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Connection e2e-registry created' })).toBeVisible();
  const row = page.getByRole('row').filter({ hasText: 'e2e-registry' });
  await expect(row).toContainText('https://registry.example.internal');
  await expect(row).toContainText('registry');
  expect(await page.content()).not.toContain('e2e-registry-password');
  await shot(page, 'connections');
});

test.describe('the test call', () => {
  // the stubbed host refusal is a 502 the page logs
  test.use({ allowCalls: ['502 /api/connections/test'] });
  test('Test connection appears for a git kind once credentials are typed, and shows the host answer', async ({ page }) => {
    let calls = 0;
    await page.route('**/api/connections/test', (route) => {
      calls += 1;
      return calls === 1
        ? route.fulfill({ status: 200, contentType: 'application/json', body: '{"ok":true,"tested":true}' })
        : route.fulfill({ status: 502, contentType: 'application/json', body: '{"error":{"code":"host_unreachable","message":"the host did not accept the url and credentials: 401"}}' });
    });
    await page.goto('/p/web/connections');
    await page.getByRole('button', { name: 'New connection' }).click();
    const dialog = page.getByRole('dialog', { name: 'New connection' });
    await dialog.getByLabel(/^URL/).fill('https://github.example.internal');
    await expect(dialog.getByRole('button', { name: 'Test connection' })).toHaveCount(0);
    await dialog.getByRole('textbox', { name: /^Token/ }).fill('e2e-token');
    await dialog.getByRole('button', { name: 'Test connection' }).click();
    await expect(dialog.getByText('Connected. The host accepted the URL and credentials.')).toBeVisible();
    await dialog.getByRole('textbox', { name: /^Token/ }).fill('e2e-token-2');
    await expect(dialog.getByText('Connected.')).toHaveCount(0);
    await dialog.getByRole('button', { name: 'Test connection' }).click();
    await expect(dialog.getByText(/did not accept the url and credentials/)).toBeVisible();
    await dialog.getByLabel('Kind').selectOption('registry');
    await expect(dialog.getByRole('button', { name: 'Test connection' })).toHaveCount(0);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
  });
});

test('a connection is deleted from its row after a confirmation', async ({ page }) => {
  await page.goto('/p/web/connections');
  await page.getByRole('button', { name: 'New connection' }).click();
  const form = page.getByRole('dialog', { name: 'New connection' });
  await form.getByLabel('Kind').selectOption('registry');
  await form.getByLabel('Name', { exact: true }).fill('e2e-doomed');
  await form.getByLabel(/^URL/).fill('https://doomed.example.internal');
  await form.getByLabel('Username').fill('robot');
  await form.getByRole('textbox', { name: 'Password' }).fill('e2e-doomed-password');
  await form.getByRole('button', { name: 'Create connection' }).click();
  await expect(page.getByRole('row').filter({ hasText: 'e2e-doomed' })).toBeVisible();
  await page.getByRole('button', { name: 'Delete e2e-doomed', exact: true }).click();
  const confirm = page.getByRole('dialog', { name: 'Delete connection e2e-doomed?' });
  await confirm.getByRole('button', { name: 'Delete connection' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Connection e2e-doomed deleted' })).toBeVisible();
  await expect(page.getByRole('row').filter({ hasText: 'e2e-doomed' })).toHaveCount(0);
});

test("a connection's secrets read Set with Replace, and the page never holds them", async ({ page }) => {
  await page.goto('/p/web/connections');
  await page.getByRole('button', { name: 'Edit web-git' }).click();
  const dialog = page.getByRole('dialog', { name: 'Edit web-git' });
  for (const name of ['Replace webhook secret', 'Replace credentials']) {
    // The stored value's place reads "Set" beside its Replace button.
    await expect(dialog.getByRole('button', { name }).locator('..')).toHaveText('SetReplace');
  }
  expect(await page.content()).not.toContain(seed().webhookSecret);
  await shot(page, 'connection-edit');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
});

test('Library lists the variable groups and secure files of the project', async ({ page }) => {
  await page.goto('/p/web/library');
  const variables = { REGION: { value: 'eu-west', isSecret: false }, API_KEY: { value: 'e2e-group-secret', isSecret: true } };
  const status = await page.evaluate(
    async (body) =>
      (await fetch('/api/variable-groups', { method: 'POST', headers: { 'X-Requested-With': 'minzo', 'Content-Type': 'application/json' }, body: JSON.stringify(body) })).status,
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
