// SPDX-License-Identifier: Apache-2.0
//
// AE2: the deployed-where grid shows the build a deploy put on production, and a halted rolling
// deploy as mixed; the halted run's track stops at its failed stage. And what the Dashboard shows
// a user with only a project Viewer role.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('the grid shows deploy-ok live and deploy-halt mixed', async ({ page }) => {
    const { runs } = seed();
    await page.goto('/p/web?tab=deployed');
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
    await page.getByRole('button', { name: 'Jobs', exact: true }).click();
    await expect(page.getByText('Batch 3, skipped')).toBeVisible();
    await shot(page, 'run-halted');
  });
});

test.describe('as admin at 360px', () => {
  test.use({ storageState: as('admin') });

  test('the grid stacks every pipeline environment under its name, with no sideways scroll', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 });
    await page.goto('/p/web?tab=deployed');
    const grid = page.getByRole('region', { name: 'Deployed builds by environment' });
    const ok = grid.getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'deploy-ok', exact: true }) });
    const production = ok.locator('td[data-env="production"]');
    await production.scrollIntoViewIfNeeded();
    await expect(production).toBeInViewport({ ratio: 1 });
    await expect(production).toContainText(seed().runs['deploy-ok'].buildNumber);
    // The environment name labels the cell (a ::before from data-env), so it shows without a header row.
    expect(await production.evaluate((el) => getComputedStyle(el, '::before').content)).toBe('"production"');
    expect(await grid.evaluate((el) => el.scrollWidth - el.clientWidth), 'the grid scrolls sideways').toBeLessThanOrEqual(0);
    await shot(page, 'deployed-grid-phone');

    // From 640px the pipeline column is pinned while the environment columns scroll.
    await page.setViewportSize({ width: 700, height: 740 });
    expect(await ok.getByRole('rowheader').evaluate((th) => getComputedStyle(th).position)).toBe('sticky');
  });
});

test.describe('as viewer, a project Viewer only', () => {
  test.use({ storageState: as('viewer') });

  test('the Dashboard Agents panel shows the offline-targets line and no pool counts', async ({ page }) => {
    await page.goto('/p/web?tab=agents');
    const agents = page.getByRole('region', { name: 'Agents', exact: true });
    await expect(agents).toContainText('No deployment target of this project is offline.');
    await expect(page.getByRole('region', { name: 'Agents by pool' })).toHaveCount(0);
    await expect(page.getByRole('alert')).toHaveCount(0);
  });
});
