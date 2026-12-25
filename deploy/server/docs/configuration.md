# Configuration

> Status: implemented in v1. A test checks that the variable tables below list exactly the `MZ_`
> variables `minzo-server` and `minzo-client` read. Plugin task import is implemented after v1
> (2026-10-29); agent externals are post-v1, except the MinGit built into the Windows agent.

This page lists every setting of `minzo-server` and `minzo-client`: server environment variables, agent
`configure` flags, file locations and TLS. It is for operators who install and run the platform.

## Server

### Commands

| Command | Purpose |
|---|---|
| `minzo-server serve` | Run the server (API, webhooks, agent API, git proxy, agent downloads, UI; the git poller and the trigger queue workers on every replica; watchdog, cron runner and scheduler when leader). Applies pending migrations first, then listens. Stops gracefully on `SIGINT` or `SIGTERM`: held job polls end at once with `204`, and other requests get up to 10 s to finish. |
| `minzo-server migrate` | Apply the embedded SQL migrations from `migrations/` and exit. Each file runs once, in its own transaction, under a database lock, so replicas starting together apply it once. A failed file leaves the database at the last applied migration; the command exits 1 naming the file. A database with a migration this binary does not have is refused. |
| `minzo-server bootstrap-admin --username admin [--force]` | Create the first global Admin, or re-enable that user as one, and print a one-time password on stdout. Refused while an enabled global Admin exists, unless `--force` is given to recover access. Since 2026-12-02 the ordinary first-run path is the browser ([First-run setup](#first-run-setup)); this command stays as the recovery and scripting path. See [rbac.md](rbac.md#bootstrap-admin). |
| `minzo-server setup-token [--rotate]` | Print the first-run setup token of an install that has no administrator yet, for `/signup`. Without `--rotate` it prints the current token, which it reads from `<MZ_STATE_DIR>/setup-token`: only the hash is in the database, so a host that has lost that file is told to rotate instead. `--rotate` expires the current token, mints a new one, rewrites the file and prints the new value. Both are refused, with status 1, once an enabled global Admin exists. Applies pending migrations first, like `migrate`. See [First-run setup](#first-run-setup). |
| `minzo-server audit verify [--anchor <seq>:<hash>]` | Walk the audit hash chain and print `verified` with the row count and head, or `broken` with the first break, then the unsealed rows. With `--anchor`, also fail when the chain no longer holds that row with that hash. Stores the result for the Audit log screen. Exits 0 when verified, 1 when broken and 2 on any error. Applies pending migrations first, like `migrate`. See [security.md](security.md#audit-log-integrity). |
| `minzo-server seed-demo --i-understand-this-is-demo-data` | Fill a development database with sample data so every screen of the web UI has rows. Refuses with status 2, before it writes anything, unless every guard holds. **Development databases only; the data cannot be removed.** See [Demo data](#demo-data-seed-demo). |
| `minzo-server version` | Print the version. |
| `minzo-server backup keygen --out <file>` | Write a new database backup private key to `<file>` (mode 0600; an existing file is refused) and print its public key for a backup job. Needs no settings. See [backup-and-restore.md](backup-and-restore.md#1-make-a-key-pair). |
| `minzo-server restore --key <file> (--destination-url s3://<bucket>/<key> \| --file <path>) [--endpoint <url>] [--region <name>] [--force] [--accept-master-key-mismatch]` | Replace the database with an encrypted backup, then apply pending migrations. Run it before `serve`. Reads `MZ_DATABASE_URL`, and `MZ_S3_ENDPOINT`, `MZ_S3_REGION` and the `AWS_*` credentials for `--destination-url`. Refuses a database that has tables unless `--force`, a backup from a newer server, and, when `MZ_MASTER_KEY` is set and differs from the backup's, unless `--accept-master-key-mismatch`. Needs `pg_restore` and `psql`, which the image has. See [backup-and-restore.md](backup-and-restore.md#restore-into-a-fresh-container). |
| `minzo-server task import <dir\|zip>` | Import a plugin task bundle: check the folder or zip and its `task.yaml`, store the zip in the object store, record the task and write a `task.import` audit row. Reads the settings of `serve`, needs the object store (`MZ_S3_BUCKET`), and applies pending migrations first, like `migrate`. Prints `imported <name> <version> (<name>@<major>)`. Exits 1 on any error, such as a refused bundle or a version imported already. See [plugin-sdk.md](plugin-sdk.md#importing-a-bundle). |

### First-run setup

An install with no enabled global Admin cannot let anyone in, so `serve` mints a **setup token** at
start and tells you where to use it:

```
level=INFO msg="first-run setup token: mzt_… - open /signup to create the first administrator"
```

Open `/signup`, paste the token, and fill in the first administrator's username, email, display name
and password. That account is an enabled global Admin and adds everyone else from User management >
Users. There is no one-time password to replace: you chose this one.

The token is also written to `setup-token` in `MZ_STATE_DIR` (`/var/lib/minzo/setup-token` by
default) at mode `0600`, and deleted the moment it is claimed. It lasts 24 hours and works once.

- Missed the log line, and the file is there: `minzo-server setup-token`. Under Docker run it in the
  server's own container - `docker compose exec server /minzo-server setup-token` - because the file
  is in that container, not in a new one `docker compose run` would start.
- The file is gone - a container with no volume mounted at `MZ_STATE_DIR`, for example - or the token
  has expired: `minzo-server setup-token --rotate` prints a new one.
- A restart does **not** change the token while it is unexpired and unclaimed, so a restart loop
  does not leave you chasing values; the value is logged only by the start that minted it.

From the first claim on, `/signup` and all three `/api/setup` routes answer `404`, and `serve` mints
nothing and logs nothing ([rbac.md](rbac.md#first-run-setup), [security.md](security.md#first-run-setup)).

`bootstrap-admin` is still there for an install whose browser cannot reach it yet, for provisioning
scripts, and to recover an install whose administrators are locked out.

### Demo data (`seed-demo`)

> **Warning: run `seed-demo` on a development database only.**
>
> - The demo users and the audit rows it writes **cannot be removed**. Audit rows refuse every
>   UPDATE and DELETE, and the command has no reset. The only way back is to drop the database.
> - The guards below cannot tell a demo database from a **freshly bootstrapped real one**: a
>   database with an enabled Admin and no project passes all four. **The long flag
>   `--i-understand-this-is-demo-data` is the only protection against running the command on real
>   work.** Do not put it in a script or an alias that can reach a database you care about
>   (TD-124).

`minzo-server seed-demo --i-understand-this-is-demo-data` writes sample data so a new install can be
shown with every screen filled. It reads `MZ_DATABASE_URL` and `MZ_MASTER_KEY` (it seals the demo
connection, variable group and secure file secrets the way `serve` does), applies pending
migrations, and never starts a server. `serve` never runs it, and a test checks that `serve` cannot
import it.

It refuses with status 2, and writes nothing, unless all four guards hold:

1. The long flag `--i-understand-this-is-demo-data` is given.
2. An enabled global Admin exists, so the demo data has someone to sign in as; run
   `bootstrap-admin` first.
3. The database holds no run, pipeline or project outside the demo projects. A project is a demo
   project only when its name starts with `Demo-` and its `project.create` audit row carries
   `demo: true`, which only this command writes; a `Demo-` project a user made does not count.
4. `MZ_PUBLIC_URL`, when set, names a loopback host (`localhost`, `127.0.0.1` or `[::1]`).

What it writes, each part only when missing, so a second run prints `already seeded` and changes
nothing. A database seeded by an earlier version gains only what is new and cheap to add: the folder
records, the pins and the favourites below. It gets no new runs, because runs are written only for a
pipeline that has none:

- Projects `Demo-Shop` and `Demo-Platform`, the pools `demo-linux`, `Demo-Windows` and an empty
  `demo-spare`, six agents (idle, busy, disabled, offline), registration tokens that are active,
  expiring tomorrow, expired, revoked and used up, and two autoscaler tokens marked "only its own
  agents".
- The users `demo.admin` (a global Admin), `demo.alice`, `demo.bob`, `demo.carol`, `demo.dave`
  (disabled) and `demo.erin`, and the role `demo_deployer`. Every demo user has the password in
  `MZ_DEMO_PASSWORD`; when it is empty the command generates one and prints it once, on the line
  after the count. A demo user that exists keeps their password.
- Connections for each git host kind under the reserved `.invalid` domain, with sealed credentials
  that no host accepts. None polls or reports status, so nothing calls a host.
- Nine pipelines in folders, among them `shop/web` and `shop/api` (four folder records in all, two
  of them empty), runs backdated over 14 days in every state with Plans from the real compiler,
  approvals (pending, approved, rejected), environments with approval and branch checks, a VM
  environment, two variable groups, two secure files, and audit rows with `"demo": true`.
- Detailed job logs: every dispatch has step records from `Initialize job` (seq 0) to `Finalize
  job`, each with its kind, some with masked inputs (one secret shown as `***`), a header snapshot
  of the pool and agent, and log lines in the shapes the agent writes: the two Initialize groups,
  section lines, command lines, task statistics, a failing step with an error line and a group of
  40 lines, and one step of 600 lines (`web-ci` run 5, "Compile the application"). The seed writes
  these lines by hand (TD-136), and its artifacts are rows without objects
  in the bucket (TD-137).
- Reruns: `web-ci` run 3 has a second attempt of its Test stage, rerun in `failed` mode with two
  carried jobs, and `web-release` run 1 has a second attempt of its Build stage that published a
  second `drop`. Both runs are completed with `attempt` 2. A redeploy run of `web-release` run 1.
- Retention and favourites: `web-ci` run 4 is pinned by `demo.alice` and `api-release` run 2 by
  `demo.admin`. `demo.admin` stars `web-ci` and `api-release`, and `demo.alice` stars
  `web-release`.

The seed stands for a run history, not for a live system: the agents never poll, and the one
running job and the job that waits for an approval only look alive while the server keeps them so.
Start the demo server with `MZ_HEARTBEAT_TIMEOUT=720h`, or the watchdog marks the demo agents
offline after 45 s and fails the running job. The queued run is a fork pull request waiting for
authorization, because the scheduler starts any other queued run at once
(TD-125).

```sh
minzo-server migrate
minzo-server bootstrap-admin --username admin
MZ_PUBLIC_URL=http://localhost:8080 MZ_MASTER_KEY=...   minzo-server seed-demo --i-understand-this-is-demo-data
MZ_HEARTBEAT_TIMEOUT=720h minzo-server serve
```

### Upgrading with replicas running

When old and new replicas serve at the same time, a browser that loaded the web UI from one
replica can ask another for a hashed web asset that only the first one has, and get a `404`
(TD-99). Reload any browser tab that loaded during the upgrade window
once every replica runs the new version.

### Upgrading to M14 (migration 0010)

Migration `0010_web.sql` adds the column `run_jobs.environment`, fills it for every existing
deployment job from its run's plan, and adds three indexes: `runs_pipeline_id_idx`,
`run_jobs_environment_idx` and `dispatches_lifecycle_succeeded_idx`. The web UI's pipeline list
and What's deployed where read them.

1. Stop every old replica before you start a new one. An old replica that leads the scheduler
   still creates deployment jobs without `environment`; such a job is missing from What's
   deployed where until that pipeline deploys again.
2. Expect a pause. The migration runs in one transaction, so the column, the backfill and the
   index builds lock `run_jobs`, `runs` and `dispatches` until it commits. The pause grows with
   the size of those tables. Each statement waits at most 10 s for a lock (`lock_timeout`); when
   it times out, the migration fails, the server exits, and the next start tries again.
3. To roll back, stop the new replicas, then in one transaction run
   `DROP INDEX runs_pipeline_id_idx, run_jobs_environment_idx, dispatches_lifecycle_succeeded_idx;`,
   `ALTER TABLE run_jobs DROP COLUMN environment;` and
   `DELETE FROM schema_migrations WHERE version = 10;`. An older server refuses a database that
   still holds row 10.

### Upgrading to M14b (migration 0011)

Migration `0011_access.sql` replaces the fixed permissions with role grants over the permission
catalogue, adds the `user` and `own` roles, robots, item creators, pipeline folders, run commit
subjects and the audit hash chain (ADR 0022).
Every role keeps the access it had ([rbac.md](rbac.md#migration-from-m14)).

1. Back up the database first. The migration drops the tables `role_permissions` and
   `permissions`, and makes `audit_log` refuse every UPDATE, DELETE and TRUNCATE, so there is no
   rollback script: rolling back means restoring the backup and running the older server.
2. Stop every old replica before you start a new one. An old replica judges requests with the
   permissions it loaded at start, so it ignores role changes and Own scopes, and it does not
   know robots.
3. Expect a pause. The migration runs in one transaction, and its backfills scan `audit_log`
   to find each existing pipeline's, environment's, connection's and variable group's creator
   and each agent's registration token, so they lock `audit_log`, `agents`, `runs` and the
   item tables until it commits. The pause grows with the size of `audit_log`. Each statement
   waits at most 10 s for a lock (`lock_timeout`); when it times out, the migration fails, the
   server exits, and the next start tries again.
4. After the start, the sealer on the leader chains every earlier audit row in id order,
   1,000 rows per transaction, without stopping between batches. Until it is done the Audit
   log screen and `minzo-server audit verify` report unsealed rows. When none is left, run
   `minzo-server audit verify`, expect `verified` with every row, and keep the first `audit head`
   line from the server log as your anchor ([security.md](security.md#audit-log-integrity)).
5. Agents need no change: a robot uses the registration path and the registration token prefix.

### Upgrading to M14d (migration 0012)

Migration `0012_names_folders_renew.sql` makes project, pool and environment names unique
without case, adds the `pipeline_folders` table and grants the new permissions
(ADR 0025). It only moves forward: an older server refuses the database
afterwards, so upgrade the servers before the agents.

1. Upgrade all replicas together, or stop every old replica before you start a new one. Once 0012
   has run, an old binary's `INSERT INTO pools ... ON CONFLICT (name)` finds no matching unique
   constraint and fails, so an agent that registers against an old replica and auto-creates its
   pool gets an error until that replica is replaced.
2. Names are lowercase before this version, so the migration normally finds no pair that differs
   only by case. If a database holds such a pair, the migration stops with `these names collide`
   and the list of rows, for example `project web / Web`, and changes nothing. Rename or delete
   one of each pair, then start the server again.
3. The statements take brief locks and wait at most 10 s for each (`lock_timeout`); when one
   times out, the migration fails, the server exits, and the next start tries again.

### Upgrading to M14e (migration 0013)

Migration `0013_attempts_leases_favourites_logs.sql` adds stage attempts, retention pins, pipeline
favourites, the step kind and inputs of job logs and the dispatch header, and grants the new
permissions `runs.rerun` and `runs.retain` (ADR 0026).
It only moves forward: an older server refuses the database afterwards, so upgrade the servers
before the agents.

1. Upgrade all replicas together, or stop every old replica before you start a new one. An old
   replica does not know attempts: it would read the superseded rows of a stage that was rerun, and
   its scheduler would count them. Make no rerun until every replica runs the new version. The
   server does not hold a rerun back while versions are mixed, because replicas do not report their
   version (TD-140), so the upgrade procedure is the guard. Reload any
   browser tab that loaded during the window (TD-99).
2. Every role that holds `runs.queue` gets `runs.rerun` and `runs.retain` at the same scope, and the
   role matrix reloads on every replica ([rbac.md](rbac.md#migration-0013-m14e)). A role without
   `runs.queue` gets neither. Existing runs get attempt 1 and can be rerun.
3. Upgrade agents after the servers. An agent from before M14e keeps working: it does not send the
   `Initialize job` and `Finalize job` records or the step kind and inputs, so its logs lack them.
   A new agent on an old server loses those two records and the `kind` and `inputs` of its other
   records, but every step record arrives ([api/agent-protocol.md](api/agent-protocol.md#standard-records)).
4. The statements take brief locks and wait at most 10 s for each (`lock_timeout`); when one times
   out, the migration fails, the server exits, and the next start tries again. Adding a column
   with a default changes metadata only, but the new indexes on `run_stages`, `run_jobs` and
   `artifacts` are built while those tables are locked, so the pause grows with their size.

### Upgrading across the token merge

Robots are gone as a separate kind: they are registration tokens with **Only its own agents** set,
and migration `0035_tokens_merge_robots.sql` converts them (ADR 0056).

1. **Back up the database first.** The migration drops `registration_tokens.kind` and both of its
   CHECK constraints, so there is no rollback script: rolling back means restoring the backup and
   running the older image.
2. **Stop every old replica before you start a new one.** An old replica queries
   `WHERE kind = 'token'`, and once the column is gone those queries error at once.
3. **Every converted robot now expires, 365 days after the upgrade.** Its value keeps working and
   nothing changes for an agent already registered, but one year on, an autoscaler booting a new
   machine gets `401 unauthorized`. After upgrading, open **Tokens**, find the converted ones — they
   are the ones showing "Only its own agents" — and give each of them a plan: **Extend expiry**
   keeps the value, so no secret store is touched, and **Rotate value** replaces it with a fresh
   365 days. The screen flags a token for its last 14 days, which is thin notice for a yearly event,
   so put the date in your own calendar as well.
4. **Every custom role that held a `robots.*` grant changes reach, in both directions.** Review all
   of them after the upgrade ([rbac.md](rbac.md#permission-matrix)). No built-in role is affected:
   only `admin` held `robots.*`, and `admin` has no grant rows. What a custom role gains:
   `robots.create` becomes `regtokens.create`, which can also auto-create pools and mint tokens
   with the takeover rule off; `robots.view` becomes `regtokens.view`, so the role now sees every
   registration token in its scope rather than only the ex-robots; `robots.revoke` becomes
   `regtokens.revoke` **and** `regtokens.renew`, so it can extend any token in its scope; and
   `robots.rotate` becomes `regtokens.rotate`, which now also resets the expiry to 365 days and so
   doubles as an extension.

   What a role can **lose**: the mapping keeps the narrower of the two scopes, so a role that held
   the Tokens permission at All and the matching `robots.*` grant at Own comes out at Own. That is
   deliberate — no grant is allowed to widen — but it takes reach away from a role that already had
   it, with nothing in the UI saying why. If a role should keep All, grant it again by hand.
5. **Move any SIEM rule off the old names.** `/api/robots` answers `404`;
   `GET /api/pools/{id}/delete-preview` no longer sends `robots` or `deletedRobots`, and
   `pool.delete` audit rows no longer carry them. New audit rows are `regtoken.create`,
   `regtoken.edit`, `regtoken.rotate`, `regtoken.revoke` and `regtoken.renew`, and every
   registration row carries `registrationTokenId` and `registrationTokenName`. The audit log is a
   hash chain, so the historical `robot.*` rows and their `robotId` and `robotName` fields stay
   exactly as they were written: a rule that watches them keeps matching history for ever, and
   matches nothing new.
6. **Agents need no change.** The registration route, the request body and the value a machine
   already holds are untouched, so nothing has to be re-issued. Every registration token starts with
   `mz_`; a value with any other prefix is refused.

### Upgrading to pool resources and agent tags (migrations 0066 to 0069)

These migrations let a whole pool be an environment resource (ADR 0067), give every agent tags of its
own, and bring the tag rules `!tag`, `none` and `!none` (ADR 0068). They run at start like every
migration, and only move forward: there is no rollback script, and an older server refuses the
database afterwards.

| Migration | What it changes |
|---|---|
| `0066_run_view_notify.sql` | Adds triggers that notify `mz_run_view` when something a run page shows changes. Changes no data. |
| `0067_environment_pool_resources.sql` | An environment resource names an agent or a pool. A pool cannot be deleted while it is a resource. Existing resources stay as they are. |
| `0068_agent_tags.sql` | Adds the agent's own tags. An agent that is a resource of its own starts with that resource's tags (of all its resources together, when it is in several environments). **Tags set on a pool resource, or on an agent inside one, are dropped.** |
| `0069_editor_drafts.sql` | Adds the tables of **Save draft**. Changes no data. |

1. Back up the database first, and stop every old replica before you start a new one. An old replica
   does not know the tag rules, so it reads `!iis` as the name of a tag.
2. **Look for tags the new version reads as rules or refuses**: `none`, a tag that starts with `!`,
   and a tag with a `,` or `$(` in it. `tags: none` in a pipeline now means "has no tags", so a
   deployment that selected targets by such a tag selects other targets, or does not compile. List them
   before the upgrade and give those targets other tags:

   ```sql
   SELECT e.name AS environment, r.name AS resource, r.tags
   FROM environment_resources r JOIN environments e ON e.id = r.environment_id
   WHERE EXISTS (SELECT 1 FROM unnest(r.tags) t
     WHERE lower(t) = 'none' OR t LIKE '!%' OR t LIKE '%,%' OR t LIKE '%$(%');
   ```

   Then check the `tags:` of your deployment jobs against the
   [tag rules](yaml-reference.md#tag-rules).
3. If your server already ran 0067 and you set tags on a pool resource in the web UI, write them down
   before the upgrade. Afterwards set them on each agent, by running `configure` again with `--tags`
   ([agents.md](agents.md#re-registration-and-secret-rotation)).
4. 0067 to 0069 take brief locks and wait at most 10 s for each (`lock_timeout`); when one times out,
   the migration fails, the server exits, and the next start tries again. 0066 sets no such limit: it
   waits until the run tables are free.

### Upgrading to delete approval (migrations 0070 and 0071)

| Migration | What it changes |
|---|---|
| `0070_users_initial.sql` | Marks the installation's first account. It can no longer disable or delete itself; another administrator can. |
| `0071_delete_requests.sql` | Adds the delete requests and their settings (ADR 0069). **From then on the delete of a project, pipeline, environment or pool waits for the approval of one other administrator**, when there is one. Roles that can delete see their own requests, and roles that could add a pool to an environment keep that action under a permission of its own. |

A script that deletes one of these gets `202` instead of `204` while the delete waits. To keep the old
behaviour, set **Approvals > Approval settings** to Off.

### Upgrading to sign-in options per user (migrations 0072 to 0075)

| Migration | What it changes |
|---|---|
| `0072_one_time_password_expiry.sql` | A one-time password stops working after 72 hours by default. Those already handed out get the full time from the upgrade. |
| `0073_users_last_login.sql` | Adds when and how each user last signed in, filled from the audit log. |
| `0074_user_sign_in_methods.sql` | Gives every user the options Local and SSO (ADR 0070). "Require single sign-on for everyone but global Admins" is gone; **when it was on and a provider is enabled, every user who is not a global Admin becomes SSO only.** Everyone else keeps the ways in they had. |
| `0075_oauth2_subject_namespace.sql` | Files the accounts of an OAuth 2.0 provider under its account id field as well as its userinfo URL. Linked people stay linked, unless two providers share one userinfo URL and read different fields: those people are then found by email or created again. |

1. Back up the database first. There is no rollback script.
2. Afterwards open **User management > Users** and check the Sign-in column. An administrator who is not
   linked to a provider yet has Local alone: turn SSO on for those who should use both.
3. A script that sends `requireSso` to `PUT /api/auth/settings` gets `400`: send `localLogin` and
   `ssoLogin` per user instead ([api/rest.md](api/rest.md#apiusers)).

### Upgrading to approval of critical changes (migration 0076)

| Migration | What it changes |
|---|---|
| `0076_approval_requests.sql` | Turns the delete requests into approval requests for 45 kinds of change (ADR 0071). **From then on adding a user, deleting a user and changing roles wait for the approval of one other administrator**, when there is one and approval is not off. The deletes you chose stay chosen. A delete request that waits during the upgrade is withdrawn: ask again. The permissions `deletions.*` are now `requests.*`; roles keep them. |

1. Back up the database first. There is no rollback script.
2. Afterwards open **Approvals > Approval settings** and tick what else needs approval.
   Tick **Change these approval settings** too, or one administrator can still turn approval off alone.
3. Have at least three administrators. With two, deleting one of them waits for that one's own approval.
4. A script that adds or deletes users, or changes roles, gets `202` while the change waits. The calls
   `/api/delete-requests` are now `/api/approval-requests`, and the kinds have new names
   ([api/rest.md](api/rest.md#approval-requests)).

### Upgrading to several roles per user (migration 0077)

| Migration | What it changes |
|---|---|
| `0077_several_roles.sql` | Lets a user hold several roles globally and several in each project (ADR 0072). It keeps every assignment. **From then on roles add up: a global role also counts in the projects where the user holds a role.** Before, the role in the project replaced it there. |

1. Back up the database first. There is no rollback script.
2. Before the upgrade, list the people who hold both kinds of role. Each may get more access in that
   project, approvals included:

   ```sql
   SELECT u.username, p.name AS project, pr.role_id AS project_role, gr.role_id AS global_role
   FROM user_roles pr JOIN projects p ON p.id = pr.project_id
   JOIN user_roles gr ON gr.user_id = pr.user_id AND gr.project_id IS NULL
   JOIN users u ON u.id = pr.user_id ORDER BY 1, 2;
   ```

   When the role in the project was there to give someone less, take their global role away and give
   them roles in the projects they need. There is no role that takes access away.
3. Stop every old replica before you start a new one. An old replica counts only one role in each place.
4. Check the group mappings of each sign-in provider. Before, only the first matching mapping for each
   place gave its role, and none did where a role was given by hand. Now every matching mapping gives its
   role, next to those given by hand, so people may get more roles at their next sign-in
   ([sso.md](sso.md#users-links-and-roles)).

### Upgrading to approval requests for the whole installation (no migration)

Approval requests are now one feature for the whole installation, with their own group **Approvals** in
the sidebar. **Their permissions count from global roles only.** A role in a project, even Admin, no
longer lets anyone see or decide the requests of other people. Everyone can still follow and withdraw
their own requests. The grants of your roles stay as they are.

1. Before the upgrade, list the people who can approve only through a role in a project:

   ```sql
   SELECT DISTINCT u.username, p.name AS project, ur.role_id
   FROM user_roles ur JOIN users u ON u.id = ur.user_id JOIN projects p ON p.id = ur.project_id
   WHERE (ur.role_id = 'admin' OR EXISTS (SELECT 1 FROM role_grants g
       WHERE g.role_id = ur.role_id AND g.permission = 'requests.approve'))
     AND NOT EXISTS (SELECT 1 FROM user_roles x WHERE x.user_id = u.id AND x.project_id IS NULL
       AND (x.role_id = 'admin' OR EXISTS (SELECT 1 FROM role_grants g
         WHERE g.role_id = x.role_id AND g.permission = 'requests.approve')));
   ```

   Give those who must go on approving a global role with `requests.approve` and `requests.view`. With
   it they decide the requests of every project.
2. Check that at least two people can approve by a global role. **When nobody else can approve, a change
   runs at once, without approval.**
3. A request that waits during the upgrade keeps the number of approvals it was made with. When too few
   people can approve now, it never gets them: withdraw or reject it, and ask again.

### Upgrading to where a role can be given (migration 0078)

| Migration | What it changes |
|---|---|
| `0078_role_places.sql` | Lets a role say where it can be given: globally, in projects, or both (ADR 0073). Every role starts as both, so nobody's access changes. Nothing is limited until you edit a role ([rbac.md](rbac.md#roles)). |

1. Back up the database first. There is no rollback script.
2. Approve or reject waiting requests to create or change a role before the upgrade. Afterwards an approval
   of one answers `409`, because the request does not say where the role can be given. Reject it and ask again.

### Upgrading to the cleanup of December 2026 (migration 0079)

| Migration | What it changes |
|---|---|
| `0079_drop_duplicate_index.sql` | Drops `run_jobs_deployment_env_idx`, a copy of `run_jobs_environment_idx`. No data changes. |

Scripts that call the API: `GET`, `POST` and `DELETE /api/org/logo` are gone, because every branding has its
own logo (`/api/org/brandings/{id}/logo`), and `PUT /api/org/settings` takes only `defaults` and `locks`
([rest.md](api/rest.md#put-apiorgsettings)).

### Upgrading to pool settings (migrations 0080 and 0081)

| Migration | What it changes |
|---|---|
| `0080_plain_jobs_on_environment_agents.sql` | Adds a pool setting that lets normal jobs run on agents of an environment (ADR 0074), off for every pool. **From then on such an agent takes only jobs of stages that deploy to its environment.** |
| `0081_pool_projects.sql` | Lets a pool serve every project or only the ones it lists (ADR 0075). Every pool starts with all projects. |

1. Back up the database first. There is no rollback script.
2. Before the upgrade, list the pools where builds and deployments share agents, with the query under
   [Normal jobs on the agents of an environment](environments-and-approvals.md#normal-jobs-on-the-agents-of-an-environment).
3. Right after it, allow normal jobs in the settings of those pools, or give the builds another pool.
4. Limit the pools that only some projects may use. This can wait: nothing changes until you do.

### Upgrading to secure file checks (migration 0082)

| Migration | What it changes |
|---|---|
| `0082_secure_file_checks.sql` | Gives secure files properties, pipeline permissions and checks (ADR 0076). Every file stays open to every pipeline of its project, with no checks, so no run changes. Roles holding `securefiles.upload` get `securefiles.edit`, and roles holding `environments.checks.edit` get `securefiles.checks.edit`, at the same scope. |

1. Back up the database first. There is no rollback script.
2. Nothing else is needed. A secure file that pipelines name only through a variable, such as `$(keyFile)`, cannot wait for an approval: give it an approval check only after its pipelines name it directly.

### Upgrading to the removal of the remote-login tasks (migration 0085)

| Migration | What it changes |
|---|---|
| `0085_drop_remote_login_connections.sql` | **Deletes every connection of kind `ssh` or `winrm`**, with their stored credentials, and no new one can be made. The other kinds are not touched. |

The tasks that logged in to another machine over SSH or WinRM are gone: `SshCommand@1`, `SshFileCopy@1`,
`RemotePowerShell@1`, `RemoteWindowsFileCopy@1`, `IISRemoteDeploy@1` and `SqlRemoteDacpacDeploy@1`, with
the setting `MZ_ALLOW_REMOTE_LOGIN_TASKS`, which the server no longer reads. Work on a machine runs on an
agent installed on that machine: a deployment job on an environment's agent, or a plugin task.

1. Back up the database first. There is no rollback script, and the deleted connections cannot be brought back.
2. Before the upgrade, list the connections that go: `SELECT p.name AS project, c.name FROM connections c JOIN projects p ON p.id = c.project_id WHERE c.kind IN ('ssh', 'winrm');`
3. Change each pipeline that names one of the tasks above before the upgrade, or it fails to compile after it
   (`SshCommand@1 was removed; run the steps in a deployment job on an agent installed on that machine`).
4. Let the runs that hold such a step finish, or cancel them, before the upgrade, and update the agents after it.
   A job that names an `ssh` or `winrm` connection fails when an agent claims it (`ConnectionMissing`); one that
   gives the machine's user name and password as inputs is not stopped by the server, and an agent not yet
   updated still runs it.
5. Approve or reject waiting requests to create, change or delete an `ssh` or `winrm` connection before the
   upgrade. Afterwards an approval of one fails, because the kind or the connection is gone.
6. Remove `MZ_ALLOW_REMOTE_LOGIN_TASKS` from `.env` and any `docker-compose.override.yml`.

### Environment variables

| Variable | Default | Required | Description |
|---|---|---|---|
| `MZ_DATABASE_URL` | — | Yes | PostgreSQL connection string (`postgres://` or `postgresql://`). Put TLS options (`sslmode`) here. Commands wait up to 30 s for the database at start. |
| `MZ_LISTEN` | `:8443` | No | Listen address. |
| `MZ_PUBLIC_URL` | — | Yes, for `serve` | External base URL, for example `https://ci.example.internal`: an absolute `http` or `https` URL. A trailing `/` is ignored. Used in UI links, in URLs handed to agents (git proxy), for each connection's `webhookUrl`, and as `System.ServerUri`. |
| `MZ_TLS_CERT` | empty | No* | Path to the TLS certificate (PEM). |
| `MZ_TLS_KEY` | empty | No* | Path to the TLS private key (PEM). |
| `MZ_MASTER_KEY` | — | Yes, for `serve` | Secrets master key: 32 random bytes in standard base64. Encrypts connection auth and webhook secrets, secret runtime variables, variable group secrets and secure files with AES-256-GCM ([security.md](security.md#1-at-rest)). Losing it loses all of them. No error message quotes it. |
| `MZ_S3_ENDPOINT` | empty | No | S3-compatible endpoint URL the server calls: an absolute `http` or `https` URL. Empty means the default service endpoint. Requests use path-style addressing. |
| `MZ_S3_PUBLIC_ENDPOINT` | `MZ_S3_ENDPOINT` | No | Endpoint the agents dial: an absolute `http` or `https` URL. Presigned URLs sign this host, so set it when agents reach the store under another name or port than the server, for example `http://localhost:8333` while the server uses `http://objects:8333`. |
| `MZ_S3_BUCKET` | — | Yes, for `serve` | Bucket for artifacts and `PipelineCache@1` entries. The server does not create the bucket; create it first. |
| `MZ_S3_REGION` | `us-east-1` | No | Bucket region. S3-compatible stores accept any value. |
| `MZ_GIT_CACHE_DIR` | `/var/lib/minzo/git` | No | Bare git mirrors, one per repository, as `<repositoryId>.git`. Per replica; keep it across restarts. Needs space for every connected repo, and mirrors never shrink (TD-41). The server image creates the default folder owned by uid 65532, the server user. |
| `MZ_STATE_DIR` | `/var/lib/minzo` | No | Folder for the small files the server writes for an operator to read, so far only `setup-token`, the first-run setup token of an install with no administrator (mode `0600`, deleted when claimed; [First-run setup](#first-run-setup)). Written only while the install has no enabled global Admin, so on every other install the folder is never touched. A missing or read-only folder is a warning at start, not a refusal: the token is in the log line too. The server image creates the default folder owned by uid 65532, the server user. |
| `MZ_BACKUP_DIR` | `/var/lib/minzo/backups` | No | Folder that local backup destinations are folders in (ADR 0050, [backup-and-restore.md](backup-and-restore.md#local-folder)). Read when a backup, test or restore uses a local destination, not at start, so an install with S3 destinations only needs no folder. The server image creates the default folder owned by uid 65532 with mode `0700`, and `docker-compose.yml` mounts the volume `backups` there. A local backup sits on the same host as the database, so it does not survive losing that host: copy it off the host. With several replicas the folder is the leader's only (TD-284). |
| `MZ_GIT_POLL_WORKERS` | `4` | No | Concurrent git host polls per replica, for connections with `triggerMode` `poll` or `both`. An integer from 1 to 64. See [git-hosts.md](git-hosts.md#35-interval-and-rate-limits). |
| `MZ_LOG_RETENTION_DAYS` | `30` | No | Days to keep a dispatch's log lines after the dispatch finished. An integer from 0 to 3650; `0` keeps them for ever. The leader deletes them once a day, and once at start. A run with a pin keeps its logs until the pin is released; the other retention leases keep artifacts only. A dispatch's secret variables go at the same time, but only once its run is completed, so a run that waits at a manual stage keeps the secret outputs its later stages read. |
| `MZ_HEARTBEAT_TIMEOUT` | `45s` | No | An agent with no heartbeat for this long is marked offline and its running dispatches fail with `AgentLost`. Also the length of the watchdog's grace after a gap ([agents.md](agents.md#heartbeat-long-poll-and-the-watchdog)). A Go duration of at least `15s`. |
| `MZ_AGENT_DIR` | `/usr/share/minzo/agents` | No | **Fallback** folder for `/download/<name>`, consulted **per file name, and only while nothing is imported under that name** on Agent binaries > Versions (ADR 0058). The image fills it from `deploy/server/agents/`, which holds only `install-agent.sh` and `install-agent.ps1` (copied there by `make-deploy-bundle.ps1`); agent binaries are imported on the dashboard, never placed here ([agents.md](agents.md#building-and-publishing-agent-binaries)). Files are served without sign-in, with SHA-256 at `<name>.sha256`; the server re-reads a file's SHA-256 when its size or modification time changes, so a replaced file needs no restart. The Agent binaries page lists the files present (`GET /api/agent-packages`, ADR 0041). |
| `MZ_DEMO_PASSWORD` | generated | No | Password of every demo user, read by `seed-demo` only. Empty: `seed-demo` generates one and prints it once. Never applied to a demo user that already exists. |
| `MZ_SESSION_TTL` | `12h` | No | The idle timeout a session starts with: a session unused for this long ends. A positive Go duration such as `12h` or `30m`. **The database value wins after the upgrade to ADR 0057.** The server that first applies migration 0036 writes this value into the sign-in policy's `sessionIdleMinutes` once, so an operator who had set it keeps it; after that the policy is edited on Organization preferences > Security and this variable is ignored. A value the policy would refuse is clamped to the nearer end of its range, never dropped: `2m` is stored as the 5-minute floor and `30d` as the 7-day ceiling, so the upgrade can only keep or tighten the timeout you had, never loosen it. The absolute lifetime, 7 days after login, is the policy's `sessionAbsoluteHours`. |
| `MZ_TRUSTED_PROXIES` | empty | No | Comma-separated CIDRs or addresses of the reverse proxies in front of the server. When the TCP peer is one of them, the client address for the login rate limit and the [audit log](rbac.md#audit-log) is the rightmost `X-Forwarded-For` entry that is not ([rbac.md](rbac.md#login-rate-limit)). Empty means the peer is always the client. List only the proxies themselves: any host in the list can choose the address that is counted and recorded. A proxy on the Docker host itself reaches the container from the Docker network's gateway, such as `172.19.0.1`. |
| `MZ_REQUIRE_SEALED_SECRETS` | `false` | No | `true` sends a job's secrets and connection auth only sealed to the claiming agent's seal key ([api/agent-protocol.md](api/agent-protocol.md#sealed-secrets)). A job with secrets or connections that an agent without a seal key claims, an agent older than seal keys or one whose `seal.key` could not be written, then fails with a `SecretMissing` issue that names this setting, and no secret is sent; that agent still runs jobs without secrets. A secure file, too, is then sent only sealed, to an agent that asks for it so (1.0.12 and later): an older agent's secure-file steps fail with `403 forbidden` naming this setting. `false` sends such an agent its secrets in plain, as before. The value is read the way Go's `strconv.ParseBool` reads it: `true`, `True`, `TRUE`, `t`, `T` or `1` turns it on, `false`, `False`, `FALSE`, `f`, `F` or `0` leaves it off, and any other value stops the server at start. Update every agent, and run `configure` again where the agent cannot write its config folder, before you turn it on: until then each claim such an agent makes of a job with secrets fails that job. Every replica must have the same value. |
| `MZ_MCP_ENABLED` | — | No | **No longer a setting** (migration 0063). The Model Context Protocol endpoint, `POST /api/mcp` ([api/mcp.md](api/mcp.md), ADR 0059), is turned on or off in **Organization preferences › MCP**, stored in the database, so a change applies at once on every replica with no restart. The variable is read once only: at the startup that applies migration 0063, `false` turns the endpoint off, so an install that had it off keeps it off. After that it is ignored; remove it from `.env`. |
| `MZ_SMTP_HOST` | — | No | Mail server for email notification channels (ADR 0036). **These `MZ_SMTP_*` variables are now a one-time bootstrap only** (migration 0060): at the first startup that finds the `email_settings` row still unwritten and `MZ_SMTP_HOST` set, their values are imported into the database once, after which email is configured in **Organization preferences > Email** (`org.settings.manage`) and the variables are ignored — so an admin who later clears the host there is never overridden by a restart. Empty and no stored row leaves email off: an email channel can be saved, and its test send and deliveries fail with `email is not configured`. Webhook channels need no mail server. |
| `MZ_SMTP_PORT` | `587`, or `465` with `MZ_SMTP_TLS=tls` | No | The mail server's port, 1 to 65535. Read only when `MZ_SMTP_HOST` is set. |
| `MZ_SMTP_TLS` | `starttls`, or `tls` when `MZ_SMTP_PORT` is `465` | No | `starttls`: the connection upgrades to TLS before the login or the message, and the send fails when the server does not offer STARTTLS. `tls`: the connection is encrypted from the first byte (implicit TLS, usually port 465). `none`: no encryption, for a relay on a trusted network; with `MZ_SMTP_USERNAME` set, the login is then refused unless the server is on the same host, since the password would cross the network in clear text. The server certificate is always checked against `MZ_SMTP_HOST`. |
| `MZ_SMTP_USERNAME` | — | No | Login name (SMTP `AUTH PLAIN`). Set it together with `MZ_SMTP_PASSWORD`, or neither. |
| `MZ_SMTP_PASSWORD` | — | No | Login password. Never written to a log, an error message or the audit log. |
| `MZ_SMTP_FROM` | — | When `MZ_SMTP_HOST` is set | The sender address, such as `minzo@example.internal` or `Minzo Dev <minzo@example.internal>`. |

**With Docker Compose**, a variable in `.env` reaches the server only when `docker-compose.yml` lists it
under the `environment:` of the `server` service. The file passes `MZ_DATABASE_URL`, `MZ_PUBLIC_URL`,
`MZ_TLS_CERT`, `MZ_TLS_KEY`, `MZ_MASTER_KEY` and the `MZ_S3_*` variables of this table. It also sets
`MZ_LISTEN` from `MZ_PORT`, and the two `AWS_*` keys from `MZ_S3_ACCESS_KEY` and `MZ_S3_SECRET`. To set any other variable, add it there, for example in a
`docker-compose.override.yml` next to the file, which Compose reads by itself:

```yaml
services:
  server:
    environment:
      MZ_REQUIRE_SEALED_SECRETS: "true"
```

\* TLS is required on every connection. Set both `MZ_TLS_CERT` and `MZ_TLS_KEY`, or neither and
terminate TLS at a reverse proxy in front of the server; setting only one stops the server at
start. See [TLS](#tls).

Only `serve` needs `MZ_PUBLIC_URL`, `MZ_MASTER_KEY` and `MZ_S3_BUCKET`: it refuses to start when
one is missing or invalid, while `migrate`, `bootstrap-admin` and `audit verify` run without them.
`seed-demo` needs `MZ_MASTER_KEY` and reads `MZ_PUBLIC_URL` as a guard.
Error messages never show the password in `MZ_DATABASE_URL` or the value of `MZ_MASTER_KEY`.

One setting of the design is post-v1, and no code reads it: `MZ_EXTERNALS_DIR`, the folder
of runtimes the server would serve to agents, together with the agent's
externals route (TD-101). Plugin tasks do not need it: their `node`
handler takes a Node.js 24 verified from the upstream mirror, from the agent's tool cache or
downloaded there.

At start, `serve` finds `git-http-backend` through `git --exec-path` and exits when git is
missing. The server image ships git 2.47 on `debian:trixie-slim`.

Each replica holds three database connections outside its connection pool: one `LISTEN mz_dispatch`
connection that wakes held job polls, one `LISTEN mz_run_view` connection that wakes open run pages,
and one that holds or tries for the leader lock (`pg_try_advisory_lock(1)`). The leader holds one more,
`LISTEN mz_run`, for the scheduler. A transaction-pooling proxy in front of PostgreSQL breaks them all;
connect the server directly or use session pooling. The leader session sets
`idle_session_timeout = '15s'` and pings every 5 s, so when the leader's host dies PostgreSQL ends
its session and frees the lock within about 15 s, and another replica takes it within 5 s more. A
new leader starts its watchdog in grace for one `MZ_HEARTBEAT_TIMEOUT`, so after a leader change
an agent lost at the same time shows offline that much later than the usual 60 s.

**Object storage credentials** are not platform variables. The S3 client reads the standard SDK
environment variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`), the
shared credential files or an instance role. Only the server needs them; agents use presigned URLs
(ADR 0003). The server presigns, reads object sizes
and deletes objects, so the credentials need `PutObject`, `GetObject` and `DeleteObject` on the
bucket. On a versioned bucket, add a lifecycle rule that expires noncurrent versions and delete
markers, or pruned and swept objects keep using space.

Example server environment file:

```sh
MZ_DATABASE_URL=postgres://ci:change-me@postgres:5432/ci?sslmode=require
MZ_LISTEN=:8443
MZ_PUBLIC_URL=https://ci.example.internal
MZ_TLS_CERT=/etc/minzo/tls/server.crt
MZ_TLS_KEY=/etc/minzo/tls/server.key
MZ_MASTER_KEY=REPLACE_ME
MZ_S3_ENDPOINT=https://objects.example.internal
MZ_S3_BUCKET=minzo-artifacts
MZ_S3_REGION=us-east-1
MZ_GIT_CACHE_DIR=/var/lib/minzo/git
MZ_BACKUP_DIR=/var/lib/minzo/backups
MZ_STATE_DIR=/var/lib/minzo
MZ_GIT_POLL_WORKERS=4
MZ_HEARTBEAT_TIMEOUT=45s
MZ_AGENT_DIR=/usr/share/minzo/agents
MZ_SESSION_TTL=12h
```

Generate the master key once and store it in your secret manager:

```sh
openssl rand -base64 32
```

> Losing `MZ_MASTER_KEY` makes every stored secret and connection credential unreadable. Key
> rotation is not designed yet.

### Retention policy (migration 0025)

Three housekeeping windows prune the *contents* of finished runs, for every project alike, and are set in the web UI or the API, not by environment variable (Organization preferences, Housekeeping; [api/rest.md](api/rest.md#retention)): the log-retention window (log lines), the artifact-retention window and the kept-runs count (artifacts). The log window still has an `MZ_LOG_RETENTION_DAYS` fallback until an admin sets it; the artifact window and kept-runs count have no env var and fall back to a built-in default (30 days, 10 runs). Since 2026-11-01 (ADR 0037) a separate, database-held policy decides which whole runs are deleted, and how long and how large a pipeline's cache may be. It is set the same way, globally (Organization preferences, Housekeeping), per project (Project settings, Retention) and per pipeline (the pipeline's edit screen), each field inheriting from the next wider level:

| Policy field | Built-in default | Replaces |
|---|---|---|
| `keepRuns`: newest finished runs of a pipeline kept | `0`, no limit | new |
| `keepDays`: days a run is kept after it finishes | `0`, no limit | new |
| `cacheDays`: days a cache entry is kept after its save | `7` | the fixed 7 days of the cache expiry |
| `cacheMaxMb`: size one pipeline's cache may reach | `0`, no limit | new; the least recently used entries go first |
| `keepProdReleases`: newest passing releases a production environment keeps (project and global only) | `1`, the current deployment | new (ADR 0061, migration 0046) |

An upgrade changes nothing until a policy sets a limit: runs are kept for ever and cache entries expire after 7 days, as before. A run is deleted only when it is beyond the newest `keepRuns` of its pipeline **and** older than `keepDays` (a field at `0` does not limit); pins, an environment's current deployment, redeploy sources, runs another run reads, unfinished runs and the newest successful run of each pipeline are never deleted ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#retention-policy)). The three housekeeping windows above still apply to the logs and artifacts of the runs the policy keeps; the policy cannot override them per project.

**Keep releases per environment (ADR 0061, migration 0046).** Besides the current deployment, an environment keeps the newest `keepReleases` passing releases — their run history **and** their artifacts — past both limits above. It is set per environment (Environment settings), empty to inherit. The inherited value is `keepProdReleases` at the project then the global level when the environment is production, else the built-in floor `1`, so an upgraded server keeps exactly today's current deployment until an operator raises it; `0` keeps nothing beyond the other leases. A release is a run whose started deployment jobs to the environment all passed.

### Database backups (migration 0029)

Migration 0029 adds the backup destinations, jobs and history (ADR 0047). No setting is added: destinations and jobs are configured in the web UI and reach their buckets with the artifact store's credentials and, unless a destination overrides them, `MZ_S3_ENDPOINT` and `MZ_S3_REGION`. Backups need `pg_dump`, `pg_restore` and `psql` 17 or newer in the server image (the Dockerfile installs `postgresql-client`). Jobs run on the leader, one backup at a time, and their cron is read in UTC. See [backup-and-restore.md](backup-and-restore.md).

### Single sign-on and two-step sign-in (migration 0030)

Migration 0030 adds the sign-in providers, the sign-in settings, provider links, the second factor and its recovery codes, a `via` column on sessions and a `source` column on role assignments (ADR 0048). No setting is added: providers and the two settings are configured in the web UI. Single sign-on needs `MZ_PUBLIC_URL`, the base of the redirect URI `<MZ_PUBLIC_URL>/api/auth/oidc/callback`. See [sso.md](sso.md).

### Local backup destinations (migration 0032)

Migration 0032 gives a backup destination a `type`, `s3` (every existing destination) or `local`, and a `path`, the folder of a local destination under `MZ_BACKUP_DIR` (ADR 0050). One check per type replaces the bucket length check of 0029. Mount a volume at `MZ_BACKUP_DIR` before adding a local destination; the compose file does. Forward only, like every migration.

### Two-step sign-in clock drift (migration 0033)

Migration 0033 adds `offset_steps` to the second factor, the drift of a user's authenticator clock in 30-second steps that a resync measured, from -20 to 20 (ADR 0051). Existing factors get 0, which checks codes as before. Forward only, like every migration.

### Values fixed by the design

These values have no setting in v1. They are listed so operators know what to expect.

| Value | Setting |
|---|---|
| Agent heartbeat interval | 10 s (sent to the agent at registration as `heartbeatSeconds`) |
| Long-poll wait | 30 s (sent as `pollWaitSeconds`); an agent may ask for 1 to 30 s |
| Watchdog interval | 15 s, leader only |
| Watchdog grace after a gap | One `MZ_HEARTBEAT_TIMEOUT`, after its first pass or any pass more than two intervals after the last complete one |
| Unreported claim | Requeued, or failed with `AgentLost` once started, 30 s after the claim or the start |
| Claim candidates | The 100 oldest queued dispatches of the pool per attempt (TD-38) |
| Leader lock | Retried every 5 s; the leader pings every 5 s (3 s deadline); its session's `idle_session_timeout` is 15 s |
| Wake-up listener | Pings after 5 s without a notification (3 s deadline); reconnects after 1 s, doubling to 30 s |
| Registration token expiry | Required, at most 365 days |
| Scheduler tick | 2 s, plus `LISTEN/NOTIFY` |
| Queued dispatch pinned to an offline agent | Fails after 5 min |
| Webhook replay window | 10 min (delivery-id cache) |
| Webhook body | At most 25 MiB; larger is `413` |
| Git poll | Lease 2 min, deadline 90 s per poll, next poll after `pollIntervalSeconds` ± 10 %; an idle poller looks again after 1 s |
| Trigger queue workers | 2 per replica. Lease 2 min, renewed while working; an idle worker looks again after 1 s unless woken. A failed event waits 10 s, doubling to 5 min; it gives up after 10 attempts, except a `check` |
| Cron runner | Every 15 s, leader only; evaluates each minute (UTC, database clock) since its last pass in the term |
| Git commands | 10 min timeout each |
| Git proxy request body | At most 10 MiB after gzip inflation |
| Run display name | At most 255 characters |
| Login rate limit | Per minute, by default: 5 for one username from one address, 5 for one address, 50 for one username from all addresses. Sign-in policy settings since ADR 0057, each with a range ([rbac.md](rbac.md#login-rate-limit)) |
| Session lifetime | 7 days after login by default (`sessionAbsoluteHours`, 1 to 720); the idle timeout is `sessionIdleMinutes`, seeded from `MZ_SESSION_TTL`. Neither can be switched off |
| API token lifetime | 90 days by default, at most 365, chosen per token; both are sign-in policy settings (`tokenDefaultDays`, `tokenMaxDays`), which also bound a registration token's expiry |
| Session and login-counter cleanup | Every 10 min. The same pass deletes webhook delivery ids older than 10 min and processed trigger events older than 30 days |
| Template limits | 100 files, depth 100, 20 MB |
| Job timeout | `timeoutInMinutes` default 60; 0 means the maximum, 360 |
| Job cancel timeout | `cancelTimeoutInMinutes` default 5 |
| Artifact retention pass | Leader only, at each leader term start and then daily. It prunes as the artifact-retention window and kept-runs count say (admin settings, Organization preferences > Housekeeping; built-in default 30 days, 10 runs), then deletes due objects |
| Run retention pass | Leader only, at each leader term start and then hourly (every minute while a backlog is left). It deletes at most 2,000 runs per pass, 20 to a transaction with 100 ms between transactions, through the run delete path, then sweeps due objects. It does nothing while no policy sets `keepRuns` or `keepDays`. Each pass is logged, and each deleted run is audited as `run.delete` with `by: retention` |
| Presigned artifact URL | Valid 15 min, for one object and one method |
| Uncommitted upload | Due for deletion 15 min + max(1 h, its size at 1 MiB/s) after the presign. The first daily pass more than 5 min after that deletes the object |
| Artifact caps | 100 uploads per dispatch, 1,000 artifacts per run, `properties` at most 16 KiB, one archive at most 5 GiB (TD-15); a download stops past 64 GiB expanded or 1,000,000 entries |
| Cache entries | `PipelineCache@1`: one entry at most 5 GiB, a key at most 1,024 bytes. The artifact retention pass deletes entries saved more than `cacheDays` ago (default 7 days; [Retention policy](#retention-policy-migration-0025)), and the least recently used beyond `cacheMaxMb`, and queues their objects for deletion (TD-73) |
| `pool: server` HTTP requests | `HttpRequest@1` requests leave from 16 workers on the leader. A request's timeout is the smallest of its `timeoutSeconds`, 300 s and the job's remaining time; an attempt with no result 30 s after that timeout is sent again |
| Live log streams | Each polls the database once a second; `: keepalive` after 15 s without an event; ends after 5 minutes; at most 1,000 open per replica, then `503` (TD-87) |
| Run event streams | `GET /api/runs/{id}/events`, one per open run page. Woken by the `mz_run_view` notification, not by polling; at most one `changed` event a second; `: keepalive` after 15 s; ends after 5 minutes. Counted in the same 1,000 open streams per replica as the log streams |
| Web UI refresh | Lists and the Dashboard every 15 s; the run page when its event stream says the run changed, with a backstop every 60 s, or every 10 s while a job waits for an agent. Without the stream the run page reads every 3 s, or every 15 s while the run waits for a person. Nothing while the tab is hidden |
| Notification delivery | 2 workers per replica send from a queue table; a claimed row is leased for 1 min, and an idle worker looks again after 2 s. A webhook post or an SMTP conversation times out after 20 s, a webhook redirect is not followed, and a webhook body is at most 64 KiB. A failed send waits 10 s, doubling to 10 min, and gives up at the 8th failure (about 20 minutes); a refusal that would repeat, such as a webhook answering `400` or `404` or a mail server answering `5xx`, gives up at once. Finished and given-up rows are deleted after 14 days. A user may test-send 10 times a minute |

## Agent

### Commands

| Command | Purpose |
|---|---|
| `minzo-client configure ...` | Register with the server and write the local config. Flags below. Run it as root or Administrator; on macOS as the build user. |
| `minzo-client run` | Run the heartbeat and job poll in the foreground until stopped (containers, debugging). Logs to standard error. The services run this command. |
| `minzo-client service install` | Creates or updates the `minzo` service, gives its account the work folder, `agent.key`, `env.json` and `.env`, and configures restart after an update handoff. See [agents.md](agents.md#linux-install). |
| `minzo-client service uninstall` | Stop and remove the service. Nothing to remove is not an error. |
| `minzo-client service status \| start \| stop \| restart` | Print the service's state, or start, stop or restart it. |
| `minzo-client service name` | Print the name of the service. |
| `minzo-client version` | Print the agent version. |

Exit codes: `0` stopped or done, `1` failure, `2` usage error, `3` the server refused the agent's
credential (run `configure` again), `4` an update is ready and the service manager restarts the agent.
The Linux and Windows services do not restart on `3`.

### `configure` flags

```sh
MINZO_TOKEN=mz_xxx minzo-client configure --url https://ci.example --pool windows-iis-prod \
                   [--name web-01] [--work D:\ci\_work] \
                    [--tags iis,web] [--environment production] [--capability key=value ...]
                    [--env NAME ... | --no-env]
```

The token comes from `--token`, then `--token-file`, then the `MINZO_TOKEN` environment variable.
An empty `--token-file` is an error and does not fall back to `MINZO_TOKEN`. A token with quotes,
spaces or line breaks in it is refused, and so is a `--url` with a user name, password, `?` or `#`
part.

| Flag | Required | Description |
|---|---|---|
| `--url` | Yes | Server URL. Must be `https://` unless `--insecure-dev` is set. |
| `--token` | One of the three | Registration token (`mz_...`) on the command line. Readable by any local user via `/proc/<pid>/cmdline` and logged by sudo, so prefer `--token-file` or `MINZO_TOKEN`. Tokens are scoped to pools and environments, expire, may have a use limit, and can be revoked. |
| `--token-file` | One of the three | Read the token from this file (whitespace trimmed). |
| `MINZO_TOKEN` (env) | One of the three | The token, read from the environment when neither flag is given. |
| `--pool` | Yes | Pool to join. The token must allow it. If the token has `autoCreate`, a missing pool is created. |
| `--name` | No | Agent name, unique within the pool ignoring case: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`. Default: the host name. |
| `--work` | No | Work folder. Default: `_work` beside the minzo-client executable. A relative path is resolved beside the executable. |
| `--environment` | No | One environment to join as a `virtualMachine` resource: a bare name, which must match exactly one of the token's environments, or `project/environment`. The token must allow it. |
| `--tags` | No | Comma-separated tags of the agent, for example `iis,web`. Deployment jobs select targets by tags. With `--environment` they are the environment resource's tags too. The server refuses the tag `none`, a tag that starts with `!`, and a tag with `$(` in it. |
| `--capability` | No | Capability as `key=value`, matched by job `demands`. Repeatable. Reported with the detected capabilities, replacing a detected one with the same name. Admins set user capabilities with `PATCH /api/agents/{id}`. |
| `--env` | No | Save one configure-time environment variable for service jobs. Repeatable. `PATH` is saved automatically. |
| `--no-env` | No | Remove a previously saved environment and do not save `PATH`. Cannot be combined with `--env`. |
| `--insecure-dev` | No | Allow an `http://` server URL. Local development only. |

Behaviour:

- `configure` checks it can write the config folder, then calls `POST /api/agent/v1/register`,
  retrying network errors and `5xx` answers up to 5 attempts, and writes `agent.json`,
  `agent.key`, `env.json` and, when it is missing, an empty `.env` (below). A refused registration prints the server's message and exits 1.
- Running `configure` again with the same name re-registers. The server replaces the agent public key
  and keeps the agent id. See [agents.md](agents.md#re-registration-and-secret-rotation).
- Heartbeat interval and poll wait come from the server; there are no agent flags for them.
- The agent downloads no externals in v1. A Windows agent has MinGit built in for `checkout`;
  `BashScript@1` still needs Git for Windows installed, for its bash. A Linux or macOS agent needs
  git 2.31 or later (2.35 for a sparse checkout) on `PATH`.

### Agent environment variables

| Variable | Default | Required | Description |
|---|---|---|---|
| `MZ_AGENT_CONFIG_DIR` | The program's own folder when it holds an `agent.json` (since agent 1.0.7), else `/etc/minzo` on Linux, `C:\ProgramData\minzo` on Windows, `~/minzo` on macOS | No | Config folder holding `agent.json`, `agent.key` and `env.json`. Setting it to a folder you chose selects a self-contained install — binary, `_work` and config in that folder, a per-agent service `minzo.<pool>.<name>` — so one host can run several agents, which is what the install scripts do ([agents.md](agents.md#self-contained-install-several-agents-on-one-host)). |

`minzo-client` reads no other `MZ_` variable.

Bootstrap scripts ([deploy/client/cloud-init.yaml](../deploy/client/cloud-init.yaml),
[deploy/client/user-data.ps1](../deploy/client/user-data.ps1)) use shell variables such as `MZ_URL`,
`MINZO_TOKEN`, `MZ_POOL`, `MZ_ENVIRONMENT` and `MZ_TAGS`. `minzo-client` reads only `MINZO_TOKEN`
(the token source when `--token`/`--token-file` are absent); the rest feed the `configure` command
line. The cloud-init example deletes its env file after `configure`. See [agents.md](agents.md).

### Agent file locations

| File or folder | Contents | Protection |
|---|---|---|
| `agent.json` | `url`, `agentId`, `poolId`, `name`, `pool`, `work`, `installId`, `brand`, capabilities and timing | Linux: mode `0644`, owner root. Windows: inherits the config folder's DACL. |
| `agent.key` | Ed25519 PKCS#8 private key | Mode `0600`; service account only (SYSTEM and Administrators on Windows). |
| `env.json` | PATH plus repeatable `--env NAME` selections | Mode `0600`; service account only (SYSTEM and Administrators on Windows). |
| `.env` | Environment variables for every job, as `KEY=VALUE` lines you write yourself. Read when the agent starts; a name that starts with `MZ_` is refused | Mode `0600`; service account only (SYSTEM and Administrators on Windows). |
| `<work>/` | Job workspaces and the task cache | Linux: owned by `minzo`. Windows: owner Administrators, DACL `D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)`. |

These files live in `/etc/minzo` on Linux, `C:\ProgramData\minzo` on Windows and `~/minzo` on macOS, or in `MZ_AGENT_CONFIG_DIR` — which, set to a folder you chose, makes a self-contained install owned by the installing user ([agents.md](agents.md#self-contained-install-several-agents-on-one-host)).

Work folder layout:

```
<work>/
  _temp/                          Agent.TempDirectory; emptied at each job's start and end
  _tool/                          Agent.ToolsDirectory; kept between jobs
  _spool/<dispatchId>.jsonl       log lines waiting for upload; removed at job end
  _tasks/<name>_<id>/<version>.zip  cached plugin task bundles, checked on every use; each step
                                  extracts its bundle under _temp/
  _tasks/_sdk/<agentVersion>/     the plugin task SDKs this agent version embeds
  <pipelineId>/                   Pipeline.Workspace; <pipelineId> is System.DefinitionId
    s/                            sources (Build.SourcesDirectory); several checkouts go to s/<alias>
    a/                            staging (Build.ArtifactStagingDirectory); recreated per job
    b/                            binaries (Build.BinariesDirectory)
    TestResults/                  Common.TestResultsDirectory; recreated per job
    <artifact>/                   downloaded artifacts (since M9); emptied before each download with the default targetPath
```

- `workspace.clean: outputs | resources | all` on a job deletes `b/`, `s/` or the whole
  workspace before the job. See [yaml-reference.md](yaml-reference.md#jobs).
- A `checkout` `path:` is relative to `Pipeline.Workspace`.
- `SecureFileDownload@1` writes to the agent temp folder and deletes the file at job end.
- `minzo-client run` empties `_temp` and `_spool` when it starts, because a job that was running
  when the agent last stopped may have left files there. A locked file only gives a warning.
- The folder variables are listed in [variables.md](variables.md).
- In a container job (since 2026-10-29) the agent mounts `<work>`, `<work>/_tool` (read-only)
  and `<work>/_tasks` (read-only) at their own paths, so the folder variables hold inside the
  container too ([agents.md](agents.md#container-jobs)).

## TLS

- **Server.** TLS is required. Either set `MZ_TLS_CERT` and `MZ_TLS_KEY` (TLS 1.2 or later), or
  terminate TLS at a reverse proxy and serve plain HTTP only to it. The session cookie is
  `__Host-mz_session` and `Secure`, so browsers keep it only over HTTPS (or on `localhost`).
- **Agent.** Refuses `http://` server URLs unless `--insecure-dev` is set. The agent is a Go
  binary and trusts the operating system's certificate store; install a private CA there. It has
  no CA-file flag.
- **Reverse proxy.** Allow idle or read timeouts longer than the 30 s long-poll (60 s or more), do
  not buffer SSE responses (`/api/dispatches/{id}/logs?stream=1` and `/api/runs/{id}/events`), and allow large request and
  response bodies on the git proxy path (`/api/agent/v1/git/`). A log stream sends
  `X-Accel-Buffering: no`, which nginx honours, and a `: keepalive` comment after 15 s without
  an event, so a read timeout of 60 s holds it open. The server ends each stream after 5 minutes
  and the browser resumes after the last line, so a proxy that cuts a stream sooner loses no line.
- **Database.** Set `sslmode` in `MZ_DATABASE_URL`.
- **Object storage.** Use `https://` for `MZ_S3_ENDPOINT` and `MZ_S3_PUBLIC_ENDPOINT`. Agents
  connect to `MZ_S3_PUBLIC_ENDPOINT` directly with presigned URLs, so it must be reachable from
  agent networks. The agent also accepts a plain `http://` endpoint, as the compose stack uses; the
  sha256 check still fails a changed archive, but the bytes travel unencrypted.
- **Webhooks.** Git hosts must reach `MZ_PUBLIC_URL` at `/api/hooks/{connectionId}` over HTTPS.
  When they cannot, publish only the webhook path through a DMZ proxy
  ([git-hosts.md](git-hosts.md#8-reaching-the-server-through-a-dmz-proxy)), or set the
  connection's `triggerMode` to `poll` ([git-hosts.md](git-hosts.md#2-trigger-modes)).
- **Git hosts, outbound.** The server needs outbound HTTPS to each git host: git for mirrors and
  polling, and the host API for pull request polling and status reporting
  ([git-hosts.md](git-hosts.md#3-polling), [git-hosts.md](git-hosts.md#5-status-reporting)).
  Connection URLs must be `https://`. git trusts the server's operating system certificate store
  (in the image, Debian's `ca-certificates`); there is no CA-file setting. For a git host behind
  a private CA, add the CA to that store (for the image, build a derived image that, as
  root, copies the CA to `/usr/local/share/ca-certificates/` and runs `update-ca-certificates`). `SSL_CERT_FILE` and
  `GIT_SSL_CAINFO` do not work: the server removes `GIT_*` variables from git's environment, and
  Debian's git ignores `SSL_CERT_FILE`.

Security background: [security.md](security.md).
