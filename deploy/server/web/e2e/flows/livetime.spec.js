// SPDX-License-Identifier: Apache-2.0
//
// A running job's status icon turns, and under reduced motion it pulses instead; its duration counts up
// once a second from the server's start time with no new API call, and a finished job's figure is fixed.
import { test, expect, as } from '../setup.mjs';

test.use({ storageState: as('admin') });

const running = () => ({
  dispatchId: 7, runId: 47, buildNumber: '20261102.7', pipeline: 'deploy-ok', project: 'web', job: 'Compile', instance: '', hook: 'job',
  status: 'running', result: null, queuedAt: new Date(Date.now() - 9000).toISOString(), claimedAt: new Date(Date.now() - 8000).toISOString(),
  startedAt: new Date(Date.now() - 5000).toISOString(), finishedAt: null, agentId: 1, agent: 'spare-01',
});
const done = () => ({ ...running(), dispatchId: 6, job: 'Lint', status: 'finished', result: 'Succeeded', finishedAt: new Date(Date.now() - 2000).toISOString(), startedAt: new Date(Date.now() - 62000).toISOString() });

async function open(page) {
  await page.route('**/api/agents/*/jobs*', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items: [running(), done()], nextCursor: null }) }),
  );
  await page.goto('/agents');
  await page.getByRole('row').filter({ hasText: 'spare-01' }).getByRole('button', { name: 'spare-01', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'spare-01' });
  await dialog.getByRole('button', { name: 'Jobs', exact: true }).click();
  return dialog.getByRole('region', { name: 'Jobs' });
}
const seconds = async (cell) => Number(/(\d+) s/.exec(await cell.innerText())?.[1]);

test('a running job counts up once a second with no API call, and a finished one stays put', async ({ page }) => {
  const table = await open(page);
  const cell = table.getByRole('row').filter({ hasText: 'Compile' }).getByRole('cell').nth(5);
  const fixed = table.getByRole('row').filter({ hasText: 'Lint' }).getByRole('cell').nth(5);
  await expect(fixed).toHaveText('1 min'); // 60 s, the server's figure
  let calls = 0;
  page.on('request', (r) => r.url().includes('/jobs') && calls++);
  const first = await seconds(cell);
  expect(first).toBeGreaterThanOrEqual(5);
  await page.waitForTimeout(3300);
  const later = await seconds(cell);
  expect(later - first).toBeGreaterThanOrEqual(2);
  expect(later - first).toBeLessThanOrEqual(4);
  expect(calls).toBe(0);
  await expect(fixed).toHaveText('1 min');
});

// Distinct frames of the lamp in the next second: a changing picture proves it moves, whatever the
// animation is called.
async function frames(lamp) {
  const seen = new Set();
  for (let i = 0; i < 6; i++) {
    seen.add((await lamp.screenshot()).toString('base64'));
    await lamp.page().waitForTimeout(230);
  }
  return seen.size;
}

test('the running icon turns, and under reduced motion the lamp pulses; neither is ever still', async ({ page }) => {
  const table = await open(page);
  const lamp = table.locator('svg[data-lamp="running"]').first();
  const ring = lamp.locator('.lamp-spin');
  await expect(lamp).toBeVisible();
  const name = (e) => e.evaluate((x) => getComputedStyle(x).animationName);
  expect(await name(ring)).toBe('spin');
  expect(await frames(lamp)).toBeGreaterThan(1);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  expect(await name(ring)).toBe('none');
  expect(await name(lamp)).toBe('lamp-pulse');
  expect(await frames(lamp)).toBeGreaterThan(1);
});
