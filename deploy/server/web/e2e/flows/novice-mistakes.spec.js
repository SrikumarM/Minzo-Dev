// SPDX-License-Identifier: Apache-2.0
//
// A user who does not know the product and makes the usual mistakes: sends forms empty, types
// names the server cannot take, pastes a URL without its scheme or a token with spaces, presses
// Save twice, leaves a form by Escape, Back or reload, opens links to things that do not exist,
// imports files that are not task bundles, and signs in carelessly. Each time the app must say
// what is wrong, keep what was typed, stay usable and store nothing wrong.
import { test, expect, as, seed, shot } from '../setup.mjs';
import { ALL_4XX, PNG, api, pageProblems, zip } from '../novice.mjs';

const toast = (page, text) => page.getByRole('status').filter({ hasText: text });

// usable asserts the page is whole: content in the app root, nothing loading after 10 s, and no
// stray "undefined", "NaN", "[object Object]" or stack trace.
async function usable(page) {
  await expect(page.locator('#root')).not.toBeEmpty();
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0, { timeout: 10_000 });
  expect(await pageProblems(page)).toEqual([]);
}

// writes records every call that would change something on the server.
function writes(page) {
  const sent = [];
  page.on('request', (r) => {
    if (r.method() !== 'GET' && new URL(r.url()).pathname.startsWith('/api/')) sent.push(`${r.method()} ${new URL(r.url()).pathname}`);
  });
  return sent;
}

// emptyStop asserts that the empty form was stopped before it left the page: the dialog is open,
// the first empty required field holds focus with the browser's own message, and nothing was sent.
async function emptyStop(page, dialog, sent) {
  await expect(dialog).toBeVisible();
  const focused = dialog.locator(':focus');
  await expect(focused).toHaveCount(1);
  expect(await focused.evaluate((el) => el.validity.valueMissing && el.validationMessage.length > 0), 'the empty field says it needs a value').toBe(true);
  expect(sent).toEqual([]);
}

test.use({ storageState: as('admin'), allowCalls: ALL_4XX });

test.describe('every create form sent empty is stopped with the field to fill', () => {
  // [page, button that opens it, dialog title, submit]
  const FORMS = [
    ['/organization/projects', 'New project', 'New project', 'Create project'],
    ['/pools', 'New pool', 'New pool', 'Create pool'],
    ['/agents/tokens', 'Create token', 'Create token', 'Create token'],
    ['/p/web/connections', 'New connection', 'New connection', 'Create connection'],
    ['/user-management/users', 'New user', 'New user', 'Create user'],
    ['/user-management/roles', 'New role', 'New role', 'Create role'],
    ['/p/web/library', 'New variable group', 'New variable group', 'Create group'],
    ['/p/web/environments', 'New environment', 'New environment', 'Create environment'],
  ];
  for (const [path, opener, title, submit] of FORMS) {
    test(`${title}: Create on an empty form`, async ({ page }) => {
      await page.goto(path);
      await page.getByRole('button', { name: opener, exact: true }).first().click();
      const dialog = page.getByRole('dialog', { name: title });
      await expect(dialog).toBeVisible();
      const sent = writes(page);
      await dialog.getByRole('button', { name: submit, exact: true }).click();
      await emptyStop(page, dialog, sent);
      // pressing Enter in the empty field is stopped the same way
      await page.keyboard.press('Enter');
      await emptyStop(page, dialog, sent);
      await usable(page);
    });
  }

  test('New pipeline: Check stays off until a repository path is typed, and skipping to a later step does not break', async ({ page }) => {
    await page.goto('/p/Mixed-Case/pipelines/new');
    await page.getByRole('button', { name: /Mixed-Case-git/ }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Select a repository' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Check', exact: true })).toBeDisabled();
    await expect(page.getByText('The path under the connection, for example team/web.')).toBeVisible();
    await page.getByLabel('Repository path').fill('   ');
    await expect(page.getByRole('button', { name: 'Check', exact: true })).toBeDisabled();
    await usable(page);
    // a novice pastes a later step's address with nothing chosen
    for (const step of ['configure', 'review']) {
      await page.goto(`/p/Mixed-Case/pipelines/new?step=${step}`);
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await usable(page);
    }
  });

  test('New pipeline: Save with the name cleared stays off and asks for a name', async ({ page }) => {
    await page.goto('/p/Mixed-Case/pipelines/new?step=review&connection=Mixed-Case-git&repo=team%2Fplatform&branch=main&template=go');
    await expect(page.getByRole('heading', { level: 1, name: 'Review your pipeline YAML' })).toBeVisible();
    const sent = writes(page);
    const name = page.getByRole('textbox', { name: /^Name/ });
    await name.fill('   ');
    await expect(page.getByText('Enter a name.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
    await name.press('Enter');
    expect(sent.filter((s) => s.startsWith('POST /api/projects/Mixed-Case/pipelines'))).toEqual([]);
    await expect(page).toHaveURL(/step=review/);
    await usable(page);
  });

  test('Import task and Upload version stay off with nothing chosen and say what to choose', async ({ page }) => {
    await page.goto('/agents/tasks');
    await page.getByRole('button', { name: 'Import task' }).click();
    let dialog = page.getByRole('dialog', { name: 'Import task' });
    await expect(dialog.getByRole('button', { name: 'Import task' })).toBeDisabled();
    await expect(dialog).toContainText('Each zip has task.yaml at its root');
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await page.goto('/agents/binaries/versions');
    await page.getByRole('button', { name: 'Upload version' }).click();
    dialog = page.getByRole('dialog', { name: 'Upload agent version' });
    await expect(dialog.getByRole('button', { name: 'Upload', exact: true })).toBeDisabled();
    await expect(dialog).toContainText('Each file carries its version in its name');
    await usable(page);
  });
});

test.describe('names the server cannot take', () => {
  const RULE = "Name must be 1 to 64 characters from A-Z, a-z, 0-9, '.', '_' and '-', starting with a letter or digit.";
  const BAD = ['my project', 'rocket 🚀', '-dash', '...'];

  // the projects made here go again, so the project switcher of later flows lists what it expects
  test.afterAll(async ({ playwright }) => {
    const client = await api(playwright);
    const { items } = await (await client.get('/api/projects')).json();
    for (const p of items.filter((p) => p.name === 'my-project' || p.name.startsWith('nooo'))) {
      const res = await client.delete(`/api/projects/${p.id}`);
      expect(res.ok(), `delete project ${p.name}: ${res.status()}`).toBe(true);
    }
  });

  test('a project named with spaces, an emoji, a leading dash or only dots is refused with the rule, and the name stays typed', async ({ page, playwright }) => {
    await page.goto('/organization/projects');
    await page.getByRole('button', { name: 'New project' }).click();
    const dialog = page.getByRole('dialog', { name: 'New project' });
    const name = dialog.getByLabel(/^Name/);
    for (const bad of BAD) {
      await name.fill(bad);
      await dialog.getByRole('button', { name: 'Create project' }).click();
      await expect(dialog.getByRole('alert')).toHaveText(RULE);
      await expect(name).toHaveValue(bad);
    }
    await shot(page, 'novice-project-bad-name', [{ width: 1280, height: 800 }]);
    // the rule goes once the name is fixed, and the project is made under the fixed name
    await name.fill('my-project');
    await dialog.getByRole('button', { name: 'Create project' }).click();
    await expect(toast(page, 'Project my-project created')).toBeVisible();
    const stored = await (await (await api(playwright)).get('/api/projects')).text();
    for (const bad of BAD) expect(stored).not.toContain(JSON.stringify(bad));
    await usable(page);
  });

  test('a project that differs only in letter case from web is refused and names the clash', async ({ page }) => {
    await page.goto('/organization/projects');
    await page.getByRole('button', { name: 'New project' }).click();
    const dialog = page.getByRole('dialog', { name: 'New project' });
    await dialog.getByLabel(/^Name/).fill('WEB');
    await dialog.getByRole('button', { name: 'Create project' }).click();
    await expect(dialog.getByRole('alert')).toHaveText('Project "WEB" exists; names ignore case.');
    await expect(dialog.getByLabel(/^Name/)).toHaveValue('WEB');
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await usable(page);
  });

  test('a 200-character name is cut to the 64 the field takes, and exactly what the field shows is stored', async ({ page, playwright }) => {
    await page.goto('/organization/projects');
    await page.getByRole('button', { name: 'New project' }).click();
    const dialog = page.getByRole('dialog', { name: 'New project' });
    const long = 'n' + 'o'.repeat(199);
    await dialog.getByLabel(/^Name/).fill(long);
    const shown = await dialog.getByLabel(/^Name/).inputValue();
    expect(shown).toBe(long.slice(0, 64));
    await dialog.getByRole('button', { name: 'Create project' }).click();
    await expect(toast(page, `Project ${shown} created`)).toBeVisible();
    const stored = await (await (await api(playwright)).get('/api/projects')).text();
    expect(stored).toContain(JSON.stringify(shown));
    expect(stored).not.toContain(long.slice(0, 65));
    await usable(page);
  });

  test('an environment and a pool with a bad name are refused with a message in the form', async ({ page }) => {
    await page.goto('/p/web/environments');
    await page.getByRole('button', { name: 'New environment' }).click();
    let dialog = page.getByRole('dialog', { name: 'New environment' });
    await dialog.getByLabel(/^Name/).fill('my env');
    await dialog.getByRole('button', { name: 'Create environment' }).click();
    await expect(dialog.getByRole('alert')).toContainText(/letter or digit|characters/);
    await expect(dialog.getByLabel(/^Name/)).toHaveValue('my env');
    await dialog.getByRole('button', { name: 'Cancel' }).click();

    await page.goto('/pools');
    await page.getByRole('button', { name: 'New pool' }).click();
    dialog = page.getByRole('dialog', { name: 'New pool' });
    await dialog.getByLabel(/^Name/).fill('...');
    await dialog.getByRole('button', { name: 'Create pool' }).click();
    await expect(dialog.getByRole('alert')).toContainText(/letter or digit|characters/);
    await expect(dialog.getByLabel(/^Name/)).toHaveValue('...');
    await usable(page);
  });
});

test.describe('pasted values', () => {
  test('a URL without https:// is stopped by the URL field, and nothing is sent', async ({ page }) => {
    await page.goto('/p/web/connections');
    await page.getByRole('button', { name: 'New connection' }).click();
    const dialog = page.getByRole('dialog', { name: 'New connection' });
    await dialog.getByLabel('Name', { exact: true }).fill('novice-host');
    const url = dialog.getByLabel(/^URL/);
    await url.fill('git.example.internal');
    await dialog.getByRole('textbox', { name: /^Token/ }).fill('novice-token');
    const sent = writes(page);
    await dialog.getByRole('button', { name: 'Create connection' }).click();
    await expect(url).toBeFocused();
    expect(await url.evaluate((el) => el.validity.typeMismatch && el.validationMessage.length > 0)).toBe(true);
    expect(sent).toEqual([]);
    await expect(url).toHaveValue('git.example.internal');
    await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue('novice-host');
    await usable(page);
  });

  test('a token pasted with spaces around it is not stored with the spaces', async ({ page }) => {
    await page.goto('/p/web/connections');
    await page.getByRole('button', { name: 'New connection' }).click();
    const dialog = page.getByRole('dialog', { name: 'New connection' });
    await dialog.getByLabel('Name', { exact: true }).fill('novice-spaced-token');
    await dialog.getByLabel(/^URL/).fill('https://git.example.internal');
    await dialog.getByRole('textbox', { name: /^Token/ }).fill('  novice-pat-123  ');
    const body = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/api/connections')).then((r) => r.postData());
    await dialog.getByRole('button', { name: 'Create connection' }).click();
    expect(await body).not.toContain('"  novice-pat-123  "');
  });
});

test.describe('impatient and lost', () => {
  // in Mixed-Case, which only case.spec.js reads, so web's lists stay as other flows expect
  test('Create pressed twice fast makes one environment', async ({ page, playwright }) => {
    await page.goto('/p/Mixed-Case/environments');
    await page.getByRole('button', { name: 'New environment' }).click();
    const dialog = page.getByRole('dialog', { name: 'New environment' });
    await dialog.getByLabel(/^Name/).fill('novice-twice');
    const posts = writes(page);
    await dialog.getByRole('button', { name: 'Create environment' }).dblclick();
    await expect(dialog).toBeHidden();
    await expect(toast(page, 'novice-twice')).toBeVisible();
    expect(posts.filter((p) => p === 'POST /api/environments')).toHaveLength(1);
    const list = await (await (await api(playwright)).get('/api/environments?project=Mixed-Case')).text();
    expect(list.split('"novice-twice"').length - 1).toBe(1);
    await page.reload();
    await expect(page.getByRole('main').getByRole('link', { name: 'novice-twice', exact: true })).toHaveCount(1);
    await usable(page);
  });

  test('Escape or Cancel halfway, then open again: a fresh form, and nothing was made', async ({ page, playwright }) => {
    await page.goto('/p/web/environments');
    const open = async () => {
      await page.getByRole('button', { name: 'New environment' }).click();
      return page.getByRole('dialog', { name: 'New environment' });
    };
    let dialog = await open();
    await dialog.getByLabel(/^Name/).fill('novice-halfway');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    dialog = await open();
    await expect(dialog.getByLabel(/^Name/)).toHaveValue('');
    await expect(dialog.getByRole('alert')).toHaveCount(0);
    await dialog.getByLabel(/^Name/).fill('my env'); // refused, then Cancel
    await dialog.getByRole('button', { name: 'Create environment' }).click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    dialog = await open();
    await expect(dialog.getByLabel(/^Name/)).toHaveValue('');
    await expect(dialog.getByRole('alert')).toHaveCount(0);
    await dialog.getByRole('button', { name: 'Close' }).click();
    const list = await (await (await api(playwright)).get('/api/environments?project=web')).text();
    expect(list).not.toContain('novice-halfway');
    await usable(page);
  });

  test('Back in the middle of a dialog leaves the page cleanly, and Forward does not bring a stale dialog', async ({ page, playwright }) => {
    await page.goto('/p/web/pipelines');
    await page.goto('/p/web/environments');
    await page.getByRole('button', { name: 'New environment' }).click();
    await page.getByRole('dialog', { name: 'New environment' }).getByLabel(/^Name/).fill('novice-back');
    await page.goBack();
    // either the dialog closed with the page, or Back only closed it; never a dialog over another page
    if (new URL(page.url()).pathname !== '/p/web/environments') await expect(page.locator('dialog[open]')).toHaveCount(0);
    await usable(page);
    await page.goForward();
    await expect(page.getByRole('heading', { level: 1, name: 'Environments' })).toBeVisible();
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    const list = await (await (await api(playwright)).get('/api/environments?project=web')).text();
    expect(list).not.toContain('novice-back');
    await usable(page);
  });

  test('reloading the page in the middle of a form drops the form and makes nothing', async ({ page, playwright }) => {
    await page.goto('/organization/projects');
    await page.getByRole('button', { name: 'New project' }).click();
    await page.getByRole('dialog', { name: 'New project' }).getByLabel(/^Name/).fill('novice-reload');
    await page.reload();
    await expect(page.getByRole('heading', { level: 1, name: 'Projects' })).toBeVisible();
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    const stored = await (await (await api(playwright)).get('/api/projects')).text();
    expect(stored).not.toContain('novice-reload');
    await usable(page);
  });
});

test.describe('links to things that do not exist', () => {
  // the server's 404 for each is expected; what matters is what the page tells the user
  const LINKS = ['/projects/nope', '/p/nope', '/p/nope/pipelines', '/agents/tasks/xyz', '/runs/999999', '/runs/abc', '/p/web/pipelines/999999', '/p/web/environments/999999', '/templates/999999'];
  for (const link of LINKS) {
    test(`${link} says it is not there, with a way on`, async ({ page }) => {
      await page.goto(link);
      // /templates/999999 shows only the alert "Template library not found.", without a page heading
      await expect(page.getByRole('main').getByRole('heading', { level: 1 }).or(page.getByRole('main').getByRole('alert')).first()).toBeVisible();
      await expect(page.getByRole('main')).toContainText(/not found|no (page|project|run|pipeline|environment|template|library)|does not exist|cannot be found|is not there/i);
      await expect(page.getByRole('button', { name: 'Retry' }), 'Retry cannot fix a missing item').toHaveCount(0);
      await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link').first()).toBeVisible();
      await usable(page);
    });
  }
});

test.describe('files that are not what they should be', () => {
  // the browser asks before leaving a page with an upload under way; these flows wait instead
  const importFile = async (page, file) => {
    await page.goto('/agents/tasks');
    await page.getByRole('button', { name: 'Import task' }).click();
    const dialog = page.getByRole('dialog', { name: 'Import task' });
    await dialog.locator('input[type=file]').setInputFiles(file);
    return dialog;
  };
  const card = (page) => page.getByRole('region', { name: 'Uploads' });

  test('a text file is flagged as not a .zip and Import stays off', async ({ page }) => {
    const dialog = await importFile(page, { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('my notes') });
    await expect(dialog).toContainText('notes.txt');
    await expect(dialog).toContainText('not a .zip file');
    await expect(dialog.getByRole('button', { name: 'Import task' })).toBeDisabled();
    await usable(page);
  });

  for (const [what, file, why] of [
    ['an empty zip', { name: 'empty.zip', mimeType: 'application/zip', buffer: zip({}) }, 'The bundle has no task.yaml at its root.'],
    ['a picture renamed to .zip', { name: 'holiday.zip', mimeType: 'application/zip', buffer: PNG }, /^The bundle is not a zip file/],
    ['a zip without task.yaml', { name: 'readme-only.zip', mimeType: 'application/zip', buffer: zip({ 'readme.txt': 'hello' }) }, 'The bundle has no task.yaml at its root.'],
    ['a zip whose task.yaml is broken', { name: 'broken-yaml.zip', mimeType: 'application/zip', buffer: zip({ 'task.yaml': 'name: [unclosed\n' }) }, /^Task\.yaml: .*line 1/],
  ]) {
    test(`${what} is refused in the upload card with the reason, and no task is listed`, async ({ page, playwright }) => {
      const dialog = await importFile(page, file);
      await dialog.getByRole('button', { name: 'Import task' }).click();
      await expect(dialog).toBeHidden();
      await expect(card(page).getByRole('status')).toHaveText('The task was not imported', { timeout: 15_000 });
      await expect(card(page).getByRole('listitem').filter({ hasText: file.name })).toContainText('Refused');
      await expect(card(page).getByRole('alert')).toHaveText(why);
      await shot(page, `novice-import-${file.name.replace('.zip', '')}`, [{ width: 1280, height: 800 }]);
      const tasks = await (await (await api(playwright)).get('/api/tasks')).json();
      expect(tasks.items.filter((t) => !t.builtIn)).toEqual([]);
      await expect(page.getByText('No task is imported yet.', { exact: false })).toBeVisible();
      await card(page).getByRole('button', { name: 'Close uploads' }).click();
      await usable(page);
    });
  }

  test('an agent version with a bad file name is flagged before upload and Upload stays off', async ({ page }) => {
    await page.goto('/agents/binaries/versions');
    await page.getByRole('button', { name: 'Upload version' }).click();
    const dialog = page.getByRole('dialog', { name: 'Upload agent version' });
    await dialog.locator('input[type=file]').setInputFiles({ name: 'agent v2 final.exe', mimeType: 'application/octet-stream', buffer: Buffer.from('MZ not really') });
    await expect(dialog.getByRole('region', { name: 'Chosen files' })).toContainText('agent v2 final.exe is not one of');
    await expect(dialog.getByRole('alert')).toContainText('agent v2 final.exe is not one of minzo-client-linux-amd64-<version>');
    await expect(dialog.getByRole('button', { name: 'Upload', exact: true })).toBeDisabled();
    await usable(page);
  });
});

test.describe('signing in carelessly', () => {
  test.use({ storageState: { cookies: [], origins: [] } });
  // dev.user is used by no other scenario here; three form sign-ins stay under the 5 a minute.
  const signIn = async (page, username, password) => {
    await page.goto('/login');
    await page.getByLabel('Username').fill(username);
    await page.getByLabel('Password').fill(password);
    await page.getByRole('button', { name: 'Sign in' }).click();
  };

  test('a wrong password says both may be wrong and keeps the username', async ({ page }) => {
    await signIn(page, 'dev.user', 'not-my-password');
    await expect(page.getByRole('alert')).toHaveText('Username or password does not match. Check both and try again.');
    await expect(page.getByLabel('Username')).toHaveValue('dev.user');
    await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible();
    await usable(page);
  });

  test('the username in other letter case signs in', async ({ page }) => {
    await signIn(page, 'DEV.User', seed().users['dev.user']);
    await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeHidden();
    await usable(page);
  });

  test('spaces around the username still sign in', async ({ page }) => {
    await signIn(page, '  dev.user  ', seed().users['dev.user']);
    await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeHidden();
    await usable(page);
  });
});

test.describe('a viewer tries what only an admin may', () => {
  test.use({ storageState: as('viewer') });

  test('the create buttons are not offered, and admin screens say which permission is missing', async ({ page }) => {
    for (const [path, button] of [
      ['/p/web/environments', 'New environment'],
      ['/p/web/library', 'New variable group'],
      ['/p/web/connections', 'New connection'],
      ['/p/web/pipelines', 'New pipeline'],
    ]) {
      await page.goto(path);
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await expect(page.getByRole('button', { name: button })).toHaveCount(0);
      await expect(page.getByRole('link', { name: button })).toHaveCount(0);
      await usable(page);
    }
    await page.goto('/p/web/pipelines/new');
    await expect(page.getByText('You do not have permission to create pipelines in web. Ask an administrator for a role that allows it.')).toBeVisible();
    for (const [path, perm] of [
      ['/agents', 'agents.view'],
      ['/user-management/users', 'users.view'],
    ]) {
      await page.goto(path);
      await expect(page.getByRole('main')).toContainText(`Missing permission ${perm}.`);
      await expect(page.getByRole('button', { name: /^New / })).toHaveCount(0);
      await usable(page);
    }
    await shot(page, 'novice-viewer-users', [{ width: 1280, height: 800 }]);
  });
});
