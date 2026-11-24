// SPDX-License-Identifier: Apache-2.0
//
// R9, KTD9, KTD10: as a global Admin, every screen of the sidebar opens with its heading, no
// loading region and no error, at desktop and phone sizes in both themes, and the phone page never
// scrolls sideways. Then the shell's keyboard paths (R3, R8), the /approvals redirect (AE23), the
// Dashboard item's approvals count (R85), and the keyboard behaviour of the shared parts (R6, R7).
import { fileURLToPath } from 'node:url';
import { build } from 'vite';
import { test, expect, as, shot } from '../setup.mjs';

// KTD9: the h1 of each R10 screen. The project Dashboard's is the project's name, because the
// sidebar already says Dashboard and the name is what tells a reader which project they are on.
const SCREENS = [
  ['web', '/p/web'],
  ['Pipelines', '/p/web/pipelines'],
  ['Environments', '/p/web/environments'],
  ['Pools and agents', '/agents'],
  ['Tokens', '/admin/regtokens'],
  ['Connections', '/p/web/connections'],
  ['Library', '/p/web/library'],
  ['Notifications', '/p/web/notifications'],
  ['Users', '/admin/users'],
  ['Sign-in', '/admin/sign-in'],
  ['Roles', '/admin/roles'],
  ['Projects', '/admin/projects'],
  ['Audit log', '/admin/audit'],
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

  test('the sidebar has no Projects category and no Tasks, and the project switcher names the project', async ({ page }) => {
    await page.goto('/p/web');
    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav.getByRole('heading', { level: 2 })).toHaveText(['Delivery', 'Agents', 'Project settings', 'Administration']);
    await expect(nav.getByRole('link', { name: 'Tasks' })).toHaveCount(0);
    await expect(nav.getByRole('combobox')).toHaveCount(0);
    await expect(nav.getByRole('list', { name: 'Projects' })).toHaveCount(0);
    // the switcher in the context bar lists the projects; admin.spec.js may have added one of its own
    await page.getByRole('button', { name: 'Project: web' }).click();
    const projects = page.getByRole('list', { name: 'Projects' });
    await expect(projects.getByRole('link').filter({ hasText: /^(platform|web)$/ })).toHaveText(['platform', 'web']);
    await expect(projects.getByRole('link', { name: 'web' })).toHaveAttribute('aria-current', 'true');
    await expect(page.getByRole('link', { name: 'All projects' })).toHaveAttribute('href', '/overview');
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
    await shot(page, 'sidebar-drawer-focus', [PHONE]);
    await page.keyboard.press('Escape');
    await expect(nav).toBeHidden();
    await expect(menu).toBeFocused();
  });

  test('the user block stays inside the viewport: at 1280x800 and in the 360x640 drawer', async ({ page }) => {
    // toBeInViewport counts a clipped element as outside, so a nav that scrolls the block away fails.
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto('/p/web');
    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav.getByRole('button', { name: 'Sign out' })).toBeInViewport({ ratio: 1 });
    await expect(nav.getByRole('link', { name: /^My account/ })).toBeInViewport({ ratio: 1 });

    await page.setViewportSize({ width: 360, height: 640 });
    await page.getByRole('button', { name: 'Menu' }).click();
    await expect(nav).toBeVisible();
    await expect(nav.getByRole('button', { name: 'Sign out' })).toBeInViewport({ ratio: 1 });
    await expect(nav.getByRole('link', { name: /^My account/ })).toBeInViewport({ ratio: 1 });
  });

  test('AE23: /approvals opens the Dashboard of the last project', async ({ page }) => {
    await page.goto('/p/web/pipelines');
    await expect(page.getByRole('heading', { level: 1, name: 'Pipelines' })).toBeVisible();
    await page.goto('/approvals');
    // R81: the bookmark lands on the Dashboard's reviews tab, which is where the approvals went
    await expect(page).toHaveURL(/\/p\/web\?tab=reviews$/);
    await expect(page.getByRole('heading', { level: 1, name: 'web' })).toBeVisible();
  });

  test('the dialog, the overflow menu and the multi-select work from the keyboard', async ({ page }) => {
    // KTD3: built in memory with the project's Vite config, so it gets the same Tailwind output.
    const web = fileURLToPath(new URL('../..', import.meta.url));
    const [{ output }] = [await build({ root: web, logLevel: 'silent', build: { write: false, rollupOptions: { input: `${web}/e2e/parts.jsx` } } })].flat();
    const file = (ext) => output.find((f) => f.fileName.endsWith(ext));
    await page.route('**/__parts/**', (route) => {
      const name = new URL(route.request().url()).pathname.split('/').pop();
      const types = { page: 'text/html', 'parts.js': 'text/javascript', 'parts.css': 'text/css' };
      const body = { page: '<!doctype html><link rel="stylesheet" href="parts.css"><div id="root"></div><script type="module" src="parts.js"></script>', 'parts.js': file('.js').code, 'parts.css': file('.css').source }[name];
      return route.fulfill({ contentType: types[name], body });
    });
    await page.goto('/__parts/page');

    // KTD7, AE5: the bundled face keeps digits one width with tabular figures, so counts and timers
    // do not jitter. A font package upgrade that loses tnum fails here.
    const widths = await page.evaluate(async () => {
      await document.fonts.load('14px "Archivo Variable"');
      return ['1111', '8888'].map((text) => {
        const span = Object.assign(document.createElement('span'), { textContent: text });
        span.style.cssText = 'font: 14px "Archivo Variable"; font-variant-numeric: tabular-nums';
        document.body.append(span);
        const w = span.getBoundingClientRect().width;
        span.remove();
        return w;
      });
    });
    expect(widths[0]).toBe(widths[1]);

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

    // Dialog: focus moves in on open, Tab stays inside, Escape closes and returns focus.
    const opener = page.getByRole('button', { name: 'New token' });
    await opener.focus();
    await page.keyboard.press('Enter');
    const dialog = page.getByRole('dialog', { name: 'New token' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel('Name')).toBeFocused();
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press('Tab');
      await expect(dialog.locator(':focus')).toHaveCount(1);
    }
    await page.keyboard.press('Shift+Tab');
    await expect(dialog.locator(':focus')).toHaveCount(1);
    await shot(page, 'dialog');

    // Multi-select: a combobox that filters as you type, Enter adds, Backspace removes the last chip,
    // and Escape closes the list without closing the dialog.
    const pools = dialog.getByRole('combobox', { name: 'Pools' });
    await pools.focus();
    await pools.pressSequentially('win');
    await expect(dialog.getByRole('option')).toHaveText(['windows', 'windows-iis-prod']);
    await page.keyboard.press('Enter');
    await pools.pressSequentially('iis');
    await page.keyboard.press('Enter');
    await expect(dialog.getByRole('button', { name: /^Remove / })).toHaveCount(2);
    await page.keyboard.press('Backspace');
    await expect(dialog.getByRole('button', { name: /^Remove / })).toHaveCount(1);
    await expect(dialog.getByRole('button', { name: 'Remove windows' })).toBeVisible();
    await pools.pressSequentially('l');
    await expect(dialog.getByRole('option', { name: 'linux' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog.getByRole('listbox')).toBeHidden();
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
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
