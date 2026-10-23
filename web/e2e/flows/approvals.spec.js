// SPDX-License-Identifier: Apache-2.0
//
// F1 / AE1: an approver releases a waiting production stage from the Dashboard on a phone, and
// decides from the Approvals inbox; the requester is told why they cannot approve their own run.
import { test, expect, as, seed, shot } from '../setup.mjs';

const cardOf = (page, list, key) => {
  const r = seed().runs[key];
  return list.getByRole('listitem').filter({ has: page.getByRole('link', { name: `${key} ${r.buildNumber}`, exact: true }) });
};

// station is a stage of the run page's track: the innermost list item holding its heading.
const station = (page, name) => page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name }) }).last();

test.describe('as dev.a, the requester', () => {
  test.use({ storageState: as('dev.a') });

  test('the inbox says "You requested this run" and offers no decision', async ({ page }) => {
    await page.goto('/approvals');
    const card = cardOf(page, page.getByRole('list', { name: 'Pending approvals' }), 'inbox');
    await expect(card).toContainText('You requested this run.');
    await expect(card).toContainText('Requested by you');
    await expect(card.getByRole('button')).toHaveCount(0);
  });
});

test.describe('as relmgr, an approver', () => {
  test.use({ storageState: as('relmgr') });

  test('approves dash-approve from the Dashboard panel at 360 x 740', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 });
    await page.goto('/p/web');
    const panel = page.getByRole('region', { name: /^Pending approvals/ });
    const row = cardOf(page, panel, 'dash-approve');
    await expect(row.getByRole('button', { name: 'Approve & Release' })).toBeVisible();
    await shot(page, 'dashboard-approval');

    // The answer is held back a second, so a second click lands while the call runs.
    let decisions = 0;
    await page.route('**/api/approvals/*/approve', async (route) => {
      decisions++;
      await new Promise((r) => setTimeout(r, 1000));
      await route.continue();
    });
    await row.getByRole('button', { name: 'Approve & Release' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve & Release' });
    await dialog.getByLabel(/^Comment/).fill('Released from my phone');
    const submit = dialog.getByRole('button', { name: 'Approve & Release' });
    await submit.click();
    await expect(submit).toBeDisabled();
    await submit.click({ force: true });
    await expect(dialog).toBeHidden();
    await expect(row).toHaveCount(0);
    expect(decisions).toBe(1);

    await page.goto(`/runs/${seed().runs['dash-approve'].id}`);
    await expect(station(page, 'Deploy_production')).toContainText(/Running|Succeeded/, { timeout: 30_000 });
  });

  test('approves inbox from the Approvals inbox, and Decided shows it', async ({ page }) => {
    await page.goto('/approvals');
    const pending = page.getByRole('list', { name: 'Pending approvals' });
    const card = cardOf(page, pending, 'inbox');
    await expect(card.getByRole('button', { name: 'Approve & Release' })).toBeVisible();
    await shot(page, 'approvals');

    await card.getByRole('button', { name: 'Approve & Release' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approve & Release' });
    await dialog.getByLabel(/^Comment/).fill('Change ticket checked');
    await dialog.getByRole('button', { name: 'Approve & Release' }).click();
    await expect(dialog).toBeHidden();
    await expect(card).toHaveCount(0);

    await page.getByRole('button', { name: 'Decided' }).click();
    // Decided lists the newest request first (KTD16, GET /api/approvals), not the newest decision,
    // and inbox's request is the oldest seeded one.
    const decided = cardOf(page, page.getByRole('list', { name: 'Decided approvals' }), 'inbox');
    await expect(decided).toContainText('Approved');
    await expect(decided).toContainText('1 of 1 approvals');
  });
});
