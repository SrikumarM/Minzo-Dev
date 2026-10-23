// SPDX-License-Identifier: Apache-2.0
//
// Shared by the flows. The default export is the global setup: it fetches the harness's seed once,
// hands it to the workers in CI_SEED, and signs in each seeded user once, saving the session for
// as(user), because the server allows 5 sign-ins a minute from one address. Flows import test and
// expect from here, so each fails on a console error, a page error, a browser dialog or a visible
// Retry button. A flow that expects a Retry panel sets test.use({ allowRetry: true }); one that
// expects a failed call sets test.use({ allowCalls: ['422 /api/path/prefix'] }), since Chromium
// logs every 4xx and 5xx answer as a console error.
import { mkdir, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { test as base, expect } from '@playwright/test';

// The harness's control API (TestWebHarness), reachable in its network namespace only.
const CONTROL = 'http://127.0.0.1:9000';
const BASE = 'http://localhost:8080';
const out = (path) => fileURLToPath(new URL(`out/${path}`, import.meta.url));

// The users with a stored session; newcomer signs in through the form (AE7).
const SIGNED_IN = ['admin', 'relmgr', 'dev.a', 'viewer'];

export default async function globalSetup() {
  const res = await fetch(CONTROL + '/seed');
  if (!res.ok) throw new Error(`GET /seed: ${res.status} ${await res.text()}`);
  process.env.CI_SEED = await res.text();
  await mkdir(out('state'), { recursive: true });
  for (const username of SIGNED_IN) {
    const login = await fetch(BASE + '/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'ci' },
      body: JSON.stringify({ username, password: seed().users[username] }),
    });
    if (!login.ok) throw new Error(`sign-in of ${username}: ${login.status} ${await login.text()}`);
    const pair = login.headers.getSetCookie()[0].split(';')[0];
    const at = pair.indexOf('=');
    const cookie = { name: pair.slice(0, at), value: pair.slice(at + 1), domain: 'localhost', path: '/', expires: -1, httpOnly: true, secure: true, sameSite: 'Strict' };
    await writeFile(out(`state/${username}.json`), JSON.stringify({ cookies: [cookie], origins: [] }));
  }
}

// seed returns the answer of /seed: users (name to password), projects, pipelines, runs,
// approvals and environments by name, agents with their control index, and web-git's webhook secret.
export const seed = () => JSON.parse(process.env.CI_SEED);

// as is the storage state of a signed-in user, for test.use({ storageState: as('relmgr') }).
export const as = (user) => out(`state/${user}.json`);

// control posts to the harness's control API, for example control('/agents/4/stop').
export async function control(path) {
  const res = await fetch(CONTROL + path, { method: 'POST' });
  if (!res.ok) throw new Error(`POST ${path}: ${res.status}`);
}

// failedCall reads Chromium's "Failed to load resource" console line as "<status> <path>".
const failedCall = (m) => {
  const status = /status of (\d+)/.exec(m.text())?.[1];
  return status && `${status} ${new URL(m.location().url).pathname}`;
};

export const test = base.extend({
  allowRetry: [false, { option: true }],
  allowCalls: [[], { option: true }],
  page: async ({ page, allowRetry, allowCalls }, use) => {
    // The signed-out shell asks GET /api/me first and expects its 401.
    const allowed = ['401 /api/me', ...allowCalls];
    const errors = [];
    page.on('console', (m) => {
      if (m.type() !== 'error') return;
      const call = failedCall(m);
      if (!call || !allowed.some((a) => call.startsWith(a))) errors.push(`console: ${m.text()} (${m.location().url})`);
    });
    page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
    page.on('dialog', (d) => {
      errors.push(`dialog: ${d.message()}`);
      d.dismiss();
    });
    await use(page);
    if (!allowRetry) await expect(page.getByRole('button', { name: 'Retry' })).toHaveCount(0);
    expect(errors).toEqual([]);
  },
});
export { expect };

// login signs user in through the sign-in form with the seeded password.
export async function login(page, user) {
  await page.goto('/login');
  await page.getByLabel('Username').fill(user);
  await page.getByLabel('Password').fill(seed().users[user]);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeHidden();
}

// shot saves full-page screenshots at 1280x800 and 360x740 to bin/web-e2e/shots/<name>-<width>.png,
// then restores the page's size.
export async function shot(page, name) {
  const was = page.viewportSize();
  for (const size of [{ width: 1280, height: 800 }, { width: 360, height: 740 }]) {
    await page.setViewportSize(size);
    await page.screenshot({ path: out(`shots/${name}-${size.width}.png`), fullPage: true });
  }
  await page.setViewportSize(was);
}
