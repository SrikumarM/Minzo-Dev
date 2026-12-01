// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func putAgentFile(t *testing.T, db *pgxpool.Pool, f store.AgentVersionFile) error {
	t.Helper()
	return store.InTx(ctx, db, func(tx pgx.Tx) error { return store.InsertAgentVersionFile(ctx, tx, f, 0) })
}

func linuxBinary(version string) store.AgentVersionFile {
	return store.AgentVersionFile{Version: version, Name: "minzo-client-linux-amd64", OS: "linux", Arch: "amd64",
		Kind: "binary", ObjectKey: "agent-versions/" + version + "/k/minzo-client-linux-amd64", Size: 7, SHA256: "ab"}
}

// TestAgentVersionFilesAreImmutable covers the 409 path: a file is written once, because
// replacing an object an agent is halfway through downloading breaks its checksum (ADR 0058).
func TestAgentVersionFilesAreImmutable(t *testing.T) {
	db := storetest.New(t)
	if err := putAgentFile(t, db, linuxBinary("1.4.0")); err != nil {
		t.Fatal(err)
	}
	second := linuxBinary("1.4.0")
	second.ObjectKey += "-again" // a fresh object: only the row refuses
	if err := putAgentFile(t, db, second); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a second upload of the same file = %v, want ErrConflict", err)
	}
	// The same name in another version is a different file and is accepted.
	if err := putAgentFile(t, db, linuxBinary("1.5.0")); err != nil {
		t.Fatal(err)
	}
	// One self-update binary per version and platform.
	other := linuxBinary("1.5.0")
	other.Name, other.ObjectKey = "minzo-client-linux-amd64-renamed", "agent-versions/1.5.0/k/other"
	if err := putAgentFile(t, db, other); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a second linux/amd64 binary in one version = %v, want ErrConflict", err)
	}
	files, err := store.AgentFilesNamed(ctx, db, "minzo-client-linux-amd64")
	if err != nil || len(files) != 2 {
		t.Fatalf("AgentFilesNamed = %d files, %v; want 2", len(files), err)
	}
}

// TestDeleteAgentVersionRefusesWhileInUse covers the delete rules: an agent reporting the version
// or asked for it blocks the delete with its counts, and a delete that goes through queues the
// objects in the same transaction.
func TestDeleteAgentVersionRefusesWhileInUse(t *testing.T) {
	db := storetest.New(t)
	mustPool(t, db, "linux")
	tok := mustRegToken(t, db, store.RegToken{Name: "fleet", AllowedPools: []string{"linux"}})
	r, _ := mustRegister(t, db, tok, "a1", "linux")
	if err := putAgentFile(t, db, linuxBinary("1.4.0")); err != nil {
		t.Fatal(err)
	}
	if err := putAgentFile(t, db, linuxBinary("1.5.0")); err != nil {
		t.Fatal(err)
	}
	del := func(version string) (store.AgentVersionInUse, error) {
		var use store.AgentVersionInUse
		err := store.InTx(ctx, db, func(tx pgx.Tx) error {
			var err error
			use, err = store.DeleteAgentVersion(ctx, tx, version)
			return err
		})
		return use, err
	}
	if _, err := del("9.9.9"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleting a version nothing uploaded = %v, want ErrNotFound", err)
	}

	// An agent reporting the version blocks it.
	db.Exec(ctx, "UPDATE agents SET version = '1.4.0' WHERE id = $1", r.AgentID)
	if use, err := del("1.4.0"); !errors.Is(err, store.ErrConflict) || use.Running != 1 || use.Requested != 0 {
		t.Fatalf("delete while running = %+v, %v; want ErrConflict with 1 running", use, err)
	}
	// So does one that has it requested but has not installed it yet.
	db.Exec(ctx, "UPDATE agents SET version = '1.3.0', update_requested_version = '1.4.0' WHERE id = $1", r.AgentID)
	if use, err := del("1.4.0"); !errors.Is(err, store.ErrConflict) || use.Running != 0 || use.Requested != 1 {
		t.Fatalf("delete while requested = %+v, %v; want ErrConflict with 1 requested", use, err)
	}

	// A version nothing uses goes, and its objects are queued in the same transaction.
	if _, err := del("1.5.0"); err != nil {
		t.Fatal(err)
	}
	var rows, queued int
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM agent_version_files WHERE version = '1.5.0'),
		(SELECT count(*) FROM object_deletions WHERE object_key = $1 AND due_at <= now())`,
		linuxBinary("1.5.0").ObjectKey).Scan(&rows, &queued)
	if rows != 0 || queued != 1 {
		t.Fatalf("after the delete: %d file rows, %d queued objects; want 0 and 1", rows, queued)
	}
	// Deleting the newest is deliberately allowed: an upload nobody can delete would be worse
	// than a version list missing its top row, since "current" is derived, not stored.
	if _, err := store.AgentFilesNamed(ctx, db, "minzo-client-linux-amd64"); err != nil {
		t.Fatal(err)
	}
}

// TestHeartbeatRecordsTheFailedVersion covers update_failed_version: the heartbeat clears
// update_requested_version on a failure, so this column is what shows a bad upload on its row.
func TestHeartbeatRecordsTheFailedVersion(t *testing.T) {
	db := storetest.New(t)
	mustPool(t, db, "linux")
	tok := mustRegToken(t, db, store.RegToken{Name: "fleet", AllowedPools: []string{"linux"}})
	r, _ := mustRegister(t, db, tok, "a1", "linux")
	var hash []byte
	db.QueryRow(ctx, "SELECT secret_hash FROM agents WHERE id = $1", r.AgentID).Scan(&hash)
	beat := func(b store.Beat) {
		t.Helper()
		b.AgentID, b.SecretHash, b.Status = r.AgentID, hash, protocol.StatusIdle
		if err := store.InTx(ctx, db, func(tx pgx.Tx) error {
			_, err := store.Heartbeat(ctx, tx, b)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	failed := func() string {
		var v *string
		db.QueryRow(ctx, "SELECT update_failed_version FROM agents WHERE id = $1", r.AgentID).Scan(&v)
		if v == nil {
			return ""
		}
		return *v
	}
	if err := store.RequestAgentUpdate(ctx, db, r.AgentID, "1.4.0"); err != nil {
		t.Fatal(err)
	}
	beat(store.Beat{Version: "1.3.0", UpdateVersion: "1.4.0", UpdateStatus: "failed", UpdateError: "did not start"})
	if failed() != "1.4.0" {
		t.Fatalf("after a failed update the failed version is %q, want 1.4.0", failed())
	}
	// A later update that works clears it, so the version row stops showing an old failure.
	if err := store.RequestAgentUpdate(ctx, db, r.AgentID, "1.5.0"); err != nil {
		t.Fatal(err)
	}
	beat(store.Beat{Version: "1.5.0"})
	if failed() != "" {
		t.Fatalf("after a successful update the failed version is %q, want it cleared", failed())
	}
}

func windowsBinary(version string) store.AgentVersionFile {
	return store.AgentVersionFile{Version: version, Name: "minzo-client-windows-amd64.exe", OS: "windows", Arch: "amd64",
		Kind: "binary", ObjectKey: "agent-versions/" + version + "/k/minzo-client-windows-amd64.exe", Size: 9, SHA256: "cd"}
}

// TestDeleteAgentVersionFilePerPlatform covers deleting one platform's file of a version while the
// other platform's file stays: the in-use check is scoped to the file's own os/arch, and the version
// row goes only once its last file does.
func TestDeleteAgentVersionFilePerPlatform(t *testing.T) {
	db := storetest.New(t)
	mustPool(t, db, "linux")
	tok := mustRegToken(t, db, store.RegToken{Name: "fleet", AllowedPools: []string{"linux"}})
	r, _ := mustRegister(t, db, tok, "a1", "linux")
	if err := putAgentFile(t, db, linuxBinary("1.0.0")); err != nil {
		t.Fatal(err)
	}
	if err := putAgentFile(t, db, windowsBinary("1.0.0")); err != nil {
		t.Fatal(err)
	}
	del := func(version, name string) (store.AgentVersionInUse, error) {
		var use store.AgentVersionInUse
		err := store.InTx(ctx, db, func(tx pgx.Tx) error {
			var err error
			use, err = store.DeleteAgentVersionFile(ctx, tx, version, name)
			return err
		})
		return use, err
	}

	// A windows agent runs 1.0.0.
	db.Exec(ctx, "UPDATE agents SET version = '1.0.0', os = 'windows', arch = 'amd64' WHERE id = $1", r.AgentID)

	// The linux file of 1.0.0 is not held back by a windows agent of the same version.
	if _, err := del("1.0.0", "minzo-client-linux-amd64"); err != nil {
		t.Fatalf("deleting the linux file while only a windows agent runs the version = %v, want nil", err)
	}
	// The windows file is blocked while that agent runs it.
	if use, err := del("1.0.0", "minzo-client-windows-amd64.exe"); !errors.Is(err, store.ErrConflict) || use.Running != 1 {
		t.Fatalf("deleting the in-use windows file = %+v, %v; want ErrConflict with 1 running", use, err)
	}
	// The version row survives while the windows file remains.
	var vrows int
	db.QueryRow(ctx, "SELECT count(*) FROM agent_versions WHERE version = '1.0.0'").Scan(&vrows)
	if vrows != 1 {
		t.Fatalf("version rows = %d while a file remains, want 1", vrows)
	}

	// Once the agent is off it, the last file and the now-empty version row both go.
	db.Exec(ctx, "UPDATE agents SET version = '', update_requested_version = '' WHERE id = $1", r.AgentID)
	if _, err := del("1.0.0", "minzo-client-windows-amd64.exe"); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(ctx, "SELECT count(*) FROM agent_versions WHERE version = '1.0.0'").Scan(&vrows)
	if vrows != 0 {
		t.Fatalf("version rows = %d after the last file went, want 0", vrows)
	}
	// A file (or version) that is not there is ErrNotFound.
	if _, err := del("1.0.0", "minzo-client-linux-amd64"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleting from a gone version = %v, want ErrNotFound", err)
	}
}
