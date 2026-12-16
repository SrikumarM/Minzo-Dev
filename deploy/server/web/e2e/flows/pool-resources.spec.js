// SPDX-License-Identifier: Apache-2.0
//
// Pool resources (ADR 0067): Add pool on an environment's Resources tab makes a pool a resource, its
// row shows the resource type Pool and the pool's agent counts, the picker then leaves that pool out, the
// agents dialog shows the tags each agent registered with and edits none, and Remove takes the pool resource away. Without
// environments.pools.add there is no Add pool. The flow makes its own environment, pool and registered (never
// connected, so offline) agent, and deletes them at the end, so later flows see the seed.
import { test, expect, as, seed, pickOption, shot } from '../setup.mjs';

test.describe.configure({ mode: 'serial' });
test.use({ storageState: as('admin'), allowCalls: ['409 /api/environments/'] }); // a pool someone else added meanwhile

const suffix = Math.random().toString(36).slice(2, 8);
const env = `pools-${suffix}`;
const pool = `e2e-pr-${suffix}`;
const agent = `pr-${suffix}`;
let made; // {envId, poolId, agentId}

// asAdmin is an API client signed in as admin, with the session the harness made for it.
const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

test.beforeAll(async ({ playwright }) => {
  const admin = await asAdmin(playwright);
  const post = async (path, data) => {
    const res = await admin.post(path, { data });
    expect(res.ok(), `POST ${path}: ${res.status()} ${await res.text()}`).toBe(true);
    return res.json();
  };
  const { id: envId } = await post('/api/environments', { project: 'web', name: env });
  const { id: poolId } = await post('/api/pools', { name: pool });
  const expiresAt = new Date(Date.now() + 86400_000).toISOString();
  const { token } = await post('/api/regtokens', { name: `e2e-pr-token-${suffix}`, allowedPools: [pool], expiresAt });
  const { agentId } = await post('/api/agent/v1/register', { token, name: agent, pool, tags: ['blue', 'eu'], os: 'linux', arch: 'x64' });
  made = { envId, poolId, agentId };
  await admin.dispose();
});

test.afterAll(async ({ playwright }) => {
  const admin = await asAdmin(playwright);
  if (made) {
    await admin.delete(`/api/environments/${made.envId}`);
    await admin.delete(`/api/agents/${made.agentId}`);
    await admin.delete(`/api/pools/${made.poolId}`);
  }
  await admin.dispose();
});

// without takes perms out of the session admin's effective grants, everywhere, as if a role lacked them.
const without = (page, ...perms) =>
  page.route('**/api/me', async (route) => {
    const res = await route.fetch();
    const me = await res.json();
    for (const m of [me.effective.global, ...Object.values(me.effective.projects ?? {})]) for (const p of perms) delete m[p];
    await route.fulfill({ response: res, json: me });
  });

// A pool row's first cell holds the button that opens its agents.
const poolRow = (page) => page.getByRole('row').filter({ has: page.getByRole('button', { name: `Agents of pool ${pool}` }) });
const toast = (page, text) => expect(page.getByRole('status').filter({ hasText: text })).toBeVisible();
const resources = async (page) => {
  await page.goto(`/p/web/environments/${made.envId}`);
  await page.getByRole('button', { name: 'Resources' }).click();
};

test('Add pool adds the pool, its row counts the agents, and the picker leaves it out', async ({ page }) => {
  await resources(page);
  await expect(page.getByText(/^No resources\./)).toBeVisible();
  await page.getByRole('button', { name: 'Add pool' }).click();
  let dialog = page.getByRole('dialog', { name: 'Add pool' });
  await expect(dialog).toContainText('Fork runs can no longer use the agents of these pools.');
  await pickOption(dialog, 'Pools', pool);
  await expect(dialog.getByLabel('Tags')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Add pool' }).click();
  await toast(page, `Pool ${pool} added to ${env}`);

  const row = poolRow(page);
  await expect(row.getByRole('cell').nth(1)).toHaveText('Pool');
  await expect(row.getByRole('cell').nth(2)).toHaveText('1 agent, 0 online');
  await expect(row.getByRole('button', { name: `More actions for ${pool}` })).toBeVisible();
  await expect(row.getByRole('button', { name: /^Edit tags/ })).toHaveCount(0);

  // The pools load after the dialog opens: wait for a seeded one before counting ours out.
  await page.getByRole('button', { name: 'Add pool' }).click();
  dialog = page.getByRole('dialog', { name: 'Add pool' });
  await dialog.getByRole('combobox', { name: 'Pools', exact: true }).click();
  await expect(page.getByRole('option', { name: 'linux', exact: true })).toBeVisible();
  await expect(page.getByRole('option', { name: pool, exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape'); // the open list takes the first Escape
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toBeHidden();
});

test('several pools are added at once, each with its own row; a refused one stays picked', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const extra = [];
  for (const name of [`${pool}-a`, `${pool}-b`, `${pool}-c`]) extra.push({ name, id: (await (await admin.post('/api/pools', { data: { name } })).json()).id });
  const { id: envId } = await (await admin.post('/api/environments', { data: { project: 'web', name: `${env}-multi` } })).json();
  try {
    await page.goto(`/p/web/environments/${envId}`);
    await page.getByRole('button', { name: 'Resources' }).click();
    await page.getByRole('button', { name: 'Add pool' }).click();
    const dialog = page.getByRole('dialog', { name: 'Add pool' });
    for (const p of extra) await pickOption(dialog, 'Pools', p.name);
    await shot(page, 'pools-add-several');

    // someone else adds the second one meanwhile: the first is added, the refused one and the last stay
    expect((await admin.post(`/api/environments/${envId}/resources`, { data: { poolId: extra[1].id } })).ok()).toBe(true);
    await dialog.getByRole('button', { name: 'Add 3 pools' }).click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await toast(page, `Pool ${extra[0].name} added to ${env}-multi`);
    await expect(dialog.getByRole('button', { name: /^Remove / })).toHaveCount(2);
    await dialog.getByRole('button', { name: /^Remove / }).first().click();
    await dialog.getByRole('button', { name: 'Add pool' }).click();
    await expect(dialog).toBeHidden();
    for (const p of extra) await expect(page.getByRole('button', { name: `Agents of pool ${p.name}`, exact: true })).toBeVisible();
  } finally {
    await admin.delete(`/api/environments/${envId}`);
    for (const p of extra) await admin.delete(`/api/pools/${p.id}`);
    await admin.dispose();
  }
});

test("the agents dialog shows the pool's agent with the tags it registered with, and edits none", async ({ page }) => {
  await resources(page);
  await page.getByRole('button', { name: `Agents of pool ${pool}` }).click();
  const agents = page.getByRole('dialog', { name: `Agents of ${pool}` });
  const row = agents.getByRole('row').filter({ has: page.getByRole('cell', { name: agent, exact: true }) });
  await expect(row.getByRole('cell').nth(3)).toHaveText('blue, eu');
  await expect(agents.getByRole('button', { name: /^Edit tags/ })).toHaveCount(0);
  await agents.getByRole('button', { name: 'Close' }).click();
  await expect(agents).toBeHidden();
});

test('without environments.pools.add there is no Add pool, while the resource edits stay', async ({ page }) => {
  await without(page, 'environments.pools.add');
  await resources(page);
  await expect(page.getByRole('button', { name: `More actions for ${pool}` })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Add pool' })).toHaveCount(0);
});

test('Remove takes the pool resource out of the environment', async ({ page }) => {
  await resources(page);
  await page.getByRole('button', { name: `More actions for ${pool}` }).click();
  await page.getByRole('menuitem', { name: 'Remove' }).click();
  const dialog = page.getByRole('dialog', { name: `Remove ${pool} from ${env}?` });
  await expect(dialog).toContainText(`The pool resource ${pool} leaves ${env}. Its agents stay in the pool and keep their tags.`);
  await dialog.getByRole('button', { name: 'Remove resource' }).click();
  await toast(page, `${pool} removed from ${env}`);
  await expect(page.getByText(/^No resources\./)).toBeVisible();
  await expect(poolRow(page)).toHaveCount(0);
});
