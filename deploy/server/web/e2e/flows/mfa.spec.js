// SPDX-License-Identifier: Apache-2.0
//
// ADR 0048 and 0051: mfa.user sets up two-step sign-in in the My account popup, signs in with a code and then
// with a recovery code, resyncs a fast app clock in the My account popup and at the code step, an admin
// resyncs it, mfa.user resets it and sets it up again, and an admin resets it. The login attempts
// are cleared before each group of sign-ins, which stay inside the 5-a-minute limit per address.
import { createHmac } from 'node:crypto';
import { test, expect, as, control, seed, shot } from '../setup.mjs';

// totp is the RFC 6238 code of a base32 secret at time ms.
function totp(secret, ms) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  let bits = '';
  for (const c of secret.replace(/=+$/, '')) bits += alphabet.indexOf(c).toString(2).padStart(5, '0');
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(Math.floor(ms / 30000)));
  const h = createHmac('sha1', key).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1_000_000).padStart(6, '0');
}

// pair is two codes in a row of an app whose clock runs ahead by ms.
const pair = (secret, ms) => [totp(secret, Date.now() + ms), totp(secret, Date.now() + ms + 30000)];

test.use({ storageState: as('mfa.user') });

// signIn signs mfa.user in, in a new signed-out context, with code at the code step; given codes,
// that code is refused and the step resyncs with the two codes instead.
async function signIn(browser, code, codes) {
  // signed out: a new context would otherwise take the file's storageState
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await page.goto('/login');
  await page.getByLabel('Username').fill('mfa.user');
  await page.getByLabel('Password').fill(seed().users['mfa.user']);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Enter your code' })).toBeVisible();
  await page.getByLabel('Code').fill(code);
  await page.getByRole('button', { name: 'Verify code' }).click();
  if (codes) {
    await page.getByRole('button', { name: 'Resync', exact: true }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Resync your app' })).toBeVisible();
    await page.getByLabel('Code shown now').fill(codes[0]);
    await page.getByLabel('Next code').fill(codes[1]);
    await page.getByRole('button', { name: 'Resync and sign in' }).click();
  }
  await expect(page).toHaveURL(/\/p\/[^/]+$/); // signed in, on the Dashboard of a project
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await context.close();
}

// openAccount opens the My account popup from the account menu at the top-right (rebrand: it is no
// longer a page). The popup stays open; its inner flows open as dialogs stacked over it.
async function openAccount(me) {
  await me.goto('/');
  await me.getByRole('button', { name: /^Account menu/ }).click();
  await me.getByRole('button', { name: 'My account' }).click();
  await expect(me.getByRole('dialog', { name: 'My account' })).toBeVisible();
}

// enrol sets up two-step sign-in in the My account popup me and returns the key and recovery codes.
async function enrol(me) {
  const panel = me.getByRole('region', { name: 'Two-step sign-in' });
  await expect(panel.getByText(/^Off\./)).toBeVisible();
  await panel.getByRole('button', { name: 'Set up' }).click();
  const dialog = me.getByRole('dialog', { name: 'Set up two-step sign-in' });
  await expect(dialog.getByRole('img', { name: 'QR code for your authenticator app' })).toBeVisible();
  await shot(me, 'two-step-setup');
  const secret = (await dialog.getByLabel('Key', { exact: true }).textContent()).trim();
  await dialog.getByLabel('Code from the app').fill(totp(secret, Date.now()));
  await dialog.getByRole('button', { name: 'Turn on' }).click();
  const list = dialog.getByRole('list', { name: 'Recovery codes' });
  await expect(list.getByRole('listitem')).toHaveCount(10);
  const codes = await list.getByRole('listitem').allTextContents();
  await dialog.getByRole('button', { name: 'I saved the codes' }).click();
  await expect(me.getByText('Two-step sign-in is on').last()).toBeVisible(); // the toast of an earlier set-up may still show
  await expect(panel.getByText(/^On\./)).toBeVisible();
  return { secret, codes };
}

test('set up two-step sign-in, sign in, resync, reset it yourself, and an admin resyncs and resets it', async ({ page, browser }) => {
  await control('/login-attempts/clear'); // two sign-ins of two attempts each below
  const me = page;
  await openAccount(me);
  const panel = me.getByRole('region', { name: 'Two-step sign-in' });
  const { secret, codes } = await enrol(me);

  // The enrolment's code is spent, so the next step's code signs in; then a recovery code.
  await signIn(browser, totp(secret, Date.now() + 30000));
  await signIn(browser, codes[0]);

  // Resync in the My account popup: the app runs 3 minutes fast.
  await panel.getByRole('button', { name: 'Resync' }).click();
  let dialog = me.getByRole('dialog', { name: 'Resync your authenticator app' });
  let [c1, c2] = pair(secret, 180000);
  await dialog.getByLabel('Code shown now').fill(c1);
  await dialog.getByLabel('Next code').fill(c2);
  await shot(me, 'two-step-resync');
  await dialog.getByRole('button', { name: 'Resync' }).click();
  await expect(me.getByText('Authenticator app resynced')).toBeVisible();

  // At the code step a refused code offers a resync; the app now runs 6 minutes fast.
  await control('/login-attempts/clear');
  await signIn(browser, '000000', pair(secret, 360000));

  // An admin resyncs mfa.user from two codes read out: 8 minutes fast.
  const admin = await browser.newContext({ storageState: as('admin') });
  const a = await admin.newPage();
  // Sign-in > Two-step lists it: on, with its set-up date and the recovery codes left.
  await a.goto('/organization/sign-in/two-step');
  const mfaRow = a.getByRole('row').filter({ hasText: 'mfa.user' });
  await expect(mfaRow.getByText('On', { exact: true })).toBeVisible();
  await a.getByRole('button', { name: 'Resync two-step sign-in of mfa.user' }).click();
  dialog = a.getByRole('dialog', { name: 'Resync two-step sign-in of mfa.user?' });
  [c1, c2] = pair(secret, 480000);
  await dialog.getByLabel('Code shown now').fill(c1);
  await dialog.getByLabel('Next code').fill(c2);
  await dialog.getByRole('button', { name: 'Resync' }).click();
  await expect(a.getByText('Two-step sign-in of mfa.user resynced')).toBeVisible();

  // mfa.user resets it with the password and a recovery code, then sets it up again.
  await panel.getByRole('button', { name: 'Reset' }).click();
  dialog = me.getByRole('dialog', { name: 'Reset two-step sign-in?' });
  await dialog.getByLabel('Current password').fill(seed().users['mfa.user']);
  await dialog.getByLabel('Code from the app, or a recovery code').fill(codes[1]);
  await dialog.getByRole('button', { name: 'Reset' }).click();
  await expect(me.getByText(/^Two-step sign-in reset/)).toBeVisible();
  await enrol(me);

  // An admin resets it.
  await a.reload();
  await a.getByRole('button', { name: 'Reset two-step sign-in of mfa.user' }).click();
  await a.getByRole('dialog').getByRole('button', { name: 'Reset two-step sign-in' }).click();
  await expect(a.getByText('Two-step sign-in of mfa.user reset')).toBeVisible();
  await expect(mfaRow.getByText('Off', { exact: true })).toBeVisible();
  await expect(a.getByRole('button', { name: 'Reset two-step sign-in of mfa.user' })).toHaveCount(0);
  await expect(a.getByRole('button', { name: 'Resync two-step sign-in of mfa.user' })).toHaveCount(0);
  // your own row has no admin action
  await expect(a.getByRole('button', { name: 'Reset two-step sign-in of admin' })).toHaveCount(0);
  await admin.close();
});

test('the Users row menu offers the two-step actions to a holder of mfa.manage, whatever else they hold', async ({ browser }) => {
  const admin = await browser.newContext({ storageState: as('admin') });
  const page = await admin.newPage();
  await page.route(/\/api\/users(\?|$)/, async (route) => {
    const res = await route.fetch();
    const json = await res.json();
    for (const u of json.items) if (u.username === 'viewer') u.mfaEnrolledAt = '2026-12-01T08:00:00Z';
    await route.fulfill({ response: res, json });
  });
  const menuWithout = async (perm) => {
    await page.unroute(/\/api\/me$/);
    await page.route(/\/api\/me$/, async (route) => {
      const res = await route.fetch();
      const json = await res.json();
      delete json.effective.global[perm];
      for (const p of Object.values(json.effective.projects)) delete p[perm];
      await route.fulfill({ response: res, json });
    });
    await page.goto('/user-management/users');
    await page.getByRole('button', { name: 'More actions for viewer' }).click();
  };
  await menuWithout('users.resetpassword');
  await expect(page.getByText('Reset two-step sign-in of viewer')).toBeVisible();
  await expect(page.getByText('Resync two-step sign-in of viewer')).toBeVisible();
  await expect(page.getByText('Reset the password of viewer')).toHaveCount(0);
  await menuWithout('mfa.manage');
  await expect(page.getByText('Reset the password of viewer')).toBeVisible();
  await expect(page.getByText('two-step sign-in of viewer')).toHaveCount(0);

  // the Backups menu folds like the others
  const heading = page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'Backups' });
  await page.keyboard.press('Escape');
  await heading.click();
  await expect(heading).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByRole('link', { name: 'Database backups' })).toBeHidden();
  await admin.close();
});
