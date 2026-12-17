// SPDX-License-Identifier: Apache-2.0
import { test, expect, as, pickOption } from '../setup.mjs';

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

const H = { 'X-Requested-With': 'minzo' };

test.use({ storageState: as('admin') });

test('a global template library keeps versions, tags and restores, and is deleted with its history', async ({ page }) => {
  await page.goto('/p/web/pipelines');
  await page.getByRole('link', { name: 'Templates', exact: true }).click();
  await expect(page).toHaveURL('/templates');
  await page.getByRole('button', { name: 'New template' }).click();
  const create = page.getByRole('dialog', { name: 'New template library' });
  await create.getByLabel('Name').fill('shared-steps');
  await create.getByLabel('Description').fill('Steps every app runs');
  await expect(create.getByRole('switch', { name: /All projects/ })).not.toBeChecked();
  await pickOption(create, 'Projects', 'web');
  // A pick closes the list, so a long list of projects never covers the dialog's buttons.
  await expect(page.getByRole('listbox', { name: 'Projects' })).toBeHidden();
  await create.getByRole('button', { name: 'Create' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'shared-steps' })).toBeVisible();
  await expect(page.getByText('No versions yet')).toBeVisible();
  const applies = page.getByText('Applies to', { exact: false }).first();
  await expect(applies).toContainText('web');

  // Its row in the list edits where it applies: every project.
  const rowAction = async (name) => {
    await page.getByRole('link', { name: 'Back to Templates' }).click();
    await page.getByRole('button', { name: 'More actions for library shared-steps' }).click();
    await page.getByRole('menuitem', { name }).click();
  };
  await rowAction('Edit where it applies');
  const where = page.getByRole('dialog', { name: 'Where shared-steps applies' });
  await where.getByRole('switch', { name: /All projects/ }).check();
  await where.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Where the library applies is saved')).toBeVisible();
  await page.getByRole('link', { name: 'shared-steps' }).click();
  await expect(applies).toContainText('All projects');

  // A new file opens in the code editor; Save adds version 1.
  await page.getByRole('button', { name: 'New file' }).click();
  const file = page.getByRole('dialog', { name: 'New file' });
  await file.getByLabel('Path').fill('../x.txt');
  await file.getByRole('button', { name: 'Add file' }).click();
  await expect(file.getByText(/ending in .yml or .yaml/).last()).toBeVisible();
  await file.getByLabel('Path').fill('steps/build.yml');
  await file.getByRole('button', { name: 'Add file' }).click();
  const editor = page.getByRole('textbox', { name: 'YAML of steps/build.yml' });
  await expect(editor).toContainText('echo hello');
  const tree = page.getByRole('tree', { name: 'Files of shared-steps' });
  await expect(tree.getByRole('treeitem', { name: /^build\.yml\s*new/ })).toHaveAttribute('aria-selected', 'true');
  await expect(tree.getByRole('treeitem', { name: /^steps/ })).toContainText('has changes');
  await type(page, editor, 'steps:\n  - script: echo one\n');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  const save = page.getByRole('dialog', { name: 'Save a new version' });
  await expect(save.getByText('added steps/build.yml')).toBeVisible();
  await save.getByLabel('Message').fill('First steps');
  await save.getByRole('button', { name: 'Save version' }).click();
  await expect(page.getByText('Saved version 1')).toBeVisible();

  // Tag version 1 in the middle of an edit, which the tag leaves alone, then save it as version 2.
  await type(page, editor, 'steps:\n  - script: echo two\n');
  await page.getByRole('button', { name: 'Tags' }).click();
  await page.getByRole('button', { name: 'Add tag' }).click();
  const tag = page.getByRole('dialog', { name: 'Add tag' });
  await tag.getByLabel('Tag').fill('v1.0.0');
  await tag.getByRole('button', { name: 'Save tag' }).click();
  await expect(page.getByRole('cell', { name: 'ref: refs/tags/v1.0.0' })).toBeVisible();
  await page.getByRole('button', { name: 'Files' }).click();
  await expect(editor).toContainText('echo two');
  await expect(tree.getByRole('treeitem', { name: /^build\.yml\s*edited/ })).toBeVisible();
  await editor.click();
  await page.keyboard.press('Control+s');
  await page.getByRole('dialog', { name: 'Save a new version' }).getByRole('button', { name: 'Save version' }).click();
  await expect(page.getByText('Saved version 2')).toBeVisible();

  // History shows each version's changes and restores version 1 as version 3.
  await page.getByRole('button', { name: 'History' }).click();
  const versions = page.getByRole('region', { name: 'Versions' });
  await expect(versions.getByRole('row')).toHaveCount(3);
  await versions.getByRole('row').filter({ hasText: 'First steps' }).getByRole('button', { name: 'Changes' }).click();
  const diff = page.getByRole('region', { name: 'Changes to steps/build.yml' });
  await expect(diff).toContainText('+   - script: echo one');
  await versions.getByRole('row').filter({ hasText: 'First steps' }).getByRole('button', { name: 'Restore' }).click();
  await page.getByRole('dialog', { name: 'Restore version 1?' }).getByRole('button', { name: 'Restore' }).click();
  await expect(page.getByText('Restored as version 3')).toBeVisible();
  await page.getByRole('button', { name: 'Files' }).click();
  await expect(editor).toContainText('echo one');

  // Sync asks for the project of the connection; nothing is sent until Push or Pull.
  await page.getByRole('button', { name: 'Sync' }).click();
  const sync = page.getByRole('dialog', { name: 'Sync shared-steps with git' });
  await expect(sync.getByRole('button', { name: 'Push to git' })).toBeDisabled();
  await sync.getByRole('button', { name: 'Cancel' }).click();

  // The list shows the head and where it applies; the old project address still opens it.
  await page.getByRole('link', { name: 'Back to Templates' }).click();
  const row = page.getByRole('row').filter({ hasText: 'shared-steps' });
  await expect(row).toContainText('3 ·');
  await expect(row).toContainText('All projects');
  await page.goto('/p/web/templates');
  await expect(page).toHaveURL('/templates');
  await page.getByRole('link', { name: 'shared-steps' }).click();
  await rowAction('Delete library');
  await page.getByRole('dialog', { name: 'Delete template library shared-steps?' }).getByRole('button', { name: 'Delete library' }).click();
  await expect(page).toHaveURL('/templates');
  await expect(page.getByText('No template libraries yet.')).toBeVisible();
});

test.describe('a connection whose branches the fake host does not answer', () => {
  test.use({ allowCalls: ['422 /api/templates/'] });

  test('Sync picks the project, then the repository from every repository the connection lists', async ({ page, request }) => {
    const web = await (await request.get('/api/connections?project=web', { headers: H })).json();
    const url = web.items.find((c) => c.name === 'web-git').url;
    const conn = await (await request.post('/api/connections', { headers: H, data: { project: 'web', name: 'tpl-gh', kind: 'github', url, auth: { token: 'x' } } })).json();
    const lib = await (await request.post('/api/templates', { headers: H, data: { name: 'picker', projects: ['web'] } })).json();
    try {
      await page.goto(`/p/web/templates/${lib.id}`);
      await expect(page).toHaveURL(`/templates/${lib.id}`);
      await page.getByRole('button', { name: 'Sync' }).click();
      const sync = page.getByRole('dialog', { name: 'Sync picker with git' });
      await pickOption(sync, 'Project of the connection', 'web');
      await pickOption(sync, 'Connection', 'tpl-gh (github)');
      await pickOption(sync, 'Project', 'team');
      await sync.getByRole('combobox', { name: 'Repository' }).click();
      await expect(page.getByRole('option', { name: 'web', exact: true })).toBeVisible();
      await page.getByRole('option', { name: 'platform' }).click();
      await expect(sync.getByRole('combobox', { name: 'Repository' })).toHaveValue('platform');
      await sync.getByRole('button', { name: 'Cancel' }).click();
    } finally {
      await request.delete(`/api/templates/${lib.id}`, { headers: H });
      await request.delete(`/api/connections/${conn.id}`, { headers: H });
    }
  });
});

test('Pull picks a folder of the branch that holds YAML files, and waits for one', async ({ page, request }) => {
  const lib = await (await request.post('/api/templates', { headers: H, data: { name: 'puller', projects: ['web'] } })).json();
  try {
    await page.goto(`/templates/${lib.id}`);
    await page.getByRole('button', { name: 'Sync' }).click();
    const sync = page.getByRole('dialog', { name: 'Sync puller with git' });
    await sync.getByLabel('Pull from git as a new version').check();
    const pull = sync.getByRole('button', { name: 'Pull from git' });
    await expect(pull).toBeDisabled();
    await pickOption(sync, 'Project of the connection', 'web');
    await pickOption(sync, 'Connection', 'web-git (generic-git)');
    await sync.getByRole('textbox', { name: /^Repository/ }).fill('team/platform');
    // team/platform holds pipeline.yml at its root only; nothing is chosen until the folder is.
    await sync.getByRole('combobox', { name: 'Folder' }).click();
    await page.getByRole('option', { name: '(repository root) (1 file)' }).click();
    await expect(pull).toBeEnabled();
    // the branch is picked from the repository's own, never typed
    await expect(sync.getByRole('combobox', { name: 'Branch', exact: true })).toHaveValue('main');
    await sync.getByRole('button', { name: 'Cancel' }).click();
  } finally {
    await request.delete(`/api/templates/${lib.id}`, { headers: H });
  }
});

test('the Files tab is an explorer tree: folders open and close, new folders and files, rename, delete, keyboard', async ({ page, request }) => {
  const lib = await (await request.post('/api/templates', { headers: H, data: { name: 'tree-lib', allProjects: true } })).json();
  const body = 'steps:\n  - script: echo\n';
  await request.post(`/api/templates/${lib.id}/versions`, {
    headers: H,
    data: { base: '', changes: { 'steps/test.yml': body, 'steps/test/tst.yml': body, 'other/tst.yml': body, 'A.yml': body } },
  });
  try {
    await page.goto(`/templates/${lib.id}`);
    const tree = page.getByRole('tree', { name: 'Files of tree-lib' });
    const items = tree.getByRole('treeitem');
    const item = (name) => tree.getByRole('treeitem', { name, exact: true });
    // Folders first, then files, each by name; every folder starts open.
    await expect(items).toHaveText(['other', 'tst.yml', 'steps', 'test', 'tst.yml', 'test.yml', 'A.yml']);
    await expect(item('test')).toHaveAttribute('aria-level', '2');

    // A click closes and opens a folder; the closed folders are remembered for the library.
    await item('steps').click();
    await expect(item('steps')).toHaveAttribute('aria-expanded', 'false');
    await expect(items).toHaveText(['other', 'tst.yml', 'steps', 'A.yml']);
    await page.reload();
    await expect(items).toHaveText(['other', 'tst.yml', 'steps', 'A.yml']);

    // Keyboard: Right opens, Down moves, Left closes or goes to the parent, Enter opens a file.
    await item('steps').focus();
    await page.keyboard.press('ArrowRight');
    await expect(item('steps')).toHaveAttribute('aria-expanded', 'true');
    await page.keyboard.press('ArrowRight');
    await expect(item('test')).toHaveAttribute('aria-selected', 'true');
    await expect(item('test')).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(item('test')).toHaveAttribute('aria-expanded', 'false');
    await page.keyboard.press('ArrowLeft');
    await expect(item('steps')).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await expect(page.getByRole('textbox', { name: 'YAML of steps/test/tst.yml' })).toBeVisible();

    // New folder goes into the selected folder; it lives in the browser until it holds a file.
    await item('steps').click(); // selects steps, and closes it
    await page.getByRole('button', { name: 'New folder' }).click();
    const folder = page.getByRole('dialog', { name: 'New folder' });
    await expect(folder.getByLabel('Path')).toHaveValue('steps/');
    await folder.getByLabel('Path').fill('steps/deploy');
    await folder.getByRole('button', { name: 'Add folder' }).click();
    await expect(item('deploy')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText('A folder without files is not saved')).toBeVisible();
    await page.getByRole('button', { name: 'New file' }).click();
    const file = page.getByRole('dialog', { name: 'New file' });
    await expect(file.getByLabel('Path')).toHaveValue('steps/deploy/');
    await file.getByLabel('Path').fill('steps/deploy/iis.yml');
    await file.getByRole('button', { name: 'Add file' }).click();
    await expect(page.getByRole('textbox', { name: 'YAML of steps/deploy/iis.yml' })).toBeVisible();
    await expect(tree.getByRole('treeitem', { name: /^iis\.yml\s*new/ })).toBeVisible();
    await expect(page.getByText('A folder without files is not saved')).toBeHidden();

    // F2 renames a folder with every file under it; a path that exists refuses the move.
    await item('test').focus();
    await page.keyboard.press('F2');
    const clash = page.getByRole('dialog', { name: 'Rename steps/test' });
    await clash.getByLabel('Path').fill('other');
    await clash.getByRole('button', { name: 'Rename' }).click();
    await expect(clash.getByText('other/tst.yml exists.')).toBeVisible();
    await clash.getByRole('button', { name: 'Cancel' }).click();
    await tree.getByRole('treeitem', { name: /^steps/ }).focus();
    await page.keyboard.press('F2');
    const rename = page.getByRole('dialog', { name: 'Rename steps' });
    await rename.getByLabel('Path').fill('jobs');
    await rename.getByRole('button', { name: 'Rename' }).click();
    await expect(tree.getByRole('treeitem', { name: /^jobs/ })).toHaveAttribute('aria-selected', 'true');
    await expect(tree.getByRole('treeitem', { name: /^steps/ })).toHaveCount(0);
    await expect(page.getByRole('textbox', { name: 'YAML of jobs/deploy/iis.yml' })).toBeVisible();

    // Delete removes a folder with its files after a confirmation; the files are listed as deleted.
    await tree.getByRole('treeitem', { name: /^other/ }).focus();
    await page.keyboard.press('Delete');
    await page.getByRole('dialog', { name: 'Delete other?' }).getByRole('button', { name: 'Delete' }).click();
    await expect(tree.getByRole('treeitem', { name: /^other/ })).toHaveCount(0);
    await expect(page.getByText(/^other\/tst\.yml\s*deleted$/)).toBeVisible();

    await page.getByRole('button', { name: 'Save', exact: true }).click();
    const save = page.getByRole('dialog', { name: 'Save a new version' });
    await expect(save.getByText('deleted other/tst.yml')).toBeVisible();
    await expect(save.getByText('added jobs/test/tst.yml')).toBeVisible();
    await expect(save.getByText('deleted steps/test.yml')).toBeVisible();
    await save.getByRole('button', { name: 'Save version' }).click();
    await expect(page.getByText('Saved version 2')).toBeVisible();
    await expect(tree.getByRole('treeitem', { name: /^other/ })).toHaveCount(0);
    await expect(tree.getByRole('treeitem', { name: /^jobs/ })).toBeVisible();
  } finally {
    await request.delete(`/api/templates/${lib.id}`, { headers: H });
  }
});

test('Save draft keeps the pending files over a reload, warns when somebody else changed one, and goes with the version', async ({ page, request }) => {
  const lib = await (await request.post('/api/templates', { headers: H, data: { name: 'draft-lib', allProjects: true } })).json();
  const v1 = await (await request.post(`/api/templates/${lib.id}/versions`, { headers: H, data: { base: '', changes: { 'a.yml': 'steps: []\n', 'b.yml': 'steps: []\n' } } })).json();
  try {
    await page.goto(`/templates/${lib.id}`);
    const editor = page.getByRole('textbox', { name: 'YAML of a.yml' });
    await type(page, editor, 'steps:\n  - script: echo mine\n');
    await page.getByRole('button', { name: 'Save draft' }).click();
    const note = page.getByText(/^Your draft, saved/);
    await expect(note).toBeVisible();
    await expect(page.getByText('Version 1')).toBeVisible();
    await page.reload();
    await expect(editor).toContainText('echo mine');
    await expect(page.getByText(/Somebody changed/)).toBeHidden();

    // Version 2 stands in for somebody else's work on a.yml; this user's own save drops the draft, so
    // it is put back.
    const draft = (await (await request.get(`/api/templates/${lib.id}`)).json()).draft;
    const v2 = await (await request.post(`/api/templates/${lib.id}/versions`, { headers: H, data: { base: v1.id, changes: { 'a.yml': 'steps:\n  - script: echo theirs\n' } } })).json();
    await request.put(`/api/templates/${lib.id}/draft`, { headers: H, data: { base: draft.base, changes: draft.changes } });
    await page.reload();
    await expect(page.getByText(/Somebody changed a\.yml after you started/)).toBeVisible();
    expect(v2.number).toBe(2);

    await page.getByRole('button', { name: 'Save', exact: true }).click();
    const save = page.getByRole('dialog', { name: 'Save a new version' });
    await expect(save.getByText(/Somebody changed a\.yml/)).toBeVisible();
    await save.getByRole('button', { name: 'Save version' }).click();
    await expect(page.getByText('Saved version 3')).toBeVisible();
    await expect(note).toBeHidden();
    await page.reload();
    await expect(editor).toContainText('echo mine');
    await expect(note).toBeHidden();
  } finally {
    await request.delete(`/api/templates/${lib.id}`, { headers: H });
  }
});
