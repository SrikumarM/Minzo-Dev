// SPDX-License-Identifier: Apache-2.0
//
// Extending the expiry of registration tokens (M14d U7): an expired token extends by 30 days under
// the same value and shows Active (AE5, F1), a preset that would not extend a token is unavailable,
// a used-up token says it extends in date only, a revoked token offers only its delete, a token inside a
// fortnight of expiry is flagged Expiring soon and filterable (ADR 0056), a caller with Own scope
// extends only their own token (AE6), and a revoke that wins the race stays in the dialog (409).
import { test, expect, as, seed, shot, expectCentred } from '../setup.mjs';

// asAdmin is an API client signed in as admin, with the session the harness made for it.
const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

// row is the table row of the token called name; menu opens its actions.
const row = (page, name) => page.getByRole('row').filter({ has: page.getByRole('cell', { name, exact: true }) });
const menu = (page, name) => page.getByRole('button', { name: `More actions for ${name}` });
const renew = async (page, name) => {
  await menu(page, name).click();
  await page.getByRole('menuitem', { name: 'Extend expiry' }).click();
  return page.getByRole('dialog', { name: `Extend the expiry of ${name}` });
};
// onlyDelete checks that the menu of a revoked token offers its delete and nothing else.
const onlyDelete = async (page, name) => {
  await menu(page, name).click();
  await expect(page.getByRole('menuitem')).toHaveText(['Delete token']);
  await page.keyboard.press('Escape');
};
// preset is the segment of a day preset; the radio inside it is visually hidden.
const preset = (dialog, days) => dialog.locator('label').filter({ has: dialog.page().getByRole('radio', { name: `${days} days` }) });
// inDays is the date the browser shows for now plus days, as the dialog and the toast write it.
const inDays = (page, days) => page.evaluate((d) => new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium' }).format(Date.now() + d * 86400000), days);

test.describe('as admin', () => {
  test.use({ storageState: as('admin'), allowCalls: ['409 /api/regtokens/'] });

  test('AE5, F1: an expired token renews for 30 days, keeps its row and shows Active', async ({ page }) => {
    await page.goto('/agents/tokens');
    await expect(row(page, 'e2e-expired')).toContainText('Expired');
    const dialog = await renew(page, 'e2e-expired');
    await expectCentred(page, dialog);
    await expect(dialog.getByRole('radio')).toHaveCount(4);
    await expect(dialog.getByRole('radio', { name: '30 days' })).toBeChecked();
    const until = await inDays(page, 30);
    await expect(dialog.getByText('Expired on')).toBeVisible();
    await expect(dialog.getByText(until)).toBeVisible();
    await shot(page, 'token-renew');

    await preset(dialog, 90).click();
    await expect(dialog.getByRole('radio', { name: '90 days' })).toBeChecked();
    await expect(dialog.getByText(await inDays(page, 90))).toBeVisible();
    await preset(dialog, 30).click();
    await expect(dialog.getByRole('radio', { name: '30 days' })).toBeChecked();
    await dialog.getByRole('button', { name: 'Renew', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('status').filter({ hasText: `e2e-expired renewed until ${until}` })).toBeVisible();
    await expect(row(page, 'e2e-expired')).toContainText('Active');
  });

  test('a preset that would not extend a token is unavailable and the first one that does is chosen', async ({ page }) => {
    await page.goto('/agents/tokens');
    const dialog = await renew(page, 'e2e-far'); // expires in 200 days
    for (const days of ['7 days', '30 days', '90 days']) await expect(dialog.getByRole('radio', { name: days })).toBeDisabled();
    await expect(dialog.getByRole('radio', { name: '365 days' })).toBeChecked();
    await expect(dialog.getByText(/would not extend this token/)).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Renew', exact: true })).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    await expect(row(page, 'e2e-far')).toContainText('Active');
  });

  test('a used-up token says the extension changes its date only', async ({ page }) => {
    await page.goto('/agents/tokens');
    await expect(row(page, 'e2e-spent')).toContainText('Used up');
    const dialog = await renew(page, 'e2e-spent');
    await expect(dialog.getByText(/used all 1 of its registrations.*date only.*stays used up/)).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });

  test('a revoked token offers only its delete', async ({ page }) => {
    await page.goto('/agents/tokens');
    await expect(row(page, 'e2e-revoked')).toContainText('Revoked');
    await onlyDelete(page, 'e2e-revoked');
  });

  // ADR 0056: a token inside 14 days of its expiry carries the flag beside its state, which is
  // still Active, and the filter matches the flag rather than a label of its own.
  test('a token inside a fortnight of expiry is flagged Expiring soon and still Active', async ({ page }) => {
    await page.goto('/agents/tokens');
    const soon = row(page, 'e2e-tomorrow');
    await expect(soon).toContainText('Active');
    await expect(soon).toContainText('Expiring soon');
    await expect(row(page, 'e2e-far')).not.toContainText('Expiring soon');
    await shot(page, 'token-expiring-soon');

    await page.getByLabel('State').selectOption('Expiring soon');
    await expect(soon).toBeVisible();
    await expect(row(page, 'e2e-far')).toHaveCount(0);
    await expect(row(page, 'e2e-expired')).toHaveCount(0);
    await page.getByLabel('State').selectOption('Active');
    await expect(soon).toBeVisible();
    await expect(row(page, 'e2e-far')).toBeVisible();
  });

  test('a revoke that wins the race stays in the dialog as an error and the row turns Revoked', async ({ page, playwright }) => {
    await page.goto('/agents/tokens');
    const dialog = await renew(page, 'e2e-tomorrow');
    const admin = await asAdmin(playwright);
    const res = await admin.post(`/api/regtokens/${seed().tokens.tomorrow}/revoke`);
    expect(res.ok(), `revoke: ${res.status()}`).toBe(true);
    await admin.dispose();

    await dialog.getByRole('button', { name: 'Renew', exact: true }).click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Renew', exact: true })).toBeEnabled(); // not locked after the answer
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(row(page, 'e2e-tomorrow')).toContainText('Revoked');
    await onlyDelete(page, 'e2e-tomorrow');
  });
});

test.describe('with Own scope', () => {
  test.use({ storageState: as('dev.tokens') });

  test('AE6: a caller sees and renews only the token they created', async ({ page }) => {
    await page.goto('/agents/tokens');
    await expect(row(page, 'e2e-own')).toContainText('Active');
    await expect(row(page, 'e2e-expired')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^More actions for / })).toHaveCount(1);
    const dialog = await renew(page, 'e2e-own');
    const until = await inDays(page, 30);
    await dialog.getByRole('button', { name: 'Renew', exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('status').filter({ hasText: `e2e-own renewed until ${until}` })).toBeVisible();
  });
});
