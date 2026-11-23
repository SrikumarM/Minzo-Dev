// SPDX-License-Identifier: Apache-2.0
//
// KTD4: each Dashboard section fails on its own. With the runs list answering 500, the open section
// (Recent runs) alone shows Retry, the tab strip still stands and still bubbles what needs a person,
// every other section opens with its own content, and Retry recovers once the server answers.
import { test, expect, as } from '../setup.mjs';

test.use({ storageState: as('admin'), allowRetry: true, allowCalls: ['500 /api/runs'] });

test('a failing call shows Retry in its own panel only', async ({ page }) => {
  const runs = '**/api/runs?project=web*';
  await page.route(runs, (route) =>
    route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal', message: 'Injected failure' } }) }),
  );
  await page.goto('/p/web');
  const recent = page.getByRole('region', { name: 'Recent runs' });
  await expect(recent.getByRole('button', { name: 'Retry' })).toBeVisible();
  await expect(recent).toContainText('Injected failure');
  await expect(page.getByRole('button', { name: 'Retry' })).toHaveCount(1);
  await expect(page.getByRole('alert')).toHaveCount(1);

  // The dead section leaves the strip standing, and the polls behind the bubbles still answer: the
  // failing pipelines of the seed are counted while their own section is closed.
  const strip = page.getByRole('group', { name: 'Dashboard sections' });
  // A tab's name grows by the words of its bubble, while the card it opens keeps the panel's own
  // name; Agents is anchored, because the pool table inside it is a region named Agents by pool.
  const tabs = {
    reviews: { tab: /^Waiting for your review/, region: /^Waiting for your review/ },
    failing: { tab: /^Failing pipelines/, region: /^Failing pipelines/ },
    deployed: { tab: /^What's deployed where$/, region: /^What's deployed where$/ },
    agents: { tab: /^Agents/, region: /^Agents$/ },
  };
  for (const { tab } of Object.values(tabs)) await expect(strip.getByRole('button', { name: tab })).toBeVisible();
  await expect(strip.getByRole('button', { name: /^Failing pipelines\s*,\s*\d+ failing$/ })).toBeVisible();

  // Each section opens with its own content, and none of them inherits the error.
  for (const [id, name] of Object.entries(tabs)) {
    await strip.getByRole('button', { name: name.tab }).click();
    await expect(page).toHaveURL(new RegExp(`\\?tab=${id}$`));
    const region = page.getByRole('region', { name: name.region });
    await expect(region).toBeVisible();
    await expect(region).toHaveAttribute('aria-busy', 'false');
    await expect(page.getByRole('alert')).toHaveCount(0);
    if (id === 'deployed') await expect(page.getByRole('region', { name: 'Deployed builds by environment' })).toBeVisible();
  }

  // Back on the open section the call fails again, since the tab mounts its own poll, and Retry
  // recovers it once the server answers.
  await strip.getByRole('button', { name: 'Recent runs' }).click();
  await expect(recent.getByRole('button', { name: 'Retry' })).toBeVisible();
  await page.unroute(runs);
  await recent.getByRole('button', { name: 'Retry' }).click();
  await expect(recent.getByRole('button', { name: 'Retry' })).toHaveCount(0);
  await expect(recent.getByRole('listitem').first()).toBeVisible();
});
