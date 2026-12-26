// SPDX-License-Identifier: Apache-2.0
//
// Approval of critical changes (ADR 0071): with a second administrator a project delete and a new user
// wait on Approval requests. The one who asked cannot approve; the other one's approval makes the
// change, and a new user's one-time password goes to the one who asked. Without another approver a
// change runs at once, which every other flow rests on, so the second one is deleted again.
import { test, expect, as, firstSignIn, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const call = (page, method, path, body) =>
  page.evaluate(
    ([method, path, body]) =>
      fetch(path, { method, headers: { 'X-Requested-With': 'minzo', 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) }).then((r) => (r.status === 204 ? null : r.json())),
    [method, path, body],
  );

// askDelete deletes project name; says is what the popup says about approval before the click.
async function askDelete(page, name, says) {
  await page.goto('/organization/projects');
  await page.getByRole('button', { name: `More actions for project ${name}` }).click();
  await page.getByRole('menuitem', { name: 'Delete project' }).click();
  const ask = page.getByRole('dialog', { name: `Delete project ${name} and everything in it` });
  await expect(ask).toContainText(says);
  if (name === 'kept') await shot(page, `delete-notice-${says.split(' ')[0].toLowerCase()}`);
  await ask.getByLabel(`Type ${name} to confirm`).fill(name);
  await ask.getByRole('button', { name: 'Delete project' }).click();
}

const request = (page, name) => page.getByRole('listitem', { name: `Delete project ${name}` });

test('a project delete and a new user wait for the other administrator, whose approval makes them happen', async ({ page, browser }) => {
  await page.goto('/organization/projects');
  for (const name of ['gone-soon', 'kept']) await call(page, 'POST', '/api/projects', { name });
  const second = await call(page, 'POST', '/api/users', { username: 'second.admin', roles: [{ role: 'admin', project: null }] });
  const other = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  try {
    // asked for, not deleted
    await askDelete(page, 'gone-soon', 'another person must approve it first');
    const sent = page.getByRole('dialog', { name: 'Sent for approval' });
    await expect(sent).toContainText('Delete project gone-soon is not done yet. Another person must approve it first');
    await shot(page, 'sent-for-approval');
    await sent.getByRole('link', { name: 'Open approval requests' }).click();
    await expect(request(page, 'gone-soon')).toContainText('1 more approval needed');
    await expect(request(page, 'gone-soon')).toContainText('You asked for this, so another person must decide.');
    await expect(page.getByRole('button', { name: 'Approve' })).toHaveCount(0);
    await page.goto('/organization/projects');
    await expect(page.getByRole('link', { name: 'gone-soon' })).toBeVisible();
    await askDelete(page, 'kept', 'Nothing happens yet when you continue');
    await expect(sent).toBeVisible();

    // a new user: the form says it was sent, and nobody is added
    await page.goto('/user-management/users');
    await page.getByRole('button', { name: 'New user' }).click();
    const create = page.getByRole('dialog', { name: 'New user' });
    await create.getByLabel(/^Username/).fill('waiting.wan');
    await create.getByRole('button', { name: 'Create user' }).click();
    await expect(sent).toContainText('Add user waiting.wan is not done yet');
    await shot(page, 'sent-for-approval-user');
    await sent.getByRole('button', { name: 'Close' }).click();
    await expect(page.getByRole('row', { name: /waiting\.wan/ })).toHaveCount(0);

    // the other one rejects one with a reason and approves the other
    const boss = await other.newPage();
    await firstSignIn(boss, 'second.admin', second.oneTimePassword, '/approval-requests');
    await expect(boss.getByRole('link', { name: /^Approval requests/ })).toContainText('3 approval requests waiting for your review');
    await shot(boss, 'approval-requests');
    await request(boss, 'kept').getByRole('button', { name: 'Reject' }).click();
    const no = boss.getByRole('dialog', { name: 'Reject' });
    await expect(no.getByRole('button', { name: 'Reject' })).toBeDisabled();
    await no.getByLabel(/^Comment/).fill('Still used by the web team');
    await no.getByRole('button', { name: 'Reject' }).click();
    await expect(request(boss, 'kept')).toHaveCount(0);
    await request(boss, 'gone-soon').getByRole('button', { name: 'Approve' }).click();
    const yes = boss.getByRole('dialog', { name: 'Approve' });
    await expect(yes).toContainText('This is the last approval, so it happens at once. This cannot be undone.');
    await yes.getByRole('button', { name: 'Approve' }).click();
    await expect(boss.getByRole('status').filter({ hasText: 'Done: Delete project gone-soon' })).toBeVisible();
    await boss.getByRole('listitem', { name: 'Add user waiting.wan' }).getByRole('button', { name: 'Approve' }).click();
    await yes.getByRole('button', { name: 'Approve' }).click();
    await expect(boss.getByText('No change waits for approval.')).toBeVisible();
    await boss.getByRole('button', { name: 'Closed' }).click();
    await expect(boss.getByRole('listitem', { name: 'Add user waiting.wan' })).toContainText('Done');
    await expect(boss.getByRole('button', { name: 'Show one-time password' })).toHaveCount(0);

    // the one who asked sees how both ended; the old address still opens the list
    await page.goto('/organization/approval-requests');
    await expect(page).toHaveURL('/approval-requests');
    await page.getByRole('button', { name: 'Closed' }).click();
    const closed = page.getByRole('list', { name: 'Closed approval requests' });
    await expect(closed).toContainText('Done: Delete project gone-soon');
    await expect(closed).toContainText('Rejected by second.admin');
    await expect(closed).toContainText('Still used by the web team');
    await shot(page, 'approval-requests-closed');

    // and reads the new user's one-time password, once
    await closed.getByRole('button', { name: 'Show one-time password' }).click();
    const once = page.getByRole('dialog', { name: 'Add user waiting.wan' });
    await expect(once.getByLabel('One-time password for waiting.wan')).not.toHaveValue('');
    await expect(once).toContainText(/It works until \d/);
    await once.getByRole('button', { name: 'Close' }).click();
    await expect(closed.getByRole('button', { name: 'Show one-time password' })).toHaveCount(0);
    await page.goto('/organization/projects');
    await expect(page.getByRole('link', { name: 'kept' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'gone-soon' })).toHaveCount(0);
  } finally {
    await other.close();
    // Off first: with two administrators the delete of one waits for that one's own approval.
    const { kinds } = await call(page, 'GET', '/api/approval-requests/settings');
    await call(page, 'PUT', '/api/approval-requests/settings', { approvals: 0, kinds });
    await call(page, 'DELETE', `/api/users/${second.user?.id ?? second.id}?force=true`, { confirm: 'second.admin' });
    await call(page, 'PUT', '/api/approval-requests/settings', { approvals: 1, kinds });
  }

  // alone again, so the popup warns that the delete runs at once
  await askDelete(page, 'kept', 'This happens at once.');
  await expect(page.getByRole('status').filter({ hasText: 'Project kept deleted' })).toBeVisible();
});

test('Approval settings choose which changes need approval and how many', async ({ page }) => {
  await page.goto('/approval-requests');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Approval settings' }).click();
  await expect(page).toHaveURL(/\/approval-requests\/settings$/);
  await expect(page.getByText('You are the only person who can approve')).toBeVisible();
  const count = page.getByLabel('Approvals needed');
  await expect(count).toHaveValue('1');
  const box = (name) => page.getByRole('checkbox', { name, exact: true });
  for (const on of ['Add a user', "Change a user's roles", 'Delete a user', 'Delete a project', 'Delete a pipeline', 'Delete an environment', 'Delete a pool']) await expect(box(on)).toBeChecked();
  await expect(page.getByRole('checkbox')).toHaveCount(51);
  await expect(box('Delete an imported task or one of its versions')).not.toBeChecked();
  await expect(page.getByRole('checkbox', { checked: true })).toHaveCount(7);
  await count.selectOption('2');
  await box('Add or change a connection').check();
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Approval settings saved' })).toBeVisible();
  await page.reload();
  await expect(count).toHaveValue('2');
  await expect(box('Add or change a connection')).toBeChecked();
  await shot(page, 'approval-settings-changed');
  await count.selectOption('1');
  await box('Add or change a connection').uncheck();
  await page.getByRole('button', { name: 'Save' }).click();
});

test.describe('a user with a role in one project only', () => {
  test.use({ storageState: as('dev.user') });
  test('opens their own waiting change from the link and withdraws it, and cannot open the settings', async ({ page, browser }) => {
    await page.goto('/p/web/pipelines');
    const { id } = await call(page, 'POST', '/api/projects/web/pipelines', { name: 'asked-for', connection: 'web-git', repo: 'team/web', defaultBranch: 'main', yamlPath: 'broken.yml' });
    const admin = await browser.newContext({ storageState: as('admin') });
    try {
      await page.goto(`/p/web/pipelines/${id}`);
      await page.getByRole('button', { name: 'More actions for pipeline asked-for' }).click();
      await page.getByRole('menuitem', { name: 'Delete' }).click();
      const confirm = page.getByRole('dialog', { name: 'Delete pipeline asked-for?' });
      await expect(confirm).toContainText('another person must approve it first');
      await confirm.getByRole('button', { name: 'Delete pipeline' }).click();
      const sent = page.getByRole('dialog', { name: 'Sent for approval' });
      await expect(sent).toContainText('Delete pipeline asked-for is not done yet');
      await sent.getByRole('link', { name: 'Open approval requests' }).click();
      await expect(page).toHaveURL(/\/approval-requests$/);
      const nav = page.getByRole('navigation', { name: 'Main' });
      await expect(nav.getByRole('link', { name: 'Pipelines', exact: true })).toBeVisible();
      await expect(nav.getByRole('link', { name: /^Approval/ })).toHaveCount(0);
      await page.getByRole('listitem', { name: 'Delete pipeline asked-for' }).getByRole('button', { name: 'Withdraw request' }).click();
      await page.getByRole('dialog', { name: 'Withdraw request' }).getByRole('button', { name: 'Withdraw request' }).click();
      await expect(page.getByText('No change waits for approval.')).toBeVisible();

      await page.goto('/approval-requests/settings');
      await expect(page.getByText('You do not have permission to change the approval settings.')).toBeVisible();
      await expect(page.getByLabel('Approvals needed')).toHaveCount(0);
      await shot(page, 'approval-settings-refused');
    } finally {
      // The only administrator's own delete runs at once, so later flows see the seed.
      const other = await admin.newPage();
      await other.goto('/p/web/pipelines');
      await call(other, 'DELETE', `/api/projects/web/pipelines/${id}`);
      await admin.close();
    }
  });
});
