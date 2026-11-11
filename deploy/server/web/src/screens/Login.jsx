// SPDX-License-Identifier: Apache-2.0
//
// Login, the second-factor code step, Choose a password and Set up two-step sign-in (docs/web-ui.md
// section 4, ADR 0048). All sit outside the shell.
// Login props: onSignedIn(user), called with the login answer's user.
// ChoosePassword props: onDone(), called once the one-time password is replaced.
// SetUpTwoStep props: onDone(), called once a second factor is confirmed.
// Design: the single sign-on buttons come first when a provider is enabled, because that is how
// most people sign in then; the password form follows under a quiet rule as the local way in.
import { useEffect, useState } from 'react';
import { api } from '../lib/api.js';
import { useAction } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { BRAND, WORDMARK } from '../app.jsx';
import { CodePair, EnrolTwoStep, PasswordForm } from './Account.jsx';

const LOGIN_ERRORS = {
  401: 'Wrong username or password.',
  429: 'Too many attempts. Wait one minute and try again.',
};

// The codes GET /api/auth/oidc/callback puts in ?sso_error, in plain words.
export const SSO_ERRORS = {
  expired: 'The sign-in took too long or was started in another tab. Try again.',
  denied: 'The sign-in provider did not let you in. Try again, or ask an administrator.',
  provider: 'The sign-in provider could not be reached or refused the request. Try again, or ask an administrator.',
  token: 'The sign-in provider sent an answer that did not pass the checks. Ask an administrator to check the provider settings.',
  domain: 'Your email address is not in a domain allowed to sign in here.',
  no_account: 'There is no account for you here yet. Ask an administrator to create one.',
  disabled: 'Your account is disabled. Ask an administrator.',
  internal: 'Something went wrong on the server. Try again.',
};

// Page is the one centred column outside the shell: the product, then the form on its panel.
function Page({ title, children }) {
  return (
    <main className="flex min-h-dvh flex-col items-center justify-center gap-6 bg-fog px-4 py-12">
      <p className={BRAND}>
        <Glyph name="mark" />
        {WORDMARK}
      </p>
      <div className="w-full max-w-[400px] rounded-panel border border-rule bg-panel px-6 pt-6 pb-7 shadow-toast [&_form>button]:mt-1 [&_form>button]:w-full [&>p]:mb-4 [&>p]:text-ink-2">
        <h1 className="mb-5 text-[26px] leading-tight font-extrabold tracking-[-0.015em] font-stretch-[116%]">{title}</h1>
        {children}
      </div>
    </main>
  );
}

export default function Login({ onSignedIn }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [pending, setPending] = useState(null); // the token of the code step
  const [providers, setProviders] = useState([]);
  const act = useAction();
  const sso = useAction();
  const query = new URLSearchParams(location.search);
  const ssoError = SSO_ERRORS[query.get('sso_error')] ?? (query.get('sso_error') ? SSO_ERRORS.internal : null);

  useEffect(() => {
    api('/api/auth/sso')
      .then((r) => setProviders(r.providers))
      .catch(() => {}); // an older server or a failure leaves the password form alone
  }, []);

  if (pending) return <CodeStep token={pending} onSignedIn={onSignedIn} onRestart={() => setPending(null)} />;

  const submit = async (e) => {
    e.preventDefault();
    const res = await act.run(() => api('/api/auth/login', { method: 'POST', body: { username, password } }));
    if (!res) return;
    if (res.value.mfaRequired) setPending(res.value.mfaToken);
    else onSignedIn(res.value.user);
  };
  const start = async (p) => {
    const res = await sso.run(() => api(`/api/auth/oidc/${p.id}/start`, { method: 'POST', body: { next: query.get('next') ?? '' } }));
    if (res) location.assign(res.value.url);
  };
  return (
    <Page title="Sign in">
      {providers.length > 0 && (
        <div className="mb-5 flex flex-col gap-2">
          {providers.map((p) => (
            <button key={p.id} type="button" className="w-full" disabled={sso.busy} onClick={() => start(p)}>
              {p.label}
            </button>
          ))}
          <Diagnostics error={sso.error} />
          <p className="mt-3 flex items-center gap-3 text-sm text-ink-2 before:h-px before:flex-1 before:bg-rule after:h-px after:flex-1 after:bg-rule">or with a local account</p>
        </div>
      )}
      <Diagnostics error={ssoError} />
      <form onSubmit={submit}>
        <Field label="Username">
          <input autoComplete="username" required autoFocus={providers.length === 0} value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label="Password">
          <input type="password" autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <Diagnostics error={act.error && (act.error.code === 'sso_required' ? act.error.message : (LOGIN_ERRORS[act.error.status] ?? act.error))} />
        <button type="submit" className="primary" disabled={act.busy}>
          Sign in
        </button>
      </form>
    </Page>
  );
}

// CodeStep asks for the authenticator code, or a recovery code, after a right password. After a
// refused code it offers a resync: two codes in a row, for an app whose clock is off (ADR 0051).
function CodeStep({ token, onSignedIn, onRestart }) {
  const [code, setCode] = useState('');
  const [pair, setPair] = useState(null); // { code1, code2 } while resyncing
  const act = useAction();
  const expired = act.error?.code === 'mfa_expired';
  const submit = async (e) => {
    e.preventDefault();
    const body = pair ? { token, code: pair.code1, code2: pair.code2 } : { token, code: code.trim() };
    const res = await act.run(() => api('/api/auth/mfa', { method: 'POST', body }));
    if (res) onSignedIn(res.value.user);
  };
  const refused = act.error?.status === 401 && !expired;
  return (
    <Page title={pair ? 'Resync your app' : 'Enter your code'}>
      {pair ? (
        <p>Type the code your authenticator app shows now, wait for it to change, then type the next one. The server finds how far the app's clock is off, up to 10 minutes.</p>
      ) : (
        <p>Open your authenticator app and type the 6-digit code it shows for AgentHall. Lost the device? Type one of your recovery codes instead.</p>
      )}
      <form onSubmit={submit}>
        {pair ? (
          <CodePair {...pair} onChange={setPair} />
        ) : (
          <Field label="Code">
            <input autoComplete="one-time-code" inputMode="text" required autoFocus spellCheck={false} maxLength={32} value={code} onChange={(e) => setCode(e.target.value)} />
          </Field>
        )}
        <Diagnostics error={act.error && (expired ? 'The sign-in has expired. Enter your password again.' : refused ? (pair ? 'Those codes do not fit. Type two new codes in a row.' : 'Wrong or already used code. Wait for the next code and try again.') : (LOGIN_ERRORS[act.error.status] ?? act.error))} />
        {expired ? (
          <button type="button" className="primary" onClick={onRestart}>
            Back to sign in
          </button>
        ) : (
          <span className="flex flex-wrap gap-2">
            <button type="submit" className="primary" disabled={act.busy}>
              {pair ? 'Resync and sign in' : 'Verify code'}
            </button>
            {pair && (
              <button
                type="button"
                onClick={() => {
                  act.clear();
                  setPair(null);
                }}
              >
                Back
              </button>
            )}
            {refused && !pair && (
              <button
                type="button"
                onClick={() => {
                  act.clear();
                  setPair({ code1: '', code2: '' });
                }}
              >
                Resync
              </button>
            )}
          </span>
        )}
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

export function SetUpTwoStep({ onDone }) {
  return (
    <Page title="Set up two-step sign-in">
      <p>An administrator requires a second sign-in step for local accounts. Set it up to continue.</p>
      <EnrolTwoStep onDone={onDone} />
    </Page>
  );
}
