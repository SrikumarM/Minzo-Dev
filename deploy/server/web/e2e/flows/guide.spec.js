// SPDX-License-Identifier: Apache-2.0
//
// The Guide (U12) and the old Tasks address (M14d): looking up a task (F4), the status of a task with
// and without its manifest (AE14), /tasks opening the Guide (AE12), a link out of the Guide shown as text (AE15), markup in a page shown as text
// (R54), links that stay inside the SPA, the page tree, the drawn charts, and the screenshots of both screens (R9).
import { test, expect, as, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const h1 = (page, name) => page.getByRole('heading', { level: 1, name, exact: true });
// a row of the home's task lists, not the page tree's
const taskRow = (page, name) => page.locator('ul[aria-label$=" tasks"] > li').filter({ has: page.getByRole('link', { name, exact: true }) });
const tree = (page) => page.getByRole('navigation', { name: 'Guide pages' });
const noSideScroll = async (page) => {
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  await page.setViewportSize({ width: 1280, height: 800 });
};

test('F4: searching "copy" finds FileCopy@1 as Available, whose page has the inputs table and stays in the Guide', async ({ page }) => {
  await page.goto('/guide');
  await expect(h1(page, 'Guide')).toBeVisible();
  for (const ref of ['Pipeline YAML reference', 'Expressions', 'Variables', 'Logging commands', 'Getting started', 'REST API']) {
    await expect(page.getByRole('region', { name: /^(Writing pipelines|Get started|APIs)/ }).getByRole('link', { name: ref, exact: true })).toHaveAttribute('href', /^\/guide\//);
  }
  await expect(page.getByRole('heading', { level: 2, name: /^Utility/ })).toBeVisible();
  await expect(page.getByText('125 of 125 pages')).toBeVisible();
  await noSideScroll(page);
  await shot(page, 'guide');

  // The page has loaded once; a full page load would drop this mark.
  await page.evaluate(() => (window.spa = true));
  await page.getByRole('searchbox', { name: 'Search the Guide' }).fill('copy');
  await expect(page.getByRole('link', { name: 'CMakeBuild@1', exact: true })).toHaveCount(0);
  await taskRow(page, 'FileCopy@1').getByRole('link').click();

  await expect(h1(page, 'FileCopy@1')).toBeVisible();
  await expect(page).toHaveURL('/guide/FileCopy');
  const inputs = page.getByRole('region', { name: 'Inputs' });
  await expect(inputs.getByRole('columnheader', { name: 'Input', exact: true })).toBeVisible();
  await expect(inputs.getByRole('cell', { name: 'SourceFolder', exact: true })).toBeVisible();
  expect(await page.evaluate(() => window.spa)).toBe(true);
  await noSideScroll(page);
  await shot(page, 'guide-page');

  // A link to a heading on another Guide page opens that page there, still without a page load.
  await page.getByRole('main').getByRole('link', { name: 'Guide', exact: true }).click();
  await page.getByRole('searchbox', { name: 'Search the Guide' }).fill('BashScript');
  await page.getByRole('link', { name: 'BashScript@1', exact: true }).click();
  await page.getByRole('link', { name: '../variables.md' }).click();
  await expect(h1(page, 'Variables')).toBeVisible();
  await expect(page).toHaveURL('/guide/variables#environment-variable-mapping');
  const mapping = page.getByRole('heading', { name: 'Environment-variable mapping' });
  await expect(mapping).toBeInViewport();
  await expect(mapping).toBeFocused();

  // A link to a heading on the same page scrolls to it.
  await page.evaluate(() => scrollTo(0, 0));
  await page.getByRole('link', { name: 'Predefined variables', exact: true }).first().click();
  await expect(page).toHaveURL('/guide/variables#predefined-variables');
  await expect(page.getByRole('heading', { name: 'Predefined variables', exact: true })).toBeInViewport();
  expect(await page.evaluate(() => window.spa)).toBe(true);
});

test('AE14: a task not in this build is left out, and /tasks opens the Guide, which lists FileCopy@1 with its link', async ({ page }) => {
  await page.goto('/guide');
  await expect(page.getByLabel('Availability')).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'CloudPowerShell@1', exact: true })).toHaveCount(0);
  // The catalogue is Task and Purpose alone: the tier column and its filter are gone (cc4b7d3),
  // so a row says what the task is for, not a grade.
  await expect(page.getByLabel('Tier')).toHaveCount(0);
  await expect(taskRow(page, 'FileCopy@1')).not.toContainText(/\bT\d\b/);
  await page.getByRole('searchbox', { name: 'Search the Guide' }).fill('no task has this');
  await expect(page.getByText('Nothing in the Guide matches this search.')).toBeVisible();
  await page.getByRole('button', { name: 'Clear search' }).click();
  await expect(page.getByText('125 of 125 pages')).toBeVisible();


  // AE12: the Tasks screen is gone; its address opens the Guide, whose list has every task.
  await page.goto('/tasks');
  await expect(page).toHaveURL(/\/guide$/);
  await expect(h1(page, 'Guide')).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Tasks' })).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'FileCopy@1', exact: true })).toHaveAttribute('href', '/guide/FileCopy');
  await expect(page.getByText('125 of 125 pages')).toBeVisible();
  await noSideScroll(page);
  await page.getByRole('link', { name: 'FileCopy@1', exact: true }).click();
  await expect(h1(page, 'FileCopy@1')).toBeVisible();
});

test('AE15 and R54: a task page has no Migrating section, whose link leads out of the Guide, and markup in a page is text', async ({ page }) => {
  await page.goto('/guide/FileCopy');
  await expect(h1(page, 'FileCopy@1')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Migrating' })).toHaveCount(0);
  await expect(page.getByText('task-map')).toHaveCount(0);
  await expect(page.locator('a[href*="migration"]')).toHaveCount(0);

  await page.goto('/guide/ConfigTransform');
  await expect(page.getByText('<appSettings>').first()).toBeVisible();
  await expect(page.locator('main appSettings, main configuration')).toHaveCount(0);
});

test('the wheel scrolls the page while the pointer is over a table, a short one and one with its own scroll box', async ({ page }) => {
  const wheelOver = async (target) => {
    await target.scrollIntoViewIfNeeded();
    await target.click();
    const was = await page.evaluate(() => scrollY);
    await page.mouse.wheel(0, 300);
    await expect.poll(() => page.evaluate(() => scrollY)).toBeGreaterThan(was + 100);
  };
  await page.goto('/guide/yaml-reference');
  await wheelOver(page.getByRole('cell', { name: 'Name and resource', exact: true }));
  await page.setViewportSize({ width: 1280, height: 420 });
  await page.goto('/user-management/roles');
  const table = page.getByRole('region').filter({ has: page.getByRole('table') }).first();
  await table.hover();
  await page.mouse.wheel(0, 5000); // to the end of the table's own scroll
  await page.waitForTimeout(400);
  const was = await page.evaluate(() => scrollY);
  const more = await page.evaluate(() => document.documentElement.scrollHeight - innerHeight - scrollY);
  if (more > 20) {
    await page.mouse.wheel(0, 300);
    await expect.poll(() => page.evaluate(() => scrollY)).toBeGreaterThan(was);
  }
});

test('the home: search marks matches, the category narrows, Back keeps both, "/" and Enter work', async ({ page }) => {
  await page.goto('/guide');
  await expect(page.getByText('125 of 125 pages')).toBeVisible();
  const search = page.getByRole('searchbox', { name: 'Search the Guide' });
  await page.keyboard.press('/');
  await expect(search).toBeFocused();
  await search.fill('copy');
  await expect(taskRow(page, 'FileCopy@1').locator('mark').first()).toHaveText('Copy');
  await page.getByRole('group', { name: 'Category' }).getByRole('button', { name: /^Utility/ }).click();
  await expect(page).toHaveURL('/guide?q=copy&category=Utility');
  await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveCount(1);
  await shot(page, 'guide-search');

  // a click anywhere on the row opens the task
  const row = await taskRow(page, 'FileCopy@1').boundingBox();
  await page.mouse.click(row.x + row.width * 0.7, row.y + row.height / 2);
  await expect(h1(page, 'FileCopy@1')).toBeVisible();
  await page.goBack();
  await expect(search).toHaveValue('copy');
  await expect(page.getByRole('button', { name: /^Utility/ })).toHaveAttribute('aria-pressed', 'true');

  // the documentation is searched too, and Enter opens the first result
  await page.goto('/guide');
  const docs = page.getByRole('group', { name: 'Category' }).getByRole('button', { name: /^Documentation/ });
  await expect(page.getByRole('main').getByRole('heading', { level: 2 }).first()).toHaveText(/^Get started/); // before the tasks
  await docs.click();
  await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveCount(8);
  await expect(page.getByText('34 of 125 pages')).toBeVisible();
  await shot(page, 'guide-writing');
  await search.fill('expres');
  await page.keyboard.press('Enter');
  await expect(h1(page, 'Expressions')).toBeVisible();

  // Back leaves the page for the home as it was, however many of its sections were visited
  await page.setViewportSize({ width: 1720, height: 800 });
  await page.goto('/guide?category=Utility');
  await taskRow(page, 'FileCopy@1').getByRole('link').click();
  const nav = page.getByRole('navigation', { name: 'On this page' });
  await nav.getByRole('link', { name: 'Inputs', exact: true }).click();
  await expect(page).toHaveURL('/guide/FileCopy#inputs');
  await nav.getByRole('link', { name: 'Examples', exact: true }).click();
  await expect(page).toHaveURL('/guide/FileCopy#examples');
  await page.getByRole('button', { name: 'Back to the Guide' }).click();
  await expect(page).toHaveURL('/guide?category=Utility');
  // and from a page opened by its address, to the plain home
  await page.goto('/guide/expressions#syntax');
  await page.getByRole('button', { name: 'Back to the Guide' }).click();
  await expect(page).toHaveURL('/guide');
});

test('a page: the outline follows the reader, code and headings copy, and the foot leads on', async ({ page, context }) => {
  await page.setViewportSize({ width: 1700, height: 800 }); // about the least window with the tree and the outline beside the text
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const clip = () => page.evaluate(() => navigator.clipboard.readText());
  await page.goto('/guide/FileCopy');
  const nav = page.getByRole('navigation', { name: 'On this page' });
  await expect(nav).toBeVisible();
  expect(await page.locator('article table').evaluateAll((all) => all.map((t) => t.parentElement.scrollWidth - t.parentElement.clientWidth))).toEqual([0, 0]); // no table is cut off
  await nav.getByRole('link', { name: 'Behaviour', exact: true }).click();
  await expect(page).toHaveURL('/guide/FileCopy#behaviour');
  await expect(nav.getByRole('link', { name: 'Behaviour', exact: true })).toHaveAttribute('aria-current', 'location');
  await page.evaluate(() => scrollTo(0, 0));
  await expect(nav.getByRole('link', { name: 'Purpose', exact: true })).toHaveAttribute('aria-current', 'location');
  await expect(nav.locator('[aria-current]')).toHaveCount(1);

  await page.getByRole('button', { name: 'Copy code' }).first().click();
  expect(await clip()).toContain('FileCopy@1');
  await page.getByRole('heading', { name: 'Inputs', exact: true }).hover();
  await page.getByRole('button', { name: 'Copy link to Inputs', exact: true }).click();
  expect(await clip()).toMatch(/\/guide\/FileCopy#inputs$/);

  await page.getByRole('navigation', { name: 'Previous and next page' }).getByRole('link', { name: /^Next/ }).click();
  await expect(h1(page, 'FileCopy@1')).toBeHidden();
  await expect(page.getByRole('navigation', { name: 'On this page' })).toBeVisible();

  // a narrow screen folds the outline into the page
  await page.goto('/guide/yaml-reference');
  await expect(h1(page, 'Pipeline YAML reference')).toBeVisible();
  const outline = page.getByRole('navigation', { name: 'On this page' });
  await page.screenshot({ path: 'e2e/out/shots/guide-reference-1700.png' });
  // the room for it is the content's, so a smaller Text size keeps it beside the text in a smaller window
  await page.setViewportSize({ width: 1300, height: 800 });
  await expect(outline).toBeHidden();
  const zoom = (z) => page.evaluate((v) => { document.documentElement.style.zoom = v; document.documentElement.style.setProperty('--zoom', v); }, z);
  await zoom('0.75');
  await expect(outline).toBeVisible();
  const text = await page.getByRole('article').boundingBox();
  expect((await outline.boundingBox()).x).toBeGreaterThan(text.x + text.width);
  await page.screenshot({ path: 'e2e/out/shots/guide-reference-1300-small.png' });
  await zoom('1');
  await page.setViewportSize({ width: 360, height: 740 });
  // names what is too wide, so a failure says where to look
  expect(
    await page.evaluate(() =>
      document.documentElement.scrollWidth <= innerWidth ? [] : [...document.querySelectorAll('main *')].filter((el) => el.getBoundingClientRect().right > innerWidth && !el.closest('[role=region], pre')).map((el) => `${el.tagName} ${el.textContent.slice(0, 60)}`).slice(0, 8),
    ),
  ).toEqual([]);
  await page.setViewportSize({ width: 360, height: 740 });
  await expect(page.getByRole('navigation', { name: 'On this page' })).toBeHidden();
  const fold = page.locator('details', { hasText: 'On this page' });
  await fold.locator('summary').click();
  await fold.getByRole('link', { name: 'Generated step names', exact: true }).click();
  await expect(fold).not.toHaveAttribute('open');
  await expect(page.getByRole('heading', { name: 'Generated step names', exact: true })).toBeInViewport();
});

test('the page tree lists the documentation and the tasks, marks the page in view, and folds on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 800 });
  await page.goto('/guide/FileCopy');
  const nav = tree(page);
  await expect(nav.getByRole('link', { name: 'FileCopy@1', exact: true })).toHaveAttribute('aria-current', 'page'); // its category is open
  await expect(nav.getByRole('link', { name: 'CMakeBuild@1', exact: true })).toBeHidden(); // another category stays shut
  await nav.getByRole('list', { name: 'Operate' }).getByRole('link', { name: 'Web UI', exact: true }).click();
  await expect(h1(page, 'Web UI')).toBeVisible();
  await expect(page).toHaveURL('/guide/web-ui');
  await expect(nav.getByRole('link', { name: 'Web UI', exact: true })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('main').getByText('Guide, Operate')).toBeVisible();
  // a page's foot runs on through the tree's documentation pages
  await expect(page.getByRole('navigation', { name: 'Previous and next page' }).getByRole('link', { name: /Next/ })).toContainText('Runbook: approve a production release'); // the first page of the next section
  await page.setViewportSize({ width: 360, height: 740 });
  await expect(nav).toBeHidden();
  const fold = page.locator('details', { hasText: 'Guide pages' });
  await fold.locator(':scope > summary').click(); // not the task categories' folds inside it
  await fold.getByRole('link', { name: 'Security', exact: true }).click();
  await expect(h1(page, 'Security')).toBeVisible();
  await expect(fold).not.toHaveAttribute('open');
});

test('a chart is an image drawn ahead, in the theme in view, with its source; an HTML anchor in a page is a link target', async ({ page }) => {
  await page.goto('/guide/flowcharts');
  const chart = page.getByRole('img', { name: /^Chart: / }).first();
  await chart.scrollIntoViewIfNeeded();
  await expect(chart).toBeVisible();
  expect(await chart.evaluate((img) => [img.complete, img.naturalWidth > 0, img.getAttribute('src')])).toEqual([true, true, expect.stringMatching(/^\/api\/guide\/charts\/[0-9a-f]{16}-light\.svg$/)]);
  const figure = page.locator('figure').first();
  await figure.getByText('Chart source').click();
  await expect(figure.locator('pre')).toContainText('flowchart');
  await expect(figure.getByRole('link', { name: 'Open the chart at full size' })).toHaveAttribute('target', '_blank');
  await shot(page, 'guide-chart');
  // the dark theme shows the dark drawing, with no page load
  await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
  const dark = page.getByRole('img', { name: /^Chart: / }).first();
  await expect(dark).toHaveAttribute('src', /-dark\.svg$/);
  await expect.poll(() => dark.evaluate((img) => img.complete && img.naturalWidth > 0)).toBe(true);
  await shot(page, 'guide-chart-dark');
  await page.evaluate(() => document.documentElement.removeAttribute('data-theme'));

  // every chart of the chart pages decodes as an image, in both themes (a lazy one loads only in view)
  for (const p of ['/guide/flowcharts', '/guide/flowcharts-detailed']) {
    await page.goto(p);
    await expect(page.getByRole('img', { name: /^Chart: / }).first()).toBeVisible();
    const broken = await page.evaluate(async () => {
      const srcs = [...document.querySelectorAll('figure img')].map((i) => i.getAttribute('src'));
      const bad = [];
      for (const src of srcs) await Object.assign(new Image(), { src }).decode().catch(() => bad.push(src));
      return [srcs.length, bad];
    });
    expect(broken[0]).toBeGreaterThan(10);
    expect(broken[1]).toEqual([]);
  }

  // <a id="run-delete"></a> in web-ui.md is the target of links to it
  await page.goto('/guide/web-ui#run-delete');
  await expect(page.locator('#run-delete')).toBeFocused();
  await expect(page.locator('#run-delete')).toBeInViewport();
});
