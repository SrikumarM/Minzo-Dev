// SPDX-License-Identifier: Apache-2.0
//
// Delete approval (ADR 0069): with a second administrator a project delete waits on Delete requests.
// The one who asked cannot approve it; the other one's approval deletes the project. Without another
// approver the delete runs at once, which every other flow rests on, so the second one is deleted again.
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

test('a project delete waits for the other administrator, whose approval deletes it', async ({ page, browser }) => {
  await page.goto('/organization/projects');
  for (const name of ['gone-soon', 'kept']) await call(page, 'POST', '/api/projects', { name });
  const second = await call(page, 'POST', '/api/users', { username: 'second.admin', roles: [{ role: 'admin', project: null }] });
  const other = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  try {
    // asked for, not deleted
    await askDelete(page, 'gone-soon', 'another person must approve it first');
    const sent = page.getByRole('dialog', { name: 'Sent for approval' });
    await expect(sent).toContainText('gone-soon is not deleted yet. Another person must approve it first');
    await shot(page, 'delete-requested');
    await sent.getByRole('link', { name: 'Open delete requests' }).click();
    await expect(request(page, 'gone-soon')).toContainText('1 more approval needed');
    await expect(request(page, 'gone-soon')).toContainText('You asked for this, so another person must decide.');
    await expect(page.getByRole('button', { name: 'Approve delete' })).toHaveCount(0);
    await page.goto('/organization/projects');
    await expect(page.getByRole('link', { name: 'gone-soon' })).toBeVisible();
    await askDelete(page, 'kept', 'Nothing is deleted yet when you continue');
    await expect(sent).toBeVisible();

    // the other one rejects one with a reason and approves the other
    const boss = await other.newPage();
    await firstSignIn(boss, 'second.admin', second.oneTimePassword, '/organization/delete-requests');
    await expect(boss.getByRole('link', { name: /^Delete requests/ })).toContainText('2');
    await shot(boss, 'delete-requests');
    await request(boss, 'kept').getByRole('button', { name: 'Reject' }).click();
    const no = boss.getByRole('dialog', { name: 'Reject the delete of project kept?' });
    await expect(no.getByRole('button', { name: 'Reject' })).toBeDisabled();
    await no.getByLabel(/^Comment/).fill('Still used by the web team');
    await no.getByRole('button', { name: 'Reject' }).click();
    await expect(request(boss, 'kept')).toHaveCount(0);
    await request(boss, 'gone-soon').getByRole('button', { name: 'Approve delete' }).click();
    const yes = boss.getByRole('dialog', { name: 'Approve the delete of project gone-soon?' });
    await expect(yes).toContainText('This is the last approval: the project is deleted at once.');
    await yes.getByRole('button', { name: 'Approve delete' }).click();
    await expect(boss.getByRole('status').filter({ hasText: 'Deleted project gone-soon' })).toBeVisible();
    await expect(boss.getByText('No delete waits for approval.')).toBeVisible();

    // the one who asked sees how both ended
    await page.goto('/organization/delete-requests');
    await page.getByRole('button', { name: 'Closed' }).click();
    const closed = page.getByRole('list', { name: 'Closed delete requests' });
    await expect(closed).toContainText('Deleted: project gone-soon');
    await expect(closed).toContainText('Rejected by second.admin');
    await expect(closed).toContainText('Still used by the web team');
    await page.goto('/organization/projects');
    await expect(page.getByRole('link', { name: 'kept' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'gone-soon' })).toHaveCount(0);
  } finally {
    await other.close();
    await call(page, 'DELETE', `/api/users/${second.user?.id ?? second.id}?force=true`, { confirm: 'second.admin' });
  }

  // alone again, so the popup warns that the delete runs at once
  await askDelete(page, 'kept', 'This is deleted at once.');
  await expect(page.getByRole('status').filter({ hasText: 'Project kept deleted' })).toBeVisible();
});

test('Settings choose which deletes need approval and how many', async ({ page }) => {
  await page.goto('/organization');
  await page.getByRole('button', { name: 'Delete approval' }).click();
  await expect(page.getByText('You are the only person who can approve deletes')).toBeVisible();
  const count = page.getByLabel('Approvals needed');
  await expect(count).toHaveValue('1');
  for (const on of ['Projects', 'Pipelines', 'Environments', 'Pools']) await expect(page.getByRole('checkbox', { name: on })).toBeChecked();
  await count.selectOption('2');
  await page.getByRole('checkbox', { name: 'Connections' }).check();
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Delete approval saved' })).toBeVisible();
  await page.goto('/organization/delete-requests');
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await expect(count).toHaveValue('2');
  await expect(page.getByRole('checkbox', { name: 'Connections' })).toBeChecked();
  await shot(page, 'delete-approval-settings');
  await count.selectOption('1');
  await page.getByRole('checkbox', { name: 'Connections' }).uncheck();
  await page.getByRole('button', { name: 'Save' }).click();
});
