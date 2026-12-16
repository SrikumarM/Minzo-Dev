// SPDX-License-Identifier: Apache-2.0
//
// Notifications (docs/web-ui.md section 22): a webhook channel and a subscription are created from
// dialogs, a test send shows its result on the channel's row, and the webhook URL is write-only:
// the page lists "Set" and never the address.
import { test, expect, as, shot } from '../setup.mjs';

// The URL names localhost on a closed port: the server's address guard refuses it at once, so the
// test send has a result without any network, and the path holds a token the page must never show.
const URL_SECRET = 'e2e-hook-token-5f3a';
const HOOK = `https://localhost:9/services/${URL_SECRET}`;

// The flows share one project and its channel list, so they run one after the other.
test.describe.configure({ mode: 'serial' });

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('a webhook channel is created, subscribed and test-sent, and its URL never reaches the page', async ({ page }) => {
    await page.goto('/p/web/notifications');
    await expect(page.getByRole('heading', { level: 1, name: 'Notifications', exact: true })).toBeVisible();
    await expect(page.getByText('web has no channels yet.')).toBeVisible();

    await page.getByRole('button', { name: 'New channel' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'New channel' });
    await dialog.getByLabel('Name', { exact: true }).fill('e2e-chat');
    await dialog.getByLabel('Kind').selectOption('webhook');
    await dialog.getByLabel('Webhook URL').fill(HOOK);
    await dialog.getByRole('button', { name: 'Create channel' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Channel e2e-chat created' })).toBeVisible();

    const row = page.getByRole('row').filter({ hasText: 'Webhook (JSON)' }); // the subscription's row names the channel too
    await expect(row).toContainText('Webhook (JSON)');
    await expect(row).toContainText('Webhook URL: Set');
    await expect(row).toContainText('Active');
    await expect(row).toContainText('Nothing sent yet');
    expect(await page.content()).not.toContain(URL_SECRET);

    // A subscription for the whole project: failed runs, and approvals waiting.
    const view = (name) => page.getByRole('group', { name: 'Notifications' }).getByRole('button', { name }).click();
    await view('Subscriptions');
    await page.getByRole('button', { name: 'New subscription' }).click();
    const sub = page.getByRole('dialog', { name: 'New subscription' });
    await expect(sub.getByRole('combobox', { name: /^Channel/ })).toHaveValue(/\d+/);
    await expect(sub.getByRole('combobox', { name: /^Applies to/ })).toHaveValue('');
    await expect(sub.getByRole('checkbox', { name: /Run failed/ })).toBeChecked();
    await expect(sub.getByRole('checkbox', { name: /Run succeeded/ })).not.toBeChecked();
    await sub.getByRole('checkbox', { name: /Approval waiting/ }).check();
    await sub.getByRole('button', { name: 'Create subscription' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Subscription created' })).toBeVisible();
    const subRow = page.getByRole('row').filter({ hasText: 'All of web' });
    await expect(subRow).toContainText('e2e-chat');
    await expect(subRow).toContainText('Run failed');
    await expect(subRow).toContainText('Approval waiting');

    await view('Channels');
    // The test send shows its result beside the channel; the guard's refusal is the result here.
    await row.getByRole('button', { name: 'Send a test message to e2e-chat' }).click();
    await expect(row.getByRole('status')).toContainText('the webhook could not be reached');
    await expect(row).not.toContainText(URL_SECRET);
    await shot(page, 'notifications');

    // The edit form shows the URL as Set, with Replace, and never a value.
    await row.getByRole('button', { name: 'Edit e2e-chat' }).click();
    const edit = page.getByRole('dialog', { name: 'Edit e2e-chat' });
    await expect(edit.getByRole('button', { name: 'Replace webhook url' }).locator('..')).toHaveText('SetReplace');
    expect(await page.content()).not.toContain(URL_SECRET);
    await edit.getByRole('button', { name: 'Cancel' }).click();

    // Delete the channel: its subscription goes with it.
    await page.getByRole('button', { name: 'More actions for e2e-chat' }).click();
    await page.getByRole('menuitem', { name: 'Delete' }).click();
    await page.getByRole('dialog', { name: 'Delete channel e2e-chat?' }).getByRole('button', { name: 'Delete channel' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Channel e2e-chat deleted' })).toBeVisible();
    await expect(page.getByRole('row').filter({ hasText: 'e2e-chat' })).toHaveCount(0);
    await view('Subscriptions');
    await expect(page.getByText('Nothing is sent yet.')).toBeVisible();
  });

  test('an email channel keeps its recipients and warns when the server has no mail settings', async ({ page }) => {
    await page.goto('/p/web/notifications');
    await page.getByRole('button', { name: 'New channel' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'New channel' });
    await dialog.getByLabel('Kind').selectOption('email');
    await dialog.getByLabel('Name', { exact: true }).fill('e2e-mail');
    await dialog.getByLabel('Recipients').fill('dev@example.com\nops@example.com');
    await dialog.getByRole('button', { name: 'Create channel' }).click();
    const row = page.getByRole('row').filter({ hasText: 'e2e-mail' });
    await expect(row).toContainText('dev@example.com, ops@example.com');
    await expect(page.getByText('Email is not set up, so email channels cannot send.')).toBeVisible();
    await row.getByRole('button', { name: 'Send a test message to e2e-mail' }).click();
    await expect(row.getByRole('status')).toContainText('email is not configured: set it in Organization preferences, Email');
    await page.getByRole('button', { name: 'More actions for e2e-mail' }).click();
    await page.getByRole('menuitem', { name: 'Delete' }).click();
    await page.getByRole('dialog', { name: 'Delete channel e2e-mail?' }).getByRole('button', { name: 'Delete channel' }).click();
    await expect(page.getByRole('row').filter({ hasText: 'e2e-mail' })).toHaveCount(0);
  });

  test('Notifications is in the sidebar under Project settings', async ({ page }) => {
    await page.goto('/p/web');
    await page.getByRole('navigation').getByRole('link', { name: 'Notifications', exact: true }).click();
    await expect(page).toHaveURL(/\/p\/web\/notifications$/);
  });
});

test.describe('as viewer', () => {
  test.use({ storageState: as('viewer') });

  test('a viewer reads the screen and has no controls to change it', async ({ page }) => {
    await page.goto('/p/web/notifications');
    await expect(page.getByRole('heading', { level: 1, name: 'Notifications', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'New channel' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'New subscription' })).toHaveCount(0);
  });
});
