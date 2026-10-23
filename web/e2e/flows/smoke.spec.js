// SPDX-License-Identifier: Apache-2.0
//
// R9, KTD9, KTD10: as a global Admin, every screen of the sidebar opens with its heading, no
// loading region and no error, at desktop and phone sizes in both themes, and the phone page never
// scrolls sideways. Then the shell's keyboard paths (R3, R8), the /approvals redirect (AE23), the
// Dashboard item's approvals count (R85), and the keyboard behaviour of the shared parts (R6, R7).
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';
import { test, expect, as, shot } from '../setup.mjs';

// KTD9: the h1 of each R10 screen.
const SCREENS = [
  ['Dashboard', '/p/web'],
  ['Pipelines', '/p/web/pipelines'],
  ['Environments', '/p/web/environments'],
  ['Pools and agents', '/agents'],
  ['Tokens', '/admin/regtokens'],
  ['Robots', '/admin/robots'],
  ['Connections', '/p/web/connections'],
  ['Library', '/p/web/library'],
  ['Users', '/admin/users'],
  ['Roles', '/admin/roles'],
  ['Projects', '/admin/projects'],
  ['Audit log', '/admin/audit'],
  ['Tasks', '/tasks'],
  ['Guide', '/guide'],
  ['My account', '/account'],
];
const PHONE = { width: 360, height: 740 };

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('every screen opens at both sizes in both themes', async ({ page }) => {
    for (const [title, path] of SCREENS) {
      await page.goto(path);
      for (const colorScheme of ['light', 'dark']) {
        await page.emulateMedia({ colorScheme });
        for (const size of [{ width: 1280, height: 800 }, PHONE]) {
          await page.setViewportSize(size);
          await expect(page.getByRole('heading', { level: 1, name: title, exact: true })).toBeVisible();
          await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
          await expect(page.getByRole('alert')).toHaveCount(0);
          expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), `${title} scrolls sideways`).toBeLessThanOrEqual(0);
        }
      }
      await page.emulateMedia({ colorScheme: 'light' });
      await page.setViewportSize({ width: 1280, height: 800 });
      await shot(page, title.toLowerCase().replaceAll(' ', '-'));
    }
  });

  test('at 360px the sidebar waits behind Menu, and Tab from Menu shows the focus ring in it', async ({ page }) => {
    await page.setViewportSize(PHONE);
    await page.goto('/p/web');
    const nav = page.getByRole('navigation', { name: 'Main' });
    const menu = page.getByRole('button', { name: 'Menu' });
    await expect(nav).toBeHidden();
    await menu.focus();
    await page.keyboard.press('Enter');
    await expect(nav).toBeVisible();
    await expect(page.getByRole('link', { name: /^Dashboard/ })).toBeVisible();
    await page.keyboard.press('Tab');
    const focused = nav.locator(':focus');
    await expect(focused).toHaveCount(1);
    expect(await focused.evaluate((el) => `${getComputedStyle(el).outlineStyle} ${getComputedStyle(el).outlineWidth}`)).toBe('solid 2px');
    await shot(page, 'sidebar-open');
    await page.keyboard.press('Escape');
    await expect(nav).toBeHidden();
    await expect(menu).toBeFocused();
  });

  test('AE23: /approvals opens the Dashboard of the last project', async ({ page }) => {
    await page.goto('/p/web/pipelines');
    await expect(page.getByRole('heading', { level: 1, name: 'Pipelines' })).toBeVisible();
    await page.goto('/approvals');
    await expect(page).toHaveURL(/\/p\/web$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
  });

  test('the side sheet, the overflow menu and the multi-select work from the keyboard', async ({ page }) => {
    const parts = fileURLToPath(new URL('../parts.jsx', import.meta.url));
    const { outputFiles } = await build({ entryPoints: [parts], bundle: true, format: 'esm', jsx: 'automatic', write: false, outdir: '/tmp/parts' });
    const file = (ext) => outputFiles.find((f) => f.path.endsWith(ext)).text;
    await page.route('**/__parts/**', (route) => {
      const name = new URL(route.request().url()).pathname.split('/').pop();
      const types = { page: 'text/html', 'parts.js': 'text/javascript', 'parts.css': 'text/css' };
      const body = { page: '<!doctype html><link rel="stylesheet" href="parts.css"><div id="root"></div><script type="module" src="parts.js"></script>', 'parts.js': file('.js'), 'parts.css': file('.css') }[name];
      return route.fulfill({ contentType: types[name], body });
    });
    await page.goto('/__parts/page');

    // Overflow menu: the first item takes focus, arrows move and wrap, Escape returns to the button.
    const more = page.getByRole('button', { name: 'More actions for build-farm' });
    await more.focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('menuitem', { name: 'Rotate' })).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(page.getByRole('menuitem', { name: 'Copy id' })).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('ArrowUp');
    await expect(page.getByRole('menuitem', { name: 'Revoke' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu')).toBeHidden();
    await expect(more).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('menuitem', { name: 'Rotate' })).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await expect(page.getByText('Chosen: Copy id')).toBeVisible();
    await expect(more).toBeFocused();

    // Side sheet: focus moves in on open, Tab stays inside, Escape closes and returns focus.
    const opener = page.getByRole('button', { name: 'New token' });
    await opener.focus();
    await page.keyboard.press('Enter');
    const sheet = page.getByRole('dialog', { name: 'New token' });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByLabel('Name')).toBeFocused();
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press('Tab');
      await expect(sheet.locator(':focus')).toHaveCount(1);
    }
    await page.keyboard.press('Shift+Tab');
    await expect(sheet.locator(':focus')).toHaveCount(1);
    await shot(page, 'side-sheet');

    // Multi-select: a combobox that filters as you type, Enter adds, Backspace removes the last chip,
    // and Escape closes the list without closing the sheet.
    const pools = sheet.getByRole('combobox', { name: 'Pools' });
    await pools.focus();
    await pools.pressSequentially('win');
    await expect(sheet.getByRole('option')).toHaveText(['windows', 'windows-iis-prod']);
    await page.keyboard.press('Enter');
    await pools.pressSequentially('iis');
    await page.keyboard.press('Enter');
    await expect(sheet.getByRole('button', { name: /^Remove / })).toHaveCount(2);
    await page.keyboard.press('Backspace');
    await expect(sheet.getByRole('button', { name: /^Remove / })).toHaveCount(1);
    await expect(sheet.getByRole('button', { name: 'Remove windows' })).toBeVisible();
    await pools.pressSequentially('l');
    await expect(sheet.getByRole('option', { name: 'linux' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(sheet.getByRole('listbox')).toBeHidden();
    await expect(sheet).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(sheet).toBeHidden();
    await expect(opener).toBeFocused();
  });
});

test.describe('as relmgr', () => {
  test.use({ storageState: as('relmgr') });

  test('R85: the Dashboard item counts the approvals waiting for the user', async ({ page }) => {
    await page.goto('/p/web');
    await expect(page.getByRole('link', { name: /^Dashboard\s*,\s*\d+ approvals? waiting for your review$/ })).toBeVisible();
  });
});
