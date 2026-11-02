// SPDX-License-Identifier: Apache-2.0
import { test, expect, as, seed } from '../setup.mjs';

// type replaces the code editor's text by pasting it, which the editor handles itself. fill() and
// a native multi-line insertText make the browser write style attributes into the editable DOM,
// which the Content-Security-Policy refuses; a person typing or pasting does not.
async function type(page, editor, text) {
  await editor.click();
  await page.keyboard.press('ControlOrMeta+a');
  await editor.evaluate((el, t) => {
    const data = new DataTransfer();
    data.setData('text/plain', t);
    el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
  }, text);
}

test.use({ storageState: as('admin'), allowCalls: ['409 /api/projects/web/pipelines/', '502 /api/projects/web/pipelines/'] });

const H = { 'X-Requested-With': 'ci' };

test('Edit opens the YAML editor: it validates the text and Save commits it, showing the host refusal', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines.broken}`);
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(page).toHaveURL(/\/pipelines\/\d+\/edit$/);
  const editor = page.getByRole('textbox', { name: 'YAML of broken.yml' });
  await expect(editor).toContainText('Run unit tests');
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();

  await page.getByRole('button', { name: 'Validate' }).click();
  await expect(page.getByText('The YAML compiles.')).toBeVisible();

  // Format re-prints the code editor's text: indentation and spacing change, the comment stays.
  await type(page, editor, 'pool:   linux # agents\nsteps:\n    - bash: echo edited\n');
  await page.getByRole('button', { name: 'Format' }).click();
  await expect(editor).toContainText('pool: linux # agents');
  await expect(page.locator('.cm-line').nth(2)).toHaveText('  - bash: echo edited');
  await page.getByRole('button', { name: 'Discard edits' }).isVisible();
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Save broken.yml' });
  await expect(dialog.getByLabel('Commit message')).toHaveValue('Update broken.yml');
  await dialog.getByRole('button', { name: 'Commit' }).click();
  // The harness's git host takes no push, so the host's refusal shows and nothing is committed.
  await expect(dialog.getByText(/did not take the commit/)).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Discard edits' }).click();
  await expect(editor).toContainText('Run unit tests');
});

test('the run page links back to its pipeline', async ({ page }) => {
  await page.goto(`/runs/${seed().runs.broken.id}`);
  await page.getByRole('link', { name: 'Back to broken' }).click();
  await expect(page).toHaveURL(`/p/web/pipelines/${seed().pipelines.broken}`);
});

test('Settings renames a pipeline and Delete removes one without runs, refusing one with runs', async ({ page }) => {
  const made = await page.request.post('/api/projects/web/pipelines', {
    headers: H,
    data: { name: 'to-edit', connection: 'web-git', repo: 'team/web', defaultBranch: 'main', yamlPath: 'broken.yml' },
  });
  expect(made.status()).toBe(201);
  const { id } = await made.json();

  await page.goto(`/p/web/pipelines/${id}/edit`);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Settings of to-edit' });
  await dialog.getByLabel('Name', { exact: true }).fill('edited');
  await dialog.getByLabel('YAML path').fill('ci/any-name.yaml');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'edited' })).toBeVisible();
  await expect(page.getByText('ci/any-name.yaml is not on main yet.')).toBeVisible();

  // A pipeline with runs gets the danger dialog, which lists its runs; Cancel leaves it.
  await page.goto(`/p/web/pipelines/${seed().pipelines.broken}`);
  await page.getByRole('button', { name: 'More actions for pipeline broken' }).click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  const danger = page.getByRole('dialog', { name: 'Delete pipeline and all its history' });
  await expect(danger.getByRole('listitem').first()).toHaveText(/^\d+ runs? with their logs and test results$/);
  await expect(danger.getByRole('button', { name: 'Delete pipeline and history' })).toBeDisabled();
  await danger.getByRole('button', { name: 'Cancel' }).click();
  await expect(danger).toHaveCount(0);
  await expect(page.getByRole('heading', { level: 1, name: 'broken' })).toBeVisible();

  // From the All tab's row menu, Edit opens the editor and Delete removes the new one.
  await page.goto('/p/web/pipelines?tab=all');
  await page.getByRole('button', { name: 'More actions for pipeline edited' }).click();
  await expect(page.getByRole('menuitem', { name: 'Edit' })).toHaveAttribute('href', `/p/web/pipelines/${id}/edit`);
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  await page.getByRole('dialog', { name: 'Delete pipeline edited?' }).getByRole('button', { name: 'Delete pipeline' }).click();
  await expect(page.getByRole('link', { name: 'edited', exact: true })).toHaveCount(0);
});
