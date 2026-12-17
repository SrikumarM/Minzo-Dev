// SPDX-License-Identifier: Apache-2.0
//
// The sidebar after M14e (design A1 and A2): an icon rail with no scrollbar and a tooltip on every
// icon, no Projects category, and the project switcher in the context bar above the title. Still
// covered from M14d: closing a category, the remembered rail, no browser storage, the phone drawer.
import { mkdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { test, expect, as, seed, settled, shot } from '../setup.mjs';

const PHONE = { width: 360, height: 740 };
const nav = (page) => page.getByRole('navigation', { name: 'Main' });
const switcher = (page) => page.getByRole('button', { name: /^Project: / });
const choices = (page) => page.getByRole('list', { name: 'Projects' }).getByRole('link');
const RAIL = () => localStorage.setItem('ci.nav', JSON.stringify({ v: 1, rail: true, closed: [] }));
const many = (n) => Array.from({ length: n }, (_, i) => ({ id: i + 1, name: `proj-${String(i + 1).padStart(2, '0')}`, createdAt: '2026-01-01T00:00:00Z' }));
const listProjects = (page, items) => page.route(/\/api\/projects\?limit=200$/, (route) => route.fulfill({ json: { items, nextCursor: null } }));
const scrollerOf = (page) => nav(page).locator('.nav-scroll');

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
    await page.reload();
    await expect(delivery).toHaveAttribute('aria-expanded', 'false');
    await expect(pipelines).toBeHidden();

    // The rail: 56 pixels wide, every item still named, no category button.
    // The button sits on the sidebar's right line in both states, and the logo stays.
    const middle = async (name) => {
      const b = await nav(page).getByRole('button', { name }).boundingBox();
      return b.x + b.width / 2;
    };
    const home = nav(page).getByRole('link', { name: 'Minzo Dev' });
    await expect(home).toBeVisible();
    expect(await middle('Collapse sidebar')).toBe(248);
    await nav(page).getByRole('button', { name: 'Collapse sidebar' }).click();
    await expect(nav(page).getByRole('button', { name: 'Expand sidebar' })).toBeFocused();
    expect((await nav(page).boundingBox()).width).toBe(56);
    expect(await middle('Expand sidebar')).toBe(56);
    await expect(home).toBeVisible();
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toHaveCount(0);
    await expect(pipelines).toBeVisible();
    await expect(pipelines).toHaveAttribute('title', 'Pipelines');
    // Guide and the account menu are not rail links any more: they moved to the top-right bar (rebrand).
    for (const name of [/^Dashboard/, 'Tokens', 'Audit log']) await expect(nav(page).getByRole('link', { name, exact: typeof name === 'string' })).toBeVisible();
    await page.reload();
    expect((await nav(page).boundingBox()).width).toBe(56);

    // Expanding again keeps the closed category closed.
    await nav(page).getByRole('button', { name: 'Expand sidebar' }).click();
    expect((await nav(page).boundingBox()).width).toBe(248);
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toHaveAttribute('aria-expanded', 'false');
  });

  test('the wide sidebar has no Projects category and starts at the Dashboard', async ({ page }) => {
    await page.goto('/p/web/pipelines');
    await expect(nav(page).getByRole('heading', { level: 2 })).toHaveText(['Delivery', 'Agents', 'Project settings', 'User management', 'Approvals', 'Organization', 'Backups']);
    await expect(nav(page).getByRole('list', { name: 'Projects' })).toHaveCount(0);
    await expect(nav(page).getByRole('link', { name: 'All projects' })).toHaveCount(0);
    await expect(nav(page).getByRole('link', { name: 'platform', exact: true })).toHaveCount(0);
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toHaveAttribute('aria-current', 'page');
    // Sign out left the sidebar for the account menu in the top-right bar (rebrand).
    await expect(nav(page).getByRole('button', { name: 'Sign out' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^Account menu/ })).toBeVisible();
    // a stored state that still closes the removed category is ignored
    await page.evaluate(() => localStorage.setItem('ci.nav', JSON.stringify({ v: 1, rail: false, closed: ['projects'] })));
    await page.reload();
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toHaveAttribute('aria-expanded', 'true');
    await shot(page, 'sidebar-wide');
  });

  test('the rail has no scrollbar, fits 1215px and keeps 40px icons 4px apart', async ({ page }) => {
    await page.addInitScript(RAIL);
    // 1215: the admin's rail holds 20 screens since Guide left the sidebar for the top bar (rebrand); Sign-in joined it earlier (ADR 0048)
    await page.setViewportSize({ width: 1280, height: 1215 });
    await page.goto('/p/web');
    await expect(nav(page).getByRole('button', { name: 'Expand sidebar' })).toBeVisible();
    const scroller = scrollerOf(page);
    const m = await scroller.evaluate((el) => ({ bar: getComputedStyle(el).scrollbarWidth, wide: el.scrollWidth - el.clientWidth, tall: el.scrollHeight - el.clientHeight, nav: el.closest('nav').scrollHeight - el.closest('nav').clientHeight }));
    // nav: 0 proves the whole rail fits the 1215px window with no scroll.
    expect(m).toEqual({ bar: 'none', wide: 0, tall: 0, nav: 0 });
    const boxes = [];
    for (const name of ['Pipelines', 'Environments']) boxes.push(await nav(page).getByRole('link', { name, exact: true }).boundingBox());
    expect(boxes.map((b) => [b.width, b.height])).toEqual([[40, 40], [40, 40]]);
    expect(boxes[1].y - (boxes[0].y + boxes[0].height)).toBe(4);
    // a category is a hairline, with no heading and no fold button
    await expect(nav(page).getByRole('heading')).toHaveCount(0);
    await expect(nav(page).getByRole('button', { name: 'Collapse sidebar' })).toHaveCount(0);
    // order: the mark, then the screen icons from Dashboard down (Guide and the account
    // menu left the rail for the top bar; rebrand)
    const ys = [];
    for (const l of [nav(page).getByRole('link', { name: 'Minzo Dev' }), nav(page).getByRole('link', { name: 'Dashboard' }), nav(page).getByRole('link', { name: 'Pipelines', exact: true })]) ys.push((await l.boundingBox()).y);
    expect([...ys].sort((a, b) => a - b)).toEqual(ys);
    await shot(page, 'sidebar-rail');
  });

  test('in a short window the rail scrolls without a bar and fades where more is hidden', async ({ page }) => {
    await page.addInitScript(RAIL);
    await page.setViewportSize({ width: 1280, height: 560 });
    await page.goto('/p/web');
    const scroller = scrollerOf(page);
    await expect(scroller).toHaveClass(/fade-y/);
    const m = await scroller.evaluate((el) => ({ bar: getComputedStyle(el).scrollbarWidth, wide: el.scrollWidth - el.clientWidth, tall: el.scrollHeight > el.clientHeight, bottom: el.hasAttribute('data-bottom'), top: el.hasAttribute('data-top') }));
    expect(m).toEqual({ bar: 'none', wide: 0, tall: true, bottom: true, top: false });
    await scroller.evaluate((el) => el.scrollTo(0, el.scrollHeight));
    await expect(scroller).toHaveAttribute('data-top', 'true');
    await expect(scroller).not.toHaveAttribute('data-bottom', /.*/);
    await nav(page).getByRole('link', { name: 'Audit log', exact: true }).scrollIntoViewIfNeeded();
    await expect(nav(page).getByRole('link', { name: 'Audit log', exact: true })).toBeInViewport();
    await shot(page, 'sidebar-rail-short', [{ width: 1280, height: 560 }]);
  });

  test('a rail icon shows its name on hover and on keyboard focus, above everything', async ({ page }) => {
    await page.addInitScript(RAIL);
    await page.goto('/p/web');
    const link = nav(page).getByRole('link', { name: 'Environments', exact: true });
    const tip = () => link.evaluate((el) => {
      const s = getComputedStyle(el, '::after');
      return { text: s.content, position: s.position, z: s.zIndex, left: parseFloat(s.left) };
    });
    expect((await tip()).text).toBe('none');
    await link.hover();
    expect(await tip()).toEqual({ text: '"Environments"', position: 'fixed', z: '70', left: 56 });
    await page.mouse.move(700, 400);
    expect((await tip()).text).toBe('none');
    await link.focus();
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Tab');
    expect((await tip()).text).toBe('"Environments"');
    await expect(link).toHaveAttribute('title', 'Environments');
    await link.hover();
    await shot(page, 'sidebar-rail-tooltip');
  });

  test('the account menu button in the top bar opens the sign-out menu and Escape closes it', async ({ page }) => {
    await page.addInitScript(RAIL);
    await page.goto('/p/web');
    // The account menu moved from the rail foot to the top-right bar (rebrand), so it is page-scoped.
    const user = page.getByRole('button', { name: /^Account menu/ });
    await expect(user).toHaveText(/^[A-Z]{1,2}$/);
    await user.click();
    const menu = page.getByLabel('Account', { exact: true }).filter({ visible: true }); // each top bar, desktop and phone, has its own
    await expect(menu.getByRole('button', { name: 'Sign out' })).toBeVisible();
    // the menu floats at the viewport's edge, so it is photographed at the viewport, not the full page
    await settled(menu);
    mkdirSync(fileURLToPath(new URL('../out/shots', import.meta.url)), { recursive: true });
    for (const colorScheme of ['dark', 'light']) {
      await page.emulateMedia({ colorScheme });
      await page.screenshot({ path: fileURLToPath(new URL(`../out/shots/sidebar-rail-user-viewport-${colorScheme}.png`, import.meta.url)) });
    }
    await page.emulateMedia({ colorScheme: 'light' });
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    await expect(user).toHaveAttribute('aria-expanded', 'false');
  });

  test('a project page has the switcher above its title, naming the current project', async ({ page }) => {
    await page.goto('/p/web');
    const button = switcher(page);
    await expect(button).toHaveText('web');
    const [above, title] = await Promise.all([button.boundingBox(), page.getByRole('heading', { level: 1, name: 'web' }).boundingBox()]);
    expect(above.y + above.height).toBeLessThanOrEqual(title.y);
    await expect(page.getByRole('main').getByRole('link', { name: 'web', exact: true })).toHaveCount(0);
    for (const path of ['/agents', '/user-management/users', '/user-management/roles', '/organization/audit']) {
      await page.goto(path);
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await expect(switcher(page), path).toHaveCount(0);
    }
  });

  test('the switcher lists the projects, ticks the current one and keeps the screen on a switch', async ({ page }) => {
    await page.goto('/p/web/pipelines');
    await switcher(page).click();
    // admin.spec.js may have added a project of its own, so look at the seeded two
    await expect(choices(page).filter({ hasText: /^(platform|web)$/ })).toHaveText(['platform', 'web']);
    await expect(choices(page).filter({ hasText: /^web$/ })).toHaveAttribute('aria-current', 'true');
    await expect(choices(page).filter({ hasText: /^platform$/ })).not.toHaveAttribute('aria-current', /.*/);
    await expect(page.getByRole('textbox', { name: 'Filter projects' })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'All projects' })).toHaveAttribute('href', '/overview');
    await shot(page, 'project-switcher');
    await choices(page).filter({ hasText: /^platform$/ }).click();
    await expect(page).toHaveURL(/\/p\/platform\/pipelines$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Pipelines' })).toBeVisible();
    await expect(switcher(page)).toHaveText('platform');
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toHaveAttribute('aria-current', 'page');
    // the choice is remembered: a global page keeps it
    await page.goto('/user-management/users');
    await page.goto('/p/web/environments');
    await switcher(page).click();
    await page.getByRole('link', { name: 'All projects' }).click();
    await expect(page).toHaveURL(/\/overview$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
  });

  test('the switcher of a run goes to the Dashboard of the project chosen', async ({ page }) => {
    await page.goto(`/runs/${seed().runs.broken.id}`);
    await switcher(page).click();
    await choices(page).filter({ hasText: /^platform$/ }).click();
    await expect(page).toHaveURL(/\/p\/platform$/);
    await expect(page.getByRole('heading', { level: 1, name: 'platform' })).toBeVisible();
  });

  test('the switcher works from the keyboard: Enter opens it, arrows move, Escape returns to the button', async ({ page }) => {
    await page.goto('/p/web/library');
    const button = switcher(page);
    await button.focus();
    await page.keyboard.press('Enter');
    await expect(choices(page).filter({ hasText: /^web$/ })).toBeFocused();
    for (let i = 0; i < 5; i++) await page.keyboard.press('ArrowUp');
    await expect(choices(page).first()).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(button).toBeFocused();
    await expect(page.getByRole('list', { name: 'Projects' })).toBeHidden();
    await page.keyboard.press('Enter');
    for (let i = 0; i < 5; i++) await page.keyboard.press('ArrowUp');
    await expect(choices(page).first()).toBeFocused();
    const first = await choices(page).first().textContent();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/p/${first}/library$`));
    await expect(switcher(page)).toHaveText(first);
  });

  test('with 9 projects the switcher has a filter, and Enter in it opens the first match', async ({ page }) => {
    await listProjects(page, many(9));
    await page.goto('/p/proj-09/pipelines');
    await switcher(page).click();
    const filter = page.getByRole('textbox', { name: 'Filter projects' });
    await expect(filter).toBeFocused();
    await expect(choices(page)).toHaveCount(9);
    await expect(page.getByText('more, type to filter').filter({ visible: true })).toHaveCount(0);
    await filter.fill('PROJ-0');
    await expect(choices(page)).toHaveCount(9);
    await filter.fill('-07');
    await expect(choices(page)).toHaveText(['proj-07']);
    await filter.fill('zzz');
    await expect(page.getByText('No project matches.')).toBeVisible();
    await filter.fill('proj-0');
    await page.keyboard.press('ArrowDown');
    await expect(choices(page).first()).toBeFocused();
    await filter.focus();
    await filter.fill('-03');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/p\/proj-03\/pipelines$/);
  });

  test('with 25 projects it lists 20, the current one among them, and says how many more', async ({ page }) => {
    await listProjects(page, many(25));
    await page.goto('/p/proj-25');
    await switcher(page).click();
    await expect(choices(page)).toHaveCount(20);
    await expect(choices(page).last()).toHaveText('proj-25');
    await expect(choices(page).last()).toHaveAttribute('aria-current', 'true');
    await expect(page.getByText('5 more, type to filter').filter({ visible: true })).toBeVisible();
    await page.getByRole('textbox', { name: 'Filter projects' }).fill('proj-2');
    await expect(choices(page)).toHaveCount(6);
    await expect(page.getByText('more, type to filter').filter({ visible: true })).toHaveCount(0);
  });

  test('the wizard route /p/web/pipelines/new opens inside the shell with Pipelines current', async ({ page }) => {
    await page.goto('/p/web/pipelines/new');
    await expect(page).toHaveURL(/\/p\/web\/pipelines\/new$/);
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toHaveAttribute('aria-current', 'page');
    await expect(switcher(page)).toHaveText('web');
    await expect(page.getByText('You do not have permission')).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Page not found' })).toHaveCount(0);
    // the switcher keeps the wizard in the other project
    await switcher(page).click();
    await choices(page).filter({ hasText: /^platform$/ }).click();
    await expect(page).toHaveURL(/\/p\/platform\/pipelines\/new$/);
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
    for (const name of ['Delivery', 'Agents', 'Project settings', 'User management', 'Approvals', 'Organization', 'Backups']) {
      await expect(nav(page).getByRole('button', { name })).toHaveAttribute('aria-expanded', 'true');
    }
    expect((await nav(page).boundingBox()).width).toBe(248);
    await nav(page).getByRole('button', { name: 'Delivery' }).click();
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toBeHidden();
    await page.reload();
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toHaveAttribute('aria-expanded', 'true');
  });

  test('at 360px the drawer shows labels and groups even when the rail is on, and nothing scrolls sideways', async ({ page }) => {
    await page.addInitScript(RAIL);
    await page.setViewportSize(PHONE);
    await page.goto('/p/web');
    await page.getByRole('button', { name: 'Menu', exact: true }).click();
    await expect(nav(page).getByRole('button', { name: 'Delivery' })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: /^Dashboard/ })).toContainText('Dashboard');
    await expect(nav(page).getByRole('button', { name: 'Collapse sidebar' })).toHaveCount(0);
    await expect(nav(page).getByRole('list', { name: 'Projects' })).toHaveCount(0);
    // Sign out left the drawer for the account menu in the phone's top bar (rebrand).
    await expect(nav(page).getByRole('button', { name: 'Sign out' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^Account menu/ })).toBeVisible();
    await nav(page).getByRole('button', { name: 'Delivery' }).click();
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toBeHidden();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    await shot(page, 'sidebar-drawer', [PHONE]);
    await page.getByRole('button', { name: 'Close menu' }).click();
    // the switcher opens inside the phone's width
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    await switcher(page).click();
    const panel = await page.getByRole('list', { name: 'Projects' }).locator('xpath=..').boundingBox();
    expect(panel.x).toBeGreaterThanOrEqual(0);
    expect(panel.x + panel.width).toBeLessThanOrEqual(360);
    await shot(page, 'project-switcher-phone', [PHONE]);
    await page.keyboard.press('Escape');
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

  test('a user with one project and no right to view projects sees its name, no switcher and no All projects', async ({ page }) => {
    await page.goto('/p/web');
    await expect(page.getByRole('banner').getByText('web', { exact: true })).toBeVisible();
    await expect(switcher(page)).toHaveCount(0);
    await expect(nav(page).getByRole('link', { name: 'Pools and agents' })).toHaveCount(0);
    await expect(nav(page).getByRole('link', { name: 'Tokens' })).toHaveCount(0);
    await expect(nav(page).getByRole('combobox')).toHaveCount(0);
  });

  test('without pipelines.create the wizard route says so', async ({ page }) => {
    await page.goto('/p/web/pipelines/new');
    await expect(page.getByRole('heading', { level: 1, name: 'New pipeline' })).toBeVisible();
    await expect(page.getByText('You do not have permission to create pipelines in web.')).toBeVisible();
  });
});
