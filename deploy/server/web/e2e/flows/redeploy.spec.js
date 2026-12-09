// SPDX-License-Identifier: Apache-2.0
//
// The run page's overflow menu offers Edit pipeline, which opens the pipeline's YAML editor, and no
// Redeploy: a deploy is repeated with Rerun on the stage card, or rolled back from the Environment
// page, which still queues a redeploy run through the API.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('the run menu offers Edit pipeline and no Redeploy', async ({ page }) => {
  const source = seed().runs.redeploy;
  await page.goto(`/runs/${source.id}`);
  await page.getByRole('button', { name: 'More actions for this run' }).click();
  await expect(page.getByRole('menuitem', { name: 'Redeploy', exact: true })).toHaveCount(0);
  const edit = page.getByRole('menuitem', { name: 'Edit pipeline', exact: true });
  await expect(edit).toHaveAttribute('href', `/p/web/pipelines/${seed().pipelines.redeploy}/edit`);
  await edit.click();
  await expect(page).toHaveURL(new RegExp(`/p/web/pipelines/${seed().pipelines.redeploy}/edit$`));
});
