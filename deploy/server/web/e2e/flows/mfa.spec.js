// SPDX-License-Identifier: Apache-2.0
//
// ADR 0048: mfa.user sets up two-step sign-in on My account, signs in with a code and then with a
// recovery code, and an admin resets it. Two sign-ins of two attempts each stay inside the
// server's 5-a-minute limit per address.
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

test.use({ storageState: as('mfa.user') });

async function signIn(browser, code) {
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
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible();
  await context.close();
}

test('set up two-step sign-in, sign in with a code and a recovery code, and an admin resets it', async ({ page, browser }) => {
  await control('/login-attempts/clear'); // two sign-ins of two attempts each below
  const me = page;
  await me.goto('/account');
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
  await expect(me.getByText('Two-step sign-in is on')).toBeVisible();
  await expect(panel.getByText(/^On\./)).toBeVisible();

  // The enrolment's code is spent, so the next step's code signs in; then a recovery code.
  await signIn(browser, totp(secret, Date.now() + 30000));
  await signIn(browser, codes[0]);

  const admin = await browser.newContext({ storageState: as('admin') });
  const a = await admin.newPage();
  await a.goto('/admin/users');
  await a.getByRole('button', { name: 'More actions for mfa.user' }).click();
  await a.getByRole('menuitem', { name: 'Reset two-step sign-in' }).click();
  await a.getByRole('dialog').getByRole('button', { name: 'Reset two-step sign-in' }).click();
  await expect(a.getByText('Two-step sign-in of mfa.user reset')).toBeVisible();
  await a.getByRole('button', { name: 'More actions for mfa.user' }).click();
  await expect(a.getByRole('menuitem', { name: 'Reset password' })).toBeVisible();
  await expect(a.getByRole('menuitem', { name: 'Reset two-step sign-in' })).toHaveCount(0);
  await admin.close();
});
