// SPDX-License-Identifier: Apache-2.0
//
// F2 / AE3: a failed run is listed under Failing pipelines with its first error; the row opens the
// run, and the run's error opens the step's log at its ##[error] line.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('broken is failing, and its error opens the log at the ##[error] line', async ({ page }) => {
  const run = seed().runs.broken;
  const error = 'Run unit tests: Unit tests failed: 3 of 120';
  await page.goto('/p/web?tab=failing');
  const row = page.getByRole('region', { name: /^Failing pipelines/ }).getByRole('listitem').filter({ hasText: `broken ${run.buildNumber}` });
  await expect(row).toContainText(error);
  await row.getByRole('link', { name: `broken ${run.buildNumber}` }).click();
  await expect(page).toHaveURL(new RegExp(`/runs/${run.id}$`));

  await page.getByRole('button', { name: error }).click();
  // The opened line is the log's current line, and its data-kind is the ##[...] kind it was written with.
  const marked = page.getByRole('region', { name: 'Log lines' }).locator('[aria-current="true"]');
  await expect(marked).toHaveCount(1);
  await expect(marked).toContainText('Unit tests failed: 3 of 120');
  await expect(marked).toHaveAttribute('data-kind', 'error');
});

// WCAG 1.4.3: the line numbers (text-log-dim) on an error row and on a warning row, whose tint is
// the signal colour at 20% over the log ground, keep 4.5:1 in both themes. The warning row is a copy
// of the error row with the warning classes, since the seed writes no ##[warning] line.
test('log line numbers keep 4.5:1 on error and warning rows in both themes', async ({ page }) => {
  const run = seed().runs.broken;
  await page.goto(`/runs/${run.id}`);
  await page.getByRole('button', { name: 'Run unit tests: Unit tests failed: 3 of 120' }).click();
  const row = page.getByRole('region', { name: 'Log lines' }).locator('[data-kind="error"]').first();
  await expect(row).toBeVisible();
  for (const colorScheme of ['light', 'dark']) {
    await page.emulateMedia({ colorScheme });
    const ratios = await row.evaluate((el) => {
      const warn = el.cloneNode(true);
      warn.className = el.className.replace('border-bad bg-bad/20', 'border-warn bg-warn/20');
      el.after(warn);
      // A 1x1 canvas turns any computed colour (color-mix, oklab) into sRGB bytes.
      const ctx = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
      const rgba = (css) => {
        ctx.clearRect(0, 0, 1, 1);
        ctx.fillStyle = '#000';
        ctx.fillStyle = css;
        ctx.fillRect(0, 0, 1, 1);
        const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
        return [r, g, b, a / 255];
      };
      const lum = ([r, g, b]) => [r, g, b].map((v) => ((v /= 255) <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((s, v, i) => s + v * [0.2126, 0.7152, 0.0722][i], 0);
      const ground = rgba(getComputedStyle(el.closest('section')).backgroundColor);
      const out = [el, warn].map((row) => {
        const tint = rgba(getComputedStyle(row).backgroundColor);
        const bg = tint.slice(0, 3).map((v, i) => v * tint[3] + ground[i] * (1 - tint[3]));
        const fg = rgba(getComputedStyle(row.querySelector('span')).color);
        const [a, b] = [lum(fg), lum(bg)].sort((x, y) => y - x);
        return (a + 0.05) / (b + 0.05);
      });
      warn.remove();
      return out;
    });
    for (const ratio of ratios) expect(ratio, `${colorScheme} line number contrast`).toBeGreaterThanOrEqual(4.5);
  }
  await page.emulateMedia({ colorScheme: 'light' });
});
