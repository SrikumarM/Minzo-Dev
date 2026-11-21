# ADR 0022: Roles are user-defined sets of All or Own grants over a fixed catalogue, robots are never-expiring registration tokens, a leader-run sealer chains the audit log, and the server serves the Guide as block trees

> Status: Accepted for milestone M14b. Builds on [ADR 0012](0012-sessions-tokens-and-route-permissions.md) (sessions, route permissions), [ADR 0013](0013-agent-registration-claims-and-liveness.md) (registration tokens), [ADR 0006](0006-scheduler-leader-skip-locked.md) (leader lock), [ADR 0018](0018-environment-checks-approvals-and-locks.md) (approvals) and [ADR 0021](0021-web-ui-spa-embed-and-live-logs.md) (SPA embed, approval eligibility, polling).

This record explains how M14b replaces the four fixed roles with roles that admins define, how every user route judges a grant scoped to All or Own, how a role change reaches every replica, how robot tokens reuse the registration path, how the audit log becomes a SHA-256 hash chain that the database will not let anyone edit, and how the Guide reaches the browser. It also covers the smaller API additions for run history, approvals on the run page and the environment page. It is for anyone changing `internal/server/rbac`, the route table, the registration path, `audit_log`, the Guide or the screens that read them. The product rules are in the plan ([2026-10-23-1459](../plans/2026-10-23-1459-feat-ui-redesign-rbac-robots-audit-plan.md)); the user-facing rules are in [rbac.md](../rbac.md), [security.md](../security.md), [agents.md](../agents.md) and [web-ui.md](../web-ui.md), and the routes in [api/rest.md](../api/rest.md).

**Status:** Accepted (2026-10-23)

## Context

- Four roles and fifteen permissions are seeded by `migrations/0001_init.sql` (`roles`, `permissions`, `role_permissions`). `rbac.LoadMatrix` reads them once at start (`cli/serve.go`), and no route edits them. `Principal.Can` applies the docs/rbac.md override rule: a project assignment replaces the global one, except for permissions in `permissions.global_only`.
- A caller's assignments are already read on every request: `store.SessionUser` and `store.TokenUser` select `userCols`, which aggregates `user_roles`. Only the role-to-permission matrix is cached.
- `inProject` (`api/environments.go`) and `pathRun` (`api/runs.go`) answer `404` for an object whose project the caller cannot read and `403` for a missing action. Lists filter by `HasGlobalRole` or the caller's project names.
- `PATCH /api/users/{id}` can disable or demote the last enabled global Admin; only `bootstrap-admin` calls `store.CountEnabledGlobalAdmins`, under `store.LockBootstrap`.
- `registration_tokens.expires_at` is `NOT NULL`, capped at 365 days by the handler. `store.Register` upserts on `(pool_id, lower(name))`; `agents` has no link to the token that registered it, except in audit data. `minzo-client configure` passes the token through; the server checks only the `mz_` prefix.
- `audit_log` has no sequence or hash. Every writer inserts: `store.Audit`, the raw insert in `store.ExpireApproval`, and the `access.denied` write on the pool. No code updates or deletes audit rows.
- The leader lock (`internal/server/leader`) is held on its own connection; a replica learns it lost the lock only at its next ping, up to 5 s later. Advisory lock keys 1 to 3 are taken.
- `scripts/web.sh` sends only `web/` into the build container, so the SPA build cannot read `docs/`. 167 task pages and four authoring references live under `docs/`. `migrations/embed.go` shows the embed pattern for a top-level folder.
- `runs` has no commit message (TD-77); `pipelines` has no folder or creator; `environments`, `connections` and `variable_groups` have no creator; `secure_files.uploaded_by_user_id` and `runs.requested_by_user_id` exist. `run_jobs.environment` and `run_jobs_environment_idx` exist since ADR 0021.
- Constraints: no new Go module (docs/architecture.md section 4), `react` and `react-dom` only in the SPA, the CSP in `web/embed.go` unchanged. Scale: about 500 agents, tens of users, N replicas with no stickiness.

## Decision

**Permission catalogue**

- The catalogue is a Go slice in `internal/server/rbac/catalogue.go`, fixed by the product: each entry has an id, area, screen, label, how it is judged (Global, Project or Any) and whether it is ownable. It replaces the fifteen constants and the `permissions` table. `GET /api/permissions` serves it, and the SPA keeps no copy (`web/src/lib/roles.js` goes).
- Every route in `server.table()` maps to exactly one catalogue permission, to signed-in, or to public. The matrix test asserts that each route's permission is in the catalogue and that a Global-judged permission sits only on a Global route.
- `dashboard.view`, `projects.view` and, until the importer ships, `tasks.import` guard a screen and no route. The project picker stays signed-in.
- `PATCH /api/users/{id}` keeps profile and assignments (`users.edit`); disable and enable become `POST /api/users/{id}/disable` and `/enable` (`users.disable`), so one route has one permission.
- The approve and reject routes stay gated on the view permission (`approvals.view`). `eligibility()` keeps its order and checks `approvals.decide` where it checked `releases.approve`.

**Grants, scope and the checker**

- A role is an id, a name, a description and a set of grants. `role_grants(role_id, permission, scope)` stores each grant with scope `all` or `own`; non-ownable permissions are stored as `all`. `regtokens.create` and `robots.create` are not ownable: a registration token can re-register any agent name in its pools, which would move that agent, and its ownership, to an Own-scope creator. The role id `admin` has no rows: the checker gives it every catalogue permission at All, including ones a later release adds.
- `Principal.Scope(perm, project)` returns None, Own or All under the existing override rule; an Any-judged permission (`guide.view`) takes the widest scope over every assignment. `Can` stays as `Scope != None`. The route gate (`rbac.Require`) counts Own as a pass; the handler applies ownership.
- One helper, `access(c, perm, project, owned, what)`, replaces `inProject`: outside the area's view scope, or at Own view scope on an item the caller does not own, the answer is `404`; a visible item whose action is held only at Own, and not owned, is `403 own_scope`.
- Ownership per area is a Go function over the loaded row and a matching SQL predicate, kept side by side in the store with one test that runs both over the same fixtures. The plan's R18 table defines it, using new `created_by_user_id` columns on `pipelines`, `environments`, `connections` and `variable_groups`, the new `agents.registration_token_id`, and existing requester, uploader, creator and actor columns. Creators are backfilled from the `*.create` audit rows by target id; an item with none has no owner.
- Lists take a `store.Visibility` (global scope plus per-project scopes) that renders one `CASE` fragment over the project column, so one list honours Own in one project and All in another. Global lists take an owner id. Approvals filter projects in SQL and ownership in Go, because approver roles depend on the role in each project and approver names live in the approval's JSON snapshot.

**Role changes reach every replica**

- `rbac_state(version)` is one row that every role create, update or delete increments in its transaction. `userCols` selects it, so the user read every request already makes carries it. The matrix sits behind an atomic pointer; a request that sees a newer version reloads it once, under a mutex. Assignment changes need nothing new: assignments are read per request already.

**Guards**

- No escalation: a role's grant set must be covered by the caller's global grants at the same or wider scope, and a role edit must also cover the grants the role holds before it; an assignment's role must be covered by the caller's grants in that assignment's project. Removing or replacing an assignment needs the same cover, so a user administrator cannot demote an Admin they could not have made. Admin covers everything. The refusal is `403 escalation`, naming the missing permissions.
- Approver roles: approval eligibility goes by role id, so grant cover is not enough. A caller without a global Admin assignment cannot add an assignment of a role that an approval check's `approverRoles` names, or reset the password of or disable a holder of one, unless they hold that role in the assignment's project or globally: `403 approver_role`.
- Last Admin: the assignment change and disable take `store.LockBootstrap`, apply the change, and roll back with `409 last_admin` when `CountEnabledGlobalAdmins` is then zero. `bootstrap-admin` and `--force` are unchanged.
- `admin` refuses edit and delete with `409 locked`. A role still held by a user, or named in an approval check's `approverRoles`, refuses delete with `409 in_use`, listing each. `approverRoles` is validated against the live roles at save.

**Migration**

- `0011_access.sql` maps every `role_permissions` row to catalogue grants by the plan's R32 table, adds the `user` and `own` roles, keeps `admin`, `release_manager`, `developer` and `viewer` and every `user_roles` row, and drops `role_permissions` and `permissions`. A migration test checks, for every seeded role and every M14 route, globally and in a project, that the answer before and after is the same.

**Robot tokens**

- Robots are rows of `registration_tokens` with `kind = 'robot'`; `expires_at` becomes nullable, with checks that a token has an expiry, a robot has none, and a robot never auto-creates pools. `last_used_at` and `rotated_at` are added. Robots use the `mz_` prefix and the existing register route, so agents need no change.
- `store.Register` accepts `expires_at IS NULL` and records `last_used_at` and `agents.registration_token_id`. Before the upsert it reads the existing agent row `FOR UPDATE`; a robot that did not register that agent gets the same `401` as an unknown token, and the refusal is logged with name, pool and client address.
- Rotate replaces the hash in place, so the old value stops at once and agents keep their `mzs_` secrets. Robot create and rotate are session-only, like the other routes that mint a lasting credential. `/api/regtokens` lists tokens only, `/api/robots` robots only. Token and robot create check that each named pool and environment exists.

**Audit hash chain**

- `audit_log` gains `seq` (unique), `prev_hash` and `hash`. A row's hash is SHA-256 of the previous hash (32 zero bytes for sequence 1) followed by its canonical bytes: compact JSON of sequence, id, `at` (UTC, RFC 3339, microseconds), actor id or null, action, target type, target id and data, written in that fixed order. `data` is re-encoded from its stored text with sorted keys and numbers as stored. One function serves sealing and verifying.
- A trigger refuses DELETE and TRUNCATE, and refuses UPDATE except the one write that sets the chain fields on an unsealed row without changing any other column. No writer changes.
- The sealer runs in the leader term beside the scheduler. Each pass holds a new advisory lock (key 4) in its transaction, reads the head, takes up to 1,000 committed unsealed rows in id order, chains them and writes them in one statement. It runs every second until no unsealed row is left, so pre-M14b rows are sealed on the first pass after the upgrade. It logs the head (sequence, hash, time) every hour and at the start of each term.
- `auditchain.Verify` streams the chain in sequence order and stops at the first sequence gap, previous-hash mismatch or hash mismatch. With an anchor (`seq:hash` from a head log line) it also fails when that row is gone or changed. `ci-server audit verify [--anchor]` and `POST /api/audit/verify` (`audit.verify`) run it; only a verify without an anchor stores its result in `audit_chain_state`, so an anchor a caller made up cannot mark the shared state broken; `GET /api/audit/chain` (`audit.view`) returns that result and the count and age of unsealed rows for the Audit log header.

**Guide**

- `docs/embed.go` (package `docs`) embeds `tasks/*.md` and the four authoring references, and nothing under `docs/migration/`. `internal/server/guide` parses the Markdown subset the pages use into block trees once at start. A link to another embedded page becomes a Guide link; any other link becomes its text. Raw HTML stays text.
- `GET /api/guide` returns the task list (category, tier and purpose from `tasks/README.md`, `available` from `tasks.Catalog`) and the references; `GET /api/guide/{page}` returns one page's blocks. Both need `guide.view`. The SPA renders blocks as React elements, so no HTML string reaches the browser and the CSP stays as it is.

**Run history, approvals and environments**

- `pipelines.folder` holds a `/`-separated path, set at create and changed only by `PATCH /api/projects/{p}/pipelines/{id}` with `{folder}` (`pipelines.move`, audited as `pipeline.update`). Pipeline edit beyond that stays TD-79.
- `runs.source_message` stores the subject the run's display name carries, so a pipeline with `appendCommitMessageToRunName: false` stores none. Existing runs take it from their name.
- Runs list items carry their stage strip from one `run_stages` query per page. New reads under `runs.view`: a pipeline's `stages` (newest of the latest 50 runs per stage), `branches` (newest run per branch) and `analytics` (pass rate and average duration of the latest 50 completed runs). Timeline stages and jobs gain start and finish times and stage dependencies; artifacts gain their stage.
- `GET /api/approvals` gains `runId` (every status, with decisions) and `decidable=true` (pending approvals the caller can decide, across visible projects). The run page panel and the Dashboard badge read them; the Approvals inbox and menu go. `canApprove` and the approve call still share `eligibility()`.
- `GET /api/environments` items gain `lastDeployment`, and `GET /api/environments/{id}/deployments` pages one row per deployment job, both from `run_jobs` through `run_jobs_environment_idx` and both limited to runs the caller may see.
- No in-run rerun: it needs run, stage and job attempts the scheduler does not have.

**Shortcuts**

- This design takes TD-92 to TD-95: approvals Own filtering and `decidable` in Go after the SQL project filter (TD-92), a full-chain walk on every verify (TD-93), the Recent and All tabs reading every page of the pipeline list (TD-94), and `lastDeployment` and the deployments tab grouping `run_jobs` at read time (TD-95).

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Keep the catalogue in the `permissions` table | Low | The catalogue is fixed by the product and ships with the routes that use it; a table can drift from the route table, and Admin would need rows for every later permission. |
| An "own" role as a special case in the checker | Medium | Two paths in every handler; a scope per grant covers custom roles and Own with one path. |
| LISTEN/NOTIFY to drop the cached matrix | Medium | A notification is lost when the listener reconnects, so a poll is needed anyway; the version read rides on a query each request already makes. |
| Load the caller's grants on every request | Low | More queries for no gain over a version check; the matrix is small and changes rarely. |
| A time-limited matrix cache | Low | A change would apply after the TTL, not on the next request (R25). |
| Filter every list in Go | Low | Pages come back short and cursors drift; the SQL fragment keeps paged lists exact. |
| A separate `robots` table | Medium | Duplicates every column but the expiry, plus a second lookup, hash index and revoke path. |
| A rotation overlap window | Medium | A second live value for a case nobody raised; registered agents keep their own secrets. |
| Allow robot create and rotate with API tokens | Low | A stolen API token could mint a credential that never expires. |
| Hash each audit row at insert | High | A cross-replica lock held by every audited transaction until commit, with deadlock risk for handlers that audit mid-transaction. |
| A trigger that computes the hash | Medium | A trigger runs before commit and cannot see commit order, so concurrent inserts would fork the chain. |
| Hash PostgreSQL's `jsonb` text as is | Low | `jsonb` orders keys by length first, not the sorted order the plan fixes; a re-encoded form is also language-neutral. |
| Rely on the leader lock alone for the sealer | Low | A replica keeps running up to one ping interval after losing the lock; two passes could read the same head. |
| HMAC with a key outside the database | Medium | Deferred by the plan; the hourly anchor is the cheapest check a database superuser cannot reach. |
| Bundle the Guide into the SPA | Medium | The SPA build cannot read `docs/`, and availability comes from the server's task catalogue. |
| Serve the Guide as HTML strings | Low | Needs a sanitizer and breaks the rule that server text renders only as React text. |
| Store the commit subject even when the run name omits it | Low | The plan's AE17 wants the build number alone for such pipelines. |

## Consequences

**Positive**

- Admins define roles from one catalogue that covers every screen and route; Own needs no special code path.
- A role or assignment change applies on the next request on every replica, with no extra query.
- No user gains or loses access on upgrade, and the migration test proves it route by route.
- No grant path leads to Admin, and the platform cannot lose its last Admin through the API.
- Autoscaled agents register without expiry, while a leaked robot is cut off by rotate or revoke and cannot take over agent names it did not register.
- An edited or deleted audit row is refused by the database, and found by verify if the trigger was bypassed. An anchor also catches a whole-chain rewrite.
- The Guide stays in step with `docs/` on every build and needs no copy step; the browser gets no HTML and no outside link.
- TD-77, the stage-strip half of TD-76, the run filter of TD-81 and the list and tab halves of TD-82 are resolved.

**Negative**

- The catalogue changes only with a release; a new permission needs a code change and a docs/rbac.md row.
- A database superuser can still rewrite the whole chain; only a comparison with an anchor kept outside the database detects it.
- Rows inside the sealing lag (about a second) are not yet chained, though the trigger already protects them.
- Verify walks the whole chain each time, about 20 s at 2 million rows (TD-93).
- A robot's value never expires; the operator must keep it in the autoscaler's secret store and rotate it after any suspected exposure.
- `docs/` now holds a Go file, and the Guide page set is fixed by an embed pattern that must change with it.
- Approval lists and two environment reads keep read-time work (TD-92, TD-95).

## Revisit when

- Pending approvals across visible projects pass about 500: move approval ownership into SQL (TD-92).
- A full verify passes 30 s: verify from a checkpoint signed outside the database (TD-93).
- A project passes about 500 pipelines: server-side recent order and folder paging (TD-94).
- The environments list p95 passes 100 ms: write a deployment row on job completion (TD-95, with TD-88).
- Operators need chain evidence a superuser cannot forge: sign heads with a key kept outside the database, or push anchors to an external store.
- Users need scopes beyond All and Own (teams, groups) or roles assigned to groups.
- An autoscaler cannot swap robot values atomically: a rotation overlap window.
- Own-scoped lists over large projects get slow: index the `created_by_user_id` columns.
