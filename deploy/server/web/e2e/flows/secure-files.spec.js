// SPDX-License-Identifier: Apache-2.0
//
// Secure files (ADR 0076): the upload dialog takes a file by drop or by Browse, the name opens the
// file's page, and its tabs rename it, keep properties, replace the content, limit the pipelines
// and add the checks a file can have.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const toast = (page, text) => expect(page.getByRole('status').filter({ hasText: text })).toBeVisible();

async function openUpload(page) {
  await page.goto('/p/web/library?tab=files');
  await page.getByRole('button', { name: 'Upload file' }).click();
  return page.getByRole('dialog', { name: 'Upload file' });
}

test('a file is uploaded by drop, and OK waits for a file that fits', async ({ page }) => {
  const dialog = await openUpload(page);
  await expect(dialog.getByText('Drag and drop a file here or click Browse to select a file.')).toBeVisible();
  const ok = dialog.getByRole('button', { name: 'OK' });
  await expect(ok).toBeDisabled();

  const drop = async (name, size) => {
    const data = await page.evaluateHandle(
      ([n, s]) => {
        const dt = new DataTransfer();
        dt.items.add(new File([new Uint8Array(s)], n));
        return dt;
      },
      [name, size],
    );
    await dialog.getByText('Drag and drop a file here').dispatchEvent('drop', { dataTransfer: data });
  };
  await drop('too-big.bin', 1024 * 1024 + 1);
  await expect(dialog).toContainText('more than 1 MiB');
  await expect(ok).toBeDisabled();
  await drop('dropped.pem', 12);
  await expect(dialog).toContainText('dropped.pem, 12 B');
  await shot(page, 'secure-file-upload');
  await ok.click();
  await toast(page, 'File uploaded');
  await expect(page.getByRole('link', { name: 'dropped.pem' })).toBeVisible();
});

test('the file page renames, keeps properties, replaces, limits pipelines and adds checks', async ({ page }) => {
  const dialog = await openUpload(page);
  await dialog.locator('input[type=file]').setInputFiles({ name: 'signing.pfx', mimeType: 'application/octet-stream', buffer: Buffer.from('one') });
  await dialog.getByRole('button', { name: 'OK' }).click();
  await toast(page, 'File uploaded');

  await page.getByRole('button', { name: 'More actions for signing.pfx' }).click();
  await page.getByRole('menuitem', { name: 'Edit' }).click();
  await expect(page).toHaveURL(/\/p\/web\/library\/files\/\d+$/);
  await expect(page.getByRole('heading', { name: 'signing.pfx' })).toBeVisible();

  await page.getByLabel(/^Name/).fill('release.pfx');
  await expect(page.getByText('Pipelines that name the old name stop finding the file.')).toBeVisible();
  await page.getByRole('button', { name: '+ Add' }).click();
  await page.getByLabel('Name of property 1').fill('owner');
  await page.getByLabel('Value of property 1').fill('ops');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await toast(page, 'Secure file saved');
  await expect(page.getByRole('heading', { name: 'release.pfx' })).toBeVisible();

  await page.getByRole('button', { name: 'Replace file' }).click();
  const replace = page.getByRole('dialog', { name: 'Replace release.pfx' });
  await replace.locator('input[type=file]').setInputFiles({ name: 'new.pfx', mimeType: 'application/octet-stream', buffer: Buffer.from('second') });
  await replace.getByRole('button', { name: 'Replace file' }).click();
  await toast(page, 'release.pfx replaced');
  await expect(page.getByText('6 B')).toBeVisible();
  await shot(page, 'secure-file');

  await page.getByRole('button', { name: 'Pipeline permissions' }).click();
  // The box follows what the server stored, so it turns off once the save is in.
  await page.getByRole('checkbox', { name: /Open access/ }).click();
  await toast(page, 'Pipeline permissions saved');
  await expect(page.getByRole('checkbox', { name: /Open access/ })).not.toBeChecked();
  await expect(page.getByText(/No permitted pipelines/)).toBeVisible();
  const box = page.getByRole('combobox', { name: 'Permit a pipeline' });
  await box.fill('broken');
  await page.getByRole('option', { name: /broken/ }).first().click();
  await toast(page, 'Pipeline permissions saved');
  await expect(page.getByRole('region', { name: 'Permitted pipelines' })).toContainText('broken');
  await shot(page, 'secure-file-pipelines');

  await page.getByRole('button', { name: 'Approvals and checks' }).click();
  await expect(page.getByText(/Add your first check/)).toBeVisible();
  await page.getByRole('button', { name: 'Add new check' }).click();
  await expect(page.getByRole('menuitem')).toHaveText(['Branch control', 'Approval']);
  await page.getByRole('menuitem', { name: 'Branch control' }).click();
  const check = page.getByRole('dialog', { name: 'Branch control check of release.pfx' });
  await check.getByLabel(/^Allowed branches/).fill('main');
  await check.getByRole('button', { name: 'Save check' }).click();
  await toast(page, 'Branch control check saved');
  await page.getByRole('button', { name: 'Add new check' }).click();
  await expect(page.getByRole('menuitem')).toHaveText(['Approval']);
  await page.keyboard.press('Escape');
  await shot(page, 'secure-file-checks');

  // The back arrow returns to the Secure files tab.
  await page.getByRole('link', { name: 'Back to secure files' }).click();
  await expect(page.getByRole('link', { name: 'release.pfx' })).toBeVisible();
  expect(seed().pipelines.broken).toBeTruthy();
});
