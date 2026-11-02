// SPDX-License-Identifier: Apache-2.0
//
// Deployment history (ADR 0038) on the seeded production environment: the version live per
// pipeline with its commit, artifacts and approver, the same approver and artifacts in the
// timeline, a VM pipeline's mixed line, and the history of one VM resource. Read only.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const production = () => `/p/web/environments/${seed().environments.production}`;
const current = (page) => page.getByRole('region', { name: 'Current version by pipeline' });
// Build numbers repeat across pipelines, so a run is found by its link.
const run = (scope, id) => scope.locator(`a[href="/runs/${id}"]`);

test('Current version shows the live build of each pipeline with commit, artifacts and approver', async ({ page }) => {
  const { runs } = seed();
  await page.goto(production());
  const redeploy = current(page).getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'redeploy', exact: true }) });
  await expect(run(redeploy, runs.redeploy.id)).toHaveText(runs.redeploy.buildNumber);
  await expect(redeploy.getByRole('cell').nth(1)).toContainText(/^[0-9a-f]{8}/); // the commit
  await expect(redeploy.getByRole('cell').nth(2)).toHaveText('drop');
  await expect(redeploy.getByRole('cell').nth(3)).toHaveText('relmgr'); // approved by the Release Manager
  await shot(page, 'environment-current-version');

  // A halted rolling deploy leaves the VM pipeline on its first build, with the mixed line.
  const halt = current(page).getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'deploy-halt', exact: true }) });
  await expect(run(halt, runs['deploy-halt-first'].id)).toBeVisible();
  await expect(halt.getByRole('link', { name: `Mixed: 1 of 3 targets on ${runs['deploy-halt'].buildNumber}` })).toHaveAttribute('href', `/runs/${runs['deploy-halt'].id}`);
});

test('the timeline carries who approved, the commit and the artifacts of each deployment', async ({ page }) => {
  const { runs } = seed();
  await page.goto(production());
  const board = page.getByRole('region', { name: 'Deployments', exact: true });
  const row = board.getByRole('row').filter({ has: run(page, runs.redeploy.id) });
  // Result, Run, Pipeline, Stage and job, Requested by, Approved by, Commit, Artifacts
  await expect(row.getByRole('cell').nth(5)).toHaveText('relmgr');
  await expect(row.getByRole('cell').nth(6)).toContainText(/^[0-9a-f]{8}/);
  await expect(row.getByRole('cell').nth(7)).toHaveText('drop');
  await expect(board.getByRole('columnheader', { name: 'Duration' })).toBeVisible();
});

test('a resource opens the history of the deployments that reached it', async ({ page }) => {
  const { runs } = seed();
  await page.goto(production());
  await page.getByRole('button', { name: 'Resources' }).click();
  await page.getByRole('button', { name: 'Deployments to web-02' }).click();
  const dialog = page.getByRole('dialog', { name: 'Deployments to web-02' });
  // The halted deploy failed on web-02, and the first build passed there.
  const failed = dialog.getByRole('row').filter({ has: run(page, runs['deploy-halt'].id) });
  await expect(failed.getByRole('cell').first()).toContainText('Failed');
  await expect(run(dialog, runs['deploy-ok'].id)).toBeVisible();
  await shot(page, 'environment-resource-history');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
});

test.describe('as viewer', () => {
  test.use({ storageState: as('viewer') });

  test('a viewer sees the history but no Roll back', async ({ page }) => {
    const { runs } = seed();
    await page.goto(production());
    await expect(run(current(page), runs.redeploy.id)).toBeVisible();
    await expect(page.getByRole('button', { name: /^Roll back/ })).toHaveCount(0);
  });
});
