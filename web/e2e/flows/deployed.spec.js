// SPDX-License-Identifier: Apache-2.0
//
// AE2: the deployed-where grid shows the build a deploy put on production, and a halted rolling
// deploy as mixed; the halted run's track stops at its failed stage.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('the grid shows deploy-ok live and deploy-halt mixed', async ({ page }) => {
  const { runs } = seed();
  await page.goto('/p/web');
  const grid = page.getByRole('region', { name: 'Deployed builds by environment' });
  const ok = grid.getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'deploy-ok', exact: true }) });
  await expect(ok.getByRole('link', { name: runs['deploy-ok'].buildNumber, exact: true })).toHaveAttribute('href', `/runs/${runs['deploy-ok'].id}`);

  const halt = grid.getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'deploy-halt', exact: true }) });
  await expect(halt.getByRole('link', { name: runs['deploy-halt-first'].buildNumber, exact: true })).toBeVisible();
  const mixed = halt.getByRole('link', { name: `Mixed: 1 of 3 targets on ${runs['deploy-halt'].buildNumber}` });
  await expect(mixed).toHaveAttribute('href', `/runs/${runs['deploy-halt'].id}`);

  await mixed.click();
  await expect(page).toHaveURL(new RegExp(`/runs/${runs['deploy-halt'].id}$`));
  const stage = page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'Deploy_production' }) }).last();
  await expect(stage).toContainText('Failed');
  await expect(page.getByText('Batch 3, skipped')).toBeVisible();
  await shot(page, 'run-halted');
});
