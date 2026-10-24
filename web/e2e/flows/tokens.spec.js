// SPDX-License-Identifier: Apache-2.0
//
// Renewing registration tokens (M14d U7): an expired token renews for 30 days under the same value
// and shows Active (AE5, F1), a preset that would not extend a token is unavailable, a used-up token
// says it renews in date only, a revoked token and a robot offer no Renew, a caller with Own scope
// renews only their own token (AE6), and a revoke that wins the race stays in the dialog (409).
import { test, expect, as, seed, shot, expectCentred } from '../setup.mjs';

// asAdmin is an API client signed in as admin, with the session the harness made for it.
const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'ci', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

// row is the table row of the token or robot called name; menu opens its actions.
const row = (page, name) => page.getByRole('row').filter({ has: page.getByRole('cell', { name, exact: true }) });
const menu = (page, name) => page.getByRole('button', { name: `More actions for ${name}` });
const renew = async (page, name) => {
  await menu(page, name).click();
  await page.getByRole('menuitem', { name: 'Renew token' }).click();
  return page.getByRole('dialog', { name: `Renew token ${name}` });
};
// preset is the segment of a day preset; the radio inside it is visually hidden.
const preset = (dialog, days) => dialog.locator('label').filter({ has: dialog.page().getByRole('radio', { name: `${days} days` }) });
// inDays is the date the browser shows for now plus days, as the dialog and the toast write it.
const inDays = (page, days) => page.evaluate((d) => new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium' }).format(Date.now() + d * 86400000), days);

test.describe('as admin', () => {
  test.use({ storageState: as('admin'), allowCalls: ['409 /api/regtokens/'] });

  test('AE5, F1: an expired token renews for 30 days, keeps its row and shows Active', async ({ page }) => {
    await page.goto('/admin/regtokens');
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
    await page.goto('/admin/regtokens');
    const dialog = await renew(page, 'e2e-far'); // expires in 200 days
    for (const days of ['7 days', '30 days', '90 days']) await expect(dialog.getByRole('radio', { name: days })).toBeDisabled();
    await expect(dialog.getByRole('radio', { name: '365 days' })).toBeChecked();
    await expect(dialog.getByText(/would not extend this token/)).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Renew', exact: true })).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    await expect(row(page, 'e2e-far')).toContainText('Active');
  });

  test('a used-up token says Renew changes its date only', async ({ page }) => {
    await page.goto('/admin/regtokens');
    await expect(row(page, 'e2e-spent')).toContainText('Used up');
    const dialog = await renew(page, 'e2e-spent');
    await expect(dialog.getByText(/used all 1 of its registrations.*date only.*stays used up/)).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });

  test('a revoked token has no actions and a robot has no Renew', async ({ page, playwright }) => {
    await page.goto('/admin/regtokens');
    await expect(row(page, 'e2e-revoked')).toContainText('Revoked');
    await expect(menu(page, 'e2e-revoked')).toHaveCount(0);

    const admin = await asAdmin(playwright);
    const res = await admin.post('/api/robots', { data: { name: 'e2e-renew-bot', allowedPools: ['spare'] } });
    expect(res.ok(), `POST /api/robots: ${res.status()}`).toBe(true);
    const { id } = await res.json();
    try {
      await page.goto('/admin/robots');
      await menu(page, 'e2e-renew-bot').click();
      await expect(page.getByRole('menuitem', { name: 'Rotate value' })).toBeVisible();
      await expect(page.getByRole('menuitem', { name: 'Renew token' })).toHaveCount(0);
    } finally {
      await admin.post(`/api/robots/${id}/revoke`);
      await admin.dispose();
    }
  });

  test('a revoke that wins the race stays in the dialog as an error and the row turns Revoked', async ({ page, playwright }) => {
    await page.goto('/admin/regtokens');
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
    await expect(menu(page, 'e2e-tomorrow')).toHaveCount(0);
  });
});

test.describe('with Own scope', () => {
  test.use({ storageState: as('dev.tokens') });

  test('AE6: a caller sees and renews only the token they created', async ({ page }) => {
    await page.goto('/admin/regtokens');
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
