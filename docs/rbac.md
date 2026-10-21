# Access control (RBAC)

> Status: design specification (Phase A). Not implemented yet.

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
| `connections.manage` | Service connections (git hosts, registries, generic) | ✔ | | | |
| `secrets.manage` | Variable groups with secrets, secure files | ✔ | | | |
| `tasks.import` | Import plugin task bundles | ✔ | | | |
| `pools.manage` | Agent pools | ✔ | | | |
| `agents.manage` | Enable/disable agents, user capabilities, delete agents | ✔ | | | |
| `regtokens.manage` | Registration tokens | ✔ | | | |
| `environments.manage` | Environments, their resources (tags, remove) and checks | ✔ | | | |
| `pipelines.manage` | Create and edit pipelines, connection binding, pipeline settings variables | ✔ | | ✔ | |
| `runs.queue` | Queue a run | ✔ | ✔ | ✔ | |
| `runs.cancel` | Cancel a run | ✔ | ✔ | ✔ | |
| `releases.approve` | Approve or reject a pending approval | ✔ | ✔ | | |
| `runs.redeploy` | Redeploy a historic run | ✔ | ✔ | | |
| `*.read` | Every read endpoint | ✔ | ✔ | ✔ | ✔ |

Notes:

- A Developer cannot approve a production release or redeploy a historic build, even for pipelines they own.
- A Release Manager cannot change environment checks. The people who pass the gate cannot move it.
- Read access shows masked logs. Secret values are write-only through the API; no read endpoint returns them.

Route to permission, in short (full list in [api/rest.md](api/rest.md)):

| Route | Permission |
|---|---|
| `GET /api/**` | `*.read` |
| `POST /api/projects/{p}/pipelines` | `pipelines.manage` |
| `POST /api/projects/{p}/pipelines/{id}/runs` | `runs.queue` |
| `POST /api/runs/{id}/cancel` | `runs.cancel` |
| `POST /api/runs/{id}/redeploy` | `runs.redeploy` |
| `POST /api/approvals/{id}/approve`, `…/reject` | `releases.approve` + approval rules |
| `POST /api/environments`, `…/{id}/checks`, `…/{id}/resources` | `environments.manage` |
| `POST /api/pools` | `pools.manage` |
| `PATCH /api/agents/{id}`, `DELETE /api/agents/{id}` | `agents.manage` |
| `POST /api/regtokens` | `regtokens.manage` |
| `/api/connections` (writes) | `connections.manage` |
| `/api/variable-groups`, `/api/secure-files` (writes) | `secrets.manage` |
| `/api/tasks` (writes) | `tasks.import` |
| `/api/users`, `/api/roles` (writes) | `users.manage` |

## Project-scoped vs global roles

A role assignment (`user_roles`) has an optional project:

| `project_id` | Meaning |
|---|---|
| `null` | Global role: applies to every project |
| set | Project-scoped role: applies inside that project only |

**Project-scoped roles override global ones.** Inside a project, a user's project role is used instead of their global role.

| User | Global role | Project role | Effective in `platform` | Effective in `payments` |
|---|---|---|---|---|
| `dev.tan` | Developer | none | Developer | Developer |
| `rm.lee` | Developer | Release Manager in `platform` | Release Manager | Developer |
| `ops.wong` | Viewer | Developer in `payments` | Viewer | Developer |

Pools, agents, registration tokens, tasks and users have no project. Only global roles govern them.

## Enforcement

- Every `/api/*` route is wrapped in `rbac.Require("<permission>")`. A missing permission returns `403 forbidden`.
- Approvals add three rules on top of `releases.approve`:
  1. the user is in the check's `approverRoles` or `approverUsers`
  2. the user is not the run's requester, unless `allowRequester` is set
  3. one decision per user per approval

  See [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve).
- Every denied mutation is written to the audit log.
- The agent API (`/api/agent/v1`) does not use RBAC. It authenticates with the agent secret and job tokens. See [api/agent-protocol.md](api/agent-protocol.md).
- The webhook endpoint (`/api/hooks/{connectionId}`) has no session. It is verified with the connection's webhook secret. See [security.md](security.md#webhook-verification).

## Authentication

### Passwords

- Hashed with **argon2id**.
- Login: `POST /api/auth/login` with username and password.
- **Rate limit:** 5 attempts per minute per user, and 5 per minute per IP address. Beyond that the server answers `429 rate_limited`.

### Sessions

A successful login sets a session cookie. Its id is a row in `sessions`.

| Property | Value |
|---|---|
| `HttpOnly` | yes: scripts cannot read it |
| `Secure` | yes: sent over HTTPS only |
| `SameSite` | `Strict` |
| Idle timeout | 12 h |
| Lifetime | `CI_SESSION_TTL` (see [configuration.md](configuration.md)) |

`POST /api/auth/logout` deletes the session.

### CSRF header

Every mutation (`POST`, `PATCH`, `DELETE`) must send:

```
X-Requested-With: ci
```

A cross-site form or image request cannot set this header. Together with `SameSite=Strict` it blocks cross-site request forgery. The SPA sends it on every call.

### API tokens

For scripts and automation:

```
Authorization: Bearer <api token>
```

- Stored hashed (`api_tokens.token_hash`). The value is shown once at creation.
- Each token belongs to a user and acts with that user's roles.
- Optional `expires_at`. `last_used_at` is updated on use, so stale tokens are easy to find.

### Bootstrap admin

On a fresh install there are no users. Create the first admin on the server host:

```bash
ci-server bootstrap-admin --username admin
# prints a one-time password
```

Log in, then create named accounts for each operator and stop using the bootstrap account for daily work.

### Single sign-on

An OIDC provider (for example the company SSO) is a later add-on.

## Audit log

Every privileged action and every denied mutation writes one `audit_log` row:

| Column | Contents |
|---|---|
| `at` | Timestamp |
| `actor_user_id` | User, or empty for system actions (watchdog, scheduler) |
| `action` | Event name, see below |
| `target_type`, `target_id` | What was acted on, for example `approval` / `512` |
| `data` | JSON details. Secret values are redacted |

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

Events. The names are proposed; the final list is fixed in milestone M4.

| Area | Events |
|---|---|
| Auth | `auth.login`, `auth.login_failed`, `auth.logout`, `auth.rate_limited`, `auth.bootstrap_admin` |
| Users and roles | `user.create`, `user.update`, `user.disable`, `role.assign`, `role.revoke` |
| API tokens | `apitoken.create`, `apitoken.revoke` |
| Connections | `connection.create`, `connection.update`, `connection.delete` |
| Secrets | `variablegroup.create`, `variablegroup.update`, `variablegroup.delete`, `securefile.upload`, `securefile.delete` |
| Tasks | `task.import` |
| Pools and agents | `pool.create`, `agent.register`, `agent.reregister`, `agent.update` (enable, disable, capabilities), `agent.delete` |
| Registration tokens | `regtoken.create`, `regtoken.revoke` |
| Environments | `environment.create`, `environment.checks.update`, `environment.resource.update`, `environment.resource.remove` |
| Pipelines | `pipeline.create`, `pipeline.update` |
| Runs | `run.queue`, `run.cancel`, `run.redeploy` |
| Approvals | `approval.approve`, `approval.reject`, `approval.expire` (system) |
| Denials | `access.denied` (any mutation refused with `403` or `409`, with the route and reason) |

Git host settings use the existing events ([git-hosts.md](git-hosts.md#2-trigger-modes)). A change to a connection's `triggerMode`, `pollIntervalSeconds` or `reportStatus` is recorded as `connection.update`. A change to a pipeline's `statusName` is recorded as `pipeline.update`. No new permission covers them: connection fields need `connections.manage`, and `statusName` needs `pipelines.manage`.

## Open items

- **TBD:** whether a project-scoped role can *lower* a global role (for example a global Admin who is a Viewer in one project). The rule says project roles override global ones.
- **TBD:** the endpoint to create and revoke API tokens, and their default lifetime.
- **TBD:** the default of `CI_SESSION_TTL`.
- **TBD:** whether bearer-token calls are exempt from `X-Requested-With`, and the error code when the header is missing (proposed: `403 forbidden`).
- **TBD:** whether `bootstrap-admin` forces a password change at first login.
- **TBD:** argon2id parameters.
- **TBD:** the read endpoint and filters for the audit log (the SPA has an Audit log screen).
- **TBD:** session cookie name.
