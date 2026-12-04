// SPDX-License-Identifier: Apache-2.0
//
// The Downloads page (ADR 0041): reached from the Agents group of the sidebar, it lists the agent
// packages the server holds and shows the install commands with the server's address. The harness
// has no agents folder, so the real list is empty; the table is checked on a stubbed listing, and
// the server's own listing and allowlist are covered by the Go tests.
import { test, expect, as } from '../setup.mjs';

test.use({ storageState: as('admin') });

const SHA = 'a'.repeat(64);
const LISTING = {
  serverUrl: 'https://ci.example.test',
  items: [
    { name: 'minzo-client-linux-amd64', os: 'linux', arch: 'amd64', version: '1.4.2', size: 12582912, sha256: SHA },
    { name: 'install-agent.ps1', os: 'windows', size: 4096, sha256: 'b'.repeat(64) },
  ],
};

test('the sidebar item opens the page, which shows an empty state and the install commands', async ({ page }) => {
  await page.goto('/p/web');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Agent binaries' }).click();
  await expect(page).toHaveURL(/\/agents\/binaries$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Agent binaries' })).toBeVisible();
  await expect(page.getByText('The server has no agent packages.')).toBeVisible();

  // The commands live on the Quick install tab, carrying the server's configured address, else this
  // page's origin, and a token placeholder.
  await page.getByRole('navigation', { name: 'Agent binaries' }).getByRole('link', { name: 'Quick install' }).click();
  await expect(page).toHaveURL(/\/agents\/binaries\/install$/);
  const listing = await (await page.request.get('/api/agent-packages')).json();
  const base = listing.serverUrl || new URL(page.url()).origin;
  const linux = page.getByLabel('Linux (run as root) install commands', { exact: true });
  await expect(linux).toContainText(`${base}/download/install-agent.sh`);
  await expect(linux).toContainText('<TOKEN>');
  await expect(page.getByLabel('Windows (elevated PowerShell) install commands', { exact: true })).toContainText(`-Url ${base} -Token <TOKEN>`);
  await expect(page.getByRole('link', { name: 'Tokens', exact: true }).last()).toHaveAttribute('href', '/agents/tokens');
  await page.getByRole('button', { name: 'Copy Linux (run as root) install commands' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Copied' })).toBeVisible();
});

test('a package row shows platform, version, size, SHA-256 with Copy, and a Download link', async ({ page }) => {
  await page.route(/\/api\/agent-packages$/, (route) => route.fulfill({ json: LISTING }));
  await page.goto('/agents/binaries');
  const row = page.getByRole('row', { name: /minzo-client-linux-amd64/ });
  await expect(row).toContainText('Linux x64');
  await expect(row).toContainText('1.4.2');
  await expect(row).toContainText('12 MiB');
  await expect(row).toContainText(SHA.slice(0, 12));
  await expect(row.getByRole('link', { name: 'Download minzo-client-linux-amd64' })).toHaveAttribute('href', '/download/minzo-client-linux-amd64');
  await row.getByRole('button', { name: 'Copy SHA-256 of minzo-client-linux-amd64' }).click();
  await expect(row.getByRole('status')).toHaveText('Copied');
  // The install scripts are fetched by the Quick install commands, so the table lists binaries only.
  await expect(page.getByRole('row', { name: /install-agent\.ps1/ })).toHaveCount(0);
  // The commands on the Quick install tab use the configured server address from the same listing.
  await page.goto('/agents/binaries/install');
  await expect(page.getByLabel('Linux (run as root) install commands', { exact: true })).toContainText('https://ci.example.test/download/install-agent.sh');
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

  const row = page.getByRole('row', { name: /9\.9\.0/ });
  await expect(row).toContainText('minzo-client-linux-amd64');
  await expect(row).toContainText('0 running');
  // It is served under its versioned name, streamed from the bucket rather than redirected.
  const got = await page.request.get('/download/minzo-client-linux-amd64-9.9.0', { maxRedirects: 0 });
  expect(got.status()).toBe(200);
  expect(Buffer.from(await got.body()).equals(elf)).toBe(true);

  // The 409 on a re-upload is not driven here: the refused request logs a console error, which
  // this harness treats as a failure. It is covered by TestUploadAgentVersion.

  await row.getByRole('button', { name: 'Delete minzo-client-linux-amd64 of version 9.9.0' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete file' }).click();
  await expect(page.getByText('No agent version has been uploaded.')).toBeVisible();
});
