// SPDX-License-Identifier: Apache-2.0
//
// The New pipeline wizard (ADR 0026): Connect, Select, Configure and Review on one page whose
// address holds the state. The harness's git host is a generic-git connection (it cannot list
// repositories, so the typed-path fallback runs against it) and answers the github list call, so a
// github-kind connection made here lists repositories. That connection holds a token, which the
// host's git side refuses, so reading its branches fails with a 422 and the wizard goes on with
// the default branch. Pipelines are created in project Mixed-Case, which only the case flow reads (the global Admin is a Viewer in platform).
import { test, expect, as, shot } from '../setup.mjs';

test.use({
  storageState: as('admin'),
  allowCalls: ['422 /api/projects/Mixed-Case/pipeline-checks', '409 /api/projects/Mixed-Case/pipelines'],
});

const NEW = '/p/Mixed-Case/pipelines/new';
const heading = (page, name) => expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
const row = (page, name) => page.getByRole('button', { name });

// toConfigure goes through Connect and the typed path of team/platform to Configure.
async function toConfigure(page) {
  await page.goto(NEW);
  await heading(page, 'Where is your code?');
  await row(page, /Mixed-Case-git/).click();
  await heading(page, 'Select a repository');
  await page.getByLabel('Repository path').fill('team/platform');
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByText('was found. Its default branch is main.')).toBeVisible();
  await page.getByRole('button', { name: 'Continue' }).click();
  await heading(page, 'Configure your pipeline');
}

test('connect, typed path, starter, review and Save make a pipeline', async ({ page }) => {
  await page.goto(NEW);
  await heading(page, 'Where is your code?');
  const list = page.getByRole('list', { name: 'Git connections' });
  await expect(list.getByRole('listitem')).toHaveCount(1);
  await expect(list.getByText('YAML', { exact: true })).toBeVisible();
  await expect(list.getByText(/^Generic git at /)).toBeVisible();
  await expect(page.getByText('New pipeline', { exact: true })).toBeVisible();
  await shot(page, 'wizard-1-connect');

  await row(page, /Mixed-Case-git/).click();
  await heading(page, 'Select a repository');
  await expect(page).toHaveURL(/step=select&connection=Mixed-Case-git$/);
  // generic git cannot list: the bar is replaced by a typed path that a Check reads from the host
  await expect(page.getByRole('searchbox')).toHaveCount(0);
  await page.getByLabel('Repository path').fill('team/nowhere');
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('Cannot read repository team/nowhere');
  await page.getByLabel('Repository path').fill('team/platform');
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByRole('combobox', { name: 'Branch' })).toHaveValue('main');
  await shot(page, 'wizard-2-select');
  await page.getByRole('button', { name: 'Continue' }).click();

  await heading(page, 'Configure your pipeline');
  await expect(page).toHaveURL(/step=configure&connection=Mixed-Case-git&repo=team%2Fplatform&branch=main$/);
  await expect(page.getByRole('list', { name: 'Starter pipelines' }).getByRole('listitem')).toHaveCount(7); // fewer than 8: no Show more
  await expect(page.getByRole('button', { name: 'Show more' })).toHaveCount(0);
  await expect(row(page, /^Existing YAML file/)).toBeVisible();
  await shot(page, 'wizard-3-configure');
  await row(page, /^Go/).click();

  await heading(page, 'Review your pipeline YAML');
  await expect(page).toHaveURL(/template=go$/);
  await expect(page.getByRole('textbox', { name: /^Name/ })).toHaveValue('platform');
  await expect(page.getByLabel('YAML path')).toHaveValue('pipeline.yml');
  await expect(page.getByText('Commit this file to team/platform@main as pipeline.yml, then Save. The server never writes to your repository.')).toBeVisible();
  const code = page.getByLabel('YAML', { exact: true });
  await expect(code).toContainText('steps');
  await expect(code.getByText('1', { exact: true })).toBeVisible(); // line numbers
  await shot(page, 'wizard-4-review');

  // the harness repository already holds pipeline.yml: the check finds it and a run is allowed;
  // another path is not there yet, so Save and run waits while Save does not
  await expect(page.getByRole('button', { name: 'Save and run' })).toBeDisabled();
  await page.getByRole('button', { name: 'Check again' }).click();
  await expect(page.getByText('The file exists and compiles.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save and run' })).toBeEnabled();
  await page.getByLabel('YAML path').fill('ci/new.yml');
  await expect(page.getByRole('button', { name: 'Save and run' })).toBeDisabled();
  await page.getByRole('button', { name: 'Check again' }).click();
  await expect(page.getByText('ci/new.yml is not in team/platform@main yet. Commit it, then check again.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save and run' })).toBeDisabled();
  await page.getByLabel('YAML path').fill('pipeline.yml');

  // edits are client-side: a broken text is caught by Check YAML and survives a reload
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByLabel('YAML', { exact: true }).fill('steps: [\n');
  await page.getByRole('button', { name: 'Check YAML' }).click();
  await expect(page.getByRole('alert').filter({ hasText: 'The YAML does not compile.' })).toBeVisible();
  await page.reload();
  await heading(page, 'Review your pipeline YAML');
  await expect(code).toContainText('steps: [');
  await page.getByRole('button', { name: 'Discard edits' }).click();
  await expect(code).not.toContainText('steps: [');

  await page.getByRole('textbox', { name: /^Name/ }).fill('wiz-go');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'wiz-go' })).toBeVisible();
  await expect(page).toHaveURL(/\/p\/Mixed-Case\/pipelines\/\d+$/);

  // the same name again, in another case: 409 on the field
  await page.goto(`${NEW}?step=review&connection=Mixed-Case-git&repo=team%2Fplatform&branch=main&template=go`);
  await page.getByRole('textbox', { name: /^Name/ }).fill('WIZ-GO');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText(/already|exists/i);
  await expect(page.getByRole('textbox', { name: /^Name/ })).toHaveAttribute('aria-invalid', 'true');
  await expect(page).toHaveURL(/step=review/);
});

test('an existing file is checked, its diagnostics shown, and Save and run queues a run', async ({ page }) => {
  await toConfigure(page);
  await row(page, /^Existing YAML file/).click();
  const path = page.getByLabel('YAML path');
  // opening the panel read the usual place once: the file that exists is suggested, and every
  // YAML file on the branch is listed to pick from
  await expect(page.getByText('pipeline.yml')).toBeVisible();
  await expect(page.getByText(/^YAML files on main \(\d+\)$/)).toBeVisible();
  await path.fill('ci/missing.yml');
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('There is no ci/missing.yml on main.');
  await expect(page.getByRole('button', { name: 'Continue' })).toBeDisabled();
  await shot(page, 'wizard-3-existing');
  await path.fill('pipeline.yml');
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByText('Found pipeline.yml, and it compiles.')).toBeVisible();
  await page.getByRole('button', { name: 'Continue' }).click();

  await heading(page, 'Review your pipeline YAML');
  await expect(page.getByText('Found at pipeline.yml, compiles.')).toBeVisible();
  await expect(page.getByLabel('YAML', { exact: true })).toContainText('echo platform');
  await expect(page.getByLabel('YAML path')).toHaveValue('pipeline.yml');
  // a stale check does not allow a run: another path leaves the button off until checked again
  await page.getByLabel('YAML path').fill('other.yml');
  await expect(page.getByRole('button', { name: 'Save and run' })).toBeDisabled();
  await page.getByLabel('YAML path').fill('pipeline.yml');
  await page.getByRole('button', { name: 'Check again' }).click();
  await expect(page.getByRole('button', { name: 'Save and run' })).toBeEnabled();
  await page.getByRole('textbox', { name: /^Name/ }).fill('wiz-run');
  await page.getByLabel('New folder').fill('wizard/demo');
  await page.getByRole('button', { name: 'Save and run' }).click();
  await expect(page).toHaveURL(/\/runs\/\d+$/);
});

test('a folder in the address is preset in Review once the folder list loads', async ({ page }) => {
  const H = { 'X-Requested-With': 'minzo' };
  // An empty folder record: no pipeline names it, so the picker knows it only from the folder list.
  expect((await page.request.post('/api/projects/Mixed-Case/folders', { headers: H, data: { path: 'Preset' } })).ok()).toBe(true);
  try {
    await page.goto(`${NEW}?step=review&connection=Mixed-Case-git&repo=team%2Fplatform&branch=main&template=go&folder=Preset`);
    await heading(page, 'Review your pipeline YAML');
    await expect(page.getByRole('combobox', { name: 'Folder' })).toHaveValue('Preset');
  } finally {
    await page.request.delete('/api/projects/Mixed-Case/folders?path=Preset', { headers: H });
  }
});

test('Back and reload keep the step, and a finished step bar goes back', async ({ page }) => {
  await toConfigure(page);
  await page.reload();
  await heading(page, 'Configure your pipeline');
  await page.goBack();
  await heading(page, 'Select a repository');
  await page.goForward();
  await heading(page, 'Configure your pipeline');
  await expect(page.getByText('team/platform', { exact: true })).toBeVisible(); // the choice is in the address
  await row(page, /^Go/).click();
  await heading(page, 'Review your pipeline YAML');
  const steps = page.getByRole('navigation', { name: 'New pipeline steps' });
  await expect(steps.getByRole('listitem').nth(3)).toHaveAttribute('aria-current', 'step');
  await steps.getByRole('button', { name: 'Back to Configure' }).click();
  await heading(page, 'Configure your pipeline');
  await steps.getByRole('button', { name: 'Back to Connect' }).click();
  await heading(page, 'Where is your code?');
  // an address that asks for more than is chosen shows the furthest allowed step
  await page.goto(`${NEW}?step=review&connection=Mixed-Case-git`);
  await heading(page, 'Select a repository');
  await expect(page).toHaveURL(/step=select&connection=Mixed-Case-git$/);
  await page.goto(`${NEW}?step=select&connection=nope`);
  await heading(page, 'Where is your code?');
});

test('a github connection lists its repositories: filter, clear and select', async ({ page, request }) => {
  const web = await (await request.get('/api/connections?project=web', { headers: { 'X-Requested-With': 'minzo' } })).json();
  const url = web.items.find((c) => c.name === 'web-git').url;
  const made = await request.post('/api/connections', {
    headers: { 'X-Requested-With': 'minzo' },
    data: { project: 'Mixed-Case', name: 'wiz-gh', kind: 'github', url, auth: { token: 'x' } },
  });
  expect(made.status()).toBe(201);
  const { id } = await made.json();
  try {
    await page.goto(`${NEW}?step=select&connection=wiz-gh`);
    await heading(page, 'Select a repository');
    const repos = page.getByRole('list', { name: 'Repositories' });
    await expect(repos.getByRole('button', { name: /^team\/platform/ })).toBeVisible();
    await expect(repos.getByRole('button', { name: /^team\/web/ })).toBeVisible();
    await expect(repos.getByRole('button', { name: /^team\/platform/ })).toContainText('main'); // the default branch under the path
    await shot(page, 'wizard-2-list');

    await page.getByRole('searchbox', { name: 'Filter by keywords' }).fill('PLAT');
    await expect(repos.getByRole('button', { name: /^team\/web/ })).toHaveCount(0);
    await page.getByRole('searchbox', { name: 'Filter by keywords' }).fill('zzz');
    await expect(page.getByText('No repository matches “zzz”.')).toBeVisible();
    await page.getByRole('button', { name: 'Clear filter' }).click();
    await expect(repos.getByRole('button', { name: /^team\/web/ })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Load more' })).toHaveCount(0); // one page only

    await repos.getByRole('button', { name: /^team\/platform/ }).click();
    await heading(page, 'Configure your pipeline');
    await expect(page).toHaveURL(/repo=team%2Fplatform&branch=main$/);
    await expect(page.getByRole('combobox', { name: 'Branch' })).toHaveValue('main'); // the default stays when the branches cannot be read
    // the host refuses git reads for this token: the check says so instead of failing silently
    await row(page, /^Existing YAML file/).click();
    await expect(page.getByRole('alert')).toContainText(/cannot read repository|host/i);
  } finally {
    await request.delete(`/api/connections/${id}`, { headers: { 'X-Requested-With': 'minzo' } });
  }
});

test('one link adds a connection, not a menu of kinds on every row', async ({ page }) => {
  await page.goto(NEW);
  const add = page.getByRole('link', { name: 'Add new connection' });
  await expect(add).toHaveCount(1);
  await expect(add).toHaveAttribute('href', '/p/Mixed-Case/connections');
});

test('a Viewer cannot open the wizard', async ({ browser }) => {
  const ctx = await browser.newContext({ storageState: as('viewer') });
  const page = await ctx.newPage();
  await page.goto('/p/web/pipelines/new');
  await expect(page.getByRole('heading', { level: 1, name: 'New pipeline' })).toBeVisible();
  await expect(page.getByText('You do not have permission to create pipelines in web.')).toBeVisible();
  await ctx.close();
});

test('the keyboard alone goes from Connect to Review', async ({ page }) => {
  await page.goto(NEW);
  await row(page, /Mixed-Case-git/).focus();
  await page.keyboard.press('Enter');
  await heading(page, 'Select a repository');
  await page.getByLabel('Repository path').focus();
  await page.keyboard.type('team/platform');
  await page.keyboard.press('Enter'); // submits the form: Check
  await expect(page.getByText('was found. Its default branch is main.')).toBeVisible();
  await page.getByRole('button', { name: 'Continue' }).focus();
  await page.keyboard.press('Enter');
  await heading(page, 'Configure your pipeline');
  await row(page, /^Go/).focus();
  await expect(row(page, /^Go/)).toBeFocused();
  await page.keyboard.press('Enter');
  await heading(page, 'Review your pipeline YAML');
  await page.getByRole('button', { name: 'Edit', exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('button', { name: 'Done editing' })).toHaveAttribute('aria-pressed', 'true');
});

test('at 360px each step is one column with no sideways scroll and 44px targets', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  const flat = () => page.evaluate(() => document.documentElement.scrollWidth);
  await page.goto(NEW);
  await heading(page, 'Where is your code?');
  expect(await flat()).toBeLessThanOrEqual(360);
  const first = await row(page, /Mixed-Case-git/).boundingBox();
  expect(first.height).toBeGreaterThanOrEqual(44);
  await shot(page, 'wizard-1-connect-phone', [{ width: 360, height: 740 }]);
  await row(page, /Mixed-Case-git/).click();
  await page.getByLabel('Repository path').fill('team/platform');
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByText('was found.')).toBeVisible();
  expect(await flat()).toBeLessThanOrEqual(360);
  expect((await page.getByRole('button', { name: 'Continue' }).boundingBox()).height).toBeGreaterThanOrEqual(44);
  await page.getByRole('button', { name: 'Continue' }).click();
  await heading(page, 'Configure your pipeline');
  expect(await flat()).toBeLessThanOrEqual(360);
  expect((await row(page, /^Go/).boundingBox()).height).toBeGreaterThanOrEqual(44);
  await row(page, /^Go/).click();
  await heading(page, 'Review your pipeline YAML');
  expect(await flat()).toBeLessThanOrEqual(360);
  const code = await page.getByLabel('YAML', { exact: true }).boundingBox();
  const name = await page.getByRole('textbox', { name: /^Name/ }).boundingBox();
  expect(name.y).toBeGreaterThan(code.y + code.height - 1); // one column: the form follows the code
  for (const b of ['Save', 'Check again', 'Copy YAML', 'Edit']) {
    expect((await page.getByRole('button', { name: b, exact: true }).boundingBox()).height).toBeGreaterThanOrEqual(44);
  }
  await shot(page, 'wizard-4-review-phone', [{ width: 360, height: 740 }]);
});
