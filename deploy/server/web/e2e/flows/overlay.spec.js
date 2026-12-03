// SPDX-License-Identifier: Apache-2.0
//
// The overlay layer (U5, AE7, AE8): every menu and select closes on an outside click, when focus
// leaves, on Escape and on a second click of its trigger; a select list is as wide as its field,
// inside the viewport, never clipped by the dialog around it, and opens above the field on a short
// viewport; Escape closes the list and leaves the dialog open.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

// closesEveryWay opens a floating list and closes it the four ways AE7 names. open() opens it,
// away is a control outside it, focusAway moves focus to another control, and toggle is the trigger
// a second click on which closes it.
async function closesEveryWay(page, { open, panel, away, toggle, refocus, focusAway = () => page.evaluate(() => document.querySelector('main').focus()) }) {
  await open();
  await expect(panel).toBeVisible();
  await away.click();
  await expect(panel).toBeHidden();

  await open();
  await expect(panel).toBeVisible();
  await focusAway(); // focus moves away, no pointer
  await expect(panel).toBeHidden();

  await open();
  await expect(panel).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(panel).toBeHidden();
  if (refocus) await expect(toggle).toBeFocused();

  await open();
  await expect(panel).toBeVisible();
  await toggle.click();
  await expect(panel).toBeHidden();
}

// geometry is the box of the list against its field and the viewport, and whether it is the topmost
// thing at its own centre (so no dialog body clips or covers it).
async function geometry(list, field) {
  const f = await field.boundingBox();
  const l = await list.boundingBox();
  const topmost = await list.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + Math.min(r.height / 2, 20)));
  });
  return { f, l, topmost };
}

test.describe('AE7: menus and selects close on their own', () => {
  test('an overflow menu closes on an outside click, on focus leaving, on Escape and on its button', async ({ page }) => {
    // the admin tables use icon buttons now (ADR 0052); the run page keeps its overflow menu
    await page.goto(`/runs/${seed().runs['deploy-halt'].id}`);
    const more = page.getByRole('button', { name: 'More actions for this run' });
    await closesEveryWay(page, {
      open: () => more.click(),
      panel: page.getByRole('menu'),
      away: page.getByRole('heading', { level: 1 }),
      toggle: more,
      refocus: true,
    });
    await more.click();
    await expect(page.getByRole('menuitem').first()).toBeFocused();
    await shot(page, 'overflow-menu-open');
  });

  test('a select on the page closes the same four ways', async ({ page }) => {
    await page.goto('/agents');
    const pool = page.getByRole('combobox', { name: 'Pool', exact: true });
    await closesEveryWay(page, {
      open: () => pool.click(),
      panel: page.getByRole('listbox'),
      away: page.getByRole('heading', { level: 1 }),
      toggle: pool,
    });
    await pool.click();
    const { f, l, topmost } = await geometry(page.getByRole('listbox'), pool.locator('..'));
    expect(Math.abs(l.width - f.width)).toBeLessThanOrEqual(1);
    expect(l.y).toBeGreaterThanOrEqual(f.y + f.height);
    expect(topmost).toBe(true);
    await shot(page, 'select-open');
  });

  test('a select in a dialog closes the same four ways and leaves the dialog open', async ({ page }) => {
    await page.goto('/user-management/users');
    await page.getByRole('button', { name: 'New user' }).click();
    const dialog = page.getByRole('dialog', { name: 'New user' });
    const role = dialog.getByRole('combobox', { name: 'Global role', exact: true });
    await closesEveryWay(page, {
      open: () => role.click(),
      panel: page.getByRole('listbox'),
      away: dialog.getByRole('heading', { name: 'New user' }),
      focusAway: () => dialog.getByLabel(/^Username/).focus(), // the page behind a modal is inert
      toggle: role,
    });
    await expect(dialog).toBeVisible();
    await role.click();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('listbox')).toBeHidden();
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape'); // the next Escape belongs to the dialog
    await expect(dialog).toBeHidden();
  });
});

for (const size of [{ width: 1280, height: 800 }, { width: 360, height: 740 }]) {
  test(`AE8: a list in a dialog is as wide as its field and inside the viewport at ${size.width}px`, async ({ page }) => {
    await page.setViewportSize(size);
    await page.goto('/user-management/users');
    await page.getByRole('button', { name: 'New user' }).click();
    const dialog = page.getByRole('dialog', { name: 'New user' });
    const role = dialog.getByRole('combobox', { name: 'Global role', exact: true });
    await role.click();
    const list = page.getByRole('listbox');
    await expect(list.getByRole('option').first()).toBeVisible();
    const { f, l, topmost } = await geometry(list, role.locator('..'));
    expect(Math.abs(l.width - f.width)).toBeLessThanOrEqual(1);
    expect(Math.abs(l.x - f.x)).toBeLessThanOrEqual(1);
    expect(l.x).toBeGreaterThanOrEqual(0);
    expect(l.x + l.width).toBeLessThanOrEqual(size.width);
    expect(l.y + l.height).toBeLessThanOrEqual(size.height);
    expect(topmost).toBe(true);
    await expect(list).toBeInViewport({ ratio: 1 });
    await shot(page, 'select-in-dialog');
  });
}

test('AE8: on a short viewport the list opens above its field, inside the viewport', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 520 });
  await page.goto('/user-management/users');
  await page.getByRole('button', { name: 'New user' }).click();
  const dialog = page.getByRole('dialog', { name: 'New user' });
  await dialog.getByRole('button', { name: 'Add a project role' }).click();
  const role = dialog.getByRole('combobox', { name: 'Role in the project', exact: true });
  await role.scrollIntoViewIfNeeded();
  // push the body to its end, so the field sits low and the footer is all that is below it
  await dialog.locator('[data-body]').evaluate((el) => el.scrollTo(0, el.scrollHeight));
  await role.click();
  const list = page.getByRole('listbox');
  await expect(list.getByRole('option').first()).toBeVisible();
  const { f, l, topmost } = await geometry(list, role.locator('..'));
  expect(l.y + l.height).toBeLessThanOrEqual(f.y);
  expect(l.y).toBeGreaterThanOrEqual(0);
  expect(topmost).toBe(true);
  await shot(page, 'select-flips-above', [{ width: 1280, height: 520 }]);
});
