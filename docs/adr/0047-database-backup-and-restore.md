# ADR 0047: Encrypted database backups to S3 destinations, restored from a CLI or the UI

> Status: Accepted 2026-11-05.

An operator could back up the server only with their own `pg_dump` cron on the database host.
Nothing was encrypted unless they added it, nothing was kept in a known place, and a restore was
a manual procedure that nobody had tested.

**Decision.** The server backs up its own database. Two new screens sit under Administration and
use three new Global permissions: `backups.view`, `backups.manage` and `backups.restore`. Only
Admin holds them by default, because Admin holds every catalogue permission.

- **Backup destinations** are S3 buckets set up in the UI (`backup_destinations`, migration
  `0029`). Each has a name, a bucket, an optional key prefix, and an optional region and endpoint
  override. They use the same credentials as the artifact store: the SDK chain the server already
  reads (`AWS_*`), with `MZ_S3_ENDPOINT` and `MZ_S3_REGION` as defaults. No credential is stored
  in the database or shown. A bucket equal to `MZ_S3_BUCKET` is refused, so that a backup never
  shares a lifecycle with artifacts. **Test** writes a small probe object and deletes it again.
- **Backup jobs** (`backup_jobs`) bind to one destination. Each has a five-field cron, a "keep last
  N" count, an enabled flag and a recipient public key. **Run now** queues a run. The history
  (`backup_runs`) records started, duration, size, object key, status and error.

**Running a backup.** A cron match and **Run now** both insert a `queued` row. The cron match is
deduplicated by `(job_id, scheduled_for)`. A leader-term loop claims the queued rows while it holds
the one-key advisory lock `LockBackup` (5) on a dedicated connection, so only one backup runs in
the cluster at a time. The data path is a stream: `pg_dump --format=custom` of `MZ_DATABASE_URL`,
then the encryptor, then an S3 multipart upload in 8 MiB parts. The dump is never written to
disk. The password goes to `pg_dump` in `PGPASSWORD`, not in its arguments. The upload completes
only after `pg_dump` has exited 0 and the final chunk is written. Any error aborts the multipart
upload, so a truncated dump is never stored. After a success, the oldest successful backups of the
job beyond N are deleted. The runtime image gets `postgresql-client`: Debian trixie ships 17, and
its `pg_dump` dumps PostgreSQL 16. A run left `running` by a stopped server is marked failed the
next time the lock is taken. Every create, update, delete, run and restore writes an audit row.

**Schedules are UTC.** The brief asked for the server time zone. The scheduler's cron parser
(`cronrunner.Spec.Matches`) evaluates in UTC only, and reusing it was the other requirement. Jobs
are therefore evaluated in UTC, and the UI says so next to the cron field.

**Encryption.** Each job stores an X25519 recipient public key. The server never sees the private
key, except during a restore, when it is held only in memory. Only the Go standard library is used.

- A random 32-byte file key is sealed with `crypto/hpke` (DHKEM X25519, HKDF-SHA256, AES-256-GCM).
  The cleartext header is the HPKE `info`.
- The dump is encrypted with AES-256-GCM in 64 KiB chunks. The nonce is an 11-byte counter plus a
  final-chunk flag, and the header's SHA-256 is the additional data. Reordering, dropping or
  truncating a chunk, or editing the header, therefore fails the decryption.
- The header records the format version, the recipient key fingerprint, the server version, the
  schema version (the last applied migration), and an HMAC fingerprint of `MZ_MASTER_KEY`. It
  never records the key itself.
- `minzo-server backup keygen --out <file>` writes a new private key with mode 0600 and prints
  the public key.
- The file is **format 2**, and every cryptographic input belongs to the format rather than to the
  server, so a reader that knows the format knows these and no others:

  | Where | Value | Role |
  |---|---|---|
  | `crypt.go` magic | `MINZO-BACKUP\n` | the file's first bytes; the reader matches them whole |
  | `Header.Format` | `2` | the version in the cleartext header |
  | HPKE `info` | `minzo backup v2\n` | prepended to the header JSON when the file key is sealed; the wrong `info` and the file key does not unseal at all |
  | public key text | `minzo-backup-public:` | the text form of the X25519 public key a job stores |
  | private key text | `minzo-backup-private:` | the text form of the private key an operator keeps offline |
  | master key HMAC label | `minzo backup master key fingerprint` | the fixed label behind `MasterKeyFingerprint`, whose output each header carries and a restore recomputes |
  | object key suffix | `.minzo-backup` | the stored object's name |
  | destination probe | `.minzo-probe` | the write-then-delete reachability test on a destination |

  Only this format is read. The magic sits outside the HPKE `info` and outside the chunks'
  additional data, so nothing else binds it to the header: `ReadHeader` refuses a file whose magic
  and `Format` disagree, and refuses any unknown `Format`, rather than reading it as whichever
  would open. That mismatch is a lever for an attacker, not a legacy case.

**Restore from the command line, into a fresh container.**
`minzo-server restore --destination-url s3://bucket/key --key private.key` (or `--file` for a
local copy) runs before `serve`. It refuses a database that already has tables unless `--force` is
given. It then restores and migrates up to the current schema.

**Restore in a running server.** **Restore** on a history row needs `backups.restore`, the database
name typed as confirmation, and the private key file.

1. The server checks the key against the header first. It refuses a backup whose schema version is
   newer than the server. A master key fingerprint that differs from the running server's needs an
   explicit acknowledgement, because stored secrets would not decrypt.
2. The server answers 202 and enters maintenance mode. Every HTTP request answers 503 with code
   `maintenance`, and the UI shows a banner until a call succeeds again.
3. The server stops its background loops and takes a safety backup of the current database to the
   job's destination.
4. It restores. A failure rolls the transaction back, the current data stays, and maintenance mode
   ends.
5. On success it migrates, writes the `backup.restore` audit row and the safety backup's history row
   into the restored database, and exits. The compose file's `restart: unless-stopped` starts it
   again.

**How restore runs.** The brief asked for `pg_restore --clean --if-exists --single-transaction`. It
was changed. `--clean` drops only the objects in the archive. A table that a later migration added
would stay with its current rows, and the migration that creates it would then fail on the
restored `schema_migrations`. Instead, `pg_restore --no-owner --no-acl -f -` turns the archive into
SQL. `psql -v ON_ERROR_STOP=1` runs `BEGIN`, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`,
that SQL, and `COMMIT`. `COMMIT` is sent only after `pg_restore` has exited 0, so a broken archive
ends psql's input inside the transaction and the server rolls it back. (`--single-transaction`
commits at end of input, even when `pg_restore` failed halfway.) The restore is as atomic as the
brief's command, and every table is replaced. `pg_restore` 17 writes `SET transaction_timeout`,
which PostgreSQL 16 does not know; that line is dropped from the stream. Both restore paths use
the same function, and an integration test restores a real backup into PostgreSQL 16.

**What a backup is not.** Artifacts and caches in object storage are not in the backup. A restored
run can point at an artifact that retention has since deleted. Sessions, the audit log and the
backup history are those of the backup. Users who signed in after the backup must sign in again.

**Alternatives.**
- Plain-text `pg_dump` per job with server-held symmetric keys. Rejected: anyone who takes the
  server would also take the backups.
- `age` or OpenPGP. Rejected: they add a dependency, and the standard library covers the format.
- Destinations with their own credentials. Rejected: they need a second secret store and its
  rotation story. The artifact store's credentials already reach the account.
- Restoring by the operator only (CLI). Kept as the fresh-container path. The live path exists
  because an operator who has only the UI needs it.

**Not done.**
- Maintenance mode is per replica (TD-272).
- One backup is at most 10 000 parts of 8 MiB, about 80 GB (TD-273).
- Failed history rows are never pruned (TD-274).
- A job's deleted history leaves its objects in the bucket (TD-275).
- A job's history lists its newest 100 runs, with no paging (TD-276).
