// SPDX-License-Identifier: Apache-2.0
//
// F4: Redeploy on an older succeeded run opens the new run, whose production stage waits for
// approval again; a redeploy names its source and offers no Redeploy of its own (KTD6). admin
// requested it, so the banner only waits (R82) while the card shows the check (R86). Redeploy is in
// the run's overflow menu.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('Redeploy opens the new run waiting for production approval', async ({ page }) => {
  const source = seed().runs.redeploy;
  await page.goto(`/runs/${source.id}`);
  await page.getByRole('button', { name: 'More actions for this run' }).click();
  await page.getByRole('menuitem', { name: 'Redeploy', exact: true }).click();
  await expect(page).not.toHaveURL(new RegExp(`/runs/${source.id}$`));
  await expect(page).toHaveURL(/\/runs\/\d+$/);

  await expect(page.getByRole('link', { name: `Redeploy of ${source.buildNumber}` })).toBeVisible();
  const stage = page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'Deploy_production' }) }).last();
  await expect(stage).toContainText('1 check in progress', { timeout: 30_000 });
  await expect(stage).toContainText('0 of 1 approved');
  await expect(page.getByText('Waiting for 1 approval before production')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Review', exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'More actions for this run' }).click();
  await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Redeploy', exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await shot(page, 'run-waiting-approval');
});
