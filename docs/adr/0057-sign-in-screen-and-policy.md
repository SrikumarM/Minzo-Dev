# ADR 0057: A Sign-in screen, and the sign-in policy as settings

> Status: Accepted 2026-11-21. Supersedes the tabs decision of [ADR 0052](0052-delete-user-and-users-tabs.md); extends [ADR 0048](0048-oidc-sso-and-totp-mfa.md).

## Context

Two problems, which have one answer.

**The screen.** ADR 0052 folded Administration > Sign-in into a tab of Users, on the grounds that
both are about people. The cost showed up immediately: the permission catalogue still files
`auth.view` and `auth.manage` under a screen called **Sign-in**, which no longer existed, so the
sidebar's Users item needed `or: 'auth.view'` and a `without` rule to send a holder of `auth.view`
alone to a tab of a screen they cannot otherwise open. One nav item carried a special case for
each of two permission families.

**The policy.** The values that decide how strict sign-in is were constants in the server binary:
a 12-character password minimum (`api/json.go`), a 7-day session lifetime (`store.SessionLifetime`),
a 90-day default and 365-day maximum token lifetime, and the three login limits of 5, 5 and 50 a
minute (`api/auth.go`). Changing any of them meant a new build. The idle timeout was already
settable, as `MZ_SESSION_TTL`, but only by editing the environment of every replica and restarting
them all — which is also why it could not be changed during an incident, when it is most likely to
be wanted.

## Decision

**Sign-in is a screen again**, at `/admin/sign-in`, judged by `auth.view`, with three `LinkTabs`:

- **Providers** — the single sign-on providers, as they were.
- **Two-step** — each user's second factor, moved out of Users unchanged; it shows with
  `users.view`, which is what its routes need.
- **Policy** — new: the two switches `requireSso` and `requireMfa`, and the eight numbers below.

Users keeps only its own table, and its sidebar item loses both special cases. The two addresses
ADR 0052 handed out, `/admin/users/sso` and `/admin/users/mfa`, redirect to `/admin/sign-in` and
`/admin/sign-in/two-step`.

**No new permission.** `auth.view` and `auth.manage` already describe exactly this screen; the
Two-step tab is gated by the `users.view` and `users.resetpassword` its own routes already need.
A `policy.edit` of its own would be a boundary its subject can walk around, since anyone who can
change `requireSso` can already change how an account signs in.

**The policy is eight new columns on the existing one-row `auth_settings` table**, beside the two switches that were already there (migration
`0036_auth_policy.sql`), each defaulting to the value the code enforced before, so an upgrade
changes nothing.

| Setting | Column | Default | Range |
|---|---|---|---|
| `passwordMinLength` | `password_min_length` | 12 | 12 to 128 |
| `sessionIdleMinutes` | `session_idle_minutes` | `MZ_SESSION_TTL`, clamped into the range; else 720 | 5 to 10080 |
| `sessionAbsoluteHours` | `session_absolute_hours` | 168 | 1 to 720 |
| `tokenDefaultDays` | `token_default_days` | 90 | 1 to 365, and not above the maximum |
| `tokenMaxDays` | `token_max_days` | 365 | 1 to 365 |
| `loginLimitAddress` | `login_limit_address` | 5 | 1 to 100 |
| `loginLimitUserAddress` | `login_limit_user_address` | 5 | 1 to 100 |
| `loginLimitUser` | `login_limit_user` | 50 | 1 to 1000 |

**The ranges are the decision, not the defaults.** Each number replaced a constant that nobody
holding any permission could weaken. A setting with no ceiling would be a weaker control than the
constant it replaced: a holder of `auth.manage`, or anyone who took such a session, could set the
idle timeout to a decade and the login limit to a million and leave the platform looking
configured and defended. So no setting can be switched off — there is no "0 means never expires" —
and none can be widened without limit. The floor on `password_min_length` is the one the server has
always enforced; the ceiling on `session_absolute_hours` is 30 days, because a credential that
outlives a month is not a session. The ranges live in three places that must agree: the column's
`CHECK`, `store.AuthRanges`, and the `400` the route answers. The form repeats them only to save a
round trip.

`PUT /api/auth/settings` decodes its body **onto the stored row**, so a call that names one key
leaves the rest alone, and keeps its `auth.settings_update` audit row, whose `data.changed` now
lists the keys that actually changed.

**Reading the policy.** Three different needs, three answers, because one mechanism would have been
wrong for two of them:

- A new session's absolute expiry is stamped by a subquery inside its own `INSERT`
  (`store.createSession`), and housekeeping asks for the stored idle timeout before deleting, so it
  can never delete a session the policy still accepts. Both are already database round trips, so
  reading the row costs nothing and cannot be stale.
- `require_mfa` is already read per request by the `users` query (`userCols`), so revoking two-step
  takes effect on the next request. That is left alone.
- Everything else — the idle timeout a request is judged by, the password minimum, the token
  lifetimes and the login limits — goes through an `atomic.Pointer[cachedPolicy]` on `api.Server`
  with a **5-second TTL**, because a policy value is read on nearly every request and a per-request
  read of the same one-row table would not pay for itself.

**The 5-second TTL is the staleness bound of the feature.** `setAuthSettings` clears the cache on
the replica that served the save, so that replica normally answers from the new policy on the next
request — but not provably: a request that read the row just before the commit can store its older
copy again afterwards. So the honest statement, everywhere, is **within 5 seconds**, on the saving
replica as much as on the others. Raising the password minimum, tightening the login limit or
shortening the idle timeout therefore has a 5-second window in which a replica still allows the old
value. That is stated here because it is a security property, not an
implementation detail: anyone who needs a change to be instant everywhere must not rely on this
screen alone.

`MZ_SESSION_TTL` keeps existing. The server that first applies migration 0036 writes its value into
`session_idle_minutes` once, so an operator who had set a non-default idle timeout keeps it; after
that the database value wins and the variable is ignored. A value outside the column's range is
**clamped to the nearer end, not dropped**: a server running `MZ_SESSION_TTL=2m` must come out of
the upgrade at the 5-minute floor, not at the 12-hour default, or the upgrade itself would be the
loosening this feature's floors exist to prevent.

## Consequences

- **The bookmarked tab addresses redirect, they do not 404.** `/admin/users/sso` and
  `/admin/users/mfa` existed for about a fortnight.
- **A role holding `users.view` sees a Sign-in item**, opening on Two-step. That is not a new
  capability: the Two-step tab's routes always needed `users.view` and `users.resetpassword`, and it
  was reachable at `/admin/users/mfa` before.
- **The policy is one row, so it is global.** There is no per-project or per-role policy, and none
  is planned: sign-in is not scoped to a project.
- **A replica can enforce a policy up to 5 seconds old**, as above, the saving replica included.
- **Migration 0036 only adds columns with defaults**, so unlike migration 0035 it is safe for a
  rolling upgrade: an old replica reads the two columns it knows and stamps sessions with the old
  7-day constant until it is replaced.
- **Loosening is now possible where it was not.** An administrator can raise the login limits or
  the idle timeout within their ranges, which is the point of the feature and also a way to make
  the platform weaker in one click. It is audited with its actor and the keys changed, and the
  ranges bound how far it can go.
- **`store.SessionLifetime` is gone.** Anything reading that constant now reads the row.
- `MZ_SESSION_TTL` becomes a seed rather than the live value, which is a behaviour change for an
  operator who changes it after the upgrade and expects a restart to apply it; it is in
  [configuration.md](../configuration.md).
