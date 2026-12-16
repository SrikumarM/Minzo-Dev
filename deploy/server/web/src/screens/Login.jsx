// SPDX-License-Identifier: Apache-2.0
//
// Login, the second-factor code step, Choose a password and Set up two-step sign-in (docs/web-ui.md
// section 4, ADR 0048). All sit outside the shell.
// Login props: onSignedIn(user), called with the login answer's user.
// ChoosePassword props: me (the account; a single sign-on session is not asked for the one-time
// password), onDone(), called once the one-time password is replaced.
// SetUpTwoStep props: onDone(), called once a second factor is confirmed.
// Design: the single sign-on buttons come first when a provider is enabled, because that is how
// most people sign in then; the password form follows under a quiet rule as the local way in.
import { useEffect, useState } from 'react';
import { api } from '../lib/api.js';
import { useAction } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { BRAND } from '../app.jsx';
import { useIdentity } from '../lib/identity.js';
import { CodePair, EnrolTwoStep, PasswordForm } from './Account.jsx';

const LOGIN_ERRORS = {
  401: 'Username or password does not match. Check both and try again.',
  429: 'Too many attempts. Wait one minute and try again.',
};

// ssoOnly tells someone without a local password where to sign in, naming the button when there is one.
const ssoOnly = (providers) =>
  providers.length === 0
    ? 'Your account uses single sign-on, which is not set up here now. Ask an administrator.'
    : `Your account has no local password. Use ${providers.length === 1 ? `the “${providers[0].label}” button` : 'a single sign-on button'} above.`;

// The codes GET /api/auth/oidc/callback puts in ?sso_error, in plain words.
const SSO_ERRORS = {
  expired: 'The sign-in took too long or was started in another tab. Try again.',
  denied: 'The sign-in provider did not let you in. Try again, or ask an administrator.',
  provider: 'The sign-in provider could not be reached or refused the request. Try again, or ask an administrator.',
  token: 'The sign-in provider sent an answer that did not pass the checks. Ask an administrator to check the provider settings.',
  domain: 'Your email address is not in a domain allowed to sign in here.',
  no_account: 'There is no account for you here yet. Ask an administrator to create one.',
  disabled: 'Your account is disabled. Ask an administrator.',
  not_allowed: 'Your account does not use single sign-on. Sign in with your username and password.',
  internal: 'Something went wrong on the server. Try again.',
};

// What the product is, in three lines, for the panel beside the form.
const POINTS = [
  ['Pipelines as YAML', 'Stages, jobs and approvals, kept in your own repositories.'],
  ['Your agents, your machines', 'Jobs run on the Linux and Windows agents you register.'],
  ['Every run on record', 'Logs, artifacts, test results and an audit trail in one place.'],
];

// Page is the split card outside the shell: the form on the left, the product on the right; on a
// phone the product panel drops under the form. The first-run setup screen wears it too (ADR 0062).
export function Page({ title, children }) {
  const { appName, logoUrl } = useIdentity();
  return (
    <main className="grid min-h-[calc(100dvh/var(--zoom))] place-items-center bg-fog px-4 py-10">
      <div className="grid w-full max-w-[1040px] overflow-hidden rounded-[22px] border border-rule bg-panel shadow-toast shell:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
        <section className="flex flex-col justify-center px-7 py-10 sm:px-12 sm:py-14 [&_form>button]:mt-1 [&_form>button]:w-full [&>p]:mb-4 [&>p]:text-ink-2">
          <p className={`${BRAND} mb-8 !px-0`}>
            {logoUrl ? <img src={logoUrl} alt="" className="size-[22px] rounded-[5px] object-cover" /> : <Glyph name="mark" />}
            {appName}
          </p>
          <p className="!mb-2 text-xs font-bold tracking-[0.2em] !text-live uppercase">Self-hosted CI/CD</p>
          <h1 className="mb-6 text-[30px] leading-tight font-extrabold tracking-[-0.015em] font-stretch-[116%]">{title}</h1>
          {children}
        </section>
        <aside className="relative isolate flex flex-col justify-end overflow-hidden bg-log px-8 py-10 text-log-ink sm:px-12 sm:py-14" aria-label={`About ${appName}`}>
          {/* rings drawn behind the text, as pipeline stages radiating out */}
          <div aria-hidden="true" className="absolute -top-24 -right-24 -z-10 size-[420px] rounded-full border border-log-ink/15" />
          <div aria-hidden="true" className="absolute -top-8 -right-8 -z-10 size-[290px] rounded-full border border-log-ink/15" />
          <div aria-hidden="true" className="absolute top-8 right-8 -z-10 size-[160px] rounded-full border border-log-ink/20" />
          <p className="mb-3 text-xs font-bold tracking-[0.2em] text-log-dim uppercase">{appName}</p>
          <p className="mb-4 text-[34px] leading-[1.08] font-extrabold tracking-[-0.02em] font-stretch-[116%] max-sm:text-[28px]">Build, test and deploy on hardware you own.</p>
          <p className="mb-8 max-w-[44ch] text-log-dim">One place to run your pipelines, watch every job live and release with approvals.</p>
          <ul className="grid gap-4">
            {POINTS.map(([head, text]) => (
              <li key={head} className="flex gap-3">
                <span aria-hidden="true" className="mt-1.5 size-2.5 shrink-0 rounded-full bg-ok" />
                <span>
                  <b className="block font-semibold">{head}</b>
                  <span className="text-sm text-log-dim">{text}</span>
                </span>
              </li>
            ))}
          </ul>
        </aside>
      </div>
    </main>
  );
}

const refusal = (e, providers) => {
  if (e.code === 'sso_only') return ssoOnly(providers);
  return e.code === 'one_time_password_expired' ? e.message : (LOGIN_ERRORS[e.status] ?? e);
};

export default function Login({ onSignedIn }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [pending, setPending] = useState(null); // the token of the code step
  const [providers, setProviders] = useState([]);
  const [setupNeeded, setSetupNeeded] = useState(false);
  const act = useAction();
  const sso = useAction();
  const query = new URLSearchParams(location.search);
  const ssoError = SSO_ERRORS[query.get('sso_error')] ?? (query.get('sso_error') ? SSO_ERRORS.internal : null);

  useEffect(() => {
    api('/api/auth/sso')
      .then((r) => setProviders(r.providers))
      .catch(() => {}); // an older server or a failure leaves the password form alone
    // 200 only on an install with no administrator yet, which is the only time there is anything to
    // offer; the 404 of every other install is the normal answer and changes nothing (ADR 0062).
    api('/api/setup')
      .then(() => setSetupNeeded(true))
      .catch(() => {});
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
    const res = await sso.run(() => api(`/api/auth/oidc/${p.id}/start`, { method: 'POST', body: { next: query.get('next') ?? '' } }), p.id);
    if (res) location.assign(res.value.url);
  };
  return (
    <Page title="Sign in">
      {setupNeeded && (
        <div className="mb-5 rounded-xl border border-rule bg-fog px-4 py-3">
          <b className="block font-semibold">Set up this server</b>
          <p className="mb-3 text-sm text-ink-2">
            Nobody administers this install yet. Create the first administrator with the setup token from the server log.
          </p>
          <a className="button inline-block" href="/signup">Create the first administrator</a>
        </div>
      )}
      {providers.length > 0 && (
        <div className="mb-5 flex flex-col gap-2">
          {providers.map((p) => (
            <button key={p.id} type="button" className="w-full" disabled={sso.busy} onClick={() => start(p)}>
              {sso.busy === p.id && <Dots />}
              {p.label}
            </button>
          ))}
          <Diagnostics error={sso.error} />
          <p className="mt-3 flex items-center gap-3 text-sm text-ink-2 before:h-px before:flex-1 before:bg-rule after:h-px after:flex-1 after:bg-rule">or with a local account</p>
        </div>
      )}
      <Diagnostics error={act.error ? null : ssoError} />
      <form onSubmit={submit}>
        <Field label="Username">
          <input autoComplete="username" required autoFocus={providers.length === 0} value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label="Password">
          <input type="password" autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <Diagnostics error={act.error && refusal(act.error, providers)} />
        <button type="submit" className="primary" disabled={act.busy}>
          {act.busy && <Dots />}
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
        <p>Open your authenticator app and type the 6-digit code it shows for Minzo Dev. Lost the device? Type one of your recovery codes instead.</p>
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
              {act.busy && <Dots />}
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

export function ChoosePassword({ me, onDone }) {
  const sso = me.sessionVia === 'oidc';
  return (
    <Page title="Choose a password">
      <p>
        {sso
          ? 'You signed in with single sign-on. Your account also has a local password: choose your own to continue.'
          : 'Your account has a one-time password. Choose your own password to continue.'}
      </p>
      <PasswordForm submitLabel="Save password" noCurrent={sso} onDone={onDone} />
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
