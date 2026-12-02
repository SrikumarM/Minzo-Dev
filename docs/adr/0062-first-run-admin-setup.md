# ADR 0062: Set the first administrator up in the browser

> Status: Proposed 2026-12-02. Builds on [ADR 0012](0012-sessions-tokens-and-route-permissions.md) (sessions, route permissions and the bootstrap advisory lock), [ADR 0022](0022-roles-own-scope-robots-audit-chain-and-guide.md) (the last-Admin rule and `CountEnabledGlobalAdmins`) and [ADR 0057](0057-sign-in-screen-and-policy.md) (the sign-in policy the password is checked against).

**Status:** Proposed (2026-12-02)

## Context

Until now the first administrator of an install could only be made on the server host:

```
minzo-server bootstrap-admin --username alice
```

The command mints a one-time password, makes or re-enables the user as an enabled global Admin inside a transaction holding `store.XactLock(ctx, tx, store.LockBootstrap)`, and prints only the password, so a script can capture it. It refuses while an enabled global Admin exists unless `--force` is passed.

That is a sound recovery tool and a poor first-run experience:

- It needs a shell on the server host, and it needs the operator to know the command exists. For a container or a managed deployment that is friction.
- The one-time password forces an immediate password change, so whoever installs the platform chooses a password twice.
- It can set only a username. Email and display name are left empty, although the account-creation form everywhere else in the product collects them.

The guard that matters already exists and is right: `CountEnabledGlobalAdmins` under `LockBootstrap`. Any second way to make the first administrator has to reuse that guard rather than invent one beside it.

### What this does not deliver

The request came with a reason: single sign-on hands over an id and an email, so collecting an email at signup should let the first administrator sign in through a provider. That is only half true, and the decision below does not rest on the other half.

`ssoNewUser` links a verified email to an existing account only when the account is neither privileged nor protected by a second factor - deliberately, so that no one takes over an administrator by claiming their address. The first administrator is a global Admin by definition, so an email collected here will **not** make single sign-on adopt the account. The administrator must link an identity on purpose once a provider is configured. Collecting the email is still worth it (notifications, audit legibility, and every account this administrator creates next), but admin SSO auto-linking would be a change to that refusal rule, weakening a protection that exists today, and needs an ADR of its own.

## Decision

Add a first-run setup flow in the browser, and **keep `bootstrap-admin`, `--force` included**, as the recovery path.

### The token

At start, inside `LockBootstrap`:

1. An enabled global Admin exists: do nothing. No token, no log line, and the routes below are `404`.
2. Otherwise reuse the newest unused, unexpired token if there is one.
3. Otherwise mint one with `auth.NewToken()`, store only its SHA-256, and log the value once on a line of its own.

**Reuse rather than rotate on restart.** A restart loop, or a second replica, that rotated would print a different value every few seconds and the operator would chase it. `LockBootstrap` makes minting race-free across replicas, so two servers starting together agree on one token.

**24 hours** (`auth.SetupTokenTTL`). An install that sat unclaimed for a day mints a new token on its next start, which bounds how long a token scraped from a shipped log file is worth anything. The constant lives with the other auth constants, not in the settings, until an operator asks to tune it.

The value is shown in two places, because logs are not always reachable:

- one `INFO` line at start, alone on the line so it survives log shipping;
- `<MZ_STATE_DIR>/setup-token`, mode `0600`, deleted the moment the token is claimed.

A later start that reuses a live token repeats the pointer to `/signup` but **not** the value: every extra copy in the logs is another place to read it from.

`MZ_STATE_DIR` is new, defaulting to `/var/lib/minzo`. The settings had `MZ_AGENT_DIR`, `MZ_GIT_CACHE_DIR` and `MZ_BACKUP_DIR` but no general place for the small files the server writes for an operator to read. A host where that folder is missing or read-only gets a warning, not a refusal to start: the log line is still there.

`minzo-server setup-token` prints the current token, and `setup-token --rotate` expires it and mints a new one. Both refuse once an enabled global Admin exists. Without them, an operator who missed the one log line and cannot read the file would wait up to 24 hours, or fall back to the very command this change exists to avoid.

**Only the hash is stored, so `setup-token` can only read the value back out of the file.** When the file is gone - a container with no persistent volume - the command says so and names `--rotate`. Sealing the token so it could be decrypted would turn a hash into a recoverable secret, which is a worse trade than one extra command.

### The routes

| Method | Path | Auth | Body | Answers |
|---|---|---|---|---|
| `GET` | `/api/setup` | none | - | `200 {"required": true}` or `404` |
| `POST` | `/api/setup/verify` | none | `{token}` | `204`, `401 bad_token`, `429 rate_limited` |
| `POST` | `/api/setup` | none | `{token, username, email, displayName, password}` | `200` the sign-in body, or `401`, `400`, `404`, `409`, `429` |

Each answers **`404`** - not `403` - while an enabled global Admin exists, so the route's existence says nothing about the install. That check runs first in every handler, before the body is read and before the rate limit counts an attempt: a set-up install answers `404` and records nothing.

`GET /api/setup` is what lets the sign-in screen offer the setup link, so the operator does not have to guess the address. `POST /api/setup/verify` exists only so the screen can fail fast on a wrong token; **it is not the security boundary.** The claim carries the token again and re-checks everything.

Both `POST`s are rate limited through the login limiter, on the client address alone, since there is no username yet. The token carries 256 random bits, so guessing is not the threat; the limit is there so an unclaimed install is not a free hashing oracle.

### The claim is one transaction

`POST /api/setup`, inside `store.InTx` holding `LockBootstrap`:

1. Re-read `CountEnabledGlobalAdmins`. Non-zero is `404`: the window shut while the form was open.
2. Re-read the token row and compare `subtle.ConstantTimeCompare` against `auth.Hash(token)`. Missing, expired or used is `401 bad_token`.
3. `store.CreateUser(..., mustChange: false)`. The operator chose this password; forcing a change is the dance this change exists to remove.
4. `store.ReplaceRoles` to a single global `admin` assignment.
5. Mark the token used, open the session, and write an `auth.setup_admin` audit row with the new user as actor - there is no other actor it could have.

Steps 1 and 2 inside the lock are what make the routes safe to leave open with no session of their own: two browsers, or a browser racing `bootstrap-admin`, cannot both win. **No separate setup session is needed**, which is why the token is carried again rather than exchanged for one.

The password is checked against the sign-in policy, like every other password. On a fresh install the policy is at its defaults; a restored install that somehow has no administrator keeps whatever policy it was restored with. If that policy requires a second factor, the new account signs in and the shell sends it straight to enrolment, because `mfaDue` already covers "the setting is on and this account has no factor" and the enrolment routes stay open to such a caller. Nobody is locked out by claiming an install under `require_mfa`.

### The screen

`/signup`, outside the shell like `/login`, in two steps: the token, then the account (username and password required; email encouraged with a line saying why; display name optional). The token lives in component state only - never in storage, never in the address. `safeNext` refuses `/signup` as a landing target, the way it refuses `/login`. On success the server has opened the session, so the screen hands over to the shell's own session load and lands wherever an administrator lands - which is also what routes the account to enrolment when the policy asks for it.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Keep `bootstrap-admin` only | None | Does not answer the request: needs host shell access, collects no email or display name, and makes the operator choose a password twice. |
| Environment-seeded admin (`MZ_ADMIN_USERNAME` / `MZ_ADMIN_PASSWORD`) | Low | Puts a password in the environment, where it reaches process listings, crash dumps and orchestrator state, and offers no interactive path. A genuinely good **additional** path for unattended installs; worth its own change. |
| Exchange the token for a short-lived setup session | Medium | A second credential kind, with its own expiry and storage, to protect a window that `LockBootstrap` already closes atomically. Carrying the token on the one call that matters is less to get wrong. |
| Seal the token so `setup-token` can decrypt it | Low | Turns a one-way hash into a recoverable secret, for the convenience of not running `--rotate`. |

## Consequences

**Easier:** an install is set up from the browser, in one pass, with every field collected and no password to replace. No shell on the server host, which is what a container deployment wanted.

**Harder / to watch:**

- **There is new unauthenticated surface**, and its correctness rests entirely on one condition. The `404` guard is re-checked inside the claim transaction and is the first thing the tests assert. Any install that already has an administrator serving anything but `404` on a setup route is a rollback trigger.
- **A restored install with no administrator can be claimed by whoever reaches it first.** This is the same exposure `bootstrap-admin` has always had on such a host, but now it can be taken over the network rather than from a shell. The restore runbook says to claim it immediately; [backup-and-restore.md](../backup-and-restore.md) carries that line.
- **The token reaches the operator through the log or a file**, so both are worth the same care as any other credential: 24-hour expiry, single use, the window shuts on the first claim, mode `0600`, deleted when claimed.
- **The admin SSO expectation above is not met** by this change. Said once here so it is not discovered later.

## Documentation to update

- [api/rest.md](../api/rest.md) - the three routes. A route without its row fails a Go test.
- [rbac.md](../rbac.md) - these routes are outside RBAC by design, and why.
- [security.md](../security.md) - the token in the credential table, and its lifecycle (re-copy into `deploy/server/docs/`, `diff -q`).
- [configuration.md](../configuration.md) - `MZ_STATE_DIR`, the token file and the `setup-token` command (same re-copy).
- [web-ui.md](../web-ui.md) - the `/signup` screen in the sign-in section.
- [backup-and-restore.md](../backup-and-restore.md) - claim a restored install that has no administrator at once.
- [README.md](../../README.md) - the install steps open `/signup` instead of running a command.

## Verification (when built)

- Every setup route answers `404` on an install that has an administrator, and the startup logs no token and writes no file.
- A fresh database logs the token once, writes the file `0600`, and reuses the same token across a restart.
- Two concurrent claims: exactly one `200`, and exactly one administrator afterwards.
- A claimed or expired token is refused, and the token file is gone after the claim.
- `bootstrap-admin` and `bootstrap-admin --force` behave exactly as before.
