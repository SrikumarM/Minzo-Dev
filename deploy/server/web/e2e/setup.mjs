// SPDX-License-Identifier: Apache-2.0
//
// Shared by the flows. The default export is the global setup: it fetches the harness's seed once,
// hands it to the workers in MZ_SEED, and saves the session the harness made for each seeded user
// for as(user), because the server allows 5 sign-ins a minute from one address. Flows import test and
// expect from here, so each fails on a console error, a page error, a browser dialog or a visible
// Retry button. A flow that expects a Retry panel sets test.use({ allowRetry: true }); one that
// expects a failed call sets test.use({ allowCalls: ['422 /api/path/prefix'] }), since Chromium
// logs every 4xx and 5xx answer as a console error.
import { mkdir, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { test as base, expect } from '@playwright/test';

// The harness's control API (TestWebHarness), reachable in its network namespace only.
const CONTROL = 'http://127.0.0.1:9000';
const out = (path) => fileURLToPath(new URL(`out/${path}`, import.meta.url));

// Every seeded user but newcomer has a stored session; newcomer signs in through the form (AE7).
export default async function globalSetup() {
  const res = await fetch(CONTROL + '/seed');
  if (!res.ok) throw new Error(`GET /seed: ${res.status} ${await res.text()}`);
  process.env.MZ_SEED = await res.text();
  await mkdir(out('state'), { recursive: true });
  const { sessions, sessionCookie } = seed();
  for (const [username, value] of Object.entries(sessions)) {
    const cookie = { name: sessionCookie, value, domain: 'localhost', path: '/', expires: -1, httpOnly: true, secure: true, sameSite: 'Strict' };
    await writeFile(out(`state/${username}.json`), JSON.stringify({ cookies: [cookie], origins: [] }));
  }
}

// seed returns the answer of /seed: users (name to password), sessions, projects, pipelines, runs,
// approvals and environments by name, agents with their control index, and web-git's webhook secret.
export const seed = () => JSON.parse(process.env.MZ_SEED);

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
  allowDialogs: [false, { option: true }], // the flow answers the browser's own dialogs itself
  page: async ({ page, allowRetry, allowCalls, allowDialogs }, use) => {
    // The signed-out shell asks GET /api/me first and expects its 401, and the sign-in page asks
    // GET /api/setup, a 404 once the installation has its administrator.
    const allowed = ['401 /api/me', '404 /api/setup', ...allowCalls];
    const errors = [];
    page.on('console', (m) => {
      if (m.type() !== 'error') return;
      const call = failedCall(m);
      if (!call || !allowed.some((a) => call.startsWith(a))) errors.push(`console: ${m.text()} (${m.location().url})`);
    });
    page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
    if (!allowDialogs) {
      page.on('dialog', (d) => {
        errors.push(`dialog: ${d.message()}`);
        d.dismiss();
      });
    }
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

// firstSignIn signs user in with a one-time password, chooses a new password and lands on next.
export async function firstSignIn(page, user, otp, next) {
  const chosen = 'e2e-chosen-password';
  await page.context().clearCookies();
  await page.goto(`/login?next=${encodeURIComponent(next)}`);
  await page.getByLabel('Username').fill(user);
  await page.getByLabel('Password').fill(otp);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await page.getByLabel(/^Current password/).fill(otp);
  await page.getByLabel(/^New password/).fill(chosen);
  await page.getByLabel(/^Repeat new password/).fill(chosen);
  await page.getByRole('button', { name: 'Save password' }).click();
  await expect(page).toHaveURL((url) => url.pathname === next);
}

// shot saves full-page screenshots at 1280x800 and 360x740 (or the sizes given), each in the light
// and the dark theme (KTD10), to bin/web-e2e/shots/<name>-<width>-<theme>.png, then restores the
// page's size and leaves the light theme, the flows' default, on.
export async function shot(page, name, sizes = [{ width: 1280, height: 800 }, { width: 360, height: 740 }]) {
  const was = page.viewportSize();
  for (const colorScheme of ['dark', 'light']) {
    await page.emulateMedia({ colorScheme });
    for (const size of sizes) {
      await page.setViewportSize(size);
      await page.screenshot({ path: out(`shots/${name}-${size.width}-${colorScheme}.png`), fullPage: true });
    }
  }
  await page.setViewportSize(was);
}

// pickOption opens the searchable select labelled label inside scope and clicks option (KTD10), so
// a later markup change to the picker touches this one place.
export async function pickOption(scope, label, option) {
  await scope.getByRole('combobox', { name: label, exact: true }).click();
  await scope.getByRole('option', { name: option, exact: true }).click();
}

// settled is box's bounding box once it stops moving, since a dialog rises 4px as it fades in.
export async function settled(box) {
  let last = '';
  await expect
    .poll(async () => {
      const now = JSON.stringify(await box.boundingBox());
      const same = now === last;
      last = now;
      return same;
    })
    .toBe(true);
  return box.boundingBox();
}

// expectCentred asserts that the centre of box is within 2 pixels of the viewport's centre (AE9).
export async function expectCentred(page, box) {
  const b = await settled(box);
  const { width, height } = page.viewportSize();
  expect(Math.abs(b.x + b.width / 2 - width / 2)).toBeLessThanOrEqual(2);
  expect(Math.abs(b.y + b.height / 2 - height / 2)).toBeLessThanOrEqual(2);
}
