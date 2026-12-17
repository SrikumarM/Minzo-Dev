// SPDX-License-Identifier: Apache-2.0
//
// My account popup > Preferences (ADR 0045): the choices are saved on the server and applied at once and
// after a reload; the top bar's moon or sun changes the theme alone; the animation choice brings the running spinner back when the system asks for
// reduced motion; the landing page and default project decide where sign-in lands; times follow
// the organization's zone and style. Every test puts the admin's preferences back to the defaults, since
// the admin is shared with the other flows.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  return playwright.request.newContext({
    baseURL: 'http://localhost:8080',
    extraHTTPHeaders: { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` },
  });
};
const put = async (playwright, prefs) => {
  const admin = await asAdmin(playwright);
  const res = await admin.put('/api/me/preferences', { data: prefs });
  expect(res.ok(), `PUT preferences: ${res.status()} ${await res.text()}`).toBe(true);
};
test.afterEach(async ({ playwright }) => put(playwright, {}));

const running = () => ({
  dispatchId: 7, runId: 47, buildNumber: '20261102.7', pipeline: 'deploy-ok', project: 'web', job: 'Compile', instance: '', hook: 'job',
  status: 'running', result: null, queuedAt: '2026-10-23T14:05:09Z', claimedAt: '2026-10-23T14:05:10Z',
  startedAt: new Date(Date.now() - 5000).toISOString(), finishedAt: null, agentId: 1, agent: 'spare-01',
});

async function openJobs(page) {
  await page.route('**/api/agents/*/jobs*', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items: [running()], nextCursor: null }) }),
  );
  await page.goto('/agents');
  await page.getByRole('row').filter({ hasText: 'spare-01' }).getByRole('button', { name: 'spare-01', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'spare-01' });
  await dialog.getByRole('button', { name: 'Jobs', exact: true }).click();
  return dialog.getByRole('region', { name: 'Jobs' });
}
const animation = (el) => el.evaluate((x) => getComputedStyle(x).animationName);

// My account is a popup (rebrand), opened from the account menu at the top-right; openPrefs also
// switches it to the Preferences tab.
async function openAccount(page) {
  await page.goto('/');
  await page.getByRole('button', { name: /^Account menu/ }).click();
  await page.getByRole('button', { name: 'My account' }).click();
  await expect(page.getByRole('dialog', { name: 'My account' })).toBeVisible();
}
async function openPrefs(page) {
  await openAccount(page);
  await page.getByRole('group', { name: 'Account views' }).getByRole('button', { name: 'Preferences' }).click();
}

test('the Preferences tab saves, applies the theme and survives a reload', async ({ page }) => {
  await openPrefs(page);
  const form = page.getByRole('form', { name: 'Preferences' });
  await expect(form.getByRole('button', { name: 'Save preferences' })).toBeDisabled();
  await form.getByLabel('Theme').selectOption('dark');
  await form.getByLabel('Rows per page in lists').selectOption('50');
  await form.getByRole('button', { name: 'Save preferences' }).click();
  await expect(page.getByText('Preferences saved')).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.reload();
  // The choice is saved on the server, so it holds after a reload closes the popup.
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  // Reopening the popup lands on the Account tab (its default), where the API tokens show.
  await openAccount(page);
  await expect(page.getByRole('heading', { name: 'API tokens' })).toBeVisible();
  await page.getByRole('group', { name: 'Account views' }).getByRole('button', { name: 'Preferences' }).click();
  await expect(page.getByLabel('Theme')).toHaveValue('dark');
});

test('the moon in the top bar, between the Guide and the account, saves the theme and keeps the other choices', async ({ page, playwright }) => {
  await put(playwright, { theme: 'light', pageSize: 50 });
  await page.goto('/');
  const bar = page.getByRole('banner').filter({ has: page.getByRole('link', { name: 'Guide' }) });
  await expect(bar.getByRole('button', { name: 'Switch to dark mode' })).toBeVisible();
  const names = await bar.locator('a:visible, button:visible').evaluateAll((all) => all.map((x) => x.getAttribute('aria-label')));
  expect(names.slice(-3)).toEqual(['Guide', 'Switch to dark mode', expect.stringMatching(/^Account menu/)]);
  const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().endsWith('/api/me/preferences'));
  await bar.getByRole('button', { name: 'Switch to dark mode' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  expect((await (await saved).json()).overrides).toMatchObject({ theme: 'dark', pageSize: 50 });
  await shot(page, 'theme-switch');
  await page.reload();
  await bar.getByRole('button', { name: 'Switch to light mode' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await expect(bar.getByRole('button', { name: 'Switch to dark mode' })).toBeVisible();
});

test('a personal destination is added with its events, test-sent and deleted', async ({ page }) => {
  await openAccount(page);
  await page.getByRole('group', { name: 'Account views' }).getByRole('button', { name: 'Notifications' }).click();
  const section = page.getByRole('region', { name: 'Notifications for runs I queued' });
  await section.getByRole('button', { name: 'Add destination' }).click();
  const dialog = page.getByRole('dialog', { name: 'New destination' });
  await dialog.getByLabel('Name', { exact: true }).fill('e2e-me');
  await dialog.getByLabel('Recipients').fill('admin@example.com');
  await expect(dialog.getByRole('checkbox', { name: 'A run I queued failed' })).toBeChecked();
  await dialog.getByRole('checkbox', { name: 'A run I queued is waiting for approval' }).check();
  await dialog.getByRole('button', { name: 'Add destination' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Destination e2e-me added' })).toBeVisible();
  const row = section.getByRole('row').filter({ hasText: 'e2e-me' });
  await expect(row).toContainText('A run I queued failed, A run I queued is waiting for approval');
  // The harness has no mail server: the test send answers with where to configure it.
  await row.getByRole('button', { name: 'Send a test message to e2e-me' }).click();
  await expect(row.getByRole('status')).toContainText('Organization preferences');
  await row.getByRole('button', { name: 'More actions for e2e-me' }).click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  await page.getByRole('dialog', { name: 'Delete destination e2e-me?' }).getByRole('button', { name: 'Delete destination' }).click();
  await expect(section.getByRole('row').filter({ hasText: 'e2e-me' })).toHaveCount(0);
});

test('the dots of the running icon move whatever the animation preference and the system ask', async ({ page, playwright }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  let table = await openJobs(page);
  let lamp = table.locator('svg[data-lamp="running"]').first();
  await expect(lamp).toBeVisible();
  expect(await animation(lamp.locator('.lamp-spin'))).toBe('lamp-chase');

  await put(playwright, { motion: 'full' });
  await page.reload();
  table = await openJobs(page);
  lamp = table.locator('svg[data-lamp="running"]').first();
  await expect(page.locator('html')).toHaveAttribute('data-motion', 'full');
  expect(await animation(lamp.locator('.lamp-spin'))).toBe('lamp-chase');

  await put(playwright, { motion: 'reduce' });
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.reload();
  table = await openJobs(page);
  lamp = table.locator('svg[data-lamp="running"]').first();
  expect(await animation(lamp.locator('.lamp-spin'))).toBe('lamp-chase');
});

// The organization sets the zone and the formats, and locks them for everyone until it says otherwise.
test('times follow the zone, style and clock of the organization', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const org = await (await admin.get('/api/org/settings')).json();
  const save = async (defaults) => {
    const res = await admin.put('/api/org/settings', { data: { defaults, locks: org.locks } });
    expect(res.ok(), `PUT org settings: ${res.status()} ${await res.text()}`).toBe(true);
  };
  await save({ ...org.defaults, timeZone: 'Asia/Jakarta', timestamps: 'absolute', dateFormat: 'iso', timeFormat: '12h' });
  try {
    const table = await openJobs(page);
    // queued at 14:05:09 UTC is 21:05:09 in Jakarta
    await expect(table.locator('time[datetime="2026-10-23T14:05:09Z"]').first()).toHaveText('2026-10-23 9:05:09 pm');
  } finally {
    await save(org.defaults);
  }
});

test('sign-in lands on the chosen page of the default project', async ({ page, playwright }) => {
  await put(playwright, { landingPage: 'pipelines', defaultProject: 'web' });
  await page.goto('/');
  await expect(page).toHaveURL(/\/p\/web\/pipelines$/);
});
