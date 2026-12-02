---
title: First-run admin setup and connection entry points - Plan
type: feat
date: 2026-12-02
topic: first-run-setup-and-connection-entry-points
artifact_contract: ce-unified-plan/v1
product_contract_source: engineering skills (system-design, architecture, testing-strategy, deploy-checklist)
execution: code
---

# First-run admin setup and connection entry points - Plan

## Goal Capsule

- **Objective:** Two unrelated changes the user asked for in one session. **A.** Replace the
  shell-only `bootstrap-admin` command with a first-run web setup: a fresh deployment mints a
  setup token, prints it once, and `/signup` turns that token into the first global Admin, who
  then adds everyone else. **B.** In the pipeline wizard and the Connections screen, make adding
  a connection one plain link instead of a dropdown, let the `ms-git-repos` kind show the name
  the server already has for it, and move the "Which kind do I need?" help into its own page that
  opens in a new tab.
- **Means:** For A, one migration, one table, three unauthenticated routes that exist only while
  the install has no enabled global Admin, and a two-step screen. For B, deletions: the web UI
  stops holding its own copy of the kind labels and reads them from `/api/connection-kinds`,
  which already serves them.
- **Authority:** R-IDs below win on behaviour. `docs/TRADEMARKS.md` wins on naming and is
  enforced by a test, not by review. `docs/rbac.md` and `docs/api/rest.md` are checked by Go
  tests against the code, so a route without its row fails the build.
- **Status:** proposed. This repository is docs-first and core work waits for approval, so
  nothing here is implemented yet.

## Problem Frame

The user's words, quoted:

> **Change 1:** current signup logic is looks un populer method. can we change to different
> method like once fresh deployment time generate randome secret token and show, url/signup open
> this url ask that secret token once put that token validate then open actual signup page here
> ask username,password,email,.. what are possible data can ask to users ask then register that
> first admin users later this user can add other users rest logic is same. why i need this
> becasue in SSO login there give id, email something right

> **Change 2:** for change to in pipeline, more option remove from current place move to top and
> change to add new connection. don't give dropdown just navigate/redirect to connection page
> that's all. and in connection ms-git-repo dedicated only for [the host product] then rename for [the
> host product] something like that and kind don't give dropdown open new webpage tab there show
> details infromation about kind becasue in future i'll add more connection thats why

One clarification was asked and answered. For the Kind field the user chose **keep the select,
link out for help**: the dropdown stays, and only the "Which kind do I need?" expander becomes a
link that opens a kinds reference in a new browser tab.

---

# Part A - First-run admin setup

## A1. Context

Today the first administrator is created by a command on the server host:

```
minzo-server bootstrap-admin --username alice
```

`internal/server/cli/bootstrap.go` mints a one-time password with `auth.OneTimePassword()`, makes
or re-enables the user as an enabled global Admin inside a transaction held by
`store.XactLock(ctx, tx, store.LockBootstrap)`, and prints only the password to stdout so a
script can capture it. It refuses to run while an enabled global Admin exists unless `--force` is
passed. The new account gets `must_change_password = true`.

The forces at play:

- Whoever installs the platform needs a shell on the server host and needs to know the command
  exists. For a container or a managed deployment that is friction the user judges unacceptable.
- The one-time password forces an immediate password change, so the operator does the work twice.
- `bootstrap-admin` can only set a username. Email and display name are left empty, and the user
  wants them collected at the point the account is made.
- The guard that matters already exists and is correct: `CountEnabledGlobalAdmins` under
  `LockBootstrap`. Any new path must reuse it rather than invent a second one.

### A1.1 The stated reason, checked

The user's reason is single sign-on: *"in SSO login there give id, email something right"*. This
is only half true for an administrator, and the plan should not be built on the other half.

`ssoUser` in `internal/server/api/sso.go` resolves a verified ID token by looking up the identity
on `(issuer, sub)`. When no identity is linked and the provider has `LinkByEmail` set, `ssoNewUser`
looks the user up by verified email - and then **refuses the link when the account is privileged
or has MFA**:

> Never take over a privileged or MFA-protected account by an email match alone. [...] Such an
> account must link an identity deliberately, not by a claimed email.

The first admin is by definition a global Admin, so an email collected at signup will **not**
cause single sign-on to adopt that account automatically. The admin has to link their identity
deliberately once a provider is configured.

Collecting email is still worth doing - notifications, audit legibility, and every non-admin user
this admin later creates does benefit from email linking. But the plan states plainly that it does
not deliver admin SSO auto-linking on its own. **Open question for the user:** if the goal really
is "sign in to the first admin account with SSO", that is a separate change to the link-refusal
rule and should be its own ADR, because it deliberately weakens a protection that exists today.

## A2. Options considered

### Option A: keep the CLI only (status quo)

| Dimension | Assessment |
|---|---|
| Complexity | None |
| Cost | None |
| Scalability | Fine |
| Team familiarity | Highest |

**Pros:** no new unauthenticated surface at all; already tested; already documented.
**Cons:** does not answer the request; needs host shell access; collects no email or display name.

### Option B: first-run web setup token (**chosen**)

| Dimension | Assessment |
|---|---|
| Complexity | Medium - one table, three routes, one screen |
| Cost | One migration; a small amount of new unauthenticated surface |
| Scalability | Irrelevant, the window is one account on a fresh install |
| Team familiarity | High - every primitive already exists in the repo |

**Pros:** matches the first-run unlock pattern operators already know from other self-hosted
tools; collects every field at once; no password change dance; the operator never leaves the
browser. **Cons:** adds unauthenticated routes, so the guard has to be exactly right; the token
has to reach the operator somehow, which means logs or a file.

### Option C: environment-seeded admin (`MZ_ADMIN_USERNAME` / `MZ_ADMIN_PASSWORD`)

| Dimension | Assessment |
|---|---|
| Complexity | Low |
| Cost | Low |
| Scalability | Fine |
| Team familiarity | High |

**Pros:** no new HTTP surface at all; good for automated provisioning.
**Cons:** puts a password in the environment, where it reaches process listings, crash dumps and
orchestrator state; no interactive path, so it does not answer the request either.

### Trade-off analysis

Option C is a genuinely good *additional* path for unattended installs and should be considered
later, but it does not solve the stated problem. The real choice is A versus B, and that choice
reduces to one question: is the new unauthenticated surface acceptable?

It is, because the surface can be made to vanish. The routes return `404` whenever an enabled
global Admin exists, which on any install past its first ten minutes is always. The window is
genuinely closed, not merely guarded - and the closing condition is the same `last_admin` rule the
platform already relies on to guarantee an admin always exists.

## A3. Decision

Add a first-run setup flow, keep `bootstrap-admin` as the recovery path.

### R1 - The setup token

On server start, inside `store.XactLock(ctx, tx, store.LockBootstrap)`:

1. If `CountEnabledGlobalAdmins(ctx, tx) > 0`, do nothing. No token, no log line.
2. Otherwise read the current unexpired, unused token. If one exists, reuse it.
3. Otherwise mint one with `auth.NewToken()`, store only the hash, and log the value once at
   `INFO` on a line of its own.

**Reuse rather than rotate on restart.** A restart loop or a second instance that rotated the
token would print a different value every few seconds and the operator would chase it. Reuse makes
the printed value stable for the life of the token. `LockBootstrap` makes minting race-free across
instances, so two servers starting together agree on one token.

**Expiry: 24 hours.** An unclaimed install that sat for a day re-mints on its next start. This
bounds how long a token scraped from a log file stays useful. The constant lives next to the other
auth constants, not in config, until someone asks for it to be tunable.

**Recovery, resolved.** Reuse-on-restart plus log-once would strand an operator who missed the
first log line and cannot read the file: they would wait up to 24 h or fall back to the very CLI
this change replaces. So the server also gets `minzo-server setup-token`, which prints the current
token, and `minzo-server setup-token --rotate`, which expires it and mints a new one. Both refuse
once an enabled global Admin exists. This keeps exactly one copy of the value in the logs while
leaving a deliberate way to read or replace it.

### R2 - Where the token is shown

Two places, because logs are not always reachable:

- One `INFO` line at startup, alone on the line so it survives log shipping:
  `first-run setup token: <value> - open /signup to create the first administrator`
- A file at `<state dir>/setup-token`, mode `0600`, deleted the moment the token is claimed.
  **Open decision:** `config.go` has no general data directory today, only `AgentDir`,
  `GitCacheDir` and `BackupDir` (`MZ_AGENT_DIR`, `MZ_GIT_CACHE_DIR`, defaults under
  `/var/lib/minzo/`). This needs either a new `MZ_STATE_DIR` defaulting to `/var/lib/minzo`, or an
  agreed existing path. On a container with no persistent volume the file is ephemeral, which is
  why the `setup-token` command in R1 is not optional.

The value is never logged again. Startup lines on later boots that find an existing unexpired
token repeat the pointer to `/signup` but **not** the value, to keep each extra copy out of the
logs. The file, and `minzo-server setup-token`, are the ways to read it back.

### R3 - The routes

Three routes under one rule: **each returns `404 not_found` when an enabled global Admin exists.**
Not `403`. A `404` makes the route's existence itself say nothing about the install.

| Method | Path | Auth | Body | Answers |
|---|---|---|---|---|
| `GET` | `/api/setup` | none | - | `200 {"required": true}` or `404` |
| `POST` | `/api/setup/verify` | none | `{token}` | `204`, `401 bad_token`, `429 rate_limited` |
| `POST` | `/api/setup` | none | `{token, username, email, displayName, password}` | `200` the sign-in body, or `401`/`409`/`422` |

`GET /api/setup` lets the sign-in screen offer the setup link without the user guessing the URL.

`POST /api/setup/verify` exists only so step 1 of the screen can fail fast. **It is not the
security boundary.** The final `POST /api/setup` carries the token again and re-checks everything.

### R4 - The claim is one transaction

`POST /api/setup`, inside `store.InTx` with `store.XactLock(ctx, tx, store.LockBootstrap)`:

1. Re-read `CountEnabledGlobalAdmins`. Non-zero is `404` - the window shut while the form was open.
2. Re-read the token row. Compare with `subtle.ConstantTimeCompare` against `auth.Hash(token)`.
   Expired, used or missing is `401 bad_token`.
3. Validate username against `usernameRule` (the existing regex in `bootstrap.go`, which moves to
   a shared place), email shape, and the password against the sign-in policy's rules.
4. `store.CreateUser(..., mustChange: false)` - the operator chose this password themselves, so
   forcing a change is the dance this whole change exists to remove.
5. `store.ReplaceRoles(ctx, tx, u.ID, []store.Assignment{{Role: "admin"}})`.
6. Mark the token row used.
7. `store.Audit` with `Action: "auth.setup_admin"`, actor the new user - there is no other actor.

Steps 1 and 2 inside the lock are what make this safe. Two browsers, or a browser racing the CLI,
cannot both win: the second one finds an admin and gets `404`. **No separate setup session is
needed**, which is why the token is carried again rather than exchanged for one.

### R5 - Rate limiting

`POST /api/setup/verify` and `POST /api/setup` reuse the login limiter (`internal/server/api/auth.go`,
keyed through `s.opts.Sealer.MAC`), keyed on client IP rather than username since there is no
username yet. Over the limit is `429 rate_limited`. The token carries 256 random bits so guessing
is not a real threat; the limit is there to keep the endpoint from being a free hashing oracle.

### R6 - The screen

New route `signup: '/signup'` in `web/src/lib/router.js`, outside the shell like `login`.
`safeNext` must keep refusing it as a `next` target, the same way it refuses `login`.

- **Step 1 - token.** One field, one button. On `204` go to step 2, keeping the token in component
  state only. Never in `localStorage`, never in the URL.
- **Step 2 - the account.** Username, email, display name, password, confirm password. Username
  and password required; email strongly encouraged with a line saying why (notifications, and
  linking for the users you add later); display name optional.
- On success the server opens a session, so the screen lands on the signed-in home.
- `GET /api/setup` returning `404` at any point means someone else finished first: say so and
  send the user to `/login`.

The sign-in screen calls `GET /api/setup` once. On `200` it shows **Set up this server** above the
form. On `404` - the normal case - nothing changes.

### R7 - What does not change

- `bootstrap-admin` stays, including `--force`. It is the documented recovery path for a locked-out
  install and the e2e suites use it to make their fixtures. Removing it would be a second, larger
  change.
- Every other way users are created is untouched: the first admin adds the rest from
  `/admin/users`, exactly as now.

### R8 - Sign-in policy and MFA

The password is checked against the sign-in policy. On a fresh install the policy is at its
defaults, so in practice this only matters for a restored backup that somehow has no admin.

For the same reason, check what a `require_mfa` policy does to an account with no second factor
yet. If the policy would lock the brand-new admin out, step 2 must hand off to MFA enrolment
rather than to the home screen. Confirm the existing behaviour before writing the screen; do not
assume it.

## A4. Data model

Migration `0048_setup_token.sql`. `0047` is taken by the cloud connections work, which is now
committed.

```sql
CREATE TABLE setup_token (
  id          bigint      PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
  token_hash  bytea       NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  expires_at  timestamptz NOT NULL,
  used_at     timestamptz
);
```

No unique constraint on `token_hash`: rows are history, and `LockBootstrap` already serialises
minting. Reads take the newest row with `used_at IS NULL AND expires_at > now()`.

The table stays after the install is claimed, holding one used row, which is the audit trail of
how the first admin was made.

## A5. Data flow

```
  server start
       |
       v
  LockBootstrap ----> admins > 0 ? ----yes----> nothing; /signup is 404
       |                   |
       |                   no
       |                   v
       |         reuse unexpired token, else mint
       |                   |
       |                   v
       |         log value once + write <data dir>/setup-token (0600)
       v
  operator opens /signup
       |
       v
  POST /api/setup/verify {token}  --(rate limited)--> 204
       |
       v
  form: username, email, display name, password
       |
       v
  POST /api/setup {token, ...}
       |
       v
  LockBootstrap: admins still 0? token still valid?  --no--> 404 / 401
       |
      yes
       v
  CreateUser(mustChange=false) + ReplaceRoles(admin) + mark used + audit
       |
       v
  session opened; delete <data dir>/setup-token; /signup is 404 from now on
```

## A6. Threat notes

| Risk | Mitigation |
|---|---|
| Token read from a shipped log | 24 h expiry; single use; window shuts on first claim |
| Token read from disk | `0600`, inside the data directory, deleted on claim |
| Brute force | 256 random bits, constant-time compare, IP rate limit |
| Two claimants race | `LockBootstrap` + re-check inside the claim transaction |
| Route existence leaks install state | `404`, not `403`, once an admin exists |
| Someone claims a *restored* install that lost its admin | Same as today's `bootstrap-admin` exposure; the backup restore runbook must say to claim immediately |

That last row is the one genuinely new exposure and it deserves a line in
`docs/backup-and-restore.md`.

## A7. Documentation (docs-first)

Write these **before** the code:

- `docs/adr/00NN-first-run-admin-setup.md` - this decision, options A/B/C, consequences.
- `docs/api/rest.md` - the three routes. A route without its row fails a Go test.
- `docs/rbac.md` - a line saying these routes are outside RBAC by design and why.
- `docs/security.md` - token lifecycle, storage, expiry, rate limit.
- `docs/web-ui.md` - the `/signup` screen, in the sign-in section.
- `docs/configuration.md` - the `setup-token` file and where it lives.
- `docs/backup-and-restore.md` - the restore note from A6.
- `README.md` - the install steps change from "run this command" to "open `/signup`".

## A8. Test plan

Following the pyramid: many cheap checks on the pure logic, a few on the HTTP layer, one e2e.

**Unit (Go, `internal/server/...`)**

| Area | Cases |
|---|---|
| Token lifecycle | mint when none; reuse unexpired; re-mint when expired; never mint when an admin exists |
| Compare | correct token passes; wrong fails; used fails; expired fails |
| Validation | username regex boundaries (1, 64, 65 chars, bad characters); email shape; password policy |

**Integration (Go, `internal/server/api`, the existing `e.` harness)**

| Area | Cases |
|---|---|
| `GET /api/setup` | `200 {"required":true}` with no admin; `404` with one |
| `POST /api/setup/verify` | `204`; `401` on a wrong token; `429` past the limit |
| `POST /api/setup` | happy path creates an enabled global Admin with `must_change_password = false`; `401` wrong token; `401` reused token; `404` once an admin exists |
| Race | two concurrent claims: exactly one `200`, the other `404`; assert one admin exists |
| Audit | an `auth.setup_admin` event with the new user as actor |

**E2E (`internal/server/cli/*_e2e_test.go` pattern)**

Fresh database, start the server, read the token from the file, run both steps over HTTP, then
sign in with the chosen password and read a protected route.

**Web (`node --test`)**

Put the step logic in `web/src/lib/setup.js` as pure functions - field validation, which step to
show, how to read the `404` - so they are testable without a DOM, the way `run.js` is.

**Browser (Playwright)**

One spec: wrong token shows an error and stays on step 1; right token advances; the form creates
the account and lands signed in.

**Lint**

`internal/lint/spdx_test.go` needs the SPDX header on every new `.go`, `.sql`, `.js` and `.jsx`
file. `brand_test.go` must stay green.

## A9. Rollout

**Pre-deploy**

- [ ] Migration `0048` applied on a copy of a production database and rolled forward and back
- [ ] `make test` green, brand and SPDX lint included
- [ ] Verified on an install **that already has an admin**: `/signup` and all three routes return
      `404`, startup logs no token, no file is written
- [ ] Verified on a fresh database: token logged once, file written `0600`
- [ ] Two-instance start against one database mints exactly one token
- [ ] `bootstrap-admin` and `bootstrap-admin --force` still behave as before
- [ ] Rollback plan written: the migration only adds a table, so rolling back the binary leaves an
      unused table and nothing breaks

**Deploy**

- [ ] Staging, from a genuinely empty database, walked end to end in a browser
- [ ] Production upgrade of an existing install: confirm nothing changed for them

**Post-deploy**

- [ ] `docs/` and `README.md` published together with the binary, since the install instructions change
- [ ] No useful `404` alert exists here: every sign-in view on a claimed install calls
      `GET /api/setup` and gets a `404`, so `404` is the baseline. Either drop the idea, or fold
      `setupRequired` into the pre-session read the shell already makes (`app.jsx` around line 133)
      so the probe disappears

**Rollback triggers**

- Any install that already had an admin serves anything but `404` on a setup route
- A token appears in a log line after the first, other than from an explicit `setup-token` command
- The claim transaction is observed creating two admins

---

# Part B - Connection entry points and kind labels

## B1. Context, and the constraint that drives it

`docs/TRADEMARKS.md` carries a rule enforced by `TestNoBannedNames` in
`internal/lint/brand_test.go`. It walks the server module from its `go.mod` - so all of
`internal/`, `web/src/`, `migrations/` and `deploy/server/docs/`, skipping only `.git`, `bin`,
`web/dist` and `web/node_modules` - and fails `make test` on a banned-word regex:

> Only `internal/server/gitprovider/kinds.go` may name the host product itself.

The excluded paths are exactly `tools/migrate/`, `internal/server/gitprovider/kinds.go` and
`docs/migration/`. Nothing else.

**So the user's request - "rename `ms-git-repos` to [the host product]" - cannot be done by typing
that name into `Connections.jsx`. That would fail the build.** Verified empirically: a probe file
under `web/src/screens/` carrying the product name made `TestNoBannedNames` fail with
`third-party CI name`, and the probe was removed again.

It does not need to be. `gitprovider.KindInfos` in `kinds.go` **already carries the correct
product label** for the `ms-git-repos` kind, and `GET /api/connection-kinds`
(`internal/server/api/wizard.go`) already serves it, with the comment:

> lists the connection kinds with the labels the web UI shows, so the UI holds no host names.

That is why the wizard's own dropdown in the user's first screenshot shows the right name already:
`Connect.jsx` renders `k.label` from the API.

`Connections.jsx` is the outlier. It keeps a private `KIND_LABELS` map with

```js
'ms-git-repos': 'Organisation git host, project/repo paths (ms-git-repos)',
```

and a private `KIND_NOTES` map, duplicating the server and contradicting it. Its own comment
explains the workaround. **The fix is to delete the duplication, not to add to it.** The user then
gets the rename they asked for, the lint stays green, and ADR 0026's rule is honoured instead of
worked around.

## B2. Decisions

### R9 - One link instead of a dropdown (`web/src/screens/wizard/Connect.jsx`)

Replace the per-row `OverflowMenu` with a single link at the step's top right, labelled
**Add new connection**, going to `/p/{project}/connections`.

- Delete the `items` builder and the `more()` helper.
- Drop the `OverflowMenu` and `Glyph` imports if nothing else uses them.
- Use the same link for the empty state's action, so there is one way in, not two.

**Note on what is being removed:** the current dropdown links to
`?new=<kind>&next=<here>`, but `Connections` is declared as `Connections({ project, session })` -
it never receives or reads `query` - confirmed by grep: the file contains no `query`,
`location.search` or `.get('new')`. Those parameters are dead today: the dropdown already dumps
you on the connections screen with no dialog open. So this change loses nothing and quietly fixes
a dead end.

Wiring `next` so the wizard resumes after a connection is created is a real improvement and a
separate, optional piece of work. Recommend raising it as its own tech-debt row rather than
folding it in.

### R10 - Kind labels come from the server (`web/src/screens/Connections.jsx`)

- Fetch `/api/connection-kinds` the way `NewPipeline.jsx` and `BranchPicker.jsx` already do.
- Delete `KIND_LABELS` and `KIND_NOTES`, and the comment explaining the workaround.
- `kindLabel` reads the fetched list.
- `KIND_GROUPS` keeps its two groups but builds them from the fetched kinds, split on the `git`
  flag the API already returns, so a new kind appears without a web change. This is exactly the
  "in future i'll add more connection" case the user named.

**The one real cost:** the server's `description` is one terse sentence per kind, while the web's
`KIND_NOTES` are two or three sentences and genuinely more useful - the `generic-git` note
explaining *why* it cannot list repositories is worth keeping.

Recommendation: add a `Details string` field to `gitprovider.KindInfo`, serve it as `details` from
`connectionKinds`, and move the existing `KIND_NOTES` text into `kinds.go`. No copy is lost, and
the longer text lands in the one file allowed to name the product, so the `ms-git-repos` note can
finally be written plainly instead of as a circumlocution.

### R11 - "Which kind do I need?" opens in a new tab

Per the user's answer, **the Kind select stays**. Only the inline `<details>` expander changes.

- Replace it with a link: `target="_blank" rel="noopener noreferrer"`, with a visible marker that
  it opens a new tab, and an accessible name that says so.
- **Mechanism, checked.** `/guide/:page` does not render arbitrary pages: `Guide.jsx` renders one
  page "from the server's block tree (ADR 0022)", built from the markdown under
  `deploy/server/docs/`. Those files sit inside the linted module, so a kinds page written as
  markdown **could not name the product** - the same wall as R10. The page therefore cannot be an
  ordinary guide page.
- Build it as its own route instead, `connection-kinds: '/connections/kinds'`, rendering from
  `/api/connection-kinds`: one entry per kind with label, description and the new `details`,
  grouped as in R10, with a search box. It holds no hard-coded kind list and no host names, so new
  kinds appear on their own. If the guide is preferred for discoverability, the alternative is a
  special case in `Guide.jsx` for this one page; say so explicitly rather than leaving it implied.
- Keep the short `description` as the hint under the select. Losing the inline comparison is the
  deliberate trade: the list is about to grow past what fits in a dialog, which is the user's own
  reason for asking.

### R12 - Keep the server as the single source

After R10 the web UI holds no kind labels, no kind descriptions and no host names. Any future kind
is added in `kinds.go` alone. Worth asserting with a test: a web unit test that fails if a kind
label string is reintroduced into `Connections.jsx`.

## B3. Documentation

- `docs/web-ui.md` - the Connect step's single link; the Connections dialog's help link; the new
  guide page.
- `docs/git-hosts.md` - check whether it repeats any kind label; if so, point it at the guide page.
- `docs/TRADEMARKS.md` - no rule change, but the "Where third-party names may appear" table is
  worth a line noting that the labels reach the UI through `/api/connection-kinds`.

## B4. Test plan

| Area | Type | Cases |
|---|---|---|
| `connectionKinds` | Go unit | every kind has a non-empty label, description and `details` |
| `Connect.jsx` | Web unit | the link's href is `/p/{project}/connections`; it renders once, not per row; the empty state uses the same target |
| Kind grouping | Web unit | groups derive from the `git` flag; an unknown kind lands in "Other services" rather than vanishing |
| No labels in web | Web unit | R12's guard test |
| Guide page | Web unit | renders from a fetched list; search filters; empty list does not crash |
| Help link | Playwright | has `target="_blank"` and `rel="noopener"`; accessible name says it opens a new tab |
| Brand lint | Go | `make test` green - the gate on this whole part |

## B5. Rollout

No migration, no API breaking change - `details` is an added field, so older web builds ignore it.
Ship Part B on its own; it does not need Part A.

- [ ] `make test` green, `brand_test.go` especially
- [ ] Wizard Connect step checked at a narrow width - the link moved out of the row flow, so the
      `max-sm:` classes that handled the old button are now dead and should go
- [ ] The Connections dialog shows the server's label for `ms-git-repos`
- [ ] The guide page opens in a new tab and lists every kind

---

# Sequencing and risks

## Order

1. **Part B first.** It is small, it is mostly deletion, it has no migration, and it delivers the
   rename the user asked for. It also pays down a documented workaround.
2. **Part A second**, docs and ADR before code, per the repository's docs-first rule.

**Branch point is the user's call, and it is not `main`.** The cloud connections work
(`43d72d8`, `62ae83d`) is committed but **not on `main`** - `git branch --contains 43d72d8` names
`cloud-connections`, `cloud-agent-env` and `cloud-command` only. It rewrote the parts of
`Connections.jsx` that Part B deletes (`CLOUD_FIELDS`, the `f.kind === 'cloud'` block), so a Part B
branch cut from `main` would not contain them and would conflict when cloud connections merges.

Two acceptable orders:

- merge the cloud connections work to `main` first, then branch both parts off `main`; or
- branch Part B off `cloud-connections` and rebase once that lands.

The first is cleaner and matches the project's branch workflow. **Pick one before starting.**

Also uncommitted, and currently sitting on the `cloud-command` branch: the run-page approval poll
fix (`run.js`, `Run.jsx`, `run.test.js`), the `TD-297` register row, and this plan. A separate
`CloudCommand` task is in progress in the same tree and is unrelated to both parts.

## Risks

| Risk | Likelihood | Impact | Response |
|---|---|---|---|
| The product name is typed into a non-excluded file | High, it is the obvious way to do it | Build fails | R10 routes it through the API; call this out in review |
| The setup routes stay reachable after an admin exists | Low | Critical - anyone could claim admin | The `404` guard is re-checked inside the claim transaction, and it is the first integration test |
| The user expects admin SSO auto-linking from this change | High, it is their stated reason | Disappointment after the work ships | A1.1 states it plainly; raised as an open question above |
| The setup token is scraped from shipped logs | Medium | High | 24 h expiry, single use, file alternative, window shuts on claim |
| A restored backup with no admin is claimed by a stranger | Low | Critical | Runbook note in `docs/backup-and-restore.md` |
| `KIND_NOTES` copy is lost in the move | Medium | Low | R10 moves it into `KindInfo.Details` rather than dropping it |

## Open questions for the user

1. **Is admin SSO the real goal?** If so, the link-refusal rule in `ssoNewUser` is the thing to
   change, and it needs its own ADR because it weakens an existing protection.
2. **Should `bootstrap-admin` eventually go?** This plan keeps it. Removing it is a separate
   change that has to deal with the e2e fixtures first.
3. **Should the wizard return to where it was after a connection is created?** The `next`
   parameter is dead today. Wiring it is a small, separate improvement.
4. **Unattended installs:** is Option C (environment-seeded admin) wanted as well, for container
   deployments with no browser?
