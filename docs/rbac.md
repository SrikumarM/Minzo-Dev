# Access control (RBAC)

> Status: implemented in milestone M4, with the pool, agent, registration token and environment routes added in M5, the connection, pipeline, manual queue and run routes in M6, the run cancel, authorize, stage start and timeline routes in M7, the dispatch logs route in M8, the run redeploy route in M9, the approvals and environment checks routes with the approval rules in M10, and the runs list, task list, parameters and current deployments routes in M14. The permissions of objects that later milestones add are not implemented yet.

This document describes the four roles, the permission matrix, project-scoped roles, authentication (passwords, sessions, API tokens) and the audit log.

Related: [security.md](security.md), [api/rest.md](api/rest.md), [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve).

## Contents

- [Roles](#roles)
- [Permission matrix](#permission-matrix)
- [Project-scoped vs global roles](#project-scoped-vs-global-roles)
- [Enforcement](#enforcement)
- [Authentication](#authentication)
- [Audit log](#audit-log)
- [Open items](#open-items)

## Roles

The roles are seeded at install time (`roles`, `role_permissions`).

| Role | Identifier | Intended for |
|---|---|---|
| Admin | `admin` | Platform operators: users, connections, secrets, agents, environments and their checks |
| Release Manager | `release_manager` | People who release to production: approve, redeploy, queue and cancel runs |
| Developer | `developer` | Teams that own pipelines: create and edit pipelines, queue and cancel runs |
| Viewer | `viewer` | Read-only access to pipelines, runs, logs and environments |

The role identifiers are the values used in an approval check's `approverRoles`.

## Permission matrix

| Permission | Covers | Admin | Release Manager | Developer | Viewer |
|---|---|:-:|:-:|:-:|:-:|
| `users.manage` | Users and role assignments | ✔ | | | |
| `projects.manage` | Create projects | ✔ | | | |
| `connections.manage` | Service connections (git hosts, registries, generic) | ✔ | | | |
| `secrets.manage` | Variable groups with secrets, secure files | ✔ | | | |
| `tasks.import` | Import plugin task bundles | ✔ | | | |
| `pools.manage` | Agent pools | ✔ | | | |
| `agents.manage` | Enable/disable agents, user capabilities, delete agents | ✔ | | | |
| `regtokens.manage` | Registration tokens | ✔ | | | |
| `environments.manage` | Environments, their resources (tags, remove) and checks | ✔ | | | |
| `pipelines.manage` | Create and edit pipelines, connection binding, pipeline settings variables | ✔ | | ✔ | |
| `runs.queue` | Queue a run, authorize a run from a fork, start a manual stage | ✔ | ✔ | ✔ | |
| `runs.cancel` | Cancel a run | ✔ | ✔ | ✔ | |
| `releases.approve` | Approve or reject a pending approval | ✔ | ✔ | | |
| `runs.redeploy` | Redeploy a historic run | ✔ | ✔ | | |
| `*.read` | Every read endpoint | ✔ | ✔ | ✔ | ✔ |

Notes:

- A Developer cannot approve a production release or redeploy a historic build, even for pipelines they own.
- A Release Manager cannot change environment checks. The people who pass the gate cannot move it.
- Read access shows masked logs. The agent masks them before upload, and the server masks them again before it stores them ([security.md](security.md#5-masking-pass-2-server)). Secret values and secure file content are write-only through the API; no read endpoint returns them, and a reader sees a group's plain values and the names of its secrets.

Route to permission, in short (full list in [api/rest.md](api/rest.md)):

| Route | Permission |
|---|---|
| `GET /api/**` | `*.read`, except `GET /api/me`, `/api/me/tokens`, `/api/roles` and `/api/projects`, which need only a signed-in caller, and `GET /api/regtokens`, which needs `regtokens.manage` |
| `POST /api/projects` | `projects.manage` |
| `POST /api/projects/{p}/pipelines` | `pipelines.manage` |
| `POST /api/projects/{p}/pipelines/{id}/runs` | `runs.queue` |
| `GET /api/projects/{p}/pipelines/{id}/parameters` | `runs.queue`, because it may fetch from the git host (M14) |
| `GET /api/runs?project={p}` | `*.read`, in project `{p}` (M14) |
| `GET /api/runs/{id}`, `GET /api/runs/{id}/timeline` | `*.read`, in the run's project |
| `GET /api/dispatches/{id}/logs` | `*.read`, in the project of the dispatch's run |
| `POST /api/runs/{id}/cancel` | `runs.cancel`, in the run's project |
| `POST /api/runs/{id}/authorize`, `POST /api/runs/{id}/stages/{name}/start` | `runs.queue`, in the run's project |
| `POST /api/runs/{id}/redeploy` | `runs.redeploy`, in the run's project |
| `POST /api/approvals/{id}/approve`, `…/reject` | `*.read`, in the run's project, then the approval rules below in the handler |
| `POST /api/environments`, `POST …/{id}/checks`, `PATCH` and `DELETE …/{id}/resources/{resourceId}` | `environments.manage`, in the environment's project |
| `POST /api/pools` | `pools.manage` |
| `PATCH /api/agents/{id}`, `DELETE /api/agents/{id}` | `agents.manage` |
| `GET /api/regtokens`, `POST /api/regtokens`, `POST /api/regtokens/{id}/revoke` | `regtokens.manage` |
| `/api/connections` (writes) | `connections.manage` |
| `/api/variable-groups`, `/api/secure-files` (writes) | `secrets.manage` |
| `/api/tasks` (writes) | `tasks.import` |
| `/api/users` (writes) | `users.manage` |

## Project-scoped vs global roles

A role assignment (`user_roles`) has an optional project:

| `project_id` | Meaning |
|---|---|
| `null` | Global role: applies to every project |
| set | Project-scoped role: applies inside that project only |

A user holds at most one global role and at most one role in each project. A new user holds no role: they can sign in and read only their own account until an admin assigns one.

**Project-scoped roles override global ones.** Inside a project, a user's project role is used instead of their global role, even when it is lower: a global Admin who is a Viewer in `platform` holds only `*.read` there. They still hold every global-only permission below, so they can change their own role back. The `role.revoke` row is the record when they do.

| User | Global role | Project role | Effective in `platform` | Effective in `payments` |
|---|---|---|---|---|
| `dev.tan` | Developer | none | Developer | Developer |
| `rm.lee` | Developer | Release Manager in `platform` | Release Manager | Developer |
| `ops.wong` | Viewer | Developer in `payments` | Viewer | Developer |

Pools, agents, registration tokens, tasks, users, projects and the audit log have no project. Only global roles govern them:

- `users.manage`, `projects.manage`, `pools.manage`, `agents.manage`, `regtokens.manage` and `tasks.import` are judged on the global role wherever they are asked (`permissions.global_only` in the database).
- Reading users, pools, agents and the audit log needs `*.read` in a global role. A user who holds only project roles cannot read them.

Environments belong to a project, so their routes are judged in the environment's project. `GET /api/environments` lists every environment to a caller with a global role, and otherwise the environments of the projects where the caller holds a role.

`GET /api/projects` returns every project to a caller with a global role, and otherwise only the projects where the caller holds a role.

## Enforcement

- Every `/api/*` route is declared in one table with the permission it needs, or that it needs only a signed-in caller, and the scope that permission is judged in. Login is the only public route.
- Every request passes the same gates, in this order:
  1. authentication: no valid session or token gives `401 unauthorized`
  2. the CSRF header, for a mutation authenticated by the session cookie ([CSRF header](#csrf-header))
  3. the one-time password: until the user replaces it, every call except `GET /api/me`, `POST /api/me/password` and logout gives `403` with code `password_change_required`
  4. session-only routes refuse API tokens with `403 forbidden`: creating an API token, creating a user, resetting a password, and logout. A stolen token therefore cannot mint a lasting login
  5. `rbac.Require`: a missing permission gives `403 forbidden` naming it

  A database error at any gate gives `500 internal`, never a pass.
- A route under `/api/projects/{p}/` is judged in project `{p}`. A route keyed by an object id (for example `/api/runs/{id}`) first checks that the caller holds the permission globally or in some project; the handler then checks the object's own project. The environment routes work this way since M5, the connection routes and `GET /api/runs/{id}` since M6, and the other `/api/runs/{id}…` routes since M7: a caller who cannot read the object's project gets `404 not_found`, as if it did not exist, and one who can read it but lacks the permission gets `403 forbidden`. The pipeline routes (`/api/projects/{p}/pipelines…`) are judged in project `{p}`.
- The approve and reject routes are gated at `*.read` in the run's project, so a listed user without `releases.approve` can answer a `ManualApproval@1` step. The handler applies the rules of the approval's kind, after a `409` for an approval that is no longer pending, is past its expiry, or whose run was asked to cancel:
  - environment approval: `releases.approve` in the run's project (`403` without it); the user's effective role in that project (their project role, else their global role) in the check's `approverRoles`, or their username in `approverUsers` (`403`); not the run's requester, unless `allowRequester` is set (`409`)
  - `ManualApproval@1` approval: `releases.approve` in the run's project, or the username in `approvers` (`403`); not the run's requester when `allowApproversToApproveTheirOwnRuns` is `false` (`409`)
  - one decision per user per approval (`409`)

  See [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve) and [tasks/ManualApproval.md](tasks/ManualApproval.md).
- Every mutation refused with `403` or `409` by a signed-in caller writes one `access.denied` row, in its own transaction. Refused reads, `401` and `429` write none.
- The agent API (`/api/agent/v1`) does not use RBAC. It has its own route table and gate, which read only the `Authorization` header: the agent secret (`cas_…`), plus the job token (`X-Job-Token`) on job-scoped calls. Cookies are ignored and no CSRF header is needed. An API token gets `401` there, and the user API gives `401` to an agent secret. See [api/agent-protocol.md](api/agent-protocol.md#authentication).
- The webhook endpoint (`/api/hooks/{connectionId}`) has no session and sits outside both route tables. It is verified with the connection's webhook secret. See [security.md](security.md#webhook-verification).
- The git proxy (`/api/agent/v1/git/…`) sits outside both route tables too. It accepts only a running dispatch's job token, as `Authorization: Bearer`. See [api/agent-protocol.md](api/agent-protocol.md#git-smart-http-proxy).

## Authentication

### Passwords

- Hashed with **argon2id**: 19 MiB of memory, 2 passes, 1 thread, a 16-byte salt and a 32-byte key, stored as a PHC string. The server computes at most 4 hashes at once.
- A password is 12 to 256 characters. There are no other composition rules.
- Login: `POST /api/auth/login` with username and password. An unknown username and a wrong password give the same `401 unauthorized` in comparable time. A disabled user gets the same answer.
- An admin never sets a password. Creating a user and resetting a password return a one-time password, shown once. The user must replace it before doing anything else ([Enforcement](#enforcement)).
- A user changes their own password with `POST /api/me/password`, sending the current one. This ends all of their other sessions. Their API tokens are kept: after a compromise, revoke them too.
- An admin password reset ends the user's sessions and deletes their API tokens.

### Login rate limit

Every login attempt counts against three limits, shared by all server replicas:

| Limit | Per minute |
|---|---|
| One client address, any username | 5 |
| One username from one client address | 5 |
| One username, all addresses | 50 |

The limits are counted in the order of the table, and counting stops at the first one passed: the server answers `429 rate_limited` without checking the password, and writes one `auth.rate_limited` row (`data.limit`, `data.address`, and the user as target when the username exists) when a limit is first passed in its minute. A refused attempt therefore never counts against the username, so one address adds at most 5 a minute to a user's count and cannot lock that user out. An IPv6 client is counted by its /64. Password changes count against the two username limits.

The client address is the TCP peer, or, when the peer is a trusted proxy (`CI_TRUSTED_PROXIES`, see [configuration.md](configuration.md)), the rightmost `X-Forwarded-For` entry that is not a trusted proxy.

### Sessions

A successful login sets a session cookie. Its id is a row in `sessions`.

| Property | Value |
|---|---|
| Name | `__Host-ci_session`: browsers accept it only with `Secure`, `Path=/` and no `Domain` |
| `HttpOnly` | yes: scripts cannot read it |
| `Secure` | yes: sent over HTTPS only |
| `SameSite` | `Strict` |
| Idle timeout | `CI_SESSION_TTL`, default 12 h (see [configuration.md](configuration.md)) |
| Lifetime | 7 days after login, whatever the activity |

The cookie value is 32 random bytes; the `sessions` row stores only its SHA-256. Expiry is decided by the database clock, so every replica agrees. `POST /api/auth/logout` deletes the session. Disabling a user or resetting their password ends all of their sessions.

### CSRF header

Login, and every mutation (`POST`, `PATCH`, `DELETE`) authenticated by the session cookie, must send:

```
X-Requested-With: ci
```

A cross-site form or image request cannot set this header. Together with `SameSite=Strict` it blocks cross-site request forgery. Without it the server answers `403 forbidden`. The SPA sends it on every call. Calls authenticated by an API token do not need it, because a browser never attaches a bearer token by itself.

### API tokens

For scripts and automation:

```
Authorization: Bearer <api token>
```

- A user creates, lists and revokes their own tokens (`/api/me/tokens`, see [api/rest.md](api/rest.md#api-tokens)). Only a signed-in browser session can create one; a token cannot create another.
- The value is `cit_` followed by 43 characters. It is shown once at creation and stored only as a SHA-256 (`api_tokens.token_hash`).
- Each token belongs to a user and acts with that user's roles.
- A token expires after 90 days by default, at most 365. `last_used_at` is updated on use, at most once a minute, so stale tokens are easy to find.
- An admin with `users.manage` lists and revokes any user's tokens. Disabling a user or resetting their password deletes their tokens.

### Bootstrap admin

On a fresh install there are no users. Create the first admin on the server host:

```bash
ci-server bootstrap-admin --username admin
# prints a one-time password
```

Log in with the one-time password and choose your own. Then create named accounts for each operator and stop using the bootstrap account for daily work.

The command refuses while any enabled global Admin exists. When every admin is locked out or has forgotten their password, run it on the host with `--force`: it makes the named user an enabled global Admin with a new one-time password, keeps their project roles, and ends their sessions and API tokens. The `auth.bootstrap_admin` row records `"forced": true`.

### Single sign-on

An OIDC provider (for example the company SSO) is a later add-on.

## Audit log

Every privileged action and every denied mutation writes one `audit_log` row:

| Column | Contents |
|---|---|
| `at` | Timestamp |
| `actor_user_id` | User, or empty for system actions (agent registration, watchdog, scheduler) |
| `action` | Event name, see below |
| `target_type`, `target_id` | What was acted on, for example `approval` / `512` |
| `data` | JSON details. The values of the keys `password`, `currentPassword`, `newPassword`, `oneTimePassword`, `token`, `secret`, `registrationToken`, `agentSecret`, `jobToken`, `auth` and `webhookSecret` are replaced with `***` at any depth. The whole value goes, so nothing under a connection's `auth` is kept |

Example:

```json
{
  "id": 88213,
  "at": "2026-10-20T09:12:44Z",
  "actor": "rm.lee",
  "action": "approval.approve",
  "targetType": "approval",
  "targetId": "512",
  "data": {"runId": 1234, "stage": "Deploy_production", "environment": "production",
           "comment": "CAB-2291 approved. Releasing 20261020.3."}
}
```

A success row commits in the same transaction as the action it records, so there is never a row for an action that did not happen.

Events. The auth, user, role, API token, project and denial events are written since milestone M4. The pool, agent, registration token and environment events, except `environment.checks.update`, are written since M5. The connection events, `pipeline.create` and `run.queue` are written since M6, `run.cancel`, `run.authorize` and `run.stage.start` since M7, `run.redeploy` since M9, and `environment.checks.update`, `approval.approve`, `approval.reject` and `approval.expire` since M10. Later milestones write the events of their areas.

| Area | Events |
|---|---|
| Auth | `auth.login`, `auth.login_failed` (`data.reason`: `unknown_user`, `bad_password` or `disabled`), `auth.logout`, `auth.rate_limited`, `auth.bootstrap_admin` (`data.forced`), `auth.password_change` |
| Users and roles | `user.create`, `user.update` (display name or email), `user.disable`, `user.enable`, `user.password_reset`, `role.assign`, `role.revoke` (one row per changed assignment) |
| API tokens | `apitoken.create`, `apitoken.revoke` |
| Projects | `project.create` |
| Connections | `connection.create`, `connection.update`, `connection.delete` |
| Secrets | `variablegroup.create`, `variablegroup.update`, `variablegroup.delete`, `securefile.upload`, `securefile.delete` |
| Tasks | `task.import` |
| Pools and agents | `pool.create`, `agent.register`, `agent.reregister`, `agent.update` (enable, disable, capabilities), `agent.delete` |
| Registration tokens | `regtoken.create`, `regtoken.revoke` |
| Environments | `environment.create`, `environment.checks.update`, `environment.resource.update`, `environment.resource.remove` |
| Pipelines | `pipeline.create`, `pipeline.update` |
| Runs | `run.queue`, `run.cancel`, `run.authorize`, `run.stage.start`, `run.redeploy` |
| Approvals | `approval.approve`, `approval.reject`, `approval.expire` (system) |
| Denials | `access.denied` (any mutation refused with `403` or `409`, with the route, method, reason and missing permission) |

`auth.login_failed` for an unknown user records the client address but not the submitted username, because people sometimes type their password into that field.

`agent.register` and `agent.reregister` have no actor: the agent registers itself with a registration token. Their `data` holds the agent's name, pool and environments, `registrationTokenId`, `registrationTokenName` and `clientAddress`, so an admin can find every agent a leaked token registered. A pool a token creates writes `pool.create` with `"autoCreated": true` and the token id. No row holds a token or secret value.

`GET /api/audit` lists the log newest first, filtered by actor, action, target and time range ([api/rest.md](api/rest.md#audit-log)). It needs `*.read` in a global role.

`connection.create` and `connection.update` record the fields the request set; `connection.create` also records the name, kind and URL. A changed `auth` or `webhookSecret`, cleared ones included, shows as `"***"`, so a secret change is visible without its value. `pipeline.create` records the names of the pipeline-settings variables, not their values. `run.queue` records the project, pipeline, run number, build number, branch and commit; only manual runs write it, because triggered runs have no actor. `run.cancel` and `run.authorize` record the project, pipeline and run number, and `run.stage.start` also the stage. `run.redeploy` records the project, pipeline, the new run's number and build number, and `redeployOfRunId`, the source run; its target is the new run. A repeated cancel writes no row, and neither does a `pr.autoCancel` cancel or a `runLatest` cancel, which have no actor. `environment.checks.update` records the project, the environment and the old and new lists. `approval.approve` and `approval.reject` record the run, project, pipeline, stage, the environment (or the job of a `ManualApproval@1` approval), the decision and the comment; the target is the approval. `approval.expire` has no actor. `variablegroup.create`, `variablegroup.update` and `variablegroup.delete` record the project and name, and the first two the variables, each secret as `"***"`. `securefile.upload` and `securefile.delete` record the project, name and size, never the content.

Git host settings use the existing events ([git-hosts.md](git-hosts.md#2-trigger-modes)). A change to a connection's `triggerMode`, `pollIntervalSeconds` or `reportStatus` is recorded as `connection.update`. A change to a pipeline's `statusName` is recorded as `pipeline.update`. No new permission covers them: connection fields need `connections.manage`, and `statusName` needs `pipelines.manage`.

## Open items

None. Milestone M4 settled the eight items this page listed: project roles lower global ones, the API token endpoints and lifetime, the `CI_SESSION_TTL` default, the CSRF rule for tokens, the forced first password change, the argon2id parameters, the audit read endpoint and the cookie name. See [ADR 0012](adr/0012-sessions-tokens-and-route-permissions.md).
