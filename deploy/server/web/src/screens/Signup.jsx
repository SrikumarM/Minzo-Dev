// SPDX-License-Identifier: Apache-2.0
//
// The first-run setup screen at /signup (docs/web-ui.md section 4, ADR 0062): the setup token, then
// the first administrator's account. It sits outside the shell like the sign-in screen, and wears
// the same split card, because an operator who has just installed the server should not feel they
// have landed somewhere else. The rules it applies are in lib/setup.js.
// Props: onCreated(), called once the account exists and its session cookie is set.
// Design: two steps, not one long form. The token is the gate, and a wrong token should be said so
// before anyone types a password; and the operator is reading the token off a terminal, which is a
// different kind of attention from choosing an account name.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Field } from '../ui/Field.jsx';
import { accountIssue, claimBody, EMAIL_HINT, setupError, setupOver, tokenReady, USERNAME_HINT } from '../lib/setup.js';
import { Page } from './Login.jsx';

const EMPTY = { username: '', email: '', displayName: '', password: '', confirm: '' };

export default function Signup({ onCreated }) {
  // The token lives in component state only: never in storage, never in the address, so it is gone
  // the moment this screen is.
  const [token, setToken] = useState('');
  const [verified, setVerified] = useState(false);
  const [form, setForm] = useState(EMPTY);
  const [issue, setIssue] = useState(null);
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });

  // Someone else finished the setup, or an administrator was made with bootstrap-admin, while this
  // screen was open. There is nothing here any more, so the only thing to offer is the way in.
  if (setupOver(act.error)) {
    return (
      <Page title="Already set up">
        <p>This server has an administrator, so there is nothing to set up. Sign in, or ask that administrator for an account.</p>
        <a className="button" href="/login">
          Go to sign in
        </a>
      </Page>
    );
  }

  const verify = async (e) => {
    e.preventDefault();
    if (!tokenReady(token)) return;
    const res = await act.run(() => api('/api/setup/verify', { method: 'POST', body: { token: token.trim() } }));
    if (res) setVerified(true);
  };
  const create = async (e) => {
    e.preventDefault();
    const wrong = accountIssue(form);
    setIssue(wrong);
    if (wrong) return;
    const res = await act.run(() => api('/api/setup', { method: 'POST', body: claimBody(token, form) }));
    if (res) onCreated();
  };

  if (!verified) {
    return (
      <Page title="Set up this server">
        <p>
          A new install prints a one-time setup token in its log, and leaves it in <code>setup-token</code> in the server's state folder. Paste it here to create the first administrator. Lost it?
          Run <code>minzo-server setup-token</code> on the server host.
        </p>
        <form onSubmit={verify}>
          <Field label="Setup token">
            <input autoComplete="off" required autoFocus spellCheck={false} value={token} onChange={(e) => setToken(e.target.value)} />
          </Field>
          <Diagnostics error={setupError(act.error)} />
          <button type="submit" className="primary" disabled={act.busy}>
            {act.busy && <Dots />}
            Continue
          </button>
        </form>
      </Page>
    );
  }

  return (
    <Page title="Create the first administrator">
      <p>This account is a global Admin: it can add everyone else, and every other account is made from inside the product.</p>
      <form onSubmit={create}>
        <Field label="Username" hint={USERNAME_HINT}>
          <input autoComplete="username" required autoFocus spellCheck={false} maxLength={64} value={form.username} onChange={set('username')} />
        </Field>
        <Field label="Email address" hint={EMAIL_HINT}>
          <input type="email" autoComplete="email" maxLength={254} value={form.email} onChange={set('email')} />
        </Field>
        <Field label="Display name">
          <input autoComplete="name" maxLength={100} value={form.displayName} onChange={set('displayName')} />
        </Field>
        <Field label="Password" hint="12 to 256 characters. You choose it now; there is no one-time password to replace.">
          <input type="password" autoComplete="new-password" required minLength={12} maxLength={256} value={form.password} onChange={set('password')} />
        </Field>
        <Field label="Repeat password">
          <input type="password" autoComplete="new-password" required value={form.confirm} onChange={set('confirm')} />
        </Field>
        <Diagnostics error={issue ?? setupError(act.error)} />
        <button type="submit" className="primary" disabled={act.busy}>
          {act.busy && <Dots />}
          Create administrator and sign in
        </button>
      </form>
    </Page>
  );
}
