# REST API

> Status: implemented in v1. Every route on this page is served, and a test checks this page
> against the server's route table. Task import is implemented after v1 (2026-10-29), with
> plugin tasks (ADR 0029).

This is the JSON API that the web UI and automation scripts use. It lists every endpoint with its required permission and example requests and responses. The agent API is separate: see [agent-protocol.md](agent-protocol.md).

Related: [../rbac.md](../rbac.md), [../security.md](../security.md), [../environments-and-approvals.md](../environments-and-approvals.md), [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md).

Field names in the response examples follow the data model. The examples show the shapes v1 returns.

## Contents

- [Conventions](#conventions)
- [Errors](#errors)
- [Pagination](#pagination)
- [Auth](#auth)
- [Preferences](#preferences)
- [Personal notifications](#personal-notifications)
- [API tokens](#api-tokens)
- [Projects](#projects)
- [Pipelines](#pipelines)
- [New pipeline wizard](#new-pipeline-wizard)
- [Runs](#runs)
- [Logs](#logs)
- [Approvals](#approvals)
- [Environments](#environments)
- [Agents and pools](#agents-and-pools)
- [Approval requests](#approval-requests)
- [Admin](#admin)
- [Audit log](#audit-log)
- [Guide](#guide)
- [Webhooks](#webhooks)
- [Retention](#retention)
- [Backups](#backups)
- [Single sign-on and second factor](#single-sign-on-and-second-factor)
- [Organization](#organization)
- [MCP](#mcp)
- [Open items](#open-items)

## Conventions

| Item | Rule |
|---|---|
| Base URL | `https://ci.example.internal/api` |
| Agent downloads | `GET /download/{name}` serves `minzo-client-linux-amd64` (also as `minzo-client`), `minzo-client-windows-amd64.exe` (also as `minzo-client.exe`), `minzo-client-linux-amd64.tar.gz`, `install-agent.sh` and `install-agent.ps1` without sign-in (since 2026-11-01, ADR 0041). The same names with a version, such as `minzo-client-linux-amd64-1.5.0` ([the uploaded names](#post-apiagent-versionsname)), serve that version, and `.sha256` after any of them serves its checksum. Any other name is `404` ([../agents.md](../agents.md)) |
| Other paths | A `GET` outside `/api/` and `/download/` answers the web UI's page, never a JSON `404` ([../web-ui.md](../web-ui.md)) |
| Format | JSON, UTF-8. Send `Content-Type: application/json` with a body |
| Timestamps | RFC 3339, UTC: `2026-10-20T08:40:02Z` |
| Auth, browser | Session cookie from `POST /api/auth/login` (`HttpOnly`, `Secure`, `SameSite=Strict`) |
| Auth, scripts | `Authorization: Bearer <api token>` |
| CSRF | Login and the other routes that need no sign-in (a branding's logo image excepted), and every mutation (`POST`, `PUT`, `PATCH`, `DELETE`) authenticated by the session cookie, send `X-Requested-With: minzo`. Calls with an API token do not need it |
| Permissions | Every route declares its permission, a catalogue id such as `runs.view` ([GET /api/permissions](#get-apipermissions)), checked by `rbac.Require`. See [../rbac.md](../rbac.md#enforcement) |
| Own scope | A role grants a permission at All or at Own. At Own, a list keeps only the caller's own items, an item outside the caller's view scope answers `404 not_found` as if it did not exist, and an action on a visible item the caller does not own answers `403 own_scope` ([../rbac.md](../rbac.md#scopes-all-and-own)) |
| Bodies | At most 1 MiB, also `400 bad_request` when larger; the routes that take a pipeline's YAML text to commit or keep as a draft, at most 41 MiB; a file upload names its own limit. Unknown fields are rejected with `400 bad_request`, and so is a `\u0000` (NUL) character anywhere in the JSON; the agent API is not covered by this rule |
| Names | A project, pool, environment or folder segment is 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It keeps the case typed and is unique without regard to case: a second name that differs only by case is `409 conflict` with the words "names ignore case". Wherever a request names one (a path, a `project` query or body field, an agent registration, a token's pools and environments, a plan's `pool:` and `environment:`), any case reaches the same object, and answers show the stored spelling |

A typical script call:

```bash
curl -sS -X POST https://ci.example.internal/api/runs/1234/cancel \
  -H "Authorization: Bearer $MZ_API_TOKEN" \
  -H "X-Requested-With: minzo"
```

## Errors

Every error has the same body:

```json
{"error": {"code": "forbidden", "message": "missing permission approvals.decide"}}
```

| HTTP | `code` | When |
|---|---|---|
| 400 | `confirm_mismatch` | A force delete whose `confirm` is not the exact name of the pipeline, pool, project or environment ([DELETE …/pipelines/{id}](#delete-apiprojectsppipelinesid), [DELETE /api/pools/{id}](#delete-apipoolsid), [DELETE /api/projects/{id}](#delete-apiprojectsid), [DELETE /api/environments/{id}](#delete-apienvironmentsid)), a user delete that does not repeat the username ([/api/users](#apiusers)), or a restore that does not repeat the database name ([POST /api/backups/runs/{id}/restore](#post-apibackupsrunsidrestore)) |
| 400 | `bad_code` | A wrong or used second-factor code from a signed-in caller ([DELETE /api/me/mfa](#delete-apimemfa)) |
| 400 | `bad_request` | Malformed JSON, missing field, unknown field, invalid query parameter, a connection field that breaks its rule ([/api/connections](#apiconnections)), a pool or environment that does not exist ([Registration tokens](#registration-tokens)) |
| 401 | `unauthorized` | No session or token, expired session or token, wrong login, a webhook delivery that failed verification or reached a connection that takes no webhooks |
| 401 | `bad_token` | A wrong, expired or claimed setup token ([First-run setup](#first-run-setup)) |
| 401 | `mfa_expired` | The sign-in that waited for a second factor has expired ([POST /api/auth/mfa](#post-apiauthmfa)) |
| 403 | `forbidden` | Permission missing, `X-Requested-With` missing, an API token on a session-only route, a wrong current password, or the user is not an approver for this check |
| 403 | `own_scope` | The caller holds the permission only at Own, and the item is visible to them but not theirs ([Conventions](#conventions)) |
| 403 | `escalation` | The change would give away permissions the caller does not hold at the same or a wider scope: a role's grants, a role assignment, a password reset, a disable or an enable. The message names the missing permissions ([/api/roles](#apiroles), [/api/users](#apiusers)) |
| 403 | `self_assignment` | A caller without a global Admin assignment changes their own role assignments |
| 403 | `approver_role` | A caller without a global Admin assignment creates a user with, or assigns, a role that an approval check's `approverRoles` names, or resets the password of or disables a user who holds one, without holding that role in the same project or globally ([/api/users](#apiusers)) |
| 401 | `sso_only` | A password sign-in for a user whose only sign-in is single sign-on, whatever the password ([POST /api/auth/login](#post-apiauthlogin)) |
| 403 | `one_time_password_expired` | A password sign-in with a one-time password that is too old ([POST /api/auth/login](#post-apiauthlogin)) |
| 403 | `password_change_required` | The user must replace their one-time password first. Only `GET /api/me`, `POST /api/me/password` and logout work until then |
| 403 | `mfa_enrolment_required` | A second factor is required and the user has none yet ([GET /api/me](#get-apime)). An API token of such a user is refused the same way |
| 404 | `not_found` | Unknown id, or an object the caller may not see |
| 404 | `commit_unavailable` | The server no longer holds the commit of a run ([GET /api/runs/{id}/change](#get-apirunsidchange)) |
| 404 | `no_such_version` | An agent is asked for a version the server holds no binary of ([POST /api/agents/{id}/update](#post-apiagentsidupdate)) |
| 409 | `conflict` | Self-approval, second decision by the same user, approval no longer pending, duplicate name, duplicate `statusName`, duplicate artifact, a run change its state does not allow ([Runs](#runs)), a revoked registration token that is edited or rotated |
| 409 | `folder_not_empty` | A folder delete while a pipeline or a child folder record is below the path |
| 409 | `locked` | A change to the built-in `admin` role, which holds every permission |
| 409 | `in_use` | A role that a user holds, an environment approval check names or a group mapping gives is deleted, or a role's `assignable` no longer allows a place where a user holds it or a group mapping gives it; the message names each use. Also an agent version that agents report or have requested ([DELETE /api/agent-versions/{version}](#delete-apiagent-versionsversion)), an imported task version that a run which has not finished uses ([DELETE /api/tasks/{id}/versions/{version}](#delete-apitasksidversionsversion)), a registration token that registered an agent still on the server ([Registration tokens](#registration-tokens)), and a backup destination a job uses ([Backups](#backups)) |
| 409 | `exists` | An agent version already holds the uploaded file ([POST /api/agent-versions/{name}](#post-apiagent-versionsname)), or a task bundle's id and version are imported already ([POST /api/tasks/import](#post-apitasksimport)) |
| 409 | `last_admin` | The change would leave no enabled user with a global Admin assignment |
| 409 | `own_account` | A caller who is no global Admin deletes their own account, the installation's first account disables or deletes itself, or a caller resets or resyncs their own second factor through the `/api/users` routes |
| 409 | `mfa_required`, `sso_account` | A second factor turned off while it is required, or set up on an account without a password ([GET /api/me/mfa](#get-apimemfa)) |
| 409 | `run_not_finished`, `stage_not_rerunnable`, `no_failed_jobs`, `fork_not_authorized`, `rerun_in_progress`, `plan_unavailable`, `inputs_gone`, `task_deleted` | A rerun that breaks a rule ([POST /api/runs/{id}/stages/{name}/rerun](#post-apirunsidstagesnamererun)) |
| 409 | `too_many_pins` | A run is retained while its pipeline holds 100 pins ([POST /api/runs/{id}/leases](#post-apirunsidleases)) |
| 409 | `too_many_favourites` | A pipeline is starred while the caller stars 200 ([favourite](#put-and-delete-apiprojectsppipelinesidfavourite)) |
| 409 | `busy` | An audit chain verify is already running in this server process ([POST /api/audit/verify](#post-apiauditverify)) |
| 409 | `active_runs`, `active_run` | A pipeline or project force delete while a run of it has not finished, a run delete of an unfinished run ([DELETE …/pipelines/{id}](#delete-apiprojectsppipelinesid), [DELETE /api/projects/{id}](#delete-apiprojectsid), [DELETE /api/runs/{id}](#delete-apirunsid)) |
| 409 | `retained`, `redeploy_source` | A run delete of a pinned run, or of the source of a redeploy run made before 2026-12-09 ([DELETE /api/runs/{id}](#delete-apirunsid)) |
| 409 | `pool_in_use`, `active_dispatches` | A pool delete while agents, tokens or jobs use the pool, or while it is a resource of an environment ([DELETE /api/pools/{id}](#delete-apipoolsid)) |
| 409 | `environment_in_use`, `active_deployment`, `environment_locked`, `approval_history` | An environment delete that a resource, a deployment, its lock or an approval record blocks ([DELETE /api/environments/{id}](#delete-apienvironmentsid)) |
| 409 | `project_in_use` | A project delete, without force, while anything at all is inside the project ([DELETE /api/projects/{id}](#delete-apiprojectsid)) |
| 409 | `already_requested` | A change like one that already waits for approval ([Approval requests](#approval-requests)) |
| 409 | `requester_gone`, `requester_permission`, `request_outdated` | The last approval of a change whose requester is disabled, deleted or no longer allowed to make it, or that would no longer do what the request says ([Approval requests](#approval-requests)) |
| 409 | `downstream_active`, `run_finishing` | A run, pipeline or project force delete while a run elsewhere still reads the artifacts, or while a run's `run_finished` event is not handled yet ([DELETE /api/runs/{id}](#delete-apirunsid), [DELETE /api/projects/{id}](#delete-apiprojectsid)) |
| 409 | `pipeline_disabled` | A queue on a disabled pipeline ([POST …/disable](#post-apiprojectsppipelinesiddisable)) |
| 409 | `task_deleted` | A queue whose pipeline uses a plugin task version that was deleted while the run was being created ([DELETE /api/tasks/{id}/versions/{version}](#delete-apitasksidversionsversion)); queue it again |
| 409 | `not_restorable`, `not_verifiable`, `not_viewable` | A backup that cannot be restored, or an audit log backup that cannot be loaded ([Backups](#backups)) |
| 409 | `name_taken`, `seeded` | A branding with a name in use, or the delete of a built-in one ([Organization](#organization)) |
| 409 | `local_off` | A password reset or change for a user without a local password ([/api/users](#apiusers)) |
| 409 | `no_public_url` | A single sign-on start on a server without `MZ_PUBLIC_URL` ([POST /api/auth/oidc/{id}/start](#post-apiauthoidcidstart)) |
| 413 | `too_large` | A webhook delivery over 25 MiB ([Webhooks](#webhooks)), a secure file over 1 MiB ([/api/secure-files](#apisecure-files)), an agent file over 256 MiB ([POST /api/agent-versions/{name}](#post-apiagent-versionsname)), a task bundle over 100 MiB ([POST /api/tasks/import](#post-apitasksimport)), an audit log backup over 64 MiB ([Load](#audit-log-backups-load)) |
| 422 | `unprocessable` | The request is valid JSON but cannot be processed: pipeline compile errors, a parameter value not allowed, a branch that cannot be queued, a pipeline's connection that is not a git kind, a repository that cannot be read, invalid check config, a secure file name that is not a valid file name or is all digits |
| 429 | `rate_limited` | Login or password-change rate limit ([../rbac.md](../rbac.md#login-rate-limit)), or the repository list limit of the New pipeline wizard ([GET /api/connections/{id}/repositories](#get-apiconnectionsidrepositories)), which the Branch control picker shares ([GET /api/environments/{id}/repositories](#get-apienvironmentsidrepositories)) |
| 500 | `internal` | An unexpected failure. The body carries no detail; the server log has it |
| 502 | `bad_gateway` | The fetch from the git host failed while a run was being queued |
| 502 | `host_unreachable` | The git host did not answer a repository list or a pipeline check of the New pipeline wizard ([New pipeline wizard](#new-pipeline-wizard)) |
| 502 | `provider_unreachable` | A single sign-on provider could not be reached ([POST /api/auth/oidc/{id}/start](#post-apiauthoidcidstart)) |
| 503 | `unavailable` | The webhook endpoint could not record a delivery. It answers `503` instead of `500`, because one host suspends a subscription after other error codes. Also a log stream over the replica's cap ([Logs](#logs)), and a task import on a server whose object store cannot hold bundles ([POST /api/tasks/import](#post-apitasksimport)), and an agent file upload on a server without one |
| 503 | `agent_binary_missing` | The server cannot read the agent binary an update needs ([POST /api/agents/{id}/update](#post-apiagentsidupdate)) |
| 503 | `maintenance` | The database is being restored from a backup ([Backups](#backups)). Every route answers it until the server restarts |

A `422` from a compile carries a `diagnostics` array. Each entry has `severity` (`error` or
`warning`), `file`, `line`, `col` and `message`. Warnings never fail a compile; they are returned
with the errors when a compile fails. A `422` for any other reason has no `diagnostics`:

```json
{
  "error": {
    "code": "unprocessable",
    "message": "pipeline did not compile",
    "diagnostics": [
      {"severity": "error", "file": "pipeline.yml", "line": 14, "col": 5,
       "message": "'pool.vmImage' is not supported: there are no hosted agents; use 'pool.name'"},
      {"severity": "error", "file": "stages/caller.yml@templates", "line": 4, "col": 20,
       "message": "parameter 'maxParallel' must be one of '1', '2', '25%', '50%', not '30%'"},
      {"severity": "warning", "file": "pipeline.yml", "line": 9, "col": 5,
       "message": "'uses' is ignored"}
    ]
  }
}
```

## Pagination

List endpoints take `?limit=&cursor=` and return `items` plus `nextCursor`:

```http
GET /api/agents?limit=50&cursor=eyJpZCI6NTd9
```

```json
{"items": [ … ], "nextCursor": "eyJpZCI6MTA3fQ"}
```

`nextCursor` is `null` on the last page. Treat the cursor as opaque.

`limit` defaults to 50. A value above 200 is treated as 200; a value below 1, or a cursor the server did not issue, is `400 bad_request`.

## Auth

### First-run setup

Three routes exist **only while the install has no enabled global Admin** (ADR 0062). Every one of them answers `404 not_found` from the moment one exists, so on an install that has been set up they are not there at all. None needs a session; all need `X-Requested-With: minzo`. The two `POST`s are rate limited by client address, like login ([../rbac.md](../rbac.md#login-rate-limit)).

### GET /api/setup

Permission: none. Lets the sign-in screen offer the setup link.

```json
{"required": true}
```

Errors: `404 not_found` (the install has an administrator - the normal answer).

### POST /api/setup/verify

Permission: none. Checks the setup token so the screen can refuse a wrong one before the account form is filled in. It is not the security boundary: `POST /api/setup` carries the token again and checks everything.

```http
POST /api/setup/verify
Content-Type: application/json
X-Requested-With: minzo

{"token": "…"}
```

Response: `204 No Content`.

Errors: `400 bad_request`, `401 bad_token` (wrong, expired or already claimed, all with the same body), `404 not_found`, `429 rate_limited`.

### POST /api/setup

Permission: none. Creates the first global Admin from the setup token and signs them in. `username` and `password` are required; `email` and `displayName` may be empty. The account is created with `mustChangePassword` false: the operator chose this password.

```http
POST /api/setup
Content-Type: application/json
X-Requested-With: minzo

{"token": "…", "username": "admin", "email": "admin@example.internal",
 "displayName": "A. Admin", "password": "…"}
```

The answer is the body of `POST /api/auth/login` with the same session cookie: `{"user": {…}}`.

The whole claim is one transaction under the bootstrap lock, which re-reads both the administrator count and the token inside it, so two browsers cannot both win: the second gets `404`.

Audited as `auth.setup_admin`.

Errors: `400 bad_request` (username against the rule, a password that breaks the [sign-in policy](#put-apiauthsettings), or a field too long), `401 bad_token`, `404 not_found`, `409 conflict` (the username is taken), `429 rate_limited`.

### POST /api/auth/login

Permission: none. Needs `X-Requested-With: minzo`. Rate limited ([../rbac.md](../rbac.md#login-rate-limit)). The username matches in any letter case.

```http
POST /api/auth/login
Content-Type: application/json
X-Requested-With: minzo

{"username": "rm.lee", "password": "…"}
```

```http
HTTP/1.1 200 OK
Set-Cookie: __Host-mz_session=…; Path=/; HttpOnly; Secure; SameSite=Strict

{"user": {"id": 3, "username": "rm.lee", "displayName": "R. Lee", "email": "rm.lee@example.internal",
          "disabled": false, "mustChangePassword": false, "mfaEnabled": false,
          "roles": [{"role": "developer", "project": null}], "createdAt": "2026-10-20T08:40:02Z"}}
```

The cookie has no expiry date, so the browser drops it when it closes. When `mustChangePassword` is `true`, the client must call `POST /api/me/password` next.

When the user has a second factor (ADR 0048), a right password answers `200` with `{"mfaRequired": true, "mfaToken": "…"}` and no cookie; the client sends the token and a code to `POST /api/auth/mfa` within five minutes.

Errors: `400 bad_request` (missing field), `401 unauthorized` (unknown user, wrong password or disabled user, all with the same body), `401 sso_only` (the user has no local sign-in and must use single sign-on; whoever asks learns that the username exists), `403 forbidden` (no `X-Requested-With`), `403 one_time_password_expired` (right password, but it is a one-time password older than `oneTimePasswordHours`; an administrator resets it), `429 rate_limited`.

### POST /api/auth/logout

Permission: a signed-in session; an API token gets `403`. Deletes the session and clears the cookie. Response: `204 No Content`. Audited as `auth.logout`.

### GET /api/me

Permission: a signed-in caller, session or token. Works while a one-time password is pending; then `oneTimePasswordExpiresAt` says until when that password works (absent otherwise), and `mustChangePassword` is `true` when this session must replace it before anything else: not for an API token, and not for a single sign-on session once the one-time password has expired.

```json
{
  "id": 3,
  "username": "rm.lee",
  "displayName": "R. Lee",
  "email": "rm.lee@example.internal",
  "disabled": false,
  "localLogin": true,
  "ssoLogin": false,
  "mustChangePassword": false,
  "mfaEnabled": false,
  "roles": [
    {"role": "developer", "project": null},
    {"role": "release_manager", "project": "platform"}
  ],
  "createdAt": "2026-10-20T08:40:02Z",
  "sessionVia": "password",
  "effective": {
    "global": {"dashboard.view": "all", "pipelines.view": "all", "runs.view": "all", "guide.view": "all"},
    "projects": {
      "platform": {"dashboard.view": "all", "pipelines.view": "all", "runs.view": "all", "runs.rerun": "all", "approvals.decide": "all", "guide.view": "all"}
    }
  }
}
```

`localLogin` and `ssoLogin` say how the user may sign in: with a local password, through single sign-on, or both (ADR 0070). `sessionVia` (only on `/api/me`) is how this session began, `password` or `oidc` (every single sign-on); absent for an API token.

`mfaEnabled` is true once the user confirmed a second factor. `mfaEnrolmentRequired` (only on `/api/me`) is true while "require a second factor" is on and the caller, signed in with a password, has none: every route but `GET /api/me`, the `/api/me/mfa` set-up routes, `POST /api/me/password` and logout then answers `403 mfa_enrolment_required`.

`effective` is what the caller may do (since M14b). `global` maps each catalogue permission the caller holds globally to its scope, `all` or `own`; `projects` does the same for each project where the caller holds a role, judged as the server judges a route in that project: their global roles and their roles there add up for project-judged permissions, global-judged permissions come from the global roles, and `guide.view` takes the widest scope of any role. A permission the caller does not hold is left out. The example is shortened. The web UI builds its menus and buttons from it.

`GET /api/users/{id}` and the items of `GET /api/users` have the same shape, without `effective` and `sessionVia`. There `localLogin`, `ssoLogin`, `mustChangePassword`, `oneTimePasswordExpiresAt` and `mfaEnabled` of another user come only to a caller who holds `users.edit` or `users.resetpassword`.

### POST /api/me/password

Permission: a signed-in caller. Works while a one-time password is pending. Counts against the username login limits.

```json
{"currentPassword": "…", "newPassword": "…"}
```

`currentPassword` is not needed, and not read, in a single sign-on session that must replace a one-time password (`mustChangePassword` is `true`): the provider has just confirmed the person.

The new password follows the [sign-in policy](#put-apiauthsettings) (12 to 256 characters by default) and differs from the current one. The change ends the caller's other sessions and revokes all of their API tokens (the session it was sent from stays signed in), so a token that may have leaked with the old password stops working. Replacing a one-time password keeps the tokens. Response: `204 No Content`. Audited as `auth.password_change`.

Errors: `400 bad_request` (new password against the policy, or unchanged), `403 forbidden` (wrong current password), `409 local_off` (the account has no local password), `429 rate_limited`.

## Preferences

### GET /api/me/preferences

Permission: a signed-in caller; the route takes no user id, so it reads the caller's own preferences only. Always `200`: a field never saved has its default.

```json
{"theme": "system", "motion": "system", "timeZone": "", "timeFormat": "auto", "timestamps": "relative",
 "dateFormat": "medium", "landingPage": "dashboard", "defaultProject": "", "logWrap": true,
 "logTimestamps": false, "logFontSize": "normal", "sidebarCollapsed": false, "pageSize": 10,
 "font": "org", "textSize": "default", "overrides": {…}, "locked": {…}}
```

The flat fields are the **effective** values (the organization defaults under the caller's own
overrides). The response also carries `overrides` (the caller's raw choices, with the `"org"`/`0`
"follow the organization" sentinels) and `locked` (which appearance, regional and page-size fields
the organization locks).

### PUT /api/me/preferences

Permission: a signed-in caller, own preferences only (a session needs `X-Requested-With: minzo`). Replaces the document; a field the body leaves out takes its default, and an unknown field is `400 bad_request`. Response `200` in the shape of the `GET`. An override of a field the organization locks is stored as "follow the organization". Audited as `user.preferences_update`.

| Field | Values |
|---|---|
| `theme` | `org` (follow the organization default), `system`, `light`, `dark` |
| `font` | `org`, `geist`, `montserrat`, `system` |
| `textSize` | `org`, `xsmall`, `small`, `compact`, `default`, `large`: CSS `zoom` on the whole page at 0.67, 0.75, 0.9, 1 and 1.1 |
| `motion` | `system` (follow the operating system), `reduce` (animation off), `full` (animation on; the running lamp spins even when the system asks for reduced motion) |
| `timeZone` | `""` (the browser's) or a zone name such as `Asia/Jakarta` or `UTC` |
| `timeFormat` | `auto`, `12h`, `24h` |
| `timestamps` | `relative` ("12 min ago", a date after 7 days) or `absolute` |
| `dateFormat` | `medium` (15 Oct 2026), `iso` (2026-10-15), `dmy` (15/10/2026), `mdy` (10/15/2026) |
| `landingPage` | `org`, `dashboard`, `pipelines`, `overview`: where sign-in lands |
| `defaultProject` | A project name or `""` (the last project used). A name the user cannot see is ignored |
| `logWrap`, `logTimestamps` | Whether a step log starts with long lines wrapped, and with timestamps |
| `logFontSize` | `small`, `normal`, `large` |
| `sidebarCollapsed` | The sidebar starts as a rail until the user changes it |
| `pageSize` | `0` (follow the organization default), `10`, `50`, `100`: the default rows per page for every list |

Notifications for the runs a user queued are not preferences: they are the caller's own destinations under [/api/me/notifications](#personal-notifications). The `notifyRunFailed`, `notifyRunSucceeded` and `notifyEmail` fields of earlier versions became a personal email destination when the server upgraded (migration 0031), and a `PUT` that names them is `400 bad_request`.

## Personal notifications

Permission: a signed-in caller, own destinations only: the routes take no user id, and another user's destination is `404 not_found`. Design: ADR 0049; set-up of each app: [../notifications.md](../notifications.md).

| Route | Does |
|---|---|
| `GET /api/me/notifications` | Lists the caller's destinations in id order, each with its `events` and delivery state. Answers `{"items": […], "emailConfigured": bool, "events": [the events a destination may name]}` |
| `POST /api/me/notifications` | Adds a destination. `201 Created` with it |
| `PATCH /api/me/notifications/{id}` | Changes a destination's fields or `events`. `204 No Content` |
| `DELETE /api/me/notifications/{id}` | Deletes it with its queued messages. `204 No Content` |
| `POST /api/me/notifications/{id}/test` | Sends a test message now; the same answer and rate limit as a project channel's test |

```json
POST /api/me/notifications
{"kind": "telegram", "name": "Phone", "botToken": "123456789:AAE…", "chatId": "42", "events": ["run.failed", "approval.waiting"]}
```

- A destination gets the events of the runs the caller queued: a run they queued by hand, and a rerun of it (a rerun reopens the same run, which keeps its requester). Runs started by a trigger, a schedule or another user are not theirs.
- `events` names one or more of `run.failed`, `run.succeeded` and `approval.waiting` (a run the caller queued waits for an approval); anything else is `400 bad_request`.
- `kind` is `email`, `slack`, `teams`, `discord`, `googlechat` or `telegram`, with the fields of a [project channel](#notifications) of that kind. A generic `webhook` is a project channel only: any user may add a destination, and a webhook may name any host. `name` is unique among the caller's destinations in any letter case (`409 conflict`). A user has at most 10 destinations.
- Secrets are sealed and never returned, as on a project channel. Writes are audited as `notification.channel.create`, `…update`, `…delete` and `…test` with `"personal": true`.

## API tokens

### GET /api/me/tokens

Permission: a signed-in caller. Lists the caller's tokens, newest first, expired ones included. The value is never returned again.

```json
{"items": [{"id": 12, "name": "release script", "createdAt": "2026-10-20T08:40:02Z",
            "expiresAt": "2027-01-18T08:40:02Z", "lastUsedAt": null}], "nextCursor": null}
```

### POST /api/me/tokens

Permission: a signed-in session; an API token gets `403`, so a token cannot create another.

```json
{"name": "release script", "expiresInDays": 90}
```

`name` is 1 to 100 characters. `expiresInDays` is 1 to the sign-in policy's `tokenMaxDays` (365 by default); left out, it is `tokenDefaultDays` (90 by default). Response `201 Created`: the token as listed, plus `"token": "mzt_…"`, the value. It is shown this once. Audited as `apitoken.create`.

### DELETE /api/me/tokens/{id}

Permission: a signed-in caller. Revokes one of the caller's tokens. Response: `204 No Content`; another user's token is `404 not_found`. Audited as `apitoken.revoke`.

An admin uses `GET /api/users/{id}/tokens` and `DELETE /api/users/{id}/tokens/{tokenId}` (`users.tokens`) for any user's tokens.

## Projects

### GET /api/projects

Permission: a signed-in caller. A caller with a global role sees every project; otherwise only the projects where they hold a role. Paginated.

```json
{"items": [{"id": 1, "name": "platform", "createdAt": "2026-10-20T08:40:02Z"}], "nextCursor": null}
```

### POST /api/projects

Permission: `projects.create`, global role.

```json
{"name": "platform"}
```

A name is 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit, and cannot be changed. It keeps the case typed (`Mixed-Case` is stored and shown as typed) and is unique without regard to case. Response: `201 Created` with the project. A name in use in any case is `409 conflict`, "names ignore case". Audited as `project.create`. `{p}` in the routes below is the project name, in any case: the server uses the stored spelling, and permissions are checked against that project. Existing names keep their spelling.

### DELETE /api/projects/{id}

**Approval:** when this kind of delete needs approval, the answer is `202` with an [approval request](#approval-requests) and nothing is deleted yet.

Permission: `projects.delete`, global role (since 2026-12-04). Keyed by the project's id, not its name. Deletes a project that holds nothing. A project that holds anything — pipelines, runs, environments, connections, variable groups, secure files, pipeline folders, notification channels, users with a role in it, template libraries applied to it or SSO group mappings naming it — is `409 project_in_use`; the message lists each.

With `?force=true` and the project's exact name in the body, `{"confirm": "platform"}`, the project goes with everything inside it, in one transaction: every pipeline with all its runs, logs, artifacts, caches, test results and deployment history, as [DELETE …/pipelines/{id}?force=true](#delete-apiprojectsppipelinesid) does for one; every pipeline folder; every connection with its repositories and its sealed credentials; every environment with its approval checks, locks and resources, so the global agents attached to them lose those deployment targets; every variable group and secure file with their sealed secrets; every notification channel of the project with its subscriptions (a personal channel, which has no project, is untouched); every role assignment in the project, so a user whose only roles were here loses all access; and every group mapping of an SSO provider that names the project. A template library applied to the project loses that link, and one whose git sync reads a connection of the project loses its sync. The project also leaves the `allowedEnvironments` of every registration token, revoked and expired ones too, so a project later created with the same name does not inherit those grants — the same housekeeping a pool delete does for `allowedPools`. **This cannot be undone; there is no archive.** The audit log keeps the project's history.

Three things block the delete whatever is asked, force included: an unfinished run (`409 active_runs`), a run of another project that pinned one of this project's runs as a pipeline resource and is unfinished or the source of a redeploy run made before 2026-12-09 (`409 downstream_active`), and a run whose `run_finished` event is not handled yet (`409 run_finishing`).

The caller needs, at All, the permission that guards each kind of child the project actually holds: `pipelines.delete`, `runs.delete`, `connections.delete`, `environments.edit`, `environments.resources.edit`, `variablegroups.delete`, `securefiles.delete`, `pipelines.folders.delete` and `notifications.edit` **in that project**, and `users.edit` and `templates.edit` globally; otherwise `403 forbidden` names the missing one. In the project, the caller's global roles and their roles there count together ([rbac.md](../rbac.md#project-scoped-vs-global-roles)).

Response `204 No Content`. Audited as `project.delete`, with the name, `force`, the counts of each kind of child, `artifactBytes`, `cacheBytes` and `onlyHereUsers`. Errors: `400 confirm_mismatch`, `403 forbidden`, `404 not_found`, `409 project_in_use`, `409 active_runs`, `409 downstream_active`, `409 run_finishing`.

### GET /api/projects/{id}/delete-preview

Permission: `projects.delete`, global role (since 2026-12-04). What the project holds, for the confirmation dialog:

```json
{"pipelines": 4, "runs": 812, "environments": 2,
 "resources": [{"environment": "production", "agent": "web-01", "name": "web-01"}],
 "connections": 1, "variableGroups": 2, "secureFiles": 0, "folders": 3, "channels": 1,
 "artifactBytes": 10485760, "cacheBytes": 2097152,
 "roleUsers": 5, "onlyHereUsers": ["c.tan"], "libraries": 1, "syncConnections": ["shared-templates"],
 "ssoMappings": 1, "activeRuns": 0, "downstreamActive": 0, "finishing": 0}
```

`resources` are the environment resources of the project's environments, the mirror of a pool preview's: the agents that lose a deployment target. A pool resource has `agent` `""`, and the pool's name as `pool` and as `name`. `onlyHereUsers` are the users of `roleUsers` who hold no role anywhere else, so the delete leaves them with no access at all. `libraries` counts the template libraries applied to the project and `syncConnections` names the libraries whose git sync reads one of its connections. `ssoMappings` counts the `groupRoles` entries of all providers that name the project. `activeRuns`, `downstreamActive` and `finishing` are the three blockers; the run count and the byte totals are the same figures the retention screen shows.

## Pipelines

A pipeline belongs to a project and builds one repository of a git connection of that project. The routes are judged in project `{p}`. A pipeline is the caller's own when they created it; at `pipelines.view` Own, other pipelines do not exist for the caller (`404 not_found`).

### GET /api/projects/{p}/pipelines

Permission: `pipelines.view`. Paginated, in id order. At Own, only the pipelines the caller created are listed.

```json
{
  "items": [
    {"id": 12, "name": "dotnet-iis-app", "connection": "app-repos",
     "repo": "platform/dotnet-iis-app", "defaultBranch": "main", "yamlPath": "pipeline.yml",
     "statusName": "dotnet-iis-app", "rulesError": null, "createdAt": "2026-10-20T08:40:02Z",
     "lastRun": {"id": 1234, "project": "platform", "pipelineId": 12, "number": 3, "buildNumber": "20261020.3",
                 "name": "20261020.3 Fix login redirect", "status": "completed", "result": "Succeeded",
                 "reason": "Manual", "sourceBranch": "refs/heads/main", "sourceSha": "9f1c2e7…",
                 "isRedeploy": false, "redeployOfRunId": null, "requestedBy": "Dev Tan",
                 "createdAt": "2026-10-20T08:30:00Z", "cancelRequested": false,
                 "sourceMessage": "Fix login redirect",
                 "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:36:40Z"},
     "folder": "web/iis", "enabled": true, "favourite": true}
  ],
  "nextCursor": null
}
```

`favourite` (since M14e) is `true` when the caller starred the pipeline ([below](#put-and-delete-apiprojectsppipelinesidfavourite)). `?favourite=true` lists only the pipelines the caller starred, in id order, and pages like the plain list. Any other value of `favourite` returns the plain list.

`folder` is the pipeline's folder path, names separated by `/`, or `""` for the root (since M14b). The web UI builds the folder tree from the pipelines' folders and the folder records ([GET /api/projects/{p}/folders](#get-apiprojectspfolders)); a folder exists while a record or a pipeline uses it. Create and move store each segment in the spelling the project already uses for that path without case: the folder records first, then the pipelines' folders (ADR 0025).

`rulesError` says why the last read of the pipeline file on the default branch failed, or what it left out: an invalid cron, or a repository trigger the server cannot use. The pipeline then keeps its previous schedules and resource triggers ([../git-hosts.md](../git-hosts.md#rules-from-the-default-branch)). It is `null` when the last read succeeded. Pipeline-settings variables are not returned.

`enabled` is `false` while the pipeline is disabled ([POST …/disable](#post-apiprojectsppipelinesiddisable)).

`lastRun` is the pipeline's newest run on any branch that the caller sees under `runs.view`, as an item of [`GET /api/runs`](#get-apiruns) without `stages`, or `null` when there is none.

#### Failing pipelines

`?failing=true` returns only the pipelines that fail on their default branch, newest failure first, on one page: `nextCursor` is always `null`, and `limit` and `cursor` are ignored. Any other value of `failing` returns the plain list. This is the Dashboard's Failing pipelines panel ([../web-ui.md](../web-ui.md#failing-pipelines)).

A run counts toward the rule when it is completed, built the default branch (a short `defaultBranch` counts in its full `refs/heads/` form), is not a redeploy, did not end `Canceled`, and was not stopped by a check: a run that ended `Failed` with a plan and no job instance `Failed` was stopped by an environment check, and does not count. A pipeline fails when its newest counted run failed. `SucceededWithIssues` passes.

```json
{
  "items": [
    {"id": 14, "name": "orders-api", "connection": "app-repos", "repo": "platform/orders-api",
     "defaultBranch": "main", "yamlPath": "pipeline.yml", "statusName": "orders-api", "rulesError": null,
     "createdAt": "2026-10-20T08:40:02Z",
     "lastRun": {"id": 1260, "…": "…", "sourceBranch": "refs/heads/dev", "result": "Succeeded"}, "folder": "", "enabled": true,
     "failedRun": {"id": 1251, "…": "…", "buildNumber": "20261021.4", "result": "Failed"},
     "firstError": {"stage": "Deploy_dev", "job": "SetUp", "step": "Run script", "message": "exit code 1"},
     "failureStreak": 2,
     "failingSince": "2026-10-21T10:12:40Z"}
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `lastRun` | As in the plain list. It may be a run of another branch, so the row opens `failedRun` |
| `failedRun` | The newest counted run, which failed. A run item |
| `firstError` | The first `error` issue of `failedRun` in plan order: stages in plan order, job instances in creation order, and within an instance each dispatch's step issues by `seq`, then the dispatch's own issues, then the instance's own. `job` and `step` are `""` when no step reported it; `stage` is `""` too for a run that did not compile, whose first `error` diagnostic it gives. `null` when the run has none |
| `failureStreak` | How many counted runs in a row failed, back to the newest counted run that did not |
| `failingSince` | The `finishedAt` of the oldest run in that streak |

Each failing pipeline costs a few more queries (TD-91).

### POST /api/projects/{p}/pipelines

Permission: `pipelines.create`. The caller becomes the pipeline's creator, so it is theirs at Own.

```json
{
  "name": "dotnet-iis-app",
  "connection": "app-repos",
  "repo": "platform/dotnet-iis-app",
  "defaultBranch": "main",
  "yamlPath": "pipeline.yml",
  "statusName": "dotnet-iis-app",
  "folder": "web/iis",
  "settings": {"variables": {"appTier": "web"}}
}
```

| Field | Rule |
|---|---|
| `name` | 1 to 100 characters, unique in the project in any letter case |
| `connection` | Name of a `github`, `gitlab`, `ms-git-repos` or `generic-git` connection of the project that the caller sees under `connections.view` |
| `folder` | Optional; `""` (the root) when absent. Up to 8 names separated by `/`, each following the project name rule (1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit), at most 255 characters in all. A segment that matches a stored folder without regard to case is stored in that folder's spelling |
| `repo` | Repository path under the connection URL ([../git-hosts.md](../git-hosts.md#1-capabilities-by-connection-kind)); `project/repo` on `ms-git-repos` |
| `defaultBranch` | Required. `main` or `refs/heads/main`; stored and returned short |
| `yamlPath` | Required. Path of the pipeline file in the repository: a clean path to a `.yml` or `.yaml` file, at most 255 characters |
| `statusName` | Optional, 1 to 100 characters. It defaults to `name` |
| `settings.variables` | Optional. Pipeline-settings variables, name to value ([../variables.md](../variables.md#queue-time-and-pipeline-settings-variables)) |

The server posts run statuses to the git host as `minzo/<statusName>` ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). `statusName` is unique among the pipelines that build the same host repository through a `github`, `gitlab` or `ms-git-repos` connection, compared in any letter case; a collision returns `409 conflict`. A later pipeline rename does not change it.

Before it answers, the server checks the repository and the default branch with `git ls-remote`. It does not read the pipeline file. It stores the pipeline, queues a refresh that reads the file's schedules and resource triggers from the default branch, and adds the repository to the poll set when its connection polls. A missing or broken pipeline file therefore still answers `201`; the problem shows in `rulesError` once the refresh has run. Audited as `pipeline.create`, with the folder and the names of the pipeline-settings variables but not their values.

Response `201 Created`: the pipeline object, as in the list. Errors:

- `400 bad_request`: a `folder` that breaks its rule, a `name` or `statusName` of the wrong length, a `yamlPath` that is missing, not a clean path (`/ci.yml`, `./ci.yml`, `../ci.yml`) or not a `.yml` or `.yaml` file, an invalid `defaultBranch`, or an invalid `repo` path.
- `404 not_found`: the project has no such connection, or the caller cannot see it under `connections.view` (at Own, a connection they did not create). Before M14b this was `422`.
- `409 conflict`: the name exists in the project, or another pipeline on the same host repository uses the `statusName`.
- `422 unprocessable`: the connection is not a git kind, the repository cannot be read (unreachable host, wrong token, unknown repository), or it has no such branch.

### PATCH /api/projects/{p}/pipelines/{id}

Permission: `pipelines.move`. Moves the pipeline to another folder. The name, YAML path and default branch change through [PATCH …/settings](#patch-apiprojectsppipelinesidsettings).

```json
{"folder": "web/legacy"}
```

`folder` follows the create rule; `""` or an absent `folder` moves the pipeline to the root. Response `200 OK` with the pipeline, as in the list without `lastRun`. Audited as `pipeline.update`, with the project, the name, and the `old` and `new` folder paths.

Errors: `400 bad_request` (a folder that breaks the rule), `403 forbidden` (no `pipelines.move`), `403 own_scope` (`pipelines.move` at Own on a pipeline the caller did not create), `404 not_found` (no such pipeline in project `{p}`, or one the caller cannot see).

### PATCH /api/projects/{p}/pipelines/{id}/settings

Permission: `pipelines.edit`. Renames the pipeline and changes its YAML path and default branch. An omitted field keeps its value.

```json
{"name": "orders-api", "yamlPath": "ci/build.yml", "defaultBranch": "main"}
```

`name` is 1 to 100 characters and unique in the project, ignoring case (`409 conflict`). `yamlPath` is a clean path inside the repository, at most 255 characters. `defaultBranch` is a branch name, with or without `refs/heads/`. `statusName`, the check name on the git host, does not change. A new `yamlPath` or `defaultBranch` queues a rules refresh, as a create does, so triggers, schedules and the poll set follow the file there; a branch the host lacks shows as the pipeline's `rulesError`. Response `200 OK` with the pipeline, as in the list without `lastRun`. Audited as `pipeline.update`, with the project and the `old` and `new` name, path and branch.

Errors: `400 bad_request` (a field that breaks its rule), `403 forbidden` (no `pipelines.edit`), `403 own_scope` (`pipelines.edit` at Own on a pipeline the caller did not create), `404 not_found` (no such pipeline in project `{p}`, or one the caller cannot see), `409 conflict` (the name is taken).

### DELETE /api/projects/{p}/pipelines/{id}

**Approval:** when this kind of delete needs approval, the answer is `202` with an [approval request](#approval-requests) and nothing is deleted yet.

Permission: `pipelines.delete`. Without `?force=true`, deletes a pipeline that has no runs, with its rules, schedules, counters, cache entries and trigger events; the cache entries' objects are queued for deletion. A pipeline with runs is `409 conflict`, and the message gives the number of runs and says that `force=true` deletes them too.

With `?force=true` (since 2026-10-30), which also needs `runs.delete` at All in the project because other people's runs go too (`403 forbidden` otherwise; at Own it is not enough), the pipeline goes with all its runs and everything that hangs off them, in one transaction: stages, jobs, dispatches with their logs, timelines, variables and test results, approvals, environment locks, pins, counters, artifacts and trigger events. Each object of its artifacts and cache entries is queued in the deletion schedule, due now, so the retention sweep deletes it ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#retention)). The body must confirm the pipeline's name, exactly and with the same case:

```json
{"confirm": "orders-api"}
```

What else this removes: the environments that runs of the pipeline deployed to lose those deployments from their history (their current deployment from this pipeline is then none), and a run of another pipeline that pinned one of its runs through `resources.pipelines` keeps its row, but a [rerun](#post-apirunsidstagesnamererun) of a stage that downloads the deleted run's artifacts fails. [GET …/delete-preview](#get-apiprojectsppipelinesiddelete-preview) counts all of it first.

Response `204 No Content`. Audited as `pipeline.delete`, with the project, the name, the repository and the YAML path, and with `force: true` the counts `runs`, `artifacts`, `artifactBytes` and `retainedRuns`.

Errors: `400 confirm_mismatch` (`confirm` is not the name), `403 forbidden` (no `pipelines.delete`), `403 own_scope` (`pipelines.delete` at Own on a pipeline the caller did not create), `404 not_found` (no such pipeline in project `{p}`, or one the caller cannot see), `409 conflict` (the pipeline has runs, without `force`), `409 active_runs` (with `force`, while a run of the pipeline is queued, running or waiting for an approval, a manual stage or a check: cancel it or wait until it finishes), `409 downstream_active` (with `force`, while a run of another pipeline that pinned one of its runs is unfinished or a redeploy source, so it still reads the artifacts: wait, or delete its redeploy runs first), `409 run_finishing` (with `force`, while a run's `run_finished` event is not handled yet, so the downstream runs it starts are not lost: try again in a moment). A force delete locks every run of the pipeline first, so a rerun or a pin of one waits for it.

### GET /api/projects/{p}/pipelines/{id}/delete-preview

Permission: `pipelines.delete` (since 2026-10-30). What a force delete would destroy, for the confirmation dialog:

```json
{"runs": 42, "activeRuns": 0, "downstreamActive": 0, "finishing": 0, "artifacts": 31, "artifactBytes": 912680448, "retainedRuns": 2,
 "deployments": [{"environment": "production", "runs": 12}, {"environment": "staging", "runs": 30}],
 "downstreamPipelines": [{"project": "platform", "name": "smoke-tests", "runs": 4}]}
```

| Field | Meaning |
|---|---|
| `runs`, `activeRuns` | All its runs, and those not finished, which block the delete |
| `downstreamActive`, `finishing` | Runs of other pipelines that pinned one of its runs and are unfinished or redeploy sources, and its runs whose `run_finished` event is not handled yet; both block the delete |
| `artifacts`, `artifactBytes` | Its artifacts whose objects are still stored, and their size |
| `retainedRuns` | Its runs that hold a pin |
| `deployments` | Each environment its runs deployed to, with how many of its runs did |
| `downstreamPipelines` | Each other pipeline whose runs pinned one of its runs as a pipeline resource, with how many runs did |

Errors as for the delete: `403`, `404`.

### POST /api/projects/{p}/pipelines/{id}/disable

Permission: `pipelines.edit`; at Own, only on a pipeline the caller created (since 2026-10-30). Disables the pipeline; [POST …/resume](#post-apiprojectsppipelinesidresume) enables it again. Request body: none. Response `200 OK` with the pipeline, as in the list without `lastRun`. Both are idempotent: a call that changes nothing still answers `200` and writes no audit row. Audited as `pipeline.disable` and `pipeline.resume`, with the project and the name.

While a pipeline is disabled it starts no run. Every trigger is ignored: a push, a pull request, a schedule, a repository resource trigger and a pipeline-completion trigger; the trigger queue handles the event without an error and without a retry. A queue ([POST …/runs](#post-apiprojectsppipelinesidruns), the wizard's Save and run included) answers `409 pipeline_disabled`, `pipeline orders-api is disabled; resume it to queue runs`. Runs already queued or running continue; a rerun of an existing run's stages and jobs, and the approvals of existing runs, still work. Resume does not replay the triggers it missed: a schedule fires at its next time and a push builds when the next one comes. A pull request pushed while the pipeline is disabled gets no run and no status, so a required check for it stays pending until the pipeline is resumed and a new push arrives.

Errors: `403 forbidden` (no `pipelines.edit`), `403 own_scope`, `404 not_found`.

### POST /api/projects/{p}/pipelines/{id}/resume

Permission: `pipelines.edit`, with the Own rule of disable (since 2026-10-30). Enables a disabled pipeline again. Request body: none. Response `200 OK` with the pipeline; idempotent, audited as `pipeline.resume` only when it changes something. Triggers missed while it was disabled are not replayed. Errors as for disable.

### GET /api/projects/{p}/pipelines/{id}/yaml

Permission: `pipelines.view`. Fetches the pipeline's repository from the host and returns its YAML file at the head of `?branch=` (the default branch when absent, with or without `refs/heads/`).

```json
{"branch": "main", "commit": "3f2a…", "path": "ci/build.yml", "exists": true, "yaml": "trigger:\n  - main\n…"}
```

`commit` is the branch head the file was read at; an edit sends it back. `draft` is the caller's own [draft](#put-and-delete-apiprojectsppipelinesiddraft), absent when they have none: `{"branch", "commit", "yaml", "savedAt", "changed"}`, where `changed` is `true` when the file at the head of `?branch=` is not the one the draft started from. A branch without the file is `exists: false` with `yaml` empty, so the editor can create it. Errors: `400 bad_request` (a branch name that breaks the rule), `404 not_found` (no such pipeline, or no such branch on the host), `422 unprocessable` (the path is not a file, or it is over the YAML size limit), `502 host_unreachable` (the fetch failed).

### PUT /api/projects/{p}/pipelines/{id}/yaml

Permission: `pipelines.edit`. Commits the pipeline's YAML file to a branch of its repository and pushes the commit with the connection's token.

```json
{"branch": "main", "commit": "3f2a…", "yaml": "trigger:\n  - main\n…", "message": "Run the tests on Linux"}
```

`commit` is the full SHA the editor read the file at; the new commit's parent is that commit and the push is a fast-forward, so a branch that has new commits since is `409 conflict` and nothing on the host changes. `branch` defaults to the default branch. `message` defaults to "Update `<yamlPath>`", at most 2,000 bytes. `yaml` is at most 20 MiB, the YAML size limit of a run; it is not compiled first. The commit's author and committer are the caller: their display name, else their username, and their email, else `<username>@ci.invalid`. The host's branch policies apply: a protected branch or a token without write access refuses the push, which is `502 bad_gateway` with the host's reason (TD-144). The push fires the host's webhook like any push, so the triggers it matches start runs; a commit to the default branch also queues a rules refresh. Response `200 OK` with `{"branch": "main", "commit": "<new SHA>"}`; the caller's draft of the pipeline is removed. Audited as `pipeline.yaml.commit`, with the project, the name, the repository, the branch, the path and the commit.

Errors: `400 bad_request` (a field that breaks its rule, or a `yaml` equal to the file at `commit`), `403 forbidden` (no `pipelines.edit`), `403 own_scope` (`pipelines.edit` at Own on a pipeline the caller did not create), `404 not_found`, `409 conflict` (the branch moved), `502 bad_gateway` (the host refused the push or could not be reached).

### Template libraries

The template libraries (ADR 0027; the rules are in [../templates.md](../templates.md)). A library holds `.yml` and `.yaml` files with a linear history of versions; a pipeline reads them through a repository resource of `type: library`. Libraries are global, like pools (ADR 0031): each applies to every project (`allProjects`) or to the projects in `projects`, and a pipeline reads only a library that applies to its project. The `templates.*` permissions are judged on the global role. A library is the caller's own when they created it.

### GET /api/templates

Permission: `templates.view`. The libraries the caller can see, by name, in `items` (not paged).

```json
{"items": [{"id": 4, "name": "ci-templates", "description": "Shared steps", "allProjects": false, "projects": ["api", "web"],
  "createdAt": "2026-10-28T09:00:00Z", "head": 3, "headId": "9b1c…", "headAt": "2026-10-28T10:12:00Z",
  "sync": {"project": "web", "connection": "templates-repo", "repo": "platform/ci-templates", "branch": "main", "folder": "ci", "syncedAt": "2026-10-28T10:13:00Z", "commit": "41aa…"}}],
 "nextCursor": null}
```

`projects` lists the projects the library applies to by name, `[]` when `allProjects` is `true`. `head` is the newest version number, `0` before the first save, and `headId` its id. `sync` is the repository of the last push or pull and the project of its connection, `null` when there was none.

### POST /api/templates

Permission: `templates.create`. Body `{"name": "ci-templates", "description": "Shared steps", "allProjects": false, "projects": ["web", "api"]}`. `name` is 1 to 100 letters, digits, `.`, `_` or `-`, starting with a letter or digit, unique across the server without regard to case; `description` is optional, at most 1,000 bytes. `allProjects` defaults to `false`; `projects` names existing projects in any case (stored as spelled), and is ignored when `allProjects` is `true`. A library that applies to no project is allowed. Each project in `projects` also needs `pipelines.edit` in that project, and `allProjects: true` needs `templates.create` and `pipelines.edit` both at All on the global roles, because a library changes what the pipelines of the projects it applies to may run. Response `201 Created` with the library, `head: 0`. Audited as `template.create` with the name and where it applies. Errors: `400 bad_request` (a field that breaks its rule, or a project that does not exist), `403 forbidden` (also `pipelines.edit` missing as above, with `perm` `pipelines.edit`), `409 conflict` (the name is taken).

### GET /api/templates/{id}

Permission: `templates.view`. The library as in the list, plus `tags: [{"name": "v1.0.0", "version": 2, "id": "…"}]` by name (left out when there are none) and the caller's own [`draft`](#put-and-delete-apitemplatesiddraft), absent when they have none: `{"base", "changes", "savedAt", "changed"}`, where `changed` lists the draft's files that somebody else changed since `base`. Errors: `404 not_found`.

### PATCH /api/templates/{id}

Permission: `templates.edit`. Body `{"description": "…", "allProjects": false, "projects": ["web"]}`; a field left out keeps its value. Adding a project needs `pipelines.edit` in it, and turning `allProjects` on needs `templates.edit` and `pipelines.edit` both at All on the global roles; taking projects away, or turning `allProjects` off, needs nothing more. Changing where a library applies makes the pipelines of a project it no longer applies to fail to compile on their next run. Response `200 OK` with the library as `GET` returns it. Audited as `template.update` with the changed fields; a body that changes nothing is not audited. Errors: as for `POST`, and `404 not_found`.

### DELETE /api/templates/{id}

**Approval:** when this kind of delete needs approval, the answer is `202` with an [approval request](#approval-requests) and nothing is deleted yet.

Permission: `templates.delete`. Deletes the library with every version and tag. Pipelines that use it fail to compile from then on, with a diagnostic that names the missing library; a rerun reuses its run's stored Plan and is not affected. Response `204 No Content`. Audited as `template.delete`.

### GET /api/templates/{id}/versions

Permission: `templates.view`. The history, newest first, 50 at a time; `?before=<number>` continues below that version. Each item is `{"number", "id", "parent", "message", "author", "createdAt"}` without files.

### GET /api/templates/{id}/versions/{version}

Permission: `templates.view`. One version with its files, `{"files": {"steps/build.yml": "…"}}` added to the history fields. `{version}` is a number, a version id or `head`. Errors: `404 not_found`.

### POST /api/templates/{id}/versions

Permission: `templates.edit`. Adds a version on top of the head. Either changes:

```json
{"base": "9b1c…", "changes": {"steps/build.yml": "steps:\n  - script: make\n", "old.yml": null}, "message": "Build with make"}
```

or a restore, `{"base": "9b1c…", "restore": 1}`, which makes the files of version 1 the new head. `base` is the id of the head the change started from, `""` for a library without versions; another head is `409 conflict` and nothing changes. A `null` content deletes the path. `message` defaults to "Update `<paths>`" or "Restore version `<n>`", at most 2,000 bytes. A path is relative, of letters, digits, `.`, `_` and `-` segments, ending in `.yml` or `.yaml`, at most 256 bytes; a version holds at most 200 files of at most 256 KB each and 4 MB in all. A folder exists only through the paths of its files. The version id is SHA-256 over the parent id and the files, cut to 40 hex digits. Response `201 Created` with the new version without files; saving `changes` removes the caller's draft of the library, a restore keeps it. Audited as `template.version.create` with the paths or the restored number.

Errors: `400 bad_request` (neither or both of `changes` and `restore`, a bad `base`, files equal to the head, or a path that is both a file and the folder of another path, such as `a.yml` and `a.yml/b.yml`, which git cannot hold), `404 not_found` (a restore of a version that does not exist), `409 conflict` (the head moved), `422 unprocessable` (a path or size limit).

### PUT and DELETE /api/templates/{id}/draft

Permission: `templates.edit`. `PUT /api/templates/{id}/draft` keeps the caller's pending changes in the server without making a version. Body `{"base": "9b1c…", "changes": {"steps/build.yml": "…", "old.yml": null}}`, both as for [a new version](#post-apitemplatesidversions) and with its path and size rules. A caller has one draft per library, so a second `PUT` replaces the first. Response `200 OK` with `{"savedAt": "2026-12-15T04:34:11Z"}`. `DELETE /api/templates/{id}/draft` removes it and answers `204 No Content`, also when there is none. Nobody but the caller reads a draft, so neither is audited. Errors: `400 bad_request` (no `changes`, or a bad `base`), `404 not_found`, `422 unprocessable` (a path or size limit).

### PUT /api/templates/{id}/tags/{tag}

Permission: `templates.edit`. Body `{"version": 2}`. Points the tag at that version, moving it when it exists. `{tag}` follows the library name rule, is a valid git tag name and is not `main`, `latest` or a version id. Response `200 OK` with `{"name", "version", "id"}`. Audited as `template.tag.set`. Errors: `400 bad_request`, `404 not_found` (no such version).

### DELETE /api/templates/{id}/tags/{tag}

Permission: `templates.edit`. Deletes the tag. Pipelines that pin it fail to compile from then on. Response `204 No Content`. Audited as `template.tag.delete`. Errors: `404 not_found` (no such tag).

### POST /api/templates/{id}/push

Permission: `templates.edit`, plus `connections.view` on the connection and `pipelines.edit`, both judged in the connection's project. Body:

```json
{"project": "web", "connection": "templates-repo", "repo": "platform/ci-templates", "branch": "main", "folder": "ci", "message": "Release v1"}
```

A library has no project, so `project` names the project of the git connection, in any case. Commits the head version into `folder` (default the repository root) of `branch` as one commit by the caller, with the connection's token, as [PUT /api/projects/{p}/pipelines/{id}/yaml](#put-apiprojectsppipelinesidyaml) does: each library file is written under the folder, and every other `.yml` or `.yaml` file under the folder is deleted; other files stay. A push to the repository root deletes nothing, because its YAML files are not the library's alone. The push is a fast-forward. `message` defaults to "Templates `<name>` version `<n>`: `<message>`". The connection, repository, branch and folder are stored on the library. Response `200 OK` with `{"commit": "<SHA>", "version": 3, "unchanged": false}`; a folder that already holds the files is `unchanged: true` with the branch head and no new commit. Audited as `template.push`.

Errors: `400 bad_request` (a field that breaks its rule, no `project`, a connection that is not a git connection, or a library without versions), `403 forbidden` (no `pipelines.edit` in the connection's project), `404 not_found` (no such connection in the project, one the caller cannot view, or no such branch on the host), `409 conflict` (the branch moved during the push), `502 host_unreachable` (the branch could not be fetched), `502 bad_gateway` (the host refused the push).

### POST /api/templates/{id}/pull

Permission: `templates.edit`, plus `connections.view` on the connection and `pipelines.edit`, both judged in the connection's project. Body as for push; `message` defaults to "Pull from `<repo>@<branch> <sha8>`". Reads every `.yml` and `.yaml` file under `folder` at the head of `branch`, by its path relative to the folder, and adds them as a version on top of the head when they differ from it. Response `200 OK` with `{"commit": "<SHA>", "version": 4, "unchanged": false}`; `unchanged: true` names the head. Audited as `template.pull` when a version is added.

Errors: as for push, plus `422 unprocessable` (no `.yml` or `.yaml` file under the folder, more than 200 of them, or a file over a limit).

### POST /api/templates/{id}/folders

Permission and checks as for pull. Body as for pull; `folder` is ignored. Lists the folders at the head of `branch` that hold `.yml` or `.yaml` files at any depth, for the Sync dialog's folder picker. Each parent folder of a YAML file is listed, sorted by path, with `files`, the number of YAML files a pull of that folder would read; `""` is the repository root, listed whenever the branch holds a YAML file, and counts every one of them. A folder name that a pull would refuse is left out. Only the first 500 YAML files of the branch are counted, and `truncated` says there were more. Response `200 OK`:

```json
{"folders": [{"path": "", "files": 3}, {"path": "ci", "files": 2}, {"path": "ci/steps", "files": 1}], "truncated": false}
```

A branch with no YAML files is `{"folders": [], "truncated": false}`. Errors: as for pull, with `404 not_found` for a branch that does not exist. Not audited.

### POST /api/templates/{id}/branches

Permission: `templates.edit`, plus `connections.view` on the connection, judged in the connection's project. Body `{"project": "web", "connection": "templates-repo", "repo": "platform/ci-templates"}`, as for pull without `branch` or `folder`. Lists the repository's branches with `git ls-remote`, for the Sync dialog's branch picker, so the user never types a branch name. Response `200 OK`:

```json
{"defaultBranch": "main", "branches": ["main", "release/1.0"], "truncated": false}
```

`truncated` is `true` when more branches exist than were returned. Errors: `400 bad_request` (no `project`, no `connection` or `repo`, or a connection that is not a git connection), `404 not_found` (no such connection in the project, or one the caller cannot view), `422 unprocessable` (the repository could not be read), `429 rate_limited` (the limit of [the wizard's checks](#post-apiprojectsppipeline-checks), which it shares), `502 bad_gateway` (this server reads no git repository). Not audited.

### GET /api/projects/{p}/templates

Permission: `pipelines.view` in `{p}`, with no Own rule. The libraries that apply to `{p}`, by name, for pickers: `{"items": [{"name": "ci-templates", "description": "Shared steps", "head": 3, "headId": "9b1c…"}], "nextCursor": null}`. It shows no files, sync settings or applicability; read those with `GET /api/templates/{id}`.

### PUT and DELETE /api/projects/{p}/pipelines/{id}/favourite

Permission: `pipelines.view` in `{p}` (since M14e). `PUT /api/projects/{p}/pipelines/{id}/favourite` stars the pipeline for the caller, and `DELETE /api/projects/{p}/pipelines/{id}/favourite` removes the star. Request body: none. Both answer `204 No Content` and both are idempotent: starring twice, or removing a star that is not there, changes nothing.

A star is a personal preference, not a shared object: it has no Own rule and writes no audit row. The only rule is that the caller sees the pipeline; one they cannot see is `404 not_found`, as elsewhere. A user stars at most 200 pipelines; a `PUT` beyond that is `409 too_many_favourites`, and a pipeline already starred is still `204`. The star belongs to the user and the pipeline, so it follows the pipeline into any folder.

### PUT and DELETE /api/projects/{p}/pipelines/{id}/draft

Permission: `pipelines.edit` in `{p}`. `PUT /api/projects/{p}/pipelines/{id}/draft` keeps the caller's edits of the pipeline's YAML file in the server without committing them. Body `{"branch": "main", "commit": "3f2a…", "yaml": "…"}`: `commit` is the SHA the edits started from and `branch` defaults to the default branch. A caller has one draft per pipeline, so a second `PUT` replaces the first. Response `200 OK` with `{"savedAt": "2026-12-15T04:34:11Z"}`. `DELETE /api/projects/{p}/pipelines/{id}/draft` removes it and answers `204 No Content`, also when there is none. Nobody but the caller reads a draft, so neither is audited; [`GET .../yaml`](#get-apiprojectsppipelinesidyaml) returns it and a commit by the caller removes it. Errors: `400 bad_request` (a field that breaks its rule, or text with a NUL byte), `403 own_scope`, `404 not_found`.

### GET /api/projects/{p}/folders

Permission: `pipelines.view`. The folder records of the project, so an empty folder survives a reload (since M14d). A folder that only a pipeline uses has no record and is not listed. At Own the caller sees only the records they created. Paged like the pipelines list (`?limit=`, `?cursor=`), in creation order.

```json
{"items": [{"id": 3, "path": "Web/Frontend", "createdAt": "2026-10-24T08:00:00Z"}], "nextCursor": null}
```

### POST /api/projects/{p}/folders

Permission: `pipelines.folders.create`. Stores a folder record.

```json
{"path": "web/frontend/api"}
```

`path` follows the pipeline `folder` rule and cannot be empty. Each segment is stored in the first spelling the project uses for that path without case, so `web/frontend/api` becomes `Web/Frontend/api` when `Web/Frontend` exists. Response `201 Created` with the record as the list shows it, `path` in the stored spelling. Audited as `folder.create` (project and path).

Errors: `400 bad_request` (a path that breaks the rule, or the project already holds 1,000 records), `403 forbidden` (no `pipelines.folders.create`), `404 not_found` (no such project, or the caller holds no `pipelines.view` in it, so a create can neither write a folder nor probe paths through the `409` text), `409 conflict` (the path exists in any case; names ignore case).

### PATCH /api/projects/{p}/folders?path=

Permission: `pipelines.move`, and at **All** scope — renaming moves the folders of pipelines the caller may not own, so an Own-scoped grant is refused, as the force delete of a pipeline needs `runs.delete` at All. `path` is a query parameter because it holds `/`; the case typed does not matter. Renames the last segment of the folder to the body's `name`, so the new path is the folder's parent plus `name`: a rename, never a move into another folder, which rules out moving a folder into its own subtree.

```json
{"name": "Platform"}
```

`name` is one segment, following the pipeline `folder` segment rule (1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-` starting with a letter or digit). The rename cascades in one transaction, under the project row's lock, to the folder's own record, the descendant records, and the `folder` of every pipeline at or below the path (matched without case). It works on a folder that only pipelines use, with no record. A rename that only respells the path in another case is allowed. Response `200 OK` with `{"path": "<new path>"}` in the stored spelling. Audited as `folder.rename` (project, from and to).

Errors: `400 bad_request` (no `path`, no `name`, a `name` that breaks the rule, or the new path breaks the folder rule), `403 forbidden` (no `pipelines.move`), `403 own_scope` (`pipelines.move` is held only at Own), `404 not_found` (no record, pipeline or descendant at `path`, or the caller holds no `pipelines.view` in the project), `409 conflict` (a record or pipeline already sits at or below the new path; names ignore case).

### DELETE /api/projects/{p}/folders?path=

Permission: `pipelines.folders.delete`. Deletes the record at `path`, which is a query parameter because it holds `/`; the case typed does not matter. Only an empty folder is deleted: no pipeline in or below it, and no other record below it. Response `204 No Content`. Audited as `folder.delete` (project and path). A folder is renamed with [PATCH](#patch-apiprojectspfolderspath) but not moved into another folder, and one that holds pipelines cannot be deleted (TD-113).

Errors: `400 bad_request` (no `path`), `403 forbidden` (no `pipelines.folders.delete`), `403 own_scope` (`pipelines.view` is All and `pipelines.folders.delete` is Own, and the record is another user's: the caller sees it but may not delete it), `404 not_found` (no record at `path`, such as a folder only a pipeline uses, or `pipelines.view` is Own and the record is another user's), `409 folder_not_empty` (a pipeline or a child record is below the path).

### GET /api/projects/{p}/pipelines/{id}/stages

Permission: `runs.view`; the pipeline must also be visible under `pipelines.view`. The pipeline page's Stages tab (since M14b). One page, `nextCursor` always `null`.

```json
{
  "items": [
    {"name": "Build", "run": {"id": 1234, "…": "…", "buildNumber": "20261020.3"}, "status": "completed",
     "result": "Succeeded", "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:31:40Z"},
    {"name": "Deploy_production", "run": {"id": 1230, "…": "…"}, "status": "waiting",
     "result": null, "startedAt": null, "finishedAt": null},
    {"name": "Cleanup", "run": null, "status": null, "result": null, "startedAt": null, "finishedAt": null}
  ],
  "nextCursor": null
}
```

The server takes the pipeline's latest 50 runs that the caller sees under `runs.view`. For each stage name one of them ran, the item has the stage in the newest of those runs: `run` (a run item, as in [`GET /api/runs`](#get-apiruns) without `stages`), and the stage's `status`, `result`, `startedAt` and `finishedAt`. Those items come first, in stage order. A stage still `pending` has not run. Then come the stage names that the pipeline's visible runs had but none of the 50 ran, in name order, with every other field `null` (TD-97).

### GET /api/projects/{p}/pipelines/{id}/branches

Permission: `runs.view`; the pipeline must also be visible under `pipelines.view`. The newest run of each branch of the pipeline, among the runs the caller sees, newest first (since M14b). Each item is a run item, as in [`GET /api/runs`](#get-apiruns) without `stages`. One page, `nextCursor` always `null`.

```json
{"items": [{"id": 1234, "…": "…", "sourceBranch": "refs/heads/main"}, {"id": 1229, "…": "…", "sourceBranch": "refs/pull/41/head"}], "nextCursor": null}
```

The history routes answer `404 not_found` for a pipeline that is not in project `{p}` or that the caller cannot see.

### POST /api/projects/{p}/pipelines/{id}/runs

Permission: `runs.queue`; at Own, only on a pipeline the caller created (else `403 own_scope`). Queues a manual run (`Build.Reason=Manual`). The server fetches the branch, compiles the pipeline at its head with every repository resource pinned to a SHA, and stores the run before it answers.

```json
{
  "branch": "refs/heads/main",
  "parameters": {"maxParallel": "25%"},
  "variables": {"verboseLogging": "true"}
}
```

| Field | Rule |
|---|---|
| `branch` | Optional; the pipeline's default branch when absent. `main` or `refs/heads/main`. A tag or a commit SHA is `422` |
| `parameters` | Optional. Values for the root `parameters`. A string is taken as it is; any other JSON value as its JSON text. They are checked against the parameter's type and `values` |
| `variables` | Optional. Queue-time variables, name to string value. A name equal to a predefined variable, such as `Build.SourceBranch`, is dropped. A name the pipeline settings hold, in any letter case, needs `pipelines.edit` on the pipeline, else `403 forbidden` ([../variables.md](../variables.md#queue-time-and-pipeline-settings-variables)). They are stored with the run and never returned |

Response `201 Created`:

```json
{
  "id": 1234,
  "project": "platform",
  "pipelineId": 12,
  "number": 3,
  "buildNumber": "20261020.3",
  "name": "20261020.3 Fix login redirect",
  "status": "queued",
  "result": null,
  "reason": "Manual",
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "isRedeploy": false,
  "redeployOfRunId": null,
  "requestedBy": "Dev Tan",
  "requestedFor": "Dev Tan",
  "attempt": 1,
  "createdAt": "2026-10-20T08:30:00Z",
  "cancelRequested": false,
  "sourceMessage": "Fix login redirect"
}
```

`number` counts the pipeline's runs from 1. `buildNumber` comes from the root `name` and `name` is the display name: the build number and, unless `appendCommitMessageToRunName` is `false`, the first line of the commit message ([../yaml-reference.md](../yaml-reference.md#run-name-format)). `requestedBy` is the queuing user's display name, else their username. Audited as `run.queue`.

Errors: `404 not_found` (no such pipeline in project `{p}`), `409 pipeline_disabled` (the pipeline is [disabled](#post-apiprojectsppipelinesiddisable)), `409 task_deleted` (a plugin task version the pipeline uses was deleted between the compile and the insert of the run; queue it again), `422 unprocessable` (a tag or SHA as `branch`; with `diagnostics`: a compile error, a branch the repository does not have, a missing pipeline file, an unknown parameter or a value not in `values`), `502 bad_gateway` (the fetch from the git host failed: the host is unreachable or refused the connection's token). No run is created on an error.

### GET /api/projects/{p}/pipelines/{id}/parameters

Permission: `runs.queue`, not `runs.view`, because the answer fetches from the git host. At Own, only on a pipeline the caller created. The runtime parameters that the pipeline's root file declares at the head of `?branch=`, for the queue dialog ([../web-ui.md](../web-ui.md#queue-dialog)). The server fetches the repository, resolves the branch as queueing does, and reads the root file's `parameters` at that commit. It does not compile the pipeline, so a required parameter does not fail the answer.

```http
GET /api/projects/platform/pipelines/12/parameters?branch=main
```

```json
{
  "branch": "refs/heads/main",
  "sha": "9f1c2e7…",
  "parameters": [
    {"name": "target", "displayName": "Target host", "type": "string", "default": null, "values": [], "required": true},
    {"name": "workers", "displayName": "workers", "type": "number", "default": "1", "values": ["1", "2"], "required": false},
    {"name": "dryRun", "displayName": "dryRun", "type": "boolean", "default": "true", "values": [], "required": false}
  ]
}
```

| Field | Meaning |
|---|---|
| `branch` | The full ref. `?branch=` takes `main` or `refs/heads/main`; empty or absent means the default branch |
| `sha` | The commit the declarations were read at |
| `parameters` | In declaration order. Always a list |
| `displayName` | The declared `displayName`, else `name` |
| `default` | Converted as the Plan converts values: a scalar as a string, an object or list as JSON. `null` only for a required parameter, one without a `default` |
| `values` | The allowed values, converted the same way. Always a list |

A declared default is not checked against its type here; queueing still checks it.

Errors: `403 forbidden` (no `runs.queue` in `{p}`), `404 not_found` (no such pipeline in project `{p}`), `422 unprocessable`, `502 bad_gateway` (the fetch from the git host failed). A tag, a SHA or a pull request ref as `branch` gets the queue route's `422` with no `diagnostics`. A branch the repository does not have, a missing or unreadable pipeline file, or a bad declaration gets `422` with the message `pipeline parameters could not be read` and the same `diagnostics` that queueing would return.

### GET /api/projects/{p}/pipelines/{id}/ref-branches

Permission: `runs.queue`, like `parameters`, because the answer reads the git host. At Own, only on a pipeline the caller created. The repository's live branches, read by `ls-remote`, for the queue dialog's branch picker ([../web-ui.md](../web-ui.md#queue-dialog)). The call is admitted and timed out like a wizard check, so the picker cannot hammer the host.

```json
{
  "defaultBranch": "main",
  "branches": ["main", "release/1.0", "dev"],
  "truncated": false
}
```

| Field | Meaning |
|---|---|
| `defaultBranch` | The host's default branch when it is in the list, else the first of `main`, `master` and the list; empty only when the repository has no branches |
| `branches` | Branch names (no `refs/heads/` prefix), always a list. Cut to 50, the default branch kept in it |
| `truncated` | `true` when the list was cut |

Errors: `403 forbidden` (no `runs.queue` in `{p}`), `404 not_found` (no such pipeline in project `{p}`), `422 unprocessable` (`cannot read repository …`: the host is unreachable or refused the connection's token), `429 rate_limited` (the limit of [the wizard's checks](#post-apiprojectsppipeline-checks)).

## New pipeline wizard

The New pipeline page ([../web-ui.md](../web-ui.md#21-the-new-pipeline-wizard)) uses the routes below, since M14e (ADR 0026). They read the git host and the server's own files. None of them stores anything, writes an audit row or writes to a repository: the user commits the pipeline file, and the wizard checks the file the host holds. Creating the pipeline is the existing [`POST /api/projects/{p}/pipelines`](#post-apiprojectsppipelines).

### GET /api/pipeline-schema

Permission: a signed-in caller. The pipeline YAML schema the editor's completion and hover use, so completion never offers a key the validator rejects. Static per server build.

```json
{
  "keys": {
    "root": ["name", "trigger", "stages", "jobs", "steps", "…"],
    "stage": ["stage", "displayName", "dependsOn", "jobs", "…"],
    "job": ["job", "displayName", "dependsOn", "steps", "…"],
    "task": ["displayName", "condition", "env", "inputs", "target", "…"]
  },
  "stepKinds": ["script", "bash", "pwsh", "powershell", "publish", "download", "checkout", "task"],
  "rejected": {"pool.vmImage": "there are no hosted agents; use 'pool.name'"},
  "docs": {"dependsOn": "The stages or jobs that must finish before this one starts. …", "root.trigger": "Which branches, paths and tags start the pipeline on a push. …"}
}
```

`keys` maps each context to the keys it accepts, by the names the editor derives from the YAML tree (`root`, `stage`, `job`, `deployment`, `pool`, `container`, each step kind, and so on); a step kind's list already folds in the common step keys and `target`, as a step takes them. `stepKinds` are the kinds a step may be, offered after `- ` in a `steps` list. `rejected` maps `<context>.<key>` to the reason the validator refuses that key, so hover can explain it. `docs` maps a key, or `<context>.<key>` for a key whose meaning depends on where it sits, to a one-line description for hover; the editor looks up `<context>.<key>` first, then the bare key. Only common keys are described; hover falls back to naming the key's context for the rest. The payload changes only when the server is rebuilt.

### GET /api/connection-kinds

Permission: a signed-in caller. The connection kinds with the text the UI shows, so the UI holds no host names. Git kinds come first, in menu order.

```json
{
  "items": [
    {"kind": "github", "label": "…", "description": "…", "details": "…", "git": true, "listsRepositories": true},
    {"kind": "generic-git", "label": "Generic git", "description": "Any git server reachable over https, with a token, a user name and password, or nothing.",
     "details": "…", "git": true, "listsRepositories": false},
    {"kind": "registry", "label": "Container registry", "description": "…", "details": "…", "git": false, "listsRepositories": false}
  ],
  "nextCursor": null
}
```

The list holds `github`, `gitlab`, `ms-git-repos`, `generic-git`, `registry`, `package-feed`, `kubernetes`, `cloud` and `generic`, in that order. `description` is the one line a picker shows under the choice; `details` is the longer note, what the kind connects to and what pipelines use it for, shown by the Connections dialog and the kinds reference page ([web-ui.md](../web-ui.md#connection-kinds-reference)). Both are always set. `git` is `true` for the four git kinds. `listsRepositories` is `true` for `github`, `gitlab` and `ms-git-repos`, the kinds with a repository list API ([GET /api/connections/{id}/repositories](#get-apiconnectionsidrepositories)). `nextCursor` is always `null`.

### GET /api/starters

Permission: a signed-in caller. The starter pipelines of the wizard, in their fixed order. The files are embedded in the server and written for this product's own tasks.

```json
{
  "items": [
    {"id": "go", "title": "Go", "description": "Build and test a Go module, and publish the binary.", "icon": "code", "order": 1}
  ],
  "nextCursor": null
}
```

The ids in order are `go`, `node`, `python`, `container-image`, `multi-stage`, `starter` and `existing`. `icon` is one of `code`, `package`, `braces`, `container`, `layers`, `terminal` and `file`: the name of a generic glyph, never an image. `existing` is not a file: it stands for a pipeline file that is already in the repository.

### GET /api/starters/{id}

Permission: a signed-in caller. One starter with its YAML.

```json
{"id": "starter", "title": "Starter pipeline", "description": "A minimal pipeline: a checkout and two script steps.",
 "icon": "terminal", "order": 6, "content": "stages:\n  - stage: Build\n    …"}
```

`content` is `""` for `existing`. An unknown id is `404 not_found`. The starters name the pool `linux`, which the user renames to a pool of their own before they commit the file. A test compiles every starter, so none can rot.

### GET /api/connections/{id}/repositories

Permission: `pipelines.create` in the connection's project, and the connection must be visible under `connections.view` (at Own, one the caller created); a connection the caller cannot see is `404 not_found`. Lists the repositories the connection's token can see, one page at a time or all at once, so the wizard and the Templates Sync dialog can offer a picker.

| Query | Rule |
|---|---|
| `limit` | Page size. Default 25, at most 50. Not a whole number from 1: `400 bad_request` |
| `cursor` | The `nextCursor` of an earlier page. Anything else: `400 bad_request` |
| `q` | Optional filter, at most 200 characters. A repository is kept when its path or description holds the text in any letter case |
| `all` | `true` answers every repository in one call: `limit` is ignored, `nextCursor` is `null`, and `truncated` is `true` when the token sees more than the first 2000. With `q` or `cursor`: `400 bad_request` |

```json
{
  "items": [
    {"path": "platform/orders-api", "defaultBranch": "main", "description": "Orders service"}
  ],
  "nextCursor": "2",
  "listable": true,
  "truncated": false
}
```

`defaultBranch` is `""` for an empty repository. Repositories whose path is not a valid repository path are left out. Each kind is read through its host's own list call ([../git-hosts.md](../git-hosts.md#11-listing-repositories)). Without `q`, a page holds at most `limit` items. With `q`, the server reads up to 5 host pages of 100 from the cursor and stops once `limit` repositories match, so a page may hold more than `limit` items and `nextCursor` may be set after a short page: keep offering more while it is not `null`. A filter scans at most 500 repositories per call, so a token that sees thousands may not list them all; the typed path in the wizard still works (TD-131). With `all=true` the server reads host pages of 100 until the last one, at most 20 (`ms-git-repos` answers every repository in one call), and the whole call counts once against the limit below; past 2000 repositories `truncated` is `true` (TD-147).

`generic-git` has no list API: it answers `200` with `{"items": [], "nextCursor": null, "listable": false, "truncated": false}`.

| Case | Response |
|---|---|
| The connection is `registry`, `package-feed`, `kubernetes`, `cloud` or `generic` | `422 unprocessable` |
| A bad `limit`, `cursor` or `q` | `400 bad_request` |
| The caller, or the host, rate limits the call | `429 rate_limited`. A user may make 30 list calls a minute; a host answer of `429`, or of `403` that says its limit is used up, is passed on with the time to try again |
| The host does not answer, or refuses the token | `502 host_unreachable` |

### POST /api/projects/{p}/pipeline-checks

Permission: `pipelines.create` in `{p}`; the **Text** shape also takes `pipelines.edit`, for the editor's Validate. Checks what the wizard is about to register. It writes nothing. The body takes one of three shapes; any other mix is `400 bad_request`.

**Text.** `{"yaml": "…"}` compiles the text as a pipeline file and answers `{"ok": true, "diagnostics": []}`. `ok` is `true` when it compiles. Pools, environments and connections are looked up in `{p}` as a run would. Without a connection the compile has no repository, so a repository resource or a template from another repository shows a diagnostic. `{"yaml": "…", "connection": "app-repos"}` names the pipeline's connection: repository resources that use it (no `endpoint`, or that `endpoint`) are pinned and read from the host as a run does, so a pipeline with templates compiles as it will run. A connection the caller cannot see is `404`.

Only the text check carries `graph`, the reduced stage and job DAG the editor's Visualize view draws: `{"graph": {"stages": [{"name": "Build", "displayName": "Build", "jobs": [{"name": "compile", "displayName": "Compile", "kind": "job"}, {"name": "test", "kind": "job", "dependsOn": ["compile"]}]}]}}`. Each stage has `name`, `displayName`, `dependsOn` and `jobs`; each job `name`, `displayName`, `kind` and `dependsOn`. An empty `displayName`, `kind` or `dependsOn` is left out. It is absent when the text did not compile (`ok: false`), so the editor keeps the last good graph and marks it stale. It carries no resolved step inputs, so it never leaks a secret.

The text check also carries `templates`, the parameters of each template the text calls itself, by the reference as written, so the editor can fill them in: `{"templates": {"jobs/deploy.yml@templates": [{"name": "environmentName", "type": "string", "required": true}, {"name": "resourceType", "type": "string", "default": "pool", "options": ["pool", "virtualMachine"]}]}}`. `default` has the type the template gives it, and `options` are the parameter's `values`. It is there also when the text does not compile, such as while a required parameter is missing. A template the check cannot read, one inside a `${{ if }}` that is false, and one that only another template calls are left out.

**Repository.** `{"connection": "app-repos", "repo": "platform/orders-api"}` runs `git ls-remote` against the repository, without a clone:

```json
{"defaultBranch": "main", "branches": ["main", "release/1.0"], "truncated": false}
```

`branches` holds up to 50 short names, the default branch always among them, and `truncated` is `true` when the repository has more. The default branch is the one the host's HEAD names; when it names none, `main`, then `master`, then the first branch. An empty repository answers `""` and `[]`.

**File.** `{"connection": "app-repos", "repo": "platform/orders-api", "branch": "main", "yamlPath": "pipeline.yml"}` fetches the branch into a throwaway mirror, reads the file at its head, and compiles it:

```json
{
  "ok": true,
  "sha": "9f1c2e7…",
  "content": "stages:\n  - stage: Build\n    …",
  "diagnostics": [],
  "candidates": [".ci/pipeline.yml", "deploy/build-pipeline.yaml", "pipeline.yml"]
}
```

| Field | Meaning |
|---|---|
| `ok` | `true` when the file compiles at the branch head. A missing file is `ok: false` with a diagnostic that says it was not found |
| `sha` | The commit the check read |
| `content` | The file's text. Left out when the file is missing. Cut at 256 KiB, with `truncated: true` |
| `diagnostics` | `severity`, `file`, `line`, `col` and `message`, as in [Errors](#errors) |
| `candidates` | Every `.yml` and `.yaml` file at that commit, whatever its name, in path order, at most 500. The wizard lists them so the user picks the pipeline file. The list comes from the fetched commit's tree, so it is the same for every git connection kind |
| `candidatesTruncated` | `true` when the commit has more than 500 such files and `candidates` holds the first 500; absent otherwise |

`branch` and `yamlPath` go together. `branch` is a branch name, with or without `refs/heads/`. `yamlPath` is a clean path inside the repository, at most 255 characters, naming a `.yml` or `.yaml` file. The check fetches only the newest commit of the branch. Repository resources of the same connection are pinned and read from throwaway mirrors, at most 5; a repository resource of another connection is not read, so a pipeline that needs one shows a diagnostic (TD-132).

Errors:

| Status | When |
|---|---|
| `400 bad_request` | A mix of the shapes, a missing `connection` or `repo`, a `branch` without `yamlPath` or the other way round, a `repo` that is not a valid path, a `branch` that is not a branch name, a `yamlPath` that is not a clean path or does not end in `.yml` or `.yaml` |
| `429 rate_limited` | A user makes at most 60 checks a minute that reach the git host (a `yaml` text check and a request refused with `400` do not count), and one replica runs at most 4 at once |
| `404 not_found` | The project has no such connection, or the caller cannot see it under `connections.view` |
| `422 unprocessable` | The connection is not a git kind, the repository cannot be read, or it has no such branch |
| `502 host_unreachable` | The fetch from the host failed |

## Runs

### Status values

The scheduler (M7) moves every run, stage, job instance and dispatch through fixed status values. `result` is `null` until the object is `completed`.

| Object | `status` | Notes |
|---|---|---|
| Run | `queued`, `running`, `completed` | `waitingReason` says when all the run waits for is a person: `fork` on a queued pull request run from a fork that no user has authorized yet; on a running run whose only unfinished work is stages that wait for a person and the stages after them, `approval` when one of those stages waits for an environment approval, else `manual` |
| Stage | `pending`, `waiting`, `running`, `completed` | `waiting` is a stage whose dependencies are final and whose condition is true, but which cannot start yet. Its `waitingReason` is `manual` (a `trigger: manual` stage, until a user starts it), `approval` (an environment approval is pending) or `lock` (another stage holds, or an older run waits for, an environment's exclusive lock) ([../environments-and-approvals.md](../environments-and-approvals.md#3-checks)) |
| Job instance | `pending`, `running`, `completed` | One per job, matrix leg or parallel slot. `kind` is `job`, `deployment` or `server` (`pool: server`) |
| Dispatch | `queued`, `running`, `canceling`, `completed` | `canceling` is a running dispatch whose agent was asked to stop: by a run cancel or because it passed its timeout |

Results are `Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled` and `Skipped`. A stage takes the worst result of its jobs, and a run the worst result of its stages, from worst: `Canceled`, `Failed`, `SucceededWithIssues`, `Succeeded`. `Skipped` lowers nothing, and a run whose stages were all skipped is `Succeeded`. A run asked to cancel ends `Canceled`, unless an internal scheduler error fails it first. A run never ends `Skipped`.

**Attempts (since M14e).** A [rerun](#post-apirunsidstagesnamererun) gives one stage a new attempt inside the same run and reopens the run: its `status` goes back to `running`, its `result` and `finishedAt` to `null`, and its `attempt` rises by one. A stage and each of its job instances carry their own `attempt`, from 1. Only the current attempt of a stage counts toward the stage and run results and appears in the lists; the timeline shows the earlier ones with `?attempts=all`. A job instance a rerun kept (`carried`) shows the dispatches of the instance it was carried from.

The run object in every run answer (queue, list, `GET`, cancel, authorize, stage start) carries `project`, the name of the run's project (since M14); `waitingReason`, left out when empty; `cancelRequested`, `true` once a user or an auto-cancel asked the run to cancel; and `sourceMessage` (since M14b), the first line of the commit message that the run's `name` carries, or `""` when the name carries none. Runs created before M14b take it from their display name. Since M14e it also carries `requestedFor`, the same text as `requestedBy` under the name the Runs filter uses (the host user of a CI run, else the user who queued it), and `attempt`, 1 until a rerun reopens the run.

A run is the caller's own when they requested it or created its pipeline. At `runs.view` Own, other runs do not exist for the caller (`404 not_found`); an action held only at Own on a visible run that is not theirs is `403 own_scope`.

### GET /api/runs

Permission: `runs.view` in project `?project=`. The project's runs that the caller sees, newest first. Paginated (`limit`, `cursor`).

| Query | Rule |
|---|---|
| `project` | Required. Without it: `400 bad_request` |
| `pipelineId` | Optional. Only that pipeline's runs. Not a whole number from 1: `400 bad_request` |
| `q` | Optional (since M14e). A substring of the pipeline name or the run name, in any letter case, or a whole build number (`20261102.3` finds that run; `20261102` finds none). A leading `#` is ignored. A whole number also matches the run's `number` in its pipeline, so `42` finds run #42 |
| `state` | Optional. `queued`, `running`, `waiting`, `succeeded`, `failed` or `canceled`; another value is `400 bad_request`. `queued` and `running` leave out a run that waits for a person; `waiting` is an unfinished run with a `waitingReason`; `succeeded` takes `Succeeded` and `SucceededWithIssues` |
| `repository` | Optional. The repository path of the run's pipeline, compared in any letter case |
| `requestedFor` | Optional. A substring, in any letter case, of the run's `requestedFor` text or of the requesting user's user name or display name |
| `branch` | Optional. The run's branch by its short name, so `main` matches `refs/heads/main` |
| `pinned` | Optional. `true` keeps only runs that hold a pin ([retention leases](#get-apirunsidleases)). Any other value is ignored |

A filter text over 200 bytes is `400 bad_request`. The filters combine with AND. There is no filter by tag, because runs have no tags (TD-126).

```json
{
  "items": [
    {"id": 1234, "project": "platform", "pipelineId": 12, "number": 3, "buildNumber": "20261020.3",
     "name": "20261020.3 Fix login redirect", "status": "running", "result": null, "reason": "Manual",
     "sourceBranch": "refs/heads/main", "sourceSha": "9f1c2e7…", "isRedeploy": false, "redeployOfRunId": null,
     "requestedBy": "Dev Tan", "requestedFor": "Dev Tan", "attempt": 1,
     "createdAt": "2026-10-20T08:30:00Z", "waitingReason": "approval",
     "cancelRequested": false, "sourceMessage": "Fix login redirect",
     "startedAt": "2026-10-20T08:30:02Z", "finishedAt": null, "pinned": false,
     "stages": [
       {"name": "Build", "status": "completed", "result": "Succeeded"},
       {"name": "Deploy_production", "status": "waiting", "result": null}
     ]}
  ],
  "nextCursor": "eyJpZCI6MTIzNH0"
}
```

Each item is the run object plus `startedAt` and `finishedAt`, as in [`GET /api/runs/{id}`](#get-apirunsid), and `stages` (since M14b): the stage strip, each stage's `name`, `status` (`pending`, `waiting`, `running` or `completed`) and `result`, in plan order. A queued run has no stages yet, so `stages` is `[]`. Since M14e each item also has `pinned`, `true` when the run holds a pin, and the run object's `requestedFor` and `attempt`; `stages` shows the current attempt of each stage. A text filter (`q`) looks only at the newest 5,000 runs that the other filters leave, from the cursor, and then keeps the matches: a match older than that is not found, a page may be shorter than `limit`, and `nextCursor` is set only when the page is full (TD-127). A caller with no role anywhere gets `403 forbidden`; a caller who cannot read the project gets `404 not_found`. Without `pipelineId` the query is slower on a server with many projects (TD-89).

### GET /api/runs/facets

Permission: `runs.view` in project `?project=` (since M14e). The values the Runs filters offer. `project` is required: without it `400 bad_request`; a caller who cannot read the project gets `404 not_found`. At `runs.view` Own, only the caller's own runs count.

```json
{
  "repositories": ["platform/orders-api", "platform/pipeline-templates"],
  "requesters": ["Dev Tan", "Jane Doe"],
  "branches": ["main", "release/1.0"]
}
```

The values come from the project's newest 1,000 runs that the caller sees. Each list is sorted, holds at most 100 values, and has no repeats. `repositories` are repository paths, `requesters` are the runs' `requestedFor` texts, and `branches` are short names.

### GET /api/runs/stats

Permission: `runs.view` (since 2026-11-23). The run statistics the Dashboard draws: one call feeds a whole screen, so the tiles, the run-time chart and the health rows need no second request. `project` is optional: with it the answer covers that project and carries its pipeline health rows; without it the answer covers **every project the caller holds `runs.view` in** and carries one row per project instead. A caller who names a project they cannot read gets `404 not_found`; a caller with no role anywhere gets `403 forbidden`. At `runs.view` Own, every count, rate and percentile is measured over the caller's own runs alone.

| Query | Rule |
|---|---|
| `project` | Optional. The project to cover. Left out: every project the caller sees |
| `days` | Optional. `7` or `30`, the windows the Dashboard offers; the default is `7`. Another value is `400 bad_request` |
| `tz` | Optional. The time zone the days are cut in, as PostgreSQL names it (an IANA name such as `Asia/Kuala_Lumpur`, or a zone abbreviation). The default is `UTC`. A zone the server does not know, or one over 64 bytes, is `400 bad_request` |

There is **no** `environment` parameter. `deploys` counts the deploys to the environments a project has flagged `production` ([POST /api/environments](#post-apienvironments), [PATCH /api/environments/{id}](#patch-apienvironmentsid)), so the figure follows the flag and not a name. The parameter and the `window.environment` it echoed were removed on 2026-11-23: a name override re-opened the bug the flag exists to close, where a project whose production environment is called `prod`, `live` or anything in another language counted nought, and one name cannot describe a project that flags several. A request that still sends `?environment=` is answered as if it had not; it is not refused.

**The days are the caller's days, not the server's.** A bucket holds the runs created between midnight and midnight in `tz`, and the series ends with today in `tz`, so a browser that sends its own zone sees the same "last 7 days" the user would count. `from` and `to` are the first and last local date of the window.

```json
{
  "window": {"days": 7, "from": "2026-11-17", "to": "2026-11-23", "timeZone": "Asia/Kuala_Lumpur"},
  "current":  {"runs": 118, "succeeded": 107, "failed": 9, "canceled": 2, "completed": 118,
               "successRate": 92.24, "medianSeconds": 425.0, "p95Seconds": 806.5,
               "deploys": 4, "timeToFixSeconds": 5100.0},
  "previous": {"runs": 109, "succeeded": 101, "failed": 6, "canceled": 2, "completed": 109,
               "successRate": 94.39, "medianSeconds": 477.0, "p95Seconds": 851.0,
               "deploys": 3, "timeToFixSeconds": 6240.0},
  "days": [
    {"date": "2026-11-10", "runs": 0, "succeeded": 0, "failed": 0, "canceled": 0, "completed": 0,
     "successRate": null, "medianSeconds": null, "p95Seconds": null, "deploys": 0,
     "timeToFixSeconds": null}
  ],
  "pipelines": [
    {"id": 12, "name": "web-deploy", "folder": "release",
     "runs": [{"status": "completed", "result": "Succeeded"},
              {"status": "running", "result": null, "waitingReason": "approval"}],
     "successRate": 91.0, "judged": 11, "medianSeconds": 723.0,
     "lastRunAt": "2026-11-23T06:12:00Z"}
  ],
  "projects": [],
  "failures": [
    {"pipeline": "e2e-booking", "pipelineId": 31, "stage": "Test", "failures": 9,
     "reason": "Unit tests failed: 3 of 120"},
    {"pipeline": "web-deploy", "pipelineId": 12, "stage": "Deploy_production", "failures": 2,
     "reason": null}
  ]
}
```

`failures` (since 2026-11-24) is **where runs fail**: the stages that failed most over the current window, worst first and at most **5** rows, so the dashboard can name the few stages worth fixing. It is answered with a project and without one: with one it covers that project, without one every project the caller sees, which makes a pipeline name on its own ambiguous — `pipelineId` is what identifies the pipeline. A stage counts one failure per failing run, however many of its jobs failed, so a matrix job that fans out to twenty does not score twenty; a stage that failed with no failed job of its own, such as a deployment skipped because an approval was rejected, is nobody's stage failure and is not counted, and neither is a job of a superseded attempt. `reason` is the commonest error message those failures recorded, taken from the failing job or, for work that failed on an agent, from the agent's own report, or `null` when none of them recorded one — `null` and not `""`, because no reason recorded is not a reason that is empty. A row names a pipeline, so it is held to `pipelines.view` as well as `runs.view`: a caller who may count a run but may not see its pipeline gets no row for it, although that run still counts in the day sums, which name nothing. There is no bar width: a row's bar is its `failures` against the first row's, which the client works out. An empty window answers `[]`.

`current` sums the window and `previous` the window of the same length **before** it, which is what a tile's delta is measured against. `days` carries one bucket per local day over **both** windows, oldest first, so a 7-day window answers 14 buckets and a 30-day window 60: the last `days` of them are the window itself, and the whole series is what a sparkline or a daily bar chart is drawn from. A day nothing ran is still a bucket, with zero counts, so no chart has a gap.

Each bucket, and each of `current` and `previous`, holds:

| Field | Meaning |
|---|---|
| `runs` | Runs **created** in the bucket, whatever their status. A run is counted once, on the day it was asked for, however long it ran |
| `succeeded`, `failed`, `canceled` | Of them, those that ended `Succeeded` or `SucceededWithIssues`, `Failed`, and `Canceled` |
| `completed` | Of them, those that have completed |
| `successRate` | `succeeded` out of `completed` **less** `canceled`, as a percentage; `null` when that is nought. A canceled run is nobody's failure, so it is out of the denominator, as it is in a health row and in the failure streaks the Pipelines screen counts. **Never 0 for an empty day**, because nought runs is not a failed day |
| `medianSeconds`, `p95Seconds` | The 50th and 95th percentile of the durations of the bucket's runs that started and finished, from one `percentile_cont(ARRAY[0.5, 0.95])`. `null` when none did, which is not the same as a run that took no time |
| `deploys` | Of them, those with a passed deployment job to an environment of the run's project flagged `production`, counted once per run however many production environments, targets or matrix legs it deployed to |
| `timeToFixSeconds` | The median time a failure took to be fixed, over the fixes that **landed** in the bucket; `null` when none did |

**How a fix is paired.** The first failure of each failure streak is paired with the first later run of the same pipeline **and branch** that did not fail **and** finished after it, and the pair is filed under the day that fix finished. A streak is counted as the Pipelines screen counts one: completed runs that are not redeploys, did not end `Canceled`, and were not stopped by a check. A failure nothing has fixed yet is in no median, so this number never rises just because a pipeline is still broken; nor can it be negative, because a run that had already passed while the failure was still going, or before a [rerun](#post-apirunsidstagesnamererun) failed it again, never left the branch red. Two edges: a streak that began more than 30 days before the series is missed, and at `runs.view` Own the fix is the next success the **caller** can see, which is the only run they may be told about.

`pipelines` is a health row per pipeline of `project` with a run the caller sees, newest run first, at most 100 rows. It is empty without `project`. `runs` is the pipeline's newest 12 runs **that the caller sees**, oldest first, each with the `status`, `result` and `waitingReason` a health lamp is drawn from; a screen that shows fewer takes the last of them. These are the pipeline's newest runs, not the window's, so a row may rest on runs older than `from`. `judged` is how many of them a rate was measured over (the completed ones that were not canceled) and `successRate` is their pass percentage, counting `SucceededWithIssues` as a pass; both are `null`/`0` when none was judged. A row also needs `pipelines.view` on the pipeline, as the other pipeline routes do, so at `pipelines.view` Own only pipelines the caller created have rows.

`projects` is one row per project the caller sees with a run in the window, busiest first, at most 100 rows, each with `project`, `runs`, `succeeded`, `canceled`, `completed`, `successRate` and `medianSeconds` over the **current** window only, counted exactly as a bucket's. It is empty with `project`.

The day sums seek `runs_created_at_idx` (migration 0040), but the time-to-fix pairing bounds its runs on `runs.finished_at`, which has no index, so that pass still scans the runs of the projects it covers (TD-290); and a health row numbers a project's whole run history although the answer is capped (TD-291). Both are marked `shortcut:` in `store/stats.go`.

### GET /api/runs/{id}

Permission: `runs.view` in the run's project. A run the caller cannot see is `404 not_found`. Returns the run, its pinned resources, its parameters, its plan and its git statuses. The UI draws the stage graph from the plan.

```json
{
  "id": 1234,
  "project": "platform",
  "pipelineId": 12,
  "number": 3,
  "buildNumber": "20261020.3",
  "name": "20261020.3 Fix login redirect",
  "status": "running",
  "result": null,
  "reason": "IndividualCI",
  "sourceBranch": "refs/heads/main",
  "sourceSha": "9f1c2e7…",
  "isRedeploy": false,
  "redeployOfRunId": null,
  "requestedBy": "Jane Doe",
  "requestedFor": "Jane Doe",
  "attempt": 1,
  "createdAt": "2026-10-20T08:30:00Z",
  "cancelRequested": false,
  "sourceMessage": "Fix login redirect",
  "resources": {
    "self": {"repository": 7, "sha": "9f1c2e7…", "ref": "refs/heads/main"},
    "templates": {"repository": 9, "sha": "a41d03b…", "ref": "refs/tags/v3.2.0"},
    "api": {"pipeline": 4, "run": 1180}
  },
  "parameters": {"maxParallel": "1"},
  "pullRequest": null,
  "plan": {"stages": [ "…" ]},
  "diagnostics": [],
  "startedAt": "2026-10-20T08:30:02Z",
  "finishedAt": null,
  "firstFinishedAt": null,
  "attemptStartedAt": null,
  "gitStatus": [
    {"target": "commit", "sha": "9f1c2e7…", "name": "minzo/dotnet-iis-app", "state": "running",
     "description": "Running", "delivery": "delivered", "lastError": null}
  ],
  "artifacts": [
    {"name": "drop", "size": 48213377, "sha256": "5f1c0d…e9", "createdAt": "2026-10-20T08:31:10Z", "pruned": false, "stage": "Build", "attempt": 1}
  ],
  "repositories": [
    {"alias": "self", "path": "platform/orders-api", "connection": "app-repos", "ref": "refs/heads/main", "sha": "9f1c2e7…"},
    {"alias": "templates", "path": "platform/pipeline-templates", "connection": "app-repos", "ref": "refs/tags/v3.2.0", "sha": "a41d03b…"}
  ]
}
```

| Field | Meaning |
|---|---|
| `project` | The name of the run's project. The web UI judges permissions on `/runs/{id}` in it |
| `status`, `result` | A run is created `queued` with `result` `null`, or, when the pipeline could not be compiled, `completed` with `result` `Failed`, no `plan` and the reasons in `diagnostics`. The scheduler starts a queued run, unless it waits for fork authorization, and completes it with one result ([Status values](#status-values)). A queued run whose plan cannot be read, or a run that hits 10 scheduler errors in a row, completes `Failed` with a diagnostic that starts `internal scheduler error:` |
| `waitingReason` | `fork`, `manual` or `approval` ([Status values](#status-values)). Left out when the run waits for no person; a run that waits only for a lock has none |
| `firstFinishedAt`, `attemptStartedAt` | Since M14e. A rerun clears `finishedAt` and reopens the run, so the run's own times no longer time its current attempt. `firstFinishedAt` is when the run first completed (`finishedAt` until a rerun); `attemptStartedAt` is when the current attempt began, the last time a rerun replaced a stage, and `null` on the first attempt. The Summary card times the current attempt from `attemptStartedAt`, else `startedAt`, to `finishedAt` |
| `cancelRequested` | `true` once the run was asked to cancel. Its work then stops, and the run completes `Canceled` once all of it is final |
| `reason` | `Build.Reason`: `Manual`, `IndividualCI`, `BatchedCI`, `Schedule`, `PullRequest`, `ResourceTrigger` or `Redeploy` ([../variables.md](../variables.md#buildreason-values)) |
| `isRedeploy`, `redeployOfRunId` | `true` and the source run's id for a redeploy run, made before redeploy was removed on 2026-12-09; `false` and `null` for every other run. To deploy an earlier run again, [rerun](#post-apirunsidstagesnamererun) its deploy stage |
| `sourceBranch`, `sourceSha` | The ref and commit the run builds. A pull request run builds `refs/pull/<n>/head` on every host; a tag run builds `refs/tags/<name>` at the tag's commit |
| `requestedBy` | The queuing user's display name for a manual run; the author of the built commit for every other run |
| `resources` | The pinned repositories and pipeline runs, by alias. A repository entry has the server's `repository` id, the pinned `sha` (40 hex characters) and the full `ref` it was pinned from, which is absent when the YAML gave a SHA. A repository-resource trigger records the triggering ref. A pipeline entry has the source `pipeline` id and the pinned `run` id, absent when no run was pinned |
| `parameters` | The final parameter values of a compiled run; the requested values of a run that failed to compile |
| `pullRequest` | For a pull request run: `{"number", "source", "target", "isFork"}`, with full branch refs. Otherwise `null` |
| `diagnostics` | Warnings of the compile, or the errors of a failed run, in the shape of [Errors](#errors) |
| `startedAt`, `finishedAt` | When the scheduler started the run, and when it completed. `null` until then |
| `gitStatus` | The statuses this run reports to the git host (below) |
| `attempt`, `requestedFor` | As in the run object: 1 plus the number of reruns that reopened the run, and the requester's name (since M14e) |
| `repositories` | The repositories the run pinned, `self` first and then the Plan's repository resources in order (since M14e): the `alias`, the repository `path`, the name of the `connection` it is reached by, the pinned `ref` (absent in the stored resource when the YAML gave a SHA, then `""`) and the `sha`. A pipeline resource is not listed. The run page shows it, so the UI keeps no knowledge of hosts. Always a list |
| `artifacts` | The artifacts the run published, by name: `name`, `size` in bytes, the archive's `sha256`, `createdAt` (the commit time), `pruned`, `true` once retention pruned it, `stage` (since M14b), the stage of the job that published it, or `""` when none is recorded, and `attempt` (since M14e), the attempt of that stage, and `file`, the file name of an artifact that was published as a single file and stored as it is, or `""` for a folder's tar.gz, and `warning`, present only on a tar.gz artifact whose agent does not report the capability `singleFileArtifacts` (an agent older than ADR 0043 packs a single file into a tar.gz). A name that a rerun published again is listed once, from the newest attempt. A pruned artifact cannot be downloaded, and a rerun that needs it is refused with `409 inputs_gone` ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#retention)). Always a list |

Queue-time variables are stored with the run but never returned. Run tags do not exist, so `tags` is not returned (TD-58). [GET /api/runs/{id}/artifacts/{name}/download](#get-apirunsidartifactsnamedownload) downloads one of the artifacts from the browser.

`gitStatus` lists the statuses this run owns on the git host, one entry per target, and is always a list. It is empty when the connection does not report status, and for a run that does not own its commit's status: when another run owns it, the entry is on that run ([../git-hosts.md](../git-hosts.md#53-one-status-when-several-runs-share-a-commit)). Delivery goes through an outbox ([../git-hosts.md](../git-hosts.md#54-delivery-through-an-outbox)).

| Field | Meaning |
|---|---|
| `target` | `commit` or `pullRequest`. Only `ms-git-repos` has `pullRequest` entries: one per open pull request whose head is the commit and whose result this run is |
| `pullRequest` | The pull request number of a `pullRequest` target. Left out for `commit` |
| `sha` | Commit the status is on |
| `name` | Check name, `minzo/<statusName>` |
| `state` | The newest state, in one set for every host: `pending`, `running`, `succeeded`, `failed`, `canceled` or `neutral`. Each host gets its own names for them ([../git-hosts.md](../git-hosts.md#6-status-states-and-apis-per-host)) |
| `description` | The fixed description ([../git-hosts.md](../git-hosts.md#51-what-is-reported)) |
| `delivery` | `delivered` when the host has the newest state; `pending` when it is not posted yet or is being retried; `failed` when the server stopped retrying it |
| `lastError` | Why the last post of the newest state failed. `null` when no post of it failed, and once it is delivered |

### GET /api/runs/{id}/events (SSE)

Permission: `runs.view` in the run's project; a run the caller cannot see is `404 not_found`. A Server-Sent Events stream that tells the run page when to read the run again (since 2026-12-14). It sends `retry: 2000`, then `event: changed` with `data: {}` whenever anything the run page shows changes: the run, a stage, a job, a dispatch, a step record, an approval or its decision, a lease, an artifact or an environment lock. Changes within one second are sent as one event. It carries no data of its own; the client reads `GET /api/runs/{id}` and the timeline. A quiet stream sends `: keepalive` every 15 s. The stream ends after 5 minutes, and the browser reconnects with the caller's access judged again; a change while no stream was open sends nothing, so the client reads the run on each reconnect. It shares the per-replica cap of 1,000 open streams with the log stream (`503 unavailable` above it).

The events come from database triggers that notify the channel `mz_run_view` with the run's id (migration `0066`), so a change on any replica reaches the streams of every replica.

### GET /api/runs/{id}/timeline

Permission: `runs.view` in the run's project. A run the caller cannot see is `404 not_found`. Returns the run's stages in plan order, each with its job instances and their dispatches in id order. A queued run has no stages yet, so `stages` is empty. Each dispatch lists the step records its agent reported, in step order. It lists the current attempt of each stage; `?attempts=all` (since M14e) adds the earlier ones, each stage's attempts in order with the current one last. Any other value of `attempts` is ignored.

```json
{
  "runId": 1234,
  "stages": [
    {"id": 501, "name": "Build", "status": "completed", "result": "Succeeded",
     "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:31:41Z", "dependsOn": [],
     "attempt": 1, "checks": 0,
     "jobs": [
       {"id": 901, "name": "Test", "instance": "linux", "kind": "job", "status": "completed", "result": "Succeeded",
        "startedAt": "2026-10-20T08:30:02Z", "finishedAt": "2026-10-20T08:31:40Z",
        "attempt": 1, "carried": false,
        "dispatches": [
          {"id": 90207, "hook": "job", "agent": "build-02", "status": "completed", "result": "Succeeded",
           "header": {"pool": "linux", "agent": "build-02", "agentId": 7, "os": "linux", "arch": "amd64",
                      "agentVersion": "1.0.0", "capabilities": 12},
           "artifacts": 1,
           "steps": [
             {"seq": 0, "name": "Initialize job", "kind": "init", "status": "completed", "result": "Succeeded",
              "startedAt": "2026-10-20T08:30:00.410Z", "finishedAt": "2026-10-20T08:30:01.190Z"},
             {"seq": 1, "name": "Checkout self", "kind": "checkout", "status": "completed", "result": "Succeeded",
              "startedAt": "2026-10-20T08:30:01.204Z", "finishedAt": "2026-10-20T08:30:03.880Z",
              "inputs": {"repository": "self", "fetchDepth": "1"}},
             {"seq": 2, "name": "Unit tests", "kind": "task", "status": "completed", "result": "SucceededWithIssues",
              "startedAt": "2026-10-20T08:30:03.912Z", "finishedAt": "2026-10-20T08:31:40.017Z",
              "inputs": {"script": "make test"},
              "issues": [{"type": "warning", "message": "3 tests skipped", "sourcePath": "tests/run.sh", "lineNumber": 12}]},
             {"seq": 3, "name": "Finalize job", "kind": "finalize", "status": "completed", "result": "Succeeded",
              "startedAt": "2026-10-20T08:31:40.030Z", "finishedAt": "2026-10-20T08:31:40.041Z"}
           ]}
        ]},
       {"id": 902, "name": "Test", "instance": "windows", "kind": "job", "status": "completed", "result": "Succeeded",
        "dispatches": [
          {"id": 90208, "hook": "job", "agent": "win-build-01", "status": "completed", "result": "Succeeded", "steps": [ … ]}
        ]}
     ]},
    {"id": 502, "name": "Deploy_staging", "status": "running", "result": null,
     "startedAt": "2026-10-20T08:41:00Z", "finishedAt": null, "dependsOn": ["Build"],
     "jobs": [
       {"id": 903, "name": "DeployIIS", "kind": "deployment", "status": "running", "result": null,
        "dispatches": [
          {"id": 90211, "hook": "lifecycle", "batchNo": 1, "resource": "web-01", "agent": "web-01",
           "status": "completed", "result": "Succeeded", "steps": [ … ]},
          {"id": 90212, "hook": "lifecycle", "batchNo": 2, "resource": "web-02", "agent": "web-02",
           "status": "running", "result": null,
           "steps": [
             {"seq": 1, "name": "Deploy to IIS", "status": "running", "startedAt": "2026-10-20T08:41:02.090Z"}
           ]}
        ]}
     ]},
    {"id": 503, "name": "Cleanup", "status": "waiting", "result": null, "waitingReason": "manual",
     "jobs": [
       {"id": 904, "name": "Purge", "kind": "job", "status": "pending", "result": null, "dispatches": []}
     ]}
  ]
}
```

A queued dispatch (since 2026-12-10) carries `wait`, why no agent has claimed it yet: `{"pool": "linux", "agents": 2, "online": 2, "ahead": 1, "busy": [{"agent": "vm-1", "runId": 41, "buildNumber": "20261209.7", "pipeline": "lg-sip-web"}, {"agent": "vm-2"}]}`. `agents` and `online` count the pool's enabled and online agents, `ahead` the queued dispatches of the pool before it, `pinned` the agent it waits for (a deployment batch; left out otherwise), and `busy` what each busy agent of the pool runs. A busy run of another project carries only the agent's name, never its run, pipeline or build number. The run page shows these as the first lines of the job, and a job whose dispatches are all queued shows as queued rather than running.

A stage stopped by an environment check shows the reason on its job instances:

```json
{"id": 504, "name": "Deploy_production", "status": "completed", "result": "Failed",
 "jobs": [
   {"id": 905, "name": "DeployIIS", "kind": "deployment", "status": "completed", "result": "Skipped",
    "issues": [{"type": "error", "message": "environment 'production': branch_control: refs/heads/feature/x matches none of refs/heads/main, refs/heads/release/*"}],
    "dispatches": []}
 ]}
```

| Field | Meaning |
|---|---|
| `status`, `result` | See [Status values](#status-values) |
| `waitingReason` | `manual`, `approval` or `lock` on a waiting stage. Left out otherwise |
| `attempt` | On a stage and on a job instance (since M14e): 1, then one more per rerun of the stage. The job instances of a stage attempt carry the stage's attempt |
| `supersededAt` | On a stage, only with `?attempts=all` and only on an attempt a rerun replaced: when it was replaced. Left out on the current attempt |
| `checks` | On a stage (since M14e): how many checks are configured now on the environments of the stage's started deployment jobs. For a stage that got past its gate these are the checks it passed. `0` for a stage that deploys nowhere, and for one whose deployment has not started. It counts today's checks, not the ones that ran |
| `rerunBlocked` | On a current stage of a completed run (since M14e): the reason a rerun of the stage would run on inputs retention removed, the sentence the UI shows on the disabled Rerun buttons. Left out when nothing is gone (TD-118) |
| `carried` | On a job instance (since M14e): `true` when a `failed` rerun kept the result of a job instance that had passed. Its dispatches are those of the instance it was carried from, and it ran nothing in this attempt |
| `stages[].startedAt`, `stages[].finishedAt`, `jobs[].startedAt`, `jobs[].finishedAt` | When the stage or job instance started and completed (since M14b). `null` until then |
| `dependsOn` | The names of the stages the stage depends on, from the plan (since M14b). Always a list; `[]` for a stage with no dependency |
| `jobs[].issues` | The job instance's own errors and warnings, which no step reported: a stage condition error, an environment check that stopped the stage, an expired approval, a failure before any dispatch, or a `pool: server` step's message. Left out when there are none |
| `instance` | The matrix leg name or the parallel slot number of a job instance. Left out for a job with one instance |
| `kind` | `job`, `deployment` or `server`. A `server` job runs in the server and has no dispatches |
| `hook` | `job` for a plain job's dispatch; `lifecycle`, `on_failure` or `on_success` for a deployment's ([../deployment-strategies.md](../deployment-strategies.md)) |
| `batchNo` | The batch of a VM deployment's dispatch, from 1. Left out otherwise |
| `resource` | The target resource of a VM deployment's dispatch. Left out otherwise |
| `agent` | The agent that claimed the dispatch, else the agent it is pinned to, else `null`. Also `null` when that agent was deleted |
| `header` | What the claim saw (since M14e): `pool`, `agent`, `agentId`, `os`, `arch`, `agentVersion`, `image` when the job has a container (since 2026-10-29) and `capabilities`, a count. It is a snapshot taken at the claim, so a renamed or deleted agent keeps its old name there (TD-123). `null` for a dispatch no agent has claimed yet, and for one claimed before M14e |
| `artifacts` | How many artifacts the dispatch published (since M14e) |
| `steps` | The dispatch's step records, by `seq`. `[]` until its agent reports one, and for a dispatch no agent ran |
| `seq` | The step's position in the job, from 1. The `stepSeq` of its log lines. Since M14e seq 0 is the record `Initialize job` and seq `steps+1` is `Finalize job`, both written by the agent ([agent-protocol.md](agent-protocol.md#standard-records)); a job run by an older agent has neither |
| `kind` | `init`, `checkout`, `task`, `post` or `finalize` (since M14e). A record an older agent sent reads `task` |
| `inputs` | The step's resolved inputs by name, with secrets masked as `***` (since M14e). At most 50 names, each value at most 4 KiB. Left out when the agent sent none: a skipped step, a standard record, and a job from an older agent |
| `name` | The step's display name, cut to 256 characters |
| `steps[].status` | `running` or `completed`. A record of a completed dispatch reads `completed`, even when its agent never reported the step's end; such a record has no `result` |
| `steps[].result` | `Succeeded`, `SucceededWithIssues`, `Failed`, `Canceled` or `Skipped` (the step's condition was false). Left out while the step runs |
| `startedAt`, `finishedAt` | When the step started and ended, as the agent reported them. Left out when not reported |
| `issues` | The step's errors and warnings: `type` (`error` or `warning`), `code`, `message`, and `sourcePath` and `lineNumber` from a `task.logissue` command. At most 100 per step, each message cut to 4 KiB. Left out when there are none; so are empty issue fields |

### POST /api/runs/{id}/cancel

Permission: `runs.cancel` in the run's project. Asks the run to cancel. Request body: none. Response `202 Accepted` with the run object, `cancelRequested` `true`.

The scheduler carries the cancel out:

- A queued run, a fork run waiting for authorization included, completes `Canceled` with every stage `Skipped`.
- In a running run, every stage and job that has not started is evaluated with `canceled()` true and is skipped when its condition is false ([../expressions.md](../expressions.md#status-functions)). A waiting manual stage is skipped whatever its condition.
- A started job whose condition is false under `canceled()` stops. When no agent has claimed any of its dispatches yet, they end `Canceled` and so does the job. A running dispatch gets the cancel request in its agent's next heartbeat, and the watchdog fails it with `TimedOut` if it is still running `cancelTimeoutInMinutes` later ([agent-protocol.md](agent-protocol.md#cancel-and-timeout)). A running server job ends `Canceled` at once.
- The run completes `Canceled` once all its work is final.

| Case | Response |
|---|---|
| The run is completed | `409 conflict` |
| The run was already asked to cancel | `202 Accepted`. Nothing changes and no audit row is written |

Audited as `run.cancel`, with the project, pipeline and run number. A `pr.autoCancel` cancel has no actor and writes no audit row ([../yaml-reference.md](../yaml-reference.md#pr)).

### POST /api/runs/{id}/authorize

Permission: `runs.authorize` in the run's project. Lets a pull request run from a fork start ([../security.md](../security.md#pull-requests-from-forks)). Request body: none. Response `200 OK` with the run object. The answer may still show `waitingReason: fork` until the scheduler has started the run.

| Case | Response |
|---|---|
| The run is not `queued`, not from a fork, already authorized, or was asked to cancel | `409 conflict` |

Audited as `run.authorize`, with the project, pipeline and run number.

### POST /api/runs/{id}/stages/{name}/start

Permission: `runs.stage.start` in the run's project. Starts a waiting `trigger: manual` stage. `{name}` is the stage name as the plan writes it, in the same letter case. Request body: none. Response `202 Accepted` with the run object. The scheduler then starts the stage's jobs.

| Case | Response |
|---|---|
| The run has no stage `{name}`. A queued run has no stages yet | `404 not_found` |
| The run is completed or was asked to cancel | `409 conflict` |
| The stage is not waiting for a manual start (`waitingReason: manual`), or a user already started it. A stage that waits for an approval or a lock cannot be started this way | `409 conflict` |

Audited as `run.stage.start`, with the project, pipeline, run number and stage.

### POST /api/runs/{id}/stages/{name}/rerun

Permission: `runs.rerun` in the run's project (since M14e, ADR 0026). Gives a stage of a finished run a new attempt and reopens the run. A caller who cannot see the run gets `404 not_found`. One who holds `runs.rerun` only at Own on a run that is not theirs, one they neither requested nor created the pipeline of, gets `403 own_scope`. `{name}` is the stage name as the plan writes it, in the same letter case.

```json
{"mode": "failed"}
```

| Field | Rule |
|---|---|
| `mode` | Optional; an empty body means `stage`. `stage`: the stage gets a full new attempt (the "Rerun just this stage" button). `all`: the same, a full new attempt of every job (the "Rerun all jobs" button). `failed`: the job instances that passed are carried over with their results and only the `Failed` and `Canceled` ones run again (the "Rerun failed jobs" button). Another value: `400 bad_request` |

Response `202 Accepted` with the run object as it is now, plus the stage's new attempt and the stages that were re-attempted with it:

```json
{
  "id": 1234, "project": "platform", "status": "running", "result": null, "finishedAt": null, "attempt": 2,
  "…": "…",
  "stage": {"name": "Deploy_staging", "attempt": 2},
  "cascaded": ["Smoke_test"]
}
```

What happens, in one transaction under the run's lock:

- The stage's current rows and its jobs are marked superseded, and a new attempt of the stage and of every job instance is created as a run start creates them. In `failed` mode each job instance that had `Succeeded` or `SucceededWithIssues` is created already completed, with its result, times and issues copied. The jobs that read its outputs read them from the instance it was carried from.
- Every stage that depends on the stage, directly or not, and whose result is `Skipped`, gets a new attempt too, so the run goes on after a failed stage is fixed. A dependent that already ran, with any other result, is left alone; rerun it by hand (TD-117).
- The run is reopened: `status` `running`, `result`, `finishedAt` and any cancel request cleared, `waitingReason` cleared, and `attempt` one higher. The scheduler then runs the new rows as it runs any pending stage. A rerun stage that deploys asks its environment's checks again ([../environments-and-approvals.md](../environments-and-approvals.md#reruns)).
- The commit status posted to the git host is recomputed when the run reopens and again when it completes. The `run_finished` trigger event is queued the first time the run completes only; a later completion queues `run_waiting` instead, so a pipeline resource trigger never fires twice for one run (TD-129).

Audited as `run.rerun`, with the project, pipeline, run number, stage, mode, new attempt and the names of the cascaded stages.

`409 conflict` carries a `code` that names the rule broken; nothing is written:

| `code` | When |
|---|---|
| `fork_not_authorized` | The run is a fork pull request run that no user has authorized yet. Checked first |
| `rerun_in_progress` | The run is not completed, and it has been rerun before (`attempt` above 1): another rerun is still running. One rerun at a time (TD-117) |
| `run_not_finished` | The run is not completed, and has never been rerun |
| `plan_unavailable` | The run has no readable plan, such as a run that did not compile |
| `stage_not_rerunnable` | The stage did not run to a result that can be rerun. `Succeeded`, `SucceededWithIssues`, `Failed` and `Canceled` can; a `Skipped` or unfinished stage cannot |
| `no_failed_jobs` | `mode` is `failed`, and the stage has no `Failed` or `Canceled` job instance |
| `inputs_gone` | A stage the rerun reads from, one it does not re-attempt, has a dispatch whose logs and variables retention purged, or an artifact retention pruned. The message names the stages. The timeline shows the same reason as `rerunBlocked`, so the UI disables the buttons (TD-118) |
| `task_deleted` | A stage the rerun re-attempts runs a plugin task version that was [deleted](#delete-apitasksidversionsversion) after the run finished. The message names the version; run the pipeline again, which uses the version imported now. The Rerun buttons stay enabled: the refusal comes on the click |

An unknown stage is `404 not_found`. The check of `inputs_gone` is per stage, not per artifact or variable the rerun reads, and a purge that lands after it still fails the step that reads it (TD-118).

### GET /api/runs/{id}/change

Permission: `runs.view` in the run's project (since M14e). The commit the run builds and the paths it changed, read from the server's git mirror. It makes no call to the git host.

```json
{
  "sha": "9f1c2e7a41d03b8c5d6e7f8091a2b3c4d5e6f708",
  "shortSha": "9f1c2e7a",
  "subject": "Fix login redirect",
  "body": "The redirect dropped the query string.",
  "author": "Dev Tan",
  "parent": "a41d03b8c5d6e7f8091a2b3c4d5e6f708192a3b4",
  "paths": ["web/login.go", "web/login_test.go"],
  "totalPaths": 2
}
```

`shortSha` is the first 8 characters. `parent` is the first parent, or `""` for a root commit, whose paths are measured from the empty tree. `paths` holds at most 200 paths and `totalPaths` the number the commit changed, which may be larger. When the mirror lacks the parent, `paths` is `[]`.

Errors: `404 not_found` (no such run, or one the caller cannot see) and `404 commit_unavailable` when the server no longer holds the run's commit: mirrors are never garbage collected today, but a run without a commit, or a mirror that was removed, answers it (TD-41).

### DELETE /api/runs/{id}

Permission: `runs.delete` in the run's project (since 2026-10-30); at Own, only a run the caller owns (they requested it or created its pipeline), and a run the caller cannot see is `404 not_found`. `runs.delete` has no default grant except Admin. Deletes one finished run with every row that hangs off it, as a [pipeline force delete](#delete-apiprojectsppipelinesid) does for all of a pipeline's runs: stages, jobs, dispatches with their logs, timelines, variables and test results, approvals, counters, artifacts and its handled `run_finished` trigger event. A schedule's state that names the run moves to the pipeline's newest other run, keeping its commit, so an `always: false` schedule does not build that commit again. Its artifacts' objects are queued in the deletion schedule, due now, so the retention sweep frees them at once. Request body: none. Response `204 No Content`.

The pipeline's run counter stays: the deleted run's number is never used again. An environment the run deployed to loses that deployment from its history; when it was the environment's current deployment from the pipeline, the previous successful one becomes current. A run of another pipeline that pinned it as a pipeline resource keeps its row, but a [rerun](#post-apirunsidstagesnamererun) of a stage that downloads the deleted run's artifacts fails.

| Case | Response |
|---|---|
| The run has not finished | `409 active_run`: cancel it or wait until it finishes |
| The run holds a pin | `409 retained`: release the pin first ([DELETE …/leases/{leaseId}](#delete-apirunsidleasesleaseid)) |
| A redeploy run made before 2026-12-09 names it as its source | `409 redeploy_source`: delete those runs first |
| A run of another pipeline that pinned it is unfinished or a redeploy source | `409 downstream_active`: it still reads the artifacts; wait, or delete its redeploy runs first (the rule retention prunes by) |
| Its `run_finished` event is not handled yet | `409 run_finishing`: try again in a moment, so the downstream runs that event starts are not lost |

Audited as `run.delete`, with the project, pipeline, run number, build number, `artifacts`, `artifactBytes`, `environments` and `downstreamRuns` (a count).

### GET /api/runs/{id}/delete-preview

Permission: `runs.delete` (since 2026-10-30). What deleting the run destroys, and what blocks it, for the confirmation dialog:

```json
{"active": false, "retained": false, "downstreamActive": false, "finishing": false, "artifacts": 3, "artifactBytes": 48211, "redeployRuns": [],
 "deployments": [{"environment": "production", "current": true}],
 "downstreamRuns": [{"id": 1290, "project": "platform", "pipeline": "smoke-tests", "number": 7}]}
```

`current` is `true` when the run is the environment's current deployment from its pipeline (the same rule as the `environment` lease). `redeployRuns` are the numbers of its redeploy runs; `active`, `retained`, `downstreamActive`, `finishing` and a non-empty `redeployRuns` block the delete.

### GET /api/runs/{id}/leases

Permission: `runs.view` in the run's project (since M14e). Why the run keeps its artifacts, one item per reason. A caller who cannot see the run gets `404 not_found`.

```json
{
  "items": [
    {"id": 14, "kind": "pin", "holder": "Alice Developer", "holderRunId": null,
     "label": "Retained by Alice Developer", "note": "Release candidate",
     "createdAt": "2026-10-20T09:00:00Z", "createdBy": "Alice Developer", "createdByUserId": 3, "releasable": true},
    {"id": null, "kind": "environment", "holder": "production", "holderRunId": null,
     "label": "Deployed to production", "createdAt": null, "createdBy": null, "releasable": false},
    {"id": null, "kind": "recent", "holder": "orders-api", "holderRunId": null,
     "label": "One of the 10 newest successful runs of orders-api", "createdAt": null, "createdBy": null, "releasable": false}
  ],
  "retained": true,
  "keep": 10,
  "retentionDays": 30
}
```

| Field | Meaning |
|---|---|
| `kind` | `pin` (a person retained the run, stored), `environment`, `environment_keep` (one of the older releases the environment keeps, ADR 0061), `redeploy_source` (a redeploy run made before 2026-12-09 reads it), `pinned_resource` and `recent` (derived, never stored) |
| `id` | The pin's id, for `DELETE`. `null` on a derived lease |
| `holder` | Who holds it: the user's name, the environment, the pipeline, or `#N` for the run that holds it |
| `holderRunId` | The id of the run that holds a `redeploy_source` or `pinned_resource` lease, only when the caller may view that run (`runs.view` in its project, and at Own a run that is theirs). `null` otherwise; `holder` is then `""` and the `label` says `Source of a redeploy` or `Pinned as a resource by another run`, without its number |
| `label` | The sentence the UI shows: `Retained by <user>`, `Deployed to <environment>`, `One of the N newest releases to <environment>`, `Source of redeploy #N`, `Pinned as a resource by run #N`, `One of the N newest successful runs of <pipeline>` (`The newest successful run of <pipeline>` when `keep` is 1) |
| `note`, `createdAt`, `createdBy`, `createdByUserId` | A pin's note (left out when empty), creation time, the user's display name, else user name, and the user's id. Display names are not unique, so the UI finds the caller's own pin by `createdByUserId`. `null` on a derived lease |
| `releasable` | `true` on a pin the caller may release ([below](#delete-apirunsidleasesleaseid)). Always `false` on a derived lease |
| `retained` | `true` when `items` is not empty |
| `keep`, `retentionDays` | The artifact kept-runs count and retention window (admin settings, Data retention defaults; built-in default 10 runs, 30 days) |

Items come in priority order: pins (oldest first), `environment`, `environment_keep`, `redeploy_source`, `pinned_resource`, `recent`. The UI shows the first as the retention banner. The derived kinds are computed by the same query that the retention pruner uses ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#retention-leases)), so this list cannot disagree with what the pruner does.

### POST /api/runs/{id}/leases

Permission: `runs.retain` in the run's project (since M14e). Retains the run: creates a pin for the caller. A caller who cannot see the run gets `404 not_found`; one who holds `runs.retain` only at Own on a run that is not theirs gets `403 own_scope`.

```json
{"note": "Release candidate"}
```

| Field | Rule |
|---|---|
| `note` | Optional, at most 200 characters |

Response `201 Created` with the pin, in the shape of a [lease item](#get-apirunsidleases). A caller holds one pin per run: a repeat answers `200 OK` with the pin they already have, changes nothing and writes no audit row. A pin never expires; its creator, or a holder of `runs.retain` at All, releases it.

| Case | Response |
|---|---|
| The run is not completed | `409 conflict`: only a finished run can be retained |
| The run's pipeline already holds 100 pins | `409 too_many_pins`. Release one first. The count and the insert run under a lock of the pipeline, so racing requests cannot pass it |
| `note` over 200 characters | `400 bad_request` |

Audited as `run.retain`, with the project, pipeline, run number, `leaseId` and `note`.

### DELETE /api/runs/{id}/leases/{leaseId}

Permission: `runs.retain` in the run's project (since M14e). Releases a pin. Request body: none. Response `204 No Content`. The pin's creator may release it, and so may a holder of `runs.retain` at All. A holder at Own releases only their own pin, on a run that is theirs. Anyone else gets `403 own_scope`. A lease id that is not a pin of this run, such as a derived lease, is `404 not_found`. Releasing the last pin does not prune anything at once: the run is then kept or pruned by the other leases and the age rule.

Audited as `run.release`, with the project, pipeline, run number, `leaseId` and `kind`.

### GET /api/runs/{id}/artifacts/{name}/download

Permission: `runs.view` in the run's project. Redirects (`302 Found`, `Cache-Control: no-store`) to a presigned `GET` URL of the object store, valid for 15 minutes, so the browser downloads from the bucket and no byte goes through the server. The download is saved as the original file name for an artifact that was published as a single file (`dev-build.zip`), and as `<name>.tar.gz` for a folder. The store sends that name in `Content-Disposition`. A run the caller cannot see, an unknown name and a pruned artifact are `404 not_found`; a caller without the permission gets `403 forbidden`. The route writes no audit row.

### GET /api/runs/{id}/tests

Permission: `runs.view` in the run's project, as for the run's logs; under Own scope only a run the caller may read (since the fifth Tier 2 batch, ADR 0028). Returns the test runs and coverage summaries the run's jobs published, for the run page's **Tests** tab. A test run comes without its failed cases; [the next route](#get-apirunsidteststestrunid) reads them. The agent sends them through the agent protocol's [tests route](agent-protocol.md#post-dispatchesidtests).

```json
{
  "runId": 4812,
  "testRuns": [
    {"id": 31, "dispatchId": 90211, "stage": "Build", "job": "test", "instance": "linux", "attempt": 1, "stepSeq": 3,
     "title": "unit", "format": "JUnit", "platform": "x64", "configuration": "Release",
     "passed": 412, "failed": 2, "skipped": 5, "durationMs": 81234, "artifact": "TestResults_90211_3_J4ZQX2M7",
     "createdAt": "2026-10-28T09:14:02Z"}
  ],
  "coverage": [
    {"id": 7, "dispatchId": 90211, "stage": "Build", "job": "test", "instance": "linux", "attempt": 1, "stepSeq": 4,
     "format": "Cobertura", "files": 1, "linesCovered": 1070, "linesTotal": 1300, "branchesCovered": 110, "branchesTotal": 180,
     "artifact": "Coverage_90211_4_Q7M2ABCD", "createdAt": "2026-10-28T09:14:05Z"}
  ],
  "truncated": false
}
```

| Field | Meaning |
|---|---|
| `dispatchId`, `stepSeq` | The dispatch and step that published it; the timeline's dispatch and step records name them |
| `stage`, `job`, `instance`, `attempt` | The stage, job, matrix leg or parallel slot, and stage attempt of the dispatch. Every attempt of the run is listed; a rerun's results carry a higher `attempt` |
| `skipped` | Every test that neither passed nor failed |
| `artifact` | The run's artifact that holds the result files or the coverage reports, `""` when the step attached none |
| `truncated` | `true` when the run holds more than 1,000 test runs or 1,000 coverage summaries; the first 1,000 of each are listed |

Items come in dispatch, step and publish order. A run without results answers empty arrays. A dispatch whose logs retention purged has no results left ([agent-protocol.md](agent-protocol.md#post-dispatchesidtests)). An unknown run, or one the caller cannot read, is `404 not_found`.

### GET /api/runs/{id}/tests/{testRunId}

Permission: as above. Returns the failed cases one test run of the run kept, at most 50, in the order the result files list them:

```json
{"id": 31, "failures": [{"name": "divides", "class": "calc.CalcTest", "message": "expected 2 but was 3", "stack": "at calc.CalcTest.divides(CalcTest.java:12)", "durationMs": 20}]}
```

`message` is at most 4 KiB and `stack` at most 8 KiB, both masked. A test run that is not one of this run's is `404 not_found`.

## Logs

### GET /api/dispatches/{id}/logs

Permission: `runs.view` in the project of the dispatch's run. Stored log lines of one dispatch, as its agent masked them and the server masked them again before storing them, in step and line order. A dispatch that does not exist, has no run, or belongs to a run the caller cannot see is `404 not_found`. A substring or another encoding of a secret is not masked (TD-03).

Paginated as in [Pagination](#pagination), with other limits: `limit` defaults to 1,000 and a value above 5,000 is treated as 5,000. A `limit` that is not a whole number from 1, or a cursor the server did not issue, is `400 bad_request`. Since M14e a cursor may name step 0, the job's `Initialize job` step, and the lines of a job run by the newer agent start there. `nextCursor` is set when the page is full, so the last page can be followed by an empty one. Lines a running dispatch stores later appear after the cursor, so a client can poll with its last cursor.

```http
GET /api/dispatches/90211/logs?limit=1000
```

```json
{
  "items": [
    {"stepSeq": 3, "lineNo": 1, "ts": "2026-10-20T08:41:02.120Z", "text": "##[section]Deploy to IIS"},
    {"stepSeq": 3, "lineNo": 2, "ts": "2026-10-20T08:41:02.311Z", "text": "Stopping app pool MyProdDotNetApp"}
  ],
  "nextCursor": "eyJzIjozLCJsIjoyfQ"
}
```

| Field | Meaning |
|---|---|
| `stepSeq` | The step's `seq` in the [run timeline](#get-apirunsidtimeline) |
| `lineNo` | The line's number in its step, from 1 |
| `ts` | The time the agent gave the line, in UTC with milliseconds |
| `text` | The masked line, cut to 32 KiB. NUL characters read as U+FFFD |

| Query | Rule |
|---|---|
| `step` | Optional (since M14e). Only the lines of that step, from line `cursor`'s `l` on. A whole number from 0, else `400 bad_request`. A step with no lines gives an empty page |
| `step` and `q` | With `q`, the answer is a search of that step, not a page ([below](#searching-a-step)) |
| `format=raw` | A plain text download instead of JSON ([below](#raw-download)). Any other value of `format` is `400 bad_request` |
| `ts` | With `format=raw`, `ts=1` puts each line's time before it |
| `stream` | `1` selects the live stream ([below](#get-apidispatchesidlogsstream1-sse)) |

Seq 0 is `Initialize job` and seq `steps+1` is `Finalize job`; both are ordinary steps in the log. `GET /api/runs/{id}/timeline` names every step.

#### Searching a step

`GET /api/dispatches/{id}/logs?step=3&q=error` returns the numbers of the lines of step 3 whose text holds `q`, in any letter case, instead of a page:

```json
{"step": 3, "lines": [12, 40, 41], "more": false}
```

At most 200 line numbers come back, and `more` is `true` when other lines match. The UI then jumps to a line with the page route. `q` is at most 200 bytes, needs `step` and must be valid UTF-8 without NUL (the database cannot hold either), else `400 bad_request`. A search runs under a 2 s database limit; one that takes longer is `422 unprocessable` (TD-121).

#### Raw download

`GET /api/dispatches/{id}/logs?format=raw` answers `200` with `Content-Type: text/plain; charset=utf-8`, `Content-Disposition: attachment; filename="dispatch-90211.log"` (`dispatch-90211-step-3.log` with `step=3`) and `Cache-Control: no-store`: the masked lines in step and line order, one per line, with no JSON. With `ts=1` each line starts with its time as RFC 3339 with nanoseconds and a space. The server reads 1,000 lines at a time and never holds more than one page. The permission and the Own rules are the paged route's. A failure after the first byte ends the download without a JSON body.

A dispatch stores at most 1,000,000 lines; the server refuses lines past that cap ([agent-protocol.md](agent-protocol.md#job-report-answers)). The server deletes a dispatch's lines when the log retention window has passed since it finished: the admin setting ([PUT /api/retention/logs](#put-apiretentionlogs)), else `MZ_LOG_RETENTION_DAYS` (default 30, [../configuration.md](../configuration.md#server)); after that the route returns an empty page.

### GET /api/dispatches/{id}/logs?stream=1 (SSE)

Permission: `runs.view` in the project of the dispatch's run, as for the paged route. A Server-Sent Events stream of the dispatch's log: every stored line, then new lines while the dispatch runs (since M14, ADR 0021). The route's gates run first, so a missing session is a JSON `401` and an unreadable dispatch a JSON `404` before any stream byte.

```http
GET /api/dispatches/90211/logs?stream=1&after=3:40
Accept: text/event-stream
```

```http
HTTP/1.1 200 OK
Content-Type: text/event-stream
Cache-Control: no-store
X-Accel-Buffering: no
```

The event format is settled:

```
retry: 2000

event: log
id: 3:41
data: {"stepSeq":3,"lineNo":41,"ts":"2026-10-20T08:41:09.002Z","text":"Expanding package to D:\\sites\\MyProdDotNetApp"}

event: step
data: {"seq":3,"name":"Deploy to IIS","status":"completed","result":"Succeeded"}

: keepalive

event: end
data: {"status":"completed","result":"Succeeded"}
```

| Event | Data |
|---|---|
| `retry: 2000` | First, once: the browser waits 2 s before it reconnects on its own |
| `log` | One masked line, the same object as an item of the paged route. `id` is `<stepSeq>:<lineNo>`, and `<stepSeq>` is 0 for `Initialize job` and `steps+1` for `Finalize job` |
| `step` | A step record: `seq`, `name`, `kind` (since M14e), `status`, and `result`, left out while the step runs. Sent for every step on the first poll, so a reconnect gets the current states, then whenever a record changes. It has no `id`, so the last event id stays on the last line |
| `: keepalive` | A comment after 15 s without an event, so a proxy keeps the connection open |
| `end` | The dispatch is final; `result` is its result. Sent after every stored line. The server then closes the stream |

How it runs:

- **Resume.** The stream starts after `Last-Event-ID`, which a browser's `EventSource` sends on its own reconnects, else after `?after=<stepSeq>:<lineNo>`, for a new `EventSource`, which cannot set the header. The header wins. A malformed value of either is `400 bad_request`: `Last-Event-ID and after must be <stepSeq>:<lineNo>`. The resume key is the table's primary key, so any replica serves a reconnect with no repeated and no missing line.
- **Polling.** Each stream reads the dispatch state and step records, then the lines after its position 200 at a time, once a second (TD-86). A line can take up to about 2.2 s to arrive. A stream holds no database connection between polls.
- **Lifetime.** The server ends a stream after 5 minutes without `end`, and at shutdown. The client reconnects with `?after=` through the normal gates, which bounds how long a revoked session can read a log.
- **Cap.** Each replica allows 1,000 open streams, with no per-user cap (TD-87). Above that the answer is `503 unavailable`: `this server has too many open log streams; retry in 5 s`. Retry after 5 s with `?after=`.
- **Errors after the first byte** end the stream without a JSON body; the server logs them. Each write has a 10 s deadline.

A completed dispatch also streams: every stored line, its step records and `end`. The web UI reads a completed dispatch through the paged route instead.

Differences from the proposal in [../web-ui.md](../web-ui.md#16-api-additions-this-ui-needs) and earlier versions of this page: the `step` event carries `name`, `?after=` resumes a new stream, and `retry`, the keepalive, the 5-minute lifetime and the `503` cap are new.

## Approvals

An approval is created by a stage's environment `approval` check (`kind: environment`) or by a `ManualApproval@1` or `ManualPause@1` step of a `pool: server` job (`kind: manual`). Both kinds are listed and decided through these routes; approving a pause resumes it.

An approval is the caller's own when they requested its run or are listed as its approver, by username or by a role they hold globally or in the run's project. At `approvals.view` Own, other approvals do not exist for the caller.

### GET /api/approvals

Permission: `approvals.view`. The approvals of runs in the projects where the caller holds `approvals.view`, newest first; at Own, only the caller's own approvals. Paginated (`limit`, `cursor`).

| Query | Rule |
|---|---|
| `status` | Optional. `pending`, `approved`, `rejected`, `expired` or `canceled`; without it every status is listed. Another value is `400 bad_request` |
| `runId` | Optional (since M14b). Only that run's approvals, of every status unless `status` is given, each with its `decisions`. The run page reads it. A run that does not exist, a value that is not a number, or a run the caller cannot see under `runs.view` is `404 not_found` |
| `decidable` | Optional (since M14b). `true` lists only the pending approvals the caller can decide now (`canApprove` `true`) across the projects they see, oldest first. It sets `status` to `pending`. The Dashboard reads it. Any other value is ignored |

The Own filter and `decidable=true` keep or drop items after the page is read, so a page can come back with fewer than `limit` items, or none, while `nextCursor` is not `null`. Keep paging until `nextCursor` is `null` (TD-92).

```json
{
  "items": [
    {
      "id": 512,
      "kind": "environment",
      "project": "platform",
      "runId": 1234,
      "buildNumber": "20261020.3",
      "pipeline": "dotnet-iis-app",
      "stage": "Deploy_production",
      "stageAttempt": 1,
      "environment": "production",
      "status": "pending",
      "isRedeploy": false,
      "sourceBranch": "refs/heads/main",
      "requestedBy": "dev.tan",
      "requestedAt": "2026-10-20T08:40:02Z",
      "expiresAt": "2026-10-21T08:40:02Z",
      "minApprovals": 1,
      "approvals": 0,
      "instructions": "Check the change ticket before releasing to production.",
      "canApprove": false,
      "cannotApproveReason": "requester"
    }
  ],
  "nextCursor": null
}
```

There is no `project` filter and no route that reads a single approval; a client filters on the items' `project`, or reads one run's approvals with `runId` (TD-81).

| Field | Meaning |
|---|---|
| `kind` | `environment` for an environment check's approval, `secureFile` for a secure file check's, `manual` for a `ManualApproval@1` or `ManualPause@1` step's |
| `task` | A manual approval's step task (after v1): `ManualApproval` or `ManualPause`. A `ManualPause` approval has no approvers: any holder of `approvals.decide` in the run's project may decide it, the requester included. Left out for an environment approval |
| `stageAttempt` | The attempt of the stage the approval was asked for (since M14e). A rerun of a gated stage asks again, as a new approval with a higher `stageAttempt`; the earlier ones stay in the list ([../environments-and-approvals.md](../environments-and-approvals.md#reruns)) |
| `environment`, `secureFile`, `job` | The environment of an `environment` approval, the secure file of a `secureFile` one (its name when the approval was asked, if the file is gone), or the job of a `manual` one. The others are left out |
| `status` | `pending`, `approved`, `rejected`, `expired`, or `canceled` (the run was canceled, `runLatest` canceled it, the check was removed, or its stage completed) |
| `requestedBy` | The run's requester: the user who queued it by hand. `null` for a run started by a trigger (TD-59) |
| `requestedAt`, `expiresAt` | When the approval was created, and when it expires: `timeoutMinutes` after creation for an environment approval; the step's timeout, capped by the job's, for a manual one |
| `minApprovals`, `approvals` | Approves needed and approves given. A manual approval needs 1 |
| `instructions` | The check's or the step's `instructions` |
| `notifyUsers` | A manual approval's `notifyUsers` input, or a pause's `emailRecipients`, shown as given. Nothing is sent. Left out for an environment approval |
| `decisions` | Only with `runId`, and on the approve and reject answers: each decision's `user`, `decision` (`approve` or `reject`), `comment` and `at`. Left out when there are none |
| `canApprove` | `true` when the caller may approve or reject it now: the same check as the approve call, so the two cannot disagree (since M14). A decision made after the list was read turns a `true` into the call's `409` |
| `cannotApproveReason` | Why `canApprove` is `false`, as the first rule the call would refuse, in its order: `not_pending` (not pending, past `expiresAt`, or its run was asked to cancel), `no_permission` (an environment or secure file approval, or a `ManualPause` one, without `approvals.decide` in the run's project), `not_approver` (not in the approver roles or users), `requester` (the caller requested the run and self-approval is off), `already_decided`. Left out when `canApprove` is `true` |

### POST /api/approvals/{id}/approve

Permission: the route needs `approvals.view`; the handler then applies the rules of the approval's kind. A caller who cannot see the approval, because they lack `approvals.view` in the run's project or hold it at Own and the approval is not theirs, gets `404 not_found`. See [../environments-and-approvals.md](../environments-and-approvals.md#5-who-can-approve) and [../tasks/ManualApproval.md](../tasks/ManualApproval.md).

```json
{"comment": "CAB-2291 approved. Releasing 20261020.3."}
```

Response `200 OK` with the approval, as in the list, and its decisions:

```json
{
  "id": 512,
  "kind": "environment",
  "project": "platform",
  "runId": 1234,
  "stage": "Deploy_production",
  "environment": "production",
  "status": "approved",
  "minApprovals": 1,
  "approvals": 1,
  "decisions": [
    {"user": "rm.ong", "decision": "approve", "comment": "CAB-2291 approved. Releasing 20261020.3.",
     "at": "2026-10-20T09:12:44Z"}
  ]
}
```

The example shows some of the fields. The answer also carries `canApprove`, always `false` for the caller who just decided, with `cannotApproveReason` `not_pending` when the decision closed the approval, else `already_decided`. Errors, in the order they are checked:

| Case | Response |
|---|---|
| Unknown approval, or one the caller cannot see | `404 not_found` |
| A reject without a comment | `400 bad_request` |
| The approval is not pending, is past `expiresAt`, or its run was asked to cancel | `409 conflict`, for example `approval 512 is approved`, `approval 512 has expired` or `run 1234 was asked to cancel, so approval 512 can no longer be decided` |
| Environment approval: no `approvals.decide` in the run's project (Developer, Viewer) | `403 forbidden` |
| Environment approval: none of the roles the caller holds globally or in the run's project is in `approverRoles`, and their username is not in `approverUsers` | `403 forbidden` |
| Manual approval: no `approvals.decide` and not in `approvers` | `403 forbidden` |
| Caller requested the run, `allowRequester: false` | `409 conflict`: `{"error":{"code":"conflict","message":"self-approval is not allowed for this environment"}}` |
| Manual approval: caller requested the run, `allowApproversToApproveTheirOwnRuns: false` | `409 conflict`: `self-approval is not allowed for this step` |
| Caller already decided | `409 conflict` |

Each decision is audited as `approval.approve` or `approval.reject`, each refusal as `access.denied`. The approval becomes `approved` when the approves reach `minApprovals`; the scheduler acts on it within about 2 s.

### POST /api/approvals/{id}/reject

Same permission and rules; the comment is required. One reject makes the approval `rejected`, whatever approves came before: an environment approval's stage and run fail, and a `ManualApproval@1` or `ManualPause@1` step fails.

```json
{"comment": "CAB-2291 not approved yet."}
```

Response `200 OK` with `"status": "rejected"`.

## Environments

An environment belongs to a project, so its permissions are judged in that project. A caller who cannot see an environment under `environments.view` gets `404 not_found` for it, as if it did not exist; at Own, the caller sees only the environments they created. `{id}` is the environment's numeric id; anything else is `404`.

### GET /api/environments

Permission: `environments.view`, globally or in some project. The environments the caller sees, in the projects where they hold `environments.view`. Paginated, in id order. `?project=` (since M14b) lists only that project's environments.

```json
{"items": [{"id": 7, "project": "platform", "name": "production", "position": 2, "production": true, "keepReleases": null,
            "resources": 12, "createdAt": "2026-10-20T08:40:02Z",
            "lastDeployment": {"id": 905, "runId": 1180, "buildNumber": "20261018.1", "sourceMessage": "Fix login redirect",
                               "pipeline": "dotnet-iis-app", "stage": "Deploy_production", "job": "DeployIIS",
                               "status": "completed", "result": "Succeeded", "requestedBy": "lee.release",
                               "startedAt": "2026-10-18T14:00:05Z", "finishedAt": "2026-10-18T14:21:30Z"}}],
 "nextCursor": null}
```

`position` (since 2026-11-23) is an integer from 1: the environment's place in its project's delivery path. Two environments of a project may share one. The list stays in **id** order, because the page's cursor is the id, so a client that draws the path sorts the items it got by `(position, id)`. `production` (since 2026-11-23) is a boolean: a deploy to this environment is a production deploy, which is what the Dashboard's production deploys figure counts ([GET /api/runs/stats](#get-apirunsstats)). A project may have several production environments, for regional ones. `keepReleases` is how many of the newest passing releases of each pipeline to this environment keep their artifacts and logs (ADR 0061), 0 to 1000; `null` inherits `keepProdReleases` of the [retention policy](#retention) on a production environment, and keeps only the current release on any other.

`resources` counts the environment's resources. `lastDeployment` (since M14b) is the newest deployment to the environment of a run the caller sees under `runs.view`, as an item of [GET /api/environments/{id}/deployments](#get-apienvironmentsiddeployments), or `null` when there is none. There is no count of checks; the checks route lists them.

### POST /api/environments

Permission: `environments.create` in the project. The caller becomes the environment's creator, so it is theirs at Own.

```json
{"name": "production", "project": "platform", "production": true}
```

A name follows the project name rule: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It keeps the case typed and is unique in its project without regard to case. `production` (since 2026-11-23) is optional and `false` by default: a deploy to this environment is a production deploy, and a project may have several such environments. `position` is **not** accepted — the server appends the environment to the end of its project's delivery path, since at creation there is nothing to place it against, and a body that carries one is `400 bad_request`; [PUT /api/projects/{p}/environments/order](#put-apiprojectspenvironmentsorder) moves it afterwards.

Response `201 Created` with the environment, carrying its `position` and `production` and `lastDeployment` `null`. Errors: `400 bad_request` (name, or an unexpected field such as `position`), `403 forbidden` (the caller holds `environments.view` in the project but not `environments.create`), `404 not_found` (no such project, or one where the caller holds no `environments.view`), `409 conflict` (the name exists in the project in any case; names ignore case). Audited as `environment.create`, whose details carry `project`, `name`, `position` and `production`.

### PATCH /api/environments/{id}

Permission: `environments.edit` in the environment's project (since 2026-11-23); at Own, only on an environment the caller created (else `403 own_scope`). Sets the environment's `production` flag, its `keepReleases`, or both; a field left out keeps its value.

```json
{"production": true, "keepReleases": 5}
```

A body with neither field, or with any other field, is `400 bad_request`. `keepReleases` is a whole number from 0 to 1000, or `null` to inherit ([GET /api/environments](#get-apienvironments)). The `production` flag is what the Dashboard's production deploys figure is counted by, and migration 0039 could only guess it from the name, so a project whose production environment is called `prod-eu`, `release` or anything in another language sets it here. Several environments of one project may carry it, and this route never clears it on the others. An environment's name does not change, and its `position` moves through [PUT /api/projects/{p}/environments/order](#put-apiprojectspenvironmentsorder), which takes the whole path at once.

Response `200 OK` with the environment as [GET /api/environments](#get-apienvironments) returns it, `lastDeployment` `null`. Errors: `400 bad_request`, `403 forbidden`, `404 not_found` (no such environment, or one the caller cannot see). Audited as `environment.update`, whose details carry `project`, `name`, `production` and `keepReleases`.

### DELETE /api/environments/{id}

**Approval:** when this kind of delete needs approval, the answer is `202` with an [approval request](#approval-requests) and nothing is deleted yet.

Permission: `environments.delete` in the environment's project (since 2026-12-08); at Own, only on an environment the caller created (else `403 own_scope`). Removes the environment.

A plain delete removes an environment that has no resources. One that still has resources is refused with `409 environment_in_use`, naming the count; delete it with `?force=true` and a body that names it to detach them:

```json
{"confirm": "staging"}
```

`confirm` must equal the environment name exactly, or the request is `400 confirm_mismatch`. A force delete detaches the environment's resources — each agent stays in its pool and rejoins only when it re-registers with the environment — and removes the environment's checks.

Neither a plain nor a force delete removes an environment with a **live deployment** or with **approval history**; these are reported even with `force`:

| Code | Status | Meaning |
|---|---|---|
| `active_deployment` | 409 | A queued or running deployment job targets it; cancel it or wait until it finishes, then delete it |
| `environment_locked` | 409 | A deployment holds its exclusive lock or waits on it; wait until it finishes |
| `approval_history` | 409 | A past deployment left an approval record, which pins the environment, so it cannot be deleted |

Deployment history itself survives: a run records its environment by name as text, so past runs and the deployments views read the same after the environment is gone, and a new environment of the same name inherits that history.

Response `204 No Content`. Errors: `400` (`bad_request`, `confirm_mismatch`), `403 forbidden` (`own_scope` included), `404 not_found` (no such environment, or one the caller cannot see), `409` (the codes above and `environment_in_use`). Audited as `environment.delete`, whose details carry `project`, `name`, `force` and the `resources` and `checks` counts.

### PUT /api/projects/{p}/environments/order

Permission: `environments.edit` in project `{p}` (since 2026-11-23). Renumbers the project's delivery path: the environments take `position` 1, 2, 3… in the order their ids are listed. One transaction applies the whole list, so no reader ever sees half a reorder. At Own the reorder is refused with `403 own_scope`: the whole path moves at once, so there is no single environment to own.

```json
{"ids": [12, 7, 9]}
```

The list must name **each** of the project's environments exactly once. A partial list, a duplicate id, an id of another project, an empty list and a missing `ids` are each `400 bad_request`, and nothing is written: the environments a partial list left out would keep positions that mean nothing beside the new ones.

Response `204 No Content`; the caller already knows the order it sent. Errors: `400 bad_request`, `403 forbidden` (`own_scope` included), `404 not_found` (no such project, or one where the caller holds no `environments.view`). Audited as `environment.reorder` on the project, whose details carry `project` and the `ids` in their new order.

### GET /api/environments/{id}/checks

Permission: `environments.view` in the environment's project. Returns the checks in their stored order, `ordinal` from 1, each config as the server normalized it.

```json
[
  {"id": 21, "ordinal": 1, "kind": "branch_control", "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}},
  {"id": 22, "ordinal": 2, "kind": "required_template", "config": {"repository": "platform/pipeline-templates", "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}},
  {"id": 23, "ordinal": 3, "kind": "approval", "config": {"approverRoles": ["release_manager", "admin"], "minApprovals": 1, "allowRequester": false, "timeoutMinutes": 1440, "instructions": "Check the change ticket before releasing to production."}},
  {"id": 24, "ordinal": 4, "kind": "exclusive_lock", "config": {}}
]
```

### POST /api/environments/{id}/checks

Permission: `environments.checks.edit` in the environment's project; at Own, only on an environment the caller created (else `403 own_scope`). The body is the ordered list of checks; it replaces the whole list, and array position becomes `ordinal`. `[]` removes every check.

```json
[
  {"kind": "branch_control",    "config": {"allowedBranches": ["refs/heads/main", "refs/heads/release/*"]}},
  {"kind": "required_template", "config": {"repository": "platform/pipeline-templates",
                                           "paths": ["pipelines/dotnet-iis.yml"], "refs": ["refs/tags/v*"]}},
  {"kind": "approval",          "config": {"approverRoles": ["release_manager", "admin"],
                                           "minApprovals": 1, "allowRequester": false,
                                           "timeoutMinutes": 1440,
                                           "instructions": "Check the change ticket before releasing to production."}},
  {"kind": "exclusive_lock",    "config": {}}
]
```

Response `200 OK` with the stored list. The server fills the approval defaults (`minApprovals` 1, `allowRequester` false, `timeoutMinutes` 1440) and writes a `branch_control` entry without `refs/` as `refs/heads/<entry>`. Error: `422 unprocessable`, with the stored list unchanged, for an unknown `kind`, a `config` that breaks its kind's schema or has an unknown field, two checks of one kind, an `approval` with no `approverRoles` and no `approverUsers`, an `approverRoles` entry that names no role, an `approverUsers` entry that names no user, or `timeoutMinutes` outside 1 to 43200. Since roles can be created and deleted (M14b), `approverRoles` is checked against the roles that exist when the list is saved, and a role that an approval check names cannot be deleted ([DELETE /api/roles/{id}](#apiroles)). Every validation error here is `422`, a role id included; the M14b plan's R30 said `400` for an unknown role, but the checks contract stays `422`. Audited as `environment.checks.update` with the old and the new list. Config schemas: [../environments-and-approvals.md](../environments-and-approvals.md#3-checks).

### GET /api/environments/{id}/repositories

Permission: `environments.checks.edit` in the environment's project, at Own only on an environment the caller created, and the connection the query names must be in the same project and visible under `connections.view` (at Own, one the caller created). The Branch control picker browses with it, so the refs a check allows are chosen from the repositories a connection can see instead of typed from memory. `connection` is the connection's name and is required (`400 bad_request` without it); a connection the caller cannot see, or one of another project, is `404 not_found`.

The query, the answer and the errors are those of [GET /api/connections/{id}/repositories](#get-apiconnectionsidrepositories), including `listable: false` for a kind with no list API, and the two share one limit of 30 list calls a minute per user.

### POST /api/environments/{id}/branches

Permission: that of [GET /api/environments/{id}/repositories](#get-apienvironmentsidrepositories) above. Answers the branches of one repository of the connection, read with `git ls-remote` and without a clone, so the repository need not have been used before. It writes nothing and pins nothing. Body:

```json
{"connection": "app-repos", "repo": "platform/orders-api"}
```

```json
{"defaultBranch": "main", "branches": ["main", "release/1.0"], "truncated": false}
```

`branches` holds up to 50 short names, sorted, the default branch always among them, and `truncated` is `true` when the repository has more: a `release/*` branch can fall past the cut, and the picker then says so, since the textarea still takes a ref or a pattern the picker does not reach. The default branch is the one the host's HEAD names; when it names none, `main`, then `master`, then the first branch. An empty repository answers `""` and `[]`.

| Status | When |
|---|---|
| `400 bad_request` | No `connection` or no `repo`, or a `repo` that is not a valid repository path |
| `404 not_found` | No such environment, one the caller cannot see, or the project has no such connection |
| `422 unprocessable` | The connection is not a git kind, or the repository cannot be read, a host that does not answer included |
| `429 rate_limited` | The same limit as [POST /api/projects/{p}/pipeline-checks](#post-apiprojectsppipeline-checks): 60 calls a minute per user that reach the git host, and 4 at once on one replica |

### GET /api/environments/{id}/resources

Permission: `environments.view` in the environment's project. Paginated, in id order.

```json
{
  "items": [
    {"id": 31, "kind": "agent", "name": "web-01", "agentId": 57, "agentStatus": "idle", "enabled": true, "tags": ["iis", "web"]},
    {"id": 34, "kind": "agent", "name": "web-04", "agentId": 60, "agentStatus": "offline", "enabled": true, "tags": ["iis", "web"]},
    {"id": 40, "kind": "pool", "name": "linux-web", "agentId": 0, "agentStatus": "", "enabled": false, "tags": [],
     "poolId": 4, "pool": "linux-web", "agents": 6, "onlineAgents": 5}
  ],
  "nextCursor": null
}
```

A resource is an agent or a pool. `kind` says which: `agent` or `pool`.

- An **agent** resource is the agent's membership in the environment, created when the agent registers. `name` is the agent's name. `agentStatus` is the agent's `status` (`idle`, `busy`, `offline` or `disabled`, as in [GET /api/agents](#get-apiagents)) and `enabled` its enabled flag.
- A **pool** resource is a whole pool, added with [POST /api/environments/{id}/resources](#post-apienvironmentsidresources). `name` is the pool's name, `poolId` and `pool` name the pool, `agents` counts its agents and `onlineAgents` the ones online. Its `tags` are always empty: each agent carries the tags it registered with, listed by [GET …/agents](#get-apienvironmentsidresourcesresourceidagents). A pool item has `agentId` `0`, `agentStatus` `""` and `enabled` `false`; an agent item has none of the pool keys.

`name` is unique in the environment ignoring case, across both kinds.

### POST /api/environments/{id}/resources

Permission: `environments.resources.edit` in the environment's project **and** `environments.pools.add`, global role; at Own, only on an environment the caller created. Adds a pool to the environment as a resource, so a deployment with `resourceType: pool` reaches its agents ([../environments-and-approvals.md](../environments-and-approvals.md#pool-resources)). Both permissions are needed because the pool's agents are then barred from fork runs of other environments, in every project.

```json
{"poolId": 4}
```

`poolId` is required. There are no tags to send: a pool's agents carry the tags they registered with. The resource is named after the pool. Response `201 Created` with the resource, as an item of [GET /api/environments/{id}/resources](#get-apienvironmentsidresources).

| Status | When |
|---|---|
| `400 bad_request` | No `poolId`, or an unexpected field |
| `403 forbidden` | The caller lacks one of the two permissions |
| `404 not_found` | No such environment, one the caller cannot see, or no such pool |
| `409 conflict` | The pool is already a resource of the environment (`pool "linux-web" is already a resource of this environment`), an agent of the pool is already a resource of the environment itself (`pool "linux-web" has agents that are already resources of this environment: web-01; remove them first`), or another resource has its name (`this environment already has a resource named "linux-web"`) |

Audited as `environment.resource.add`. Agents register into an environment as before; there is no route to add one agent.

### PATCH /api/environments/{id}/resources/{resourceId}

Permission: `environments.resources.edit` in the environment's project; at Own, only on an environment the caller created. Replaces the tags of an agent resource. They apply to `virtualMachine` targets in this environment only.

```json
{"tags": ["iis", "web", "eu"]}
```

`tags` is required. Tags are trimmed; empty tags and repeats (ignoring case) are dropped. A tag that is `none`, starts with `!` or contains `,` or `$(` is `400 bad_request`, because no deployment could select it. Response `200 OK` with the resource. A pool resource is `409 conflict`: it has no tags, and its agents' tags are set only by their registration. An unknown resource is `404 not_found`. Audited as `environment.resource.update`.

### DELETE /api/environments/{id}/resources/{resourceId}

Permission: `environments.resources.edit` in the environment's project; at Own, only on an environment the caller created. Removes the resource from the environment. The agent stays in its pool, and joins again only when it re-registers with that environment. The pool of a removed pool resource and its agents stay, and the agents keep their tags. Response `204 No Content`. Audited as `environment.resource.remove`.

### GET /api/environments/{id}/resources/{resourceId}/agents

Permission: `environments.view` in the environment's project. The agents of a pool resource, by name, each with the tags it registered with. Not paginated: `nextCursor` is always `null`.

```json
{
  "items": [
    {"agentId": 61, "name": "lnx-01", "state": "idle", "enabled": true, "tags": ["web"]},
    {"agentId": 63, "name": "lnx-03", "state": "offline", "enabled": true, "tags": []}
  ],
  "nextCursor": null
}
```

`state` is the agent's `status`, as `agentStatus` above. `tags` are the tags a deployment with `resourceType: pool` selects the agent by, the same in every environment. A resource that is not a pool resource of the environment is `404 not_found`.

### GET /api/environments/{id}/deployments

Permission: `environments.view` in the environment's project. The environment's Deployments tab (since M14b): the deployments to the environment of the runs the caller sees under `runs.view`, newest first. Paginated (`limit`, `cursor`, 50 a page by default).

```json
{
  "items": [
    {"id": 905, "runId": 1180, "buildNumber": "20261018.1", "sourceMessage": "Fix login redirect",
     "pipeline": "dotnet-iis-app", "stage": "Deploy_production", "job": "DeployIIS",
     "status": "completed", "result": "Succeeded", "requestedBy": "lee.release",
     "startedAt": "2026-10-18T14:00:05Z", "finishedAt": "2026-10-18T14:21:30Z", "attempt": 1}
  ],
  "nextCursor": "eyJpZCI6OTA1fQ"
}
```

| Field | Meaning |
|---|---|
| `id` | The deployment's id: the lowest id of its job instances. Deployments are ordered and paged by it |
| `runId`, `buildNumber`, `sourceMessage` | The run, its build number and its `sourceMessage` |
| `pipeline`, `stage`, `job` | The pipeline name, the stage and the deployment job's name |
| `status` | `completed` once every instance of the job is completed, else `running` |
| `result` | The worst result over the job's instances once completed, else `null` |
| `requestedBy` | The username of the run's requester, or `null` for a run started by a trigger |
| `startedAt`, `finishedAt` | When the first instance started, and when the last finished. `finishedAt` is `null` until the deployment is completed |
| `attempt` | The attempt of the stage that deployed (since M14e). A rerun of a deploying stage is a new deployment with a higher `attempt`; the earlier one stays in the history |
| `sourceBranch`, `sourceSha` | The run's branch and commit (since the deployment history, ADR 0038). A redeploy run carries its source's |
| `redeployOfRunId` | The source run of a redeploy run, whose artifacts and commit were deployed; `null` for any other run |
| `approvers` | The usernames that approved the environment's approval check of the stage, in the order they approved; `[]` when there was none |
| `artifacts` | The names of the artifacts deployed: the run's own, or the source run's for a redeploy; `[]` when it has none |

A deployment is one deployment job of one stage attempt of one run to this environment, with all its instances. Only jobs that started count. Job instances that a `failed` rerun carried over are not a deployment of the new attempt. The rows are grouped at read time (TD-95).

### GET /api/environments/{id}/current

Permission: `environments.view` in the environment's project (since the deployment history, ADR 0038). The version live in the environment, one entry per pipeline that has deployed there, in pipeline id order. It reads the cells that [`GET /api/projects/{p}/deployments/current`](#get-apiprojectspdeploymentscurrent) draws, so the two agree, and at Own it keeps only the entries whose live run is the caller's. Not paginated.

```json
{
  "items": [
    {"pipelineId": 12, "pipeline": "dotnet-iis-app",
     "live": {"runId": 1250, "buildNumber": "20261023.5", "sourceBranch": "refs/heads/main", "sourceSha": "9f1c2e7…",
              "requestedBy": "Ana Lim", "startedAt": "2026-10-23T09:02:11Z", "finishedAt": "2026-10-23T09:09:40Z",
              "isRedeploy": true, "redeployOfBuildNumber": "20261023.3"},
     "artifacts": ["drop"], "approvers": ["lee.release"],
     "mixed": null}
  ]
}
```

| Field | Meaning |
|---|---|
| `live` | The live run, as in `deployments/current` |
| `artifacts`, `approvers` | The artifact names the live run deployed (its source's for a redeploy), and who approved the environment check on the live run |
| `mixed` | For a VM environment whose targets run different builds: `{count, total, runId, buildNumber}`; else `null` |
| `undeployed` | How many targets have no passed deployment; left out when 0 |

### GET /api/environments/{id}/resources/{resourceId}/deployments

Permission: `environments.view` in the environment's project. The deployments that reached one resource, newest first: its started `lifecycle` dispatches, of the runs the caller sees under `runs.view`. Paginated (`limit`, `cursor`, 50 a page). The items have the shape of [`GET /api/environments/{id}/deployments`](#get-apienvironmentsiddeployments), except that `id` is the dispatch id, `status` is `completed` once the dispatch finished and `result` is that target's own. A resource that is not in the environment has an empty page; a malformed `resourceId` is `404 not_found`.

### GET /api/projects/{p}/deployments/current

Permission: `runs.view` in project `{p}`. At Own, the answer keeps only the cells whose live run is the caller's, and a `mixed` line only when its run is the caller's too; a pipeline with no such cell is left out. What is deployed where: per pipeline of the project and per environment, the run that is live there (since M14). The Dashboard's grid draws it ([../web-ui.md](../web-ui.md#whats-deployed-where)). Not paginated.

```json
{
  "environments": [{"id": 1, "name": "staging"}, {"id": 2, "name": "production"}],
  "items": [
    {"pipelineId": 12, "pipeline": "dotnet-iis-app", "cells": {
      "staging": {
        "live": {"runId": 1250, "buildNumber": "20261023.5", "sourceBranch": "refs/heads/main", "sourceSha": "9f1c2e7…",
                 "requestedBy": "Ana Lim", "startedAt": "2026-10-23T09:02:11Z", "finishedAt": "2026-10-23T09:09:40Z",
                 "isRedeploy": true, "redeployOfBuildNumber": "20261023.3"},
        "mixed": null},
      "production": {
        "live": {"runId": 1180, "buildNumber": "20261018.1", "sourceBranch": "refs/heads/main", "sourceSha": "a41d03b…",
                 "requestedBy": "Lee Release", "startedAt": "2026-10-18T14:00:05Z", "finishedAt": "2026-10-18T14:21:30Z",
                 "isRedeploy": false, "redeployOfBuildNumber": null},
        "mixed": {"count": 1, "total": 3, "runId": 1249, "buildNumber": "20261023.4"}}
    }}
  ]
}
```

| Field | Meaning |
|---|---|
| `environments` | The project's environments in `(position, id)` order, which is its delivery path (since 2026-11-23; it was creation order before). A client draws its columns in this order |
| `items` | One per pipeline of the project with a started deployment job, in pipeline id order. Its `cells` may be `{}` when nothing it deployed is live |
| `cells` | By environment name. An environment with nothing live is left out |
| `live` | The live run: `runId`, `buildNumber`, `sourceBranch`, `sourceSha`, `requestedBy`, `startedAt`, `finishedAt`, `isRedeploy`, and `redeployOfBuildNumber`, the source run's build number of a redeploy, else `null` |
| `mixed` | For VM targets that run different builds: the newest other build (`runId`, `buildNumber`), `count`, the targets that run it, and `total`, every target of the snapshot. `null` otherwise |
| `undeployed` | On a VM cell, how many targets have no passed deployment (below). Left out when 0 |

How the live run is chosen. The newest started deployment job of the pipeline to the environment, by start time, decides the kind of cell:

- **VM cell:** the job has a `targets` snapshot (`resourceType: virtualMachine` or `pool`; each agent of a pool resource is one target, matched by resource and agent name). Each target of the snapshots of that job's instances in that run runs the build of its newest lifecycle dispatch of this pipeline that ended `Succeeded` or `SucceededWithIssues`. `live` is the build most targets run, the newer on a tie. A target with no such dispatch, or whose resource was deleted, counts in `total` but never wins; `undeployed` (left out when 0) is how many such targets there are, so a cell never reads as fully deployed when one is not.
- **Pool cell:** any other job. `live` is the newest run whose started deployment jobs to the environment all ended `Succeeded` or `SucceededWithIssues`.

Every query stays inside the project: environments and resources match by the project's environment rows, never by name alone. A deployment job to an environment name the project has no row for is left out. Each call reads the project's whole deployment history (TD-88). Deploying, pending approval, waiting for the lock and the last failed attempt are not returned (TD-83).

Since M14e a deployment of a stage attempt that a rerun replaced still counts while it `Succeeded`, so the environment keeps naming what was deployed while the rerun waits for its approval or runs.

## Agents and pools

Pools and agents have no project, so their permissions are judged on the caller's global roles only ([../rbac.md](../rbac.md#project-scoped-vs-global-roles)). An agent is the caller's own when the registration token that last registered it is one the caller created; at `agents.view` Own, other agents do not exist for the caller.

### GET /api/pools

Permission: `pools.view`, global role. Paginated, in id order. `agents` counts the pool's agents by status.

```json
{"items": [{"id": 2, "name": "windows-iis-prod", "description": "IIS production hosts", "autoCreated": false,
            "allowPlainJobs": false, "allProjects": false, "projects": ["web"],
            "agents": {"idle": 9, "busy": 2, "offline": 1, "disabled": 0},
            "createdAt": "2026-10-20T08:40:02Z"}], "nextCursor": null}
```

`autoCreated` is `true` for a pool a registration token created. `allowPlainJobs`, `allProjects` and `projects` are described at [PATCH /api/pools/{id}](#patch-apipoolsid).

### POST /api/pools

Permission: `pools.create`, global role.

```json
{"name": "linux-docker-prod", "description": "Docker hosts for production"}
```

A name follows the project name rule: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. It keeps the case typed and is unique without regard to case. A description is at most 500 characters. Response `201 Created` with the pool. A name in use in any case is `409 conflict`, "names ignore case". Audited as `pool.create`. There is no route to rename a pool.

### PATCH /api/pools/{id}

Permission: `pools.create`, global role. Changes the settings of a pool; a field left out keeps its value.

```json
{"allProjects": false, "projects": ["web", "api"], "allowPlainJobs": true}
```

`allProjects` and `projects` say whose jobs may use the pool: every project, now and later, or only the projects named. A new pool serves every project. With `allProjects` `false` and no project, nobody can use the pool. A job of any other project fails when it starts, `project 'shop' may not use pool 'windows-iis-prod'`; one that already waits for the pool fails with `PoolNotAllowed` within about 15 seconds; a running job goes on.

`allowPlainJobs` lets the pool's agents that belong to an environment also run jobs of stages that do not deploy to it. It is `false` for every pool until someone sets it ([../environments-and-approvals.md](../environments-and-approvals.md#normal-jobs-on-the-agents-of-an-environment)). It never opens such an agent to a run from a fork.

Response `200 OK` with the pool. Errors: `400 bad_request` (no setting sent), `404 not_found` (no such pool or project). Audited as `pool.update`, with the old and the new value of what changed.

### DELETE /api/pools/{id}

**Approval:** when this kind of delete needs approval, the answer is `202` with an [approval request](#approval-requests) and nothing is deleted yet.

Permission: `pools.delete`, global role (since 2026-10-30). Deletes a pool that nothing uses. A pool with agents, one that a live registration token (not revoked, not expired) names in its pools, or one with queued or running jobs is `409 pool_in_use`; the message lists each use.

A pool that is a resource of an environment ([POST /api/environments/{id}/resources](#post-apienvironmentsidresources)) cannot be deleted at all, with or without `force`: the answer is `409 pool_in_use`, `pool "linux-web" is a resource of environments platform/production; remove it from them first`. Remove the pool resource from those environments first; [GET …/delete-preview](#get-apipoolsiddelete-preview) lists them as `environments`.

With `?force=true` and the pool's exact name in the body, `{"confirm": "linux-docker-prod"}`, the pool goes with its agents, each deleted as [DELETE /api/agents/{id}](#delete-apiagentsid) does, so their secrets stop working at once. Their environment resources go with them, so those deployment targets leave their environments. The pool is taken out of the pools of every registration token, revoked and expired ones too, on a plain delete as well; a token left with no pool is deleted, or revoked when an agent of another pool still names it as the one that registered it, so that agent keeps its owner. Queued or running jobs for the pool still block it: `409 active_dispatches`, cancel them or wait. Finished jobs keep their history without a pool.

The caller needs the permissions that guard what goes, at All: `agents.delete` when the pool has agents, `regtokens.revoke` when a registration token is deleted; otherwise `403 forbidden` names the missing one.

Nothing changes in pipelines whose YAML names the pool: a job of a later run that asks for it fails when it is scheduled, `pool 'linux-docker-prod' does not exist`, as for any unknown pool.

Response `204 No Content`. Audited as `pool.delete`, with the name, `force`, `agents` and `resources` (counts), and the names of `tokens` and `deletedTokens`. Errors: `400 confirm_mismatch`, `403 forbidden` (no `pools.delete`), `404 not_found`, `409 pool_in_use`, `409 active_dispatches`.

### GET /api/pools/{id}/delete-preview

Permission: `pools.delete`, global role (since 2026-10-30). What uses the pool, for the confirmation dialog:

```json
{"agents": 3, "resources": [{"project": "platform", "environment": "production", "name": "web-01"}],
 "environments": [{"project": "platform", "environment": "staging", "name": "linux-docker-prod"}],
 "tokens": ["linux-rollout", "autoscaler"], "deletedTokens": ["linux-rollout", "old-rollout"],
 "activeDispatches": 0}
```

`tokens` are the live registration tokens that name the pool, which block a plain delete; `deletedTokens` are the tokens, live or not, whose only pool it is, which any delete removes. The `robots` and `deletedRobots` fields of this answer went with the token merge (ADR 0056). `resources` are the environment resources of its agents. `environments` are the environments where the pool itself is a resource; they block every delete, forced or not.

### GET /api/agent-packages

Permission: `binaries.view`, global role. Lists the files of the server's agents folder that `GET /download/{name}` serves and that exist (since 2026-11-01, ADR 0041). Not paginated, in a fixed order: the Linux binary, the Linux package, `install-agent.sh`, the Windows binary, `install-agent.ps1`. A missing file is left out, so an empty folder answers an empty list.

```json
{
  "serverUrl": "https://ci.example.com",
  "items": [
    {"name": "minzo-client-linux-amd64", "os": "linux", "arch": "amd64", "version": "1.0.0", "size": 12582912, "sha256": "9f2c..."},
    {"name": "install-agent.ps1", "os": "windows", "size": 9214, "sha256": "41ab..."}
  ]
}
```

`serverUrl` is `MZ_PUBLIC_URL`, or `""` when unset. `arch` and `version` are left out for the install scripts; the Linux package carries the Linux binary's version. A binary's `version` is its `.version` file, else the server's own version. `sha256` is hashed by the server and re-read when the file's size or modification time changes.

Each name is resolved exactly as `GET /download/{name}` resolves it: the default version when one is set and holds that file, else the newest uploaded version (ADR 0058), and the copy in `MZ_AGENT_DIR` only when nothing is uploaded under that name. For an uploaded file, `sha256` and `size` are the values recorded when the server stored it.

### GET /api/agent-versions

Permission: `binaries.view`, global role. Lists the uploaded agent versions with their files (since 2026-11-21, ADR 0058). Not paginated; newest upload first.

```json
{
  "items": [
    {
      "version": "1.5.0",
      "createdBy": "ops.wong",
      "createdAt": "2026-11-20T11:02:03Z",
      "running": 22,
      "updating": 2,
      "failed": 0,
      "default": true,
      "files": [
        {"version": "1.5.0", "name": "minzo-client-linux-amd64", "os": "linux", "arch": "amd64",
         "kind": "binary", "size": 12582912, "sha256": "9f2c..."},
        {"version": "1.5.0", "name": "install-agent.sh", "os": "linux", "kind": "script", "size": 9214, "sha256": "41ab..."}
      ]
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `running` | How many agents report this version |
| `updating` | How many agents have been asked for it and have not installed it yet |
| `failed` | How many agents last failed an update to it. Anything above zero means the uploaded binary did not run on those agents; do not roll it out further |
| `kind` | `binary` (what a self-updating agent downloads, one per version and platform), `package` or `script` |
| `default` | `true` on the version marked as the default ([PUT /api/agent-versions/default](#put-apiagent-versionsdefault)) |
| `createdBy` | The user who uploaded its first file; left out when that user is gone |

`running`, `updating` and `failed` are counted when the list is read; none of them is stored, because every heartbeat would change it.

### POST /api/agent-versions/{name}

Permission: `binaries.manage`, global role, **session only**. Stores the request body as the agent file `{name}`, which carries the version (since 2026-11-21, ADR 0058). The body is the file itself, not a form or JSON. Answers `201` with the stored file's row. Audited as `agent.version.upload`, with the name, kind, size and SHA-256.

`{name}` must be one of these five, and the version must be one to four dotted numbers with an optional alphanumeric suffix holding no dot, at most 40 characters:

| Name | Kind | Platform | Must start with |
|---|---|---|---|
| `minzo-client-linux-amd64-<version>` | binary | linux/amd64 | `ELF` |
| `minzo-client-windows-amd64-<version>.exe` | binary | windows/amd64 | `MZ` |
| `minzo-client-linux-amd64-<version>.tar.gz` | package | linux/amd64 | the gzip header (`1F 8B`) |
| `install-agent-<version>.sh` | script | linux | valid UTF-8, not empty, at most 1 MiB |
| `install-agent-<version>.ps1` | script | windows | valid UTF-8, not empty, at most 1 MiB |

**The server cannot check that a binary is the version its name claims.** The agent binaries are built without ldflags, so nothing in the file carries the version. The server checks the name, the leading bytes and the size; the agent is what verifies a binary, by running `<new binary> version` before it swaps it in and refusing a mismatch, keeping its old binary and reporting `failed`. Until an agent has done that, the version on a row is only what the uploader called the file.

| Answer | When |
|---|---|
| `400 bad_request` | The name is not one of the five, or its version is not in the grammar |
| `409 exists` | That version already holds that file. A stored file is never replaced, because an agent part-way through downloading it would fail its checksum. Upload a new version instead |
| `413 too_large` | Over 256 MiB, which is the limit the agent's own downloader reads with |
| `422 unprocessable` | The bytes do not start as the name's kind must, or an install script is empty, over 1 MiB or not valid UTF-8 |
| `503 unavailable` | The server has no object store configured |

### PUT /api/agent-versions/default

Permission: `binaries.manage`, global role, **session only**. Marks the default agent version (since 2026-12-09). Body `{"version": "1.0.1"}`; `""` clears the default. The unversioned download names (`/download/minzo-client-linux-amd64` and the rest, which `install-agent.sh` and `install-agent.ps1` fetch) then serve that version's file when it has one, and the fleet update offer targets it; a platform the default version has no file for keeps getting the newest upload. Agents already on a newer build are not offered a downgrade. Deleting the default version clears it. `GET /api/agent-versions` shows it as `"default": true`. Answers `204`; an unknown version is `404 not_found`. Audited as `agent.version.default`.

### DELETE /api/agent-versions/{version}

Permission: `binaries.manage`, global role, **session only**. Deletes a version and queues its files for deletion from the bucket in the same transaction (since 2026-11-21, ADR 0058). Answers `204`. Audited as `agent.version.delete`.

| Answer | When |
|---|---|
| `404 not_found` | No such version |
| `409 in_use` | An agent reports the version or has it requested. The message names both counts |

Deleting the newest version is allowed: which version is current is derived from what agents report, not stored, so a rule against it would leave a bad upload undeletable. Agents already running a version that is deleted keep running; they just cannot be sent back to it.

### DELETE /api/agent-versions/{version}/{name}

Permission: `binaries.manage`, global role, **session only**. Deletes one file (one platform) of a version and queues its object for deletion in the same transaction, leaving the version's other files in place (since 2026-12-01, ADR 0058). The version row goes once its last file is deleted. Answers `204`. Audited as `agent.version.file.delete`, with the file name.

| Answer | When |
|---|---|
| `404 not_found` | No such version, or no such file in it |
| `409 in_use` | The file is a binary and an agent of its own os/arch reports the version or has it requested. The message names both counts |

A script or package file is never held back, because no agent runs it. A binary is held only by an agent of its own platform, so one platform's file can be deleted while another platform's agents keep running the same version.

### GET /api/agents

Permission: `agents.view`, global role. Paginated, in id order. At Own, only the caller's own agents are listed.

| Query | Filter |
|---|---|
| `pool` | Pool name |
| `status` | `idle`, `busy`, `offline` or `disabled`. Another value is `400 bad_request` |
| `registeredBy` | The id of the registration token that last registered the agent (since M14b). A token's detail on the Tokens screen lists its agents with it. A value that is not a number is `400 bad_request` |

```json
{
  "items": [
    {
      "id": 57,
      "pool": "windows-iis-prod",
      "name": "web-01",
      "hostname": "WEB-01",
      "os": "Windows",
      "arch": "X64",
      "version": "1.0.0",
      "updateAvailable": false,
      "status": "idle",
      "enabled": true,
      "lastHeartbeatAt": "2026-10-20T09:13:10Z",
      "currentDispatchId": null,
      "capabilities": {"Agent.Name": "web-01", "Agent.OS": "Windows", "Agent.OSArchitecture": "X64",
                       "Agent.Version": "1.0.0", "Agent.ComputerName": "WEB-01", "Agent.Tags": "iis,web",
                       "powershell": "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe"},
      "userCapabilities": {"iis": "10"},
      "environments": [{"project": "platform", "environment": "production", "tags": ["iis", "web"]}],
      "registeredAt": "2026-10-01T02:11:45Z"
    }
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `status` | `offline` when the agent is not online; otherwise `disabled` when it is not enabled; otherwise `busy` when it runs a dispatch; otherwise `idle`. The pool counts and the `status` filter use the same rule |
| `currentDispatchId` | The dispatch the agent runs, or `null` |
| `updateAvailable` | `true` when the server offers the agent's platform a newer version: the default version, else the newest |
| `updateVersion`, `updateStatus`, `updateError` | The last version asked for through [an update](#post-apiagentsidupdate), its state (`pending`, `updating`, `done` or `failed`) and why it failed. Each is left out when empty |
| `capabilities` | What the agent reported: the detected capabilities and its `--capability` values |
| `userCapabilities` | Set by an admin. Each replaces a reported capability with the same name, ignoring case |
| `environments` | The agent's resources, by project and environment, with their tags. An environment it reaches through a pool resource has `pool` (the pool's name), and its tags are the agent's own there |

### PATCH /api/agents/{id}

Permission: `agents.edit`, global role; at Own, only on the caller's own agents (else `403 own_scope`). Enable or disable the agent; replace its user capabilities.

```json
{"enabled": false, "userCapabilities": {"iis": "10", "psql": "16"}}
```

- Send `enabled`, `userCapabilities` or both. A body with neither is `400 bad_request`.
- `userCapabilities` replaces the whole map; `{}` clears it. A name is 1 to 100 characters without spaces and a value at most 1000. Two names that differ only in case are `400 bad_request`, because demands ignore case.
- Disabling an agent drains it: its heartbeat answers `drain: true` and it gets no new work, but it finishes its current job. Enabling it resumes polling.

Response `200 OK` with the agent. An unknown agent is `404 not_found`. Audited as `agent.update`.

### DELETE /api/agents/{id}

Permission: `agents.delete`, global role; at Own, only on the caller's own agents. Deletes the agent and its environment resources. Its secret stops working at once. The dispatch it was running, and the queued dispatches pinned to it, fail with the issue `AgentLost`. Response `204 No Content`. Audited as `agent.delete`.

### GET /api/agents/{id}/jobs

Permission: `agents.view` (global). The jobs an agent ran or runs, one item per dispatch, newest first. Query: `limit` (default 50, at most 200) and `cursor`. Answer: `{items, nextCursor}`, and `nextCursor` is `null` on the last page. A job of a project in which the caller lacks `runs.view` (at Own, a job of a run that is not theirs) is left out, so the caller cannot tell that it exists. `404 not_found` for an agent that does not exist.

```json
{"items": [{"dispatchId": 90207, "runId": 1234, "buildNumber": "20261102.3", "pipeline": "dotnet-iis-app", "project": "platform",
  "job": "Compile", "instance": "", "hook": "job", "status": "finished", "result": "Succeeded",
  "queuedAt": "2026-11-02T09:00:00Z", "claimedAt": "2026-11-02T09:00:02Z", "startedAt": "2026-11-02T09:00:03Z",
  "finishedAt": "2026-11-02T09:01:10Z", "agentId": 12, "agent": "build-1"}], "nextCursor": null}
```

`status` is `queued`, `running` or `finished`; `result` is `null` until it finishes. `claimedAt`, `startedAt` and `finishedAt` are `null` until they happen. Read-only; nothing is audited.

### GET /api/pools/{id}/jobs

The same answer for a pool: every dispatch queued for it, with the `agentId` and `agent` that took it (`null` while it queues). Permission: `agents.view`. `404 not_found` for a pool that does not exist.

### POST /api/agents/{id}/update

Permission: `agents.update`, global role; at Own, only for the caller's own agents (else `403
own_scope`). Requests a Minzo Dev version for one agent. The agent
drains after its active job, verifies the same-server binary's SHA-256, runs it to check it
reports the version asked for, swaps it and restarts. Response `202 Accepted`. Audited as
`agent.update.request` with `{version, from, rollback}`, where `rollback` is true when the version
asked for is older than the one the agent reports.

The body is optional (since 2026-11-21, ADR 0058):

```json
{"version": "1.4.0"}
```

No body at all, or `{}`, means the [default version](#put-apiagent-versionsdefault), or the newest
version the server holds when none is marked. A version names an uploaded version and **may be older than the one the agent runs**: that
is the rollback, and no downgrade check is applied to it.

| Answer | When |
|---|---|
| `400 bad_request` | The OS or architecture has no published binary, or `version` is not a version this server can hold |
| `404 not_found` | No such agent |
| `404 no_such_version` | The server holds no binary of that version for the agent's platform |
| `409 conflict` | Without a version: the agent is not older than the version offered. With one: the agent already runs it. Also when the version was deleted while the request was being prepared, which the message says; retry |
| `503 agent_binary_missing` | The server cannot read the binary |

### POST /api/pools/{id}/agents/update

Permission: `agents.update` at All, global role (`403 own_scope` at Own, because a pool holds other
users' agents). Requests a version for every eligible Linux and Windows
x64 agent in the pool. Response `202` with `{agents}`: the number of agents the update was
requested for. An unknown pool is `404 not_found`. Audited as `agent.update.pool.request` with
`{agents, version}`, where `version` is `""` when none was named.

It takes the same optional `{"version"}` body. Without one, the target is the default version, else the
newest, and agents already on it or newer are skipped. With one, **every agent not already running that version is asked**, including agents
running something newer, which is how a whole pool is rolled back. A version with no binary for
any published platform is `404 not_found`.

## Approval requests

Some changes wait until other people approve them ([ADR 0071](../adr/0071-approval-of-critical-changes.md)). They are made with the same routes as always. These are the kinds of change that can need approval:

| Kind | Routes | Needs approval from the start |
|---|---|---|
| `user.create` | `POST /api/users` | yes |
| `user.roles` | `PATCH /api/users/{id}` that changes `roles`, `POST /api/users` with a role | yes |
| `user.delete` | `DELETE /api/users/{id}` | yes |
| `user.signin` | `PATCH /api/users/{id}` that changes `email`, `localLogin` or `ssoLogin` | no |
| `user.password` | `POST /api/users/{id}/password-reset` | no |
| `user.mfa` | `POST /api/users/{id}/mfa-reset` | no |
| `user.disable` | `POST /api/users/{id}/disable` | no |
| `user.enable` | `POST /api/users/{id}/enable` | no |
| `role.save` | `POST /api/roles`, `PATCH /api/roles/{id}` | no |
| `role.delete` | `DELETE /api/roles/{id}` | no |
| `signin.provider` | `POST /api/auth/providers`, `PUT` and `DELETE /api/auth/providers/{id}` | no |
| `signin.settings` | `PUT /api/auth/settings` | no |
| `approval.settings` | `PUT /api/approval-requests/settings` | no |
| `project.delete` | `DELETE /api/projects/{id}` | yes |
| `pipeline.delete` | `DELETE /api/projects/{p}/pipelines/{id}` | yes |
| `environment.delete` | `DELETE /api/environments/{id}` | yes |
| `pool.delete` | `DELETE /api/pools/{id}` | yes |
| `folder.delete` | `DELETE /api/projects/{p}/folders` | no |
| `run.delete` | `DELETE /api/runs/{id}` | no |
| `agent.delete` | `DELETE /api/agents/{id}` | no |
| `agentversion.delete` | `DELETE /api/agent-versions/{version}`, `DELETE /api/agent-versions/{version}/{name}` | no |
| `task.delete` | `DELETE /api/tasks/{id}/versions/{version}`, `DELETE /api/tasks/{id}` | no |
| `regtoken.delete` | `POST /api/regtokens/{id}/revoke`, `DELETE /api/regtokens/{id}` | no |
| `connection.delete` | `DELETE /api/connections/{id}` | no |
| `variablegroup.delete` | `DELETE /api/variable-groups/{id}` | no |
| `securefile.delete` | `DELETE /api/secure-files/{id}` | no |
| `templatelibrary.delete` | `DELETE /api/templates/{id}` | no |
| `notification.delete` | `DELETE` of a notification channel or subscription of a project | no |
| `backup.delete` | `DELETE` of a backup destination or job | no |
| `project.create` | `POST /api/projects` | no |
| `pipeline.save` | `POST /api/projects/{p}/pipelines`, `PATCH /api/projects/{p}/pipelines/{id}/settings` | no |
| `pipeline.disable` | `POST /api/projects/{p}/pipelines/{id}/disable` and `/resume` | no |
| `environment.save` | `POST /api/environments`, `PATCH /api/environments/{id}` | no |
| `environment.checks` | `POST /api/environments/{id}/checks` | no |
| `environment.targets` | `POST /api/environments/{id}/resources`, `PATCH` and `DELETE` of one resource | no |
| `connection.save` | `POST /api/connections`, `PATCH /api/connections/{id}` | no |
| `variablegroup.save` | `POST /api/variable-groups`, `PATCH /api/variable-groups/{id}` | no |
| `securefile.update` | `PATCH /api/secure-files/{id}` | no |
| `securefile.replace` | `POST /api/secure-files/{id}/content` | no |
| `securefile.pipelines` | `PUT /api/secure-files/{id}/pipelines` | no |
| `securefile.checks` | `POST /api/secure-files/{id}/checks` | no |
| `template.save` | `POST /api/templates`, `PATCH /api/templates/{id}`, `PUT` and `DELETE` of a tag | no |
| `pool.create` | `POST /api/pools` | no |
| `pool.update` | `PATCH /api/pools/{id}` | no |
| `agent.save` | `PATCH /api/agents/{id}` | no |
| `agentversion.default` | `PUT /api/agent-versions/default` | no |
| `regtoken.save` | `POST /api/regtokens`, `PUT /api/regtokens/{id}`, `POST /api/regtokens/{id}/renew` and `/rotate` | no |
| `notification.save` | `POST` and `PATCH` of a notification channel or subscription of a project | no |
| `backup.save` | `POST` and `PUT` of a backup destination or job | no |
| `retention.save` | `PUT /api/retention/default`, `/logs`, `/artifacts`, and of a project or pipeline | no |
| `org.settings` | `PUT /api/org/settings`, `/api/org/smtp`, `/api/org/mcp` | no |

When the change needs approval, the route answers `202 Accepted` with the request, and nothing is changed:

```json
{
  "approvalRequest": {
    "id": 12,
    "kind": "user.roles",
    "name": "bob",
    "events": [
      {"action": "role.revoke", "targetType": "user", "targetId": "7", "data": {"role": "viewer", "project": null}},
      {"action": "role.assign", "targetType": "user", "targetId": "7", "data": {"role": "developer", "project": null}}
    ],
    "status": "pending",
    "requestedBy": "dana",
    "requestedAt": "2026-12-16T09:12:00Z",
    "expiresAt": "2026-12-23T09:12:00Z",
    "minApprovals": 1,
    "approvals": 0,
    "decisions": [],
    "canApprove": false,
    "cannotApproveReason": "requester",
    "canCancel": true,
    "hasSecret": false
  }
}
```

- The server tries the change first and rolls it back. So a change that is refused today gets the same error as without approval, and no request is made. `events` are the audit rows the change would write: what the approvers decide by. A secret is never in them.
- The change still runs at once, with its usual answer, when approval is off, when the kind is not chosen, when the call changes nothing of that kind (such as only a user's display name), or when nobody but the caller can approve it. Only people who hold `requests.approve` in a global role count.
- One request can wait per object and route; a second one is `409 already_requested`. Audited as `request.create`.
- `project` is the project of the object, absent for an object of the whole installation.
- The body of the call is kept encrypted until the request is closed, and no route returns it.
- `status` is `pending`, `done`, `rejected`, `canceled` or `expired` (7 days after it was made).
- `cannotApproveReason` is `not_pending`, `requester` (the caller asked for it), `no_permission` or `already_decided`.
- `hasSecret` is true when the approved change made a one-time password or a token that the caller can still read.

Not covered: restoring a backup, uploads (secure files, agent programs, logos, task imports), branding, what is written to a git host, new versions of a template library, and the users and roles that single sign-on adds by itself.

### GET /api/approval-requests

Permission: signed-in. Lists the caller's own requests, and everybody's with `requests.view` at All in a global role. `?status=pending` or `?status=closed` filters; without it both are listed. Newest first, with [paging](#pagination).

### POST /api/approval-requests/{id}/approve

Permission: `requests.approve`, global role, also for an object of a project. Never on the caller's own request, whatever their role (`409 conflict`). Body: `{"comment": "…"}`, the comment may be empty.

The last approval makes the change, in the same transaction and with the permissions of the person who asked. `200 OK` with the request, `status` `done`. When the change cannot be made now, the approval is not kept, the request goes on waiting and the answer is `409` with the reason: the code of the change itself (such as `active_runs`), `requester_gone`, `requester_permission`, or `request_outdated` when it would no longer do what the request says. A delete is not refused as outdated: it takes what is there.

Audited as `request.approve`, and the change as always (such as `project.delete`) with the person who asked as its actor.

### POST /api/approval-requests/{id}/reject

Permission and rules as for approve. A comment is required (`400 bad_request`). One rejection closes the request. Audited as `request.reject`.

### POST /api/approval-requests/{id}/cancel

Permission: signed-in, and only the person who asked. Anybody else gets `403 requester`, or `404` when they cannot see the request. No body. Audited as `request.cancel`.

### POST /api/approval-requests/{id}/secret

Permission: signed-in, with a browser session and not an API token, and only the person who asked; `404` for anybody else. `200 OK` with the answer of the approved change, such as the new user with its `oneTimePassword`, or a registration token with its `token`. It can be read once, within 7 days of the approval; then it is `404`. Audited as `request.secret`.

### GET /api/approval-requests/settings

Permission: signed-in, so a popup can say before the click that its change waits.

```json
{"approvals": 1, "kinds": ["pool.delete", "project.delete", "user.create"], "available": {"pool.delete": ["DELETE /api/pools/{id}"], "…": ["…"]}, "otherApprovers": 2}
```

`available` maps each kind that can need approval to its routes. `otherApprovers` is how many people beside the caller can approve, by their global roles. When it is lower than `approvals`, all of them must approve.

### PUT /api/approval-requests/settings

Permission: `requests.manage`, global role. Body: `{"approvals": 2, "kinds": ["project.delete", "user.create"]}`. `approvals` is 0 (off) to 3. Requests that wait already keep the count they were made with. Answers as the `GET`. Audited as `request.settings_update`.

## Admin

### Registration tokens

Permission: `regtokens.view` to list, `regtokens.create` to create and edit, `regtokens.revoke` to revoke, `regtokens.renew` to extend an expiry, `regtokens.rotate` to replace a value, each in a global role. API tokens are accepted on the list, create, renew, revoke and delete routes, so fleet rollouts can be scripted; the edit and the rotate need a signed-in session. A token is the caller's own when they created it; at `regtokens.view` Own, the caller sees only their own tokens. See [../agents.md](../agents.md#registration-tokens).

| Route | Does |
|---|---|
| `GET /api/regtokens` | Lists the tokens in id order, revoked and expired ones included, never with their value. Paginated |
| `POST /api/regtokens` | Creates a token. The value is in this response only |
| `PUT /api/regtokens/{id}` | `regtokens.create`, signed-in session only. Replaces the token's `name`, `allowedPools`, `allowedEnvironments`, `startDisabled`, `ownAgentsOnly` and `maxUses`; a field left out is cleared. The body may not carry `expiresAt` or `autoCreate` (`400 bad_request`): the expiry moves only through `/renew`, and auto-create is fixed at creation. The value, uses, expiry and creator stay. Agents it already registered keep their pool and environments; the change applies to registrations from now on. Response `200 OK` with the token, without `token`. A revoked token answers `409 conflict`. Audited as `regtoken.edit`, with the new fields and the old ones under `before` |
| `POST /api/regtokens/{id}/rotate` | `regtokens.rotate`, signed-in session only. Gives the token a new value and a fresh expiry, the sign-in policy's `tokenMaxDays` from now (365 days by default); the old value stops at once, and the agents it registered keep their own secrets. Response `200 OK` with the token and the new `token` value, shown once. A revoked token answers `409 conflict`. Audited as `regtoken.rotate`, with the old and new expiry |
| `POST /api/regtokens/{id}/revoke` | Revokes a token. Response `204 No Content`. Revoking again also answers `204` and keeps the first time. An unknown token, or one the caller cannot see, is `404 not_found`; `regtokens.revoke` at Own on another user's visible token is `403 own_scope` |
| `DELETE /api/regtokens/{id}` | `regtokens.revoke`. Deletes a revoked token. Response `204 No Content`. A token that is not revoked answers `409 conflict`; one that registered an agent still on the server answers `409 in_use`, because it names that agent's owner, so delete those agents first. An unknown token, or one the caller cannot see, is `404 not_found`; `regtokens.revoke` at Own on another user's visible token is `403 own_scope`. Audited as `regtoken.delete` |
| `POST /api/regtokens/{id}/renew` | Renews a token that is not revoked, expired or active, under the same value. Body `{"days": 30}`, a whole number from 1 to the sign-in policy's `tokenMaxDays` (365 by default). The expiry becomes now plus `days`, never the old expiry plus `days`, and nothing else changes: the value, pools, environments and use count stay, so a used-up token stays used up. Response `200` with the token as the list shows it (no `token` field). `400 bad_request` for `days` out of range or when the new expiry would not be later than the current one ("renewal must extend the token"); `409 conflict` for a revoked token, including one revoked while the renewal ran; an unknown token, or one the caller cannot see, is `404 not_found`; `regtokens.renew` at Own on another user's visible token is `403 own_scope` |

```json
POST /api/regtokens
{
  "name": "iis-prod-fleet-2026-10",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["platform/production"],
  "autoCreate": false,
  "startDisabled": true,
  "ownAgentsOnly": false,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20
}
```

```json
HTTP/1.1 201 Created
{
  "id": 4,
  "name": "iis-prod-fleet-2026-10",
  "allowedPools": ["windows-iis-prod"],
  "allowedEnvironments": ["platform/production"],
  "autoCreate": false,
  "startDisabled": true,
  "ownAgentsOnly": false,
  "expiresAt": "2026-10-27T00:00:00Z",
  "maxUses": 20,
  "uses": 0,
  "lastUsedAt": null,
  "rotatedAt": null,
  "revokedAt": null,
  "createdBy": "admin",
  "createdAt": "2026-10-20T08:40:02Z",
  "token": "mz_70f5zTjgd-TqlY4H8FU_5Pqg4ra37l5bKG6R5XsXPKg"
}
```

Rules, each `400 bad_request` when broken:

- `name` is 1 to 100 characters.
- `allowedPools` names at least one pool; each follows the pool name rule.
- `allowedEnvironments` entries are written `project/environment`. An empty list means the token joins no environment.
- `expiresAt` is required, in the future and at most the [sign-in policy](#put-apiauthsettings)'s `tokenMaxDays` (365 by default) days away.
- `maxUses`, when given, is at least 1; left out means no limit.
- Every listed pool and environment exists (since M14b). The message names the first that does not: `pool "windows-iis-prod" does not exist` or `environment "platform/production" does not exist`. A token with `autoCreate: true` is exempt from the pool check, not from the environment check.

Repeated pools or environments are stored once. `autoCreate` lets registration create a listed pool that does not exist. `startDisabled` holds every agent the token registers or re-registers until an admin enables it. `ownAgentsOnly` lets the token re-register an agent name only when it registered that name itself: a second use of the name through another token is refused with the unknown-token answer, which is how an autoscaler's token is kept from taking over a hand-registered machine (ADR 0056). Its agents are listed by [`GET /api/agents?registeredBy={id}`](#get-apiagents). Audited as `regtoken.create`, `regtoken.edit`, `regtoken.rotate`, `regtoken.revoke`, `regtoken.delete` and `regtoken.renew` (old and new expiry, and the days).

`regtokens.create` is never granted at Own, and the edit reuses it: a token takes over any agent name in its pools, whoever registered it, so Own could not confine what the token does.

### /api/connections

Permission: `connections.view` to list, `connections.create`, `connections.edit` and `connections.delete` in the connection's project to write. A connection belongs to one project and is the caller's own when they created it. A caller who cannot see it under `connections.view`, in its project or at Own because it is not theirs, gets `404 not_found` for it; an edit or delete held only at Own on a visible connection that is not theirs is `403 own_scope`. Creating in a project without `connections.view` there is `404 not_found` for the project. Kinds: `github`, `gitlab`, `ms-git-repos`, `generic-git`, `registry`, `package-feed`, `kubernetes`, `cloud`, `generic`. A `package-feed` connection is an npm or NuGet feed that the feed tasks read ([../tasks/NpmCli.md](../tasks/NpmCli.md), [../tasks/NuGetCli.md](../tasks/NuGetCli.md)); its `url` is the registry or the NuGet service index. A `kubernetes` connection is a cluster that `KubectlRun@1`, `HelmRun@1` and `K8sManifest@1` reach ([../tasks/KubectlRun.md](../tasks/KubectlRun.md)); its `url` is the API server, which a token connection uses and a kubeconfig connection only names, because the kubeconfig's own current context decides where the tools go. A `cloud` connection is an AWS, Azure or OCI account that `CloudCommand@1` and `CloudCli@1` sign in to; it carries a `provider` chosen at creation and no `url`.

| Route | Does |
|---|---|
| `GET /api/connections` | Lists the connections the caller sees, in id order. Paginated |
| `POST /api/connections` | Creates a connection. Response `201 Created` with the connection |
| `POST /api/connections/test` | Checks a connection that is not saved: asks the host for one repository with the `url` and `auth` in the body (`project`, `kind`, `url`, `auth`). Needs `connections.create` in the project. Response `200 OK` `{"ok": true, "tested": true}`; `502 host_unreachable` when the host refuses the url or credentials, `429 rate_limited` after 30 calls a minute. A kind without a repository list (`generic-git`, `registry`, `package-feed`, `kubernetes`, `cloud`, `generic`) answers `{"ok": false, "tested": false}` without calling anything. It stores nothing and writes no audit row |
| `PATCH /api/connections/{id}` | Changes `name`, `url`, `auth`, `webhookSecret`, `triggerMode`, `pollIntervalSeconds`, `reportStatus` or (cloud only) `defaultRegion`. The `provider` and `kind` never change. Response `200 OK` with the connection |
| `DELETE /api/connections/{id}` | Deletes a connection that no pipeline uses. Response `204 No Content` |

```http
POST /api/connections
Content-Type: application/json
X-Requested-With: minzo

{
  "project": "platform",
  "name": "platform-github",
  "kind": "github",
  "url": "https://github.com",
  "auth": {"token": "…"},
  "webhookSecret": "…",
  "triggerMode": "both",
  "pollIntervalSeconds": 60,
  "reportStatus": true
}
```

```json
{
  "id": 5,
  "project": "platform",
  "name": "platform-github",
  "kind": "github",
  "url": "https://github.com",
  "webhookUrl": "https://ci.example.internal/api/hooks/5",
  "triggerMode": "both",
  "pollIntervalSeconds": 60,
  "reportStatus": true,
  "pollState": {"lastPollAt": null, "nextPollAt": null, "lastResult": null, "lastError": null},
  "statusState": {"stopped": 0, "lastError": null, "lastErrorAt": null},
  "createdAt": "2026-10-20T08:40:02Z"
}
```

`url` is the host's base address, not a repository: pipelines and repository resources name the repository path under it, so one connection serves every repository its token can read ([../git-hosts.md](../git-hosts.md#1-capabilities-by-connection-kind)). On `ms-git-repos` it is the organization's address. `webhookUrl` is built from `MZ_PUBLIC_URL`. The `registry`, `package-feed`, `kubernetes`, `cloud` and `generic` kinds return none of the git fields. A `cloud` connection has no `url` (it returns `""`); it returns `provider` and, when set, `defaultRegion`.

`auth` and `webhookSecret` are encrypted at rest with `MZ_MASTER_KEY` and never returned, logged or written to the audit log; a change of either is audited as `"***"`.

| Field | Rule |
|---|---|
| `project` | Create only. The project's name. It cannot change |
| `kind` | Create only. It cannot change |
| `provider` | `cloud` only, create only. One of `aws`, `azure`, `oci`. Required on a cloud connection, refused on every other kind, and never changes: it decides which `auth.cloud` fields mean anything |
| `defaultRegion` | `cloud` only. Optional default region; a task's `region` input overrides it. `""` or `null` clears it. Refused on every other kind |
| `name` | 1 to 100 characters, unique in the project in any letter case, without a comma: a feed task input lists connection names separated by commas (TD-157) |
| `url` | At most 2048 characters. `https://` with a host, and no user info, query or fragment, on every kind but `cloud`. A `cloud` connection has no `url`; any value sent is ignored and stored as `""` |
| `auth` | Write-only. Its shape depends on the kind (below); on create, a missing `auth` counts as `{}`. Any other field, or a missing required one, is `400 bad_request` |

`auth` per kind:

| Kind | `auth` |
|---|---|
| `github`, `gitlab`, `ms-git-repos` | `{"token": "…"}` |
| `generic-git` | `{"token": "…"}`, or `{"username": "…", "password": "…"}`, or `{}` for a public repository |
| `registry` | `{"username": "…", "password": "…"}` |
| `package-feed` | `{"token": "…"}`, or `{"username": "…", "password": "…"}` |
| `kubernetes` | `{"kubeconfig": "…"}`, a whole kubeconfig file; or `{"token": "…"}` with an optional `"caCert": "…"`, the API server's CA certificate in PEM, or `"insecure": true` to skip the server certificate check, not both. `kubeconfig`, `caCert` and `insecure` are refused on every other kind |
| `cloud` | `{"cloud": {…}}`, the provider's credentials, judged against the connection's `provider`. **aws:** `accessKeyId` and `secretAccessKey` (optional `sessionToken`); or `roleArn` alone (optional `externalId`); or `ambient`. **azure:** `tenantId`, `clientId` and `clientSecret` (optional `subscriptionId`); or `ambient`. **oci:** `userOcid`, `tenancyOcid`, `fingerprint` and `privateKey`; or `ambient`. `ambient: true` stores no secret and takes the agent's own instance identity. A field of another provider, or a non-cloud field, is refused. `cloud` is refused on every other kind |
| `generic` | `{"token": "…"}`, or `{"username": "…", "password": "…"}`, either with an optional `"headers": "…"`; or `{"headers": "…"}` alone. `headers` is one `Name: value` per line: a name of HTTP token characters, a value with no control character but tab. It may not name `Authorization` beside a token or a username and password. Every value is a secret. `headers` is refused on every other kind |

Git connection fields. They exist on `github`, `gitlab`, `ms-git-repos` and `generic-git`; sending one for `registry`, `package-feed`, `kubernetes`, `cloud` or `generic` is `400 bad_request`.

| Field | Default | Rule |
|---|---|---|
| `triggerMode` | `webhook` | `webhook`, `poll` or `both`. How pushes and pull requests reach the server ([../git-hosts.md](../git-hosts.md#2-trigger-modes)) |
| `pollIntervalSeconds` | `60` | Used in `poll` and `both`. Minimum 30. A lower value returns `400 bad_request` |
| `reportStatus` | `true`; `false` on `generic-git` | Post run statuses to the git host ([../git-hosts.md](../git-hosts.md#51-what-is-reported)). Always `false` on `generic-git`. Setting it `true` there returns `400 bad_request` |
| `webhookSecret` | none | Write-only. A string, or `null`. Needed for deliveries in `webhook` and `both` modes. A connection without it accepts no delivery |
| `webhookUrl` | read-only | `<MZ_PUBLIC_URL>/api/hooks/{id}`, the address to give the git host |
| `pollState` | read-only | A summary over the connection's polled repositories ([../git-hosts.md](../git-hosts.md#3-polling)), below |
| `webhookLastAt` | read-only | When a verified webhook delivery last arrived; absent until one has |
| `webhookSilent` | read-only | `true` in `webhook` mode when a pipeline older than 15 minutes uses the connection and no delivery ever arrived (ADR 0044); absent otherwise |
| `statusState` | read-only | The delivery state of the connection's run statuses ([../git-hosts.md](../git-hosts.md#54-delivery-through-an-outbox)), below |

`pollState` fields. Each is `null` until a poll has set it.

| Field | Value |
|---|---|
| `lastPollAt` | The oldest last poll of the connection's repositories |
| `nextPollAt` | The earliest next poll |
| `lastResult` | The worst last result: `error`, then `rate_limited`, `baseline`, `changed` and `unchanged` |
| `lastError` | The newest error, prefixed with the repository path: `platform/app: …` |

`statusState` fields. The create, list and `PATCH` answers of the git kinds carry it. There is no route that reads one connection.

| Field | Value |
|---|---|
| `stopped` | How many undelivered statuses of the connection the server stopped retrying. A stopped status shows `delivery: failed` on its run's `gitStatus` |
| `lastError` | The newest failed post of any of the connection's statuses, delivered ones included, else `null` |
| `lastErrorAt` | When that post failed, else `null` |

`PATCH` rules:

- An omitted field keeps its value. `webhookSecret: null` or `""` removes the secret.
- `kind` and `project` cannot change; sending either is `400 bad_request`.
- A new `url` must come with `auth`, else `400 bad_request`, so a stored token is never sent to another host. The change marks the connection's repositories unbaselined, so the next poll takes a new baseline instead of building their history ([../git-hosts.md](../git-hosts.md#33-baseline-on-the-first-poll)). It also recomputes the `statusName` keys of their pipelines.
- A name that is taken, or a URL change that would make two pipelines post the same `statusName` to one host repository, is `409 conflict`.
- A new `auth` makes the connection's stopped statuses due again. Setting `reportStatus` to `false` deletes the connection's undelivered statuses; statuses already on the host stay there ([../git-hosts.md](../git-hosts.md#55-switching-reporting-off)).

`DELETE` answers `409 conflict` when a pipeline is registered on one of the connection's repositories, or names one in a repository-resource `trigger` of its default-branch rules. Step inputs and runs do not count.

Every write recomputes the poll set. Writes are audited as `connection.create`, `connection.update` (with the fields the request set) and `connection.delete`.

The `auth` token needs the scopes for the connection's mode: read for git, pull request read for polling, status write when `reportStatus` is `true` ([../git-hosts.md](../git-hosts.md#71-tokens)).

### Notifications

Permission: `notifications.view` to list, `notifications.edit` for every change and for a test send, both judged in the project `{p}` of the path ([../rbac.md](../rbac.md)). A channel and a subscription belong to one project and are reached through that project's path only; one of another project is `404 not_found`. Design and delivery rules: ADR 0036.

| Route | Does |
|---|---|
| `GET /api/projects/{p}/notifications/channels` | Lists the project's channels in id order, with the state of their deliveries. Answers `{"items": […], "emailConfigured": bool}`; `emailConfigured` is `false` until outgoing email is set up ([PUT /api/org/smtp](#put-apiorgsmtp)) |
| `POST /api/projects/{p}/notifications/channels` | Creates a channel. `201 Created` with the channel |
| `PATCH /api/projects/{p}/notifications/channels/{id}` | Changes a channel. `200 OK` with the channel |
| `DELETE /api/projects/{p}/notifications/channels/{id}` | Deletes the channel with its subscriptions and queued deliveries. `204 No Content` |
| `POST /api/projects/{p}/notifications/channels/{id}/test` | Sends a test message now and answers with the result |
| `GET /api/projects/{p}/notifications/subscriptions` | Lists the project's subscriptions in id order |
| `POST /api/projects/{p}/notifications/subscriptions` | Subscribes a channel to events. `201 Created` with the subscription |
| `PATCH /api/projects/{p}/notifications/subscriptions/{id}` | Replaces the subscription's `events`. `200 OK` |
| `DELETE /api/projects/{p}/notifications/subscriptions/{id}` | Deletes a subscription. `204 No Content` |

```json
POST /api/projects/platform/notifications/channels
{"kind": "teams", "name": "Release chat", "url": "https://example.webhook.office.com/webhookb2/…"}
```

```json
{"id": 3, "project": "platform", "name": "Release chat", "kind": "teams", "urlSet": true, "enabled": true,
 "createdAt": "2026-11-01T09:00:00Z",
 "delivery": {"pending": 0, "lastOk": true, "lastAt": "2026-11-01T09:20:11Z", "lastError": null}}
```

An email channel has `"kind": "email"` and `"recipients": ["dev@example.com"]` in place of `url`. A Telegram channel has `"botToken"` (write-only) and `"chatId"` in place of `url`.

- `kind` is `email`, `slack`, `teams`, `discord`, `googlechat`, `telegram` or `webhook` and cannot change. `name` is 1 to 100 characters and unique in the project in any letter case (`409 conflict`). Each kind sends that app's own message ([../notifications.md](../notifications.md)); `webhook` posts the event itself as JSON.
- Every kind but `email` and `telegram` needs `url`. The `url` must be `https`, at most 2048 characters, with a host that is not a loopback, link-local, unspecified or multicast address, and with no user info or fragment; a query is allowed. A chat kind's URL must also be on that app's host: `hooks.slack.com` (slack); a subdomain of `webhook.office.com`, `logic.azure.com` or `powerplatform.com` (teams); `discord.com` or `discordapp.com` (discord); `chat.googleapis.com` (googlechat), on port 443. Anything else is `400 bad_request`. The host rule applies when a URL is set: a channel that migration 0031 converted from a webhook keeps the URL it had. The URL is a credential: it is sealed with `MZ_MASTER_KEY`, and **no response, log or audit row shows it**. A channel shows `"urlSet": true` instead, and `PATCH` with a `url` replaces it. An edit without `url` keeps it.
- A Telegram channel needs `botToken` (the `digits:letters` token BotFather gives) and `chatId` (a chat number such as `-1001234567890`, or `@channelname`). The token is sealed like a URL and never shown (`"urlSet": true`); `chatId` is shown.
- An email channel needs `recipients`: 1 to 20 plain addresses (no display name), repeats in another letter case dropped. A field of another kind (`url`, `botToken`, `chatId`, `recipients`) is `400 bad_request`.
- `enabled` (default `true`): a disabled channel gets no new events, and the deliveries it still holds are given up.
- `delivery.pending` counts the messages waiting to be sent or retried. `lastOk`, `lastAt` and `lastError` describe the newest message that was sent or given up (`lastOk` is `null` before the first); `lastError` says why it was given up, and never holds a URL or a password.
- The test route answers `200` with `{"ok": true}` or `{"ok": false, "error": "the webhook answered 400: invalid_payload"}`: a refusal by the receiver is a result, not an API error. It sends one `Test notification` message in the channel's kind. Each user may test 10 times a minute (`429 rate_limited`).
- A subscription is `{"channelId": 3, "pipelineId": null, "events": ["run.failed", "approval.waiting"]}`. `pipelineId: null` is the whole project; a pipeline id narrows it to that pipeline of the project. A channel has at most one subscription for each scope (`409 conflict`; change its `events` instead). `channelId` and `pipelineId` that name nothing in the project are `422 unprocessable`.
- `events` names one or more of `run.failed`, `run.succeeded` (opt-in: nothing sends it unless named), `approval.waiting`, `deployment.finished` and `agent.offline`; anything else is `400 bad_request`. `agent.offline` applies to the whole project (see ADR 0036): it cannot be named on a pipeline subscription.
- Writes are audited as `notification.channel.create`, `notification.channel.update`, `notification.channel.delete`, `notification.channel.test` and `notification.subscription.create`, `notification.subscription.update` and `notification.subscription.delete`. A webhook URL and a bot token are audited as `"***"`.
- Breaking change in migration 0031: `format` is gone. A `webhook` channel of format `slack` or `teams` became a channel of that kind, one of format `json` stayed `webhook`.

### /api/variable-groups

Permission: `variablegroups.view` to list, `variablegroups.create`, `variablegroups.edit` and `variablegroups.delete` in the group's project to write. A group belongs to one project and is the caller's own when they created it. A caller who cannot see it under `variablegroups.view` gets `404 not_found` for it; an edit or delete held only at Own on a visible group that is not theirs is `403 own_scope`. Any pipeline of the project may use it ([../variables.md](../variables.md#variable-groups)).

| Route | Does |
|---|---|
| `GET /api/variable-groups` | Lists the groups the caller sees, in id order. Paginated |
| `POST /api/variable-groups` | Creates a group. Response `201 Created` with the group |
| `PATCH /api/variable-groups/{id}` | Replaces the group's `variables`. Response `200 OK` with the group |
| `DELETE /api/variable-groups/{id}` | Deletes a group, even one that pipelines name. Response `204 No Content` |

```json
POST /api/variable-groups
{
  "project": "platform",
  "name": "docker-api-secrets",
  "variables": {
    "REGISTRY_TOKEN": {"value": "…", "isSecret": true},
    "REGISTRY_HOST": {"value": "registry.internal", "isSecret": false}
  }
}
```

```json
{"id": 4, "project": "platform", "name": "docker-api-secrets", "createdAt": "2026-10-22T08:30:00Z",
 "variables": {"REGISTRY_TOKEN": {"isSecret": true}, "REGISTRY_HOST": {"value": "registry.internal", "isSecret": false}}}
```

- A secret variable appears in every response as `{"isSecret": true}` with no value. No route returns a secret value.
- `name` is 1 to 100 characters, unique in the project in any letter case (`409 conflict`), and cannot change. Variable names must not be empty and must differ in more than letter case (`422 unprocessable`).
- `PATCH` takes `{"variables": {…}}` and replaces the whole map. A secret sent as `{"isSecret": true}` without a value keeps its stored value; a new secret without a value is `422 unprocessable`, and nothing changes.
- Writes are audited as `variablegroup.create`, `variablegroup.update` and `variablegroup.delete`, with the variable names, plain values, and `***` for each secret.
- There is no route that reads one group and no `?project=` filter: each list item carries every field and its project.

### /api/secure-files

Permission: `securefiles.view` to list and read, `securefiles.upload` and `securefiles.delete` in the file's project to upload and delete, `securefiles.edit` to change a file, and `securefiles.checks.edit` to change its checks. A file is the caller's own when they uploaded it. A caller who cannot see it under `securefiles.view` gets `404 not_found` for it; a delete held only at Own on a visible file that is not theirs is `403 own_scope`.

| Route | Does |
|---|---|
| `GET /api/secure-files` | Lists file metadata, in id order: `id`, `project`, `name`, `size`, `uploadedBy`, `uploadedAt`. Paginated |
| `POST /api/secure-files` | Uploads a file as `multipart/form-data` with the fields `project`, `name` and `file`. Response `201 Created` with its metadata |
| `DELETE /api/secure-files/{id}` | Deletes a file. Response `204 No Content`. `409 conflict` while a stage waits for an approval of the file |
| `GET /api/secure-files/{id}` | Reads one file: its metadata, `properties` (an object of names to text values), `allPipelines`, and `pipelines` (the permitted pipelines: `id`, `name`, `folder`) |
| `PATCH /api/secure-files/{id}` | Takes `{"name": "…", "properties": {…}}`, either or both. Renames the file under the upload's name rules, and replaces its properties. A rename beyond letter case is `409 conflict` while a stage waits for an approval of the file. Response: the file, as `GET` reads it |
| `POST /api/secure-files/{id}/content` | Replaces the content, as `multipart/form-data` with the field `file`, under the same name, checks and permissions. The uploader becomes the caller. Response: the file |
| `PUT /api/secure-files/{id}/pipelines` | Takes `{"allPipelines": true}`, or `{"allPipelines": false, "pipelineIds": [5, 9]}`. Pipelines of another project are `422 unprocessable`. Response: the file |
| `GET /api/secure-files/{id}/checks` | Lists the file's checks, as `GET /api/environments/{id}/checks` does |
| `POST /api/secure-files/{id}/checks` | Replaces the file's checks with the posted list, as the environment route does. Only `approval` and `branch_control` are allowed, one of each |

- A file is at most 1 MiB (`413 too_large`, TD-65). A request without the three fields, or not `multipart/form-data`, is `400 bad_request`.
- `name` is unique in the project in any letter case (`409 conflict`). It must be a valid file name on Linux and Windows, as an artifact name must ([../artifacts-and-redeploy.md](../artifacts-and-redeploy.md)), because the agent writes the file under it: `../x` or `a/b` is `422 unprocessable`. A new name of digits only, such as `42`, is `422 unprocessable` too, because a step's `secureFile` input may name a file by its id. Files that already have such a name keep working.
- No route returns a file's content to a user. Agents fetch a file through `SecureFileDownload@1` ([agent-protocol.md](agent-protocol.md#post-dispatchesidsecure-file)).
- Properties: at most 50; a name is 1 to 100 characters without spaces, unique in any letter case; a value is at most 1000 characters (`422 unprocessable`).
- A new file is open to every pipeline of its project and has no checks. A stage whose steps name the file is checked before it starts ([../environments-and-approvals.md](../environments-and-approvals.md#checks-on-secure-files)): a pipeline that is not permitted, or a branch the branch control refuses, fails the stage; an approval check makes it wait, with an approval of kind `secureFile`. The agent's fetch checks the same again, so a file named only through a variable is refused when it has an approval check.
- Writes are audited as `securefile.upload`, `securefile.delete`, `securefile.rename`, `securefile.properties`, `securefile.replace`, `securefile.pipelines` and `securefile.checks`, with the project and name, never the content.

### /api/tasks

#### GET /api/tasks

Permission: `tasks.view`, global role (since M14). Lists the tasks the compiler accepts, on one page: `nextCursor` is always `null`. First the built-in tasks in catalogue order, each with `builtIn: true` and one version. Then the imported plugin tasks ([../plugin-sdk.md](../plugin-sdk.md)) by name: one item for each major, at its highest imported version, the version a pipeline's `<name>@<major>` runs.

```json
{
  "items": [
    {"name": "PythonRun", "versions": ["1.0.0"], "builtIn": true,
     "inputs": [{"name": "script", "type": "multiLine", "required": true},
                {"name": "pythonInterpreter", "type": "string", "default": "python"}]},
    {"name": "WebhookNotify", "id": "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11", "versions": ["1.2.0", "1.0.0"], "builtIn": false, "plugin": true, "version": "1.2.0",
     "friendlyName": "Webhook notify", "description": "Post a JSON message to an incoming-webhook URL held in a generic connection.", "category": "Utility",
     "inputs": [{"name": "connection", "type": "connection", "required": true},
                {"name": "method", "type": "pickList", "default": "POST", "options": ["POST", "PUT"]}]}
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `name` | The task name, used as `<name>@<major>` in YAML |
| `id` | A plugin task's id from its `task.yaml`, which the delete routes take; absent on a built-in task |
| `versions` | The versions of the task: one for a built-in task; for a plugin task every imported version of the item's major, highest first, so the second one is what runs after the first is deleted |
| `builtIn` | `true` for a task that ships with the server, `false` for a plugin task |
| `plugin` | `true` for an imported plugin task; absent otherwise |
| `version`, `friendlyName`, `description`, `category` | A plugin task's version and what its `task.yaml` says of it; absent on a built-in task |
| `inputs` | The task's inputs, for the YAML editor's completion and task assistant ([GET /api/pipeline-schema](#get-apipipeline-schema)). Each has `name`, and `type`, `required`, `default` and `options` when set. Inputs the agent does not support, and the unsupported values of an option list, are left out; `omitempty`, so a task with no inputs has no `inputs` key. A plugin task's `options` are its option keys, sorted |

The fuller input docs stay on a built-in task's page in the [Guide](#guide); a plugin task still has no Guide page (TD-220).

A built-in task has no `id`: it is named by its name, as in YAML, and cannot be deleted.

#### POST /api/tasks/import

Permission: `tasks.import`, global role (Admin). Imports a plugin task bundle, as `minzo-server task import <dir|zip>` does ([../plugin-sdk.md](../plugin-sdk.md#importing-a-bundle)). The body is the bundle zip itself, with `Content-Type: application/zip`; a folder must be zipped first, with `task.yaml` at the zip's root.

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/zip" \
  --data-binary @webhook-notify-1.2.0.zip https://ci.example.com/api/tasks/import
```

Returns `201` with the task as [GET /api/tasks](#get-apitasks) lists it:

```json
{"name": "WebhookNotify", "versions": ["1.2.0"], "builtIn": false, "plugin": true, "version": "1.2.0",
 "friendlyName": "Webhook notify", "description": "Post a JSON message to an incoming-webhook URL held in a generic connection.", "category": "Utility"}
```

| Answer | When |
|---|---|
| `400 bad_request` | Another `Content-Type`, or the body broke off |
| `413 too_large` | The body is over 100 MiB |
| `422 unprocessable` | The bundle breaks a rule: not a zip, over 500 MiB unzipped or 5,000 entries, an entry name that is not a plain relative path, a link, names that differ only in case, or a `task.yaml` that is missing or invalid. The message names the rule |
| `409 exists` | That id and version are imported already. A bundle never changes; raise its version, or delete the version first ([DELETE /api/tasks/{id}/versions/{version}](#delete-apitasksidversionsversion)) |
| `409 conflict` | Another task id has this name in any case, or this id was imported under another name |
| `503 unavailable` | The server's object store cannot hold task bundles |

The server holds the whole body in memory while it checks it (TD-217). The import is audited as `task.import`, with the task id, name, version, sha256 and size.

#### DELETE /api/tasks/{id}/versions/{version}

Permission: `tasks.delete`, global role (Admin, and every role that held `tasks.import` when migration 0087 ran), **session only** (since 2026-12-26). Deletes one imported version of the plugin task with id `{id}`. New compiles of `<name>@<major>` then pin the next highest imported version of that major, `versions[1]` in [GET /api/tasks](#get-apitasks); with none left, `<name>@<major>` no longer compiles. Deleting the last version of the task frees its name too. The bundle is queued for deletion from the object store in the same transaction, and the version can be imported again afterwards, also with other content: the job message pins the new sha256, and an agent that cached the old zip under the same version finds that it no longer matches and downloads it again.

```bash
curl -X DELETE -H "X-Requested-With: minzo" -b "$COOKIE" \
  https://ci.example.com/api/tasks/7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11/versions/1.2.0
```

| Answer | When |
|---|---|
| `204` | Deleted |
| `202` | The delete waits for approval: kind `task.delete` ([Approval requests](#approval-requests)) |
| `400 bad_request` | `{id}` is the name of a built-in task, which ships with the server and cannot be deleted |
| `403 forbidden` | Without `tasks.delete`, or with an API token (`session_only`) |
| `404 not_found` | No imported task has this id, or it has no such version |
| `409 in_use` | A run that has not finished uses the version: the run itself (queued or running, its plan pins the version) or one of its jobs that is queued or running. The message names the run, its pipeline and project; wait for it or cancel it |

A rerun of a finished run that used a deleted version fails the jobs that run the task, because the bundle is gone. Audited as `task.delete`, with the task id, name, deleted `versions` and their `sha256`, and `all: false`.

#### DELETE /api/tasks/{id}

Permission: `tasks.delete`, global role, **session only** (since 2026-12-26). Deletes every imported version of the plugin task, of every major, and its name, so the name can be imported again, also under another id. The same rules and answers as [DELETE /api/tasks/{id}/versions/{version}](#delete-apitasksidversionsversion) apply: `409 in_use` while any version is used by a run that has not finished. Audited as `task.delete`, with `all: true`.

### /api/users

**Approval:** adding a user, deleting one and changing roles need the approval of another administrator from the start. The answer is then `202` with an [approval request](#approval-requests), and a one-time password is read from that request once it is approved.

Users have no project, so these permissions are judged on the caller's global roles. A user's own account is theirs: at Own, a caller reaches only their own account, and any other user is `404 not_found`.

| Route | Permission | Does |
|---|---|---|
| `GET /api/users` | `users.view` | Lists users that are not deleted, in id order; at Own, only the caller. Paginated. For a caller who also holds `users.edit` or `users.resetpassword`, each user has `recoveryCodesLeft` (`0` without two-step sign-in) and, with it on, `mfaEnrolledAt`; `online` (a session used in the last five minutes); and, after the first sign-in, `lastLoginAt` and `lastLoginVia` (`password` or `oidc`, the latter for every single sign-on). These five are in the list only |
| `GET /api/users/{id}` | `users.view` | One user, shaped like [GET /api/me](#get-apime) without `effective` |
| `POST /api/users` | `users.create`, signed-in session only | Creates a user |
| `PATCH /api/users/{id}` | `users.edit`; for `email`, `localLogin` and `ssoLogin` also `users.resetpassword` and a signed-in session | Changes `displayName`, `email`, `roles`, `localLogin` and `ssoLogin` |
| `POST /api/users/{id}/disable`, `POST /api/users/{id}/enable` | `users.disable` | Disables or enables the user (since M14b). Request body: none. Response `200 OK` with the user |
| `DELETE /api/users/{id}` | `users.disable`, signed-in session only | Deletes the user (since ADR 0052). Request body `{"confirm": "<username>"}`. Response `204 No Content` |
| `POST /api/users/{id}/password-reset` | `users.resetpassword`, signed-in session only | Issues a new one-time password |
| `GET /api/users/{id}/tokens`, `DELETE /api/users/{id}/tokens/{tokenId}` | `users.tokens` | Lists or revokes the user's API tokens |

```json
POST /api/users
{"username": "rm.lee", "email": "rm.lee@example.internal", "displayName": "R. Lee",
 "roles": [{"role": "release_manager", "project": "platform"}]}
```

```json
HTTP/1.1 201 Created
{"user": {"id": 3, "username": "rm.lee", "localLogin": true, "ssoLogin": false, "mustChangePassword": true, …}, "oneTimePassword": "…"}
```

- `localLogin` (default `true`) and `ssoLogin` (default `false`) say how the user may sign in (ADR 0070, [../sso.md](../sso.md#choose-how-each-user-signs-in)). Both off is `400`. `oneTimePassword` is in the answer only when `localLogin` is on. `ssoLogin` needs an `email` (`400`) that no other user has (`409 conflict`), unless the user is linked to a provider's account already.
- In `PATCH`, turning `localLogin` on adds `oneTimePassword` and `oneTimePasswordExpiresAt` to the answer, and the user's sessions and API tokens go on; turning it off deletes the password and ends the sessions that began with it. Turning `ssoLogin` off ends the sessions that began with single sign-on and keeps the link to the provider's account. Because it can open an account, a change takes the guards of a password reset.
- A username is 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, unique in any letter case (`409 conflict` otherwise). A display name is at most 100 characters, an email at most 254.
- `roles` may name several global roles (`"project": null`) and several roles for each project; they add up (ADR 0072). The same role twice in one place is `400 bad_request`, and so is an unknown role or project, and a role in a place its `assignable` does not allow ([/api/roles](#apiroles)): `role "deployer" can only be given in a project`.
- The one-time password is shown once. The user must replace it at the first sign-in with it. It works for `oneTimePasswordHours` ([PUT /api/auth/settings](#put-apiauthsettings)); while it waits, the user has `mustChangePassword` `true` and `oneTimePasswordExpiresAt`, which lies in the past once it has expired.
- In `PATCH`, an absent field stays as it is, and `"roles": []` removes every role. Since M14b, `PATCH` changes the profile and the role assignments only: a body with `disabled` is `400 bad_request`, as an unknown field. Use the disable and enable routes.
- Disabling a user ends their sessions and deletes their API tokens; enabling them brings none back. Disabling or enabling a user who already is so answers `200` and writes no audit row.
- A password reset returns `{"oneTimePassword": "…", "oneTimePasswordExpiresAt": "…"}`, ends the user's sessions and deletes their API tokens. For a user with `localLogin` off it is `409 local_off`.
- A delete frees the username for reuse (ADR 0052). Its roles, sessions, API tokens, sign-in identities, second factor, stars and personal notification channels are deleted first. A user that nothing in the history names is then removed outright. A user that runs, approvals, leases or audit entries name cannot be removed without orphaning that history, so the row is kept as a tombstone instead: marked deleted and disabled, its email and password cleared, and its username suffixed with `#<id>` so the plain name is free. Either way a new account can take the name. A deleted user is `404` on every `/api/users/{id}` route and leaves the list; to keep an account but stop sign-in, disable it instead (reversible). A `confirm` that is not the username exactly is `400 confirm_mismatch`; only a global Admin can delete their own account, while another enabled one remains; anyone else is `409 own_account`.
- `initial` is `true` on the installation's first account, the one the first-run setup or `bootstrap-admin` made. It cannot disable or delete itself (`409 own_account`); another global Admin can.
- Audited as `user.create`, `user.update` (the changed profile fields and sign-in options), `role.assign` and `role.revoke` (one row per assignment added or removed), `user.disable`, `user.enable`, `user.delete` (the username and roles) and `user.password_reset`.

Guards ([../rbac.md](../rbac.md#guards)):

| Case | Response |
|---|---|
| A create or `PATCH` adds or removes an assignment whose role grants a permission the caller does not hold, in that assignment's project (globally for a global assignment), at the same or a wider scope | `403 escalation`, naming the missing permissions: `you do not hold roles.edit, users.disable` |
| A password reset, disable, enable or delete of a user who holds such an assignment: the action takes over or locks out the account, so the caller must cover every grant the user holds | `403 escalation` |
| A caller without a global Admin assignment changes their own role assignments, so no one makes themselves an approver | `403 self_assignment` |
| A `PATCH` that removes, or a disable or delete that ends, the last enabled global Admin assignment | `409 last_admin` |

### /api/roles

A role is a named set of grants over the permission catalogue, each at `all` or `own` (since M14b, [../rbac.md](../rbac.md#roles)). The built-in `admin` role holds every permission at `all`, including permissions a later release adds, and cannot be changed. Roles have no project, so the write permissions are judged on the caller's global roles.

| Route | Permission | Does |
|---|---|---|
| `GET /api/roles` | a signed-in caller | Lists every role, the built-in ones first. `grants` and `holders` only for a caller who holds `roles.view`; `assignable` for everyone |
| `POST /api/roles` | `roles.create` | Creates a role. Response `201 Created` with the role |
| `PATCH /api/roles/{id}` | `roles.edit` | Changes `name`, `description`, `assignable` or `grants`; an absent field stays as it is. The caller must hold the role's current grants as well as the new ones (`403 escalation`). Response `200 OK` with the role |
| `DELETE /api/roles/{id}` | `roles.delete` | Deletes a role that no user holds and no approval check names. Response `204 No Content` |

```json
GET /api/roles
{
  "items": [
    {"id": "viewer", "name": "Viewer", "description": "", "assignable": "both",
     "grants": {"dashboard.view": "all", "pipelines.view": "all", "runs.view": "all", "guide.view": "all"},
     "holders": [{"userId": 7, "username": "ana.lim", "project": null},
                 {"userId": 9, "username": "dev.tan", "project": "platform"}]},
    {"id": "own", "name": "Own", "description": "", "assignable": "both", "grants": {"pipelines.view": "own", "runs.view": "own", "…": "…"}, "holders": []}
  ],
  "nextCursor": null
}
```

Without `roles.view`, each item has only `id`, `name`, `description` and `assignable`, so the role pickers work for every caller. `holders` lists every assignment of the role, by username, with `project` `null` for a global assignment. The example is shortened. There is no clone route: the web UI copies a role's `grants` into a create body.

```json
POST /api/roles
{"id": "deployer", "name": "Deployer", "description": "Queues and reruns runs in one project.", "assignable": "project",
 "grants": {"pipelines.view": "all", "runs.view": "all", "runs.queue": "all", "runs.rerun": "own"}}
```

The answer is the role with `id`, `name`, `description`, `assignable` and `grants`, without `holders`.

| Field | Rule |
|---|---|
| `id` | Create only, required; it never changes, and `PATCH` with `id` is `400 bad_request`. Matches `^[a-z][a-z0-9_]{0,63}$`; an id typed with capitals is folded to lower case. An id in use is `409 conflict` |
| `name` | Required on create. 1 to 100 characters, not only spaces. Unique without regard to case: a new or changed name that equals another role's name in any case is `409 conflict` (roles that already share a name are left alone) |
| `description` | At most 500 characters |
| `assignable` | Where the role can be given (ADR 0073): `global`, `project` or `both`. Default `both` on create. `project` together with a grant of a permission that is judged `global` (`judged` in [GET /api/permissions](#get-apipermissions)) is `400 bad_request`, naming the permissions |
| `grants` | Permission id to `all` or `own`. A `PATCH` with `grants` replaces the whole map. An unknown permission, another scope, or `own` on a permission that is not ownable (`ownable` in [GET /api/permissions](#get-apipermissions)) is `400 bad_request` |

Errors:

| Case | Response |
|---|---|
| `PATCH` or `DELETE` of `admin` | `409 locked` |
| The grants include a permission the caller does not hold globally at the same or a wider scope | `403 escalation`, naming the missing permissions |
| `DELETE` of a role that a user holds, an environment approval check names in `approverRoles`, or a sign-in provider's group mapping gives | `409 in_use`, naming each use: `role deployer is in use: held by dev.tan in platform; named by the approval check of platform/production` |
| A `PATCH` of `assignable` while a user holds the role, or a sign-in provider's group mapping gives it, in a place the new value does not allow | `409 in_use`, naming each use: `role deployer is in use: held by dev.tan globally; given globally by a group mapping of Corp` |
| An unknown role id on `PATCH` or `DELETE` | `404 not_found` |

Audited as `role.create` (name, description, `assignable` and grants), `role.update` (name, description and `assignable`, with the values before under `before`, and the `old` and `new` grants) and `role.delete` (what the role was).

### GET /api/permissions

Permission: a signed-in caller (since M14b). The permission catalogue, in sidebar menu order, on one page: `nextCursor` is always `null`. It changes only with a release. The role editor and the menus read it.

```json
{
  "items": [
    {"id": "dashboard.view", "area": "Dashboard", "screen": "Dashboard", "label": "View the dashboard", "judged": "project", "ownable": true},
    {"id": "approvals.decide", "area": "Approvals", "screen": "Pipelines", "label": "Approve or reject releases", "judged": "project", "ownable": false},
    {"id": "pools.view", "area": "Pools", "screen": "Pools and agents", "label": "View pools", "judged": "global", "ownable": false},
    {"id": "guide.view", "area": "Guide", "screen": "Guide", "label": "Read the Guide", "judged": "any", "ownable": false}
  ],
  "nextCursor": null
}
```

| Field | Meaning |
|---|---|
| `id` | The permission id that routes, roles and `effective` use |
| `area`, `screen` | The group it belongs to, and the sidebar screen it is shown on |
| `label` | What it allows |
| `judged` | `project`: the widest scope over the caller's global roles and their roles in the item's project. `global`: judged on the global roles only, for objects with no project. `any`: the widest scope over every role the caller holds |
| `ownable` | `true` when a role may grant it at `own` |

## Audit log

### GET /api/audit

Permission: `audit.view`, global role. Newest first. At Own, only the rows whose actor is the caller are listed.

All four text filters match a **case-insensitive substring** (rebrand), served by trigram indexes
(migration 0054, [../security.md](../security.md#audit-log-integrity)); `%` and `_` in a value match
literally, and each field filters on its own (`targetId` no longer needs `targetType`). `q` is the
free-text search: every word must appear in at least one of the columns or the address. `address` and
`only=changes` have no index, so on a very large log they can be slow.

| Query | Filter |
|---|---|
| `actor` | Part of the actor's username or display name |
| `action` | Part of the event name, for example `role.` or `user.create` |
| `targetType`, `targetId` | Part of what was acted on |
| `q` | Each word appears in the actor, action, target type, target id or address |
| `address` | Exactly this client address (`data.address`) |
| `only` | `changes` for the rows with `old` and `new` values, or `failed` for what failed or was refused (`access.denied`, `auth.login_failed`, `auth.mfa_failed`, `auth.rate_limited`, `backup.restore_failed`) |
| `since`, `until` | RFC 3339 times; `since` is inclusive, `until` exclusive |

The endpoint serves two bodies. The dashboard uses **numbered pages**: `?page=` (from 1), `?limit=`
(the page size) and `?anchor=` (the stability anchor; see below) return `total`, `newer`, the effective
`anchor` and the page number. `?row=<id>` returns the page that holds that row (the chain's first
broken row). Without `page` or `row` the endpoint returns the **cursor** body (`items` + `nextCursor`)
for the CSV export, which walks the whole filtered history.

```json
{"items": [{"id": 88213, "at": "2026-10-20T09:12:44.512Z", "actor": "admin", "actorName": "Ana Admin", "action": "role.assign",
            "targetType": "user", "targetId": "3", "failed": false,
            "data": {"role": "release_manager", "project": "platform",
                     "address": "203.0.113.9", "userAgent": "Mozilla/5.0 …"}}],
 "total": 842, "capped": false, "failed": 12, "newer": 0, "anchor": 88213, "page": 1, "pageSize": 50}
```

| Field | Meaning |
|---|---|
| `total` | Matching rows at or below the anchor, capped at 10,000; `capped` is `true` when the real total is higher |
| `failed` | How many of those rows failed or were refused, capped the same way. On an item, whether it is one |
| `newer` | Matching rows above the anchor — events that arrived since paging began |
| `anchor` | The id the page is pinned to. The server pins the current head when the caller sends none; echo it back on later pages so rows do not shift as new events arrive |
| `page`, `pageSize` | The page returned (the server resolves `row` to its page) and its size |

`actor` is `null` for system actions. `actorName` is the actor's display name now, empty when they set none. The event list, and what `data` holds (the address, the browser, how the caller signed in, the `old` and `new` values of a change), are in [../rbac.md](../rbac.md#audit-log).

Since M14b the rows form a SHA-256 hash chain that the database will not let anyone edit ([../security.md](../security.md#audit-log-integrity)). The two routes below verify it and report its state. Both answer the same body:

```json
{
  "state": "verified",
  "checkedAt": "2026-10-23T10:02:11.418Z",
  "count": 88213,
  "head": {"seq": 88213, "hash": "9c1f…e4", "at": "2026-10-23T10:01:58.002Z"},
  "break": null,
  "unsealed": 2,
  "oldestUnsealedAt": "2026-10-23T10:02:10.950Z"
}
```

| Field | Meaning |
|---|---|
| `state` | `verified`, `broken`, or `unchecked` when no verify has run yet |
| `checkedAt` | When the last verify ran. `null` while `unchecked` |
| `count` | The sealed rows the last verify checked: every sealed row of a verified chain, the rows before the break of a broken one. `0` while `unchecked` |
| `head` | The last sealed row of a verified chain: `seq`, `hash` (64 hex digits) and `at`. `"<seq>:<hash>"` is the anchor form verify takes. `null` when the chain is broken, empty or unchecked |
| `break` | The first break of a broken chain: `kind`, and `seq` and `rowId`, each `null` when not known. `null` otherwise |
| `unsealed`, `oldestUnsealedAt` | The rows the sealer has not chained yet, read now, and the time of the oldest, `null` when there are none |

`break.kind` is one of `sequence gap`, `previous-hash mismatch`, `hash mismatch` or `anchor missing` (the anchor's sequence is gone, or holds another hash).

### POST /api/audit/verify

Permission: `audit.verify`, global role. Walks the whole chain in sequence order, stops at the first break and returns the result, `200 OK` with the body above. The body is optional:

```json
{"anchor": "88000:3b7f…a1"}
```

`anchor` is `<seq>:<hash>`, a sequence from 1 and 64 hex digits, taken from an `audit head` server log line or an earlier verify. With it, the verify also fails with `anchor missing` when the chain no longer holds that row with that hash. Only a verify without an anchor stores its result for [GET /api/audit/chain](#get-apiauditchain); an anchored one only returns it. A malformed anchor is `400 bad_request`: `anchor must be <sequence>:<64 hex digits>`.

One verify runs at a time in each server process: a second call while one runs answers `409 busy`. A full walk takes about 20 s at 2 million rows (TD-93). The command `minzo-server audit verify [--anchor <seq>:<hash>]` runs the same verify from the shell and exits 0 for a verified chain, 1 for a broken one and 2 for any error.

### GET /api/audit/chain

Permission: `audit.view`, global role. The result of the last verify, with the unsealed rows read now, in the body above. It does not walk the chain. `state` is `unchecked` until a verify has run.

## Guide

The Guide serves the documentation that ships with the server, as block trees the browser renders without HTML (since M14b, ADR 0022): the task pages, and since 2026-12-23 every page of `docs/` but the migration guides, the decision records and the plans. The pages are the server's embedded copies of those files, parsed once, on the first Guide request. If they do not parse, [GET /api/guide](#get-apiguide) and [GET /api/guide/{page}](#get-apiguidepage) answer `500 internal`; no other route is affected. Their Mermaid charts are SVG files drawn ahead by `deploy/server/scripts/charts.sh` and served by [GET /api/guide/charts/{file}](#get-apiguidechartsfile), because the CSP refuses the inline styles a chart drawn in the page needs.

### GET /api/guide

Permission: `guide.view`, judged on the widest scope of any role the caller holds, so a caller with a role only in some project has it too. The index: every task this server has, as [GET /api/tasks](#get-apitasks) lists it, in [../tasks/README.md](../tasks/README.md) order, the five authoring references, and the sections of the Guide's page tree. A catalogue task the server does not have is left out.

```json
{
  "tasks": [
    {"name": "ArtifactDownload@1", "page": "ArtifactDownload", "category": "Utility", "tier": "T1", "tierMeaning": "v1",
     "purpose": "Downloads artifacts from the current run, from a pipeline resource, or from a chosen run of another pipeline, and checks each one against its stored sha256."}
  ],
  "references": [
    {"page": "yaml-reference", "title": "…"},
    {"page": "expressions", "title": "…"},
    {"page": "variables", "title": "…"},
    {"page": "logging-commands", "title": "…"}
  ],
  "sections": [
    {"title": "Get started", "pages": [{"page": "getting-started", "title": "…"}, {"page": "overview", "title": "…"}]},
    {"title": "APIs", "pages": [{"page": "api-rest", "title": "…"}]}
  ]
}
```

| Field | Meaning |
|---|---|
| `name` | The task as a step names it, `<name>@<major>` |
| `page` | The Guide page id, for [GET /api/guide/{page}](#get-apiguidepage) |
| `category` | The catalogue heading the task is listed under |
| `tier`, `tierMeaning` | The task's tier and what the tier means, from the README's Tiers table |
| `purpose` | The catalogue's purpose line, as plain text |
| `sections` | The page tree's groups in order, each a `title` and its `pages`. A page id is the file's path under `docs/` without `.md`, in lower case, with `-` for `/`: `api/rest.md` is `api-rest` |

The answer is not paginated.

### GET /api/guide/{page}

Permission: `guide.view`. One page: its id, the text of its level-1 heading, and the blocks after it. An unknown page id, or the page of a task the server does not have, is `404 not_found`.

```json
{
  "page": "FileCopy",
  "title": "FileCopy@1",
  "blocks": [
    {"type": "quote", "blocks": [{"type": "paragraph", "inlines": [{"type": "text", "text": "Status: implemented in milestone M12."}]}]},
    {"type": "heading", "level": 2, "id": "purpose", "inlines": [{"type": "text", "text": "Purpose"}]},
    {"type": "paragraph", "inlines": [{"type": "text", "text": "… "}, {"type": "link", "page": "expressions", "anchor": "status-functions",
                                            "children": [{"type": "text", "text": "Status functions"}]}]},
    {"type": "code", "lang": "yaml", "text": "steps:\n  - task: FileCopy@1\n    …"}
  ]
}
```

The example is shortened.

A block's `type` says which fields it has; a field the type does not use, or an empty one, is left out:

| Block `type` | Fields |
|---|---|
| `heading` | `level` (1 to 6), `id` (the anchor a link names, derived as the git host derives it, with `-1`, `-2` on repeats), `inlines` |
| `paragraph` | `inlines` |
| `quote` | `blocks` |
| `list` | `ordered` (left out when `false`), `items`: each item is a list of blocks; a nested list is a `list` block inside an item |
| `table` | `align`, one entry per column (`""`, `left`, `center` or `right`); `header`, one inline list per column; `rows`, each with one inline list per column |
| `code` | `lang`, left out when the fence names none; `text`, the lines joined by `\n` |
| `chart` | A ```` ```mermaid ```` block: `chart`, the name of its drawn files ([GET /api/guide/charts/{file}](#get-apiguidechartsfile)); `text`, the Mermaid source, as for `code`; `title`, the text of the heading above it |

| Inline `type` | Fields |
|---|---|
| `text`, `code` | `text` |
| `em`, `strong` | `children` |
| `link` | `page` (a Guide page id), `anchor` (a heading `id` on that page; left out for the page's top) and `children` |

Only a link to another Guide page becomes a `link`. Any other link, such as a URL or a document the Guide does not carry, becomes its text, and raw HTML stays text.


### GET /api/guide/charts/{file}

Permission: `guide.view`. One drawn chart, `<chart>-light.svg` or `<chart>-dark.svg`, where `<chart>` is a `chart` block's `chart`: the first 16 hex digits of the SHA-256 of its Mermaid source. The answer is `image/svg+xml` with an `ETag` and `Cache-Control: no-cache`, `X-Content-Type-Options: nosniff` and `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'`, so a chart opened on its own styles itself but runs no script. Any other name is `404 not_found`.
## Webhooks

### POST /api/hooks/{connectionId}

No session, no API token, no `X-Requested-With`. The route sits outside the route table and RBAC. The server verifies the delivery with the connection's webhook secret (constant-time compare) and records its changes for the trigger queue ([../git-hosts.md](../git-hosts.md#4-deduplication)). It never fetches or compiles inside the host's request.

| Kind | Verification | Delivery id | Events recorded |
|---|---|---|---|
| `github` | `X-Hub-Signature-256: sha256=<hex>`: HMAC-SHA256 of the raw body with the webhook secret | `X-GitHub-Delivery` | `push`; `pull_request` with action `opened`, `reopened`, `synchronize`, `closed`, `ready_for_review`, `converted_to_draft`, or `edited` with a new base |
| `gitlab` | `X-Gitlab-Token`, equal to the secret | `Idempotency-Key`, else `X-Gitlab-Event-UUID` | `Push Hook`, `Tag Push Hook`; `Merge Request Hook` with action `open`, `reopen`, `update`, `close` or `merge` |
| `ms-git-repos` | `Authorization: Basic …` whose password is the secret; the user name is ignored | The payload's `id` | `git.push`; `git.pullrequest.created`, `git.pullrequest.updated` and `git.pullrequest.merged`, except pull requests from forks (TD-31) |
| `generic-git` | `X-Signature-256: sha256=<hex>`: HMAC-SHA256 of the raw body with the webhook secret | `X-Delivery-Id`, optional | A push only (below) |

`gitlab` and `ms-git-repos` are verified from the headers before the body is read. `github` and `generic-git` sign the body, so it is read first, up to 25 MiB.

A `generic-git` delivery is one push of one ref, which a `post-receive` hook can send for each updated ref:

```json
{"repository": "platform/app", "ref": "refs/heads/main", "before": "<40 hex>", "after": "<40 hex>"}
```

`repository` is the path under the connection URL. `before` is 40 zeros for a new ref and `after` is 40 zeros for a deleted one. Only refs under `refs/heads/` and `refs/tags/` count.

Example:

```http
POST /api/hooks/5
Content-Type: application/json
X-GitHub-Event: push
X-GitHub-Delivery: 5c1e7a10-…
X-Hub-Signature-256: sha256=3b7f…

{"ref": "refs/heads/main", "after": "9f1c2e7…", …}
```

| Response | When |
|---|---|
| `202 Accepted` | Verified. The changes are recorded for the trigger queue, which creates the runs. Also for an event the server ignores, a repeated delivery id, a repository the connection does not serve, and a verified body that is not JSON (logged) |
| `401 unauthorized` | Verification failed, the connection id is unknown, the connection is not a git kind, its `triggerMode` is `poll`, or it has no webhook secret. Every case has the same body, so the answer does not reveal which ids exist. No run is created |
| `413 too_large` | The body is over 25 MiB |
| `503 unavailable` | The server could not record the delivery; the host should deliver it again. Never `500`, because one host suspends a subscription after other error codes |

In `poll` mode the endpoint rejects every delivery for the connection. A connection without a webhook secret never accepts a delivery, in any mode ([../git-hosts.md](../git-hosts.md#2-trigger-modes)).

A delivery id seen on that connection in the last 10 minutes, on any replica, is acknowledged with `202` and ignored. The id is stored in the transaction that records the changes, so a delivery that failed can be delivered again. A delivery without an id is never treated as a repeat. A change is looked up only among the delivering connection's repositories, so one connection's secret cannot record a change of another connection's repository. See [../security.md](../security.md#webhook-verification).

## Retention

Since 2026-11-01 (ADR 0037). A retention policy says how many finished runs, and for how long, the leader keeps, and how long and how large a pipeline's build cache may grow. It exists at three levels: the global default, a project and a pipeline, each field falling back to the next wider level and then to the built-in default (keep every run, keep cache entries 7 days, no cache size limit, keep the current release of a production environment). Concepts and the rules for which runs are never deleted are in [../artifacts-and-redeploy.md](../artifacts-and-redeploy.md#retention-policy). The permissions are `retention.view`, `retention.edit` (both judged in the project) and `retentiondefaults.view` and `retentiondefaults.edit` (global; held by Admin only unless a role is given them), see [../rbac.md](../rbac.md).

A policy level is this object. Every field is optional on a write; `null` or a missing field inherits, `0` means no limit.

| Field | Range | Meaning |
|---|---|---|
| `keepRuns` | 0 to 100000 | The newest finished runs of each pipeline to keep |
| `keepDays` | 0 to 3650 | Days after a run finishes that it is kept |
| `cacheDays` | 0 to 3650 | Days after a `PipelineCache@1` entry is saved that it is kept |
| `cacheMaxMb` | 0 to 10000000 | Size one pipeline's cache may grow to, in MB; the least recently used entries go first |
| `keepProdReleases` | 0 to 1000 | The newest passing releases each production environment keeps (ADR 0061), for an environment that sets no `keepReleases` of its own. On the default and the project level only: `400 bad_request` on a pipeline |

`keepRuns` and `keepDays` combine so a run is kept if either limit keeps it: a finished run is deleted only when it is beyond the newest `keepRuns` runs of its pipeline (when `keepRuns` is above 0) **and** finished more than `keepDays` days ago (when `keepDays` is above 0). With both at 0 nothing is deleted.

Reads answer this body, where `policy` is the level's own fields, `inherited` what clearing them would give and `effective` what applies:

```json
{"policy": {"keepRuns": 20, "keepDays": null, "cacheDays": null, "cacheMaxMb": 500, "keepProdReleases": null},
 "inherited": {"keepRuns": 0, "keepDays": 0, "cacheDays": 7, "cacheMaxMb": 0, "keepProdReleases": 1},
 "effective": {"keepRuns": 20, "keepDays": 0, "cacheDays": 7, "cacheMaxMb": 500, "keepProdReleases": 1}}
```

### GET /api/retention/default

Permission: `retentiondefaults.view`, global. The global default policy, plus `settings`: `{"logRetentionDays": 30, "artifactRetentionDays": 30, "artifactKeepRuns": 10}`. All three are admin settings edited here (`PUT /api/retention/logs` and `PUT /api/retention/artifacts`). `logRetentionDays` falls back to the `MZ_LOG_RETENTION_DAYS` env var until set; `artifactRetentionDays` and `artifactKeepRuns` have no env var and fall back to a built-in default (30 days, 10 runs).

### PUT /api/retention/default

Permission: `retentiondefaults.edit`, global. Replaces the default with the body (a policy object). `400 bad_request` for a value out of range or an unknown field. Audit row `retention.update`, target `retention` `global`, with `before` and `after`. Answers `200` with the new level.

### PUT /api/retention/logs

Permission: `retentiondefaults.edit`, global. Sets how long the log lines of finished runs are kept, overriding `MZ_LOG_RETENTION_DAYS`. Body `{"logRetentionDays": N}` with `N` an integer from 0 to 3650; 0 keeps log lines for ever. `400 bad_request` out of range. Audit row `retention.update`, target `retention` `logs`. The log retention purger reads the value each pass, so a change takes effect within a tick. Answers `200` with the body.

### PUT /api/retention/artifacts

Permission: `retentiondefaults.edit`, global. Sets the artifact-retention window and the kept-runs count, which have no env var (built-in default 30 days, 10 runs). Body `{"artifactRetentionDays": D, "artifactKeepRuns": K}` with `D` an integer from 0 to 3650 (0 keeps artifacts for ever) and `K` an integer from 0 to 100000 (newest successful runs per pipeline that keep their artifacts whatever the window). `400 bad_request` out of range. Audit row `retention.update`, target `retention` `artifacts`. The artifact pruner reads both each pass, so a change takes effect within a tick. Answers `200` with the body.

### POST /api/retention/default/preview

Permission: `retentiondefaults.edit`, global. The dry run over every project: see [the preview body](#post-apiprojectspretentionpreview).

### GET /api/projects/{p}/retention

Permission: `retention.view` in the project. The project's level as above, plus the storage it uses:

| Field | Meaning |
|---|---|
| `usage` | `{runs, artifactBytes, cacheBytes, logBytesEstimate, logBytesIsEstimate}` for the whole project |
| `pipelines` | One item per pipeline: `id`, `name` and the same figures |

`artifactBytes` and `cacheBytes` are the sizes of the stored objects not yet pruned. Logs are counted in lines, not bytes: `logBytesEstimate` is the number of stored log lines, those not purged yet, times 100 bytes, and `logBytesIsEstimate` is always `true`. The run count, artifact bytes and log bytes cover only the runs the caller sees under `runs.view`. `404 not_found` for a project that does not exist.

### PUT /api/projects/{p}/retention

Permission: `retention.edit` in the project. Replaces the project's override with the body; a body with every field `null` or missing removes the override. Audit row `retention.update` (target `project:<name>`, with `before` and `after`). `200` with the new level.

### POST /api/projects/{p}/retention/preview

Permission: `retention.view` in the project. The dry run: which finished runs of the project the leader would delete now. The body is optional; `{"policy": {…}}` previews that policy as if it were the project's override, without saving it (the server stores it in a transaction it rolls back, then runs the very query the pruner runs, so the list is what the next pass deletes). Without a body the stored policy is read. Nothing is deleted and no audit row is written.

```json
{"count": 12, "capped": false, "artifactBytes": 48211093,
 "items": [{"id": 4, "project": "platform", "pipeline": "app", "number": 4, "buildNumber": "20261001.4", "result": "Succeeded", "finishedAt": "2026-10-01T09:30:00Z", "artifactBytes": 1048576}]}
```

`items` lists the oldest 100; `count` counts at most 10,000 and `capped` is `true` when more match. Only runs the caller sees under `runs.view` are counted and listed. A run that gets a pin or a deployment between the preview and the pass is skipped by the pass, so the pass can delete fewer runs than the preview listed, never more of the same policy.

A pass that deletes runs writes one `run.delete` row for each, with no actor, and one `retention.pass` row (target `retention` `runs`) with `deleted`, `skipped` and `artifactBytes`.

### GET /api/projects/{p}/pipelines/{id}/retention

Permission: `retention.view` in the project, and the pipeline visible to the caller. The pipeline's level, with `inherited` taken from its project and the default. `404 not_found` for a pipeline that is not in the project.

### PUT /api/projects/{p}/pipelines/{id}/retention

Permission: `retention.edit`. As the project route, for the pipeline; audit target `pipeline:<id>`.

### POST /api/projects/{p}/pipelines/{id}/retention/preview

Permission: `retention.view`. The dry run for one pipeline, as the project route.

## Backups

Since 2026-11-05 (ADR 0047). The server backs up its own database to S3 destinations on a schedule, encrypted to a public key whose private half it never holds. The operator guide is [../backup-and-restore.md](../backup-and-restore.md). Every route is global and needs `backups.view`, `backups.manage` or `backups.restore`; only Admin holds them by default ([../rbac.md](../rbac.md)). Every change writes an audit row: `backup.destination.create`, `backup.destination.update`, `backup.destination.delete`, `backup.destination.test`, `backup.job.create`, `backup.job.update`, `backup.job.delete`, `backup.job.run`, `backup.restore_start`, then `backup.restore` or `backup.restore_failed`.

A job is of one **kind**, fixed when it is created (since 2026-12-09, migration 0064). `database` is the encrypted `pg_dump` backup described here. `audit` backs up the audit log **incrementally**: each run writes only the sealed rows added since the job's last successful run, as JSON lines encrypted the same way, into a file of its own named `<prefix>/<job>/<UTC time>-<run>-seq<from>-<to>.minzo-audit`. A file holds at most 50,000 rows; when more are waiting, as on the first run over a long history, the run queues another, so the backlog drains in one pass as several files with consecutive ranges. A run that finds no new rows succeeds and stores no file. An audit job never deletes its files (its `keepLast` is ignored), because each file holds only its own rows. An audit backup cannot be restored; it is viewed with [Load](#audit-log-backups-load) on the Audit log. After a database restore, the audit log and each audit job's history go back to the backup's point, so the next audit run exports sequences again that an earlier file already holds; the new file has a new name and overwrites nothing.

While a restore runs, every API call answers `503` with code `maintenance` until the server restarts.

### GET /api/backups/destinations

Permission: `backups.view`. `{"items": [...]}`, each `{"id", "name", "type", "path", "bucket", "prefix", "region", "endpoint", "jobs", "updatedAt"}`, by name. `type` is `s3` or `local` (ADR 0050); a local destination has only `path`, its folder under `MZ_BACKUP_DIR`, and empty S3 fields. `jobs` counts the jobs that use it. No credential is stored: a destination is reached with the artifact store's (`AWS_*`); an empty `region` or `endpoint` uses `MZ_S3_REGION` or `MZ_S3_ENDPOINT`.

### POST /api/backups/destinations

Permission: `backups.manage`. Body `{"name", "type", "bucket", "prefix", "region", "endpoint"}` for an S3 bucket, or `{"name", "type": "local", "path"}` for a folder; `type` defaults to `s3`, and `prefix`, `region` and `endpoint` are optional. A local destination ignores the S3 fields, and `400 bad_request` refuses a `path` that is empty, longer than 200 characters, absolute, or has a character other than letters, digits, `.`, `_`, `-` and `/` or a `.` or `..` segment; a type other than `s3` or `local` is refused too. `400 bad_request` for a name of more than 100 characters, a bucket that is not an S3 bucket name or is `MZ_S3_BUCKET`, a prefix of more than 200 characters, a region that is not a region name, or an endpoint that is not an absolute http or https URL or that points at a loopback or link-local address. `409 conflict` for a taken name. Answers `201` with the destination.

### PUT /api/backups/destinations/{id}

Permission: `backups.manage`. Replaces the destination with the body, checked as on create. `409 in_use` when a job uses the destination and the body changes its type, folder, bucket or prefix: the jobs' backups are there. Answers `200`.

### DELETE /api/backups/destinations/{id}

Permission: `backups.manage`. `409 in_use` while a job uses it. Answers `204`. Audited as `backup.destination.delete`.

### POST /api/backups/destinations/{id}/test

Permission: `backups.manage`. Writes and deletes the object `<prefix>/.minzo-probe`, or the file `.minzo-probe` in a local destination's folder; a folder that leads out of `MZ_BACKUP_DIR` through a symlink fails the test. Answers `200` with `{"ok": true}` or `{"ok": false, "error": "..."}`. Audited as `backup.destination.test`, with the same result.

### GET /api/backups/jobs

Permission: `backups.view`. `{"items": [...], "database": "ci"}`. Each item is `{"id", "name", "kind", "destinationId", "destination", "cron", "keepLast", "enabled", "publicKey", "keyFingerprint", "updatedAt", "lastRun", "nextRun"}`; `kind` is `database` or `audit`; `lastRun` is the newest history row or `null`. `nextRun` is when the schedule next fires (UTC), or `null` for a disabled job or a schedule that does not fire within a year. `database` is the name a restore must be confirmed with.

### GET /api/backups/database

Permission: `backups.view`. Read-only: the database's size and every table of the server's schema, for the Overview tab of Database backups (ADR 0049). One catalogue query; no table data is read.

```json
{"database": "ci", "totalBytes": 48234496, "postgresVersion": "16.4",
 "tables": [{"name": "log_lines", "totalBytes": 20971520, "tableBytes": 15728640, "indexBytes": 5193728, "estimatedRows": 81234}, …]}
```

`tables` is sorted by `totalBytes` (the table, its indexes and TOAST: `pg_total_relation_size`), largest first. `tableBytes` is `pg_relation_size` and `indexBytes` `pg_indexes_size`. `estimatedRows` is the planner's estimate (`reltuples`), or the live-row count of `pg_stat_user_tables` for a table never analysed. Tables of other schemas are not listed (TD-282).

### POST /api/backups/jobs

Permission: `backups.manage`. Body `{"name", "kind", "destinationId", "cron", "keepLast", "enabled", "publicKey"}`. `kind` is `database` (the default) or `audit`. `cron` has five fields and is read in UTC. `keepLast`, 1 to 1000, is how many succeeded backups the job keeps; older ones are deleted from the bucket after each success. `enabled` defaults to `true`. `publicKey` is the line `minzo-server backup keygen` prints. `400 bad_request` for any of them out of shape, `404 not_found` for an unknown destination, `409 conflict` for a taken name. Answers `201` with the job.

### PUT /api/backups/jobs/{id}

Permission: `backups.manage`. Replaces the job with the body, checked as on create. The job keeps its kind: `kind` in the body is ignored. A job that has a backup, or one that runs or waits, keeps its destination, where its backups are: another `destinationId` is `409 in_use`. Delete the job and make a new one to move it. Answers `200`.

### DELETE /api/backups/jobs/{id}

Permission: `backups.manage`. Deletes the job and its history. Its objects stay in the bucket. Answers `204`. Audited as `backup.job.delete`.

### POST /api/backups/jobs/{id}/run

Permission: `backups.manage`. Queues a backup now; the leader runs one backup at a time across the cluster. Answers `202` with the history row. Audited as `backup.job.run`.

### GET /api/backups/jobs/{id}/runs

Permission: `backups.view`. The newest 100 history rows: `{"items": [{"id", "jobId", "trigger", "status", "queuedAt", "startedAt", "finishedAt", "sizeBytes", "objectKey", "error", "auditFromSeq", "auditToSeq"}]}`. `auditFromSeq` and `auditToSeq` are the audit chain sequences an audit run's file holds, `null` on a database run and on an audit run that found no new rows (whose `objectKey` is `null` too). `trigger` is `schedule`, `manual` or `safety` (taken before a live restore); `status` is `queued`, `running`, `succeeded` or `failed`.

### POST /api/backups/runs/{id}/restore

Permission: `backups.restore`, from a signed-in browser session (an API token is `403 session_only`), and the caller must hold every permission of the Admin role (`403 escalation` otherwise), because the restored users and roles replace today's. Replaces the whole database with a succeeded backup. Body `{"confirm": "<database>", "privateKey": "<the key file's text>", "acknowledgeMasterKey": false}`. The private key is used in memory and never stored or logged.

| Refusal | Answer |
|---|---|
| `confirm` is not the database name (`GET /api/backups/jobs` `database`) | `400 confirm_mismatch` |
| The row did not succeed, or it is an audit log backup | `409 not_restorable` |
| The key is not a private key, is not the job's key, or the backup does not decrypt | `400 bad_request` |
| The backup's schema is newer than this server | `400 bad_request` |
| The server cannot check that it wrote the backup: it was made under another `MZ_MASTER_KEY`, or before backups were signed (format 2). `acknowledgeMasterKey` no longer accepts it; restore such a file with `minzo-server restore --accept-master-key-mismatch` on the host | `409 not_verifiable` |
| A chunk does not carry this server's signature: the file was changed or sealed again by someone else | `400 bad_request` |

Otherwise it answers `202 {"status": "restoring", "backup": {header}}`. The server enters maintenance mode, stops its background work, takes a safety backup to the job's destination, restores in one transaction, migrates and exits so its restart policy starts it again. A failed restore leaves the data as it was; the server restarts either way.

### Audit log backups: Load

The Audit log's **Load** views an audit backup without importing it: the server decrypts the file with a private key the caller pastes, checks its chain on its own, and answers the rows; nothing is written to the live audit log. The three routes need `audit.view` over every row (a caller limited to their own rows is refused with `403 forbidden`, reason `audit_export`, because a file holds everyone's) and `backups.view`; only Admin holds both by default. The private key is used in the request only, never stored, logged or audited. Each view writes `audit.export_view`, with the run id or the file name, the sequences, the row count and whether the chain held.

#### GET /api/audit/exports

The newest 500 audit runs that stored a file: `{"items": [{"runId", "job", "finishedAt", "sizeBytes", "objectKey", "fromSeq", "toSeq"}]}`, newest first.

#### POST /api/audit/exports/{id}/load

Body `{"privateKey": "<the key file's text>"}`. `{id}` is a run id from the list above. `400 bad_request` for a key that is not a private key or does not decrypt the file, `409 not_viewable` for a run that is not a succeeded audit backup with a file. Answers `200`:

```json
{"source": "backup", "name": "audit/daily/20261209T030000Z-17-seq101-250.minzo-audit",
 "createdAt": "2026-12-09T03:00:01Z", "serverVersion": "1.4.0", "fromSeq": 101, "toSeq": 250,
 "chain": {"ok": true},
 "items": [{"id", "at", "actor", "action", "targetType", "targetId", "data", "seq"}, …]}
```

`items` are newest first, in the shape of [GET /api/audit](#get-apiaudit) plus `seq`; `actor` is the username when the file was written. `chain.ok` is `false` when a row's hash does not match its content or does not link to the row before, with `breakKind` (`hash mismatch`, `previous-hash mismatch` or `sequence gap`) and `breakSeq`. The check covers the file on its own, not its link to the live log.

#### POST /api/audit/exports/upload

The same view of a file from the caller's computer, sent as `multipart/form-data` with the fields `privateKey` and `file`. A file over 64 MiB, or one that decrypts to more, is `413 too_large`. A database backup is refused with `400 bad_request`.

## Single sign-on and second factor

Since 2026-11-06 (ADR 0048); since 2026-12-02 a provider may speak plain OAuth 2.0 instead (ADR 0063). Sign-in through OpenID Connect or OAuth 2.0 providers, and a TOTP second factor for local accounts. The set-up guide is [../sso.md](../sso.md). The provider and settings routes are global and need `auth.view` or `auth.manage`; only Admin holds them by default ([../rbac.md](../rbac.md)). Audit rows: `auth.oidc_provider_create`, `auth.oidc_provider_update`, `auth.oidc_provider_delete`, `auth.settings_update`, `auth.login` (with `"via": "oidc"`), `auth.login_failed`, `auth.mfa_failed`, `user.identity_link`, `user.mfa_enrol`, `user.mfa_disable`, `user.mfa_reset`.

### GET /api/auth/sso

Permission: none. Needs `X-Requested-With: minzo`. The sign-in page's buttons: `{"providers": [{"id": 1, "label": "Sign in with Corp"}]}`, enabled providers only.

### POST /api/auth/oidc/{id}/start

Permission: none. Needs `X-Requested-With: minzo`. Body `{"next": "/p/web"}` (optional; a path on this site, anything else becomes `/`). Sets the cookie `__Host-mz_oidc` (`SameSite=Lax`, ten minutes) that seals the state, nonce (`"oidc"` providers only) and PKCE verifier, and answers `{"url": "https://idp…/authorize?…"}` for the browser to go to. `404` for an unknown or disabled provider, `409 no_public_url` without `MZ_PUBLIC_URL`, `502 provider_unreachable` when discovery fails.

### GET /api/auth/oidc/callback

Permission: none; the provider redirects the browser here, so no `X-Requested-With` is needed. The redirect URI to register with the provider is `MZ_PUBLIC_URL` followed by `/api/auth/oidc/callback`. On success it starts a session and answers `303` to `next`. On failure it answers `303` to `/login?sso_error=<code>`, where code is `expired` (state cookie missing, old or not matching), `denied` (the provider returned an error), `provider` (discovery, the code exchange or the userinfo call failed), `token` (the ID token failed a check, or the userinfo response carried no account id), `domain` (no verified email in an allowed domain), `no_account` (no linked user and auto-create is off), `not_allowed` (the user's `ssoLogin` is off), `disabled` or `internal`. A refusal saves no link and applies no group role. Never the provider's or the token's text.

### POST /api/auth/mfa

Permission: none. Needs `X-Requested-With: minzo`. Body `{"token": "…", "code": "123456"}`; `code` is a 6-digit TOTP code or a recovery code (`abcd-efgh-ijkl-mnop`, case and dashes ignored). Counts against the login limits. Answers like a login: `200` with the session cookie and `{"user": …}`. A code works once. `401 unauthorized` for a wrong or used code, `401 mfa_expired` for an expired or forged token or one from before a password change, `429 rate_limited`. After five wrong 6-digit codes in a row the factor locks for a growing time (doubling from one minute, capped at a day), and every code attempt answers `429 rate_limited` until the lock passes; this is per user, so it holds across addresses, and a recovery code is neither counted nor blocked, so the owner keeps a way in.

Since 2026-11-11 (ADR 0051) the body may add `"code2"`: then `code` and `code2` are two consecutive TOTP codes, the second the one the app shows now, and the call resyncs the device's clock (up to 10 minutes either way) and signs in. Codes at or before the last accepted one are refused with `401 unauthorized`. The audit row is `auth.login` with `"mfa": "resync"`.

### GET /api/auth/providers

Permission: `auth.view`. `{"items": [...], "redirectUri": "https://ci.example.com/api/auth/oidc/callback"}`, each `{"id", "kind", "name", "issuer", "clientId", "scopes", "buttonLabel", "enabled", "allowedDomains", "groupClaim", "groupRoles": [{"group", "role", "project"}], "autoCreate", "linkByEmail", "allowPrivate", "authUrl", "tokenUrl", "userinfoUrl", "tokenAuth", "subClaim", "emailClaim", "nameClaim", "usernameClaim", "trustEmail", "updatedAt"}`. The client secret is never returned. `kind` is `"oidc"` or `"oauth2"`; the nine fields from `authUrl` on belong to `"oauth2"` and are empty or at their defaults otherwise.

### POST /api/auth/providers

Permission: `auth.manage`. Body as an item plus `"clientSecret"`, without `id` and `updatedAt`. `kind` is `"oidc"` (the default when absent) or `"oauth2"`; `scopes` must be space-separated; `groupRoles` need a `groupClaim`, an existing role and, for `project`, an existing project, and each entry whose group the sign-in names gives its role; the role must allow the place (`assignable`, [/api/roles](#apiroles)); `allowedDomains` are domain names. `400 bad_request` otherwise, `409 conflict` for a taken name. A role in `groupRoles` follows the guards of a role assignment: `403 escalation` or `403 approver_role` ([/api/users](#apiusers)). `enabled` together with `linkByEmail` or with `"kind": "oauth2"` is `403 escalation` unless the caller holds every permission of the Admin role, because such a provider can open every account. So is any create, and an update that turns a provider on or changes `issuer`, `authUrl`, `tokenUrl`, `userinfoUrl` or `allowPrivate`, also of one that is off: every provider shares one redirect URI, so an enabled one can be sent the codes of another. Answers `201` with the provider.

For `"oidc"`: `issuer` must be https without user info, query or fragment, and `scopes` must include `openid` (default `openid profile email`). The `authUrl`, `tokenUrl`, `userinfoUrl` and `trustEmail` of the body are ignored and stored empty.

For `"oauth2"`: `authUrl`, `tokenUrl` and `userinfoUrl` are required and must each be https with a host, no user info and no fragment (a query is allowed); `tokenAuth` is `"client_secret_basic"` (default) or `"client_secret_post"`; `subClaim` (default `"sub"`) and any of `emailClaim`, `nameClaim`, `usernameClaim` that is set must be claim names of letters, digits and `_ . : / -`; `issuer` is ignored, because the server records the provider's accounts under `oauth2:<userinfoUrl>#<subClaim>`.

### PUT /api/auth/providers/{id}

Permission: `auth.manage`. Replaces the provider; an empty or absent `clientSecret` keeps the stored one, except that a new `issuer` (`"oidc"`) or `tokenUrl` (`"oauth2"`) needs it again (`400 bad_request`), so the stored secret only goes where it was given for. A `kind` other than the stored one is `400 bad_request`: the provider's accounts are recorded under it. For `"oauth2"` the account namespace follows `userinfoUrl` and `subClaim`, so a new value of either means the provider's next sign-ins are new people, as a new `issuer` does for `"oidc"`. Answers `200`.

### DELETE /api/auth/providers/{id}

Permission: `auth.manage`. Users and their links stay; role assignments the provider's mapping made become hand-made ones. `204`.

### POST /api/auth/providers/{id}/test

Permission: `auth.manage`. For an `"oidc"` provider it fetches the discovery document afresh: `{"ok": true, "kind": "oidc", "fetched": true, "authorizationEndpoint", "tokenEndpoint", "jwksUri"}` or `{"ok": false, "error": "…"}`. For an `"oauth2"` provider nothing is fetched, because there is no discovery document: `{"ok": true, "kind": "oauth2", "fetched": false, "authorizationEndpoint", "tokenEndpoint", "userinfoUrl"}`.

### GET /api/auth/settings

Permission: any of `auth.view`, `security.view` or `mfa.view`. The row backs three Organization-preferences tabs with three permissions (Single sign-on, Security, MFA), so the route is only signed-in and the handler admits any of the three and refuses a caller with none, as `GET /api/roles` does for `roles.view` (rebrand). The sign-in settings and the sign-in policy (ADR 0057):

```json
{
  "requireMfa": false,
  "passwordMinLength": 12, "passwordMaxLength": 256, "passwordMinUnique": 1,
  "oneTimePasswordHours": 72,
  "passwordRequireUpper": false, "passwordRequireLower": false,
  "passwordRequireDigit": false, "passwordRequireSymbol": false,
  "sessionIdleMinutes": 720, "sessionAbsoluteHours": 168,
  "lockoutThreshold": 0, "lockoutMinutes": 15,
  "tokenDefaultDays": 90, "tokenMaxDays": 365,
  "loginLimitAddress": 5, "loginLimitUserAddress": 5, "loginLimitUser": 50
}
```

### PUT /api/auth/settings

Permission: the route is only signed-in and the handler judges each changed field (rebrand). A caller with neither `security.manage` nor `mfa.manage` is refused outright, so a no-op write (which still audits) needs a manage. Then each changed key needs its own: `requireMfa` needs `mfa.manage`, and every policy field needs `security.manage`; a changed key whose permission is not held is `403`, and nothing is written. Body as the answer, and any subset of it: a key left out keeps its stored value. Answers the whole row. `requireSso` is gone since 2026-12-16 and sending it is `400`: each user has `localLogin` and `ssoLogin` instead ([/api/users](#apiusers)). `requireMfa` makes local accounts set up a second factor before anything else.

Each number has a range it must be inside, and `400 bad_request` names the first one that is not. The settings that replaced a value once fixed in the server binary cannot be switched off or widened without limit. The rebrand added stricter options on top of those — more password rules, and account lockout — and those an administrator turns on: a boolean defaults `false`, and `lockoutThreshold` is `0` for "off" (ADR 0057).

| Key | Type | Default | Range | What it decides |
|---|---|---|---|---|
| `passwordMinLength` | int | 12 | 12 to 128 | Shortest password `POST /api/me/password` accepts; never above `passwordMaxLength` |
| `passwordMaxLength` | int | 256 | 16 to 256 | Longest password accepted (argon2id, so the length is not a cost limit) |
| `passwordMinUnique` | int | 1 | 1 to 64 | Fewest distinct characters a password must use |
| `oneTimePasswordHours` | int | 72 | 1 to 720 | How long a new one-time password works; one already made keeps its time |
| `passwordRequireUpper` | bool | `false` | — | Require an uppercase letter |
| `passwordRequireLower` | bool | `false` | — | Require a lowercase letter |
| `passwordRequireDigit` | bool | `false` | — | Require a digit |
| `passwordRequireSymbol` | bool | `false` | — | Require a symbol (any Unicode punctuation or symbol; a space is not one) |
| `sessionIdleMinutes` | int | `MZ_SESSION_TTL`, else 720 | 5 to 10080 | A session unused for this long ends |
| `sessionAbsoluteHours` | int | 168 | 1 to 720 | A session ends this long after sign-in, however active |
| `lockoutThreshold` | int | 0 | 0 to 100 | Wrong-password sign-ins that lock an account; `0` turns lockout off. Global Admins are never locked |
| `lockoutMinutes` | int | 15 | 1 to 10080 | How long a locked account stays locked |
| `tokenDefaultDays` | int | 90 | 1 to 365, not above `tokenMaxDays` | `expiresInDays` of a new API token when the body names none |
| `tokenMaxDays` | int | 365 | 1 to 365 | Longest lifetime of an API token, and of a registration token's `expiresAt`, `/renew` and `/rotate` |
| `loginLimitAddress` | int | 5 | 1 to 100 | Sign-in attempts a minute from one address ([rbac.md](../rbac.md#login-rate-limit)) |
| `loginLimitUserAddress` | int | 5 | 1 to 100 | Sign-in attempts a minute for one user from one address |
| `loginLimitUser` | int | 50 | 1 to 1000 | Sign-in attempts a minute for one user from anywhere |

A locked account answers a correct password with the same `401` as a wrong one; only the `auth.login_failed` audit row, with `reason: "locked"`, records the lock, so the response does not tell that the username exists. The hash is checked whether or not the account is locked, so a locked account answers in the same time as a wrong password. A correct password, an administrator password reset and re-enabling a disabled account all clear the counters.

A saved change applies within 5 seconds on every replica, the one that served the call included: the numbers are read from a 5-second cache. The `auth.settings_update` audit row carries `data.changed`, the keys that changed.

## Organization

The organization tier (rebrand R2–R4): the application identity, the appearance and regional defaults with their per-field locks, and the brandings. The identity and the logo are public so the sign-in page and the browser tab can read them before any session exists; everything else needs an organization permission.

### GET /api/org/identity

Public, no session. The application name, the logo URL (`null` when none is set), and the tokens of the active branding, so the sign-in page and the browser tab paint the right name and look. The name and logo come from the active branding (each branding carries its own), so switching the active branding switches them with the palette. `product` is the agent's product name made from the application name — lower case letters, digits and single hyphens, starting with a letter, at most 20 characters, and `minzo` for the shipped `Minzo Dev` or a name with no letter; the install scripts name the agent's file `<product>-client` and the agent names its service and folders after it ([agents](../agents.md#minzo-client-commands-and-configure-flags)):

```json
{ "appName": "Minzo Dev", "product": "minzo", "logoUrl": "/api/org/brandings/1/logo",
  "branding": { "font": "geist", "radius": "10px", "light": {}, "dark": {} } }
```

It exposes only the name, the logo and token values, never counts, user lists or anything sensitive.

### GET /api/org/settings

Permission: `org.view`. The defaults, locks and the active and default branding ids:

```json
{ "activeBrandingId": "1", "defaultBrandingId": "1",
  "defaults": { "theme": "system", "font": "org", "textSize": "default", "landingPage": "dashboard", "pageSize": 10,
    "timeZone": "", "timeFormat": "auto", "dateFormat": "medium", "timestamps": "relative" },
  "locks": { "timeZone": true, "timeFormat": true, "dateFormat": true, "timestamps": true,
    "theme": false, "font": false, "textSize": false, "landingPage": false, "pageSize": false } }
```

### PUT /api/org/settings

Permission: `org.settings.manage`. Body `{"defaults": {…}, "locks": {…}}`, both as in the answer above and both whole. The defaults are validated with the same enums as a user's preferences. The brandings have their own routes below. Answers the whole row. A locked field stops users overriding that preference on their own account. Audited as `org.settings_update`.

### GET /api/org/smtp

Permission: `org.view`. The organization's outgoing-email (SMTP) settings, which every notification email uses. The password is never returned; `hasPassword` says whether one is stored:

```json
{ "host": "smtp.example.internal", "port": 587, "tls": "starttls",
  "from": "minzo@example.internal", "username": "minzo", "hasPassword": true }
```

An empty `host` means email is off. `tls` is `starttls`, `tls` or `none`. The row is seeded once at startup from the legacy `MZ_SMTP_*` environment variables when it is still unset and those variables are present; after that the server reads only this row, so changes here take effect with no restart.

### PUT /api/org/smtp

Permission: `org.settings.manage`. Body as the answer, with an extra write-only `password` and `clearPassword`:

```json
{ "host": "smtp.example.internal", "port": 587, "tls": "starttls",
  "from": "minzo@example.internal", "username": "minzo",
  "password": "…", "clearPassword": false }
```

When `host` is not empty, `port` is 1 to 65535, `tls` is one of the three values, and `from` is an email address. `password` is write-only: an empty value keeps the stored password, a value replaces it, and `clearPassword: true` removes it (the server then authenticates with none). The password is sealed before it is stored. Answers the row as `GET /api/org/smtp` does. Audited as `org.smtp_update`.

### POST /api/org/smtp/test

Permission: `org.settings.manage`. Sends a test email, using the stored settings, to one address:

```json
{ "to": "someone@example.internal" }
```

Answers `200` with `{"ok": true}` on success, or `{"ok": false, "error": "why"}` when the message could not be sent. A malformed `to` is `400`. Audited as `org.smtp_test`, with the address, `ok` and the error.

### GET /api/org/mcp

Permission: `org.view`. Whether the MCP endpoint, [`POST /api/mcp`](#post-apimcp), is served:

```json
{ "enabled": true }
```

On by default. The switch is stored in the database (migration 0063), so every replica reads the same value and a change applies at once.

### PUT /api/org/mcp

Permission: `org.settings.manage`. Body `{"enabled": false}` turns the endpoint off, `true` turns it on; a body without `enabled` is `400`. Answers as `GET /api/org/mcp`. Audited as `org.mcp_update`.

### GET /api/org/brandings

Permission: `branding.view`. `{"items": [ ... ], "activeBrandingId": "1", "defaultBrandingId": "1"}`, the seeded brandings first, each `{id, name, appName, isSeeded, hasLogo, font, radius, light, dark}` where `appName` is the application name this branding shows, `hasLogo` says whether it has its own logo, and `light` and `dark` are the token overrides the branding writes onto the shipped app.css variables. The active and default ids ride here too, so the Branding tab marks and applies a branding with `branding.view` alone, never needing `org.view` to read the settings row (rebrand).

### PUT /api/org/active-branding

Permission: `branding.manage`. Body `{"brandingId": "3"}`. Points the active branding at that id, re-skinning every screen; a narrow write so applying a branding is a branding action, not an org-settings one (rebrand). Answers the settings row. `400 bad_request` when `brandingId` is not a branding. Audited as `org.active_branding_update`.

### PUT /api/org/default-branding

Permission: `branding.manage`. Body `{"brandingId": "3"}`. Sets the organization default branding (the one a reset falls back to). Answers the settings row. `400 bad_request` when `brandingId` is not a branding. Audited as `org.default_branding_update`.

### POST /api/org/brandings

Permission: `branding.manage`. Body `{name, appName, font, radius, light, dark}`: `name` 1 to 60 characters, unique without regard to case, `appName` 1 to 20 characters with no two spaces or symbols in a row (new agents are named after it), `font` one of `geist`, `montserrat` or `system`, `radius` a pixel value such as `8px`, `light` and `dark` objects of token name to colour (at most 40 each). `201` with the new row, or `409 name_taken`. The logo is set separately with `POST /api/org/brandings/{id}/logo`. Audited as `org.branding_create`.

### PUT /api/org/brandings/{id}

Permission: `branding.manage`. Body as the create; an `appName` saved before its 20-character rule is accepted while it is unchanged. Edits any branding, seeded ones included. `200`, `404` for an unknown id, or `409 name_taken`. Audited as `org.branding_update`.

### DELETE /api/org/brandings/{id}

Permission: `branding.manage`. Deletes a custom branding; a seeded one is `409 seeded`. If it was the active or default branding, that selection falls back to Minzo default. `204`. Audited as `org.branding_delete`.

### GET /api/org/brandings/{id}/logo

Public, no session. The branding's logo bytes with their media type and an `ETag`; `304` on a matching `If-None-Match`, `404` when the branding has no logo. Served same-origin because the Content-Security-Policy's `img-src` allows only `'self'`.

### POST /api/org/brandings/{id}/logo

Permission: `branding.manage`. The request body is the raw image bytes; the type is read from the magic bytes and must be PNG, JPEG or WebP (SVG is refused), at most 256 KB. Answers `{"logoUrl": "/api/org/brandings/{id}/logo", "logoType": "image/png"}`; `404` for an unknown id. Audited as `org.branding_logo_update`.

### DELETE /api/org/brandings/{id}/logo

Permission: `branding.manage`. Clears the branding's logo; its mark falls back to the product mark. `204`, or `404` for an unknown id. Audited as `org.branding_logo_delete`.

### GET /api/mfa/users

Permission: `mfa.view`. Every user's two-step sign-in status for the MFA tab of Organization preferences (rebrand): a paged `{"items": [ ... ]}` of `{id, username, displayName, mfaEnabled, mfaEnrolledAt, recoveryCodesLeft, ...}`, the same shape as `GET /api/users` but always carrying `mfaEnrolledAt` and `recoveryCodesLeft` (an unenrolled user reads `0`), because `mfa.view` is itself the administrative permission `GET /api/users` withholds that map behind. Its own route and permission, split off `users.view`, so two-step can be administered without the user directory. Lists everyone, never owner-scoped.

### GET /api/me/mfa

Permission: a signed-in caller. `{"enabled": true, "required": false, "recoveryCodesLeft": 9, "hasPassword": true}`.

### POST /api/me/mfa

Permission: a signed-in session. Starts the set-up with a new secret: `{"secret": "BASE32…", "uri": "otpauth://totp/Minzo%20Dev:rm.lee?secret=…&issuer=Minzo+Dev"}`. Not in force until confirmed. `409 conflict` when a second factor is on, `409 sso_account` for an account without a password.

### POST /api/me/mfa/confirm

Permission: a signed-in session. Body `{"code": "123456"}`. Turns the second factor on and answers `{"recoveryCodes": ["abcd-efgh-ijkl-mnop", …]}`, ten codes, shown once. `400 bad_request` for a wrong code, `409 conflict` without a started set-up.

### DELETE /api/me/mfa

Permission: a signed-in session. Body `{"code": "…"}`, a current code or a recovery code. Counts against the username login limits. `204`, `400 bad_code` for a wrong code (not 401, which would end the session), `409 mfa_required` while the setting requires a second factor.

### POST /api/me/mfa/resync

Permission: a signed-in session. Body `{"code1": "123456", "code2": "234567"}`, two consecutive codes, `code2` the one the app shows now. Finds the device's clock drift within 10 minutes and checks later codes with it (ADR 0051). Counts against the username login limits. `204`, `400 bad_request` without both codes, `400 bad_code` when no drift fits, the codes were used already or no factor is on. Audit `user.mfa_resync` with `offsetSteps`.

### POST /api/me/mfa/reset

Permission: a signed-in session. Body `{"password": "…", "code": "…"}`, the current password and a current code or an unused recovery code. Removes the second factor and recovery codes and ends the caller's other sessions. Allowed while the setting requires a second factor: the caller must then set one up again. Counts against the username login limits. `204`, `403 forbidden` (`bad_password`) for a wrong password (checked first, so no code is spent), `400 bad_code` for a wrong code, `409 sso_account` for an account without a password. Audit `user.mfa_self_reset`.

### POST /api/users/{id}/mfa-reset

Permission: `mfa.manage`, a signed-in session, with the guards of a password reset. Removes the user's second factor and recovery codes and ends the user's sessions. `204`, `404` when the user has none, `409 own_account` for the caller's own account (use `POST /api/me/mfa/reset`).

### POST /api/users/{id}/mfa-resync

Permission: `mfa.manage`, a signed-in session, with the guards of a password reset. Body as `POST /api/me/mfa/resync`, with codes the user reads out. Counts against the user's login limits, after the guards. `204`, `400 bad_code` when no drift fits, `409 own_account` for the caller's own account. Audit `user.mfa_resync` with the admin as actor.

## MCP

Since 2026-11-21 (ADR 0059). One route, which speaks the Model Context Protocol to an assistant such as Claude Code or Claude Desktop. The tool list, the client configuration, a `curl` smoke test and the prompt-injection warning are in [mcp.md](mcp.md); this page carries only the route.

### POST /api/mcp

Permission: a signed-in caller holding an **API token**. A browser session is refused with `403 forbidden`, and the `access.denied` audit row has the reason `token_only`, as a session-only route refuses a token with `session_only`. Streamable HTTP, stateless, answering JSON: send `Content-Type: application/json` and an `Accept` header holding both `application/json` and `text/event-stream`. Any other method on this address is an unserved route, so it answers `404 not_found`, and so does this one while it is turned off in Organization preferences ([`PUT /api/org/mcp`](#put-apiorgmcp)).

The body and the answer are JSON-RPC 2.0 as the protocol defines them; `initialize`, `tools/list` and `tools/call` are the methods a client uses. Each tool is a loopback: it builds a request for one fixed route on this page and runs it through the same gates, so a tool does exactly what the token could do with `curl`, with that route's permission and that route's audit row. There is no MCP permission and no MCP token kind.

An action tool (`queue_run`, `cancel_run`, `rerun_stage`) writes an `mcp.tool` audit row with the tool name, arguments, route and inner status, beside the row its route writes. Read tools write none of their own. A refused inner call comes back as a tool result with `isError` and the REST error message, not as a JSON-RPC error.

## Open items

- `{p}` is the project name.
- Settled after v1 (2026-10-29), with plugin tasks: `POST /api/tasks/import` takes the bundle zip as its body, and `GET /api/tasks` lists plugin tasks with `plugin`, `version`, `friendlyName`, `description` and `category` (ADR 0029). Since 2026-12-26 a plugin item also has `id` and every version of its major in `versions`, and the two delete routes take an import back (resolves TD-218).
- **TBD:** the identifier `ms-git-repos` itself (O2).
- **TBD:** editing a pipeline's `statusName` and pipeline-settings variables after creation (TD-79). `PATCH /api/projects/{p}/pipelines/{id}` changes the `folder`, and `PATCH /api/projects/{p}/pipelines/{id}/settings` the name, YAML path and default branch.
- Settled in M14b: permissions are catalogue ids, granted at All or Own, and `GET /api/permissions` lists them; `GET /api/me` carries `effective`; roles are created, edited and deleted through `/api/roles`, with the `locked`, `in_use` and `escalation` refusals and no clone route; user disable and enable have their own routes, and `PATCH /api/users/{id}` refuses `disabled`; `/api/regtokens` holds registration tokens, and the separate autoscaler kind it once kept apart merged into it in M1 (ADR 0056); create checks that each pool and environment exists; the audit chain routes and their shared body; the Guide routes and block trees; pipeline `folder`, the folder move and the Stages, Branches and Analytics routes; a create naming a connection the caller cannot see answers `404` instead of `422`; run `sourceMessage` (TD-77), the runs list stage strip (part of TD-76), artifact `stage`, and stage and job times and `dependsOn` in the timeline; the approval `runId` and `decidable` filters (part of TD-81); `GET /api/environments?project=` with `lastDeployment`, and `GET /api/environments/{id}/deployments` (TD-82); checks validation stays `422` for an unknown `approverRoles` role, not the `400` the plan's R30 named.
- Settled in M14: the SSE event format, resume with `Last-Event-ID` or `?after=`, the keepalive, the 5-minute lifetime and the per-replica cap ([GET /api/dispatches/{id}/logs?stream=1](#get-apidispatchesidlogsstream1-sse)); run `project`; `GET /api/runs` with `project` and `pipelineId` only; the pipeline `lastRun` and `failing=true` with `failedRun`; the parameters route, which reads declarations without a compile; `canApprove` and `cannotApproveReason` on approval items and decision answers; `GET /api/projects/{p}/deployments/current` with the live run and the mixed line; `GET /api/tasks` without `id`. The web UI's other additions are deferred with tech-debt ids ([../web-ui.md](../web-ui.md#16-api-additions-this-ui-needs)): runs list filters and the stage summary (TD-76), `sourceMessage` (TD-77), `waitedSeconds` (TD-78), pipeline edit (TD-79), artifact download (TD-80), approval filters and a single-approval read (TD-81), the environment deployments route and list fields (TD-82), the other deployed-where lines (TD-83), a single-pipeline `GET` (TD-84).
- Settled in M14e: the runs list filters and `facets` (resolves TD-76); `requestedFor`, `attempt`, `pinned` and `repositories` on runs; the timeline's attempts, `checks`, `carried`, `header`, `artifacts`, step `kind` and `inputs`; the rerun route and its `409` codes; the retention lease routes and the pin rules; the commit and changed paths of a run; pipeline favourites; the log `step`, `q`, `format=raw` and `ts` parameters and the step 0 cursor; the five routes of the New pipeline wizard. Not built: run tags (TD-126), a rerun that cascades to stages that already ran (TD-117), and writing a starter to a repository (TD-130).
- Settled in M11: the variable group and secure file routes. A group or file belongs to one project and needs no pipeline linking (TD-64).
- Settled in M6: the connection routes and `auth` per kind, `pollState` as a summary over the connection's repositories, the webhook headers, delivery ids and answers (`202` for a repeated delivery), `branch` as `main` or `refs/heads/main`, and `statusName` as 1 to 100 characters of any kind (the hosts limit the check name: [../git-hosts.md](../git-hosts.md#6-status-states-and-apis-per-host)).
- Settled in M7: the status values of runs, stages, job instances and dispatches ([Status values](#status-values)); the timeline shape, with step records left to M8; `gitStatus.state` as one platform-wide set that each host maps to its own names; `gitStatus` listing only the statuses the run owns, so a run that does not own its commit's status shows none; the shape of `statusState`; the cancel, authorize and stage start routes and their `409` cases.
- Settled in M8: the step records in the timeline; the logs route's query parameters, only `limit` and `cursor`, with no filter by step or start line (M14e added `step`, `q`, `format` and `ts`).
- Settled in M10: the checks routes take only the numeric environment id; the approval answer with `kind`, `project` and the `canceled` status; the `approval` and `lock` waiting reasons; job instance `issues` in the timeline. A route that reads one approval, the list's `project` and `runId` filters, and `canApprove` waited for the web UI (M14), which added `canApprove` only.
