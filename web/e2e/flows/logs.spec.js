// SPDX-License-Identifier: Apache-2.0
//
// F3 / AE4: a run queued from the pipeline page streams its log live, Follow lets go when the
// reader scrolls up, and a reload mid-stream shows no line twice. AE8: a log line holding markup
// shows as text, with no dialog and no console error (the fixture fails on either).
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('slow-log streams live, lets go on scroll, survives a reload and shows markup as text', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines['slow-log']}`);
  await page.getByRole('button', { name: 'Run pipeline' }).click();
  const dialog = page.getByRole('dialog', { name: 'Run slow-log' });
  await expect(dialog.getByText('This branch declares no parameters.')).toBeVisible();
  await dialog.getByRole('button', { name: 'Queue run' }).click();
  await expect(page).toHaveURL(/\/runs\/\d+$/);
  const jobsTab = page.getByRole('button', { name: 'Jobs', exact: true });
  await jobsTab.click();

  const log = page.getByRole('region', { name: 'Log lines' });
  const follow = page.getByRole('button', { name: 'Follow' });
  const line = (n) => log.getByText(`slow line ${n}`, { exact: true });
  await expect(line(3)).toBeVisible({ timeout: 30_000 });
  await expect(follow).toHaveAttribute('aria-pressed', 'true');
  const markup = log.getByText('<img src=x onerror=alert(1)>', { exact: true });
  await expect(markup).toBeAttached();
  await expect(log.locator('img')).toHaveCount(0);
  await expect(line(8)).toBeVisible();

  // The frame holds about 28 lines; once it scrolls, scrolling up lets go of the newest line.
  await expect(line(35)).toBeAttached({ timeout: 30_000 });
  await log.evaluate((el) => el.scrollTo(0, 0));
  await expect(follow).toHaveAttribute('aria-pressed', 'false');
  await expect(line(40)).toBeAttached();
  expect(await log.evaluate((el) => el.scrollTop)).toBe(0);

  await page.reload();
  await jobsTab.click();
  await expect(line(45)).toBeAttached();
  await expect(page.getByRole('button', { name: 'Follow' })).toBeVisible();
  const ids = () => log.locator('[data-line]').evaluateAll((els) => els.map((e) => e.dataset.line));
  let seen = await ids();
  expect(new Set(seen).size).toBe(seen.length);
  await shot(page, 'run-live');

  await expect(line(60)).toBeAttached({ timeout: 30_000 });
  await expect(page.getByRole('button', { name: 'Follow' })).toBeHidden({ timeout: 15_000 });
  seen = await ids();
  expect(new Set(seen).size).toBe(seen.length);
  await expect(log.getByText(/^slow line \d+$/)).toHaveCount(60);
  await expect(markup).toBeAttached();
  await expect(log.locator('img')).toHaveCount(0);
});
