// SPDX-License-Identifier: Apache-2.0
//
// Pool delete: an unused pool gets the plain confirmation; a pool with an agent and a registration
// token gets the danger dialog that names what goes and enables "Delete pool and agents" only on the
// exact name; queued or running jobs block it. The flow makes its own pools, so later flows see the
// seed.
import { test, expect, as, seed } from '../setup.mjs';

test.use({ storageState: as('admin'), allowCalls: ['403 /api/pools/'] });

const suffix = Math.random().toString(36).slice(2, 8);

// asAdmin is an API client signed in as admin, with the session the harness made for it.
const asAdmin = (playwright) => {
  const { sessions, sessionCookie } = seed();
  const headers = { 'X-Requested-With': 'minzo', Cookie: `${sessionCookie}=${sessions.admin}` };
  return playwright.request.newContext({ baseURL: 'http://localhost:8080', extraHTTPHeaders: headers });
};

async function post(admin, path, data) {
  const res = await admin.post(path, { data });
  expect(res.ok(), `POST ${path}: ${res.status()} ${await res.text()}`).toBe(true);
  return res.json();
}

// without takes perms out of the session admin's effective grants, everywhere, as if a role lacked them.
const without = (page, ...perms) =>
  page.route('**/api/me', async (route) => {
    const res = await route.fetch();
    const me = await res.json();
    for (const m of [me.effective.global, ...Object.values(me.effective.projects ?? {})]) for (const p of perms) delete m[p];
    await route.fulfill({ response: res, json: me });
  });

const openDelete = async (page, name) => {
  await page.getByRole('button', { name: `More actions for pool ${name}` }).click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
};

test('an unused pool gets the plain confirmation, which names the revoked token that goes with it', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-unused-${suffix}`;
  const tokenName = `e2e-unused-token-${suffix}`;
  await post(admin, '/api/pools', { name });
  const expiresAt = new Date(Date.now() + 86400_000).toISOString();
  const { id } = await post(admin, '/api/regtokens', { name: tokenName, allowedPools: [name], expiresAt });
  expect((await admin.post(`/api/regtokens/${id}/revoke`)).ok()).toBe(true); // 204, no body
  await admin.dispose();
  await page.goto('/pools');
  await openDelete(page, name);
  const dialog = page.getByRole('dialog', { name: `Delete pool ${name}?` });
  await expect(dialog).toContainText(`with registration token ${tokenName}, whose only pool it is`);
  await expect(dialog).toContainText(`pool '${name}' does not exist`);
  await dialog.getByRole('button', { name: 'Delete pool' }).click();
  await expect(page.getByText(`Pool ${name} deleted`)).toBeVisible();
  await expect(page.getByRole('row').filter({ hasText: name })).toHaveCount(0);
});

test('a pool in use gets the danger dialog, blocked by active jobs, and deletes its agent and token', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-held-${suffix}`;
  const tokenName = `e2e-held-token-${suffix}`;
  await post(admin, '/api/pools', { name });
  const expiresAt = new Date(Date.now() + 86400_000).toISOString();
  const { token } = await post(admin, '/api/regtokens', { name: tokenName, allowedPools: [name], expiresAt });
  await post(admin, '/api/agent/v1/register', { token, name: `held-${suffix}`, pool: name, os: 'linux', arch: 'x64' });

  const preview = '**/api/pools/*/delete-preview';
  await page.route(preview, async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), activeDispatches: 2 } });
  });
  await page.goto('/pools');
  await openDelete(page, name);
  let dialog = page.getByRole('dialog', { name: `Delete pool ${name} and its agents` });
  await expect(dialog.getByRole('alert')).toContainText('2 jobs are queued or running in this pool');
  await expect(dialog.getByRole('button', { name: 'Delete pool and agents' })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await page.unroute(preview);

  await openDelete(page, name);
  dialog = page.getByRole('dialog', { name: `Delete pool ${name} and its agents` });
  await expect(dialog.getByRole('listitem')).toHaveText([
    '1 agent: deleted, and their credentials stop working',
    `Registration token ${tokenName} is deleted, since this is its only pool (one that still owns an agent in another pool is revoked instead)`,
    `Pipelines that name the pool fail their jobs with "pool '${name}' does not exist"`,
  ]);
  await expect(dialog).toContainText('This cannot be undone.');
  const submit = dialog.getByRole('button', { name: 'Delete pool and agents' });
  await expect(submit).toBeDisabled();
  await dialog.getByRole('textbox', { name: `Type ${name} to confirm` }).fill(name);
  await submit.click();
  await expect(page.getByText(`Pool ${name} deleted`)).toBeVisible();
  await expect(page.getByRole('row').filter({ hasText: name })).toHaveCount(0);

  const tokens = await (await admin.get('/api/regtokens?limit=200')).json();
  expect(tokens.items.map((t) => t.name)).not.toContain(tokenName);
  await admin.dispose();
});

test('without agents.delete at All, a pool with agents is blocked and names the permission', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-perm-${suffix}`;
  await post(admin, '/api/pools', { name });
  const expiresAt = new Date(Date.now() + 86400_000).toISOString();
  const { token } = await post(admin, '/api/regtokens', { name: `e2e-perm-token-${suffix}`, allowedPools: [name], expiresAt });
  await post(admin, '/api/agent/v1/register', { token, name: `perm-${suffix}`, pool: name, os: 'linux', arch: 'x64' });
  await admin.dispose();
  await without(page, 'agents.delete');
  await page.goto('/pools');
  await openDelete(page, name);
  const dialog = page.getByRole('dialog', { name: `Delete pool ${name} and its agents` });
  await expect(dialog.getByRole('alert')).toHaveText('Deleting this pool needs agents.delete at All scope, which you do not hold.');
  await expect(dialog.getByRole('textbox')).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Delete pool and agents' })).toBeDisabled();
});

test('a failed pool preview shows its error and offers no delete', async ({ page, playwright }) => {
  const admin = await asAdmin(playwright);
  const name = `e2e-pfail-${suffix}`;
  await post(admin, '/api/pools', { name });
  await admin.dispose();
  await page.route('**/api/pools/*/delete-preview', (route) =>
    route.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'missing permission pools.delete' } } }),
  );
  await page.goto('/pools');
  await openDelete(page, name);
  const dialog = page.getByRole('dialog', { name: `Delete pool ${name}?` });
  await expect(dialog).toContainText('Missing permission pools.delete');
  await expect(dialog.getByRole('button', { name: /delete/i })).toHaveCount(0);
});
