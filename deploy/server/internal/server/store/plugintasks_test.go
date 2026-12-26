// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

const taskID = "7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11"

func putPluginTask(t *testing.T, db *pgxpool.Pool, name string, major, minor, patch int) {
	t.Helper()
	v := fmt.Sprintf("%d.%d.%d", major, minor, patch)
	p := store.PluginTask{ID: taskID, Name: name, Version: v, Major: major, Manifest: []byte("{}"),
		ObjectKey: "tasks/" + taskID + "/" + v + "-k.zip", SHA256: "0000000000000000000000000000000000000000000000000000000000000000", Size: 1}
	if err := store.InTx(ctx, db, func(tx pgx.Tx) error { return store.InsertPluginTask(ctx, tx, p, minor, patch) }); err != nil {
		t.Fatal(err)
	}
}

func deletePluginTasks(db *pgxpool.Pool, version string) (gone []store.PluginTask, use store.PluginTaskUse, err error) {
	err = store.InTx(ctx, db, func(tx pgx.Tx) error {
		gone, use, err = store.DeletePluginTasks(ctx, tx, taskID, version)
		return err
	})
	return gone, use, err
}

// TestDeletePluginTasks covers the delete of one version and of a whole task: the next version of
// the major runs after the first, the name is free after the second, an unfinished run that pins a
// version refuses the delete with its number, and the bundles are queued for the sweep.
func TestDeletePluginTasks(t *testing.T) {
	db := storetest.New(t)
	putPluginTask(t, db, "WebhookNotify", 1, 0, 0)
	putPluginTask(t, db, "WebhookNotify", 1, 2, 0)
	putPluginTask(t, db, "WebhookNotify", 2, 0, 0)

	vs, err := store.PluginTaskVersions(ctx, db)
	if err != nil || !slices.Equal(vs[taskID+"@1"], []string{"1.2.0", "1.0.0"}) || !slices.Equal(vs[taskID+"@2"], []string{"2.0.0"}) {
		t.Fatalf("versions %v, %v", vs, err)
	}

	// An unfinished run whose plan pins 1.2.0 holds it, and the whole task, but not 1.0.0.
	c := mustConnection(t, db, "web", "repos", "github", "https://git.example", "webhook")
	p := mustPipeline(t, db, store.NewPipeline{Project: "web", Name: "app", RepositoryID: mustRepository(t, db, c.ID, "web/app").ID})
	plan := map[string]any{"stages": []any{map[string]any{"jobs": []any{map[string]any{"steps": []any{
		map[string]any{"task": "WebhookNotify", "major": 1, "version": "1.2.0", "taskId": taskID}}}}}}}
	var run store.Run
	if err := store.InTx(ctx, db, func(tx pgx.Tx) (err error) {
		run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main", Plan: plan})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.2.0", ""} {
		if _, use, err := deletePluginTasks(db, v); !errors.Is(err, store.ErrConflict) || use.RunID != run.ID || use.Pipeline != "app" || use.Project != "web" || use.Version != "1.2.0" {
			t.Errorf("delete %q while run %d pins 1.2.0: %+v, %v", v, run.ID, use, err)
		}
	}
	if gone, _, err := deletePluginTasks(db, "1.0.0"); err != nil || len(gone) != 1 || gone[0].Version != "1.0.0" {
		t.Fatalf("delete 1.0.0: %v, %v", gone, err)
	}
	if _, _, err := deletePluginTasks(db, "1.0.0"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a second delete of 1.0.0: %v", err)
	}

	// Once the run has finished, a queued job of it that names the bundle still holds it.
	if _, err := db.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Canceled', finished_at = now() WHERE id = $1", run.ID); err != nil {
		t.Fatal(err)
	}
	pool := mustPool(t, db, "linux")
	if _, err := db.Exec(ctx, `INSERT INTO dispatches (pool_id, run_id, message) VALUES ($1, $2, $3)`, pool.ID, run.ID,
		map[string]any{"steps": []any{map[string]any{"task": map[string]any{"name": "WebhookNotify", "id": taskID, "version": "1.2.0"}}}}); err != nil {
		t.Fatal(err)
	}
	if _, use, err := deletePluginTasks(db, ""); !errors.Is(err, store.ErrConflict) || use.RunID != run.ID {
		t.Errorf("delete while a queued job names 1.2.0: %+v, %v", use, err)
	}
	if _, err := db.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Canceled', finished_at = now() WHERE run_id = $1", run.ID); err != nil {
		t.Fatal(err)
	}

	gone, _, err := deletePluginTasks(db, "")
	if err != nil || len(gone) != 2 || gone[0].Version != "1.2.0" || gone[1].Version != "2.0.0" {
		t.Fatalf("delete all: %v, %v", gone, err)
	}
	var names, queued int
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM plugin_task_names), (SELECT count(*) FROM object_deletions
		WHERE object_key LIKE 'tasks/%' AND due_at <= now())`).Scan(&names, &queued)
	if names != 0 || queued != 3 {
		t.Errorf("%d names left, %d bundles queued; want 0 and 3", names, queued)
	}
	if _, _, err := deletePluginTasks(db, ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete of a deleted task: %v", err)
	}
	// The name and the version can be imported again.
	putPluginTask(t, db, "WebhookNotify", 1, 2, 0)
}

// waitLock waits until a session of db's database waits on a lock.
func waitLock(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	for range 500 {
		var n int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no session waits on a lock")
}

// TestPluginTaskRaces covers a delete that overlaps a run creation or an import of the same task:
// whichever locks the name row first, the other waits and then sees what it did.
func TestPluginTaskRaces(t *testing.T) {
	db := storetest.New(t)
	putPluginTask(t, db, "WebhookNotify", 1, 0, 0)
	putPluginTask(t, db, "WebhookNotify", 1, 2, 0)
	c := mustConnection(t, db, "web", "repos", "github", "https://git.example", "webhook")
	p := mustPipeline(t, db, store.NewPipeline{Project: "web", Name: "app", RepositoryID: mustRepository(t, db, c.ID, "web/app").ID})
	pins := []store.PluginTaskPin{{ID: taskID, Name: "WebhookNotify", Version: "1.2.0"}}
	plan := map[string]any{"stages": []any{map[string]any{"jobs": []any{map[string]any{"steps": []any{
		map[string]any{"task": "WebhookNotify", "major": 1, "version": "1.2.0", "taskId": taskID}}}}}}}

	// A run creation first: the delete of the version it pins waits, then refuses with the run.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := store.LockPluginTasks(ctx, tx, pins); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main", Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		use store.PluginTaskUse
		err error
	}
	done := make(chan result)
	go func() { _, use, err := deletePluginTasks(db, "1.2.0"); done <- result{use, err} }()
	waitLock(t, db)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; !errors.Is(r.err, store.ErrConflict) || r.use.RunID != run.ID {
		t.Fatalf("delete during the creation of run %d: %+v, %v", run.ID, r.use, r.err)
	}
	if _, err := db.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Canceled', finished_at = now() WHERE id = $1", run.ID); err != nil {
		t.Fatal(err)
	}

	// A delete first: the run creation waits, then fails naming the version.
	tx, err = db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, _, err := store.DeletePluginTasks(ctx, tx, taskID, "1.2.0"); err != nil {
		t.Fatal(err)
	}
	locked := make(chan error)
	go func() {
		locked <- store.InTx(ctx, db, func(tx pgx.Tx) error { return store.LockPluginTasks(ctx, tx, pins) })
	}()
	waitLock(t, db)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-locked; !errors.Is(err, store.ErrPluginTaskGone) || !strings.Contains(err.Error(), "version 1.2.0 of task WebhookNotify") {
		t.Fatalf("creation during the delete: %v", err)
	}

	// A whole-task delete first: an import of another version waits, then makes the name anew.
	tx, err = db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, _, err := store.DeletePluginTasks(ctx, tx, taskID, ""); err != nil {
		t.Fatal(err)
	}
	imported := make(chan error)
	go func() {
		p := store.PluginTask{ID: taskID, Name: "WebhookNotify", Version: "2.0.0", Major: 2, Manifest: []byte("{}"),
			ObjectKey: "tasks/" + taskID + "/2.0.0-k.zip", SHA256: strings.Repeat("0", 64), Size: 1}
		imported <- store.InTx(ctx, db, func(tx pgx.Tx) error { return store.InsertPluginTask(ctx, tx, p, 0, 0) })
	}()
	waitLock(t, db)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-imported; err != nil {
		t.Fatalf("import during the delete: %v", err)
	}
	if vs, err := store.PluginTaskVersions(ctx, db); err != nil || !slices.Equal(vs[taskID+"@2"], []string{"2.0.0"}) || len(vs) != 1 {
		t.Fatalf("versions after the import: %v, %v", vs, err)
	}

	// The id under another name is still refused, and keeps its name.
	other := store.PluginTask{ID: taskID, Name: "OtherName", Version: "3.0.0", Major: 3, Manifest: []byte("{}"),
		ObjectKey: "tasks/" + taskID + "/3.0.0-k.zip", SHA256: strings.Repeat("0", 64), Size: 1}
	if err := store.InTx(ctx, db, func(tx pgx.Tx) error { return store.InsertPluginTask(ctx, tx, other, 0, 0) }); !errors.Is(err, store.ErrPluginName) {
		t.Errorf("import under another name: %v", err)
	}
	var name string
	if err := db.QueryRow(ctx, "SELECT name FROM plugin_task_names WHERE task_id = $1", taskID).Scan(&name); err != nil || name != "WebhookNotify" {
		t.Errorf("name %q, %v", name, err)
	}
}
