// SPDX-License-Identifier: Apache-2.0
//
// Approvals are decided on the run page (plan R81-R86). AE23: the Dashboard counts and lists what
// waits for relmgr. AE21: the banner words what relmgr can review and what dev.a, the requester,
// can only wait for. F6: relmgr approves inbox from the Review panel with a comment. AE22: dev.a
// rejects dash-approve after relmgr approved it in another window, and the panel keeps the
// server's message. The seed's two pending approvals are both in project web: its only approval
// check is production's there, and only U9 edits the seed (KTD11).
import { test, expect, as, seed, shot } from '../setup.mjs';

const run = (key) => seed().runs[key];
const card = (page, name) => page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name }) }).last();
const banner = (page) => page.getByText(/approvals? (needs?|before)/);

test.describe('as relmgr, an approver', () => {
  test.use({ storageState: as('relmgr') });

  test('AE23: a bookmark to /approvals opens the Dashboard, which counts and links both approvals', async ({ page }) => {
    await page.goto('/approvals');
    // The Dashboard shows one section at a time, so the bookmark opens the tab it came for.
    await expect(page).toHaveURL(/\/p\/web\?tab=reviews$/);
    await expect(page.getByRole('link', { name: /^Dashboard\s*,\s*2 approvals waiting for your review$/ })).toBeVisible();
    const strip = page.getByRole('group', { name: 'Dashboard sections' });
    await expect(strip.getByRole('button', { name: /^Waiting for your review\s*,\s*2 waiting$/ })).toHaveAttribute('aria-pressed', 'true');
    const panel = page.getByRole('region', { name: /^Waiting for your review/ });
    // The card keeps its heading and its count for a screen reader; the tab is the visible one.
    await expect(panel.getByRole('heading')).toHaveText('Waiting for your review2');
    for (const key of ['inbox', 'dash-approve']) {
      await expect(panel.getByRole('link', { name: `${key} ${run(key).buildNumber}`, exact: true })).toHaveAttribute('href', `/runs/${run(key).id}`);
    }
    // The delivery path above the strip carries the same approvals, one per environment, with
    // both ways on as links: the decision itself is made on the run page (R85), never here.
    const production = page
      .getByRole('list', { name: 'Environments in promotion order' })
      .getByRole('listitem')
      .filter({ has: page.getByRole('heading', { level: 3, name: 'production' }) });
    await expect(production).toContainText('Waiting for approval');
    await expect(production).toContainText('waits for your decision at stage Deploy_production');
    for (const key of ['inbox', 'dash-approve']) {
      await expect(production.getByRole('link', { name: `Approve ${key} ${run(key).buildNumber} on its run page` })).toHaveAttribute('href', `/runs/${run(key).id}`);
    }
    await expect(production.getByRole('link', { name: 'Review the production environment' }).first()).toHaveAttribute('href', /^\/p\/web\/environments\/\d+$/);
    await shot(page, 'dashboard-review');
  });
});

test.describe('as dev.a, the requester of inbox', () => {
  test.use({ storageState: as('dev.a') });

  test('AE21: on its own run the banner only waits, with no Review', async ({ page }) => {
    await page.goto(`/runs/${run('inbox').id}`);
    await expect(banner(page)).toHaveText('Waiting for 1 approval before production');
    await expect(page.getByRole('button', { name: 'Review', exact: true })).toHaveCount(0);
  });
});

test.describe('as relmgr, deciding on the run page', () => {
  test.use({ storageState: as('relmgr') });

  test('AE21, F6: the banner offers Review, and the panel approves with a comment', async ({ page }) => {
    await page.goto(`/runs/${run('inbox').id}`);
    await expect(banner(page)).toHaveText('1 approval needs your review before this run can continue to production');
    // R86: the held stage shows Waiting and its checks in progress.
    const production = card(page, 'Deploy_production');
    await expect(production).toContainText('Waiting');
    await expect(production).toContainText('1 check in progress');
    await expect(production).toContainText('0 of 1 approved');

    await page.getByRole('button', { name: 'Review', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Waiting for review' });
    const item = dialog.getByRole('article', { name: 'Approval for production' });
    await expect(item).toContainText('Waiting for approval, 0 of 1');
    await expect(item.getByRole('link', { name: 'production' })).toHaveAttribute('href', `/p/web/environments/${seed().environments.production}`);
    await item.getByLabel(/^Comment/).fill('Change ticket checked');
    await shot(page, 'run-review');

    await item.getByRole('button', { name: 'Approve' }).click();
    await expect(page.getByRole('status').filter({ hasText: `Approved ${run('inbox').buildNumber} for production` })).toBeVisible();
    await expect(item).toHaveCount(0);
    const decided = dialog.getByRole('list', { name: 'Decided approvals' }).getByRole('listitem');
    await expect(decided).toContainText('Approved, production');
    await expect(decided).toContainText('Approved by relmgr');
    await expect(decided).toContainText('Change ticket checked');
    await dialog.getByRole('button', { name: 'Close' }).first().click();
    await expect(banner(page)).toHaveCount(0);
    await expect(production).toContainText(/jobs? completed/, { timeout: 30_000 });
  });
});

test.describe('as dev.a, an approver of dash-approve', () => {
  test.use({ storageState: as('dev.a'), allowCalls: ['409 /api/approvals/'] });

  test('AE22: rejecting an approval another approver just approved keeps the panel open with the server message', async ({ page, browser }) => {
    const id = run('dash-approve').id;
    await page.goto(`/runs/${id}`);
    await expect(banner(page)).toHaveText('1 approval needs your review before this run can continue to production');
    await page.getByRole('button', { name: 'Review', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Waiting for review' });
    const item = dialog.getByRole('article', { name: 'Approval for production' });
    await item.getByLabel(/^Comment/).fill('Not this one');

    // Hold this page's approvals poll, so it still shows the approval as pending when relmgr decides.
    let release;
    const held = new Promise((r) => (release = r));
    await page.route('**/api/approvals?runId=*', async (route) => {
      await held;
      await route.continue();
    });
    const other = await browser.newContext({ storageState: as('relmgr') });
    const relmgr = await other.newPage();
    await relmgr.goto(`/runs/${id}`);
    await relmgr.getByRole('button', { name: 'Review', exact: true }).click();
    await relmgr.getByRole('button', { name: 'Approve' }).click();
    await expect(relmgr.getByRole('status').filter({ hasText: 'Approved' })).toBeVisible();
    await other.close();

    await item.getByRole('button', { name: 'Reject' }).click();
    release();
    await expect(dialog.getByRole('alert')).toContainText(/Approval \d+ is approved/);
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('list', { name: 'Decided approvals' })).toContainText('Approved by relmgr');
    await expect(banner(page)).toHaveCount(0);
  });
});
