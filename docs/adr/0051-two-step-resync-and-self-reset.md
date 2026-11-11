# ADR 0051: Resync and reset of two-step sign-in

> Status: Accepted 2026-11-11.

ADR 0048 accepts a TOTP code from one 30-second step before or after the server's clock. A phone
whose clock is off by more than that is refused for good, and the only fix was to turn the factor
off, which "Require two-step sign-in" forbids, or to ask an admin for a reset. A user with a lost
or replaced phone also had no way to start over without an admin.

## Decision

- **Resync.** The user types two codes in a row: the one the app shows now and the next one. The
  server looks at every step within 20 steps (10 minutes) of its clock and finds the one offset
  where the first code matches the step before and the second code matches the step itself. It
  stores the offset in `user_mfa.offset_steps` (migration 0033, bounded to -20..20). From then on a
  code is checked at the server's step plus the offset, one step either way. No fit, or more than
  one, is refused. Every candidate is compared in constant time.
- **Replay.** `last_step` stays in the device's steps. The resync is one conditional update that
  stores the offset and the second code's step only when the first code's step is later than
  `last_step`, so used codes never resync. A device clock set back must wait until it passes the
  last accepted step (TD-285).
- Resync is offered in three places, all counting against the same login limits as a password:
  - My account: `POST /api/me/mfa/resync`, audit `user.mfa_resync`.
  - The sign-in code step: `POST /api/auth/mfa` with `code` and `code2`, only with the sealed
    pending token of a right password. It signs in on success; audit `auth.login` with
    `"mfa": "resync"`, or `auth.mfa_failed`.
  - An admin with `users.resetpassword`, with the guards of a password reset, types the codes the
    user reads out: `POST /api/users/{id}/mfa-resync`, audit `user.mfa_resync` with the admin as
    actor. Every attempt counts against the user's limits.
- **Self reset.** `POST /api/me/mfa/reset` needs the current password and a current code or an
  unused recovery code. The password is checked first, so a wrong password spends no code. It
  removes the secret and the recovery codes, ends the user's other sessions, and is allowed while
  "Require two-step sign-in" is on: the user then goes straight to set-up. Audit
  `user.mfa_self_reset`. A user with the device lost signs in with a recovery code and resets;
  a user with no codes asks an admin.
- **Admin reset** (ADR 0048) now also ends the user's sessions.
- **Own account.** The admin resync and reset refuse the caller's own factor
  (`409 own_account`): they skip the password and code, so a stolen admin session could otherwise
  drop the admin's factor. Admins use My account like everyone else. A sole admin with no device
  and no recovery codes recovers as the README describes: `bootstrap-admin --username recovery
  --force` on the server host creates a fresh Admin, who resets the others.
- A wrong code on a signed-in route answers `400 bad_code`, not 401: a 401 clears the session
  cookie, so a typo would sign the caller out. `DELETE /api/me/mfa` changes the same way. The
  sign-in route keeps 401.
- A new set-up starts with offset 0.
- A pair of codes not yet used stays good for a resync for up to 10 minutes, against 90 seconds
  for a sign-in code. Accepted: every resync route already needs the password (the sealed pending
  token) or a live session, and guessing a pair is about 41 in 10^12 per attempt under the login
  limits.

## Options considered

- **A wider fixed window for every check.** Refused: each extra step makes a guessed code more
  likely to pass, for every user, all the time. The offset widens nothing.
- **Learning the drift from each accepted code.** Refused: it only follows slow drift within the
  one-step window and cannot recover a clock already outside it.
- **Allowing a resync to move backwards.** Refused for now: a code at or before the last accepted
  step would then be accepted again, which is the replay the step check exists to stop.
- **A separate sign-in route for resync.** One route keeps the token, fingerprint, limit, audit and
  session code in one place.

## Consequences

- One migration, one column with a constant default and a check over a small table.
- Three routes and a second-code field on `/api/auth/mfa`. The admin reset ends sessions, which
  changes what the reset user sees next: a sign-in page rather than set-up.
- A device clock set back after a resync, including a phone that corrects its own clock, is
  refused until real time passes the last accepted step, at most about 10 minutes. A recovery code
  and a reset are the way out sooner (TD-285).
