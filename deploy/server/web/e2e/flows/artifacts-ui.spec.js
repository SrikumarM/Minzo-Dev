// SPDX-License-Identifier: Apache-2.0
//
// The run page's artifact Download link, the stage card title that opens the stage's jobs, and the
// Back button of a Guide page.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

const run = (key) => seed().runs[key];
const card = (page, name) => page.getByRole('list', { name: 'Stages' }).getByRole('listitem').filter({ has: page.getByRole('heading', { name }) }).last();

test('each published artifact has a Download link that redirects to a presigned URL of the bucket', async ({ page }) => {
  const r = run('redeploy');
  await page.goto(`/runs/${r.id}`);
  await page.getByRole('region', { name: 'Run summary' }).getByRole('button', { name: '1 published' }).click();
  const dialog = page.getByRole('dialog', { name: 'Published artifacts' });
  const link = dialog.getByRole('link', { name: 'Download drop' });
  await expect(link).toHaveAttribute('href', `/api/runs/${r.id}/artifacts/drop/download`);
  // The browser follows the redirect to the bucket; the test reads it instead of following it.
  const res = await page.request.get(await link.getAttribute('href'), { maxRedirects: 0, headers: { 'X-Requested-With': 'minzo' } });
  expect(res.status()).toBe(302);
  expect(res.headers().location).toContain('X-Amz-Signature=');
  expect(res.headers().location).toContain('/drop/');
  expect(res.headers()['cache-control']).toBe('no-store');
  await link.focus();
  await expect(link).toBeFocused();
});

test('the title of a stage card opens its first job, and the toggle and the job links keep working', async ({ page }) => {
  await page.goto(`/runs/${run('redeploy').id}`);
  const build = card(page, 'Build');
  const toggle = build.getByRole('button', { name: 'Jobs of Build', exact: true });
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');

  const title = build.getByRole('button', { name: 'Open jobs of stage Build' });
  await title.focus();
  await expect(title).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('button', { name: 'Jobs', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('navigation', { name: 'Jobs' })).toBeVisible();
});

test('the Back button of a Guide page goes to the Guide, with the search it was left with', async ({ page }) => {
  await page.goto('/guide');
  await page.getByRole('searchbox', { name: 'Search the Guide' }).fill('ArtifactPublish');
  await page.getByRole('link', { name: 'ArtifactPublish@1', exact: true }).click();
  await expect(page).toHaveURL('/guide/ArtifactPublish');
  await page.getByRole('button', { name: 'Back to the Guide' }).click();
  await expect(page).toHaveURL('/guide?q=ArtifactPublish');

  // opened directly, there is no search to return to
  await page.goto('/guide/ArtifactPublish');
  const back = page.getByRole('button', { name: 'Back to the Guide' });
  await back.focus();
  await expect(back).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL('/guide');
});
