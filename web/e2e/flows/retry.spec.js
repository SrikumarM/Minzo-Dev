// SPDX-License-Identifier: Apache-2.0
//
// KTD4: each Dashboard region fails on its own. With the runs list answering 500, Recent runs alone
// shows Retry, the other four regions render, and Retry recovers once the server answers.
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
  for (const name of [/^Failing pipelines/, /^Waiting for your review/, /^What's deployed where/, /^Agents$/]) {
    const region = page.getByRole('region', { name });
    await expect(region).toBeVisible();
    await expect(region).toHaveAttribute('aria-busy', 'false');
  }
  await expect(page.getByRole('region', { name: 'Deployed builds by environment' })).toBeVisible();

  await page.unroute(runs);
  await recent.getByRole('button', { name: 'Retry' }).click();
  await expect(recent.getByRole('button', { name: 'Retry' })).toHaveCount(0);
  await expect(recent.getByRole('listitem').first()).toBeVisible();
});
