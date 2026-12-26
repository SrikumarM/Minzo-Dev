# Database backup and restore

Minzo Dev can back up its own PostgreSQL database to S3 buckets on a schedule. You restore from the
command line, into a fresh container, or from the web UI while the server runs. Each backup is
encrypted to a public key. The server never holds the private key, so someone who takes the server
or the bucket cannot read the backups. The design is in
ADR 0047, and the routes are in
[api/rest.md](api/rest.md#backups).

Files are written in format 3: each part of the file carries a signature made with the server's
`MZ_MASTER_KEY`, so a restore runs only what this server wrote. Format 2 files, from servers before
signatures, are still read, but only `minzo-server restore` with `--accept-master-key-mismatch`
restores them ([The master key](#the-master-key)). A server that does not know a file's format
refuses it rather than guessing.

## Contents

- [What is in a backup](#what-is-in-a-backup)
- [1. Make a key pair](#1-make-a-key-pair)
- [2. Add a destination](#2-add-a-destination)
- [3. Add a backup job](#3-add-a-backup-job)
- [Restore into a fresh container](#restore-into-a-fresh-container)
- [Restore in the running server](#restore-in-the-running-server)
- [Audit log backups](#audit-log-backups)
- [The master key](#the-master-key)
- [Troubleshooting](#troubleshooting)

## What is in a backup

A backup holds the whole database, written by `pg_dump --format=custom`. That includes projects,
pipelines, runs and their logs, users, roles, sessions, API tokens, the audit log, connections,
variable groups and secure files (still sealed with `MZ_MASTER_KEY`), and the backup settings and
history themselves.

A backup does **not** hold:

- **Artifacts and pipeline caches.** They live in the artifact bucket (`MZ_S3_BUCKET`). A restored
  run can point at an artifact that retention deleted after the backup was taken. Its download then
  fails, and so does a rerun of its deploy stage. Protect that bucket with the storage provider's own
  versioning or replication.
- **The git mirrors** in `MZ_GIT_CACHE_DIR`. The server fetches them again.
- **Settings in `.env`**, the TLS files and `MZ_MASTER_KEY`. Keep a copy of `.env` somewhere safe and
  separate.

Who can do what: `backups.view` sees the two screens, `backups.manage` changes destinations and
jobs and runs them, and `backups.restore` restores. Only Admin holds them by default
([rbac.md](rbac.md)). A restore also needs a signed-in browser session, never an API token, and
every permission of the Admin role, because the restored users and roles replace today's. Every
change, run and restore writes an audit row.

## 1. Make a key pair

On a machine you trust, with the server image:

```sh
docker compose run --rm -v "$PWD:/keys" --user "$(id -u)" server backup keygen --out /keys/minzo-backup.key
```

The command writes the private key to `minzo-backup.key` with mode 0600, and prints one line
starting `minzo-backup-public:`. That line is the public key, and it goes into the backup job.

Keep the private key away from the server:

- Store it in a password manager or a secrets vault, and keep a second copy offline, for example
  printed or on an encrypted USB key in a safe.
- Do not put it on the server host, in `.env`, or in the backup bucket. If it is lost, no backup
  made with its public key can be restored. Nobody can recover it, including the server.
- To rotate, make a new pair and put the new public key into the job. Keep the old private key
  until the last backup made with it has been pruned.

## 2. Add a destination

Go to **Backups > Database backups > Destinations > Add destination** and pick a **Type**:
**S3 bucket** or **Local folder**.

### S3 bucket

- **Bucket**: a bucket only for backups. The artifact bucket is refused, because artifact
  retention and lifecycle rules must never touch backups. Create the bucket first in your
  storage. A lifecycle rule or object lock on it is a good second line of defence.
- **Prefix** (optional): a folder in the bucket, for example `minzo/prod`.
- **Region** and **Endpoint** (optional): only when the bucket is somewhere other than the
  artifact store. Empty uses `MZ_S3_REGION` and `MZ_S3_ENDPOINT`.

The server reaches the bucket with the **same credentials as the artifact store**
(`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, or the instance role). Grant those credentials
`s3:PutObject`, `s3:GetObject`, `s3:DeleteObject` and the multipart actions on the backup bucket.
No credential is entered in the UI or stored in the database.

**Test** in the row writes a small object, `<prefix>/.minzo-probe`, and deletes it again.

### Local folder

Since 2026-11-10 (ADR 0050). A local destination is a
folder on the server's host, under `MZ_BACKUP_DIR` (default `/var/lib/minzo/backups`, the `backups`
volume in `docker-compose.yml`).

- **Folder**: a relative path under `MZ_BACKUP_DIR`, for example `prod` or `minzo/prod`: up to
  200 letters, digits, `.`, `_`, `-` and `/`. A path that starts with `/`, has a `.` or `..`
  segment, or leads out of `MZ_BACKUP_DIR` through a symlink is refused.

The server creates the folders with mode `0700` and the backup files with mode `0600`, owned by the
server user (uid 65532). Each file is written to a temporary name, synced and renamed, so a file
with the final name is always complete. Keep the newest, history, **Test** (writes and deletes
`.minzo-probe` in the folder) and **Restore** work as for a bucket.

> **Warning.** A local backup is on the same host as the database. It does not protect you
> against losing that host or its disk. Copy the folder to another machine or to object storage
> on a schedule, for example with `rsync` or `rclone` from the host's volume path
> (`docker volume inspect <project>_backups`).

With more than one server replica, the folder is on the leader's host only: use an S3 bucket
there (TD-284).

## 3. Add a backup job

Go to **Backups > Database backups > Jobs > Add backup job**.

- **Destination**: one of the destinations. It stays once the job has a backup: to move, delete the
  job and make a new one.
- **Schedule**: a five-field cron, read in **UTC**. `0 2 * * *` is every day at 02:00 UTC.
- **Keep the newest backups**: after each successful backup, older successful backups of the job
  are deleted from the bucket.
- **Public key**: the line from step 1.

The run button in the job's row queues a backup at once. Click the job's name to open its history,
which shows when each backup started, how long it took, its size, its object key, its status and
any error.

Only one backup runs at a time in the whole cluster. The dump is streamed through the encryption
straight into the bucket, so it never lands on the server's disk. Objects are named
`<prefix>/<job>/<UTC time>-<run>.minzo-backup`. A dump needs `pg_dump` 17 or newer, which the
server image includes. It dumps the PostgreSQL 16 of the compose file.

## Restore into a fresh container

Use this path after losing the database or the host, or to move to a new one. You need the
backup's object key from the job history, or the audit log, or the bucket's listing. You also need
the private key file, and the old `.env` (at least `MZ_MASTER_KEY`).

1. Put the old `.env` in place and start **only** the database:

   ```sh
   docker compose up -d postgres
   ```

2. Restore, with the key file mounted read-only:

   ```sh
   docker compose run --rm -v "$PWD/minzo-backup.key:/keys/backup.key:ro" server \
     restore --key /keys/backup.key \
     --destination-url s3://my-backups/minzo/prod/nightly/20261105T020000Z-42.minzo-backup
   ```

   For a copy of the file on disk, use `--file /keys/backup.minzo-backup` instead of
   `--destination-url`, after mounting the file. A backup of a local destination is already in
   the `backups` volume, which `docker compose run` mounts:
   `--file /var/lib/minzo/backups/<folder>/<job>/<time>-<run>.minzo-backup` (the history row's
   object key is the part after `<folder>/`). A destination with its own region or endpoint
   needs `--region` or `--endpoint`.

3. Start the server:

   ```sh
   docker compose up -d
   ```

`restore` refuses a database that already has tables, because it replaces all of them. If the
server has started once against the new database, its migrations created tables, and you add
`--force`. It also refuses a backup made by a newer server than the image. After restoring, it
applies this server's migrations, so a backup from an older server works.

> **A restored install that has no enabled global Admin can be claimed by whoever reaches it
> first.** The restored database carries its users, so this is normally not the case. But if you
> restored a backup taken before the first administrator existed, or an empty one, the server mints
> a first-run setup token at start and `/signup` hands a global Admin to anyone holding it
> ([configuration.md](configuration.md#first-run-setup), [security.md](security.md#first-run-setup)).
>
> So on such a restore: keep the server off the network until you have claimed it, claim it at once,
> and then check that `auth.setup_admin` in the audit log names your account and no other. The same
> exposure has always existed through `bootstrap-admin`, but that one needed a shell on the host.

## Restore in the running server

1. Open **Backups > Database backups > Jobs**, click the job, and choose **Restore** on a succeeded row.
2. Choose the private key file. It is sent to the server for this restore only, held in memory,
   and never stored or logged.
3. Type the database name to confirm.

Before anything changes, the server checks that the key opens the backup, that the backup is not
from a newer server, that the master key matches, and that the file carries this server's
signature ([The master key](#the-master-key)). It checks the signature again on every part of the
file while it restores, so a file swapped in the bucket meanwhile is refused too. Then:

1. **Maintenance mode.** Every API call answers `503`, and the UI shows a banner. On a server with
   several replicas, only the replica that received the restore stops answering (TD-272).
   Restore with one replica running.
2. **Safety backup.** The current database is backed up to the job's destination, with the job's
   public key. It is listed as a "Safety" row in the history after the restore.
3. **Restore.** Every table is dropped and recreated from the backup, in one transaction. If
   anything fails, the transaction rolls back and the **current data stays as it was**.
4. **Migrate and restart.** The server applies its migrations, records the restore in the restored
   audit log, and exits. Compose's `restart: unless-stopped` starts it again within seconds. Without
   a restart policy, start it yourself.

What happens to current data: everything written after the backup was taken is gone, unless you
restore the safety backup again. Sessions and API tokens are the backup's, so everyone who signed
in later signs in again. Agents registered after the backup must be registered again. Runs that
were running are as the backup recorded them, and their agents' reports are refused.

## Audit log backups

**Backups › Audit log backups** keeps a copy of the audit log outside the database. It uses the same
destinations and the same kind of key pair as a database backup. Make a job there with a schedule
and a public key.

- **Incremental.** Each run exports only the audit rows sealed since the job's last successful run.
  The first run of a job exports the whole log, at most 50,000 rows per file: a longer history is
  split into several runs and files, one after the other. A run with nothing new succeeds and writes
  no file. Deleting a job and making a new one starts again from the first row.
- **One file per run.** Files are never appended to or overwritten. Each name holds the run's UTC
  time, its run number and the chain sequences inside, for example
  `audit/daily/20261209T030000Z-17-seq101-250.minzo-audit`.
- **Kept.** An audit job never deletes old files, because each holds only its own rows. Delete files
  from the bucket or folder yourself when you no longer need them.
- **Not restorable.** To read a file, open **Audit log › Load backup**. Pick a stored backup, or
  upload a `.minzo-audit` file from your computer, and paste the private key. The rows show in a
  read-only view with a check of the file's hash chain. Nothing is imported into the live log.
  Loading needs `audit.view` over every row and `backups.view`.
- **After a database restore** the audit log and the job's history go back to the backup's point.
  The next audit run then exports some sequences again, into a file with a new name.

## The master key

Connection credentials, secrets and secure files are sealed with `MZ_MASTER_KEY`, and the backup
holds them sealed. Each backup records a fingerprint (an HMAC) of the master key, never the key
itself.

The master key also signs each backup. A restore runs the SQL inside the file as the database
user, which in the shipped install can run programs on the database host. The job's key pair
cannot show who wrote a file, since anyone with the private key can open one and seal another. The
signature can: the server checks every part of the file before it reaches `pg_restore`.

- **Same key:** the server checks the signature, and the restore goes ahead.
- **Different key, no key set, or a format 2 file** (made before backups were signed): the server
  cannot check the file. The web UI refuses it (`not_verifiable`), and no acknowledgement there
  accepts it. Restore it on the host with `minzo-server restore --accept-master-key-mismatch`,
  and only a file you know came from your server. After a restore under another key, every sealed
  value fails to open. You can either set the old `MZ_MASTER_KEY` back and restart, or enter every
  credential, secret and file again.

After upgrading to a server that signs backups, run a backup job once, so the newest backup is one
the web UI can restore.

Keep `MZ_MASTER_KEY` with your `.env` backup. It is not in the database backup.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| A run fails with `pg_dump: exec: "pg_dump": executable file not found` | The server runs from an image without `postgresql-client`. Rebuild from the current Dockerfile. |
| `pg_dump: error: aborting because of server version mismatch` | The database is newer than the image's `pg_dump` (17). Rebuild the image with a newer client. |
| **Test** says `AccessDenied` or `NoSuchBucket` | The artifact credentials cannot write to that bucket, or it does not exist. Create it, and grant the actions listed in [2. Add a destination](#2-add-a-destination). |
| `this backup is encrypted for key X; the private key given is Y` | The key file belongs to another job, or the job's public key changed after this backup. Use the private key whose fingerprint is X; the job's history shows the current one. |
| `the backup file is cut short or was changed` | The object is incomplete, was changed, or was not written by this server (its signature does not match). Restore an older backup. |
| `this backup carries no signature this server can check` | A format 2 backup, or `MZ_MASTER_KEY` is not set. Restore it with `minzo-server restore --accept-master-key-mismatch` if you know it came from your server, or take a new backup. |
| `not a Minzo backup file` | The file does not start with this format's magic, so it is not a backup this server wrote. |
| `the backup has schema version N ..., newer than this server's` | The backup is from a newer Minzo Dev. Upgrade the image, then restore. |
| `the database already has N tables` | Add `--force` to `restore`. It replaces them all. |
| The UI shows the maintenance banner for a long time | Read the server log. A large database takes as long as `pg_dump` plus `psql` take. A failed restore logs `restore failed; the database is unchanged` and restarts. |
| The server did not come back after a live restore | It exited on purpose. Check that the container has a restart policy, or start it again. |
