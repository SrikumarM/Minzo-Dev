// SPDX-License-Identifier: Apache-2.0
//
// Retention (design 4): Retain from the run's menu pins the run and the banner names the pin; the
// leases dialog lists every lease with the pruning sentence, releases the caller's own pin and
// retains again with a note; the menu then offers Release my pin. A viewer cannot retain.
import { test, expect, as, seed, shot } from '../setup.mjs';

const menu = (page) => page.getByRole('button', { name: 'More actions for this run' });

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('retain, banner, leases dialog, release, retain with a note, release my pin', async ({ page }) => {
    await page.goto(`/runs/${seed().runs.params.id}`);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();

    await menu(page).click();
    await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible();
    await page.getByRole('menuitem', { name: 'Retain' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Run retained' })).toBeVisible();
    const banner = page.getByText(/^Retained by Admin/);
    await expect(banner).toBeVisible();
    await shot(page, 'run-retained');

    // the dialog lists every lease with its reason, and Release on the caller's own pin
    await page.getByRole('button', { name: 'View retention leases' }).click();
    const dialog = page.getByRole('dialog', { name: 'Retention leases' });
    const leases = dialog.getByRole('list', { name: 'Retention leases' });
    const pin = leases.getByRole('listitem').filter({ hasText: 'Retained by Admin' });
    await expect(pin).toContainText('Pin, by Admin');
    await expect(dialog).toContainText(/Artifacts are pruned \d+ days after a run unless a lease holds it\./);
    await expect(dialog.getByRole('button', { name: 'Retain', exact: true })).toHaveCount(0);
    await shot(page, 'run-leases');

    await pin.getByRole('button', { name: 'Release' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Pin released' })).toBeVisible();
    await expect(pin).toHaveCount(0);

    // with the pin gone the dialog offers Retain, with a note
    await dialog.getByLabel('Note').fill('Kept for the audit');
    await dialog.getByRole('button', { name: 'Retain', exact: true }).click();
    await expect(pin).toContainText('Kept for the audit');
    await dialog.getByRole('button', { name: 'Close' }).click();

    // the menu now releases the caller's own pin
    await menu(page).click();
    await expect(page.getByRole('menuitem', { name: 'Retain', exact: true })).toHaveCount(0);
    await page.getByRole('menuitem', { name: 'Release my pin' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Pin released' }).last()).toBeVisible();
    await expect(banner).toHaveCount(0);
    await menu(page).click();
    await expect(page.getByRole('menuitem', { name: 'Retain', exact: true })).toBeVisible();
  });
});

test.describe('as a viewer', () => {
  test.use({ storageState: as('viewer') });

  test('a viewer cannot retain', async ({ page }) => {
    await page.goto(`/runs/${seed().runs.params.id}`);
    await menu(page).click();
    await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible();
    await expect(page.getByRole('menuitem', { name: 'Retain' })).toHaveCount(0);
  });
});
