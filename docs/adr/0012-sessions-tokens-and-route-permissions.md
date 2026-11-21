# ADR 0012: Sessions and tokens live in PostgreSQL; every API route declares its permission

> Status: implemented in milestone M4 (`internal/server/auth`, `internal/server/rbac`,
> `internal/server/api`, `internal/server/store`, `migrations/`).

This record explains how `ci-server` identifies the caller of an `/api` route, decides whether
the caller may use it, and keeps that working across replicas. It is for anyone adding a route,
changing sign-in, or running more than one replica. The roles and the permission matrix are in
[rbac.md](../rbac.md); the endpoints are in [api/rest.md](../api/rest.md).

**Status:** Accepted (2026-10-21)

## Context

- The server runs as several replicas ([ADR 0006](0006-scheduler-leader-skip-locked.md)). A
  browser or script may reach a different replica on every call, and PostgreSQL is the only
  shared state.
- Logout, disabling a user and changing a password must end that user's access at once, not when
  a cookie expires.
- The login limit (5 a minute per user and per client address) must hold for the whole server,
  not per replica, or three replicas would allow 15.
- Every later milestone adds routes. A route that forgets its permission check is a privilege
  escalation, and the M4 acceptance test checks every route against every role.
- Most permissions are project-scoped. Some routes name the project in the path
  (`/api/projects/{p}/...`); others name an object that belongs to a project (`/api/runs/{id}`).
- Go dependencies are limited to the standard library, `pgx/v5` and `golang.org/x/crypto` for
  this work ([architecture.md](../architecture.md)).

## Decision

**Callers**

- A browser signs in with `POST /api/auth/login` and gets the cookie `__Host-mz_session`
  (`Path=/`, `HttpOnly`, `Secure`, `SameSite=Strict`). The cookie holds 32 random bytes; the
  `sessions` row holds their SHA-256. A session ends `MZ_SESSION_TTL` after the last request
  (default `12h`), 7 days after login, at logout, when the user is disabled or an admin resets
  their password, or when the user changes their password in another session.
- A script sends `Authorization: Bearer mzt_<43 characters>`. The `api_tokens` row holds the
  SHA-256 of the value, an expiry (default 90 days, at most 365) and `last_used_at`. A request
  that carries both credentials is judged by the token.
- Passwords are argon2id (`m=19456 KiB, t=2, p=1`, 16-byte salt, 32-byte key), stored as a PHC
  string so the parameters can rise later without a migration. At most 4 hashes run at once.
- Login, and every mutation signed by the cookie, must send `X-Requested-With: minzo`; bearer calls
  are exempt because a browser never attaches a bearer token by itself.
- Creating an API token, creating a user, resetting a password and logging out need a session;
  a bearer token is refused, so a stolen token cannot mint a lasting login.
- Login attempts are counted in `login_attempts` with a one-minute window updated by a single
  upsert per key: 5 per client address, 5 per username from one client address, and 50 per
  username from all addresses, counted in that order and stopping at the first limit passed, so a
  refused attempt never counts against the username and one address cannot lock another user out.
  An IPv6 client is counted by its /64. The client address is the TCP peer, or, when the peer
  is in `MZ_TRUSTED_PROXIES`, the rightmost `X-Forwarded-For` entry outside that list.

**Permissions**

- The four roles and their permissions are rows seeded by migration and read once at start;
  the API cannot change them.
- A user holds at most one global role and at most one role per project. Inside a project the
  project role is used instead of the global role. Permissions for objects without a project
  (users, projects, pools, agents, registration tokens, tasks, the audit log) use the global role
  only.
- Routes are registered from one table of `{method, pattern, permission, scope, session-only,
  handler}`. The permission is a name from the matrix, `authenticated` (any signed-in caller) or
  `public` (login only). `rbac.Require` runs before the handler:
  - global scope (every global-only permission, and reads of objects without a project): the
    global role must hold it;
  - project permission on a `/api/projects/{p}/...` route: the role in project `p` must hold it;
  - project permission on any other route: the caller must hold it globally or in some project,
    and the handler then calls `Principal.Can(permission, project)` with the project of the
    object it loaded.
- The RBAC matrix test walks the same table, so a route cannot exist without a declared
  permission. One of its callers is Admin only in an unrelated project, which catches a handler
  that forgets `Principal.Can`.

**Audit and migrations**

- An audit row is written in the same transaction as the action it records. A refused mutation
  (`403` or `409`) writes `access.denied` in its own transaction.
- Migrations are embedded SQL files run in order. `ci-server migrate` and `ci-server serve` take
  `pg_advisory_lock(2)` on one connection (the scheduler leader uses key 1), apply each pending
  file in its own transaction with its `schema_migrations` row, and release the lock. A database
  holding a migration the binary does not embed is refused, so an older binary never runs
  against a newer schema. `bootstrap-admin` serializes on `pg_advisory_xact_lock(3)`.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Signed, stateless session cookies | Low | Logout, disable and password change could not end a session before it expires. |
| Login counters in each replica's memory | Low | The limit would multiply by the number of replicas. |
| Permission check inside each handler | Low | One forgotten call is an escalation, and nothing lists the routes for the matrix test. |
| Roles and permissions only as Go constants | Low | The design seeds `roles` and `role_permissions`; custom roles later would need a data migration anyway. |
| argon2id for API tokens too | Medium | Tokens are 256 random bits; a slow hash adds latency to every script call and protects nothing. |
| A migration library | Low | Outside the dependency list; TD-14 accepts an in-house runner. |
| An ORM or SQL code generator | Medium | Outside the dependency list. |

## Consequences

**Positive**

- Any replica can serve any call, and stopping a replica signs nobody out.
- Disabling a user takes effect on their next request, on every replica.
- A database leak exposes no usable session id or token.
- A new route must name its permission to be registered, and the matrix test covers it.

**Negative**

- Every API call does one indexed query for the caller; a busy session also rewrites
  `last_seen_at` once a minute.
- Every login does one extra write per counter key.
- Handlers on project-scoped routes without `{p}` in the path must call `Principal.Can` themselves;
  a missing call is caught only by the matrix test's project-only caller.
- User creation and password reset cannot be scripted with a token.
- Behind a proxy, `MZ_TRUSTED_PROXIES` must be set, or every caller shares the proxy's login limit.

## Revisit when

- Single sign-on arrives (TD-10).
- Caller lookups show in request latency; add a short in-memory cache keyed by session hash.
- Custom roles are requested.
