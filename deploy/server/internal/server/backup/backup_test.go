// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/objects"
	"minzo.dev/minzo/internal/server/objects/objectstest"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func TestObjectKey(t *testing.T) {
	at := time.Date(2026, 11, 5, 3, 4, 5, 0, time.UTC)
	if got := ObjectKey("/db/", "nightly / main", at, 7); got != "db/nightly-main/20261105T030405Z-7.minzo-backup" {
		t.Fatal(got)
	}
	if got := ObjectKey("p", "..", at, 1); got != "p/-/20261105T030405Z-1.minzo-backup" {
		t.Fatal(got)
	}
	if got := ObjectKey("", "a", at, 1); got != "a/20261105T030405Z-1.minzo-backup" {
		t.Fatal(got)
	}
}

func TestCheck(t *testing.T) {
	h := Header{Format: format, SchemaVersion: Migrations(), MasterKeyFingerprint: MasterKeyFingerprint("k1")}
	if err := Check(h, "k1", false); err != nil {
		t.Fatal(err)
	}
	if err := Check(h, "k2", false); !errors.Is(err, ErrMasterKey) {
		t.Fatal(err)
	}
	if err := Check(h, "k2", true); err != nil {
		t.Fatal(err)
	}
	// minzo-server restore passes MZ_MASTER_KEY as typed, in base64; the server holds it decoded.
	raw := string(bytes.Repeat([]byte{7}, 32))
	h.MasterKeyFingerprint = MasterKeyFingerprint(raw)
	if err := Check(h, base64.StdEncoding.EncodeToString([]byte(raw)), false); err != nil {
		t.Fatalf("the base64 form of the master key: %v", err)
	}
	h.SchemaVersion++
	if err := Check(h, "k1", true); err == nil || !strings.Contains(err.Error(), "newer than this server") {
		t.Fatal(err)
	}
}

// TestBackupAndRestore takes a real backup of a migrated database to the test store and restores it
// over a changed copy. It needs pg_dump, pg_restore and psql, which the golang image lacks:
//
//	scripts/dev.sh sh -c 'apt-get update -qq && apt-get install -y -qq postgresql-client >/dev/null && go test ./internal/server/backup/'
func TestBackupAndRestore(t *testing.T) {
	for _, tool := range []string{"pg_dump", "pg_restore", "psql"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed; install postgresql-client to run this test", tool)
		}
	}
	ctx := context.Background()
	bucket := objectstest.S3(t)
	url := storetest.Database(t, true)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	priv, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dest, err := store.SaveBackupDestination(ctx, pool, store.BackupDestination{Name: "d", Bucket: bucket.Name()})
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.SaveBackupJob(ctx, pool, store.BackupJob{Name: "nightly", DestinationID: dest, Cron: "0 3 * * *", KeepLast: 1, Enabled: true, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	s := (&Service{Pool: pool, DatabaseURL: url, MasterKey: "mk", S3: objects.S3Options{Endpoint: os.Getenv("MZ_TEST_S3_ENDPOINT"), Region: "us-east-1"}}).Init()

	backupOnce := func() store.BackupRun {
		if _, err := store.QueueBackup(ctx, pool, job, "manual", nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.pass(ctx); err != nil {
			t.Fatal(err)
		}
		runs, err := store.ListBackupRuns(ctx, pool, job, 10)
		if err != nil || runs[0].Status != "succeeded" {
			t.Fatalf("runs %+v %v", runs, err)
		}
		return runs[0]
	}
	first := backupOnce()
	if _, err := pool.Exec(ctx, "UPDATE backup_jobs SET name = 'changed' WHERE id = $1", job); err != nil {
		t.Fatal(err)
	}
	second := backupOnce()
	// keep last 1: the first backup's object and row are gone
	if _, err := bucket.Size(ctx, *first.ObjectKey); err == nil {
		t.Error("the pruned backup's object is still there")
	}
	if runs, _ := store.ListBackupRuns(ctx, pool, job, 10); len(runs) != 1 {
		t.Errorf("history %+v", runs)
	}

	// a table a newer migration would add must go too
	if _, err := pool.Exec(ctx, "UPDATE backup_jobs SET name = 'after' WHERE id = $1", job); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "CREATE TABLE later_table (id int)"); err != nil {
		t.Fatal(err)
	}
	key, err := ParsePrivate(priv)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.Prepare(ctx, LiveRestore{Run: second, Key: key})
	if err != nil || h.SchemaVersion != Migrations() {
		t.Fatalf("prepare: %+v %v", h, err)
	}
	obj, err := bucket.Get(ctx, *second.ObjectKey)
	if err != nil {
		t.Fatal(err)
	}
	hd, plain, err := Decrypt(obj, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(hd, "mk", false); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, url, plain); err != nil {
		t.Fatal(err)
	}
	obj.Close()
	pool.Reset() // the restore dropped what the pool's statements were prepared against
	check, err := Migrate(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var name string
	var later bool
	if err := check.QueryRow(ctx, "SELECT name, to_regclass('later_table') IS NOT NULL FROM backup_jobs WHERE id = $1", job).Scan(&name, &later); err != nil {
		t.Fatal(err)
	}
	if name != "changed" || later {
		t.Fatalf("restored name %q, later table kept %v", name, later)
	}

	// a failing restore leaves the database as it was
	if err := Restore(ctx, url, strings.NewReader("not an archive")); err == nil {
		t.Fatal("garbage restored")
	}
	if err := check.QueryRow(ctx, "SELECT name FROM backup_jobs WHERE id = $1", job).Scan(&name); err != nil || name != "changed" {
		t.Fatalf("after a failed restore: %q %v", name, err)
	}
}

// TestPrepareChecksTheFile: a live restore refuses, before anything changes, a file in the
// destination that this server did not write, though it opens with the job's key, and one this
// server cannot check, which only minzo-server restore takes.
func TestPrepareChecksTheFile(t *testing.T) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, storetest.Database(t, true))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	priv, pub := keys(t)
	dest, err := store.SaveBackupDestination(ctx, pool, store.BackupDestination{Name: "d", Type: "local", Path: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.SaveBackupJob(ctx, pool, store.BackupJob{Name: "nightly", DestinationID: dest, Cron: "0 3 * * *", KeepLast: 1, Enabled: true, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	s := (&Service{Pool: pool, MasterKey: testMasterKey, Dir: t.TempDir()}).Init()
	b, err := s.Target(ctx, store.BackupDestination{Type: "local", Path: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ParsePrivate(priv)
	prepare := func(name string, file []byte) error {
		t.Helper()
		run, err := store.StartBackup(ctx, pool, job, "manual")
		if err == nil {
			err = b.Put(ctx, "nightly/"+name, file)
		}
		if err == nil {
			err = store.FinishBackup(ctx, pool, run.ID, "nightly/"+name, int64(len(file)), "")
		}
		if err == nil {
			run, err = store.GetBackupRun(ctx, pool, run.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Prepare(ctx, LiveRestore{Run: run, Key: key})
		return err
	}
	genuine := seal(t, pub, []byte("dump"))
	if err := prepare("genuine", genuine); err != nil {
		t.Fatal(err)
	}
	raw, sealed, fk := fileKey(t, priv, genuine)
	forged := append(prefix(raw, sealed), sealChunk(t, raw, fk, []byte("COPY (SELECT 1) TO PROGRAM 'id';\n"), make([]byte, tagSize))...)
	if err := prepare("forged", forged); !errors.Is(err, errChanged) {
		t.Errorf("a file sealed again with the job's key: %v", err)
	}
	if err := prepare("old", seal2(t, pub, []byte("dump"))); err != ErrUnsigned {
		t.Errorf("a format 2 file: %v", err)
	}
}

// TestLocalBackup takes backups to a local destination, prunes the older one and reads the newer
// one back for a restore. It needs pg_dump, like TestBackupAndRestore.
func TestLocalBackup(t *testing.T) {
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("pg_dump is not installed; install postgresql-client to run this test")
	}
	ctx := context.Background()
	url := storetest.Database(t, true)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	priv, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dest, err := store.SaveBackupDestination(ctx, pool, store.BackupDestination{Name: "d", Type: "local", Path: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.SaveBackupJob(ctx, pool, store.BackupJob{Name: "nightly", DestinationID: dest, Cron: "0 3 * * *", KeepLast: 1, Enabled: true, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := (&Service{Pool: pool, DatabaseURL: url, MasterKey: "mk", Dir: dir}).Init()
	var runs []store.BackupRun
	for range 2 {
		if _, err := store.QueueBackup(ctx, pool, job, "manual", nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.pass(ctx); err != nil {
			t.Fatal(err)
		}
		if runs, err = store.ListBackupRuns(ctx, pool, job, 10); err != nil || runs[0].Status != "succeeded" {
			t.Fatalf("runs %+v %v", runs, err)
		}
	}
	if len(runs) != 1 {
		t.Fatalf("history %+v", runs)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "prod", "nightly", "*"))
	if len(files) != 1 || filepath.Base(files[0]) != path.Base(*runs[0].ObjectKey) {
		t.Fatalf("files %v, newest %s", files, *runs[0].ObjectKey)
	}
	key, err := ParsePrivate(priv)
	if err != nil {
		t.Fatal(err)
	}
	if h, err := s.Prepare(ctx, LiveRestore{Run: runs[0], Key: key}); err != nil || h.SchemaVersion != Migrations() {
		t.Fatalf("prepare: %+v %v", h, err)
	}
	// The signed file restores through pg_restore and psql, as a live restore runs it.
	if _, err := exec.LookPath("psql"); err == nil {
		f, err := os.Open(files[0])
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h, plain, err := Decrypt(f, key)
		if err == nil {
			err = Check(h, "mk", false)
		}
		if err == nil {
			err = Restore(ctx, url, plain)
		}
		if err != nil {
			t.Fatalf("restore: %v", err)
		}
	}
	if err := s.Probe(ctx, store.BackupDestination{Type: "local", Path: "probe"}); err != nil {
		t.Fatal(err)
	}
}
