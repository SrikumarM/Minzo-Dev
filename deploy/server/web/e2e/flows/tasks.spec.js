// SPDX-License-Identifier: Apache-2.0
//
// The Tasks screen under Agents (ADR 0029): the imported plugin tasks only, empty at first; importing
// a bundle zip lists it, deleting one version brings the one before back, deleting every version
// empties the list, the Guide home no longer lists plugin tasks, and a caller without tasks.view
// sees no Tasks item.
import { crc32 } from 'node:zlib';
import { test, expect, as, shot } from '../setup.mjs';

// The manifest of examples/plugins/webhook-notify with a stub script, inlined because only web/ reaches the browser container.
const MANIFEST = `id: 7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11
name: WebhookNotify
version: 1.0.0
friendlyName: Webhook notify
description: Post a JSON message to an incoming-webhook URL held in a generic connection.
category: Utility
minimumAgentVersion: 1.0.0
demands: []
inputs:
  - name: webhook
    type: connection:generic
    label: Webhook connection
    required: true
  - name: message
    type: multiLine
    label: Message text
    required: true
  - name: severity
    type: pickList
    label: Severity
    options:
      info: Info
      warning: Warning
      error: Error
    default: info
outputs:
  - name: statusCode
execution:
  node:
    target: index.js
`;
const SCRIPT = "console.log('webhook-notify');\n";

// zip builds a stored (uncompressed) zip of {name: text}, every file at its root.
function zip(files) {
  const locals = [];
  const centrals = [];
  let offset = 0;
  for (const [name, text] of Object.entries(files)) {
    const data = Buffer.from(text);
    const n = Buffer.from(name);
    const crc = crc32(data);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0x21, 12); // 1980-01-01
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(n.length, 26);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x21, 14);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(data.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(n.length, 28);
    central.writeUInt32LE(offset, 42);
    locals.push(local, n, data);
    centrals.push(central, n);
    offset += 30 + n.length + data.length;
  }
  const dir = Buffer.concat(centrals);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(centrals.length / 2, 8);
  end.writeUInt16LE(centrals.length / 2, 10);
  end.writeUInt32LE(dir.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, dir, end]);
}

const nav = (page) => page.getByRole('navigation', { name: 'Main' });

test.describe('as admin', () => {
  test.use({ storageState: as('admin') });

  test('Tasks sits under Agents, starts empty, and lists a bundle once it is imported', async ({ page }) => {
    await page.goto('/guide');
    await expect(page.getByRole('heading', { level: 1, name: 'Guide', exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: /^Plugin tasks/ })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Import task' })).toHaveCount(0);

    const item = nav(page).getByRole('link', { name: 'Tasks', exact: true });
    await expect(item).toHaveAttribute('href', '/agents/tasks');
    await item.click();
    await expect(page).toHaveURL('/agents/tasks');
    await expect(page.getByRole('heading', { level: 1, name: 'Tasks', exact: true })).toBeVisible();
    await expect(item).toHaveAttribute('aria-current', 'page');
    const header = page.locator('header').filter({ has: page.getByRole('heading', { level: 1, name: 'Tasks' }) });
    await expect(header.getByRole('link', { name: 'Guide', exact: true })).toHaveAttribute('href', '/guide');
    await expect(page.getByText('No task is imported yet. Import a bundle zip with task.yaml at its root.')).toBeVisible();
    await shot(page, 'tasks-empty');

    await page.getByRole('button', { name: 'Import task' }).click();
    const dialog = page.getByRole('dialog', { name: 'Import task' });
    await dialog.locator('input[type=file]').setInputFiles({ name: 'webhook-notify.zip', mimeType: 'application/zip', buffer: zip({ 'task.yaml': MANIFEST, 'index.js': SCRIPT }) });
    await dialog.getByRole('button', { name: 'Import task' }).click();
    await expect(dialog).toHaveCount(0);
    const row = page.getByRole('region', { name: 'Imported tasks' }).getByRole('row').filter({ hasText: 'WebhookNotify@1' });
    await expect(row).toContainText('Webhook notify');
    await expect(row).toContainText('Utility');
    await expect(row).toContainText('1.0.0');

    await page.getByRole('searchbox', { name: 'Search tasks' }).fill('webhook');
    await expect(row).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search tasks' }).fill('no task has this');
    await expect(page.getByText('No task matches this search.')).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search tasks' }).fill('');
    await shot(page, 'tasks');

    // the old address opens the Tasks screen
    await page.goto('/tasks');
    await expect(page).toHaveURL('/agents/tasks');
    await expect(row).toBeVisible();

    // A newer version runs for WebhookNotify@1; deleting only it brings 1.0.0 back.
    await page.getByRole('button', { name: 'Import task' }).click();
    await dialog.locator('input[type=file]').setInputFiles({ name: 'webhook-notify-1.1.0.zip', mimeType: 'application/zip', buffer: zip({ 'task.yaml': MANIFEST.replace('version: 1.0.0', 'version: 1.1.0'), 'index.js': SCRIPT }) });
    await dialog.getByRole('button', { name: 'Import task' }).click();
    await expect(row).toContainText('1.1.0');
    await row.getByRole('button', { name: 'Delete WebhookNotify@1' }).click();
    const del = page.getByRole('dialog', { name: 'Delete WebhookNotify@1?' });
    await expect(del.getByRole('radio', { name: /^Only version 1\.1\.0/ })).toBeChecked();
    await expect(del).toContainText('WebhookNotify@1 then runs version 1.0.0.');
    await shot(page, 'tasks-delete');
    await del.getByRole('button', { name: 'Delete version' }).click();
    await expect(del).toHaveCount(0);
    await expect(row.getByRole('cell', { name: '1.0.0', exact: true })).toBeVisible();

    // Every version: the list is empty again.
    await row.getByRole('button', { name: 'Delete WebhookNotify@1' }).click();
    await expect(del).toContainText('WebhookNotify@1 is then gone');
    await del.getByRole('radio', { name: /^Every version of WebhookNotify/ }).check();
    await del.getByRole('button', { name: 'Delete every version' }).click();
    await expect(del).toHaveCount(0);
    await expect(page.getByText('No task is imported yet. Import a bundle zip with task.yaml at its root.')).toBeVisible();
  });
});

test.describe('as a project viewer', () => {
  test.use({ storageState: as('viewer') });

  test('without tasks.view there is no Tasks item', async ({ page }) => {
    await page.goto('/p/web');
    await expect(nav(page).getByRole('link', { name: 'Pipelines', exact: true })).toBeVisible();
    await expect(nav(page).getByRole('link', { name: 'Tasks', exact: true })).toHaveCount(0);
  });
});
