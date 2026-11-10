// SPDX-License-Identifier: Apache-2.0
//
// Database backups (ADR 0047, ADR 0049): Administration > Database backups, tabs Overview, Jobs and
// Destinations. The Overview lists the table sizes and each job's last and next backup. A destination
// is added (the artifact bucket is refused) and tested against the harness store, and a local one
// (ADR 0050) against a folder of the harness; a job is added
// (a bad cron and key are refused) and run now, which leaves a row in its history. The harness has
// no pg_dump, so that row fails with pg_dump's error, which is what the page must show. The restore
// dialog is driven on the harness's seeded backup, whose object is missing: its button waits for
// the key file and the typed database name, and the server refuses before touching anything.
import { test, expect, as } from '../setup.mjs';

const suffix = Math.random().toString(36).slice(2, 8);
const nav = (page) => page.getByRole('navigation');

test.describe.configure({ mode: 'serial' });

test.describe('as admin', () => {
  test.use({ storageState: as('admin'), allowCalls: ['400 /api/backups/'] });

  test('one sidebar item opens the Overview, with the table sizes and the jobs', async ({ page }) => {
    await page.goto('/p/web');
    await nav(page).getByRole('link', { name: 'Database backups', exact: true }).click();
    await expect(page).toHaveURL(/\/admin\/backups$/);
    await expect(page.getByRole('heading', { level: 1, name: 'Database backups' })).toBeVisible();
    const tabs = page.getByRole('navigation', { name: 'Database backups' });
    await expect(tabs.getByRole('link', { name: 'Overview' })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByText('PostgreSQL', { exact: true })).toBeVisible();
    const sizes = page.getByRole('region', { name: 'Table sizes' });
    await expect(sizes.getByRole('row').filter({ hasText: 'notification_channels' })).toBeVisible();
    await expect(sizes.getByRole('row').filter({ hasText: /^All \d+ tables/ })).toBeVisible();
    await expect(page.getByRole('region', { name: 'Last and next backups' }).getByRole('row').filter({ hasText: 'seeded-nightly' })).toBeVisible();
    // The old addresses are the tabs.
    await tabs.getByRole('link', { name: 'Jobs' }).click();
    await expect(page).toHaveURL(/\/admin\/backups\/jobs$/);
    await expect(nav(page).getByRole('link', { name: 'Database backups', exact: true })).toHaveAttribute('aria-current', 'page');
  });

  test('add and test a destination; the artifact bucket is refused', async ({ page }) => {
    await page.goto('/admin/backups/destinations');
    await expect(page.getByRole('heading', { level: 1, name: 'Database backups' })).toBeVisible();
    await expect(page.getByRole('navigation', { name: 'Database backups' }).getByRole('link', { name: 'Destinations' })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('row').filter({ hasText: 'ci-backups' }).first()).toBeVisible();

    await page.getByRole('button', { name: 'Add destination' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'Add destination' });
    await dialog.getByLabel('Name', { exact: true }).fill(`e2e-${suffix}`);
    await dialog.getByLabel(/^Bucket/).fill('ci-artifacts');
    await dialog.getByRole('button', { name: 'Add destination' }).click();
    await expect(dialog.getByText(/is the artifact bucket/)).toBeVisible();
    await dialog.getByLabel(/^Bucket/).fill('ci-backups');
    await dialog.getByLabel(/^Prefix/).fill(`e2e/${suffix}`);
    await dialog.getByRole('button', { name: 'Add destination' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Destination added' })).toBeVisible();

    const row = page.getByRole('row').filter({ hasText: `e2e-${suffix}` });
    await row.getByRole('button', { name: `More actions for e2e-${suffix}` }).click();
    await page.getByRole('menuitem', { name: 'Test' }).click();
    await expect(page.getByRole('status').filter({ hasText: `e2e-${suffix} is reachable` })).toBeVisible();
  });

  test('a local destination shows only its folder, refuses a path out of CI_BACKUP_DIR and passes the test', async ({ page }) => {
    await page.goto('/admin/backups/destinations');
    await page.getByRole('button', { name: 'Add destination' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'Add destination' });
    await dialog.getByLabel('Name', { exact: true }).fill(`e2e-local-${suffix}`);
    await dialog.getByLabel('Type').selectOption({ label: 'Local folder' });
    await expect(dialog.getByLabel(/^Bucket/)).toHaveCount(0);
    await expect(dialog.getByText(/does not survive losing that host/)).toBeVisible();
    await dialog.getByLabel(/^Folder/).fill('../etc');
    await dialog.getByRole('button', { name: 'Add destination' }).click();
    await expect(dialog.getByText(/path must/i)).toBeVisible();
    await dialog.getByLabel(/^Folder/).fill(`e2e/${suffix}`);
    await dialog.getByRole('button', { name: 'Add destination' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Destination added' })).toBeVisible();

    const row = page.getByRole('row').filter({ hasText: `e2e-local-${suffix}` });
    await expect(row.getByRole('cell', { name: 'Local folder' })).toBeVisible();
    await row.getByRole('button', { name: `More actions for e2e-local-${suffix}` }).click();
    await page.getByRole('menuitem', { name: 'Test' }).click();
    await expect(page.getByRole('status').filter({ hasText: `e2e-local-${suffix} is reachable` })).toBeVisible();
    // Switching back to S3 shows the bucket fields again.
    await row.getByRole('button', { name: `More actions for e2e-local-${suffix}` }).click();
    await page.getByRole('menuitem', { name: 'Edit' }).click();
    const edit = page.getByRole('dialog', { name: `Edit e2e-local-${suffix}` });
    await edit.getByLabel('Type').selectOption({ label: 'S3 bucket' });
    await expect(edit.getByLabel(/^Bucket/)).toBeVisible();
    await expect(edit.getByLabel(/^Folder/)).toHaveCount(0);
  });

  test('add a job, run it now, and see the run in its history', async ({ page }) => {
    await page.goto('/admin/backups/jobs');
    await expect(page.getByRole('heading', { level: 1, name: 'Database backups' })).toBeVisible();
    await expect(page.getByRole('columnheader', { name: 'Schedule (UTC)' })).toBeVisible();

    await page.getByRole('button', { name: 'Add backup job' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'Add backup job' });
    await dialog.getByLabel('Name', { exact: true }).fill(`e2e-job-${suffix}`);
    await dialog.getByLabel(/^Destination/).selectOption({ label: `e2e-${suffix} (ci-backups)` });
    await dialog.getByLabel(/^Schedule/).fill('0 3 * *');
    await dialog.getByLabel(/^Public key/).fill('not a key');
    await dialog.getByRole('button', { name: 'Add backup job' }).click();
    await expect(dialog.getByText(/cron needs five fields/)).toBeVisible();
    await dialog.getByLabel(/^Schedule/).fill('0 3 * * *');
    await dialog.getByRole('button', { name: 'Add backup job' }).click();
    await expect(dialog.getByText(/the public key must be/)).toBeVisible();
    await dialog.getByLabel(/^Public key/).fill('agenthall-backup-public:' + Buffer.alloc(32, 9).toString('base64'));
    await dialog.getByRole('button', { name: 'Add backup job' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Backup job added' })).toBeVisible();

    const row = page.getByRole('row').filter({ hasText: `e2e-job-${suffix}` });
    await expect(row.getByText('Never run')).toBeVisible();
    await row.getByRole('button', { name: `More actions for e2e-job-${suffix}` }).click();
    await page.getByRole('menuitem', { name: 'Run now' }).click();
    await expect(page.getByRole('status').filter({ hasText: `Backup of e2e-job-${suffix} queued` })).toBeVisible();

    await row.getByRole('button', { name: `e2e-job-${suffix}`, exact: true }).click();
    const history = page.getByRole('dialog', { name: `e2e-job-${suffix} history` });
    const run = history.getByRole('row').nth(1);
    // no pg_dump in the harness: the run ends failed, with pg_dump named in its error
    await expect(run.getByText('Failed')).toBeVisible({ timeout: 60_000 });
    await expect(run.getByText(/pg_dump/)).toBeVisible();
    await expect(run.getByRole('button', { name: 'Restore' })).toHaveCount(0);
  });

  test('the restore dialog waits for the key and the database name, and the server checks the backup first', async ({ page }) => {
    await page.goto('/admin/backups/jobs');
    await page.getByRole('button', { name: 'seeded-nightly', exact: true }).click();
    const history = page.getByRole('dialog', { name: 'seeded-nightly history' });
    await history.getByRole('button', { name: 'Restore' }).click();
    const dialog = page.getByRole('dialog', { name: 'Restore this backup?' });
    await expect(dialog.getByText('Every table of the database is replaced')).toBeVisible();
    const go = dialog.getByRole('button', { name: 'Restore database' });
    await expect(go).toBeDisabled();
    await dialog.getByLabel(/^Private key file/).setInputFiles({ name: 'k.key', mimeType: 'text/plain', buffer: Buffer.from('agenthall-backup-private:' + Buffer.alloc(32, 7).toString('base64')) });
    await expect(go).toBeDisabled();
    await dialog.getByLabel(/^Type .+ to confirm$/).fill('wrong');
    await expect(go).toBeDisabled();
    const name = (await dialog.getByText(/^Type .+ to confirm$/).textContent()).replace(/^Type (.+) to confirm$/, '$1');
    await dialog.getByLabel(/^Type .+ to confirm$/).fill(name);
    await go.click();
    // the seeded backup's object is not in the bucket: refused, nothing restored
    await expect(dialog.getByText(/not found/i)).toBeVisible();
    await expect(page.getByText('The database is being restored')).toHaveCount(0);
  });
});

test.describe('without backups.view', () => {
  test.use({ storageState: as('dev.a') });

  test('the backup screens are not in the sidebar', async ({ page }) => {
    await page.goto('/p/web');
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: 'Database backups' })).toHaveCount(0);
  });
});
