// SPDX-License-Identifier: Apache-2.0
//
// The sidebar of M14d (R16 to R19, AE10, AE11): the Projects category with its links, closing a
// category, the icon rail, both remembered across a reload and absent when browser storage is off,
// the phone drawer that ignores the rail, and the project's name above a page title.
import { test, expect, as, shot } from '../setup.mjs';

const PHONE = { width: 360, height: 740 };
const nav = (page) => page.getByRole('navigation', { name: 'Main' });
const projectLinks = (page) => nav(page).getByRole('list', { name: 'Projects' }).getByRole('link');

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('a category closes, the sidebar becomes a rail, and both survive a reload', async ({ page }) => {
    await page.goto('/p/web');
    const delivery = nav(page).getByRole('button', { name: 'Delivery' });
    const pipelines = nav(page).getByRole('link', { name: 'Pipelines', exact: true });
    await expect(delivery).toHaveAttribute('aria-expanded', 'true');
    await expect(pipelines).toBeVisible();
    await shot(page, 'sidebar-open');

    await delivery.click();
    await expect(delivery).toHaveAttribute('aria-expanded', 'false');
    await expect(pipelines).toBeHidden();
    await shot(page, 'sidebar-category-closed');
    await page.reload();
    await expect(delivery).toHaveAttribute('aria-expanded', 'false');
    await expect(pipelines).toBeHidden();

    // The rail: 56 pixels wide, every item still named, a project is a letter square that opens it.
    await nav(page).getByRole('button', { name: 'Collapse sidebar' }).click();
    await expect(nav(page).getByRole('button', { name: 'Expand sidebar' })).toBeVisible();
    expect((await nav(page).boundingBox()).width).toBe(56);
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toHaveCount(0);
    await expect(pipelines).toBeVisible();
    await expect(pipelines).toHaveAttribute('title', 'Pipelines');
    for (const name of [/^Dashboard/, 'Tokens', 'Audit log', 'Guide', 'My account', 'All projects']) await expect(nav(page).getByRole('link', { name, exact: typeof name === 'string' })).toBeVisible();
    await expect(nav(page).getByRole('button', { name: 'Sign out' })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: 'web', exact: true })).toHaveAttribute('aria-current', 'true');
    await shot(page, 'sidebar-rail');
    await page.reload();
    expect((await nav(page).boundingBox()).width).toBe(56);
    await nav(page).getByRole('link', { name: 'platform', exact: true }).click();
    await expect(page).toHaveURL(/\/p\/platform$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: 'platform', exact: true })).toHaveAttribute('aria-current', 'true');

    // Expanding again keeps the closed category closed.
    await nav(page).getByRole('button', { name: 'Expand sidebar' }).click();
    expect((await nav(page).boundingBox()).width).toBe(236);
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toHaveAttribute('aria-expanded', 'false');
  });

  test('the Projects category links each project, marks the current one and ends with All projects', async ({ page }) => {
    await page.goto('/p/web/pipelines');
    // admin.spec.js may have added a project of its own, so look at the seeded two and the last link
    await expect(projectLinks(page).filter({ hasText: /^(platform|web)$/ })).toHaveText(['platform', 'web']);
    await expect(projectLinks(page).last()).toHaveText('All projects');
    await expect(nav(page).getByRole('link', { name: 'web', exact: true })).toHaveAttribute('aria-current', 'true');
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toHaveAttribute('aria-current', 'page');
    await nav(page).getByRole('link', { name: 'platform', exact: true }).click();
    await expect(page).toHaveURL(/\/p\/platform$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: 'platform', exact: true })).toHaveAttribute('aria-current', 'true');
    // A global page keeps the remembered project current.
    await page.goto('/admin/users');
    await expect(nav(page).getByRole('link', { name: 'platform', exact: true })).toHaveAttribute('aria-current', 'true');
  });

  test('a project page names its project above the title', async ({ page }) => {
    await page.goto('/p/web');
    const link = page.getByRole('main').getByRole('link', { name: 'web', exact: true }).first();
    await expect(link).toHaveAttribute('href', '/p/web');
    const [above, title] = await Promise.all([link.boundingBox(), page.getByRole('heading', { level: 1, name: 'Dashboard' }).boundingBox()]);
    expect(above.y + above.height).toBeLessThanOrEqual(title.y);
    await page.goto('/agents');
    await expect(page.getByRole('main').getByRole('link', { name: 'web', exact: true })).toHaveCount(0);
    await shot(page, 'project-header');
  });

  test('AE10: with 9 projects it lists the current one, 7 others and All projects (9), and no project select', async ({ page }) => {
    const items = Array.from({ length: 9 }, (_, i) => ({ id: i + 1, name: `proj-${i + 1}`, createdAt: '2026-01-01T00:00:00Z' }));
    await page.route(/\/api\/projects\?limit=200$/, (route) => route.fulfill({ json: { items, nextCursor: null } }));
    await page.addInitScript(() => localStorage.setItem('ci.lastProject', JSON.stringify('proj-9')));
    await page.goto('/account');
    await expect(projectLinks(page)).toHaveText([...items.slice(0, 7).map((p) => p.name), 'proj-9', 'All projects (9)']);
    await expect(projectLinks(page).nth(7)).toHaveAttribute('aria-current', 'true');
    await expect(nav(page).getByRole('combobox')).toHaveCount(0);
    await shot(page, 'sidebar-nine-projects');
  });

  test('AE11: with browser storage off every category is open, the rail is off and nothing errors', async ({ page }) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, 'localStorage', {
        get() {
          throw new DOMException('denied', 'SecurityError');
        },
      });
    });
    await page.goto('/p/web');
    for (const name of ['Projects', 'Delivery', 'Agents', 'Project settings', 'Administration']) {
      await expect(nav(page).getByRole('button', { name })).toHaveAttribute('aria-expanded', 'true');
    }
    expect((await nav(page).boundingBox()).width).toBe(236);
    await nav(page).getByRole('button', { name: 'Delivery' }).click();
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toBeHidden();
    await page.reload();
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toHaveAttribute('aria-expanded', 'true');
  });

  test('at 360px the drawer shows labels and groups even when the rail is on', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ci.nav', JSON.stringify({ v: 1, rail: true, closed: [] })));
    await page.setViewportSize(PHONE);
    await page.goto('/p/web');
    await page.getByRole('button', { name: 'Menu' }).click();
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: /^Dashboard/ })).toContainText('Dashboard');
    await expect(nav(page).getByRole('button', { name: 'Collapse sidebar' })).toHaveCount(0);
    await expect(nav(page).getByRole('button', { name: 'Sign out' })).toHaveText('Sign out');
    await nav(page).getByRole('button', { name: 'Delivery' }).click();
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toBeHidden();
    await shot(page, 'sidebar-drawer', [PHONE]);
    await page.getByRole('button', { name: 'Close menu' }).click();
    // Widening the window shows the rail the browser remembered.
    await page.setViewportSize({ width: 1280, height: 800 });
    expect((await nav(page).boundingBox()).width).toBe(56);
  });

  test('at 360px a tap on the link of the open page closes the drawer', async ({ page }) => {
    await page.setViewportSize(PHONE);
    await page.goto('/p/web');
    const menu = page.getByRole('button', { name: 'Menu', exact: true });
    await menu.click();
    await expect(menu).toHaveAttribute('aria-expanded', 'true');
    const here = nav(page).getByRole('link', { name: /^Dashboard/ });
    await expect(here).toHaveAttribute('aria-current', 'page');
    await here.click(); // the route does not change, so nothing else closes the drawer
    await expect(page).toHaveURL(/\/p\/web$/);
    await expect(menu).toHaveAttribute('aria-expanded', 'false');
    await expect(nav(page)).toBeHidden();
  });
});

test.describe('as viewer', () => {
  test.use({ storageState: as('viewer') });

  test('a user who may not view projects sees theirs and no All projects, and no Pools and agents', async ({ page }) => {
    await page.goto('/p/web');
    await expect(projectLinks(page)).toHaveText(['web']);
    await expect(nav(page).getByRole('link', { name: 'Pools and agents' })).toHaveCount(0);
    await expect(nav(page).getByRole('link', { name: 'Tokens' })).toHaveCount(0);
    await expect(nav(page).getByRole('combobox')).toHaveCount(0);
  });
});
