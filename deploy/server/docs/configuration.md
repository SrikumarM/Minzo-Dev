# Configuration

> Status: implemented in v1. A test checks that the variable tables below list exactly the `CI_`
> variables `minzo-server` and `minzo-client` read. Plugin task import is implemented after v1
> (2026-10-29); agent externals are post-v1.

This page lists every setting of `minzo-server` and `minzo-client`: server environment variables, agent
`configure` flags, file locations and TLS. It is for operators who install and run the platform.

## Server

### Commands

| Command | Purpose |
|---|---|
| `minzo-server serve` | Run the server (API, webhooks, agent API, git proxy, agent downloads, UI; the git poller and the trigger queue workers on every replica; watchdog, cron runner and scheduler when leader). Applies pending migrations first, then listens. Stops gracefully on `SIGINT` or `SIGTERM`: held job polls end at once with `204`, and other requests get up to 10 s to finish. |
| `minzo-server migrate` | Apply the embedded SQL migrations from `migrations/` and exit. Each file runs once, in its own transaction, under a database lock, so replicas starting together apply it once. A failed file leaves the database at the last applied migration; the command exits 1 naming the file. A database with a migration this binary does not have is refused. |
| `minzo-server bootstrap-admin --username admin [--force]` | Create the first global Admin, or re-enable that user as one, and print a one-time password on stdout. Refused while an enabled global Admin exists, unless `--force` is given to recover access. See [rbac.md](rbac.md#bootstrap-admin). |
| `minzo-server audit verify [--anchor <seq>:<hash>]` | Walk the audit hash chain and print `verified` with the row count and head, or `broken` with the first break, then the unsealed rows. With `--anchor`, also fail when the chain no longer holds that row with that hash. Stores the result for the Audit log screen. Exits 0 when verified, 1 when broken and 2 on any error. Applies pending migrations first, like `migrate`. See [security.md](security.md#audit-log-integrity). |
| `minzo-server seed-demo --i-understand-this-is-demo-data` | Fill a development database with sample data so every screen of the web UI has rows. Refuses with status 2, before it writes anything, unless every guard holds. **Development databases only; the data cannot be removed.** See [Demo data](#demo-data-seed-demo). |
| `minzo-server version` | Print the version. |
| `minzo-server backup keygen --out <file>` | Write a new database backup private key to `<file>` (mode 0600; an existing file is refused) and print its public key for a backup job. Needs no settings. See [backup-and-restore.md](backup-and-restore.md#1-make-a-key-pair). |
| `minzo-server restore --key <file> (--destination-url s3://<bucket>/<key> \| --file <path>) [--endpoint <url>] [--region <name>] [--force] [--accept-master-key-mismatch]` | Replace the database with an encrypted backup, then apply pending migrations. Run it before `serve`. Reads `CI_DATABASE_URL`, and `CI_S3_ENDPOINT`, `CI_S3_REGION` and the `AWS_*` credentials for `--destination-url`. Refuses a database that has tables unless `--force`, a backup from a newer server, and, when `CI_MASTER_KEY` is set and differs from the backup's, unless `--accept-master-key-mismatch`. Needs `pg_restore` and `psql`, which the image has. See [backup-and-restore.md](backup-and-restore.md#restore-into-a-fresh-container). |
| `minzo-server task import <dir\|zip>` | Import a plugin task bundle: check the folder or zip and its `task.yaml`, store the zip in the object store, record the task and write a `task.import` audit row. Reads the settings of `serve`, needs the object store (`CI_S3_BUCKET`), and applies pending migrations first, like `migrate`. Prints `imported <name> <version> (<name>@<major>)`. Exits 1 on any error, such as a refused bundle or a version imported already. See [plugin-sdk.md](plugin-sdk.md#importing-a-bundle). |

### Demo data (`seed-demo`)

> **Warning: run `seed-demo` on a development database only.**
>
> - The demo users and the audit rows it writes **cannot be removed**. Audit rows refuse every
>   UPDATE and DELETE, and the command has no reset. The only way back is to drop the database.
> - The guards below cannot tell a demo database from a **freshly bootstrapped real one**: a
>   database with an enabled Admin and no project passes all four. **The long flag
>   `--i-understand-this-is-demo-data` is the only protection against running the command on real
>   work.** Do not put it in a script or an alias that can reach a database you care about
>   ([TD-124](tech-debt.md#register)).

`minzo-server seed-demo --i-understand-this-is-demo-data` writes sample data so a new install can be
shown with every screen filled. It reads `CI_DATABASE_URL` and `CI_MASTER_KEY` (it seals the demo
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
4. `CI_PUBLIC_URL`, when set, names a loopback host (`localhost`, `127.0.0.1` or `[::1]`).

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
  `CI_DEMO_PASSWORD`; when it is empty the command generates one and prints it once, on the line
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
  these lines by hand ([TD-136](tech-debt.md#register)), and its artifacts are rows without objects
  in the bucket ([TD-137](tech-debt.md#register)).
- Reruns: `web-ci` run 3 has a second attempt of its Test stage, rerun in `failed` mode with two
  carried jobs, and `web-release` run 1 has a second attempt of its Build stage that published a
  second `drop`. Both runs are completed with `attempt` 2. A redeploy run of `web-release` run 1.
- Retention and favourites: `web-ci` run 4 is pinned by `demo.alice` and `api-release` run 2 by
  `demo.admin`. `demo.admin` stars `web-ci` and `api-release`, and `demo.alice` stars
  `web-release`.

The seed stands for a run history, not for a live system: the agents never poll, and the one
running job and the job that waits for an approval only look alive while the server keeps them so.
Start the demo server with `CI_HEARTBEAT_TIMEOUT=720h`, or the watchdog marks the demo agents
offline after 45 s and fails the running job. The queued run is a fork pull request waiting for
authorization, because the scheduler starts any other queued run at once
([TD-125](tech-debt.md#register)).

```sh
minzo-server migrate
minzo-server bootstrap-admin --username admin
CI_PUBLIC_URL=http://localhost:8080 CI_MASTER_KEY=...   minzo-server seed-demo --i-understand-this-is-demo-data
CI_HEARTBEAT_TIMEOUT=720h minzo-server serve
```

### Upgrading with replicas running

When old and new replicas serve at the same time, a browser that loaded the web UI from one
replica can ask another for a hashed web asset that only the first one has, and get a `404`
([TD-99](tech-debt.md#register)). Reload any browser tab that loaded during the upgrade window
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
subjects and the audit hash chain ([ADR 0022](adr/0022-roles-own-scope-robots-audit-chain-and-guide.md)).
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
([ADR 0025](adr/0025-case-insensitive-names-folder-records-token-renewal-overlay-layer-and-demo-seed.md)). It only moves forward: an older server refuses the database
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
permissions `runs.rerun` and `runs.retain` ([ADR 0026](adr/0026-stage-attempts-retention-leases-structured-job-logs-and-new-pipeline-wizard.md)).
It only moves forward: an older server refuses the database afterwards, so upgrade the servers
before the agents.

1. Upgrade all replicas together, or stop every old replica before you start a new one. An old
   replica does not know attempts: it would read the superseded rows of a stage that was rerun, and
   its scheduler would count them. Make no rerun until every replica runs the new version. The
   server does not hold a rerun back while versions are mixed, because replicas do not report their
   version ([TD-140](tech-debt.md#register)), so the upgrade procedure is the guard. Reload any
   browser tab that loaded during the window ([TD-99](tech-debt.md#register)).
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

### Upgrading to the `agenthall/` check name

Status checks are now posted as `agenthall/<statusName>` instead of `ci/<statusName>`
([ADR 0035](adr/0035-status-check-context-agenthall.md)). Before the first run on the new version,
change every GitHub branch protection or ruleset, and every ms-git-repos status-check policy
(genre `agenthall`), that requires `ci/<statusName>` so that it requires `agenthall/<statusName>`.
Until you do, a required check is never satisfied and pull requests wait. The server posts only the
new name and does not post the old one; GitLab needs no change ("Pipelines must succeed" ignores
names).

### Upgrading to the `minzo/` check name

Status checks are now posted as `minzo/<statusName>` instead of `agenthall/<statusName>`
([ADR 0054](adr/0054-minzo-status-check-context.md)). The server posts only the new name and does
not post the old one, and there is no alias.

1. **Before you deploy this version, change every host rule that requires the old name.**
   - **GitHub:** in every branch protection rule and ruleset, replace `agenthall/<statusName>`
     with `minzo/<statusName>` under "Require status checks to pass".
   - **ms-git-repos:** add a second status-check policy, genre `minzo` and the same name, beside
     the `agenthall` one with the same settings, and delete the `agenthall` policy once the first
     `minzo/` status has arrived. Replacing it outright instead would open the gap in step 2 for a
     policy set to "Apply only when status is posted", because nothing posts `minzo` yet.
2. **Until you do, the rule no longer does its job, and the server raises no error.** A GitHub
   rule, and an ms-git-repos policy whose applicability is "Apply by default", wait for a status
   that never arrives, so every pull request on the protected branch blocks. An ms-git-repos policy
   set to "Apply only when status is posted" silently stops applying: a pull request completes with
   nothing enforcing that check. Nothing in the server, the run page or the host reports this, so
   the only signal is the rule itself.
3. **Finding the rules.** On GitHub they are per repository: Settings > Branches (branch protection
   rules) and Settings > Rules > Rulesets, under "Require status checks to pass". The picker lists a
   check name only after a status with it was posted in the last 7 days, so `minzo/<statusName>` is
   not offered before the first run on the new version; add it through the REST API instead, which
   takes any name (`PATCH /repos/{owner}/{repo}/branches/{branch}/protection/required_status_checks`,
   or the ruleset's `required_status_checks` rule). On ms-git-repos they are per branch: Project
   settings > Repositories > the repository > Policies > the branch > Status checks, one policy per
   check, each with its own genre and name.

On GitHub the edit and the deploy belong in one window: changed early the rule blocks pull requests
until the deploy lands, changed late it leaves the gap in step 2. Naming both checks in the rule is
not a way out, because a GitHub rule requires every check it names, and one of the two is never
posted. On ms-git-repos the two policies overlap instead, so there is no window to hit. GitLab needs
no change ("Pipelines must succeed" ignores names). Statuses already on existing commits keep the
`agenthall/` name.

### Upgrading to the Minzo backup format

Database backups are written in format 2, whose magic, HPKE info, key text prefixes, master key
HMAC label, object-key suffix and destination probe are all named Minzo
([ADR 0055](adr/0055-minzo-backup-format.md)).

- **Nothing to do for the backups you already have.** This version reads format 1 as well as
  format 2, so every existing backup still restores from the UI and from `minzo-server restore`.
- **Key files need no change.** A private key file and a job's stored public key starting
  `agenthall-backup-private:` or `agenthall-backup-public:` are the same X25519 key under either
  prefix: they are accepted as they are, and take new format 2 backups.
  `minzo-server backup keygen` prints the new `minzo-backup-public:` prefix from now on.
- **New backups are named `.minzo-backup` and an older server cannot read them.** It matches only
  the old magic and fails with `not an AgentHall backup file`. So if you may roll the image back,
  keep a backup taken *before* this upgrade: that one restores under either version. The safety
  backup a live restore takes is format 2 as well, so it is readable only by this version or newer.
- Objects already in the destination keep their `.agenthall-backup` names, and the server finds
  every backup by the key its history row records, not by the suffix. A destination therefore
  holds both names after the upgrade, which is expected.
- **Test** on a destination now writes and deletes `<prefix>/.minzo-probe` instead of
  `.agenthall-probe`. Update a bucket policy or a folder rule that names the old probe object.

### Upgrading across the token merge

Robots are gone as a separate kind: they are registration tokens with **Only its own agents** set,
and migration `0035_tokens_merge_robots.sql` converts them ([ADR 0056](adr/0056-tokens-merge-robots.md)).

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
   already holds are untouched. Values minted from now on start `mz_` instead of `rt_`; both are
   accepted, so nothing has to be re-issued.

### Environment variables

| Variable | Default | Required | Description |
|---|---|---|---|
| `CI_DATABASE_URL` | — | Yes | PostgreSQL connection string (`postgres://` or `postgresql://`). Put TLS options (`sslmode`) here. Commands wait up to 30 s for the database at start. |
| `CI_LISTEN` | `:8443` | No | Listen address. |
| `CI_PUBLIC_URL` | — | Yes, for `serve` | External base URL, for example `https://ci.example.internal`: an absolute `http` or `https` URL. A trailing `/` is ignored. Used in UI links, in URLs handed to agents (git proxy), for each connection's `webhookUrl`, and as `System.ServerUri`. |
| `CI_TLS_CERT` | empty | No* | Path to the TLS certificate (PEM). |
| `CI_TLS_KEY` | empty | No* | Path to the TLS private key (PEM). |
| `CI_MASTER_KEY` | — | Yes, for `serve` | Secrets master key: 32 random bytes in standard base64. Encrypts connection auth and webhook secrets, secret runtime variables, variable group secrets and secure files with AES-256-GCM ([security.md](security.md#1-at-rest)). Losing it loses all of them. No error message quotes it. |
| `CI_S3_ENDPOINT` | empty | No | S3-compatible endpoint URL the server calls: an absolute `http` or `https` URL. Empty means the default service endpoint. Requests use path-style addressing. |
| `CI_S3_PUBLIC_ENDPOINT` | `CI_S3_ENDPOINT` | No | Endpoint the agents dial: an absolute `http` or `https` URL. Presigned URLs sign this host, so set it when agents reach the store under another name or port than the server, for example `http://localhost:8333` while the server uses `http://objects:8333`. |
| `CI_S3_BUCKET` | — | Yes, for `serve` | Bucket for artifacts and `PipelineCache@1` entries. The server does not create the bucket; create it first. |
| `CI_S3_REGION` | `us-east-1` | No | Bucket region. S3-compatible stores accept any value. |
| `CI_ARTIFACT_RETENTION_DAYS` | `30` | No | Days to keep a finished run's artifacts. An integer from 0 to 3650; `0` never prunes. Redeploy sources, the newest `CI_ARTIFACT_KEEP_RUNS` runs, the runs they pin, the run an environment's newest successful deployment came from, and every run a person retained with a pin are kept ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#retention-leases)). A run that a rerun reopened is never pruned while it runs. |
| `CI_ARTIFACT_KEEP_RUNS` | `10` | No | Newest `Succeeded` runs of each pipeline whose artifacts are kept whatever their age. An integer from 0 to 1000; `0` keeps none by count. Pull request runs and redeploy runs do not count. The count is per pipeline, not per branch ([TD-128](tech-debt.md#register)). The leases route returns both settings ([api/rest.md](api/rest.md#get-apirunsidleases)). |
| `CI_GIT_CACHE_DIR` | `/var/lib/ci/git` | No | Bare git mirrors, one per repository, as `<repositoryId>.git`. Per replica; keep it across restarts. Needs space for every connected repo, and mirrors never shrink ([TD-41](tech-debt.md#register)). The server image creates the default folder owned by uid 65532, the server user. |
| `CI_BACKUP_DIR` | `/var/lib/ci/backups` | No | Folder that local backup destinations are folders in ([ADR 0050](adr/0050-local-backup-destinations.md), [backup-and-restore.md](backup-and-restore.md#local-folder)). Read when a backup, test or restore uses a local destination, not at start, so an install with S3 destinations only needs no folder. The server image creates the default folder owned by uid 65532 with mode `0700`, and `docker-compose.yml` mounts the volume `backups` there. A local backup sits on the same host as the database, so it does not survive losing that host: copy it off the host. With several replicas the folder is the leader's only ([TD-284](tech-debt.md#register)). |
| `CI_GIT_POLL_WORKERS` | `4` | No | Concurrent git host polls per replica, for connections with `triggerMode` `poll` or `both`. An integer from 1 to 64. See [git-hosts.md](git-hosts.md#35-interval-and-rate-limits). |
| `CI_LOG_RETENTION_DAYS` | `30` | No | Days to keep a dispatch's log lines after the dispatch finished. An integer from 0 to 3650; `0` keeps them for ever. The leader deletes them once a day, and once at start. A run with a pin keeps its logs until the pin is released; the other retention leases keep artifacts only. A dispatch's secret variables go at the same time, but only once its run is completed, so a run that waits at a manual stage keeps the secret outputs its later stages read. |
| `CI_HEARTBEAT_TIMEOUT` | `45s` | No | An agent with no heartbeat for this long is marked offline and its running dispatches fail with `AgentLost`. Also the length of the watchdog's grace after a gap ([agents.md](agents.md#heartbeat-long-poll-and-the-watchdog)). A Go duration of at least `15s`. |
| `CI_AGENT_DIR` | `/usr/share/ci/agents` | No | **Fallback** folder holding `minzo-client-linux-amd64`, `minzo-client-windows-amd64.exe`, `minzo-client-linux-amd64.tar.gz`, `install-agent.sh` and `install-agent.ps1` (a missing one is not served), served without sign-in at `/download/<name>` with SHA-256 at `<name>.sha256`, and also at the names from before the rename. A `<name>.version` file beside a binary sets the version offered for self-update; without it the server's own version is offered. The server re-reads a file's SHA-256 when its size or modification time changes, so a replaced file needs no restart. The server image copies in the `agents/` folder of `deploy/server` at build time ([agents.md](agents.md#building-and-publishing-agent-binaries)). Since 2026-11-21 this folder is consulted **per file name, and only while nothing is uploaded under that name**: an upload on Downloads > Versions takes over that name and the copy here becomes unreachable, rollback included ([ADR 0058](adr/0058-uploaded-agent-versions.md)). The Downloads page lists the files present (`GET /api/agent-packages`, [ADR 0041](adr/0041-agent-downloads-page.md)). |
| `CI_DEMO_PASSWORD` | generated | No | Password of every demo user, read by `seed-demo` only. Empty: `seed-demo` generates one and prints it once. Never applied to a demo user that already exists. |
| `CI_SESSION_TTL` | `12h` | No | The idle timeout a session starts with: a session unused for this long ends. A positive Go duration such as `12h` or `30m`. **The database value wins after the upgrade to [ADR 0057](adr/0057-sign-in-screen-and-policy.md).** The server that first applies migration 0036 writes this value into the sign-in policy's `sessionIdleMinutes` once, so an operator who had set it keeps it; after that the policy is edited on Administration > Sign-in > Policy and this variable is ignored. A value the policy would refuse is clamped to the nearer end of its range, never dropped: `2m` is stored as the 5-minute floor and `30d` as the 7-day ceiling, so the upgrade can only keep or tighten the timeout you had, never loosen it. The absolute lifetime, 7 days after login, is the policy's `sessionAbsoluteHours`. |
| `CI_TRUSTED_PROXIES` | empty | No | Comma-separated CIDRs or addresses of the reverse proxies in front of the server. When the TCP peer is one of them, the client address for the login rate limit is the rightmost `X-Forwarded-For` entry that is not ([rbac.md](rbac.md#login-rate-limit)). Empty means the peer is always the client. List only the proxies themselves: any host in the list can choose the address the limit counts. |
| `CI_ALLOW_REMOTE_LOGIN_TASKS` | `false` | No | `true` lets steps use the Gated tasks, which log in to another machine over SSH or WinRM: `SshCommand@1`, `SshFileCopy@1`, `RemotePowerShell@1`, `RemoteWindowsFileCopy@1`, `IISRemoteDeploy@1` and `SqlRemoteDacpacDeploy@1` ([tasks/README.md](tasks/README.md)). The value is read the way Go's `strconv.ParseBool` reads it: `true`, `True`, `TRUE`, `t`, `T` or `1` turns it on, `false`, `False`, `FALSE`, `f`, `F` or `0` leaves it off, and any other value stops the server at start. While it is `false` the compiler refuses such a step (`task 'SshCommand@1' logs in to another machine; an admin must set CI_ALLOW_REMOTE_LOGIN_TASKS=true`), and the scheduler fails a job that holds one when it starts, so a run compiled before a restart that turned it off does not run it. These tasks break the agent's pull-only model on purpose ([security.md](security.md#remote-login-tasks)). Every replica must have the same value. |
| `CI_MCP_ENABLED` | `true` | No | Serves the Model Context Protocol endpoint, `POST /api/mcp`, so an assistant such as Claude Code or Claude Desktop can read this server and queue, cancel or rerun work ([api/mcp.md](api/mcp.md), [ADR 0059](adr/0059-mcp-endpoint.md)). The value is read the way Go's `strconv.ParseBool` reads it, and any other value stops the server at start. `false` makes the endpoint answer `404 not_found` while leaving the route in the server's route table, so it stays documented and gated. The endpoint takes an **API token** only and refuses a browser session with `403 forbidden` (`token_only`); it adds no permission of its own, because each of its tools is dispatched through the same route and the same permission check as the REST call it mirrors. Every replica should have the same value, or whether an assistant can reach the server depends on which replica answers. |
| `CI_SMTP_HOST` | — | No | Mail server for email notification channels ([ADR 0036](adr/0036-notifications.md)). Empty leaves email off: an email channel can be saved, and its test send and deliveries fail with `email is not configured on this server`. Webhook channels need no mail server. |
| `CI_SMTP_PORT` | `587`, or `465` with `CI_SMTP_TLS=tls` | No | The mail server's port, 1 to 65535. Read only when `CI_SMTP_HOST` is set. |
| `CI_SMTP_TLS` | `starttls`, or `tls` when `CI_SMTP_PORT` is `465` | No | `starttls`: the connection upgrades to TLS before the login or the message, and the send fails when the server does not offer STARTTLS. `tls`: the connection is encrypted from the first byte (implicit TLS, usually port 465). `none`: no encryption, for a relay on a trusted network; with `CI_SMTP_USERNAME` set, the login is then refused unless the server is on the same host, since the password would cross the network in clear text. The server certificate is always checked against `CI_SMTP_HOST`. |
| `CI_SMTP_USERNAME` | — | No | Login name (SMTP `AUTH PLAIN`). Set it together with `CI_SMTP_PASSWORD`, or neither. |
| `CI_SMTP_PASSWORD` | — | No | Login password. Never written to a log, an error message or the audit log. |
| `CI_SMTP_FROM` | — | When `CI_SMTP_HOST` is set | The sender address, such as `minzo@example.internal` or `Minzo Dev <minzo@example.internal>`. |

\* TLS is required on every connection. Set both `CI_TLS_CERT` and `CI_TLS_KEY`, or neither and
terminate TLS at a reverse proxy in front of the server; setting only one stops the server at
start. See [TLS](#tls).

Only `serve` needs `CI_PUBLIC_URL`, `CI_MASTER_KEY` and `CI_S3_BUCKET`: it refuses to start when
one is missing or invalid, while `migrate`, `bootstrap-admin` and `audit verify` run without them.
`seed-demo` needs `CI_MASTER_KEY` and reads `CI_PUBLIC_URL` as a guard.
Error messages never show the password in `CI_DATABASE_URL` or the value of `CI_MASTER_KEY`.

One setting of the design is post-v1, and no code reads it: `CI_EXTERNALS_DIR`, the folder
of runtimes the server would serve to agents, such as `mingit-x64.zip`, together with the agent's
externals route ([TD-101](tech-debt.md#register)). Plugin tasks do not need it: their `node`
handler takes a Node.js 24 verified from the upstream mirror, from the agent's tool cache or
downloaded there. `CI_ALLOW_REMOTE_LOGIN_TASKS` is read since batch Gated, after
v1 (ADR 0028).

At start, `serve` finds `git-http-backend` through `git --exec-path` and exits when git is
missing. The server image ships git 2.47 on `debian:trixie-slim`.

Each replica holds two database connections outside its connection pool: one `LISTEN ci_dispatch`
connection that wakes held job polls, and one that holds or tries for the leader lock
(`pg_try_advisory_lock(1)`). A transaction-pooling proxy in front of PostgreSQL breaks both;
connect the server directly or use session pooling. The leader session sets
`idle_session_timeout = '15s'` and pings every 5 s, so when the leader's host dies PostgreSQL ends
its session and frees the lock within about 15 s, and another replica takes it within 5 s more. A
new leader starts its watchdog in grace for one `CI_HEARTBEAT_TIMEOUT`, so after a leader change
an agent lost at the same time shows offline that much later than the usual 60 s.

**Object storage credentials** are not platform variables. The S3 client reads the standard SDK
environment variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`), the
shared credential files or an instance role. Only the server needs them; agents use presigned URLs
([ADR 0003](adr/0003-presigned-object-storage-urls.md)). The server presigns, reads object sizes
and deletes objects, so the credentials need `PutObject`, `GetObject` and `DeleteObject` on the
bucket. On a versioned bucket, add a lifecycle rule that expires noncurrent versions and delete
markers, or pruned and swept objects keep using space.

Example server environment file:

```sh
CI_DATABASE_URL=postgres://ci:change-me@postgres:5432/ci?sslmode=require
CI_LISTEN=:8443
CI_PUBLIC_URL=https://ci.example.internal
CI_TLS_CERT=/etc/ci/tls/server.crt
CI_TLS_KEY=/etc/ci/tls/server.key
CI_MASTER_KEY=REPLACE_ME
CI_S3_ENDPOINT=https://objects.example.internal
CI_S3_BUCKET=ci-artifacts
CI_S3_REGION=us-east-1
CI_ARTIFACT_RETENTION_DAYS=30
CI_ARTIFACT_KEEP_RUNS=10
CI_GIT_CACHE_DIR=/var/lib/ci/git
CI_BACKUP_DIR=/var/lib/ci/backups
CI_GIT_POLL_WORKERS=4
CI_HEARTBEAT_TIMEOUT=45s
CI_AGENT_DIR=/usr/share/ci/agents
CI_SESSION_TTL=12h
```

Generate the master key once and store it in your secret manager:

```sh
openssl rand -base64 32
```

> Losing `CI_MASTER_KEY` makes every stored secret and connection credential unreadable. Key
> rotation is not designed yet ([tech-debt.md](tech-debt.md)).

### Retention policy (migration 0025)

Four settings stay environment variables and keep their meaning: `CI_LOG_RETENTION_DAYS` (log lines), `CI_ARTIFACT_RETENTION_DAYS` and `CI_ARTIFACT_KEEP_RUNS` (artifacts). They prune the *contents* of finished runs, for every project alike. Since 2026-11-01 ([ADR 0037](adr/0037-retention-policy-and-pruner.md)) a separate, database-held policy decides which whole runs are deleted, and how long and how large a pipeline's cache may be. It is set in the web UI or the API ([api/rest.md](api/rest.md#retention)), globally (Administration, Retention defaults), per project (Project settings, Retention) and per pipeline (the pipeline's edit screen), each field inheriting from the next wider level:

| Policy field | Built-in default | Replaces |
|---|---|---|
| `keepRuns`: newest finished runs of a pipeline kept | `0`, no limit | new |
| `keepDays`: days a run is kept after it finishes | `0`, no limit | new |
| `cacheDays`: days a cache entry is kept after its save | `7` | the fixed 7 days of the cache expiry |
| `cacheMaxMb`: size one pipeline's cache may reach | `0`, no limit | new; the least recently used entries go first |

An upgrade changes nothing until a policy sets a limit: runs are kept for ever and cache entries expire after 7 days, as before. A run is deleted only when it is beyond the newest `keepRuns` of its pipeline **and** older than `keepDays` (a field at `0` does not limit); pins, an environment's current deployment, redeploy sources, runs another run reads, unfinished runs and the newest successful run of each pipeline are never deleted ([artifacts-and-redeploy.md](artifacts-and-redeploy.md#retention-policy)). The environment variables above still apply to the logs and artifacts of the runs the policy keeps; the policy cannot override them per project. The Retention defaults screen shows their values read-only.

### Database backups (migration 0029)

Migration 0029 adds the backup destinations, jobs and history ([ADR 0047](adr/0047-database-backup-and-restore.md)). No setting is added: destinations and jobs are configured in the web UI and reach their buckets with the artifact store's credentials and, unless a destination overrides them, `CI_S3_ENDPOINT` and `CI_S3_REGION`. Backups need `pg_dump`, `pg_restore` and `psql` 17 or newer in the server image (the Dockerfile installs `postgresql-client`). Jobs run on the leader, one backup at a time, and their cron is read in UTC. See [backup-and-restore.md](backup-and-restore.md).

### Single sign-on and two-step sign-in (migration 0030)

Migration 0030 adds the sign-in providers, the sign-in settings, provider links, the second factor and its recovery codes, a `via` column on sessions and a `source` column on role assignments ([ADR 0048](adr/0048-oidc-sso-and-totp-mfa.md)). No setting is added: providers and the two settings are configured in the web UI. Single sign-on needs `CI_PUBLIC_URL`, the base of the redirect URI `<CI_PUBLIC_URL>/api/auth/oidc/callback`. See [sso.md](sso.md).

### Local backup destinations (migration 0032)

Migration 0032 gives a backup destination a `type`, `s3` (every existing destination) or `local`, and a `path`, the folder of a local destination under `CI_BACKUP_DIR` ([ADR 0050](adr/0050-local-backup-destinations.md)). One check per type replaces the bucket length check of 0029. Mount a volume at `CI_BACKUP_DIR` before adding a local destination; the compose files do. Forward only, like every migration.

### Two-step sign-in clock drift (migration 0033)

Migration 0033 adds `offset_steps` to the second factor, the drift of a user's authenticator clock in 30-second steps that a resync measured, from -20 to 20 ([ADR 0051](adr/0051-two-step-resync-and-self-reset.md)). Existing factors get 0, which checks codes as before. Forward only, like every migration.

### Values fixed by the design

These values have no setting in v1. They are listed so operators know what to expect.

| Value | Setting |
|---|---|
| Agent heartbeat interval | 10 s (sent to the agent at registration as `heartbeatSeconds`) |
| Long-poll wait | 30 s (sent as `pollWaitSeconds`); an agent may ask for 1 to 30 s |
| Watchdog interval | 15 s, leader only |
| Watchdog grace after a gap | One `CI_HEARTBEAT_TIMEOUT`, after its first pass or any pass more than two intervals after the last complete one |
| Unreported claim | Requeued, or failed with `AgentLost` once started, 30 s after the claim or the start |
| Claim candidates | The 100 oldest queued dispatches of the pool per attempt ([TD-38](tech-debt.md#register)) |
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
| Login rate limit | Per minute, by default: 5 for one username from one address, 5 for one address, 50 for one username from all addresses. Sign-in policy settings since [ADR 0057](adr/0057-sign-in-screen-and-policy.md), each with a range ([rbac.md](rbac.md#login-rate-limit)) |
| Session lifetime | 7 days after login by default (`sessionAbsoluteHours`, 1 to 720); the idle timeout is `sessionIdleMinutes`, seeded from `CI_SESSION_TTL`. Neither can be switched off |
| API token lifetime | 90 days by default, at most 365, chosen per token; both are sign-in policy settings (`tokenDefaultDays`, `tokenMaxDays`), which also bound a registration token's expiry |
| Session and login-counter cleanup | Every 10 min. The same pass deletes webhook delivery ids older than 10 min and processed trigger events older than 30 days |
| Template limits | 100 files, depth 100, 20 MB |
| Job timeout | `timeoutInMinutes` default 60; 0 means the maximum, 360 |
| Job cancel timeout | `cancelTimeoutInMinutes` default 5 |
| Artifact retention pass | Leader only, at each leader term start and then daily. It prunes as `CI_ARTIFACT_RETENTION_DAYS` and `CI_ARTIFACT_KEEP_RUNS` say, then deletes due objects |
| Run retention pass | Leader only, at each leader term start and then hourly (every minute while a backlog is left). It deletes at most 2,000 runs per pass, 20 to a transaction with 100 ms between transactions, through the run delete path, then sweeps due objects. It does nothing while no policy sets `keepRuns` or `keepDays`. Each pass is logged, and each deleted run is audited as `run.delete` with `by: retention` |
| Presigned artifact URL | Valid 15 min, for one object and one method |
| Uncommitted upload | Due for deletion 15 min + max(1 h, its size at 1 MiB/s) after the presign. The first daily pass more than 5 min after that deletes the object |
| Artifact caps | 100 uploads per dispatch, 1,000 artifacts per run, `properties` at most 16 KiB, one archive at most 5 GiB ([TD-15](tech-debt.md#register)); a download stops past 64 GiB expanded or 1,000,000 entries |
| Cache entries | `PipelineCache@1`: one entry at most 5 GiB, a key at most 1,024 bytes. The artifact retention pass deletes entries saved more than `cacheDays` ago (default 7 days; [Retention policy](#retention-policy-migration-0025)), and the least recently used beyond `cacheMaxMb`, and queues their objects for deletion ([TD-73](tech-debt.md#register)) |
| `pool: server` HTTP requests | `HttpRequest@1` requests leave from 16 workers on the leader. A request's timeout is the smallest of its `timeoutSeconds`, 300 s and the job's remaining time; an attempt with no result 30 s after that timeout is sent again |
| Live log streams | Each polls the database once a second; `: keepalive` after 15 s without an event; ends after 5 minutes; at most 1,000 open per replica, then `503` ([TD-87](tech-debt.md#register)) |
| Web UI refresh | Lists and the Dashboard every 15 s; the run page every 5 s until the run is final; nothing while the tab is hidden |
| Notification delivery | 2 workers per replica send from a queue table; a claimed row is leased for 1 min, and an idle worker looks again after 2 s. A webhook post or an SMTP conversation times out after 20 s, a webhook redirect is not followed, and a webhook body is at most 64 KiB. A failed send waits 10 s, doubling to 10 min, and gives up at the 8th failure (about 20 minutes); a refusal that would repeat, such as a webhook answering `400` or `404` or a mail server answering `5xx`, gives up at once. Finished and given-up rows are deleted after 14 days. A user may test-send 10 times a minute |

## Agent

### Commands

| Command | Purpose |
|---|---|
| `minzo-client configure ...` | Register with the server and write the local config. Flags below. Run it as root or Administrator; on macOS as the build user. |
| `minzo-client run` | Run the heartbeat and job poll in the foreground until stopped (containers, debugging). Logs to standard error. The services run this command. |
| `minzo-client service install` | Creates or updates the `minzo` service, gives its account the work folder and `agent.key`, and configures restart after an update handoff. See [agents.md](agents.md#linux-install). |
| `minzo-client service uninstall` | Stop and remove the service. Nothing to remove is not an error. |
| `minzo-client version` | Print the agent version. |

Exit codes: `0` stopped or done, `1` failure, `2` usage error, `3` the server refused the agent's
secret (run `configure` again). Neither service restarts on `3`.

### `configure` flags

```sh
minzo-client configure --url https://ci.example --token mz_xxx --pool windows-iis-prod \
                   [--name web-01] [--work D:\ci\_work] \
                    [--environment production [--tags iis,web]] [--capability key=value ...]
                    [--env NAME ... | --no-env]
```

| Flag | Required | Description |
|---|---|---|
| `--url` | Yes | Server URL. Must be `https://` unless `--insecure-dev` is set. |
| `--token` | Yes | Registration token (`mz_...`). Tokens are scoped to pools and environments, expire, may have a use limit, and can be revoked. |
| `--pool` | Yes | Pool to join. The token must allow it. If the token has `autoCreate`, a missing pool is created. |
| `--name` | No | Agent name, unique within the pool ignoring case: 1 to 64 characters from `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`. Default: the host name. |
| `--work` | No | Work folder. Default: `_work` beside the minzo-client executable. A relative path is resolved beside the executable. |
| `--environment` | No | One environment to join as a `virtualMachine` resource: a bare name, which must match exactly one of the token's environments, or `project/environment`. The token must allow it. |
| `--tags` | No | Comma-separated tags for the environment resource, for example `iis,web`. Needs `--environment`. Deployment jobs select targets by tags. |
| `--capability` | No | Capability as `key=value`, matched by job `demands`. Repeatable. Reported with the detected capabilities, replacing a detected one with the same name. Admins set user capabilities with `PATCH /api/agents/{id}`. |
| `--env` | No | Save one configure-time environment variable for service jobs. Repeatable. `PATH` is saved automatically. |
| `--no-env` | No | Remove a previously saved environment and do not save `PATH`. Cannot be combined with `--env`. |
| `--insecure-dev` | No | Allow an `http://` server URL. Local development only. |

Behaviour:

- `configure` checks it can write the config folder, then calls `POST /api/agent/v1/register`,
  retrying network errors and `5xx` answers up to 5 attempts, and writes `agent.json` and
  `agent.json`, `agent.key` and `env.json` (below). A refused registration prints the server's message and exits 1.
- Running `configure` again with the same name re-registers. The server replaces the agent public key
  and keeps the agent id. See [agents.md](agents.md#re-registration-and-secret-rotation).
- Heartbeat interval and poll wait come from the server; there are no agent flags for them.
- The agent downloads no externals in v1. A Windows agent needs Git for Windows 2.31 or later on
  `PATH` (2.35 for a sparse checkout); it also gives `BashScript@1` its bash. Downloading MinGit
  from the server is post-v1 ([TD-101](tech-debt.md#register)).

### Agent environment variables

| Variable | Default | Required | Description |
|---|---|---|---|
| `CI_AGENT_CONFIG_DIR` | `/etc/minzo` on Linux, `C:\ProgramData\minzo` on Windows, `~/minzo` on macOS | No | Config folder holding `agent.json`, `agent.key` and `env.json`. An old `ci-agent` folder is still read for migration. |

`minzo-client` reads no other `CI_` variable.

Bootstrap scripts ([deploy/client/cloud-init.yaml](../deploy/client/cloud-init.yaml),
[deploy/client/user-data.ps1](../deploy/client/user-data.ps1)) use shell variables such as `CI_URL`,
`CI_REG_TOKEN`, `CI_POOL`, `CI_ENVIRONMENT` and `CI_TAGS`. They only feed the `configure` command
line; `minzo-client` does not read them. The cloud-init example deletes its env file after
`configure`. See [agents.md](agents.md).

### Agent file locations

| File or folder | Contents | Protection |
|---|---|---|
| `agent.json` | `url`, `agentId`, `poolId`, `name`, `pool`, `work`, capabilities and timing | Linux: mode `0644`, owner root. Windows: inherits the config folder's DACL. |
| `agent.key` | Ed25519 PKCS#8 private key | Mode `0600`; service account only (SYSTEM and Administrators on Windows). |
| `env.json` | PATH plus repeatable `--env NAME` selections | Mode `0600`; service account only (SYSTEM and Administrators on Windows). |
| `<work>/` | Job workspaces and the task cache | Linux: owned by `minzo`. Windows: owner Administrators, DACL `D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)`. |

These files live in `/etc/minzo` on Linux, `C:\ProgramData\minzo` on Windows and `~/minzo` on macOS, or in `CI_AGENT_CONFIG_DIR`.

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

- **Server.** TLS is required. Either set `CI_TLS_CERT` and `CI_TLS_KEY` (TLS 1.2 or later), or
  terminate TLS at a reverse proxy and serve plain HTTP only to it. The session cookie is
  `__Host-ci_session` and `Secure`, so browsers keep it only over HTTPS (or on `localhost`).
- **Agent.** Refuses `http://` server URLs unless `--insecure-dev` is set. The agent is a Go
  binary and trusts the operating system's certificate store; install a private CA there. It has
  no CA-file flag.
- **Reverse proxy.** Allow idle or read timeouts longer than the 30 s long-poll (60 s or more), do
  not buffer SSE responses (`/api/dispatches/{id}/logs?stream=1`), and allow large request and
  response bodies on the git proxy path (`/api/agent/v1/git/`). A log stream sends
  `X-Accel-Buffering: no`, which nginx honours, and a `: keepalive` comment after 15 s without
  an event, so a read timeout of 60 s holds it open. The server ends each stream after 5 minutes
  and the browser resumes after the last line, so a proxy that cuts a stream sooner loses no line.
- **Database.** Set `sslmode` in `CI_DATABASE_URL`.
- **Object storage.** Use `https://` for `CI_S3_ENDPOINT` and `CI_S3_PUBLIC_ENDPOINT`. Agents
  connect to `CI_S3_PUBLIC_ENDPOINT` directly with presigned URLs, so it must be reachable from
  agent networks. The agent also accepts a plain `http://` endpoint, as the compose stack uses; the
  sha256 check still fails a changed archive, but the bytes travel unencrypted.
- **Webhooks.** Git hosts must reach `CI_PUBLIC_URL` at `/api/hooks/{connectionId}` over HTTPS.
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
