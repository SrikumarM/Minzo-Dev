// SPDX-License-Identifier: Apache-2.0
import { test, expect, as, seed, shot } from '../setup.mjs';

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

const H = { 'X-Requested-With': 'minzo' };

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
  await page.getByRole('dialog', { name: 'Discard your edits?' }).getByRole('button', { name: 'Discard edits' }).click();
  await expect(editor).toContainText('Run unit tests');
});

test('Save draft keeps the edits over a reload without a commit, for this user only, until they are discarded', async ({ page, request, browser }) => {
  const id = seed().pipelines.broken;
  const note = page.getByText(/^Your draft, saved/);
  const saveDraft = page.getByRole('button', { name: 'Save draft' });
  try {
    const { editor } = await open(page, 'pool: linux\nsteps:\n  - bash: echo drafted\n');
    await saveDraft.click();
    await expect(note).toBeVisible();
    await expect(saveDraft).toBeDisabled();
    await page.reload();
    await expect(editor).toContainText('echo drafted');
    await expect(note).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();

    const other = await browser.newContext({ storageState: as('viewer') });
    const file = await (await other.request.get(`/api/projects/web/pipelines/${id}/yaml`)).json();
    expect(file.yaml).toContain('Run unit tests');
    expect(file.draft).toBeUndefined();
    await other.close();

    await page.getByRole('button', { name: 'Discard edits' }).click();
    await page.getByRole('dialog', { name: 'Discard your edits?' }).getByRole('button', { name: 'Discard edits' }).click();
    await expect(editor).toContainText('Run unit tests');
    await expect(note).toBeHidden();
    await page.reload();
    await expect(editor).toContainText('Run unit tests');
    await expect(note).toBeHidden();
  } finally {
    await request.delete(`/api/projects/web/pipelines/${id}/draft`, { headers: H });
  }
});

test.describe('unsaved edits', () => {
  test.use({ allowDialogs: true });

  test('leaving with them asks first, by a link and by Back, and staying keeps them', async ({ page }) => {
    const id = seed().pipelines.broken;
    await page.goto(`/p/web/pipelines/${id}`);
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const editor = page.getByRole('textbox', { name: 'YAML of broken.yml' });
    await expect(editor).toContainText('Run unit tests');
    await type(page, editor, 'steps:\n  - bash: echo kept\n');

    const asked = [];
    let leave = false;
    page.on('dialog', (d) => {
      asked.push(d.message());
      return leave ? d.accept() : d.dismiss();
    });
    await page.getByRole('link', { name: 'Back to broken' }).click();
    await expect.poll(() => asked.length).toBe(1);
    await expect(page).toHaveURL(/\/edit$/);
    await page.evaluate(() => history.back());
    await expect.poll(() => asked.length).toBe(2);
    await expect(page).toHaveURL(/\/edit$/);
    await expect(editor).toContainText('echo kept');

    leave = true;
    await page.getByRole('link', { name: 'Back to broken' }).click();
    await expect(page).toHaveURL(new RegExp(`/pipelines/${id}$`));
    expect(asked).toEqual(Array(3).fill('Leave this page? Your unsaved edits will be lost.'));
  });
});

test('the parameters of a template call fill in from the template, with Tab between the blanks', async ({ page, request }) => {
  const lib = await (await request.post('/api/templates', { headers: H, data: { name: 'params-lib', allProjects: true } })).json();
  const deploy = 'parameters:\n  - name: environmentName\n  - name: resourceType\n    default: pool\n    values: [pool, virtualMachine]\n  - name: BuildId\n  - name: wait\n    type: boolean\n    default: false\njobs:\n  - job: deploy\n    steps:\n      - script: echo\n';
  await request.post(`/api/templates/${lib.id}/versions`, { headers: H, data: { base: '', changes: { 'jobs/deploy.yml': deploy } } });
  try {
    const { lines } = await open(page, 'resources:\n  repositories:\n    - repository: templates\n      type: library\n      name: params-lib\npool: linux\njobs:\n  - template: jobs/deploy.yml@templates');
    await page.keyboard.press('Enter');
    await page.keyboard.type('  parameters:');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Enter');
    // The list opens by itself once the check has read the template.
    const list = page.getByRole('listbox');
    await expect(list.getByRole('option')).toHaveText([/^Fill in all parameters/, /^Fill in required parameters/, /^environmentName/, /^resourceType/, /^BuildId/, /^wait/]);
    await list.getByRole('option', { name: /^Fill in all/ }).click();
    await expect(lines.nth(8)).toHaveText('    parameters:');
    await page.keyboard.type('Development');
    await page.keyboard.press('Tab');
    await page.keyboard.type('42');
    for (const [i, text] of ['environmentName: Development', 'resourceType: pool', 'BuildId: 42', 'wait: false'].entries()) await expect(lines.nth(9 + i)).toHaveText(`      ${text}`);
    await expect(page.getByText('The YAML compiles.')).toBeVisible();

    await page.getByText('resourceType', { exact: true }).hover();
    await expect(page.getByText('resourceType — string, default pool, one of: pool, virtualMachine')).toBeVisible();
  } finally {
    await request.delete(`/api/templates/${lib.id}`, { headers: H });
  }
});

// open starts the editor on broken.yml with text as its content and returns the pieces the next checks use.
async function open(page, text) {
  await page.goto(`/p/web/pipelines/${seed().pipelines.broken}/edit`);
  const editor = page.getByRole('textbox', { name: 'YAML of broken.yml' });
  await expect(editor).toContainText('Run unit tests');
  await type(page, editor, text);
  return { editor, lines: page.locator('.cm-line'), status: page.getByRole('group', { name: 'Editor status' }) };
}

test('Alt+Shift+Arrow selects a column and typing edits every line of it', async ({ page }) => {
  const { editor, lines, status } = await open(page, 'a: 1\nb: 2\nc: 3\n');
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('Alt+Shift+ArrowDown');
  await page.keyboard.press('Alt+Shift+ArrowDown');
  await expect(status).toContainText('3 cursors');
  for (let i = 0; i < 3; i++) await page.keyboard.press('Alt+Shift+ArrowRight');
  await expect(status).toContainText('9 selected');
  await page.keyboard.type('Z');
  await expect(lines.nth(0)).toHaveText('Z1');
  await expect(lines.nth(1)).toHaveText('Z2');
  await expect(lines.nth(2)).toHaveText('Z3');

  // Up shrinks the box again
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('Alt+Shift+ArrowDown');
  await page.keyboard.press('Alt+Shift+ArrowDown');
  await expect(status).toContainText('3 cursors');
  await page.keyboard.press('Alt+Shift+ArrowUp');
  await expect(status).toContainText('2 cursors');
  // Esc is back to one cursor, and Ctrl+Alt+Down adds a cursor below
  await page.keyboard.press('Escape');
  await page.keyboard.press('ControlOrMeta+Alt+ArrowDown');
  await expect(status).toContainText('2 cursors');
  await page.keyboard.press('Escape');
  await expect(status).not.toContainText('cursors');
  await expect(editor).toBeFocused();
});

test('Enter starts the next line where the current one starts, and Tab goes to the next stop', async ({ page }) => {
  const { lines, status } = await open(page, 'steps:\n  - task: CmdLine@1\n    inputs:');
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await expect(status).toContainText('Ln 3, Col 3');
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.press('Enter');
  await expect(status).toContainText('Ln 5, Col 5');
  await page.keyboard.press('Tab');
  await expect(status).toContainText('Ln 5, Col 7');
  await page.keyboard.type('script: x');
  await expect(lines.nth(4)).toHaveText('      script: x');
  await page.keyboard.press('ControlOrMeta+Enter');
  await expect(status).toContainText('Ln 6, Col 7');
});

test('Notepad++ line keys: move, duplicate, comment, delete, occurrences, join, save', async ({ page }) => {
  const { editor, lines, status } = await open(page, 'one: 1\ntwo: 2\nthree: 3\n');
  await lines.nth(0).click();
  await page.keyboard.press('Alt+ArrowDown');
  await expect(lines.nth(0)).toHaveText('two: 2');
  await expect(lines.nth(1)).toHaveText('one: 1');
  await page.keyboard.press('ControlOrMeta+d');
  await expect(lines.nth(1)).toHaveText('one: 1');
  await expect(lines.nth(2)).toHaveText('one: 1');
  await page.keyboard.press('Control+Shift+ArrowDown');
  await expect(lines.nth(3)).toHaveText('three: 3'); // the copies are equal: the second moved, not the next line
  await page.keyboard.press('Control+q');
  await expect(lines.nth(2)).toHaveText('# one: 1');
  await page.keyboard.press('ControlOrMeta+Shift+K');
  await expect(lines.nth(2)).toHaveText('one: 1');
  await page.keyboard.press('ControlOrMeta+k');
  await expect(lines.nth(2)).toHaveText('# one: 1');
  await page.keyboard.press('ControlOrMeta+l');
  await expect(lines.nth(2)).toHaveText('three: 3');

  // Ctrl+J joins the line with the next one
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('ControlOrMeta+j');
  await expect(lines.nth(0)).toHaveText('two: 2 one: 1');
  await page.keyboard.press('ControlOrMeta+Shift+Enter');
  await expect(lines.nth(0)).toHaveText('');
  await expect(lines.nth(1)).toHaveText('two: 2 one: 1');

  await type(page, editor, 'x: 1\nx: 2\nx: 3\n');
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('ControlOrMeta+F3');
  await page.keyboard.press('Alt+Enter');
  await expect(status).toContainText('3 cursors');
  await page.keyboard.type('y');
  await expect(lines.nth(2)).toHaveText('y: 3');

  // Ctrl+S opens the save dialog and the browser's own save does not
  await page.keyboard.press('ControlOrMeta+s');
  const dialog = page.getByRole('dialog', { name: 'Save broken.yml' });
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  // Esc then Tab leaves the editor, since Tab alone indents
  await editor.click();
  await page.keyboard.press('Escape');
  await page.keyboard.press('Tab');
  await expect(editor).not.toBeFocused();
});

test('indent guides follow the nesting, the status bar shows the caret and the key help lists the keys', async ({ page }) => {
  const { editor, lines, status } = await open(page, 'a: 1\nb:\n  c:\n    d: 4\n  e: 5\nf: 6\n');
  await expect(lines.nth(0)).not.toHaveClass(/cm-ig/);
  await expect(lines.nth(2)).toHaveClass(/cm-ig-1/);
  await expect(lines.nth(3)).toHaveClass(/cm-ig-2/);
  await expect(lines.nth(3)).toHaveCSS('background-image', /gradient/);
  // the guide of the block holding the caret is the active one, on its lines only
  await lines.nth(3).click();
  await expect(status).toContainText('Ln 4');
  await expect(lines.nth(3)).toHaveClass(/cm-ig-a1/);
  await expect(lines.nth(4)).not.toHaveClass(/cm-ig-a/);
  await expect(page.locator('.cm-ig-a1')).toHaveCount(1);
  await expect(status).toContainText('Spaces: 2');
  await expect(status).toContainText('YAML');

  const whitespace = page.getByRole('button', { name: 'Show whitespace' });
  await whitespace.click();
  await expect(whitespace).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.cm-highlightSpace').first()).toBeAttached();
  await shot(page, 'pipeline-editor');

  // the key list opens in a tab of its own
  const opened = page.waitForEvent('popup');
  await page.getByRole('link', { name: 'Keyboard shortcuts' }).click();
  const help = await opened;
  for (const group of ['Selection', 'Multi-cursor', 'Lines', 'Folding', 'Search', 'Completion', 'File']) await expect(help.getByRole('heading', { name: group, exact: true })).toBeVisible();
  await expect(help.getByText('Ctrl+Shift+D', { exact: true })).toBeVisible();
  await help.close();
  await expect(editor).toBeVisible();
});

test('find and replace floats at the top right, counts the matches and replaces them', async ({ page }) => {
  const { editor, lines } = await open(page, 'env: dev\nstage: Dev\nname: devices\nlast: dev\n');
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('ControlOrMeta+f');
  const panel = page.getByRole('search', { name: 'Find in the file' });
  const find = panel.getByRole('textbox', { name: 'Find', exact: true });
  const count = panel.getByRole('status');
  await expect(find).toBeFocused();
  await page.keyboard.type('dev');
  await expect(count).toHaveText('4 found');
  await page.keyboard.press('Enter');
  await expect(count).toHaveText('1 of 4');
  await page.keyboard.press('Shift+Enter');
  await expect(count).toHaveText('4 of 4');

  // over the text at the right, and the text does not move
  const cm = await page.locator('.cm-editor').boundingBox();
  const box = await panel.boundingBox();
  expect(box.y - cm.y).toBeLessThan(16);
  expect(cm.x + cm.width - (box.x + box.width)).toBeLessThan(32);
  expect((await lines.nth(0).boundingBox()).y).toBeLessThan(box.y + box.height);

  await panel.getByRole('button', { name: 'Match case' }).click();
  await expect(count).toHaveText('3 of 3');
  await panel.getByRole('button', { name: 'Whole word' }).click();
  await expect(count).toHaveText('2 of 2');
  await shot(page, 'editor-find');

  // Ctrl+H from inside the panel opens the replace row
  await find.click();
  await page.keyboard.press('Control+h');
  await panel.getByRole('textbox', { name: 'Replace with' }).fill('test');
  await shot(page, 'editor-replace');
  // pressed again in the panel, the keys keep the search and the replacement
  for (const key of ['Control+h', 'ControlOrMeta+f']) {
    await panel.getByRole('textbox', { name: 'Replace with' }).click();
    await page.keyboard.press(key);
    await expect(find).toBeFocused();
    await expect(find).toHaveValue('dev');
    await expect(panel.getByRole('textbox', { name: 'Replace with' })).toHaveValue('test');
  }
  await panel.getByRole('button', { name: 'Replace this match' }).click();
  await expect(lines.nth(3)).toHaveText('last: test');
  await expect(count).toHaveText('1 of 1');
  await panel.getByRole('button', { name: 'Replace all' }).click();
  await expect(lines.nth(0)).toHaveText('env: test');
  await expect(lines.nth(2)).toHaveText('name: devices');
  await expect(count).toHaveText('No matches');
  await expect(panel.getByRole('button', { name: 'Next match' })).toBeDisabled();

  // Esc closes it and the text has the keys again; Ctrl+F takes the selected word
  await find.click();
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await expect(editor).toBeFocused();
  await lines.nth(2).getByText('devices').dblclick();
  await page.keyboard.press('ControlOrMeta+f');
  await expect(find).toHaveValue('devices');
  await expect(panel.getByRole('textbox', { name: 'Replace with' })).toHaveValue('test');
  await expect(count).toHaveText('1 of 1');

  // in a narrow editor the panel has a strip of its own above the text
  await page.setViewportSize({ width: 390, height: 844 });
  const narrow = await panel.boundingBox();
  expect((await lines.nth(0).boundingBox()).y).toBeGreaterThanOrEqual(narrow.y + narrow.height);
  expect(narrow.x + narrow.width).toBeLessThanOrEqual(390);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await shot(page, 'editor-find-phone');
});

test('full screen fills the viewport, the outline jumps to a line, and Visualize draws a stage arrow', async ({ page }) => {
  const yaml = `pool: linux
stages:
  - stage: build
    jobs:
      - job: compile
        steps:
          - bash: echo build
  - stage: ship
    dependsOn: build
    jobs:
      - job: push
        steps:
          - bash: echo ship
`;
  const { status } = await open(page, yaml);

  // Full screen lifts the editor past 75% of the viewport height; Escape restores it.
  const vh = page.viewportSize().height;
  const cm = page.locator('.cm-editor');
  await page.getByRole('button', { name: 'Full screen' }).click();
  await expect.poll(async () => (await cm.boundingBox()).height).toBeGreaterThan(vh * 0.75);
  await page.keyboard.press('Escape');
  await expect.poll(async () => (await cm.boundingBox()).height).toBeLessThan(vh * 0.75);

  // The outline jumps the caret: clicking the second stage moves it to line 8 (the "- stage: ship").
  await page.getByRole('button', { name: 'Outline', exact: true }).click();
  await page.locator('aside button[title="Go to line 8"]').click();
  await expect(status).toContainText('Ln 8');

  // Visualize draws one arrow (build -> ship) once the text compiles.
  await page.getByRole('button', { name: 'Validate' }).click();
  await expect(page.getByText('The YAML compiles.')).toBeVisible();
  await page.getByRole('button', { name: 'Visualize', exact: true }).click();
  await expect(page.locator('svg [data-edge]')).toHaveCount(1);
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
