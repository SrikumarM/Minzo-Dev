// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/cronrunner"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/version"
	"minzo.dev/minzo/migrations"
)

// Service runs backups and restores of the database at DatabaseURL. One serves every replica's API;
// only the leader's Run takes queued backups.
type Service struct {
	Pool        *pgxpool.Pool
	DatabaseURL string
	MasterKey   string
	// S3 is the artifact store's settings: Endpoint and Region are a destination's defaults, and
	// Bucket is refused as a destination.
	S3 objects.S3Options
	// Dir is MZ_BACKUP_DIR, the folder local destinations are folders in.
	Dir string
	Log *slog.Logger
	// Tick is the time between passes [15 s].
	Tick time.Duration

	maint atomic.Bool
	wake  chan struct{}
	last  time.Time // the last cron minute queued in this term
}

func (s *Service) wakeCh() chan struct{} {
	if s.wake == nil {
		s.wake = make(chan struct{}, 1)
	}
	return s.wake
}

// Init readies s; call it before Run, Wake or any request.
func (s *Service) Init() *Service {
	s.wakeCh()
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.Tick == 0 {
		s.Tick = 15 * time.Second
	}
	return s
}

// Wake makes this replica's Run look for queued backups now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Maintenance reports whether a restore is running on this replica.
// shortcut: the flag is per replica, other replicas keep serving during a restore, share it through the database when replicas are common (TD-272)
func (s *Service) Maintenance() bool { return s.maint.Load() }

// Target returns the store of destination d: its folder under Dir, or its bucket with the artifact
// store's credentials.
func (s *Service) Target(ctx context.Context, d store.BackupDestination) (Target, error) {
	if d.Type == "local" {
		return Local{Base: s.Dir, Sub: d.Path}, nil
	}
	o := objects.S3Options{Endpoint: or(d.Endpoint, s.S3.Endpoint), Region: or(d.Region, s.S3.Region), Bucket: d.Bucket}
	return objects.NewS3(ctx, o)
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Probe writes and deletes a small object in d, to show the server can reach it.
func (s *Service) Probe(ctx context.Context, d store.BackupDestination) error {
	b, err := s.Target(ctx, d)
	if err != nil {
		return err
	}
	key := path.Join(d.Prefix, ".minzo-probe")
	if err := b.Put(ctx, key, []byte("minzo backup destination probe\n")); err != nil {
		return err
	}
	return b.Delete(ctx, key)
}

// Run queues the jobs' cron minutes and runs queued backups, every tick or Wake, until ctx ends. It
// runs on the leader only; a new term starts a new Run.
func (s *Service) Run(ctx context.Context) {
	s.last = time.Time{}
	t := time.NewTicker(s.Tick)
	defer t.Stop()
	for {
		if err := s.pass(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("backup pass", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

func (s *Service) pass(ctx context.Context) error {
	if err := s.schedule(ctx); err != nil {
		return err
	}
	release, ok, err := s.lock(ctx, false)
	if err != nil || !ok {
		return err
	}
	defer release()
	if err := store.FailInterruptedBackups(ctx, s.Pool); err != nil {
		return err
	}
	for ctx.Err() == nil && !s.maint.Load() {
		run, err := store.ClaimBackup(ctx, s.Pool)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		s.runOne(ctx, run)
	}
	return nil
}

// schedule queues a run for each enabled job's cron minute since the last pass, read in UTC from
// the database clock, as the pipeline schedules are; the first pass of a term queues only the
// current minute.
func (s *Service) schedule(ctx context.Context) error {
	now, err := store.Now(ctx, s.Pool)
	if err != nil {
		return err
	}
	to := now.UTC().Truncate(time.Minute)
	from := to
	if !s.last.IsZero() {
		from = s.last.Add(time.Minute)
	}
	jobs, err := store.ListBackupJobs(ctx, s.Pool)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		spec, err := cronrunner.Parse(j.Cron)
		if !j.Enabled || err != nil {
			continue
		}
		for m := from; !m.After(to); m = m.Add(time.Minute) {
			if !spec.Matches(m) {
				continue
			}
			if _, err := store.QueueBackup(ctx, s.Pool, j.ID, "schedule", &m, nil); err != nil && !errors.Is(err, store.ErrConflict) {
				return err
			}
		}
	}
	s.last = to
	return nil
}

// lock takes LockBackup on a connection of its own and returns its release; wait blocks until it is free.
func (s *Service) lock(ctx context.Context, wait bool) (func(), bool, error) {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	got := true
	if wait {
		_, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", store.LockBackup)
	} else {
		err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", store.LockBackup).Scan(&got)
	}
	if err != nil || !got {
		conn.Release()
		return nil, false, err
	}
	return func() {
		// Close rather than return the connection when the unlock fails: it would keep the lock.
		if _, err := conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", store.LockBackup); err != nil {
			_ = conn.Hijack().Close(context.WithoutCancel(ctx))
			return
		}
		conn.Release()
	}, true, nil
}

// runOne runs a claimed backup, records how it ended and then prunes the job's old backups.
func (s *Service) runOne(ctx context.Context, run store.BackupRun) (key string, size int64, err error) {
	var job store.BackupJob
	var b Target
	defer func() {
		msg := ""
		if err != nil {
			msg = err.Error()
			s.Log.Error("backup failed", "job", run.JobID, "run", run.ID, "err", err)
		}
		if ferr := store.FinishBackup(context.WithoutCancel(ctx), s.Pool, run.ID, key, size, msg); ferr != nil && err == nil {
			err = ferr
		}
		// An audit job keeps every file: each holds only the rows added since the one before.
		if err == nil && run.Trigger != "safety" && job.Kind != KindAudit {
			s.prune(ctx, job, b)
		}
	}()
	if job, err = store.GetBackupJob(ctx, s.Pool, run.JobID); err != nil {
		return "", 0, err
	}
	dest, err := store.GetBackupDestination(ctx, s.Pool, job.DestinationID)
	if err != nil {
		return "", 0, err
	}
	if b, err = s.Target(ctx, dest); err != nil {
		return "", 0, err
	}
	if job.Kind == KindAudit {
		return s.auditBackup(ctx, run, job, dest, b)
	}
	key = ObjectKey(dest.Prefix, job.Name, time.Now(), run.ID)
	h, err := s.header(ctx)
	if err != nil {
		return "", 0, err
	}
	if size, err = s.upload(ctx, job, b, key, h, s.dump); err != nil {
		return "", 0, err
	}
	s.Log.Info("backup stored", "job", job.Name, "type", dest.Type, "bucket", dest.Bucket, "path", dest.Path, "key", key, "bytes", size)
	return key, size, nil
}

// prune deletes the job's succeeded backups beyond its newest KeepLast, object first.
func (s *Service) prune(ctx context.Context, job store.BackupJob, b Target) {
	old, err := store.ExpiredBackups(ctx, s.Pool, job.ID, job.KeepLast)
	for _, r := range old {
		if err = b.Delete(ctx, *r.ObjectKey); err == nil {
			err = store.DeleteBackupRun(ctx, s.Pool, r.ID)
		}
		if err != nil {
			break
		}
	}
	if err != nil {
		s.Log.Error("prune backups", "job", job.Name, "err", err)
	}
}

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ObjectKey is <prefix>/<job>/<UTC time>-<run>.minzo-backup, the job name made safe for a key.
// Nothing reads a destination by this suffix: a backup is found through the key its history row
// records, so the suffix is a label for an operator listing a bucket, not an index.
func ObjectKey(prefix, job string, at time.Time, run int64) string {
	return objectKey(prefix, job, fmt.Sprintf("%s-%d.minzo-backup", at.UTC().Format("20060102T150405Z"), run))
}

func objectKey(prefix, job, file string) string {
	name := unsafeKey.ReplaceAllString(job, "-")
	if name == "." || name == ".." { // would leave the prefix
		name = "-"
	}
	return path.Join(strings.Trim(prefix, "/"), name, file)
}

// upload streams what write writes through Encrypt, under header h, to key in b. The upload
// completes only when write returned nil and the final chunk is written; any error aborts it.
func (s *Service) upload(ctx context.Context, job store.BackupJob, b Target, key string, h Header, write func(context.Context, io.Writer) error) (int64, error) {
	pub, err := ParsePublic(job.PublicKey)
	if err != nil {
		return 0, err
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		enc, err := Encrypt(pw, pub, h, s.MasterKey)
		if err == nil {
			err = write(ctx, enc)
		}
		if err == nil {
			err = enc.Close()
		}
		pw.CloseWithError(err) // nil: the reader sees EOF
		done <- err
	}()
	size, err := b.Upload(ctx, key, pr)
	pr.CloseWithError(errors.New("upload stopped")) // ends pg_dump if the upload failed first
	derr := <-done
	if err != nil { // the upload's error is the cause; pg_dump then only saw "upload stopped"
		return 0, err
	}
	return size, derr
}

func (s *Service) header(ctx context.Context) (Header, error) {
	v, name, err := store.SchemaVersion(ctx, s.Pool)
	return Header{ServerVersion: version.Version, SchemaVersion: v, SchemaName: name,
		MasterKeyFingerprint: MasterKeyFingerprint(s.MasterKey), CreatedAt: time.Now().UTC()}, err
}

// dump writes pg_dump --format=custom of the database to w.
func (s *Service) dump(ctx context.Context, w io.Writer) error {
	return pgTool(ctx, s.DatabaseURL, w, nil, "pg_dump", "--format=custom")
}

// pgTool runs a PostgreSQL client program against dbURL. The password goes in PGPASSWORD, so it is
// not in the process list.
func pgTool(ctx context.Context, dbURL string, stdout io.Writer, stdin io.Reader, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if dbURL != "" { // empty: a program that only converts, such as pg_restore --file=-
		dsn, pw, err := splitPassword(dbURL)
		if err != nil {
			return err
		}
		cmd.Args = append(cmd.Args, "--no-password", "--dbname="+dsn)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+pw)
	}
	cmd.Stdout, cmd.Stdin = stdout, stdin
	var stderr tail
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %v: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func splitPassword(dbURL string) (string, string, error) {
	u, err := url.Parse(dbURL)
	if err != nil || u.User == nil {
		return dbURL, "", err
	}
	pw, _ := u.User.Password()
	u.User = url.User(u.User.Username())
	return u.String(), pw, nil
}

// tail keeps the last 4 KiB written to it: a client program's error is at the end of its output.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(bytes.ToValidUTF8(t.b, nil)) }

// Migrations is the number of migrations this server has: a backup with a newer schema is refused.
func Migrations() int {
	names, _ := fs.Glob(migrations.FS, "*.sql")
	return len(names)
}
