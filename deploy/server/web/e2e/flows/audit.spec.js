// SPDX-License-Identifier: Apache-2.0
//
// The Audit log explorer (ADR 0046): who did what and from where in a row, a row that opens to the
// changes, the way the request took and the account, the raw JSON in a popup, the filters sent to the
// server as query parameters, the server-side search (q), numbered pages, Export CSV, and phone width.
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
    failed: false,
    data: { project: 'web', name: 'web-ci', address: '203.0.113.9', forwardedFor: '10.20.30.7, 203.0.113.9', userAgent: 'curl/8.9.1', signedInWith: 'oidc', old: { name: 'build', yamlPath: 'ci.yml', branch: 'main' }, new: { name: 'build-all', yamlPath: 'ci.yml', extra: true } },
  },
  { id: 501, at: '2026-11-02T08:00:00Z', actor: null, action: 'agent.offline', targetType: 'agent', targetId: '3', failed: false, data: null },
  { id: 500, at: '2026-11-02T07:00:00Z', actor: null, action: 'auth.login_failed', targetType: '', targetId: '', failed: true, data: { reason: 'unknown_user', address: '198.51.100.4' } },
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
      body: JSON.stringify({ items, total: items.length, failed: 1, capped: false, newer: 0, anchor: items[0]?.id ?? 0, page: 1, pageSize: 10, ...over }),
    });
  });

test('a row says what happened and opens to the account, the changes and where it came from', async ({ page }) => {
  await mockAudit(page);
  const user = { id: 9, username: 'dev.tan', displayName: 'Dev Tan', email: 'dev.tan@example.com', disabled: false, roles: [{ role: 'admin', project: null }], createdAt: '2026-01-12T00:00:00Z', lastLoginAt: '2026-11-02T08:30:00Z', lastLoginVia: 'oidc', mfaEnrolledAt: '2026-01-13T00:00:00Z' };
  await page.route(/\/api\/users\?/, (route) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items: [user], nextCursor: null }) }));
  await page.goto('/organization/audit');
  await expect(page.getByText('3 events, 1 failed or refused')).toBeVisible();
  const table = page.getByRole('region', { name: 'Audit events' });
  const row = table.getByRole('row').filter({ hasText: 'web-ci' });
  await expect(row.locator('time')).toContainText(/2026/);
  await expect(row.getByRole('rowheader')).toHaveText('Dev Tandev.tan'); // the display name, the username under it
  await expect(row).toContainText('curl 8.9.1');
  await expect(table.getByRole('row').filter({ hasText: 'agent.offline' }).getByRole('rowheader')).toHaveText('Minzo server'); // an event this build does not know
  await expect(table.getByRole('row').filter({ hasText: 'Failed to sign in: unknown user' }).getByRole('rowheader')).toHaveText('Not signed in');

  const toggle = row.getByRole('button', { name: 'Changed pipeline web-ci Name: build to build-all, and 2 more' });
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await toggle.focus();
  await page.keyboard.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');

  const about = page.getByRole('region', { name: 'About Dev Tan' });
  await expect(about).toContainText('dev.tan@example.com');
  await expect(about).toContainText(', everywhere');
  await expect(about).toContainText('single sign-on');
  const cells = (name) => page.getByRole('region', { name: 'What changed' }).getByRole('row').filter({ has: page.getByRole('rowheader', { name }) }).getByRole('cell');
  await expect(cells('Name')).toHaveText(['build', 'build-all']);
  await expect(cells('Branch')).toHaveText(['main', '(removed)']);
  await expect(cells('Extra')).toHaveText(['(not set)', 'yes']);
  await expect(cells('YAML path')).toHaveCount(0); // unchanged
  await expect(page.getByRole('list', { name: 'Where it came from' }).getByRole('listitem')).toHaveText(['10.20.30.7Reported by the sender', '203.0.113.9Public address', 'Minzo serverReceived the request']);
  await expect(page.getByRole('definition').filter({ hasText: /^web$/ })).toBeVisible();

  // an event without data opens too
  await table.getByRole('button', { name: 'agent.offline agent 3' }).click();
  await expect(page.getByRole('definition').filter({ hasText: /^501$/ })).toBeVisible();
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
});

test('the eye opens the raw JSON in a popup that copies it and closes with the X', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await mockAudit(page);
  await page.goto('/organization/audit');
  await page.getByRole('button', { name: 'View the raw JSON of event 502' }).click();
  const dialog = page.getByRole('dialog', { name: 'Raw JSON, event 502' });
  await expect(dialog).toContainText('"yamlPath": "ci.yml"');
  const icons = dialog.getByRole('button');
  await expect(icons).toHaveCount(3);
  for (const b of await icons.all()) await expect(b).toHaveText(''); // Copy, Maximize and Close are symbols
  await dialog.getByRole('button', { name: 'Copy JSON' }).click();
  expect(JSON.parse(await page.evaluate(() => navigator.clipboard.readText())).id).toBe(502);
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toHaveCount(0);
});

test('the search box sends q to the server and resets to the first page', async ({ page }) => {
  await mockAudit(page);
  await page.goto('/organization/audit');
  const search = page.getByRole('searchbox', { name: 'Search people, actions, addresses' });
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

test('the filters and the quick ranges go to the server as query parameters', async ({ page }) => {
  await page.goto('/organization/audit');
  const asked = (test) => page.waitForRequest((r) => /\/api\/audit\?/.test(r.url()) && test(new URL(r.url()).searchParams));
  const more = page.getByRole('group', { name: 'More filters' });
  await page.getByRole('button', { name: 'More filters' }).click();
  await more.getByLabel('Who').selectOption('admin');
  await more.getByLabel(/^Action/).fill('user.update');
  await more.getByLabel(/^Target type/).fill('user');
  await more.getByLabel('Target id').fill('1');
  await more.getByRole('button', { name: 'Last 24 hours' }).click();
  const sent = asked((q) => q.get('actor') === 'admin');
  await more.getByRole('button', { name: 'Show events' }).click();
  const q = new URL((await sent).url()).searchParams;
  expect([q.get('action'), q.get('targetType'), q.get('targetId')]).toEqual(['user.update', 'user', '1']);
  const since = Date.now() - Date.parse(q.get('since'));
  expect(since).toBeGreaterThan(23 * 3600e3);
  expect(since).toBeLessThan(25 * 3600e3);
  await expect(page.getByRole('button', { name: 'Remove Target type: user' })).toBeVisible(); // a removable chip per active filter
  await expect(page.getByRole('button', { name: 'Remove Date range' })).toBeVisible();

  const cleared = asked((p) => !p.has('actor') && !p.has('since'));
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await cleared;
  await expect(page.getByRole('button', { name: 'Clear filters' })).toHaveCount(0);
});

test('Only changes, Only failed and an address narrow the list', async ({ page }) => {
  await mockAudit(page);
  await page.goto('/organization/audit');
  const asked = (test) => page.waitForRequest((r) => /\/api\/audit\?/.test(r.url()) && test(new URL(r.url()).searchParams));
  const changes = page.getByRole('button', { name: 'Only changes' });
  const failed = page.getByRole('button', { name: 'Only failed and refused' });
  await Promise.all([asked((q) => q.get('only') === 'changes'), changes.click()]);
  await Promise.all([asked((q) => q.get('only') === 'failed'), failed.click()]);
  await expect(changes).toHaveAttribute('aria-pressed', 'false');
  await Promise.all([asked((q) => !q.has('only')), failed.click()]);
  await Promise.all([asked((q) => q.get('address') === '203.0.113.9'), page.getByRole('button', { name: 'Show only 203.0.113.9' }).click()]);
  await expect(page.getByRole('button', { name: 'Remove Address: 203.0.113.9' })).toBeVisible();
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

test('the filters and an open row fit a phone, with 44px targets', async ({ page }) => {
  await mockAudit(page);
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto('/organization/audit');
  const height = async (locator) => (await locator.boundingBox()).height;
  expect(await height(page.getByRole('button', { name: 'Only failed and refused' }))).toBeGreaterThanOrEqual(44);
  expect(await height(page.getByRole('button', { name: 'Export CSV' }))).toBeGreaterThanOrEqual(44);
  await page.getByRole('button', { name: 'More filters' }).click();
  expect(await height(page.getByRole('button', { name: 'Last hour' }))).toBeGreaterThanOrEqual(44);
  await page.keyboard.press('Escape');
  const toggle = page.getByRole('button', { name: /^Changed pipeline/ });
  expect(await height(toggle)).toBeGreaterThanOrEqual(44);
  await toggle.click();
  await expect(page.getByRole('region', { name: 'What changed' })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  // nor does the table: the address and the browser are in the open row instead
  expect(await page.getByRole('region', { name: 'Audit events' }).evaluate((t) => t.scrollWidth - t.clientWidth)).toBeLessThanOrEqual(0);
});
