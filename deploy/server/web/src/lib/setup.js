// SPDX-License-Identifier: Apache-2.0
//
// The first-run setup screen's rules (docs/web-ui.md section 4, ADR 0062): what the two steps
// accept, and what a refused call means. Pure: no DOM, so node --test loads it.
//
// The server is the authority on every rule here and checks all of them again on POST /api/setup.
// These copies only save the operator a round trip.

// USERNAME is auth.UsernameRule: 1 to 64 of letters, digits, dots, underscores and hyphens.
const USERNAME = /^[A-Za-z0-9._-]{1,64}$/;
export const USERNAME_HINT = "Letters, digits, dots, underscores and hyphens, up to 64 characters. This is the name you sign in with.";

// EMAIL_HINT says why the field is worth filling in, since it is the one optional field that
// matters later.
export const EMAIL_HINT = 'For notifications, and so the accounts you add next can be linked to their own addresses.';

// tokenReady reports whether step 1 has something worth sending.
export const tokenReady = (token) => typeof token === 'string' && token.trim() !== '';

// accountIssue returns what is wrong with the step 2 form in one sentence, or null. The password
// length is left to the server: the sign-in policy holds the minimum and this screen has no session
// to read it with.
export function accountIssue(form) {
  const { username = '', email = '', displayName = '', password = '', confirm = '' } = form ?? {};
  if (!USERNAME.test(username)) return 'Check the username: ' + USERNAME_HINT.toLowerCase();
  if (email.length > 254) return 'The email address is too long.';
  if (displayName.length > 100) return 'The display name is too long.';
  if (password === '') return 'Choose a password.';
  if (password !== confirm) return 'The two passwords are not the same.';
  return null;
}

// claimBody is the body of POST /api/setup. The token is carried again, because it, and not the
// step 1 call, is what the server checks (R3).
export const claimBody = (token, form) => ({
  token: token.trim(),
  username: form.username.trim(),
  email: form.email.trim(),
  displayName: form.displayName.trim(),
  password: form.password,
});

// setupError turns a refused setup call into words. A 404 means the window shut: someone else
// finished the setup, or an administrator was made with bootstrap-admin, while this screen was
// open - and from then on there is nothing here to come back to, only the sign-in page.
export function setupError(err) {
  if (!err) return null;
  if (err.status === 404) return 'This server has already been set up. Sign in instead.';
  if (err.code === 'bad_token') return 'That is not the setup token. Check the server log, or ask for a new token.';
  if (err.status === 429) return 'Too many attempts. Wait one minute and try again.';
  if (err.status === 409) return 'That username is taken. Choose another.';
  return err;
}

// setupOver reports whether an error means the setup window is shut, so the screen sends the
// operator to the sign-in page rather than letting them fill the form in again.
export const setupOver = (err) => err?.status === 404;
