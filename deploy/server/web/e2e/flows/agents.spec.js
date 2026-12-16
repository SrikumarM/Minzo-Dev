// SPDX-License-Identifier: Apache-2.0
//
// The Agents screens (plan U11): Pools and agents shows an agent Offline once it stops talking to
// the server (the harness runs with MZ_HEARTBEAT_TIMEOUT=15s, and the screen polls every 15 s);
// Tokens picks pools and environments from the API's lists, shows a new value once and names what
// it revokes; a token marked "only its own agents" takes over no other token's agent names, lists
// the agents it registered, is edited, rotates and is revoked by name (R33-R39, F2, AE8, ADR 0056).
import { test, expect, as, control, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

// pick chooses value in the multi-select labelled label inside scope; the pick closes the list,
// so an Escape now would close the dialog.
async function pick(scope, label, value) {
  const box = scope.getByRole('combobox', { name: label });
  await box.fill(value);
  await scope.getByRole('option', { name: value, exact: true }).click();
  await expect(box).toHaveAttribute('aria-expanded', 'false');
}

// shownOnce reads the value from the shown-once dialog title, checks Copy, and closes it.
async function shownOnce(page, title, label) {
  const shown = page.getByRole('dialog', { name: title });
  const field = shown.getByLabel(label);
  await expect(field).toHaveValue(/^mz_/);
  const value = await field.inputValue();
  await shown.getByRole('button', { name: 'Copy' }).click();
  await expect(shown.getByRole('status')).toHaveText('Copied');
  return { shown, value };
}

test('a new token picks existing pools, refuses 400 days, shows once and is revoked by name', async ({ page }) => {
  await page.goto('/agents/tokens');
  await page.getByRole('button', { name: 'Create token' }).click();
  const form = page.getByRole('dialog', { name: 'Create token' });
  await form.getByLabel(/^Name/).fill('e2e-fleet');
  const days = form.getByLabel(/^Expires in days/);
  await expect(days).toHaveValue('365');

  // No pool chosen: the dialog refuses and stays open.
  await form.getByRole('button', { name: 'Create token' }).click();
  await expect(form.getByRole('alert')).toHaveText('Choose at least one pool.');

  // The pool field offers only existing pools: a typed name that is no pool cannot be chosen.
  const pools = form.getByRole('combobox', { name: 'Allowed pools' });
  await pools.fill('no-such-pool');
  await expect(form.getByRole('option')).toHaveCount(0);
  await expect(form.getByText('No match')).toBeVisible();
  await pools.press('Enter');
  await expect(form.getByRole('button', { name: 'Remove no-such-pool' })).toHaveCount(0);
  await pools.fill('');
  await pick(form, 'Allowed pools', 'linux');
  await pick(form, 'Allowed environments', 'web/staging');

  // AE8: 400 days is refused before any call; the dialog stays open.
  await days.fill('400');
  await form.getByRole('button', { name: 'Create token' }).click();
  expect(await days.evaluate((e) => e.validity.rangeOverflow)).toBe(true);
  await expect(form).toBeVisible();
  await days.fill('7');
  await shot(page, 'token-create');
  await form.getByRole('button', { name: 'Create token' }).click();

  const { shown, value } = await shownOnce(page, 'Registration token created', 'Token for e2e-fleet');
  await shot(page, 'regtoken-shown-once');
  await shown.getByRole('button', { name: 'Close' }).click();

  await page.reload();
  const row = page.getByRole('row').filter({ has: page.getByRole('cell', { name: 'e2e-fleet', exact: true }) });
  await expect(row).toContainText('Active');
  await expect(row).toContainText('linux');
  await expect(row).toContainText('web/staging');
  expect(await page.content()).not.toContain(value);
  await shot(page, 'tokens');

  await page.getByRole('button', { name: 'More actions for e2e-fleet' }).click();
  await page.getByRole('menuitem', { name: 'Revoke token' }).click();
  const confirm = page.getByRole('dialog', { name: 'Revoke token e2e-fleet?' });
  await confirm.getByRole('button', { name: 'Revoke token' }).click();
  await expect(page.getByText('Token revoked')).toBeVisible();
  await expect(row).toContainText('Revoked');
});

test('a token with auto-create also takes a pool name that does not exist yet', async ({ page }) => {
  await page.goto('/agents/tokens');
  await page.getByRole('button', { name: 'Create token' }).click();
  const form = page.getByRole('dialog', { name: 'Create token' });
  await form.getByLabel(/^Name/).fill('e2e-autoscale');
  await expect(form.getByLabel(/^New pool/)).toHaveCount(0);
  await form.getByLabel(/^Auto-create/).check();
  await form.getByLabel(/^New pool/).fill('e2e-burst');
  await form.getByRole('button', { name: 'Add pool' }).click();
  await expect(form.getByRole('button', { name: 'Remove e2e-burst' })).toBeVisible();
  await form.getByRole('button', { name: 'Create token' }).click();

  const { shown } = await shownOnce(page, 'Registration token created', 'Token for e2e-autoscale');
  await shown.getByRole('button', { name: 'Close' }).click();
  const row = page.getByRole('row').filter({ hasText: 'e2e-autoscale' });
  await expect(row).toContainText('e2e-burst');
  await expect(row).toContainText('Auto-create');
});

test('an own-agents-only token shows its value once, lists its agents, is edited, rotates and is revoked by name', async ({ page }) => {
  await page.goto('/agents/tokens');
  await page.getByRole('button', { name: 'Create token' }).first().click(); // the empty state offers it too
  const form = page.getByRole('dialog', { name: 'Create token' });
  await form.getByLabel(/^Name/).fill('e2e-autoscaler');
  await form.getByLabel(/^Only its own agents/).check();
  await form.getByLabel(/^Expires in days/).fill('365');
  await form.getByRole('button', { name: 'Create token' }).click();
  await expect(form.getByRole('alert')).toHaveText('Choose at least one pool.');
  await pick(form, 'Allowed pools', 'spare');
  await shot(page, 'own-agents-token-create');
  await form.getByRole('button', { name: 'Create token' }).click();

  // F2: the value shows once.
  const created = await shownOnce(page, 'Registration token created', 'Token for e2e-autoscaler');
  await created.shown.getByRole('button', { name: 'Close' }).click();
  const row = page.getByRole('row').filter({ has: page.getByRole('button', { name: 'e2e-autoscaler', exact: true }) });
  await expect(row).toContainText('Only its own agents');
  await expect(row).toContainText('Active');

  // An autoscaled VM registers through the token, as minzo-client configure does with MINZO_TOKEN.
  const res = await page.request.post('/api/agent/v1/register', {
    data: { token: created.value, name: 'scaled-vm-01', pool: 'spare', os: 'linux', arch: 'amd64', version: 'e2e', capabilities: {} },
  });
  expect(res.status()).toBe(200);

  // R38: the token's detail shows its fields and the agents it registered.
  await row.getByRole('button', { name: 'e2e-autoscaler', exact: true }).click();
  const detail = page.getByRole('dialog', { name: 'e2e-autoscaler' });
  await expect(detail.getByRole('row').filter({ hasText: 'scaled-vm-01' })).toBeVisible();
  await expect(detail).toContainText('it re-registers only the names it registered');
  await expect(detail).toContainText('admin');
  await shot(page, 'token-detail');
  await detail.getByRole('button', { name: 'Close' }).first().click();

  // Edit adds a pool and an environment; the value and the expiry stay.
  await page.getByRole('button', { name: 'More actions for e2e-autoscaler' }).click();
  await page.getByRole('menuitem', { name: 'Edit token' }).click();
  const editing = page.getByRole('dialog', { name: 'Edit token e2e-autoscaler' });
  await expect(editing.getByLabel(/Expires in days/)).toHaveCount(0);
  await expect(editing.getByRole('button', { name: 'Remove spare' })).toBeVisible();
  await pick(editing, 'Allowed pools', 'linux');
  await pick(editing, 'Allowed environments', 'web/staging');
  await shot(page, 'token-edit');
  await editing.getByRole('button', { name: 'Save token' }).click();
  await expect(editing).toBeHidden();
  await expect(page.getByText('Token saved')).toBeVisible();
  await expect(row).toContainText('linux');
  await expect(row).toContainText('web/staging');

  // Rotate shows a new value once.
  await page.getByRole('button', { name: 'More actions for e2e-autoscaler' }).click();
  await page.getByRole('menuitem', { name: 'Rotate value' }).click();
  await page.getByRole('dialog', { name: 'Rotate the value of e2e-autoscaler?' }).getByRole('button', { name: 'Rotate value' }).click();
  const rotated = await shownOnce(page, 'Token value rotated', 'Token for e2e-autoscaler');
  expect(rotated.value).not.toBe(created.value);
  await rotated.shown.getByRole('button', { name: 'Close' }).click();
  await shot(page, 'tokens-own-agents');

  await page.getByRole('button', { name: 'More actions for e2e-autoscaler' }).click();
  await page.getByRole('menuitem', { name: 'Revoke token' }).click();
  const confirm = page.getByRole('dialog', { name: 'Revoke token e2e-autoscaler?' });
  await confirm.getByRole('button', { name: 'Revoke token' }).click();
  await expect(page.getByText('Token revoked')).toBeVisible();
  await expect(row).toContainText('Revoked');
});

test('AE4: Pools and agents are two tabs under one sidebar item, and a pool opens its agents', async ({ page }) => {
  await page.goto('/agents');
  const item = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Pools and agents' });
  const tabs = page.getByRole('navigation', { name: 'Pools and agents' });
  await expect(item).toHaveAttribute('aria-current', 'page');
  await expect(tabs.getByRole('link', { name: 'Agents' })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('row').filter({ hasText: 'spare-01' })).toBeVisible();

  await tabs.getByRole('link', { name: 'Pools' }).click();
  await expect(page).toHaveURL(/\/pools$/);
  await expect(item).toHaveAttribute('aria-current', 'page');
  await expect(tabs.getByRole('link', { name: 'Pools' })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('button', { name: 'New pool' })).toBeVisible();
  await expect(page.getByRole('row').filter({ hasText: 'spare-01' })).toHaveCount(0);
  await shot(page, 'pools');

  // R6: a pool row links to its agents; a plain link, so a middle-click opens it in a new tab.
  const show = page.getByRole('link', { name: 'Show agents of spare' });
  await expect(show).toHaveAttribute('href', '/agents?pool=spare');
  await show.click();
  await expect(page).toHaveURL(/\/agents\?pool=spare$/);
  await expect(page.getByRole('row').filter({ hasText: 'spare-01' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Pool' })).toHaveValue('spare');
});

// A filter change restarts the poll; the filters must stay mounted, so a keyboard user keeps focus on
// the control they used. The agents call is held back so the reload is long enough to show.
test('the Agents filters keep focus while the list reloads', async ({ page }) => {
  await page.route(/\/api\/agents\?/, async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 600));
    await route.continue();
  });
  await page.goto('/agents');
  const row = page.getByRole('row').filter({ hasText: 'spare-01' });
  await expect(row).toBeVisible();
  const idle = page.getByRole('group', { name: 'Status' }).getByRole('button', { name: 'Idle', exact: true });
  await idle.click();
  await expect(idle).toHaveAttribute('aria-pressed', 'true');
  await expect(idle).toBeFocused(); // while the list still loads
  await expect(row).toBeVisible();
  await expect(idle).toBeFocused();
  const pool = page.getByRole('combobox', { name: 'Pool' });
  await pool.click();
  await page.getByRole('option', { name: 'spare', exact: true }).click();
  await expect(pool).toBeFocused();
  await expect(row).toBeVisible();
  await expect(pool).toBeFocused();
});

// Servers made from one image share a host name, so the address is what tells their agents apart.
test('an agent shows the IP address it reports, and the search finds it', async ({ page }) => {
  const { items } = await (await page.request.get('/api/agents?pool=spare')).json();
  const real = items.find((a) => a.name === 'spare-01');
  const ip = real.capabilities['Agent.IPAddress'];
  expect(ip).toMatch(/^\d+\.\d+\.\d+\.\d+$/); // the running agent detected it
  const twin = { ...real, id: -1, name: 'spare-twin', capabilities: { ...real.capabilities, 'Agent.IPAddress': '203.0.113.7' } };
  const old = { ...real, id: -2, name: 'spare-old', capabilities: {} }; // an agent from before the address
  await page.route(/\/api\/agents\?/, (route) => route.fulfill({ json: { items: [real, twin, old], nextCursor: null } }));
  await page.goto('/agents');
  const row = (name) => page.getByRole('row').filter({ hasText: name });
  await expect(row('spare-01')).toContainText(`${real.hostname}, ${ip}, `);
  await expect(row('spare-twin')).toContainText(`${real.hostname}, 203.0.113.7, `);
  await expect(row('spare-old')).toContainText(`${real.hostname}, ${real.os}`);
  await shot(page, 'agents-ip');
  await page.getByRole('searchbox', { name: 'Search agents' }).fill('203.0.113.7');
  await expect(row('spare-01')).toHaveCount(0);
  await row('spare-twin').getByRole('button', { name: 'spare-twin', exact: true }).click();
  await expect(page.getByRole('dialog', { name: 'spare-twin' })).toContainText(`${real.hostname}, 203.0.113.7`);
});

test('spare-01 shows Offline after it stops', async ({ page }) => {
  const spare = seed().agents.find((a) => a.name === 'spare-01');
  await page.goto('/agents');
  const row = page.getByRole('row').filter({ hasText: 'spare-01' });
  await expect(row).toContainText('Idle');
  await shot(page, 'pools-and-agents');
  await control(`/agents/${spare.index}/stop`);
  await expect(row).toContainText('Offline', { timeout: 60_000 });
});
