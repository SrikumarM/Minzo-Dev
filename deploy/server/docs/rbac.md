# Access control (RBAC)

> Status: implemented in milestone M4, with the pool, agent, registration token and environment routes added in M5, the connection, pipeline, manual queue and run routes in M6, the run cancel, authorize, stage start and timeline routes in M7, the dispatch logs route in M8, the run redeploy route in M9, the approvals and environment checks routes with the approval rules in M10, and the runs list, task list, parameters and current deployments routes in M14. Milestone M14b replaced the four fixed roles with roles that admins define as grants over a fixed permission catalogue, each scoped All or Own (ADR 0022). Milestone M14e added the permissions `runs.rerun` and `runs.retain` and the routes of reruns, retention leases, favourites and the New pipeline wizard (ADR 0026).

This document describes the permission catalogue, roles and their grants, the All and Own scopes, project-scoped roles, the guards on role and user changes, how M14 roles were migrated, authentication (passwords, sessions, API tokens) and the audit log.

Related: [security.md](security.md), [api/rest.md](api/rest.md), [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve).

## Contents

- [Roles](#roles)
- [Permission matrix](#permission-matrix)
- [Scopes: All and Own](#scopes-all-and-own)
- [Project-scoped vs global roles](#project-scoped-vs-global-roles)
- [Guards](#guards)
- [Enforcement](#enforcement)
- [Migration from M14](#migration-from-m14)
- [Retention pins](#retention-pins)
- [Migration 0013 (M14e)](#migration-0013-m14e)
- [Migration 0022 (global template libraries)](#migration-0022-global-template-libraries)
- [Migration 0077 (several roles per user)](#migration-0077-several-roles-per-user)
- [Migration 0078 (where a role can be given)](#migration-0078-where-a-role-can-be-given)
- [Authentication](#authentication)
- [Audit log](#audit-log)
- [Open items](#open-items)

## Roles

A role is a name, an immutable identifier, an optional description and a set of grants. A grant names one permission from the catalogue and, when the permission is ownable, a scope of All or Own. Admins create roles from scratch or by cloning any role, edit them and delete them on the Roles screen. A role change applies from the affected users' next request, on every server replica.

The built-in roles:

| Role | Identifier | Intended for | Editable |
|---|---|---|---|
| Admin | `admin` | Platform operators | No: it holds every catalogue permission at All, including permissions later releases add, and cannot be edited or deleted |
| User | `user` | Everyday team members: Developer's grants | Yes |
| Viewer | `viewer` | Read-only access to every screen except Tokens | Yes |
| Own | `own` | People who see and act only on their own pipelines, runs and approvals | Yes |

Two M14 roles survive as ordinary editable roles, with the access they had before the upgrade ([Migration from M14](#migration-from-m14)):

| Role | Identifier | Intended for |
|---|---|---|
| Release Manager | `release_manager` | People who release to production: approve releases, and queue, cancel and rerun runs |
| Developer | `developer` | Teams that own pipelines: create pipelines, queue and cancel runs |

A role identifier, built-in or custom, is the value used in an approval check's `approverRoles`. The checks are validated against the live roles when they are saved.

Each role also says where it can be given (ADR 0073), `assignable` in the API:

| Where | `assignable` | What it means |
|---|---|---|
| Globally and in projects | `both` | The default, and what Admin always is |
| Globally only | `global` | It cannot be given in a project |
| In projects only | `project` | It cannot be given globally, and it cannot hold a permission that is judged Global (the Judged column below), because that counts only in a global role |

The server refuses the role in any other place: to a user, and in a group mapping of a sign-in provider. It does not change what a role gives where it is held.

## Permission matrix

The catalogue is fixed by the product (`internal/server/rbac/catalogue.go`), in sidebar menu order. `GET /api/permissions` returns it to any signed-in user, and `GET /api/me` returns the caller's effective scopes under `effective`, so the web UI keeps no copy. The table gives each permission's area, what it allows, how it is judged ([Project-scoped vs global roles](#project-scoped-vs-global-roles)), whether it can be granted at Own, and the default grants of the built-in roles and the two surviving M14 roles. An empty cell is no grant.

| Permission | Area | Allows | Judged | Ownable | Admin | User | Viewer | Own | Release Manager | Developer |
|---|---|---|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| `dashboard.view` | Dashboard | View the dashboard | Project | yes | All | All | All | Own | All | All |
| `pipelines.view` | Pipelines | View pipelines | Project | yes | All | All | All | Own | All | All |
| `pipelines.create` | Pipelines | Create pipelines | Project | yes | All | All |  | All |  | All |
| `pipelines.move` | Pipelines | Move pipelines to a folder | Project | yes | All | All |  | Own |  | All |
| `pipelines.edit` | Pipelines | Rename pipelines, change their YAML path and default branch, and commit their YAML file to the repository | Project | yes | All | All |  | Own |  | All |
| `pipelines.delete` | Pipelines | Delete pipelines that have no runs | Project | yes | All | All |  | Own |  | All |
| `pipelines.folders.create` | Pipelines | Create pipeline folders | Project | yes | All | All |  | All |  | All |
| `pipelines.folders.delete` | Pipelines | Delete empty pipeline folders | Project | yes | All | All |  | Own |  | All |
| `runs.view` | Runs | View runs, their timeline, logs and current deployments | Project | yes | All | All | All | Own | All | All |
| `runs.queue` | Runs | Queue runs and read their parameters | Project | yes | All | All |  | Own | All | All |
| `runs.cancel` | Runs | Cancel runs | Project | yes | All | All |  | Own | All | All |
| `runs.authorize` | Runs | Authorize runs from forks | Project | yes | All | All |  |  | All | All |
| `runs.stage.start` | Runs | Start manual stages | Project | yes | All | All |  | Own | All | All |
| `runs.rerun` | Runs | Rerun stages and jobs of finished runs | Project | yes | All | All |  | Own | All | All |
| `runs.retain` | Runs | Retain runs and release leases | Project | yes | All | All |  | Own | All | All |
| `runs.delete` | Runs | Delete finished runs that hold no pin; at All, also a pipeline with all its runs | Project | yes | All |  |  |  |  |  |
| `approvals.view` | Approvals | View approvals | Project | yes | All | All | All | Own | All | All |
| `approvals.decide` | Approvals | Approve or reject releases | Project |  | All |  |  |  | All |  |
| `environments.view` | Environments | View environments | Project | yes | All | All | All |  | All | All |
| `environments.create` | Environments | Create environments | Project | yes | All |  |  |  |  |  |
| `environments.edit` | Environments | Reorder the delivery path, set the production flag, set an environment's keep-releases count, and remove environments with a project | Project | yes | All |  |  |  |  |  |
| `environments.checks.edit` | Environments | Edit approvals and checks | Project | yes | All |  |  |  |  |  |
| `environments.resources.edit` | Environments | Edit and remove resources | Project | yes | All |  |  |  |  |  |
| `environments.pools.add` | Environments | Add a pool to an environment as a deployment target; also needs Edit and remove resources | Global |  | All |  |  |  |  |  |
| `environments.delete` | Environments | Delete an environment, and with force detach its resources | Project | yes | All |  |  |  |  |  |
| `templates.view` | Templates | View template libraries and their history | Global | yes | All | All | All | Own | All | All |
| `templates.create` | Templates | Create template libraries | Global | yes | All | All |  | Own |  | All |
| `templates.edit` | Templates | Change template files, tags and the projects a library applies to, restore versions, and sync with git | Global | yes | All | All |  | Own |  | All |
| `templates.delete` | Templates | Delete template libraries | Global | yes | All | All |  | Own |  | All |
| `pools.view` | Pools | View pools | Global |  | All | All | All |  | All | All |
| `pools.create` | Pools | Create pools and change their settings | Global |  | All |  |  |  |  |  |
| `pools.delete` | Pools | Delete pools, and with force their agents | Global |  | All |  |  |  |  |  |
| `agents.view` | Agents | View agents | Global | yes | All | All | All |  | All | All |
| `agents.edit` | Agents | Enable, disable and edit agents | Global | yes | All |  |  |  |  |  |
| `agents.update` | Agents | Update agents to the build the server offers | Global | yes | All |  |  |  |  |  |
| `agents.delete` | Agents | Delete agents | Global | yes | All |  |  |  |  |  |
| `binaries.view` | Agent binaries | View agent packages, install commands and uploaded versions | Global |  | All | All | All |  | All | All |
| `binaries.manage` | Agent binaries | Upload and delete agent versions | Global |  | All |  |  |  |  |  |
| `regtokens.view` | Tokens | View registration tokens | Global | yes | All |  |  |  |  |  |
| `regtokens.create` | Tokens | Create and edit registration tokens | Global |  | All |  |  |  |  |  |
| `regtokens.revoke` | Tokens | Revoke registration tokens | Global | yes | All |  |  |  |  |  |
| `regtokens.renew` | Tokens | Extend the expiry of registration tokens | Global | yes | All |  |  |  |  |  |
| `regtokens.rotate` | Tokens | Rotate the value of registration tokens | Global | yes | All |  |  |  |  |  |
| `connections.view` | Connections | View connections | Project | yes | All | All | All |  | All | All |
| `connections.create` | Connections | Create connections. A kubernetes connection's kubeconfig can run a command on the agent (exec plugin) | Project | yes | All |  |  |  |  |  |
| `connections.edit` | Connections | Edit connections. A kubernetes connection's kubeconfig can run a command on the agent (exec plugin) | Project | yes | All |  |  |  |  |  |
| `connections.delete` | Connections | Delete connections | Project | yes | All |  |  |  |  |  |
| `notifications.view` | Notifications | View notification channels and subscriptions | Project | no | All | All | All |  | All | All |
| `notifications.edit` | Notifications | Create, change, delete and test notification channels and subscriptions | Project | no | All |  |  |  |  |  |
| `variablegroups.view` | Library | View variable groups | Project | yes | All | All | All |  | All | All |
| `variablegroups.create` | Library | Create variable groups | Project | yes | All |  |  |  |  |  |
| `variablegroups.edit` | Library | Edit variable groups | Project | yes | All |  |  |  |  |  |
| `variablegroups.delete` | Library | Delete variable groups | Project | yes | All |  |  |  |  |  |
| `securefiles.view` | Library | View secure files | Project | yes | All | All | All |  | All | All |
| `securefiles.upload` | Library | Upload secure files | Project | yes | All |  |  |  |  |  |
| `securefiles.delete` | Library | Delete secure files | Project | yes | All |  |  |  |  |  |
| `securefiles.edit` | Library | Rename secure files, edit their properties and pipeline permissions, and replace their content | Project | yes | All |  |  |  |  |  |
| `securefiles.checks.edit` | Library | Edit the approvals and checks of secure files | Project | yes | All |  |  |  |  |  |
| `users.view` | Users | View users | Global | yes | All | All | All |  | All | All |
| `users.create` | Users | Create users | Global | yes | All |  |  |  |  |  |
| `users.edit` | Users | Edit profiles and role assignments | Global | yes | All |  |  |  |  |  |
| `users.disable` | Users | Disable and enable users | Global | yes | All |  |  |  |  |  |
| `users.resetpassword` | Users | Reset passwords | Global | yes | All |  |  |  |  |  |
| `users.tokens` | Users | List and revoke other users' API tokens | Global | yes | All |  |  |  |  |  |
| `roles.view` | Roles | View roles | Global |  | All | All | All |  | All | All |
| `roles.create` | Roles | Create roles | Global |  | All |  |  |  |  |  |
| `roles.edit` | Roles | Edit roles | Global |  | All |  |  |  |  |  |
| `roles.delete` | Roles | Delete roles | Global |  | All |  |  |  |  |  |
| `projects.view` | Projects | View projects | Global |  | All | All | All |  | All | All |
| `projects.create` | Projects | Create projects | Global |  | All |  |  |  |  |  |
| `projects.delete` | Projects | Delete projects, and with force everything inside them | Global |  | All |  |  |  |  |  |
| `requests.view` | Approval requests | View approval requests; at Own, the ones the user made | Global | yes | All | Own |  | Own |  | Own |
| `requests.approve` | Approval requests | Approve or reject other people's requests | Global |  | All |  |  |  |  |  |
| `requests.manage` | Approval requests | Choose which changes need approval, and how many | Global |  | All |  |  |  |  |  |
| `audit.view` | Audit log | View the audit log | Global | yes | All | All | All |  | All | All |
| `audit.verify` | Audit log | Verify the audit chain | Global | yes | All | All | All |  | All | All |
| `tasks.view` | Tasks | View installed tasks | Global |  | All | All | All | All | All | All |
| `tasks.import` | Tasks | Import task bundles | Global |  | All |  |  |  |  |  |
| `tasks.delete` | Tasks | Delete imported tasks and their versions | Global |  | All |  |  |  |  |  |
| `retention.view` | Retention | View retention policies, storage usage and the dry run | Project |  | All | All | All |  | All | All |
| `retention.edit` | Retention | Change a project or pipeline retention policy | Project |  | All |  |  |  |  |  |
| `retentiondefaults.view` | Retention defaults | View the global default retention policy | Global |  | All |  |  |  |  |  |
| `retentiondefaults.edit` | Retention defaults | Change the global default retention policy | Global |  | All |  |  |  |  |  |
| `backups.view` | Backups | View backup destinations, backup jobs and their history | Global |  | All |  |  |  |  |  |
| `backups.manage` | Backups | Create, change, delete and test backup destinations, and create, change, delete and run backup jobs | Global |  | All |  |  |  |  |  |
| `backups.restore` | Backups | Restore the database from a backup, replacing all current data | Global |  | All |  |  |  |  |  |
| `auth.view` | Sign-in | View the single sign-on providers | Global |  | All |  |  |  |  |  |
| `auth.manage` | Sign-in | Add, change, delete and test single sign-on providers | Global |  | All |  |  |  |  |  |
| `security.view` | Sign-in | View the sign-in policy (password, session and API limits) and the MFA requirement | Global |  | All |  |  |  |  |  |
| `security.manage` | Sign-in | Change the sign-in policy | Global |  | All |  |  |  |  |  |
| `mfa.view` | Sign-in | View each user's two-step sign-in status and the MFA requirement | Global |  | All |  |  |  |  |  |
| `mfa.manage` | Sign-in | Reset and resync other users' two-step sign-in | Global |  | All |  |  |  |  |  |
| `org.view` | Organization | View the organization identity and appearance defaults | Global |  | All |  |  |  |  |  |
| `org.settings.manage` | Organization | Change the application name and logo, and the appearance and regional defaults and their locks | Global |  | All |  |  |  |  |  |
| `branding.view` | Organization | View brandings | Global |  | All |  |  |  |  |  |
| `branding.manage` | Organization | Create, edit, apply and delete brandings, and set the organization default | Global |  | All |  |  |  |  |  |
| `guide.view` | Guide | Read the Guide | Any |  | All | All | All | All | All | All |

Notes:

- `dashboard.view` and `projects.view` guard a screen and no route: the Dashboard panels follow `pipelines.view`, `runs.view` and `approvals.view`, and the sidebar's project list needs only a signed-in user.
- `tasks.import` guards `POST /api/tasks/import` and the **Import task** button of the Tasks screen (`/agents/tasks`, which `tasks.view` shows), since plugin tasks were built after v1 (2026-10-29, ADR 0029). `minzo-server task import` runs on the server host and needs no role. `tasks.delete` (since 2026-12-26, migration 0087) guards the two delete routes of a plugin task and the **Delete** button of each Tasks row; both routes are session only, and the migration grants it to every role that held `tasks.import`.
- A Developer or User cannot approve a production release, even for pipelines they own. They can rerun the deploy stage of an earlier run (`runs.rerun`), but the environment's checks run again, so an approver still decides.
- A Release Manager cannot change environment checks. The people who pass the gate cannot move it.
- Viewing shows masked logs. The agent masks them before upload, and the server masks them again before it stores them ([security.md](security.md#5-masking-pass-2-server)). Secret values and secure file content are write-only through the API; no read endpoint returns them, and a reader sees a group's plain values and the names of its secrets.
- My account (own password and own API tokens), the sidebar's project list, `GET /api/me` and `GET /api/permissions` need only a signed-in user, so no role edit can stop a user from changing their own password.
- `security.view` and `security.manage` guard no route of their own: `GET` and `PUT /api/auth/settings` are signed-in routes that each Organization-preferences sign-in tab reaches, and the handlers judge each field (the MFA requirement needs `mfa.manage`, the policy fields `security.manage`), as `GET /api/roles` judges `roles.view` (rebrand).

## Scopes: All and Own

A grant on an ownable permission is scoped All (every item in its reach) or Own (the user's own items). Non-ownable permissions are always All. `regtokens.create` is not ownable: a token can re-register any agent name in its pools, whoever registered it, so Own could not confine what the token does. It also covers editing a token's pools and environments, for the same reason.

| Area | An item is the user's own when |
|---|---|
| Pipelines | the user created the pipeline |
| Runs, their timeline, logs and deployments | the user requested the run, or the run belongs to a pipeline the user owns |
| Approvals | the user requested the approval's run, or the user is named in the approval's approver list (`approverUsers`, ManualApproval `approvers`) or holds a role named in `approverRoles` |
| Dashboard | every panel shows only the user's own pipelines, runs and approvals by the rows above |
| Environments, connections, variable groups, template libraries | the user created it |
| Secure files | the user uploaded it |
| Agents | the agent was registered by a registration token the user created |
| Tokens | the user created it |
| Users | the user's own account |
| Audit log | rows whose actor is the user |
| `runs.queue` with Own | queueing a pipeline the user owns |
| `runs.rerun`, `runs.retain` with Own | rerunning a stage of, retaining, or releasing a pin on a run that is the user's own by the Runs row; a pin has one more rule ([Retention pins](#retention-pins)) |

Items created before M14b got an owner where the audit log recorded the creating actor; an item with no recorded creator has no owner and is visible under Own to no one.

An item outside a user's Own scope behaves as if it did not exist: lists omit it, and reading or acting on it gives `404 not_found`. An item the user can view but whose action they hold only at Own, and do not own, gives `403 own_scope`.

Own narrows what a user sees and acts on through the API, not what their pipelines' runs use. A run receives every variable group, secure file and connection its pipeline names, and deploys to any environment whose checks pass, whoever queued it.

## Project-scoped vs global roles

A role assignment (`user_roles`) has an optional project:

| `project_id` | Meaning |
|---|---|
| `null` | Global role: applies to every project |
| set | Project-scoped role: applies inside that project only |

A user can hold several global roles and several roles in each project, the same role once in each place. They add up (ADR 0072): a role only ever gives access, and no role takes any away. A new user holds no role: they can sign in and read only their own account and API tokens, the permission catalogue, the role names and an empty project list until an admin assigns one.

Each permission is judged in one of three ways (the Judged column above):

- **Project:** the user's global roles and their roles in that project count together, and the widest scope wins: All from one role beats Own from another. Outside the projects where they hold a role, only their global roles count.
- **Global:** template libraries (since ADR 0031), pools, agents, registration tokens, tasks, users, roles, projects and the audit log have no project, and approval requests are one list for the whole installation (since 2026-12-17). Their permissions are judged on the global roles only, wherever they are asked, so a user who holds only project roles cannot reach them.
- **Any:** `guide.view` takes the widest scope over every role the user holds, globally or in any project.

| User | Global roles | Project roles | Counts in `platform` | Counts in `payments` |
|---|---|---|---|---|
| `dev.tan` | Developer | none | Developer | Developer |
| `rm.lee` | Developer | Release Manager in `platform` | Developer and Release Manager | Developer |
| `ops.wong` | Viewer | Developer in `payments` | Viewer | Viewer and Developer |
| `qa.sari` | none | Viewer and Release Manager in `platform` | Viewer and Release Manager | nothing |

Nobody can be given less in one project than they have globally. To limit someone to some projects, give them no global role, only roles in those projects.

Environments belong to a project, so their routes are judged in the environment's project. `GET /api/projects` returns every project to a caller with a global role, and otherwise only the projects where the caller holds a role.

## Guards

- **No escalation.** A user can create a role only with grants they hold themselves, globally, at the same or wider scope, and edit one only when they hold every grant it has now and every grant it will have. They can assign a role in a project, or remove or replace an assignment there, only when their own grants in that project cover every grant of the role involved. Resetting another user's password, and disabling or enabling another user, need the same cover of every grant the target holds, so a user administrator cannot take over or lock out an account more powerful than their own. Admin covers everything. A refusal is `403 escalation`, naming the missing permissions.
- **No self-service approver status.** A user who is not a global Admin cannot add, change or remove their own assignments (`403 self_assignment`), so no one can make themselves an approver. Approvers are matched by role id, not by grants, so a user who is not a global Admin also cannot create a user with, or assign, a role that an approval check's `approverRoles` names, nor reset the password of or disable a user who holds one, unless they hold that role themselves in the same project or globally. Otherwise a user administrator could make or take over an approver account and approve as it. A refusal under this rule is `403 approver_role`. Both refusals are audited like the other refusals.
- **Last Admin.** The API refuses to disable, demote or remove the last enabled user who holds Admin in a global assignment: `409 last_admin`, and nothing changes. `minzo-server bootstrap-admin` and its `--force` recovery work as before ([Bootstrap admin](#bootstrap-admin)).
- **Locked and in-use roles.** Editing or deleting `admin` gives `409 locked`. A role still held by a user, named in an approval check's `approverRoles`, or given by a sign-in provider's group mapping, cannot be deleted: `409 in_use`, naming each use. A role cannot be limited to other places while a user holds it, or a group mapping of a sign-in provider gives it, in a place it would no longer allow: also `409 in_use`, naming each user and provider.

## Enforcement

- Every `/api/*` route is declared in one table with the catalogue permission it needs, or that it needs only a signed-in caller, and whether it is judged globally or in a project. The public routes are login, the sign-in routes a signed-out browser needs (the provider list, the single sign-on start and the second-factor step), the organization's name, look and logos for the sign-in page (`GET /api/org/identity`, `GET /api/org/brandings/{id}/logo`) and the three first-run setup routes.
- Every request passes the same gates, in this order:
  1. authentication: no valid session or token gives `401 unauthorized`. The user read also returns the role version, and a replica whose cached roles are older reloads them before judging the request
  2. the CSRF header, for a mutation authenticated by the session cookie ([CSRF header](#csrf-header))
  3. the one-time password: until the user replaces it, every call except `GET /api/me`, `POST /api/me/password` and logout gives `403` with code `password_change_required`. This holds for sessions, not for API tokens. A session that began with single sign-on may set the password without the current one, and is no longer asked once the one-time password has expired
  4. session-only routes refuse API tokens with `403 forbidden`: creating an API token, creating or deleting a user, resetting a password, setting up, resetting or turning off two-step sign-in (your own or another user's), editing or rotating a registration token, uploading or deleting an agent version and choosing the default one, deleting an imported task or one of its versions, and logout. A stolen token therefore cannot mint a lasting credential
  5. `rbac.Require`: a missing permission gives `403 forbidden` naming it. A grant at Own scope passes this gate; the handler applies ownership

  A database error at any gate gives `500 internal`, never a pass.
- A route under `/api/projects/{p}/` is judged in project `{p}`. A route keyed by an object id (for example `/api/runs/{id}`) first checks that the caller holds the permission globally or in some project; the handler then loads the object and checks it in the object's own project: outside the scope of the area's view permission (for example `runs.view` for `runs.cancel`) the answer is `404 not_found`, as if the object did not exist; a missing permission is `403 forbidden`; a permission held only at Own on an object the caller does not own is `403 own_scope`.
- The approve and reject routes are gated at `approvals.view` in the run's project, so a listed user without `approvals.decide` can answer a `ManualApproval@1` step. The handler applies the rules of the approval's kind, after a `409` for an approval that is no longer pending, is past its expiry, or whose run was asked to cancel:
  - environment approval: `approvals.decide` in the run's project (`403` without it); a role the user holds globally or in that project in the check's `approverRoles`, or their username in `approverUsers` (`403`); not the run's requester, unless `allowRequester` is set (`409`)
  - `ManualApproval@1` approval: `approvals.decide` in the run's project, or the username in `approvers` (`403`); not the run's requester when `allowApproversToApproveTheirOwnRuns` is `false` (`409`)
  - `ManualPause@1` approval: `approvals.decide` in the run's project (`403`); the run's requester may answer
  - one decision per user per approval (`409`)

  See [environments-and-approvals.md](environments-and-approvals.md#5-who-can-approve) and [tasks/ManualApproval.md](tasks/ManualApproval.md).
- Every mutation refused with `403` or `409` by a signed-in caller writes one `access.denied` row, in its own transaction. Refused reads, `401` and `429` write none.
- The agent API (`/api/agent/v1`) does not use RBAC. It has its own route table and gate, which read only the `Authorization` header: the short-lived agent access token (`mza_…`), plus the job token (`X-Job-Token`) on job-scoped calls. The public `/token` route verifies an Ed25519 assertion first. Cookies are ignored and no CSRF header is needed. An API token gets `401` there, and the user API gives `401` to agent credentials. See [api/agent-protocol.md](api/agent-protocol.md#authentication).
- The webhook endpoint (`/api/hooks/{connectionId}`) has no session and sits outside both route tables. It is verified with the connection's webhook secret. See [security.md](security.md#webhook-verification).
- The git proxy (`/api/agent/v1/git/…`) sits outside both route tables too. It accepts only a running dispatch's job token, as `Authorization: Bearer`. See [api/agent-protocol.md](api/agent-protocol.md#git-smart-http-proxy).

Route to permission, in short (full list in [api/rest.md](api/rest.md)):

| Route | Permission |
|---|---|
| `POST /api/auth/login` | public |
| `POST /api/auth/logout`, `/api/me`, `/api/me/password`, `/api/me/preferences` (own only), `/api/me/tokens…`, `/api/me/mfa…`, `/api/me/notifications…`, `GET /api/permissions`, `GET /api/projects`, `GET /api/pipeline-schema` | signed-in |
| `POST /api/mcp` | signed-in, with an API token only; each tool then needs the permission of the route it calls ([api/mcp.md](api/mcp.md)) |
| `GET /api/roles` | signed-in; the grants of each role only with `roles.view` |
| `/api/roles` (writes) | `roles.create`, `roles.edit`, `roles.delete` |
| `POST /api/projects` | `projects.create` |
| `DELETE /api/projects/{id}`, `GET /api/projects/{id}/delete-preview` | `projects.delete`; a forced delete also needs, at All, the permission of every kind of child the project holds — `pipelines.delete`, `runs.delete`, `connections.delete`, `environments.edit`, `environments.resources.edit`, `variablegroups.delete`, `securefiles.delete`, `pipelines.folders.delete` and `notifications.edit` **in that project**, and `users.edit` and `templates.edit` globally |
| `GET /api/approval-requests` | signed-in; the requests of other people only with `requests.view` at All |
| `GET /api/approval-requests/settings` | signed-in |
| `POST /api/approval-requests/{id}/approve`, `POST /api/approval-requests/{id}/reject` | `requests.approve`, also for an object of a project; never on the caller's own request |
| `POST /api/approval-requests/{id}/cancel`, `POST /api/approval-requests/{id}/secret` | signed-in, only the caller's own request; the second from a signed-in session |
| `PUT /api/approval-requests/settings` | `requests.manage` |
| `GET /api/users`, `GET /api/users/{id}` | `users.view` |
| `POST /api/users` | `users.create` |
| `PATCH /api/users/{id}` (profile and assignments) | `users.edit` |
| `POST /api/users/{id}/disable`, `…/enable`, `DELETE /api/users/{id}` | `users.disable` |
| `POST /api/users/{id}/password-reset` | `users.resetpassword` |
| `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` | `users.tokens` |
| `GET /api/mfa/users` | `mfa.view` |
| `POST /api/users/{id}/mfa-resync`, `…/mfa-reset` | `mfa.manage` |
| `/api/auth/providers…` | `auth.view` to read, `auth.manage` to change or test |
| `GET /api/auth/settings`, `PUT /api/auth/settings` | signed-in, then judged in the handler: a read needs `auth.view`, `security.view` or `mfa.view`; a change of `requireMfa` needs `mfa.manage`, of any other field `security.manage` |
| `/api/org/settings`, `/api/org/smtp`, `/api/org/mcp` | `org.view` to read, `org.settings.manage` to change |
| `/api/org/brandings…`, `PUT /api/org/active-branding`, `PUT /api/org/default-branding` | `branding.view` to read (a branding's logo is public), `branding.manage` to change |
| `/api/backups/destinations…`, `/api/backups/jobs…`, `GET /api/backups/database` | `backups.view` to read, `backups.manage` to change, test or run |
| `POST /api/backups/runs/{id}/restore` | `backups.restore` |
| `GET /api/audit`, `GET /api/audit/chain` | `audit.view` |
| `GET /api/audit/exports`, `POST /api/audit/exports/{id}/load`, `POST /api/audit/exports/upload` | `audit.view` at All and `backups.view`: an audit log backup holds every user's rows |
| `POST /api/audit/verify` | `audit.verify` |
| `GET /api/regtokens`, `POST /api/regtokens`, `POST /api/regtokens/{id}/revoke`, `POST /api/regtokens/{id}/renew` | `regtokens.view`, `regtokens.create`, `regtokens.revoke`, `regtokens.renew` |
| `PUT /api/regtokens/{id}`, `POST /api/regtokens/{id}/rotate` | `regtokens.create`, `regtokens.rotate`; session only |
| `DELETE /api/regtokens/{id}` (a revoked token) | `regtokens.revoke` |
| `GET /api/pools`, `POST /api/pools`, `PATCH /api/pools/{id}` | `pools.view`, `pools.create`, `pools.create` |
| `DELETE /api/pools/{id}`, `GET /api/pools/{id}/delete-preview` | `pools.delete`; a delete that removes agents or registration tokens also needs `agents.delete` or `regtokens.revoke` at All. A pool that is a resource of an environment is refused (`409 pool_in_use`), forced or not |
| `GET /api/agents`, `PATCH /api/agents/{id}`, `DELETE /api/agents/{id}` | `agents.view`, `agents.edit`, `agents.delete` |
| `GET /api/agents/{id}/jobs`, `GET /api/pools/{id}/jobs` | `agents.view` |
| `POST /api/agents/{id}/update`, `POST /api/pools/{id}/agents/update` | `agents.update` |
| `GET /api/agent-packages`, `GET /api/agent-versions` | `binaries.view` |
| `POST /api/agent-versions/{name}`, `DELETE /api/agent-versions/{version}`, `DELETE /api/agent-versions/{version}/{name}`, `PUT /api/agent-versions/default` | `binaries.manage`; session only, so an API token cannot publish a binary the fleet will run (ADR 0058) |
| `GET /api/tasks` | `tasks.view` |
| `POST /api/tasks/import` | `tasks.import` |
| `DELETE /api/tasks/{id}/versions/{version}`, `DELETE /api/tasks/{id}` | `tasks.delete`; session only |
| `GET /api/guide`, `GET /api/guide/{page}` | `guide.view` |
| `GET /api/environments…` | `environments.view`, in the environment's project |
| `POST /api/environments` | `environments.create` |
| `PATCH /api/environments/{id}` (production flag, keep releases) | `environments.edit`; at Own, only an environment the caller created |
| `DELETE /api/environments/{id}` | `environments.delete`; at Own, only an environment the caller created. `?force=true` with the environment's name in the body also detaches its resources |
| `PUT /api/projects/{p}/environments/order` | `environments.edit` in project `{p}`, at All: the whole delivery path moves at once, so Own is refused with `own_scope` |
| `POST /api/environments/{id}/checks` | `environments.checks.edit` |
| `GET /api/environments/{id}/repositories`, `POST /api/environments/{id}/branches` | `environments.checks.edit`, at Own only an environment the caller created, and the connection the call names must be in the same project and visible under `connections.view` (at Own, one the caller created). The Branch control picker browses a repository's branches with them; they read the git host and write nothing |
| `PATCH` and `DELETE /api/environments/{id}/resources/{resourceId}` | `environments.resources.edit` |
| `POST /api/environments/{id}/resources` (add a pool) | `environments.resources.edit` in the environment's project, and `environments.pools.add` globally: the pool's agents are then barred from other environments' fork runs in every project |
| `/api/connections` (`POST /api/connections/test` needs `connections.create`) | `connections.view`, `connections.create`, `connections.edit`, `connections.delete` |
| `GET`, `POST`, `PATCH`, `DELETE /api/projects/{p}/notifications/…` | `notifications.view` for the lists, `notifications.edit` for every change and for a test send, in project `{p}` |
| `/api/variable-groups` | `variablegroups.view`, `variablegroups.create`, `variablegroups.edit`, `variablegroups.delete` |
| `/api/secure-files` | `securefiles.view`, `securefiles.upload`, `securefiles.delete`; `securefiles.edit` for `PATCH /api/secure-files/{id}`, `POST …/content` and `PUT …/pipelines`; `securefiles.checks.edit` for `POST …/checks` |
| `GET /api/projects/{p}/pipelines…` | `pipelines.view` |
| `GET /api/projects/{p}/pipelines/{id}/stages`, `/branches` | `runs.view`; the pipeline must also be visible under `pipelines.view` |
| `POST /api/projects/{p}/pipelines` | `pipelines.create` |
| `PATCH /api/projects/{p}/pipelines/{id}` (folder) | `pipelines.move` |
| `PATCH /api/projects/{p}/pipelines/{id}/settings` | `pipelines.edit` |
| `DELETE /api/projects/{p}/pipelines/{id}`, `GET …/delete-preview` | `pipelines.delete`; a force delete, which deletes the pipeline's runs too, also needs `runs.delete` at All in the project and the pipeline's name in the body |
| `POST /api/projects/{p}/pipelines/{id}/disable`, `/resume` | `pipelines.edit` |
| `GET /api/projects/{p}/pipelines/{id}/yaml` | `pipelines.view` |
| `PUT /api/projects/{p}/pipelines/{id}/yaml` | `pipelines.edit` |
| `PUT` and `DELETE /api/projects/{p}/pipelines/{id}/draft` | `pipelines.edit`. A draft belongs to the user who saved it: only they see it, in the `draft` field of their own `GET …/yaml`. No audit row |
| `GET /api/templates`, `GET /api/templates/{id}`, `/versions`, `/versions/{version}` | `templates.view`, judged on the global roles; at Own a caller sees only the libraries they created |
| `POST /api/templates` | `templates.create`; each project the library applies to also needs `pipelines.edit` there, and `allProjects` needs `templates.create` and `pipelines.edit` both at All on the global roles |
| `PATCH /api/templates/{id}` | `templates.edit` (the description and the projects the library applies to); adding a project needs `pipelines.edit` there, and `allProjects` needs `templates.edit` and `pipelines.edit` both at All on the global roles. Taking projects away needs nothing more |
| `DELETE /api/templates/{id}` | `templates.delete` |
| `POST /api/templates/{id}/versions`, `PUT` and `DELETE /api/templates/{id}/tags/{tag}` | `templates.edit` |
| `PUT` and `DELETE /api/templates/{id}/draft` | `templates.edit`. As for a pipeline, a draft is seen only by the user who saved it |
| `POST /api/templates/{id}/push`, `POST /api/templates/{id}/pull` | `templates.edit`, plus `connections.view` on the chosen connection and `pipelines.edit`, both in the project the body names |
| `GET /api/projects/{p}/templates` | `pipelines.view` in `{p}`, no Own rule: the name, description and head of each library that applies to `{p}`, for pickers |
| `GET /api/projects/{p}/folders`, `POST /api/projects/{p}/folders`, `DELETE /api/projects/{p}/folders?path=` | `pipelines.view`, `pipelines.folders.create`, `pipelines.folders.delete`; at Own a caller lists and deletes only the records they created; on delete a record of another user answers `404` when `pipelines.view` is Own, and `403 own_scope` when `pipelines.view` is All and `pipelines.folders.delete` is Own; a create without `pipelines.view` answers `404` |
| `PATCH /api/projects/{p}/folders?path=` (rename) | `pipelines.move` at All: a rename moves every pipeline in the folder |
| `POST /api/projects/{p}/pipelines/{id}/runs`, `GET …/parameters`, `GET …/ref-branches` | `runs.queue`; the two reads may fetch from the git host |
| `GET /api/runs…`, `GET /api/projects/{p}/deployments/current`, `GET /api/dispatches/{id}/logs` | `runs.view`, in the run's project |
| `POST /api/runs/{id}/cancel` | `runs.cancel` |
| `POST /api/runs/{id}/authorize` | `runs.authorize` |
| `POST /api/runs/{id}/stages/{name}/start` | `runs.stage.start` |
| `POST /api/runs/{id}/stages/{name}/rerun` | `runs.rerun`; at Own only a run that is the caller's own by the Runs row above, else `403 own_scope`. A stage that deploys follows its environment's checks again, not an extra permission |
| `DELETE /api/runs/{id}`, `GET /api/runs/{id}/delete-preview` | `runs.delete`; at Own only a run that is the caller's own by the Runs row above |
| `GET /api/runs/{id}/leases` | `runs.view` |
| `POST /api/runs/{id}/leases`, `DELETE /api/runs/{id}/leases/{leaseId}` | `runs.retain`; at Own only a run that is the caller's own; a pin is released by its creator or by an All holder ([Retention pins](#retention-pins)) |
| `GET /api/runs/{id}/change`, `GET /api/runs/facets` | `runs.view` |
| `PUT` and `DELETE /api/projects/{p}/pipelines/{id}/favourite` | `pipelines.view`; a personal preference, no Own rule, no audit row |
| `GET /api/connection-kinds`, `GET /api/starters`, `GET /api/starters/{id}` | a signed-in caller |
| `GET /api/connections/{id}/repositories` | `pipelines.create`, and the connection must be visible under `connections.view` (at Own, one the caller created) |
| `POST /api/projects/{p}/pipeline-checks` | `pipelines.create`; a check of text alone, as the editor's Validate sends, also takes `pipelines.edit` |
| `GET /api/approvals`, `POST /api/approvals/{id}/approve`, `…/reject` | `approvals.view`, then the approval rules above in the handler |
| `GET /api/retention/default` | `retentiondefaults.view`, judged on a global assignment only |
| `PUT /api/retention/default`, `POST /api/retention/default/preview` | `retentiondefaults.edit`, judged on a global assignment only |
| `PUT /api/retention/logs`, `PUT /api/retention/artifacts` | `retentiondefaults.edit`, judged on a global assignment only; they set the log-retention window, and the artifact-retention window and kept-runs count |
| `GET /api/projects/{p}/retention`, `POST …/retention/preview`, and the same under `…/pipelines/{id}` | `retention.view` in `{p}`; a pipeline route also needs the pipeline visible under `pipelines.view` |
| `PUT /api/projects/{p}/retention`, `PUT …/pipelines/{id}/retention` | `retention.edit` in `{p}`; every change writes `retention.update` to the audit log. `keepProdReleases` (ADR 0061) joins the project and global bodies under the same permissions; a pipeline body may not set it |

## Migration from M14

Migration `0011_access.sql` keeps `admin`, `release_manager`, `developer` and `viewer` with their identifiers and every assignment, adds `user` and `own`, and maps each M14 permission to catalogue permissions at All, so no role gains or loses access. A migration test checks, for every M14 role and every M14 route, globally and in a project, that the answer is the same before and after.

| M14 permission | Catalogue permissions (All) |
|---|---|
| `*.read` | every `.view` permission except `regtokens.view`; plus `audit.verify` |
| `users.manage` | `users.create`, `users.edit`, `users.disable`, `users.resetpassword`, `users.tokens`, `roles.create`, `roles.edit`, `roles.delete` |
| `projects.manage` | `projects.create` |
| `connections.manage` | `connections.create`, `connections.edit`, `connections.delete` |
| `secrets.manage` | `variablegroups.create`, `variablegroups.edit`, `variablegroups.delete`, `securefiles.upload`, `securefiles.delete` |
| `tasks.import` | `tasks.import` |
| `pools.manage` | `pools.create` |
| `agents.manage` | `agents.edit`, `agents.delete` |
| `regtokens.manage` | `regtokens.view`, `regtokens.create`, `regtokens.revoke`, `regtokens.renew`, `regtokens.rotate` |
| `environments.manage` | `environments.create`, `environments.checks.edit`, `environments.resources.edit` |
| `pipelines.manage` | `pipelines.create`, `pipelines.move` |
| `runs.queue` | `runs.queue`, `runs.authorize`, `runs.stage.start` |
| `runs.cancel` | `runs.cancel` |
| The M14 permission to approve releases | `approvals.decide` |
| `runs.redeploy` | `runs.redeploy` |

Admin needs no rows: it holds every catalogue permission.

`runs.redeploy` left the catalogue on 2026-12-09 with its two routes, run redeploy and environment rollback (migration 0062 deletes its grants). Rerun the deploy stage of the earlier run instead (`runs.rerun`).

`environments.edit` came later than this table (migration 0041) and is granted to every role that holds `environments.create`, at the same scope, so a role that once held `environments.manage` can reorder a delivery path and set the production flag as well. Of the built-in roles only Admin is affected.

Approval of critical changes (ADR 0069 and 0071, migrations 0071 and 0076) adds four permissions on 2026-12-16. `requests.view` goes at Own to every role that can make a change that can need approval. `environments.pools.add` goes to every role that holds `environments.resources.edit` and `pools.create`, the two that adding a pool needed before. `requests.approve` and `requests.manage` go to no role, so only Admin holds them at first. Since 2026-12-17 the three `requests.*` count from global roles only, also for a change inside a project. Following, withdrawing and reading the one-time secret of your own requests needs no permission. Approving a change needs no permission to make it: the change is made as the person who asked for it, with their permissions at that moment.

Per-environment release retention (ADR 0061) adds **no permission**: an environment's keep-releases count reuses `environments.edit`, and the production `keepProdReleases` default reuses `retention.edit` (project) and `retentiondefaults.edit` (global).

## Retention pins

Retaining a run (`POST /api/runs/{id}/leases`) creates a pin for the caller, and each user has one pin per run. The rules:

- **Retain** needs `runs.retain` in the run's project. At Own the run must be the caller's own, else `403 own_scope`. A pin on a run that is not finished is refused (`409 conflict`).
- **Release** (`DELETE /api/runs/{id}/leases/{leaseId}`) needs `runs.retain` too. The pin's creator may release it. A holder of `runs.retain` at All may release any pin of the run, including one made by another user. A holder at Own releases only their own pin, on a run that is theirs. Anyone else gets `403 own_scope`.
- **Read** (`GET /api/runs/{id}/leases`) needs `runs.view`. Each pin item says whether the caller may release it (`releasable`), judged by the release rule above. The derived leases (recent, environment, redeploy source, pinned resource) are facts about the run, not permissions: nobody releases them.
- A star on a pipeline is not a pin and not a lease. It is a personal preference, judged by `pipelines.view`, with no Own rule and no audit row.

Both actions are audited: `run.retain` (the run, the pin's id and note) and `run.release` (the run, the pin's id and kind). A repeated retain by the same user writes no row.

## Migration 0013 (M14e)

Migration `0013_attempts_leases_favourites_logs.sql` adds the permissions `runs.rerun` and `runs.retain` to the catalogue and grants them to every role that holds `runs.queue`, each at the scope that role has for `runs.queue` (All stays All, Own stays Own). That covers the built-in `release_manager`, `developer`, `user` and `own` roles and every custom role. Admin needs no rows. Then it raises `rbac_state.version`, so every replica reloads its role matrix on its next request, and a user's `effective` list shows the new permissions without a restart. A role without `runs.queue`, such as `viewer`, gains neither. An admin who wants a role to rerun but not queue edits the role afterwards. The migration is forward only, like the others.

## Migration 0022 (global template libraries)

Migration `0022_global_template_libraries.sql` makes template libraries global (ADR 0031) and the catalogue judges `templates.view`, `templates.create`, `templates.edit` and `templates.delete` on the global role. A role's grants belong to the role, not to the assignment it is used through, so the smallest correct mapping changes no grant: every role keeps its `templates.*` grants at the same scope, and they now apply through a user's global role. A user whose global role held them keeps the same access, now to every library rather than to one project's. A user who reached templates only through a project role loses them, as with pools; an admin gives such a user a global role that holds the template permissions. Own still means the libraries the user created.

A library applying to a project changes what that project's pipelines may run, so `templates.*` on the global role is not enough to widen it: adding a project needs `pipelines.edit` in that project, and every project needs the template permission and `pipelines.edit` both at All on the global roles. Push and pull need `pipelines.edit` in the connection's project too. A library renamed by the migration keeps its old name refused in its project, so the library that kept the name cannot be read there through it ([templates.md](templates.md#upgrade-to-global-libraries-migration-0022)).

## Migration 0025 (retention policies)

Migration `0025_retention_policies.sql` adds the permissions `retention.view`, `retention.edit` and the global-default edit (ADR 0037). It grants `retention.view` at All to every role that holds `runs.view` at All (`release_manager`, `developer`, `viewer`, `user` and custom roles with that grant; not `own`). The retention-edit permissions have no default grant: only Admin, which holds the whole catalogue, changes a retention policy until an admin gives the permission to a role. A role with `retention.edit` in one project changes that project's and its pipelines' policies; the global default needs `retentiondefaults.edit` in a global assignment. Then it raises `rbac_state.version`.

Migration `0055_split_borrowed_perms.sql` (rebrand part B) splits two features off a borrowed permission so a role can grant each on its own. The view cascade (`rbac.View`) takes a permission's area from its first dot-segment, so each split uses a new first segment: Agent binaries moves from `agents.view`/`agents.versions` to [`binaries.view`/`binaries.manage`](#permission-matrix), and the global default retention policy moves from `retention.defaults.edit` (an edit permission with no view, whose `retention` segment also mis-cascaded into the project `retention.view`) to [`retentiondefaults.view`/`retentiondefaults.edit`](#permission-matrix). The migration renames the action grants in place and gives the new view to every role that already held the host permission, so no one loses access.

Migration `0059_split_org_pref_perms.sql` (rebrand) gives each Organization-preferences tab its own permission, so a role can grant them apart. Following the same first-segment rule: Branding moves from `org.branding.manage` to [`branding.view`/`branding.manage`](#permission-matrix) (applying a branding and setting the default move to the narrow routes `PUT /api/org/active-branding` and `PUT /api/org/default-branding`); the sign-in policy moves off `auth.*` to [`security.view`/`security.manage`](#permission-matrix); and the MFA tab stops borrowing `users.view`, becoming [`mfa.view`](#permission-matrix) (the list route `GET /api/mfa/users`) and [`mfa.manage`](#permission-matrix) (another user's two-step reset and resync, off `users.resetpassword`). The migration renames the branding action in place and gives `branding.view` and `security.*` to every role that already held the host permission; `mfa.view`/`mfa.manage` are seeded to no role, so only Admin administers two-step until an admin grants them, which is who could before. Then it raises `rbac_state.version`.

## Migration 0077 (several roles per user)

Migration `0077_several_roles.sql` lets a user hold several roles in one place (ADR 0072). It changes no assignment. The new rule can still give people more, because their global roles now count in the projects where they also hold a role, for approvals too. [configuration.md](configuration.md#upgrading-to-several-roles-per-user-migration-0077) has the query that lists them.

## Migration 0078 (where a role can be given)

Migration `0078_role_places.sql` adds `assignable` to roles (ADR 0073) and sets it to `both` for every role, built-in and custom. It changes no grant and no assignment, so nobody gains or loses access. Nothing is limited until someone edits a role.

## Authentication

### Passwords

- Hashed with **argon2id**: 19 MiB of memory, 2 passes, 1 thread, a 16-byte salt and a 32-byte key, stored as a PHC string. The server computes at most 4 hashes at once.
- A password is 12 to 256 characters by default, with no other composition rules. The sign-in policy can change the shortest and longest length and require distinct characters, an uppercase letter, a lowercase letter, a digit or a symbol ([security.md](security.md#sign-in-policy)).
- Login: `POST /api/auth/login` with username and password. An unknown username and a wrong password give the same `401 unauthorized` in comparable time. A disabled user gets the same answer. Only a user with Local off gets another one, `401 sso_only`, so the sign-in page can point them to single sign-on.
- **How a user signs in** is two options of the user, Local and SSO ([sso.md](sso.md#choose-how-each-user-signs-in)). Changing them on an existing user opens or closes a way into the account, so besides `users.edit` it needs what a password reset needs: `users.resetpassword`, a signed-in session, every grant the user holds and every approver role.
- An admin never sets a password. Creating a user with Local on, turning Local on and resetting a password return a one-time password, shown once. A user who signs in with it must replace it before doing anything else ([Enforcement](#enforcement)). It stops working after 72 hours by default (`oneTimePasswordHours` in the [sign-in policy](security.md#sign-in-policy)). An expired one gets `403 one_time_password_expired`, and an admin resets it again.
- A user changes their own password with `POST /api/me/password`, sending the current one. This ends all of their other sessions and revokes all of their API tokens, so a token that may have leaked with the old password stops working; the session they changed it from stays signed in.
- An admin password reset ends the user's sessions and deletes their API tokens.

### Login rate limit

Every login attempt counts against three limits, shared by all server replicas. Each is a sign-in
policy setting (Organization preferences > Security, ADR 0057);
the defaults are what the server enforced before they were settings, and the ranges are floors a
holder of `security.manage` cannot go below:

| Limit | Setting | Default per minute | Range |
|---|---|---|---|
| One client address, any username | `loginLimitAddress` | 5 | 1 to 100 |
| One username from one client address | `loginLimitUserAddress` | 5 | 1 to 100 |
| One username, all addresses | `loginLimitUser` | 50 | 1 to 1000 |

A change reaches a replica within 5 seconds, which is the policy cache's TTL.

The limits are counted in the order of the table, and counting stops at the first one passed: the server answers `429 rate_limited` without checking the password, and writes one `auth.rate_limited` row (`data.limit`, `data.address`, and the user as target when the username exists) when a limit is first passed in its minute. A refused attempt therefore never counts against the username, so one address adds at most 5 a minute to a user's count and cannot lock that user out. An IPv6 client is counted by its /64. Failed single sign-ons are counted apart, by address only: past the address limit they leave one `auth.rate_limited` row (`data.limit` `sso`) in that minute instead of a row each. Password changes count against the two username limits.

The client address is the TCP peer, or, when the peer is a trusted proxy (`MZ_TRUSTED_PROXIES`, see [configuration.md](configuration.md)), the rightmost `X-Forwarded-For` entry that is not a trusted proxy.

### Sessions

A successful login sets a session cookie. Its id is a row in `sessions`.

| Property | Value |
|---|---|
| Name | `__Host-mz_session`: browsers accept it only with `Secure`, `Path=/` and no `Domain` |
| `HttpOnly` | yes: scripts cannot read it |
| `Secure` | yes: sent over HTTPS only |
| `SameSite` | `Strict` |
| Idle timeout | The sign-in policy's `sessionIdleMinutes`, default 12 h. `MZ_SESSION_TTL` only set its first value, when the policy was created (see [configuration.md](configuration.md)) |
| Lifetime | The sign-in policy's `sessionAbsoluteHours`, default 7 days after login, whatever the activity |

The cookie value is 32 random bytes; the `sessions` row stores only its SHA-256. Expiry is decided by the database clock, so every replica agrees. `POST /api/auth/logout` deletes the session. Disabling a user or resetting their password ends all of their sessions.

### CSRF header

Login, and every mutation (`POST`, `PUT`, `PATCH`, `DELETE`) authenticated by the session cookie, must send:

```
X-Requested-With: minzo
```

A cross-site form or image request cannot set this header. Together with `SameSite=Strict` it blocks cross-site request forgery. Without it the server answers `403 forbidden`. The SPA sends it on every call. Calls authenticated by an API token do not need it, because a browser never attaches a bearer token by itself.

### API tokens

For scripts and automation:

```
Authorization: Bearer <api token>
```

- A user creates, lists and revokes their own tokens (`/api/me/tokens`, see [api/rest.md](api/rest.md#api-tokens)). Only a signed-in browser session can create one; a token cannot create another.
- The value is `mzt_` followed by 43 characters. It is shown once at creation and stored only as a SHA-256 (`api_tokens.token_hash`).
- Each token belongs to a user and acts with that user's roles.
- A token expires after 90 days by default, at most 365; both are sign-in policy settings. `last_used_at` is updated on use, at most once a minute, so stale tokens are easy to find.
- A user with `users.tokens` lists and revokes any user's tokens. Disabling a user or resetting their password deletes their tokens.

### Bootstrap admin

On a fresh install there are no users. The ordinary way to make the first one is the browser: open `/signup` and paste the setup token the server printed at start ([First-run setup](#first-run-setup)). Then create named accounts for each operator and stop using that account for daily work.

`bootstrap-admin` is the way in when the browser is not: an install behind a proxy that is not up yet, an automated provisioning script, or an install whose administrators are all locked out.

```bash
minzo-server bootstrap-admin --username admin
# prints a one-time password
```

Log in with the one-time password and choose your own. It works for 72 hours by default; after that, run the command again with `--force`.

The command refuses while any enabled global Admin exists. When every admin is locked out or has forgotten their password, run it on the host with `--force`: it makes the named user an enabled global Admin with the local sign-in on and a new one-time password, keeps their other roles, and ends their sessions and API tokens. The `auth.bootstrap_admin` row records `"forced": true`.

### First-run setup

An install with no enabled global Admin mints a **setup token** at start, logs it once, and leaves it in `<MZ_STATE_DIR>/setup-token` (mode `0600`). `/signup` turns that token into the first global Admin, who then adds everyone else from User management > Users, exactly as before. `minzo-server setup-token` prints the current token and `setup-token --rotate` replaces it ([configuration.md](configuration.md#commands), ADR 0062).

The three routes it uses (`GET /api/setup`, `POST /api/setup/verify`, `POST /api/setup`) are **outside RBAC by design**: there is no account yet to hold a permission, which is the whole problem they solve. They carry a different guard instead, and only that guard:

- Each answers `404 not_found` from the moment an enabled global Admin exists - not `403`, so the route's existence says nothing about the install. The check runs before the body is read and before the rate limit counts an attempt.
- The claim re-reads both the administrator count and the token inside one transaction holding the bootstrap lock (the same lock `bootstrap-admin` takes), so two browsers, or a browser racing `bootstrap-admin`, cannot both win.
- The window therefore shuts on the first claim and never reopens, because the last-Admin rule above guarantees an enabled global Admin always exists from then on.

The claim writes an `auth.setup_admin` audit row with the new account as actor; there is no other actor it could have.

### Single sign-on

OpenID Connect providers (Entra ID, Keycloak, Okta, Google and others) and plain OAuth 2.0 providers sign users in and map their groups to roles, and local accounts can require two-step sign-in. See [sso.md](sso.md).

## Migration 0024 (notifications)

Migration `0024_notifications.sql` adds `notifications.view` and `notifications.edit` (ADR 0036). Both are judged in the project and are not ownable: a channel is shared by the project, so Own could not confine it. Every role that holds `connections.view` at All gets `notifications.view`, and every role that holds `connections.edit` at All gets `notifications.edit`. A role that holds either only at Own gets neither, since the new permissions have no Own scope. Admin needs no rows. The migration raises `rbac_state.version`, so replicas reload the matrix on their next request.

## Audit log

Every privileged action and every denied mutation writes one `audit_log` row:

| Column | Contents |
|---|---|
| `at` | Timestamp |
| `actor_user_id` | User, or empty for system actions (agent registration, watchdog, scheduler) |
| `action` | Event name, see below |
| `target_type`, `target_id` | What was acted on, for example `approval` / `512` |
| `data` | JSON details. The values of the keys `password`, `currentPassword`, `newPassword`, `oneTimePassword`, `token`, `secret`, `registrationToken`, `agentSecret`, `jobToken`, `auth` and `webhookSecret` are replaced with `***` at any depth. The whole value goes, so nothing under a connection's `auth` is kept |

Every row a request writes also says where the request came from, in `data`. Rows the server writes by itself (scheduler, watchdog) have none of these:

| Key | Contents |
|---|---|
| `address` | The client address, worked out as for the [login rate limit](#login-rate-limit). Behind a proxy it is the user's address only when `MZ_TRUSTED_PROXIES` names the proxy; otherwise it is the proxy's |
| `forwardedFor` | The `X-Forwarded-For` header as it arrived, at most 256 bytes, when it says more than `address`. It shows every address the proxies passed on, public and private. A client can write anything in it, so it is a hint, never proof |
| `userAgent` | The browser or program that sent the request, at most 256 bytes, in its own words |
| `signedInWith` | How the caller proved who they are: `password`, `oidc` (single sign-on) or `token` (an API token). A row written before anyone is signed in, such as a failed sign-in, has none |
| `apiTokenId` | The id of the API token, when `signedInWith` is `token` |

An event that changes settings also holds `old` and `new` in `data`: each field that differs, with its value before and after, since 2026-12-16. A save that changes nothing has neither. Rows cannot be edited, so older events keep only what they recorded then. A secret is never in either: a variable group's secret reads `***`, or `*** (new value)` when it changed, and `auth.oidc_provider_update` and `org.smtp_update` say only whether the secret changed (`secretChanged`, `passwordChanged`). `role.update` keeps the whole permission map in `old` and `new`, and the name and description before the change in `before`.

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

Events. The auth, user, role, API token, project and denial events are written since milestone M4. The pool, agent, registration token and environment events, except `environment.checks.update`, are written since M5. The connection events, `pipeline.create` and `run.queue` are written since M6, `run.cancel`, `run.authorize` and `run.stage.start` since M7, `run.redeploy` since M9, `run.rerun`, `run.retain` and `run.release` since M14e, and `environment.checks.update`, `approval.approve`, `approval.reject` and `approval.expire` since M10, the role events since M14b, and `environment.update` and `environment.reorder` since 2026-11-23. Later milestones write the events of their areas.

| Area | Events |
|---|---|
| Auth | `auth.login`, `auth.login_failed` (`data.reason`: `unknown_user`, `bad_password`, `disabled`, `locked`, `local_off` or `otp_expired` for a password sign-in, `sso_off` among those of a single sign-on), `auth.mfa_failed`, `auth.logout`, `auth.rate_limited`, `auth.bootstrap_admin` (`data.forced`), `auth.setup_admin`, `auth.password_change`, `user.preferences_update`, `auth.settings_update` (with the keys that changed), `auth.oidc_provider_create`, `auth.oidc_provider_update`, `auth.oidc_provider_delete` (both provider kinds) |
| Two-step sign-in and identities | `user.mfa_enrol`, `user.mfa_disable`, `user.mfa_self_reset`, `user.mfa_resync`, `user.mfa_reset`, `user.identity_link` |
| Users and roles | `user.create`, `user.update` (display name or email), `user.disable`, `user.enable`, `user.delete`, `user.password_reset`, `role.assign`, `role.revoke` (one row per changed assignment), `role.create`, `role.update` (old and new grants, and where the role can be given), `role.delete` |
| API tokens | `apitoken.create`, `apitoken.revoke` |
| Projects | `project.create`, `project.delete` (name, `force`, the count of each kind of child, the artifact and cache bytes, and the users left with no role) |
| Connections | `connection.create`, `connection.update`, `connection.delete` |
| Notifications | `notification.channel.create`, `notification.channel.update`, `notification.channel.delete`, `notification.channel.test` (with `ok` and the error), `notification.subscription.create`, `notification.subscription.update`, `notification.subscription.delete`. A webhook URL is audited as `"***"` |
| Secrets | `variablegroup.create`, `variablegroup.update`, `variablegroup.delete`, `securefile.upload`, `securefile.delete` |
| Organization | `org.settings_update`, `org.smtp_update`, `org.smtp_test` (with the address, `ok` and the error), `org.mcp_update`, `org.branding_create`, `org.branding_update`, `org.branding_delete`, `org.branding_logo_update`, `org.branding_logo_delete` |
| Backups | `backup.destination.create`, `backup.destination.update`, `backup.destination.delete`, `backup.destination.test`, `backup.job.create`, `backup.job.update`, `backup.job.delete`, `backup.job.run`, `backup.restore_start`, `backup.restore`, `backup.restore_failed` |
| Retention | `retention.update`, `retention.pass` (system) |
| Audit log | `audit.export_view` (an audit log backup was loaded) |
| MCP | `mcp.tool` (a tool that changes something was called, [security.md](security.md#mcp-endpoint)) |
| Tasks | `task.import` (with the task id, name, version, sha256 and size; the CLI writes it with no actor) |
| Pools and agents | `pool.create`, `pool.update` (the old and new settings), `pool.delete` (name, `force`, the agent count and the token names), `agent.register`, `agent.reregister`, `agent.sealkey.set` (the key's fingerprint and `clientAddress`), `agent.update` (enable, disable, capabilities), `agent.update.request`, `agent.update.pool.request`, `agent.delete`, `agent.version.upload`, `agent.version.default`, `agent.version.delete`, `agent.version.file.delete` |
| Registration tokens | `regtoken.create`, `regtoken.edit`, `regtoken.rotate`, `regtoken.revoke`, `regtoken.renew`, `regtoken.delete`. Rows written before the token merge also carry `robot.create`, `robot.edit`, `robot.rotate` and `robot.revoke`; the log is a hash chain, so they are never rewritten (ADR 0056) |
| Environments | `environment.create`, `environment.update`, `environment.reorder`, `environment.delete`, `environment.checks.update`, `environment.resource.add`, `environment.resource.update`, `environment.resource.remove`. Rows written before 2026-12-09 also carry `environment.rollback` |
| Pipelines | `pipeline.create`, `pipeline.update`, `pipeline.delete` (with `force: true` and the counts of runs, artifacts, bytes and retained runs on a force delete), `pipeline.disable`, `pipeline.resume`, `pipeline.yaml.commit`, `folder.create`, `folder.rename`, `folder.delete` |
| Templates | `template.create`, `template.update`, `template.delete`, `template.version.create`, `template.tag.set`, `template.tag.delete`, `template.push`, `template.pull` |
| Runs | `run.queue`, `run.cancel`, `run.authorize`, `run.stage.start`, `run.rerun`, `run.retain`, `run.release`, `run.delete` (pipeline, run number, build number and counts). Rows written before 2026-12-09 also carry `run.redeploy` |
| Approvals | `approval.approve`, `approval.reject`, `approval.expire` (system) |
| Approval requests | `request.create`, `request.approve`, `request.reject`, `request.cancel`, `request.secret` (kind, name, project), `request.settings_update`. The change itself is audited as always, such as `project.delete` or `role.assign`, with the person who asked as its actor and the id of the request as `approvalRequest` |
| Denials | `access.denied` (any mutation refused with `403` or `409`, with the route, method, reason and missing permission) |

`auth.login_failed` for an unknown user records the client address but not the submitted username, because people sometimes type their password into that field.

`agent.register` and `agent.reregister` have no actor: the agent registers itself with a registration token. Their `data` holds the agent's name, pool and environments, `registrationTokenId`, `registrationTokenName` and `clientAddress`, so an admin can find every agent a leaked token registered. A pool a token creates writes `pool.create` with `"autoCreated": true` and the token id. No row holds a token or secret value.

`GET /api/audit` lists the log newest first, filtered by actor (username or display name), action, target and time range ([api/rest.md](api/rest.md#audit-log)). It needs `audit.view`; at Own scope it lists only the rows whose actor is the caller.

`connection.create` and `connection.update` record the fields the request set; `connection.create` also records the name, kind and URL. A changed `auth` or `webhookSecret`, cleared ones included, shows as `"***"`, so a secret change is visible without its value. `pipeline.create` records the names of the pipeline-settings variables, not their values. `run.queue` records the project, pipeline, run number, build number, branch and commit; only manual runs write it, because triggered runs have no actor. `run.cancel` and `run.authorize` record the project, pipeline and run number, and `run.stage.start` also the stage. `run.rerun` records the project, pipeline, run number, stage, mode, the stage's new attempt and the names of the cascaded stages. `run.retain` records the project, pipeline, run number, the pin's id and its note; `run.release` records them with the pin's id and kind, and the target of both is the run. `run.redeploy`, in rows from before 2026-12-09, records the project, pipeline, the new run's number and build number, and `redeployOfRunId`, the source run; its target is the new run. A repeated cancel writes no row, and neither does a `pr.autoCancel` cancel or a `runLatest` cancel, which have no actor. `environment.create` records the project, the name, and the `position` and `production` the environment was created with. `environment.update` records the project, the environment's name, its `production` flag and its `keepReleases` count; `environment.delete` records the project, the name, `force` and the number of resources and checks removed; `environment.reorder` targets the project and records the project and the environment `ids` in their new order. `environment.checks.update` records the project, the environment and the old and new lists. `approval.approve` and `approval.reject` record the run, project, pipeline, stage, the environment (or the job of a `ManualApproval@1` approval), the decision and the comment; the target is the approval. `approval.expire` has no actor. `variablegroup.create`, `variablegroup.update` and `variablegroup.delete` record the project and name, and the first two the variables, each secret as `"***"`. `securefile.upload` and `securefile.delete` record the project, name and size, never the content.

Git host settings use the existing events ([git-hosts.md](git-hosts.md#2-trigger-modes)). A change to a connection's `triggerMode`, `pollIntervalSeconds` or `reportStatus` is recorded as `connection.update`. `pipeline.update` records a folder move (old and new folder), or a change of the pipeline's name, YAML path or default branch (old and new values). No new permission covers them: connection fields need `connections.edit`, and `statusName` is set when the pipeline is created (`pipelines.create`) and cannot be changed (TD-79).

## Open items

None. Milestone M4 settled the eight items this page listed: how project and global roles combine (they add up since ADR 0072), the API token endpoints and lifetime, the idle timeout's default, the CSRF rule for tokens, the forced first password change, the argon2id parameters, the audit read endpoint and the cookie name. See ADR 0012.
