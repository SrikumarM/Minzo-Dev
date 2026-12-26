// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/migrations"
)

// ErrMasterKey refuses a backup made under another MZ_MASTER_KEY until the caller acknowledges it.
var ErrMasterKey = errors.New("this backup was made with a different MZ_MASTER_KEY: connection credentials, secrets and secure files in it will not decrypt with this server's key")

// ErrUnsigned refuses, until the caller acknowledges it, a backup whose chunks carry no tag this
// server can check: one written before format 3, or checked without MZ_MASTER_KEY. A restore runs
// the file's SQL as the database role, so a file nobody can show this server wrote is not run by
// default. It is also an ErrMasterKey: the acknowledgement that accepts one accepts the other.
var ErrUnsigned error = unsignedErr{}

type unsignedErr struct{}

func (unsignedErr) Error() string {
	return "this backup carries no signature this server can check: it was written before backups were signed, " +
		"or MZ_MASTER_KEY is not set, so its SQL would run unchecked"
}

func (unsignedErr) Is(target error) bool { return target == ErrMasterKey }

// Check refuses a backup this server cannot restore: one with a newer schema, or, unless
// acknowledged, one made under another master key or one it cannot check (ErrUnsigned). When the
// master key matches, it makes the reader Decrypt returned with h check every chunk's tag before
// the chunk is read, acknowledged or not; otherwise an acknowledged file is read unchecked.
func Check(h Header, masterKey string, acknowledged bool) error {
	if h.Kind == KindAudit {
		return errors.New("this is an audit log backup: it cannot be restored, only viewed with Load on the Audit log")
	}
	if n := Migrations(); h.SchemaVersion > n {
		return fmt.Errorf("the backup has schema version %d (%s), newer than this server's %d; restore it with minzo-server %s or newer",
			h.SchemaVersion, h.SchemaName, n, h.ServerVersion)
	}
	// The server holds the key decoded (config.LoadServe); minzo-server restore passes MZ_MASTER_KEY
	// as typed, in base64. 32 raw bytes are never 44 base64 characters, so the two do not mix up.
	if b, err := base64.StdEncoding.DecodeString(masterKey); err == nil && len(b) == 32 && len(masterKey) == 44 {
		masterKey = string(b)
	}
	sameKey := masterKey != "" && h.MasterKeyFingerprint == MasterKeyFingerprint(masterKey)
	switch {
	case sameKey && h.Format == format:
		h.arm(signKey(masterKey))
	case !acknowledged && masterKey != "" && !sameKey:
		return ErrMasterKey
	case !acknowledged:
		return ErrUnsigned
	default:
		h.readUnchecked()
	}
	return nil
}

// resetSchema runs first in the restore's transaction: every table is replaced, including one a
// newer migration added that the archive does not have.
const resetSchema = "SET client_min_messages = warning;\nDROP SCHEMA public CASCADE;\nCREATE SCHEMA public;\n"

// Restore replaces the database at dbURL with the pg_dump archive read from archive, in one
// transaction: pg_restore turns the archive into SQL, which psql runs after resetSchema with
// ON_ERROR_STOP inside one transaction, so a failure leaves the database as it was.
func Restore(ctx context.Context, dbURL string, archive io.Reader) error {
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := pgTool(ctx, "", pw, archive, "pg_restore", "--no-owner", "--no-acl", "--file=-")
		pw.CloseWithError(err)
		done <- err
	}()
	// COMMIT is sent only after pg_restore's EOF: when it fails, psql's input ends inside the
	// transaction and the server rolls it back.
	script := io.MultiReader(strings.NewReader("BEGIN;\n"+resetSchema), withoutTimeoutSet(pr), strings.NewReader("COMMIT;\n"))
	err := pgTool(ctx, dbURL, nil, script, "psql", "--set=ON_ERROR_STOP=1", "--quiet", "--no-psqlrc", "--output=/dev/null")
	pr.CloseWithError(errors.New("psql stopped"))
	rerr := <-done
	if err != nil { // psql's error says why pg_restore could not write on
		return err
	}
	return rerr
}

// withoutTimeoutSet drops the "SET transaction_timeout = 0;" that pg_restore 17 writes near the top
// of its script: PostgreSQL 16 does not know the setting, and 0 is its default where it does.
func withoutTimeoutSet(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	var head bytes.Buffer
	for i := 0; i < 200; i++ { // the SETs come before any data
		line, err := br.ReadBytes('\n')
		if string(bytes.TrimSpace(line)) != "SET transaction_timeout = 0;" {
			head.Write(line)
		}
		if err != nil {
			return io.MultiReader(&head, errReader{err})
		}
	}
	return io.MultiReader(&head, br)
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// Migrate applies this server's migrations to the restored database on a pool of its own: the
// server's pool has statements prepared against the tables the restore dropped.
func Migrate(ctx context.Context, dbURL string) (*pgxpool.Pool, error) {
	pool, err := store.Open(ctx, dbURL, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if _, err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// LiveRestore is a restore asked for in the running server. It has no acknowledgement: a file this
// server cannot check, made under another master key or before backups were signed, is restored
// with minzo-server restore on the host, so a browser session alone never runs SQL nobody checked.
type LiveRestore struct {
	Run store.BackupRun
	Key *ecdh.PrivateKey
	By  string // the username, for the audit row
	// Stop stops the server's background loops before the restore; Restart exits the server after it.
	Stop, Restart func()
}

// Prepare checks a live restore before anything changes: the backup's object decrypts with the key,
// its schema is not newer, its master key matches and its first chunk carries this server's tag.
func (s *Service) Prepare(ctx context.Context, r LiveRestore) (Header, error) {
	b, err := s.runBucket(ctx, r.Run)
	if err != nil {
		return Header{}, err
	}
	obj, err := b.Get(ctx, *r.Run.ObjectKey)
	if err != nil {
		return Header{}, err
	}
	defer obj.Close()
	h, plain, err := Decrypt(obj, r.Key)
	if err != nil {
		return h, err
	}
	if err := Check(h, s.MasterKey, false); err != nil {
		return h, err
	}
	if _, err := plain.Read(make([]byte, 1)); err != nil {
		return h, fmt.Errorf("the backup does not decrypt: %w", err)
	}
	return h, nil
}

func (s *Service) runBucket(ctx context.Context, run store.BackupRun) (Target, error) {
	job, err := store.GetBackupJob(ctx, s.Pool, run.JobID)
	if err != nil {
		return nil, err
	}
	dest, err := store.GetBackupDestination(ctx, s.Pool, job.DestinationID)
	if err != nil {
		return nil, err
	}
	return s.Target(ctx, dest)
}

// Start enters maintenance mode and restores in the background; Prepare has passed. It stops the
// loops, takes a safety backup to the job's destination, restores, migrates, records the restore
// and the safety backup in the restored database and restarts the server. A failure before the
// restore commits leaves the data as it was; the server restarts either way, since its loops stopped.
func (s *Service) Start(r LiveRestore) {
	s.maint.Store(true)
	go func() {
		ctx := context.Background()
		err := s.live(ctx, r)
		if err != nil {
			s.Log.Error("restore failed; the database is unchanged", "run", r.Run.ID, "err", err)
			_ = store.Audit(ctx, s.Pool, store.Event{Action: "backup.restore_failed", TargetType: "backup_run",
				TargetID: fmt.Sprint(r.Run.ID), Data: map[string]any{"by": r.By, "error": err.Error()}})
		}
		r.Restart()
	}()
}

func (s *Service) live(ctx context.Context, r LiveRestore) error {
	r.Stop()
	release, _, err := s.lock(ctx, true)
	if err != nil {
		return err
	}
	defer release()
	safety, err := store.StartBackup(ctx, s.Pool, r.Run.JobID, "safety")
	if err != nil {
		return err
	}
	key, size, err := s.runOne(ctx, safety)
	if err != nil {
		return fmt.Errorf("safety backup: %w", err)
	}
	s.Log.Info("safety backup stored; restoring", "key", key)
	b, err := s.runBucket(ctx, r.Run)
	if err != nil {
		return err
	}
	obj, err := b.Get(ctx, *r.Run.ObjectKey)
	if err != nil {
		return err
	}
	defer obj.Close()
	// The object is read again, so it is checked again: it may have been replaced since Prepare.
	h, plain, err := Decrypt(obj, r.Key)
	if err != nil {
		return err
	}
	if err := Check(h, s.MasterKey, false); err != nil {
		return err
	}
	if err := Restore(ctx, s.DatabaseURL, plain); err != nil {
		return err
	}
	pool, err := Migrate(ctx, s.DatabaseURL)
	if err != nil {
		return fmt.Errorf("the backup was restored, but migrating it failed: %w", err)
	}
	defer pool.Close()
	if err := store.RecordSafetyBackup(ctx, pool, safety.JobID, *safety.StartedAt, key, size); err != nil {
		s.Log.Error("record the safety backup", "err", err)
	}
	if err := store.Audit(ctx, pool, store.Event{Action: "backup.restore", TargetType: "backup_run", TargetID: fmt.Sprint(r.Run.ID),
		Data: map[string]any{"by": r.By, "objectKey": *r.Run.ObjectKey, "safetyObjectKey": key}}); err != nil {
		s.Log.Error("audit the restore", "err", err)
	}
	s.Log.Info("restore done; restarting", "run", r.Run.ID, "safety", key)
	return nil
}
