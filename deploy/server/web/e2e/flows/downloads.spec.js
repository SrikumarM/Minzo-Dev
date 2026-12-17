// SPDX-License-Identifier: Apache-2.0
//
// The Downloads page (ADR 0041): reached from the Agents group of the sidebar, it lists the agent
// packages the server holds and shows the install commands with the server's address. The harness
// has no agents folder, so the real list is empty; the table is checked on a stubbed listing, and
// the server's own listing and allowlist are covered by the Go tests.
import { test, expect, as, login, shot } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['422 /api/agent-versions/'] });

const SHA = 'a'.repeat(64);
const LISTING = {
  serverUrl: 'https://ci.example.test',
  items: [
    { name: 'minzo-client-linux-amd64', os: 'linux', arch: 'amd64', version: '1.4.2', size: 12582912, sha256: SHA },
    { name: 'install-agent.ps1', os: 'windows', size: 4096, sha256: 'b'.repeat(64) },
  ],
};

test('the sidebar item opens the page; an empty server shows the empty state and hides Quick install', async ({ page }) => {
  await page.goto('/p/web');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Agent binaries' }).click();
  await expect(page).toHaveURL(/\/agents\/binaries$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Agent binaries' })).toBeVisible();
  await expect(page.getByText('The server has no agent packages.')).toBeVisible();
  // The harness has no agents folder, so there is no binary to install: the Quick install tab is hidden.
  await expect(page.getByRole('navigation', { name: 'Agent binaries' }).getByRole('link', { name: 'Quick install' })).toHaveCount(0);
});

test('a package row shows platform, version, size, SHA-256 with Copy, and a Download link, and Quick install shows its commands', async ({ page }) => {
  await page.route(/\/api\/agent-packages$/, (route) => route.fulfill({ json: LISTING }));
  await page.goto('/agents/binaries');
  const row = page.getByRole('row', { name: /minzo-client/ });
  await expect(row).toContainText('Linux x64');
  await expect(row).toContainText('1.4.2');
  await expect(row).toContainText('12 MiB');
  await expect(row).toContainText(SHA.slice(0, 12));
  await expect(row.getByRole('link', { name: 'Download minzo-client', exact: true })).toHaveAttribute('href', '/download/minzo-client');
  await expect(page.getByRole('region', { name: 'Agent packages' }).getByRole('columnheader')).toHaveText(['Package', 'Platform', 'Version', 'Size', 'SHA-256', 'Download link', 'Download']);
  for (const [column, name] of [[4, 'Copy SHA-256 of minzo-client'], [5, 'Copy download link of minzo-client']]) {
    await row.getByRole('button', { name }).click();
    await expect(row.getByRole('cell').nth(column).getByRole('status')).toHaveText('Copied');
  }
  await shot(page, 'agent-binaries');
  // The install scripts are fetched by the Quick install commands, so the table lists binaries only.
  await expect(page.getByRole('row', { name: /install-agent\.ps1/ })).toHaveCount(0);

  // The listing holds a binary, so the Quick install tab shows; its commands carry the configured
  // server address only: the script asks for the pool and the token.
  await page.getByRole('navigation', { name: 'Agent binaries' }).getByRole('link', { name: 'Quick install' }).click();
  await expect(page).toHaveURL(/\/agents\/binaries\/install$/);
  const base = 'https://ci.example.test';
  const linux = page.getByLabel('Linux (run as root) install commands', { exact: true });
  await expect(linux).toContainText(`${base}/download/install-agent.sh`);
  await expect(page.getByLabel('Windows (elevated PowerShell) install commands', { exact: true })).toContainText(`install-agent.ps1 -Url ${base}`);
  await expect(page.getByRole('link', { name: 'Tokens', exact: true }).last()).toHaveAttribute('href', '/agents/tokens');
  await page.getByRole('button', { name: 'Copy Linux (run as root) install commands' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Copied' })).toBeVisible();
});

test('the Versions tab lists the highest version first, whatever was uploaded last', async ({ page }) => {
  const version = (v, createdAt) => ({ version: v, createdAt, files: [], running: 0, updating: 0, failed: 0, default: false });
  const items = [version('1.0.4', '2026-12-16T10:04:00Z'), version('1.0.10', '2026-12-16T10:02:00Z'), version('1.0.5', '2026-12-16T10:00:00Z')];
  await page.route('**/api/agent-versions', (route) => route.fulfill({ json: { items } }));
  await page.goto('/agents/binaries/versions');
  const rows = page.getByRole('region', { name: 'Agent versions' }).locator('tbody tr');
  await expect(rows.locator('td:first-child')).toHaveText(['1.0.10', '1.0.5', '1.0.4']);
});

// The Versions tab (ADR 0058): a real upload against the harness server, which has an object
// store, so the whole path is exercised -- the browser's own name check, the stored file, the row
// with its fleet counts, and the delete.
test('the Versions tab uploads an agent file, lists it and deletes it', async ({ page }) => {
  await page.goto('/agents/binaries');
  await page.getByRole('navigation', { name: 'Agent binaries' }).getByRole('link', { name: 'Versions' }).click();
  await expect(page).toHaveURL(/\/agents\/binaries\/versions$/);
  await expect(page.getByText('No agent version has been uploaded.')).toBeVisible();

  await page.getByRole('button', { name: 'Upload version' }).click();
  const dialog = page.getByRole('dialog');
  // A name that is not one of the five is refused in the browser, so nothing is sent.
  await dialog.locator('input[type=file]').setInputFiles({ name: 'minzo-server', mimeType: 'application/octet-stream', buffer: Buffer.from('nope') });
  await expect(dialog).toContainText('is not one of');
  await expect(dialog.getByRole('button', { name: 'Upload' })).toBeDisabled();

  // A real Linux binary name with an ELF header goes through.
  const elf = Buffer.concat([Buffer.from([0x7f]), Buffer.from('ELF'), Buffer.from('e2e binary')]);
  await dialog.locator('input[type=file]').setInputFiles({ name: 'minzo-client-linux-amd64-9.9.0', mimeType: 'application/octet-stream', buffer: elf });
  await expect(dialog.getByRole('row', { name: /minzo-client-linux-amd64-9\.9\.0/ })).toContainText('9.9.0');
  await dialog.getByRole('button', { name: 'Upload' }).click();

  // The dialog closes at once and the card in the corner follows the file.
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('region', { name: 'Uploads' }).getByRole('status')).toHaveText('Version 9.9.0 uploaded');

  const row = page.getByRole('row', { name: /9\.9\.0/ });
  await expect(row).toContainText('minzo-client Linux x64');
  await expect(row).toContainText('0 running');
  await expect(row.locator('time')).toBeVisible(); // when it was uploaded
  // It is served under its versioned name, streamed from the bucket rather than redirected.
  const got = await page.request.get('/download/minzo-client-linux-amd64-9.9.0', { maxRedirects: 0 });
  expect(got.status()).toBe(200);
  expect(Buffer.from(await got.body()).equals(elf)).toBe(true);

  // The Packages tab links the short address, and the browser saves the file under that name.
  await page.getByRole('navigation', { name: 'Agent binaries' }).getByRole('link', { name: 'Packages' }).click();
  const saving = page.waitForEvent('download');
  await page.getByRole('link', { name: 'Download minzo-client', exact: true }).click();
  const saved = await saving;
  expect(new URL(saved.url()).pathname).toBe('/download/minzo-client');
  expect(saved.suggestedFilename()).toBe('minzo-client');
  await page.getByRole('navigation', { name: 'Agent binaries' }).getByRole('link', { name: 'Versions' }).click();

  // The 409 on a re-upload is not driven here: the refused request logs a console error, which
  // this harness treats as a failure. It is covered by TestUploadAgentVersion.

  await row.getByRole('button', { name: 'Delete minzo-client of version 9.9.0' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete file' }).click();
  await expect(page.getByText('No agent version has been uploaded.')).toBeVisible();
});

test('the upload card goes on over a page change, one file after another, and keeps a refused file until Close', async ({ page }) => {
  const answers = [];
  await page.route('**/api/agent-versions/*', (route) => new Promise((done) => answers.push((r) => done(route.fulfill(r)))));
  await page.goto('/agents/binaries/versions');
  await page.getByRole('button', { name: 'Upload version' }).click();
  const dialog = page.getByRole('dialog');
  const elf = Buffer.concat([Buffer.from([0x7f]), Buffer.from('ELF'), Buffer.alloc(4096)]);
  const file = (suffix) => ({ name: 'minzo-client-linux-amd64-9.9.1' + suffix, mimeType: 'application/octet-stream', buffer: elf });
  await dialog.locator('input[type=file]').setInputFiles([file(''), file('.tar.gz')]);
  await dialog.getByRole('button', { name: 'Upload 2 files' }).click();

  const card = page.getByRole('region', { name: 'Uploads' });
  await expect(card.getByRole('status')).toHaveText('Uploading version 9.9.1');
  const rows = card.getByRole('listitem');
  await expect(rows.nth(1)).toContainText('Waiting');
  await expect(card.getByRole('button', { name: 'Close uploads' })).toHaveCount(0);
  await expect.poll(() => answers.length).toBe(1);

  // Another page: the card stays, and the second file starts when the first has its answer.
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Pipelines', exact: true }).click();
  await expect(page).toHaveURL(/\/pipelines$/);
  await expect(card).toBeVisible();
  answers[0]({ status: 422, json: { error: { code: 'invalid', message: 'the file is not a Linux program' } } });
  await expect(rows.nth(0)).toContainText('Refused');
  await expect(rows.nth(0).getByRole('alert')).toHaveText('The file is not a Linux program.');
  await expect.poll(() => answers.length).toBe(2);
  answers[1]({ status: 201, json: {} });
  await expect(card.getByRole('status')).toHaveText('1 of 2 files uploaded');
  await expect(rows.nth(1)).toContainText('Uploaded');
  await card.getByRole('button', { name: 'Close uploads' }).click();
  await expect(card).toHaveCount(0);
});

test('signing out breaks an upload off', async ({ browser }) => {
  // its own session, since signing out ends it
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await page.goto('/login');
  await login(page, 'admin');
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible();
  await page.route('**/api/agent-versions/*', () => {}); // never answered
  await page.goto('/agents/binaries/versions');
  await page.getByRole('button', { name: 'Upload version' }).click();
  await page.getByRole('dialog').locator('input[type=file]').setInputFiles({ name: 'minzo-client-linux-amd64-9.9.2', mimeType: 'application/octet-stream', buffer: Buffer.concat([Buffer.from([0x7f]), Buffer.from('ELF')]) });
  await page.getByRole('dialog').getByRole('button', { name: 'Upload' }).click();
  await expect(page.getByRole('region', { name: 'Uploads' })).toBeVisible();
  const failed = page.waitForEvent('requestfailed', (r) => r.url().includes('/api/agent-versions/'));
  await page.getByRole('button', { name: /^Account menu/ }).click();
  await page.getByRole('button', { name: 'Sign out' }).click();
  await failed;
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible();
  await login(page, 'admin');
  await expect(page.getByRole('navigation', { name: 'Main' })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Uploads' })).toHaveCount(0);
  await context.close();
});
