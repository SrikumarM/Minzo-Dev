// SPDX-License-Identifier: Apache-2.0
//
// The Audit log explorer (ADR 0046): the per-field filter bar sending server filters as query
// parameters, quick ranges, the server-side search (q), the relative and absolute time, a row that
// opens to its details with a before/after table and the raw JSON, numbered pages, Export CSV, and the
// filter bar at phone width.
import { readFile } from 'node:fs/promises';
import { test, expect, as } from '../setup.mjs';

test.use({ storageState: as('admin') });

const events = () => [
  {
    id: 502,
    at: '2026-11-02T09:05:00Z',
    actor: 'dev.tan',
    actorName: 'Dev Tan',
    action: 'pipeline.update',
    targetType: 'pipeline',
    targetId: '12',
    data: { project: 'web', old: { name: 'build', yamlPath: 'ci.yml', branch: 'main' }, new: { name: 'build-all', yamlPath: 'ci.yml', extra: true } },
  },
  { id: 501, at: '2026-11-02T08:00:00Z', actor: null, action: 'agent.offline', targetType: 'agent', targetId: '3', data: null },
];
// The view uses the numbered-page body (page/row); the CSV export uses the cursor body.
const mockAudit = (page, items = events(), over = {}) =>
  page.route(/\/api\/audit\?/, (route) => {
    const params = new URL(route.request().url()).searchParams;
    if (!params.has('page') && !params.has('row'))
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items, nextCursor: null }) });
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ items, total: items.length, capped: false, newer: 0, anchor: items[0]?.id ?? 0, page: 1, pageSize: 10, ...over }),
    });
  });

test('a row shows the time relative and absolute, and opens to the changes, the other data and the raw JSON', async ({ page }) => {
  await mockAudit(page);
  await page.goto('/organization/audit');
  const table = page.getByRole('region', { name: 'Audit events' });
  const row = table.getByRole('row').filter({ hasText: 'pipeline.update' });
  await expect(row.locator('time')).toBeVisible();
  await expect(row.locator('td').first()).toContainText(/2026/); // the absolute time under the relative one
  await expect(table.getByRole('row').filter({ hasText: 'agent.offline' }).getByRole('cell').nth(1)).toHaveText('system');
  await expect(row.getByRole('cell').nth(1)).toHaveText('Dev Tandev.tan'); // the display name, the username under it

  const toggle = row.getByRole('button', { name: /details of pipeline.update on pipeline 12$/ });
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await toggle.focus();
  await page.keyboard.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(toggle).toHaveAccessibleName('Hide details of pipeline.update on pipeline 12');

  await expect(page.locator('dd', { hasText: 'Dev Tan (dev.tan)' })).toBeVisible();
  const changes = page.getByRole('region', { name: 'Changes', exact: true });
  const changed = changes.getByRole('row').filter({ hasText: 'build-all' });
  await expect(changed).toContainText('name');
  await expect(changed).toContainText('Changed');
  await expect(changes.getByRole('row').filter({ hasText: 'branch' })).toContainText('Removed');
  await expect(changes.getByRole('row').filter({ hasText: 'extra' })).toContainText('Added');
  await expect(changes.getByRole('row').filter({ hasText: 'yamlPath' })).toHaveCount(0); // unchanged
  await expect(page.getByRole('region', { name: 'Event details' }).getByRole('row').filter({ hasText: 'project' })).toContainText('web');

  await page.getByText('Raw JSON', { exact: true }).click();
  await expect(page.locator('pre[aria-label="Raw JSON"]')).toContainText('"yamlPath": "ci.yml"');

  // an event without data says so
  await table.getByRole('row').filter({ hasText: 'agent.offline' }).getByRole('button', { name: /^Show details/ }).click();
  await expect(page.getByText('This event carries no extra details.')).toBeVisible();
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
});

test('the search box sends q to the server and resets to the first page', async ({ page }) => {
  await mockAudit(page);
  await page.goto('/organization/audit');
  const search = page.getByRole('searchbox', { name: 'Search events' });
  const sent = page.waitForRequest((r) => /\/api\/audit\?/.test(r.url()) && new URL(r.url()).searchParams.get('q') === 'build-all web');
  await search.fill('build-all web'); // debounced into the q parameter
  const q = new URL((await sent).url()).searchParams;
  expect(q.get('q')).toBe('build-all web');
  expect(q.get('page')).toBe('1');
});

test('numbered pages step through the server pages', async ({ page }) => {
  await page.route(/\/api\/audit\?/, (route) => {
    const pageNum = Number(new URL(route.request().url()).searchParams.get('page') || 1);
    const item = { ...events()[0], id: 600 + pageNum, action: `page.${pageNum}` };
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ items: [item], total: 250, capped: false, newer: 0, anchor: 999, page: pageNum, pageSize: 10 }),
    });
  });
  await page.goto('/organization/audit');
  await expect(page.getByRole('row').filter({ hasText: 'page.1' })).toBeVisible();
  await page.getByRole('button', { name: 'Page 2', exact: true }).click();
  await expect(page.getByRole('row').filter({ hasText: 'page.2' })).toBeVisible();
  await expect(page.getByRole('row').filter({ hasText: 'page.1' })).toHaveCount(0);
});

test('the per-field filters and the quick ranges go to the server as query parameters', async ({ page }) => {
  await page.goto('/organization/audit');
  // Each text field is a pill that opens a popover; the value applies when the form submits (Enter).
  const setText = async (label, value) => {
    await page.getByRole('button', { name: label, exact: true }).click();
    const input = page.getByRole('textbox', { name: label });
    await input.fill(value);
    await input.press('Enter');
  };
  await setText('Action', 'user.update'); // a contains filter, sent to the server
  await setText('Target type', 'user');
  await setText('Target id', '1');
  const sent = page.waitForRequest((r) => /\/api\/audit\?/.test(r.url()) && r.url().includes('actor=admin'));
  await page.getByRole('button', { name: 'Actor', exact: true }).click();
  await page.getByRole('combobox', { name: /^Actor/ }).selectOption('admin'); // applies and closes the popover
  const q = new URL((await sent).url()).searchParams;
  expect(q.get('targetType')).toBe('user');
  expect(q.get('targetId')).toBe('1');
  expect(q.get('action')).toBe('user.update');
  await expect(page.getByRole('button', { name: 'Remove Target type: user' })).toBeVisible(); // a removable chip per active filter
  await expect(page.getByRole('button', { name: 'Remove Target id: 1' })).toBeVisible();

  const ranged = page.waitForRequest((r) => /\/api\/audit\?/.test(r.url()) && r.url().includes('since='));
  await page.getByRole('button', { name: /^Date/ }).click();
  await page.getByRole('button', { name: 'Last 24 hours' }).click();
  const since = new URL((await ranged).url()).searchParams.get('since');
  expect(Date.now() - Date.parse(since)).toBeGreaterThan(23 * 3600e3);
  expect(Date.now() - Date.parse(since)).toBeLessThan(25 * 3600e3);

  const cleared = page.waitForRequest((r) => /\/api\/audit\?/.test(r.url()) && !r.url().includes('actor='));
  await page.getByRole('button', { name: 'Clear all' }).click();
  await cleared;
  await expect(page.getByRole('button', { name: 'Clear all' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Actor', exact: true })).toBeVisible();
});

test('Export CSV downloads the filtered events with a header line', async ({ page }) => {
  await page.goto('/organization/audit');
  await expect(page.getByRole('region', { name: 'Audit events' })).toBeVisible();
  const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'Export CSV' }).click()]);
  expect(download.suggestedFilename()).toMatch(/^audit-\d{8}-\d{4}\.csv$/);
  const text = (await readFile(await download.path(), 'utf8')).replace(/^﻿/, '');
  const lines = text.split('\r\n');
  expect(lines[0]).toBe('id,time,actor,action,targetType,targetId,data,actorName');
  expect(lines.length).toBeGreaterThan(2);
  expect(lines[1]).toMatch(/^\d+,\d{4}-\d\d-\d\dT/);
  await expect(page.getByText(/^Exported [\d,]+ events/)).toBeVisible();
});

test('the filter bar and the details fit a phone, with a 44px Export target', async ({ page }) => {
  await mockAudit(page);
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto('/organization/audit');
  await expect(page.getByRole('button', { name: 'Actor', exact: true })).toBeVisible();
  const date = page.getByRole('button', { name: /^Date/ });
  await date.click();
  expect((await page.getByRole('button', { name: 'Last hour' }).boundingBox()).height).toBeGreaterThanOrEqual(44);
  await date.click(); // close the popover
  expect((await page.getByRole('button', { name: 'Export CSV' }).boundingBox()).height).toBeGreaterThanOrEqual(44);
  await page.getByRole('button', { name: /^Show details of pipeline.update/ }).click();
  await expect(page.getByRole('region', { name: 'Changes', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
});
