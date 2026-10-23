// SPDX-License-Identifier: Apache-2.0
//
// The admin screens' rules (U14): a new token shows once, a stored secret never reaches the page,
// the checks editor saves an ordered list and puts a 422 beside its check; and what a user with
// only a project Viewer role sees.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.describe('as admin', () => {
  test.use({ storageState: as('admin'), allowCalls: ['422 /api/environments/'] });

  test('a new registration token shows once, with Copy', async ({ page }) => {
    await page.goto('/admin/regtokens');
    await page.getByRole('button', { name: 'Create token' }).click();
    const form = page.getByRole('dialog', { name: 'Create token' });
    await form.getByLabel(/^Name/).fill('e2e-fleet');
    await form.getByLabel(/^Allowed pools/).fill('linux');
    await form.getByRole('button', { name: 'Create token' }).click();

    const shown = page.getByRole('dialog', { name: 'Registration token created' });
    const value = shown.getByLabel('Token for e2e-fleet');
    await expect(value).toHaveValue(/^rt_/);
    const token = await value.inputValue();
    await shown.getByRole('button', { name: 'Copy' }).click();
    await expect(shown.getByRole('status')).toHaveText('Copied');
    await shot(page, 'regtoken-shown-once');
    await shown.getByRole('button', { name: 'Close' }).click();

    await page.reload();
    await expect(page.getByRole('cell', { name: 'e2e-fleet', exact: true })).toBeVisible();
    expect(await page.content()).not.toContain(token);
  });

  test("a connection's secrets read Set with Replace, and the page never holds them", async ({ page }) => {
    await page.goto('/p/web/connections');
    await page.getByRole('button', { name: 'Edit web-git' }).click();
    const dialog = page.getByRole('dialog', { name: 'Edit web-git' });
    for (const name of ['Replace webhook secret', 'Replace credentials']) {
      // The stored value's place reads "Set" beside its Replace button.
      await expect(dialog.getByRole('button', { name }).locator('..')).toHaveText('SetReplace');
    }
    expect(await page.content()).not.toContain(seed().webhookSecret);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
  });

  test('the checks editor saves an ordered list and shows a 422 beside its check', async ({ page }) => {
    const checksOf = async (env) => {
      await page.goto(`/p/web/environments/${env}`);
      await page.getByRole('button', { name: 'Checks' }).click();
    };
    await checksOf(seed().environments.staging);
    const add = async (kind) => {
      await page.getByLabel('Kind of check to add').selectOption({ label: kind });
      await page.getByRole('button', { name: 'Add check' }).click();
    };
    await add('Branch control');
    await page.getByLabel(/^Allowed branches/).fill('main');
    await add('Exclusive lock');
    await page.getByRole('button', { name: 'Move Exclusive lock up' }).click();
    await page.getByRole('button', { name: 'Save checks' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Checks saved.' })).toBeVisible();

    await checksOf(seed().environments.staging);
    const kinds = page.getByRole('heading', { level: 3 });
    await expect(kinds).toHaveText(['Exclusive lock', 'Branch control']);

    // An approval with no approver role or user is refused, and the refusal sits on that check.
    await add('Approval');
    await page.getByRole('button', { name: 'Save checks' }).click();
    const approval = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'Approval', exact: true }) });
    await expect(approval.getByRole('alert')).toBeVisible();
    await expect(page.getByRole('alert')).toHaveCount(1);

    await checksOf(seed().environments.production);
    await expect(page.getByRole('heading', { name: 'Approval', exact: true })).toBeVisible();
    await shot(page, 'environment-checks');
  });
});

test.describe('as viewer, a project Viewer only', () => {
  test.use({ storageState: as('viewer') });

  test('the Checks tab is read-only and there is no New environment', async ({ page }) => {
    await page.goto('/p/web/environments');
    await expect(page.getByRole('link', { name: 'production' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'New environment' })).toHaveCount(0);
    await page.getByRole('link', { name: 'production' }).click();
    await page.getByRole('button', { name: 'Checks' }).click();
    await expect(page.getByText('Approver roles')).toBeVisible();
    await expect(page.getByText('Release Manager')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save checks' })).toHaveCount(0);
    await expect(page.getByRole('textbox')).toHaveCount(0);
  });

  test('the Dashboard Agents panel shows the offline-targets line and no pool counts', async ({ page }) => {
    await page.goto('/p/web');
    const agents = page.getByRole('region', { name: 'Agents', exact: true });
    await expect(agents).toContainText('No deployment target of this project is offline.');
    await expect(page.getByRole('region', { name: 'Agents by pool' })).toHaveCount(0);
    await expect(page.getByRole('alert')).toHaveCount(0);
  });
});
