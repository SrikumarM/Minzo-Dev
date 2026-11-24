// SPDX-License-Identifier: Apache-2.0
//
// Design board 02: the three regions that stand above the Dashboard's tab strip - the project
// header, the five key figures of the window and the delivery path - and the Pipeline health tab.
// ADR 0060 is the thing worth asserting here: one span on the screen, the one the toggle names, so
// the flow reads the window out of the tiles and out of the table's column header after a switch.
// The waiting strip of a delivery path card is asserted in approvals.spec.js instead: that flow
// decides the seed's two approvals, so by the time this one runs there is nothing left waiting.
import { test, expect, as, shot } from '../setup.mjs';

const tile = (page, label) => page.locator('dl > div').filter({ has: page.getByText(label, { exact: true }) });

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('the header, the five figures and the delivery path stand above the strip', async ({ page }) => {
    await page.goto('/p/web');
    // the project's name is the h1: the sidebar already says Dashboard
    await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
    // the chip is the loudest thing that needs a person, and the seed has failing pipelines
    // counts, not a fixed number: other flows add and delete pipelines in this project
    await expect(page.getByText(/^\d+ pipelines? failing$/).first()).toBeVisible();
    await expect(page.getByText(/^\d+ pipelines?, \d+ environments?$/)).toBeVisible();
    await expect(page.getByRole('link', { name: 'Open pipelines' }).first()).toHaveAttribute('href', '/p/web/pipelines');

    for (const label of ['Runs', 'Success rate', 'Median run time', 'Production deploys', 'Time to fix a failure']) {
      await expect(tile(page, label)).toBeVisible();
    }
    await expect(tile(page, 'Runs').locator('dd').first()).toHaveText(/^\d+$/);
    await expect(tile(page, 'Runs')).toContainText('Last 7 days');
    // no environment of the seed carries the production flag, so the nought says why
    await expect(tile(page, 'Production deploys')).toContainText('No environment is marked production');

    const path = page.getByRole('region', { name: 'Delivery path' });
    const cards = path.getByRole('list', { name: 'Environments in promotion order' }).getByRole('listitem');
    const named = (name) => cards.filter({ has: page.getByRole('heading', { level: 3, name, exact: true }) });
    // promotion order is (position, id), which puts staging before production; other flows add
    // environments of their own to this project, so the order is read rather than the whole list
    const order = await cards.getByRole('heading', { level: 3 }).allTextContents();
    expect(order).toContain('staging');
    expect(order.indexOf('staging')).toBeLessThan(order.indexOf('production'));
    await expect(named('staging')).toContainText('Deployed');
    // the last attempt on production failed while an older run stays live there, and the card says
    // so: the live build is by definition a deployment that succeeded
    await expect(named('production')).toContainText('Last deploy failed');
    await expect(named('production')).toContainText('3 targets');
    await shot(page, 'project-dashboard');

    // ADR 0060: the toggle moves every span on the screen, and nothing keeps its own
    await page.getByRole('button', { name: '30 days' }).click();
    await expect(tile(page, 'Runs')).toContainText('Last 30 days');
    await expect(tile(page, 'Time to fix a failure')).toContainText('Last 30 days');
  });

  test('the Pipeline health tab holds the table, the run-time chart and where runs fail', async ({ page }) => {
    await page.goto('/p/web?tab=health');
    const table = page.getByRole('region', { name: 'Pipeline health' });
    await expect(table.getByRole('columnheader', { name: 'Success, 7 days' })).toBeVisible();
    await expect(table.getByRole('columnheader', { name: 'Runs, oldest left' })).toBeVisible();
    const halt = table.getByRole('row').filter({ has: page.getByRole('link', { name: 'deploy-halt', exact: true }) });
    // the rate carries how many runs it was measured over: 100% of one run and 100% of forty are
    // not the same claim, and how many deploy-halt has run by now depends on what ran before
    await expect(halt).toContainText(/\d+(\.\d)?%/);
    await expect(halt).toContainText(/\d+ finished/);

    // both series are restated as words, because colour and a line are never the only signal
    await expect(page.getByRole('region', { name: 'Run time, last 7 days' })).toContainText('Median:');
    await expect(page.getByRole('region', { name: 'Where runs fail, last 7 days' })).toBeVisible();
    await shot(page, 'project-dashboard-health');

    // the window reaches the column header too, not only the tiles above it
    await page.getByRole('button', { name: '30 days' }).click();
    await expect(table.getByRole('columnheader', { name: 'Success, 30 days' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Run time, last 30 days' })).toBeVisible();
  });
});
