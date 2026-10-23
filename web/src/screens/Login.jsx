// SPDX-License-Identifier: Apache-2.0
//
// Login and Choose a password (docs/web-ui.md section 4). Both sit outside the shell.
// Login props: onSignedIn(user), called with the login answer's user.
// ChoosePassword props: onDone(), called once the one-time password is replaced.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { useAction } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { WORDMARK } from '../app.jsx';
import { PasswordForm } from './Account.jsx';

const LOGIN_ERRORS = {
  401: 'Wrong username or password.',
  429: 'Too many attempts. Wait one minute and try again.',
};

function Page({ title, children }) {
  return (
    <div className="page-alone">
      <header className="topbar">
        <span className="wordmark">{WORDMARK}</span>
      </header>
      <main>
        <h1>{title}</h1>
        <div className="sheet narrow">
          <div className="panel">{children}</div>
        </div>
      </main>
    </div>
  );
}

export default function Login({ onSignedIn }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const act = useAction();
  const submit = async (e) => {
    e.preventDefault();
    const res = await act.run(() => api('/api/auth/login', { method: 'POST', body: { username, password } }));
    if (res) onSignedIn(res.value.user);
  };
  return (
    <Page title="Sign in">
      <form onSubmit={submit}>
        <Field label="Username">
          <input autoComplete="username" required autoFocus value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label="Password">
          <input type="password" autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <Diagnostics error={act.error && (LOGIN_ERRORS[act.error.status] ?? act.error)} />
        <button type="submit" className="primary" disabled={act.busy}>
          Sign in
        </button>
      </form>
    </Page>
  );
}

export function ChoosePassword({ onDone }) {
  return (
    <Page title="Choose a password">
      <p>Your account has a one-time password. Choose your own password to continue.</p>
      <PasswordForm submitLabel="Save password" onDone={onDone} />
    </Page>
  );
}
