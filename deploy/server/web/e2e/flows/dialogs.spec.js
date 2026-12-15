// SPDX-License-Identifier: Apache-2.0
//
// The one dialog (U5, AE9): forms and confirmations open centred at 1280px; at 360px a form fills
// the screen and a confirmation stays a centred card. Tab stays inside, Escape is blocked while the
// dialog is busy, and focus returns to the control that opened it.
import { test, expect, as, expectCentred, settled, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const openForm = async (page) => {
  await page.goto('/user-management/users');
  const opener = page.getByRole('button', { name: 'New user' });
  await opener.click();
  return { opener, dialog: page.getByRole('dialog', { name: 'New user' }) };
};

const openConfirmation = async (page) => {
  await page.goto('/user-management/users');
  await page.getByRole('button', { name: 'More actions for relmgr' }).click();
  await page.getByRole('menuitem', { name: 'Reset the password of relmgr' }).click();
  return page.getByRole('dialog', { name: 'Reset the password of relmgr?' });
};

test('AE9: a form and a confirmation are centred at 1280px', async ({ page }) => {
  const { dialog } = await openForm(page);
  await expect(dialog).toBeVisible();
  await expectCentred(page, dialog);
  expect((await settled(dialog)).width).toBe(560);
  await shot(page, 'dialog-form');
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  const confirmation = await openConfirmation(page);
  await expect(confirmation).toBeVisible();
  await expectCentred(page, confirmation);
  expect((await settled(confirmation)).width).toBe(440);
  await shot(page, 'dialog-confirmation');
});

test('AE9: at 360px a form fills the screen and a confirmation is a centred card', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  const { dialog } = await openForm(page);
  await expect(dialog).toBeVisible();
  const form = await settled(dialog);
  expect(Math.round(form.x)).toBe(0);
  expect(Math.round(form.y)).toBe(0);
  expect(Math.round(form.width)).toBe(360);
  expect(Math.round(form.height)).toBe(740);
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  const confirmation = await openConfirmation(page);
  await expect(confirmation).toBeVisible();
  const card = await settled(confirmation);
  expect(card.width).toBeLessThanOrEqual(328);
  expect(card.height).toBeLessThan(740);
  await expectCentred(page, confirmation);
});

test('every dialog maximizes and goes back to its size', async ({ page }) => {
  const { width, height } = page.viewportSize();
  const { dialog } = await openForm(page);
  const form = await settled(dialog);
  await dialog.getByLabel(/^Username/).fill('kept');
  await dialog.getByRole('button', { name: 'Maximize' }).click();
  expect(await settled(dialog)).toMatchObject({ x: 24, y: 24, width: width - 48, height: height - 48 });
  await shot(page, 'dialog-maximized');
  await dialog.getByRole('button', { name: 'Normal size' }).click();
  expect(await settled(dialog)).toEqual(form);
  await expect(dialog.getByLabel(/^Username/)).toHaveValue('kept');
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toBeHidden();

  const confirmation = await openConfirmation(page);
  await confirmation.getByRole('button', { name: 'Maximize' }).click();
  expect((await settled(confirmation)).width).toBe(width - 48);
});

test('Tab stays inside, Escape closes and focus returns to the opener', async ({ page }) => {
  const { opener, dialog } = await openForm(page);
  await expect(dialog.getByLabel(/^Username/)).toBeFocused();
  for (let i = 0; i < 14; i++) {
    await page.keyboard.press('Tab');
    await expect(dialog.locator(':focus')).toHaveCount(1);
  }
  await page.keyboard.press('Shift+Tab');
  await expect(dialog.locator(':focus')).toHaveCount(1);
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(opener).toBeFocused();
});

test.describe('a refused create', () => {
  test.use({ allowCalls: ['409 /api/users'] });

  test('Escape and Close are blocked while the dialog is busy, and the refusal shows in it', async ({ page }) => {
    let release;
    const gate = new Promise((resolve) => (release = resolve));
    await page.route('**/api/users', async (route) => {
      if (route.request().method() !== 'POST') return route.fallback();
      await gate;
      await route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: { code: 'conflict', message: 'user already exists' } }) });
    });
    const { dialog } = await openForm(page);
    await dialog.getByLabel(/^Username/).fill('busy.user');
    await dialog.getByRole('button', { name: 'Create user' }).click();
    await expect(dialog.getByRole('button', { name: 'Create user' })).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Close' })).toBeDisabled();
    release();
    await expect(dialog.getByRole('alert')).toContainText('User already exists');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });
});
