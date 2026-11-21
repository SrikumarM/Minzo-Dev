# ADR 0050: Local backup destinations

> Status: Accepted 2026-11-10.

ADR 0047 sends database backups to S3 buckets only. Some installs have no second bucket, or they
want a first copy on disk that another tool (rsync, rclone, a host backup agent) ships off the
host. They asked for a **Local** type next to **S3 bucket** in the destination form.

## Decision

- A backup destination has a `type`: `s3` (the default, every destination so far) or `local`.
  Migration 0032 adds `type` and `path`. The S3 columns keep their `''` default and are empty for a
  local destination, and one check per type replaces the bucket length check of 0029.
- A local destination is a folder, `path`, under one base folder set by `MZ_BACKUP_DIR` (default
  `/var/lib/minzo/backups`). `path` is relative: 1 to 200 letters, digits, `.`, `_`, `-` and `/`, with
  no `.` or `..` segment. The API checks it on save.
- Every file operation opens `MZ_BACKUP_DIR` as an `os.Root`. The root refuses a path or symlink
  that leads out of the base, at the moment of the open, so a symlink planted after the save
  cannot redirect a write. Folders are made `0700` and files `0600`. The server runs as uid 65532.
- A local destination implements the same four calls as the S3 store (`Upload`, `Get`, `Put`,
  `Delete`), behind one small `Target` interface. Backup, keep-the-newest pruning, history, Test,
  the safety backup and Restore in the running server therefore take the same code path for both
  types. An upload writes `<key>.tmp`, syncs it, renames it to the key and syncs the folder. A file
  that is gone is not an error on delete, so pruning goes on after someone deletes a file by hand.
- `minzo-server restore` reads a local backup with `--file <path>`. No `local://` URL is added.
- The image creates `/var/lib/minzo/backups` owned by 65532, mode `0700`. Both compose files mount a
  named volume `backups` there.
- The base folder is opened on use, not at start. An install with S3 destinations only needs no
  folder. A missing folder fails the backup or the Test with an error that names `MZ_BACKUP_DIR`.

## Options considered

- **An absolute path per destination.** The UI could then point the server at any folder the
  server user can write. Refused: one operator-set base folder keeps the reach of the
  `backups.manage` permission inside one volume.
- **`filepath.EvalSymlinks` plus a prefix check.** This is open to a race between the check and the
  write. `os.Root` closes that race and is in the standard library.
- **Nullable S3 columns.** Refused in favour of the `''` defaults the table already uses for
  `prefix`, `region` and `endpoint`. A per-type check states which columns a row uses.
- **A `local://` URL for the CLI.** `--file` already reads any file, and the volume is mounted in
  `docker compose run`.

## Consequences

- A local backup sits on the same host as the database. It does not protect against losing that
  host or its disk. The UI, the configuration reference and the operator guide say this, and they
  tell the operator to copy the folder off the host.
- The folder belongs to the replica that leads. With several replicas, another replica cannot
  test, list or restore those backups (TD-284). Use an S3 destination there.
- Tech debt: TD-284.
