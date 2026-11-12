// SPDX-License-Identifier: Apache-2.0
//
// Rerun from the stage cards (design 6): the seeded rerun run failed in its Verify stage (one job
// fails on its first attempt only). The release manager reruns the failed jobs, sees Attempt 2, and
// is asked to approve the production stage that was skipped before; then reruns that last stage, which
// asks for approval again, and the run ends Succeeded. A viewer is offered no rerun.
import { test, expect, as, seed, shot } from '../setup.mjs';

const run = () => seed().runs.rerun;
const card = (page, name) => page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name }) }).last();
const toggle = (page, name) => card(page, name).getByRole('button', { name: `Jobs of ${name}` });

// approve decides the one pending approval of the page as the signed-in release manager.
async function approve(page) {
  await page.getByRole('button', { name: 'Review', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Waiting for review' });
  await dialog.getByRole('article', { name: 'Approval for production' }).getByRole('button', { name: 'Approve' }).click();
  await expect(dialog.getByRole('list', { name: 'Decided approvals' })).toContainText('Approved by relmgr');
  await dialog.getByRole('button', { name: 'Close' }).first().click();
}

test.describe('as relmgr', () => {
  test.use({ storageState: as('relmgr'), allowCalls: ['409 /api/runs/'] });

  test('rerun the failed jobs of a failed stage, then the gated last stage, which asks for approval again', async ({ page }) => {
    test.setTimeout(240_000);
    await page.goto(`/runs/${run().id}`);

    // the failed stage offers its failed jobs and all jobs; a skipped one offers nothing
    const verify = card(page, 'Verify');
    await expect(verify).toContainText('Failed');
    await toggle(page, 'Verify').click();
    await expect(verify.getByRole('button', { name: 'Rerun failed jobs' })).toBeVisible();
    await expect(verify.getByRole('button', { name: 'Rerun all jobs' })).toBeVisible();
    await toggle(page, 'Build').click();
    await expect(card(page, 'Build').getByRole('button', { name: 'Rerun just this stage' })).toBeVisible();
    await card(page, 'Build').getByRole('button', { name: 'More rerun options for Build' }).click();
    await expect(page.getByRole('menuitem', { name: 'Rerun all jobs' })).toBeVisible();
    await page.keyboard.press('Escape');
    await toggle(page, 'Deploy_production').click();
    await expect(card(page, 'Deploy_production')).toContainText('Skipped');
    await expect(card(page, 'Deploy_production').getByRole('button', { name: /rerun/i })).toHaveCount(0);
    await shot(page, 'run-rerun-offers');

    // a refusal of the server is a toast, and the dialog closes
    await page.route('**/stages/Verify/rerun', (route) =>
      route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: { code: 'rerun_in_progress', message: 'another rerun is in progress' } }) }),
    );
    await verify.getByRole('button', { name: 'Rerun failed jobs' }).click();
    let dialog = page.getByRole('dialog', { name: 'Rerun failed jobs?' });
    await expect(dialog).not.toContainText('Approval and lock checks');
    await dialog.getByRole('button', { name: 'Rerun failed jobs' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Another rerun is in progress.' })).toBeVisible();
    await expect(dialog).toHaveCount(0);
    await page.unroute('**/stages/Verify/rerun');

    // the real rerun: attempt 2, the check passes, the skipped production stage now waits for approval
    await verify.getByRole('button', { name: 'Rerun failed jobs' }).click();
    dialog = page.getByRole('dialog', { name: 'Rerun failed jobs?' });
    await dialog.getByRole('button', { name: 'Rerun failed jobs' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Rerunning Verify as attempt 2' })).toBeVisible();
    await expect(page.getByText('Attempt 2', { exact: true })).toBeVisible();
    await expect(verify).toContainText('Attempt 2 of 2');
    const production = card(page, 'Deploy_production');
    await expect(production).toContainText('Waiting for approval', { timeout: 90_000 });
    await expect(verify).toContainText('2 jobs completed');
    await expect(page.getByText(/approval needs your review before this run can continue to production/)).toBeVisible();
    await shot(page, 'run-rerun-waiting');

    // the earlier attempt stays in the history, on a select of the card
    await verify.getByRole('combobox', { name: 'Attempt of Verify' }).selectOption({ label: 'Attempt 1, Failed' });
    await expect(verify).toContainText('Attempt 1 of 2');
    await expect(verify).toContainText('Failed');
    // a job of the earlier attempt opens its own log: the Jobs view lists that attempt
    await verify.getByRole('list', { name: 'Jobs of Verify' }).getByRole('button').first().click();
    await expect(page.getByRole('region', { name: 'Job details' })).not.toBeEmpty();
    await page.getByRole('button', { name: 'Stages', exact: true }).click();
    // the Stages view starts its cards collapsed again
    await toggle(page, 'Verify').click();
    await toggle(page, 'Deploy_production').click();
    await verify.getByRole('combobox', { name: 'Attempt of Verify' }).selectOption({ label: 'Attempt 2, Succeeded' });

    await approve(page);
    await expect(page.getByRole('main').getByText('Succeeded', { exact: true }).first()).toBeVisible({ timeout: 90_000 });
    await expect(production).toContainText('1 check passed');

    // the last stage reruns as "Rerun Stage", and the dialog says its checks run again
    await production.getByRole('button', { name: 'Rerun Stage' }).click();
    dialog = page.getByRole('dialog', { name: 'Rerun Stage?' });
    await expect(dialog).toContainText('Approval and lock checks of the environment run again');
    await dialog.getByRole('button', { name: 'Rerun Stage' }).click();
    await expect(page.getByText('Attempt 3', { exact: true })).toBeVisible();
    await expect(production).toContainText('Waiting for approval', { timeout: 90_000 });
    await approve(page);
    await expect(production).toContainText('Attempt 3 of 3');
    await expect(page.getByRole('button', { name: 'Rerun Stage' })).toBeVisible({ timeout: 90_000 });
    await expect(page.getByRole('main').getByText('Succeeded', { exact: true }).first()).toBeVisible();
    await shot(page, 'run-rerun-done');
  });
});

test.describe('as a viewer', () => {
  test.use({ storageState: as('viewer') });

  test('a viewer reads the cards and is offered no rerun', async ({ page }) => {
    await page.goto(`/runs/${run().id}`);
    await toggle(page, 'Build').click();
    await expect(card(page, 'Build')).toContainText('Compile');
    await expect(page.getByRole('button', { name: /rerun/i })).toHaveCount(0);
  });
});
