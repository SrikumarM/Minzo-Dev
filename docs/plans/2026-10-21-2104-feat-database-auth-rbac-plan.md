---
title: Database, Authentication and RBAC - Plan
type: feat
date: 2026-10-21
topic: database-auth-rbac
artifact_contract: ce-unified-plan/v1
product_contract_source: ce-brainstorm
execution: code
deepened: 2026-10-21
---

# Database, Authentication and RBAC - Plan

## Goal Capsule

- **Objective:** An operator installs the server, creates the first admin, and every person and script that calls the API is identified, checked against the four roles, and recorded in the audit log, so the agent, run and approval milestones can be built on a known caller.
- **Means:** Roadmap milestone M4 in Go and PostgreSQL (`docs/roadmap.md`, M4), with the open items of `docs/rbac.md` settled here.
- **Product authority:** This plan covers roadmap milestone M4 only. Pools, agents, connections, runs, approvals, secrets, tasks and the web UI are later milestones and not active scope.
- **Execution profile:** Build and test only inside the `golang:1.27` image through `scripts/dev.sh`. The test database is a `postgres:16-alpine` container with its data in the container (KTD9). No commit until M15 or until the user asks.
- **Stop conditions:** Stop and report if `pgx/v5` or `golang.org/x/crypto` cannot be fetched, if the toolchain container cannot reach the test database, or if a decision in ADR 0012 proves unworkable.
- **Open blockers:** None.

---

## Product Contract

Product Contract preservation: changed R6, R8, R11, R12, R13, R14, AE1 and AE5. Flow analysis and document review found that a stolen token, a guessed current password, a re-enabled or reset account, a cross-site login form, a forgotten sole-admin password or one hostile address could defeat the controls these requirements set, so each now closes that path. R11 departs from the `docs/rbac.md` per-username rule, which let any address lock out any account; U9 updates that page. No other scope change.

### Summary

Give the server a PostgreSQL database with embedded forward-only migrations, local accounts with argon2id passwords, browser sessions and script API tokens, the four seeded roles checked on every `/api` route, and an audit log. `ci-server serve` exposes the login, current-user, users, roles, projects, API token and audit endpoints, and `ci-server bootstrap-admin` creates the first admin.

### Problem Frame

The pipeline compiler (M1 to M3) works, but nothing can call it yet. The server has no database, no accounts and no permission checks.

Every later milestone assumes these exist. Registration tokens need `regtokens.manage`, queueing a run needs `runs.queue`, approvals need `releases.approve` plus the approver rules, and redeploy and environment check changes must leave an audit trail. Building those first would mean inventing a caller model for each one and rewriting it later.

The design (`docs/rbac.md`, `docs/security.md`, `docs/api/rest.md`) fixes the roles, the permission matrix and the session rules, but leaves eight items open. They must be settled before code depends on them.

### Key Decisions

- **M4 creates only the tables M4 uses.** Users, roles, permissions, role assignments, projects, sessions, API tokens, login attempts and the audit log. Each later milestone adds its own numbered migration with the code that uses it, because nothing ships before v1. Governs R1.
- **`serve` applies pending migrations at start, under a database lock.** The compose quick start then needs one command, and two replicas starting together cannot apply a migration twice. This closes the configuration TBD and the TD-14 lock note. Governs R2.
- **One-time passwords for every account an admin creates or resets.** No password travels in an admin's request, and the user must choose their own before doing anything else. Governs R6, R8.
- **A project role replaces the global role inside that project, even when it is lower.** This is the documented rule, applied literally. Inside a project, a user's permissions are their project role. Governs R16.
- **New users get no role by default.** An admin assigns roles explicitly; a user with no role can sign in and read only their own account. Governs R4, R16.
- **Projects are created by Admins under a new `projects.manage` permission.** No documented endpoint creates a project today, and project-scoped roles need projects to exist. Governs R18.
- **Audit reads use `*.read`, with a global role.** Secret values are already redacted at write time, so no new permission is needed. A user who holds only project roles cannot read the global log. Governs R20.
- **Bearer-token calls are exempt from the CSRF header.** A browser never attaches a bearer token on its own, so the header protects nothing there. Governs R12.

### Requirements

**Database and migrations**

- R1. The server keeps its state in PostgreSQL at `CI_DATABASE_URL`. SQL migrations are embedded in the binary, numbered, forward-only, and each runs exactly once.
- R2. `ci-server migrate` applies pending migrations, and `ci-server serve` does the same before it accepts requests. Several processes starting at once apply each migration once.
- R3. A failed migration leaves the database at the last fully applied migration, and the command exits non-zero naming the failed file.

**Accounts and passwords**

- R4. A user has a username that is unique without regard to case, an optional email and display name, and an enabled or disabled state. Users are disabled, never deleted, so audit rows keep their actor.
- R5. Passwords are stored only as argon2id hashes. A password is 12 to 256 characters, with no other composition rules.
- R6. Creating a user or resetting a user's password returns a server-generated one-time password, shown once. Until it is changed, every call except reading the current user, changing the password and logging out returns `403 forbidden` with code `password_change_required`. A reset also ends the user's sessions and deletes their API tokens. Only a signed-in browser session can create a user or reset a password, so a stolen token cannot mint a lasting login.
- R7. A user changes their own password by sending the current one. The change ends all of that user's other sessions.
- R8. `ci-server bootstrap-admin --username <name>` creates a global Admin, or re-enables that user as one, and prints a one-time password. It refuses while any enabled global Admin exists, unless `--force` is given; with `--force` it is the host-side recovery path when admins are locked out or have forgotten their passwords, and the audit row records the override. Re-enabling keeps the user's project roles and ends their sessions and API tokens.

**Sessions, tokens and CSRF**

- R9. A correct login sets a session cookie that is `HttpOnly`, `Secure` and `SameSite=Strict`. An unknown username and a wrong password return the same `401 unauthorized`, in comparable time.
- R10. A session ends after `CI_SESSION_TTL` without a request (default `12h`), 7 days after login whatever the activity, or at logout.
- R11. Login attempts are limited to 5 per minute per username from one client address, 5 per minute per client address, and 50 per minute per username from all addresses, counted across all server replicas. Password-change attempts count against the same username limits. Beyond a limit the server returns `429 rate_limited` without checking the password. One address therefore cannot lock another user out.
- R12. Login, and every `POST`, `PATCH` or `DELETE` authenticated by the session cookie, must send `X-Requested-With: ci`; without it the server returns `403 forbidden`. Calls authenticated by a bearer token do not need the header.
- R13. A user creates, lists and revokes their own API tokens. The value is shown once and stored only as a hash. A token acts with its owner's roles, expires after 90 days by default (at most 365), and records when it was last used. Only a signed-in browser session can create a token; a token cannot create another. An admin with `users.manage` can list and revoke any user's tokens.
- R14. Disabling a user ends their sessions and deletes their API tokens at once; re-enabling does not bring them back.

**Roles and enforcement**

- R15. The four roles and the permission matrix in `docs/rbac.md`, plus `projects.manage` for Admin, are created by migration. They cannot be edited through the API.
- R16. A role assignment is global or for one project. Inside a project the project role is used instead of the global role. Pools, agents, registration tokens, tasks, users, projects and the audit log use global roles only.
- R17. Every `/api` route except login declares the permission it needs, or that it needs only a signed-in caller. A caller without credentials gets `401 unauthorized`; a caller without the permission gets `403 forbidden` naming it.
- R18. An Admin creates projects. Listing projects returns every project to a caller with a global role, and otherwise only the projects where the caller holds a role.

**Audit log**

- R19. Every privileged action and every refused mutation (`403` or `409`) writes one audit row with time, actor, action, target and JSON details, with secret values redacted. The row commits in the same transaction as the action it records.
- R20. The audit log can be listed newest first, filtered by actor, action, target and time range, with the standard pagination.
- R21. M4 fixes the event list in `docs/rbac.md` and emits the auth, user, role, API token, project and `access.denied` events. Later milestones emit their own listed events.

**API conventions**

- R22. Every error uses the documented error body. An unexpected failure returns `500` with code `internal` and no internal detail. List endpoints default to 50 items and cap at 200.
- R23. `ci-server serve` listens on `CI_LISTEN` (default `:8443`). It serves HTTPS when `CI_TLS_CERT` and `CI_TLS_KEY` are both set, and plain HTTP behind a TLS-terminating proxy when neither is set. Setting only one of the two is a startup error.

### Acceptance Examples

- AE1. **Covers R15, R16, R17.** **Given** every M4 route, the four roles held globally, a caller with no role, and a caller who is Admin only in an unrelated project `other`, **when** each calls each route, **then** each call returns the expected `2xx` or `403`, and an anonymous call returns `401`. The project-only Admin gets `403` on every global-only route. The table is data, so later milestones add their routes as rows.
- AE2. **Covers R16.** **Given** `rm.lee` is a global Developer and a Release Manager in `platform`, **then** `rm.lee` holds `releases.approve` in `platform` but not in `payments`. **Given** `ops.wong` is a global Viewer and a Developer in `payments`, **then** `ops.wong` holds `pipelines.manage` only in `payments`. **Given** a global Admin who is a Viewer in `platform`, **then** that user holds only `*.read` in `platform`, and still holds `users.manage`.
- AE3. **Covers R6, R8.** **Given** an empty database, **when** `bootstrap-admin --username admin` runs, **then** it prints a one-time password. A login with it succeeds, `GET /api/users` returns `403 password_change_required`, and after a password change the same call returns `200`. A second `bootstrap-admin` run is refused.
- AE4. **Covers R11.** **Given** five failed logins for `dev.tan` within a minute, **when** a sixth login arrives with the correct password, **then** it returns `429 rate_limited` and writes `auth.rate_limited`.
- AE5. **Covers R12.** **Given** a valid session cookie, **when** `POST /api/users` is sent without `X-Requested-With`, **then** it returns `403 forbidden`. A mutation that accepts tokens, `POST /api/projects`, sent with a bearer token and no header succeeds. (Corrected during implementation: R6 makes `POST /api/users` session-only, so the bearer half cannot use it.)
- AE6. **Covers R14.** **Given** a user with a live session and an API token, **when** an admin disables the user, **then** the next call with either returns `401 unauthorized`.
- AE7. **Covers R19.** **Given** a Developer, **when** they call `POST /api/users`, **then** the response is `403` and one `access.denied` row records the route and the missing permission.

### Success Criteria

- The roadmap M4 acceptance holds: the RBAC matrix test passes, and the integration tests run against PostgreSQL 16 in Docker.
- The test database runs without any host directory mounted, and `make test lint cross` still passes when no database is available, skipping only the database tests and saying so.

### Scope Boundaries

- Single sign-on (OIDC) stays a later add-on (TD-10).
- Editing roles or permissions, custom roles, and deleting users.
- Password reset by email, multi-factor sign-in, and account lockout beyond the rate limit.
- Considered and not built: an expiry on one-time passwords (an admin resets again if one leaks; add one if one-time passwords start travelling over shared channels), and tolerance of newer schema versions during rolling deploys (nothing ships before v1).
- Tables for pools, agents, connections, pipelines, runs, environments and secrets; they arrive with their milestones.
- Checking `CI_MASTER_KEY` and the other settings later milestones use.
- The web UI screens for login, users and audit (M14).

<!-- ce-section: work-relationships -->
### How This Work Fits Together

This plan covers M4. The later milestones below are the current understanding from `docs/roadmap.md`, not a committed breakdown.

- M5 pools, registration and heartbeat. Depends on M4 for `regtokens.manage`, `pools.manage`, `agents.manage` and audit events.
- M6 connections, git mirror, webhooks and compiling into runs. Depends on M4 for projects, `connections.manage` and `pipelines.manage`, and on M1 to M3 for the compiler.
- M7 to M12 scheduler, executor, artifacts, approvals, secrets and tasks. Depend on M4 for permissions, the approver identity and the audit log.
- M14 web UI. Depends on M4 for login, `GET /api/me`, `GET /api/roles` and the audit list.

### Dependencies / Assumptions

- Docker can run `postgres:16-alpine`, which is already present on the development host.
- Docker Desktop on the development host cannot bind-mount the repository drive (TD-32), so the test database keeps its data inside the container and the toolchain container reaches it over a Docker network.
- `docs/architecture.md` limits direct Go dependencies to the YAML library, `pgx/v5`, `golang.org/x/crypto`, `golang.org/x/sys` and the S3 client. M4 adds `pgx/v5` and `golang.org/x/crypto`, which link six more modules: `github.com/jackc/pgpassfile`, `github.com/jackc/pgservicefile`, `github.com/jackc/puddle/v2`, `golang.org/x/sync`, `golang.org/x/sys` and `golang.org/x/text`, all MIT or BSD-3-Clause.

### Sources / Research

- `docs/rbac.md`: roles, matrix, enforcement, authentication, audit events, the eight open items.
- `docs/api/rest.md`: conventions, error body, pagination, auth and users endpoints, open items.
- `docs/configuration.md`: `CI_DATABASE_URL`, `CI_LISTEN`, `CI_TLS_*`, `CI_SESSION_TTL`, the `migrate` and `bootstrap-admin` commands.
- `docs/security.md`: credential table, TLS rules, hardening checklist.
- `docs/web-ui.md`: login, users and audit screens and their open items.
- `docs/tech-debt.md`: TD-10, TD-14, TD-32, TD-33.
- `deploy/docker-compose.yml`: the PostgreSQL service and the server settings.

---

## Planning Contract

### Key Technical Decisions

- KTD1. **Packages follow `docs/architecture.md` section 6.** `migrations/` (top level, `embed.go` plus `NNNN_name.sql`), `internal/server/config`, `internal/server/store` (pgx pool, migrations runner, every SQL statement), `internal/server/auth`, `internal/server/rbac`, `internal/server/api`, and `internal/server/cli` for the `ci-server` commands, so `cmd/ci-server/main.go` stays one line and the commands are testable. `internal/version` keeps only the version string and the agent's stub.
- KTD2. **Dependencies: `github.com/jackc/pgx/v5` v5.11.0 and `golang.org/x/crypto` v0.58.0.** Both are on the allow list in `docs/architecture.md`; their minimum Go versions (1.25, 1.26) are below the module's `go 1.27`. They link six indirect modules (see Dependencies / Assumptions), so NOTICE lists all eight with their licences.
- KTD3. **Migrations: forward-only, one transaction per file, under `pg_advisory_lock(2)` on one dedicated connection.** The runner reads applied versions after taking the lock, applies the missing ones in order, records each in `schema_migrations` in the same transaction, unlocks, and closes the connection on any error so the lock cannot leak into the pool. An applied version that the binary does not embed is an error, so an older binary never runs against a newer schema. Files run through the simple protocol, so one file may hold many statements. Governs R1, R2, R3.
- KTD4. **Secrets at rest are hashes.** Session ids are 32 random bytes in the cookie and SHA-256 in `sessions`; API tokens are `cit_` plus base64url of 32 random bytes and SHA-256 in `api_tokens`; passwords are argon2id PHC strings (`m=19456 KiB, t=2, p=1`, 16-byte salt, 32-byte key), parsed back with capped parameters, with at most 4 hashes at once. One-time passwords come from `crypto/rand.Text()`. See ADR 0012. Governs R5, R6, R9, R13.
- KTD5. **Expiry is decided in SQL with `now()`.** Every replica then agrees whatever its clock. `last_seen_at` and `last_used_at` are rewritten at most once a minute, so idle expiry is accurate to a minute. `CI_SESSION_TTL` must parse as a positive Go duration; a value over 7 days is capped by the absolute limit. Governs R10, R13.
- KTD6. **Login limit: one upsert per key in `login_attempts`, counted widest first and stopping at the first key passed.** Keys are `a:<client address>` (limit 5), `ua:<lower(username)>|<client address>` (limit 5) and `u:<lower(username)>` (limit 50), each over a one-minute window, where an IPv6 client address is its /64; a request is refused at the first count that passes its limit, and the later keys are not counted, so a refused attempt never reaches `u:` and one address cannot lock a user out. `auth.rate_limited` is written once per key per window, when the count first passes the limit, with `data.limit` and `data.address`, and the user as target only when the username exists (never the submitted name). (Corrected in code review: counting every key on every attempt let one address lock any user out.) Usernames over 256 bytes and malformed bodies are rejected with `400` before counting. The client address is the TCP peer, or the rightmost `X-Forwarded-For` entry outside `CI_TRUSTED_PROXIES` when the peer is a trusted proxy; junk entries fall back to the peer. Governs R11.
- KTD7. **Gate order on every `/api` route:** authenticate (`401`), then CSRF for cookie mutations (`403`), then the one-time-password gate (`403 password_change_required`), then `rbac.Require` (`403`), then the handler. Login skips authentication but not the CSRF header. Routes marked `SessionOnly` (token creation, user creation, password reset) refuse bearer callers with `403`. When an `Authorization` header is present it is the only credential judged, even if it is invalid. Store errors at any gate return `500 internal`, never `401` or a pass. Governs R6, R12, R13, R17.
- KTD8. **Routes are data.** `api` registers `[]rbac.Route{Method, Pattern, Perm, Scope, SessionOnly, Handler}` on a Go 1.22 `http.ServeMux`. `Perm` is a permission, `rbac.Authenticated` or `rbac.Public`. `Scope` is `Global` or `Project`:
  - **Global** routes are judged on the global role only. Global-only permissions are `users.manage`, `projects.manage`, `pools.manage`, `agents.manage`, `regtokens.manage` and `tasks.import`; they are seeded with `global_only = true`, and every route using one is `Global`. Reads of objects without a project (`GET /api/users`, `GET /api/users/{id}`, `GET /api/audit`, and later pools, agents, registration tokens and tasks) are `*.read` with `Global` scope.
  - **Project** routes under `/api/projects/{p}/...` resolve `{p}` (the project name) inside `Require`; other project routes take the coarse check (held globally or in some project) and the handler calls `Principal.Can` with the loaded object's project.
  - M4 has no project route, so the tests register one test-only route to prove the project branch. Governs R16, R17, R18.
- KTD9. **Test database: a disposable `postgres:16-alpine` container, no host mount.** `scripts/testdb.sh start|stop` runs container `pipelines-testdb` on Docker network `pipelines-dev` with its data on `tmpfs`. When that container runs, `scripts/dev.sh` joins the network and passes `CI_TEST_DATABASE_URL` and `CI_REQUIRE_DB=1`. A test helper creates one migrated template database per test binary and a fresh database per test from it. Without the URL, database tests skip with a message; with `CI_REQUIRE_DB=1`, a missing database fails them. A bind-mounted data directory was rejected because Docker Desktop on the development host cannot share the repository drive (TD-32), and an in-process fake database would not prove the SQL. Covers the Success Criteria.
- KTD10. **Audit rows commit with their action; refusals commit alone.** `store` writes success events in the handler's transaction. A `403` or `409` on a mutation rolls back the request transaction and writes `access.denied` (route, method, reason, permission) in a new one; if that write fails, the response stays `403` or `409` and the failure is logged. Reads, `401` and `429` write no `access.denied`. A redactor blanks keys named `password`, `currentPassword`, `newPassword`, `oneTimePassword`, `token` and `secret` in `data`; later milestones extend the list with their own secret keys. Governs R19.
- KTD11. **Event list fixed in M4:** `auth.login`, `auth.login_failed` (`data.reason`: `unknown_user`, `bad_password`, `disabled`), `auth.logout`, `auth.rate_limited`, `auth.bootstrap_admin` (`data.forced` when `--force` was used), `auth.password_change`, `user.create`, `user.update`, `user.disable`, `user.enable`, `user.password_reset`, `role.assign`, `role.revoke`, `apitoken.create`, `apitoken.revoke`, `project.create`, `access.denied`.
  - A `PATCH` writes `user.disable` or `user.enable` when `disabled` changes, `user.update` when `displayName` or `email` changes, and one `role.assign` or `role.revoke` per changed assignment; a `PATCH` that changes nothing writes nothing. `POST /api/users` writes `user.create` plus one `role.assign` per role.
  - `auth.login_failed` with reason `unknown_user` stores the client address, not the submitted username, because users sometimes type a password into that field. Governs R21.
- KTD12. **Names.** Usernames: 1 to 64 characters from `[A-Za-z0-9._-]`, unique by `lower()`. Project names: 1 to 64 characters, `[a-z0-9][a-z0-9._-]*`, immutable. Display name up to 100 characters; email up to 254, not unique. Passwords are counted in runes, must be valid UTF-8, are not normalized, and a new password must differ from the current one. Governs R4, R5, R18.
- KTD13. **`serve` start-up:** read config, connect with retries for up to 30 seconds, migrate (exit 1 on failure, before listening), load the role matrix, start housekeeping (every 10 minutes: expired sessions, login rows older than an hour), then listen. Errors never print `CI_DATABASE_URL` with its password. Governs R2, R23.
- KTD14. **Dependency licence check as a lint test (TD-33, Go half).** `internal/lint` lists the modules linked into `./cmd/...` with `go list -deps`, reads each module's licence file from the module cache, and fails unless it is MIT, BSD-2-Clause, BSD-3-Clause, ISC or Apache-2.0 and named in NOTICE. An external licence scanner was rejected because it adds a tool dependency and network access to `make lint` for nine modules (the eight M4 adds plus the YAML library).

### High-Level Technical Design

Components and data flow:

```mermaid
flowchart TB
  B[Browser: cookie] --> S
  K[Script: bearer token] --> S
  S[cmd/ci-server and internal/server/cli serve] --> A[internal/server/api: route table and gates]
  A --> AU[internal/server/auth: credentials, hashing, limit, client address]
  A --> R[internal/server/rbac: permissions, Principal.Can, Require]
  A --> ST[internal/server/store: pgx pool, SQL, audit]
  AU --> ST
  ST --> PG[(PostgreSQL 16)]
  M[migrations embedded SQL] --> ST
  C[internal/server/config: CI_ settings] --> S
```

Gate order per request (KTD7):

```mermaid
flowchart TB
  Q[Request] --> H{Authorization header?}
  H -->|yes| T[Look up token hash] --> P
  H -->|no| C[Look up session cookie hash] --> P
  P{Valid credential and enabled user?} -->|no| E401[401 unauthorized]
  P -->|store error| E500[500 internal]
  P -->|yes| X{Cookie and POST, PATCH or DELETE?}
  X -->|yes, header missing| D403a[403 forbidden and access.denied]
  X -->|no, or header ok| O{One-time password pending and route not allowed?}
  O -->|yes| D403b[403 password_change_required, and access.denied on a mutation]
  O -->|no| RQ{rbac.Require}
  RQ -->|missing| D403c[403 forbidden and access.denied]
  RQ -->|ok| HD[Handler: one transaction, audit row inside]
```

Session lifecycle (R10, R14, KTD5):

```mermaid
stateDiagram-v2
  [*] --> Active: login
  Active --> Active: request, last_seen_at refreshed at most once a minute
  Active --> [*]: idle for CI_SESSION_TTL
  Active --> [*]: 7 days after login
  Active --> [*]: logout
  Active --> [*]: user disabled, or password reset by an admin
  Active --> [*]: the user changed their password in another session
```

Data model (`migrations/0001_init.sql`):

```mermaid
erDiagram
  users ||--o{ user_roles : holds
  roles ||--o{ user_roles : grants
  projects |o--o{ user_roles : scopes
  roles ||--o{ role_permissions : has
  permissions ||--o{ role_permissions : in
  users ||--o{ sessions : owns
  users ||--o{ api_tokens : owns
  users |o--o{ audit_log : acts
```

`login_attempts` and `schema_migrations` stand alone. `user_roles` has one partial unique index for the global role (`project_id IS NULL`) and one for `(user_id, project_id)`.

### Output Structure

```text
migrations/
  embed.go
  0001_init.sql
internal/server/
  config/      config.go, config_test.go
  store/       store.go, migrate.go, users.go, projects.go, sessions.go, tokens.go,
               ratelimit.go, audit.go, *_test.go, storetest/storetest.go
  auth/        password.go, secret.go, clientaddr.go, authenticator.go, *_test.go
  rbac/        permissions.go, principal.go, route.go, *_test.go
  api/         server.go, errors.go, json.go, auth.go, me.go, users.go, roles.go,
               projects.go, tokens.go, audit.go, *_test.go
  cli/         cli.go, serve.go, migrate.go, bootstrap.go, cli_test.go
scripts/testdb.sh
deploy/server.Dockerfile
internal/lint/license_test.go
```

### Assumptions

- The user's instruction to proceed without questions covers the planning choices in KTD1 to KTD14; each follows `docs/` or the research notes.
- The last enabled Admin can be disabled or lose the role, or forget their password; `bootstrap-admin` (with `--force` when an enabled Admin remains) on the host is the recovery path (R8).
- A global Admin who holds a lower role in a project can remove that project role; the `role.revoke` row is the only record. Approver rules in M10 must not rely on such a lowered admin being unable to act in that project.
- A user may hold any number of sessions and API tokens.
- Re-enabling a user restores no session and no token; they log in again.

### Sequencing

U1, U2, U3, then U4 and U5 in parallel, then U6, U7 and U8. U9 runs alongside and closes after U8.

### System-Wide Impact

- **Later routes.** Every session- or token-authenticated route added from M5 onward must enter the route table with a permission, a scope and a row in the matrix test (KTD8), including the expected result for the project-only Admin; routes keyed by an object id must call `Principal.Can` with the object's project. The agent API and webhooks below are the only exceptions.
- **Unauthenticated surfaces.** The agent API (`/api/agent/v1`) and webhooks (`/api/hooks/...`) stay outside the gates; M5 and M6 register them on the same server outside the route table, and the matrix test must not require rows for them.
- **Audit.** Later milestones write their documented events through the same store call inside their transactions, and add their secret keys to the redactor (KTD10).
- **Schema ownership.** Each later milestone adds `000N_<name>.sql`; `0001_init.sql` is not edited after this milestone.
- **Agent binary.** `ci-agent` keeps `internal/version.Run`; only `ci-server` moves to `internal/server/cli`.

### Risks & Dependencies

| Risk | Decision |
|---|---|
| The pinned module versions are not fetchable from the container | Stop condition; fall back to the newest fetchable patch of the same minor and note it in KTD2. |
| The toolchain container cannot reach the test database on Docker Desktop | Stop condition; the network join in `scripts/dev.sh` is the only mechanism (KTD9). |
| argon2id at 19 MiB per hash exhausts memory under a login burst | Mitigated by the 4-slot semaphore (KTD4) and the rate limit before hashing (KTD6). |
| Browsers refuse `__Host-` cookies on plain `http://` other than localhost | Accepted: plain HTTP is only for a TLS-terminating proxy in front (R23); documented in `docs/configuration.md`. |
| A handler on a later id-keyed route forgets `Principal.Can` | Mitigated by the matrix caller who is Admin only in an unrelated project (AE1): that caller gets `2xx` from a route that skips the check, so the row's expected `403` fails. Later milestones must fill that column for their routes. |

---

## Implementation Units

### U1. Toolchain: dependencies, test database and licence check

- **Goal:** Make the toolchain container able to build with `pgx/v5` and `x/crypto` and to reach a disposable PostgreSQL.
- **Requirements:** Success Criteria; KTD2, KTD9, KTD14.
- **Dependencies:** None.
- **Files:** `go.mod`, `go.sum`, `scripts/testdb.sh`, `scripts/dev.sh`, `NOTICE`, `internal/lint/license_test.go`, `.gitignore`.
- **Approach:**
  1. Add both modules at the KTD2 versions; run `go mod tidy` in the container.
  2. `scripts/testdb.sh start` creates network `pipelines-dev` if absent and runs `postgres:16-alpine` as `pipelines-testdb` with `--tmpfs /var/lib/postgresql/data`, waiting for `pg_isready`; `stop` removes it.
  3. `scripts/dev.sh` adds the network and `CI_TEST_DATABASE_URL` and `CI_REQUIRE_DB=1` when `pipelines-testdb` is running.
  4. Licence test per KTD14; NOTICE gains one entry for each of the eight linked modules listed in Dependencies / Assumptions.
- **Patterns to follow:** `scripts/dev.sh` header comment and `shortcut:` style; `internal/lint/spdx_test.go` walk helpers.
- **Test scenarios:**
  - The licence test passes for the current module set and names a module whose licence file is missing or not on the allow list.
  - The licence test fails when a linked module is absent from NOTICE.
- **Verification:** with `scripts/testdb.sh start` running, the toolchain container resolves `pipelines-testdb`; `make lint` passes.

### U2. Configuration, store connection and migrations runner

- **Goal:** Read the M4 settings, open the pool, and apply `0001_init.sql` exactly once across concurrent processes.
- **Requirements:** R1, R2, R3, R23; KTD3, KTD5, KTD13.
- **Dependencies:** U1.
- **Files:** `migrations/embed.go`, `migrations/0001_init.sql`, `internal/server/config/config.go`, `internal/server/config/config_test.go`, `internal/server/store/store.go`, `internal/server/store/migrate.go`, `internal/server/store/migrate_test.go`, `internal/server/store/storetest/storetest.go`.
- **Approach:**
  1. `config.Load(getenv)` reads `CI_DATABASE_URL` (required), `CI_LISTEN` (`:8443`), `CI_TLS_CERT` and `CI_TLS_KEY` (both or neither), `CI_SESSION_TTL` (`12h`, positive), `CI_TRUSTED_PROXIES` (comma-separated CIDRs or addresses).
  2. `store.Open` retries the first ping for up to 30 s; `store.Migrate` implements KTD3 over `migrations.FS`.
  3. `0001_init.sql` creates the tables in the High-Level Technical Design and seeds roles, permissions (with `global_only`) and the matrix from `docs/rbac.md` plus `projects.manage`.
  4. `storetest.New(t)` implements KTD9's per-test database.
- **Patterns to follow:** `go:embed` use in `internal/server/tasks/catalog.go`.
- **Test scenarios:**
  - Config: defaults apply; only one TLS setting is an error; `CI_SESSION_TTL=0` and `abc` are errors; a bad CIDR is an error; the error text never contains the database password.
  - Migrate on an empty database creates every table and the seeded matrix; a second run applies nothing.
  - Two goroutines migrating the same empty database at once both succeed and `schema_migrations` holds one row per file.
  - A failing second migration (test-only file set) leaves version 1 applied, returns an error naming the failed file, and a later run with a fixed file applies it.
  - An applied version that no embedded file carries is an error naming that version.
- **Verification:** migration tests pass against the test database.

### U3. Store queries

- **Goal:** One place for every M4 SQL statement, each taking a transaction or the pool explicitly.
- **Requirements:** R4, R7, R10, R11, R13, R14, R16, R18, R19, R20; KTD5, KTD6, KTD10.
- **Dependencies:** U2.
- **Files:** `internal/server/store/users.go`, `projects.go`, `sessions.go`, `tokens.go`, `ratelimit.go`, `audit.go` and a `_test.go` for each.
- **Approach:**
  - Users: create, get by id, get by `lower(username)`, list (cursor on id), update fields, set password and its flag (a reset also deletes the user's sessions and tokens in the same transaction), set disabled (deleting sessions and tokens in the same transaction), replace role assignments (row lock on the user, returning the diff), count enabled global admins.
  - Sessions and tokens: insert, look up by hash joined to an enabled user with expiry decided in SQL, touch when stale by a minute, delete one, delete all for a user (optionally except one).
  - `RecordAttempt(key)` per KTD6 returns the count.
  - Audit: insert with redaction; list newest first with filters `actor` (username), `action`, `targetType` with `targetId`, `since` (inclusive), `until` (exclusive), cursor on id.
  - Unique violations (`23505`) map to a typed conflict error.
- **Test scenarios:**
  - Creating `Dev.Tan` then `dev.tan` returns the conflict error.
  - A session idle past `CI_SESSION_TTL`, or older than 7 days, is not found; a fresh one is found and touched at most once a minute.
  - A token past `expires_at`, or owned by a disabled user, is not found.
  - Disabling a user deletes their sessions and tokens in the same transaction.
  - Replacing roles `[developer global]` with `[viewer global, release_manager in platform]` returns one revoke and two assigns.
  - Six `RecordAttempt` calls within a minute return 1 to 6; a call after the window returns 1.
  - Audit insert redacts `password` and `token` keys at any depth; list filters combine.
- **Verification:** store tests pass against the test database.

### U4. Authentication

- **Goal:** Turn a request into a `Principal` or a typed failure, and hash and check passwords.
- **Requirements:** R5, R6, R9, R10, R11, R12, R13, R14; KTD4, KTD6, KTD7.
- **Dependencies:** U3.
- **Files:** `internal/server/auth/password.go`, `secret.go`, `clientaddr.go`, `authenticator.go`, and their `_test.go` files.
- **Approach:**
  - `HashPassword` and `CheckPassword` per KTD4, with a dummy hash for unknown users and the 4-slot semaphore released on context cancellation.
  - Session id, API token and one-time password generators, and the SHA-256 helper.
  - `ClientAddr` per KTD6.
  - `Authenticator.Authenticate` per KTD7's first gate; it loads the user and role assignments in one query and returns which credential was used.
- **Test scenarios:**
  - A hash verifies its password and rejects another; a PHC string with `m` above the cap is rejected; parameters in the string are honoured.
  - Unknown-user and wrong-password checks both run one argon2id verification.
  - `ClientAddr`: no trusted proxies gives the peer; a trusted peer with `X-Forwarded-For: 1.2.3.4, 10.0.0.5` and `10.0.0.0/8` trusted gives `1.2.3.4`; a junk entry gives the peer; two header lines are joined.
  - `Authorization: Bearer junk` with a valid cookie is unauthenticated (no fallback).
  - A token string without the `cit_` prefix is unauthenticated without a database call.
- **Verification:** auth tests pass; database-backed cases run against the test database.

### U5. RBAC

- **Goal:** Permission names, the role matrix, `Principal.Can`, the route type and `Require`.
- **Requirements:** R15, R16, R17; KTD8.
- **Dependencies:** U3.
- **Files:** `internal/server/rbac/permissions.go`, `principal.go`, `route.go`, `rbac_test.go`.
- **Approach:**
  - Permission constants carry the `docs/rbac.md` names; the global-only set is the one KTD8 lists, read from the `global_only` column U2 seeds.
  - The matrix is loaded from the seeded tables at start, and a test checks it equals the table parsed from `docs/rbac.md`.
  - `Principal.Can(perm, project)` uses the project role when one exists for that project, otherwise the global role; global-only permissions and global reads look at the global role only.
- **Test scenarios:**
  - Covers AE2. The three users of AE2 get exactly the listed permissions in `platform` and `payments`.
  - A user with no role passes only authenticated-only routes.
  - The seeded matrix equals the `docs/rbac.md` permission table plus `projects.manage` for Admin.
  - `Require` with a global-only permission ignores project roles.
- **Verification:** rbac tests pass.

### U6. HTTP API

- **Goal:** Serve the M4 endpoints behind the gates, with the documented error body and pagination.
- **Requirements:** R6 to R14, R16 to R22; KTD7, KTD8, KTD10, KTD11, KTD12.
- **Dependencies:** U4, U5.
- **Files:** `internal/server/api/server.go`, `errors.go`, `json.go`, `auth.go`, `me.go`, `users.go`, `roles.go`, `projects.go`, `tokens.go`, `audit.go`, `helpers_test.go`, `auth_test.go`, `users_test.go`, `tokens_test.go`, `audit_test.go`.
- **Approach:**
  - Routes, with the permission, scope (KTD8) and session-only flag each one gets; U9 records them in `docs/api/rest.md`:

    | Route | Permission | Scope | Session only |
    |---|---|---|---|
    | `POST /api/auth/login` | public | | |
    | `POST /api/auth/logout` | authenticated (session) | | yes |
    | `GET /api/me`, `POST /api/me/password` | authenticated | | |
    | `GET /api/me/tokens`, `DELETE /api/me/tokens/{id}` | authenticated | | |
    | `POST /api/me/tokens` | authenticated | | yes |
    | `GET /api/roles`, `GET /api/projects` | authenticated (projects filtered per R18) | | |
    | `GET /api/users`, `GET /api/users/{id}`, `GET /api/audit` | `*.read` | Global | |
    | `POST /api/users`, `POST /api/users/{id}/password-reset` | `users.manage` | Global | yes |
    | `PATCH /api/users/{id}`, `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` | `users.manage` | Global | |
    | `POST /api/projects` | `projects.manage` | Global | |
  - JSON bodies: at most 1 MiB, unknown fields rejected, `400 bad_request` on any shape error. Lists: `limit` default 50, over 200 clamped, below 1 rejected; opaque base64url cursor.
  - Login sets `__Host-ci_session` without `Max-Age`; an invalid cookie gets `401` and a clearing `Set-Cookie`. Login and `GET /api/me` return `mustChangePassword`.
  - `PATCH /api/users/{id}` takes `displayName`, `email`, `disabled` and `roles` (absent means unchanged, `[]` means none; elements `{role, project}` with `project` a name or `null`; duplicate scopes or unknown names give `400`).
  - Password change counts against the username limit (R11); a wrong current password is `403 forbidden`.
  - `POST /api/me/tokens` needs a session credential (R13); deleting a token the caller does not own is `404`.
  - Unknown `/api/...` paths return the JSON `404`.
- **Patterns to follow:** error envelope and codes in `docs/api/rest.md`.
- **Test scenarios:**
  - Login: correct gives `200`, cookie flags `HttpOnly; Secure; SameSite=Strict; Path=/`, and an `auth.login` row; wrong password and unknown user give identical `401` bodies with `auth.login_failed` rows naming the reason; a disabled user gets the same `401` with reason `disabled`.
  - Covers AE4. Five failures then a correct password from one address give `429` and one `auth.rate_limited` row; a different username from the same address is refused once the address key passes 5; the same username from a second address still logs in; a 51st attempt for one username across addresses within a minute gives `429`.
  - Login without `X-Requested-With: ci` gives `403` and sets no cookie.
  - Covers AE3 (API half). A user with a one-time password gets `403 password_change_required` on `GET /api/users`, `200` on `GET /api/me`, and full access after `POST /api/me/password`; reusing the one-time password as the new one gives `400`.
  - Password change ends the caller's other sessions but keeps the current one.
  - Covers AE5. Cookie `POST /api/users` without `X-Requested-With` gives `403`; with `X-Requested-With: CI` (wrong case) gives `403`; bearer `POST /api/projects` without the header gives `201`.
  - Covers AE6. Disabling a user makes their cookie and token return `401`; re-enabling does not revive them.
  - An admin password reset makes the user's old cookie and old token return `401`; `POST /api/users` and the reset with a bearer token give `403`.
  - Covers AE7. A Developer's `POST /api/users` gives `403` naming `users.manage`, one `access.denied` row, and no `user.create` row.
  - `POST /api/users` returns `oneTimePassword` once; the same username in another case gives `409` and `access.denied` with reason `conflict`.
  - A `PATCH` roles diff writes the matching `role.assign` and `role.revoke` rows; an empty change writes none.
  - Token: created from a session, the value is shown once with the `cit_` prefix; creation with a bearer gives `403`; `expiresInDays` of `0` or `366` gives `400`; a revoked token gives `401`.
  - Projects: Admin creates `platform`; `platform` again gives `409`; `Platform` and `bad name` give `400` (KTD12 allows lowercase only); a user with only a `payments` role lists only `payments`; a user with no role lists none.
  - Audit list: newest first, filters and cursor; `limit=500` returns at most 200; `cursor=garbage` gives `400`; `targetId` without `targetType` gives `400`; a Viewer can read it; a user with only project roles gets `403`.
  - A store failure during authentication returns `500 internal` (closed pool).
- **Verification:** api tests pass against the test database.

### U7. `ci-server` commands and server image

- **Goal:** `ci-server serve`, `migrate`, `bootstrap-admin` and `version`, plus a buildable server image.
- **Requirements:** R2, R3, R8, R23; KTD1, KTD13.
- **Dependencies:** U6.
- **Files:** `internal/server/cli/cli.go`, `serve.go`, `migrate.go`, `bootstrap.go`, `cli_test.go`, `cmd/ci-server/main.go`, `deploy/server.Dockerfile`, `deploy/docker-compose.yml`, `.gitignore`.
- **Approach:**
  - `cli.Run` dispatches the subcommands; `version` keeps its current output.
  - `serve` follows KTD13, serves TLS when both files are set, and shuts down gracefully on SIGINT or SIGTERM.
  - `bootstrap-admin` migrates first, then in one transaction holding `pg_advisory_xact_lock(3)`: refuse if an enabled global Admin exists and `--force` is absent; otherwise create or re-enable the user per R8, write `auth.bootstrap_admin`, and print only the one-time password on stdout.
  - The image builds static binaries in `golang:1.27` and runs as a non-root user; compose mounts `deploy/tls` (gitignored, inside the repository) for `CI_TLS_CERT` and `CI_TLS_KEY`.
- **Test scenarios:**
  - Covers AE3 (command half). `bootstrap-admin --username admin` on a new database prints a password that logs in; a second run exits 1 with a message on stderr.
  - `bootstrap-admin` for an existing disabled Developer with a `platform` role makes them an enabled global Admin, keeps the project role, and removes old sessions and tokens.
  - Two concurrent `bootstrap-admin` runs create exactly one admin.
  - `bootstrap-admin --force --username admin` while `admin` is enabled issues a new one-time password, ends that user's sessions and tokens, and writes `auth.bootstrap_admin` with `forced: true`.
  - An unknown subcommand prints usage on stderr and exits 2; `version` prints `ci-server dev`.
  - `serve` with only `CI_TLS_CERT` set exits 1 before connecting.
  - `serve` against a migrated database answers `GET /api/me` with `401` on a free local port.
- **Verification:** cli tests pass; `docker build -f deploy/server.Dockerfile .` succeeds.

### U8. RBAC matrix acceptance test

- **Goal:** Prove every registered route against every role.
- **Requirements:** R15, R16, R17; AE1, AE2.
- **Dependencies:** U6.
- **Files:** `internal/server/api/matrix_test.go`.
- **Approach:** One table row per route: method, path with ids filled from fixtures, a valid body, and the expected class (`2xx` or `403`) for admin, release_manager, developer, viewer, no role, and Admin only in project `other`, plus anonymous `401`. Logins for the callers are made once in setup or by inserting sessions directly, so the rate limit does not interfere. The test fails when a production route has no row, so later milestones must add theirs. A test-only route under `/api/projects/{p}/` proves the project branch for the AE2 users.
- **Test scenarios:**
  - Covers AE1. Every M4 route with the six callers and an anonymous caller returns its expected class; the project-only Admin gets `403` on every global-scope route.
  - Covers AE2. The test-only project route requiring `releases.approve` returns `2xx` for `rm.lee` in `platform` and `403` in `payments`; one requiring `pipelines.manage` returns `2xx` for `ops.wong` in `payments` only; a global Admin who is a Viewer in `platform` gets `403` there.
  - A production route missing from the table fails the test with its method and pattern.
- **Verification:** the matrix test passes against the test database.

### U9. Documentation

- **Goal:** The docs describe what M4 built, and the open items it settled are closed.
- **Requirements:** R21 (event list), all M4 decisions.
- **Dependencies:** None to start; final pass after U8.
- **Files:** `docs/rbac.md`, `docs/api/rest.md`, `docs/configuration.md`, `docs/security.md`, `docs/architecture.md`, `docs/web-ui.md`, `docs/tech-debt.md`, `docs/roadmap.md`, `README.md`, `docs/adr/0012-sessions-tokens-and-route-permissions.md`.
- **Approach:**
  - `rbac.md`: `projects.manage`, the event list (KTD11), the settled open items, one role per scope, the R11 login limits, session-only routes, `bootstrap-admin --force`, and that a self password change keeps API tokens (revoke them when recovering from a compromise).
  - `rest.md`: the M4 endpoints with bodies, `password_change_required`, `internal`, limit default and cap; `*.read` instead of `users.read`.
  - `configuration.md`: `CI_TRUSTED_PROXIES`; `serve` migrates; `CI_SESSION_TTL` is the idle timeout.
  - `architecture.md`: package table additions, the `go.yaml.in/yaml/v3` path, advisory lock keys 1 to 3.
  - `web-ui.md`: close the M4 TBDs (A1, audit read, default role).
  - `tech-debt.md`: TD-14 note (lock done), TD-33 Go half resolved, new rows for any `shortcut:` added.
  - `architecture.md` dependency list: it names direct dependencies; the licence test covers the modules they require.
  - `README.md`: ADR 0012 in the index; development notes for `scripts/testdb.sh`.
- **Test expectation:** none -- documentation; the brand and SPDX lint tests cover the files.
- **Verification:** no `TBD` left for M4 items in the touched docs; the lint tests pass.

---

## Verification Contract

| Gate | Command (from the repository root on the host) | Proves |
|---|---|---|
| Format | `scripts/dev.sh sh -c 'test -z "$(gofmt -l .)"'` | gofmt clean |
| Modules | `scripts/dev.sh go mod tidy -diff` | go.mod and go.sum match the imports |
| Tests with database | `scripts/testdb.sh start`, then `scripts/dev.sh make test` | All tests, database tests included (`CI_REQUIRE_DB=1` turns a skip into a failure) |
| Lint and builds | `scripts/dev.sh make lint cross` | vet, staticcheck, licence check, Linux and Windows agent builds |
| Without database | `scripts/testdb.sh stop`, then `scripts/dev.sh make test` | Database tests skip with a message; everything else passes |
| Image | `docker build -f deploy/server.Dockerfile .` | The server image builds |

## Definition of Done

- Every unit's verification holds and every gate in the Verification Contract passes.
- The RBAC matrix test passes and covers every production route.
- No `TBD` remains in the `docs/rbac.md` open items that M4 owns; ADR 0012 matches the code.
- Every `shortcut:` comment has a `docs/tech-debt.md` row.
- No abandoned or experimental code is left in the diff; the test database container is stopped.
- No commit is made (user directive: commit at M15 or on request).
