// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

func TestEventQueue(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	repo := mustRepository(t, pool, c.ID, "platform/app")
	id, err := store.QueueEvent(ctx, pool, store.NewEvent{Kind: "ref", RepositoryID: repo.ID,
		Payload: map[string]string{"ref": "refs/heads/main"}})
	if err != nil {
		t.Fatal(err)
	}

	// Two overlapping claims: the second skips the row the first holds instead of waiting for it,
	// and finds it leased once the first commits.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	e, err := store.ClaimEvent(ctx, tx, time.Minute)
	if err != nil || e.ID != id || e.Kind != "ref" || e.RepositoryID != repo.ID || e.PipelineID != 0 || e.Attempts != 1 ||
		string(e.Payload) != `{"ref": "refs/heads/main"}` {
		t.Fatalf("claimed %+v, %v", e, err)
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := store.ClaimEvent(wait, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim while another holds the row: err = %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEvent(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claim during the lease: err = %v", err)
	}

	// The lease expires: the next claim gets it again and counts a second attempt.
	pool.Exec(ctx, "UPDATE trigger_events SET claimed_until = now() - interval '1 second'")
	e, err = store.ClaimEvent(ctx, pool, time.Minute)
	if err != nil || e.ID != id || e.Attempts != 2 {
		t.Fatalf("after the lease: %+v, %v", e, err)
	}
	if err := store.RenewEvent(ctx, pool, id, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := store.RetryEvent(ctx, pool, id, time.Hour, "fetch: host unreachable"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEvent(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("waiting for its retry: err = %v", err)
	}
	pool.Exec(ctx, "UPDATE trigger_events SET claimed_until = now() - interval '1 second'")
	if err := store.CompleteEvent(ctx, pool, id, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEvent(ctx, pool, time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("processed: err = %v", err)
	}

	// One schedule minute is queued once.
	for i, want := range []error{nil, store.ErrConflict} {
		if _, err := store.QueueEvent(ctx, pool, store.NewEvent{Kind: "schedule", DedupKey: "12/abc/2026-10-22T02:00"}); !errors.Is(err, want) {
			t.Fatalf("insert %d: err = %v, want %v", i, err, want)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trigger_events WHERE kind = 'schedule'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d schedule events, %v", n, err)
	}

	// A run held open by a manual stage releases a batched run behind it (KTD14).
	if _, err := store.QueueEvent(ctx, pool, store.NewEvent{Kind: "run_waiting"}); err != nil {
		t.Fatalf("run_waiting event: %v", err)
	}
}

func TestRecordDelivery(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	other := mustConnection(t, pool, "platform", "other", "github", "https://git.example", "webhook")
	for i, x := range []struct {
		conn int64
		want bool
	}{{c.ID, true}, {c.ID, false}, {other.ID, true}} {
		if fresh, err := store.RecordDelivery(ctx, pool, x.conn, "d-1"); err != nil || fresh != x.want {
			t.Fatalf("delivery %d: fresh %v, %v; want %v", i, fresh, err, x.want)
		}
	}
	// Seen more than 10 minutes ago: new again.
	pool.Exec(ctx, "UPDATE webhook_deliveries SET received_at = now() - interval '11 minutes'")
	if fresh, err := store.RecordDelivery(ctx, pool, c.ID, "d-1"); err != nil || !fresh {
		t.Fatalf("after 10 minutes: fresh %v, %v", fresh, err)
	}
}

// TestHousekeepingPrunesGit covers the M6 part of housekeeping: delivery ids older than 10
// minutes, and processed events older than 30 days, even when a run names the event.
func TestHousekeepingPrunesGit(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	for _, id := range []string{"old", "new"} {
		store.RecordDelivery(ctx, pool, p.ConnectionID, id)
	}
	pool.Exec(ctx, "UPDATE webhook_deliveries SET received_at = now() - interval '11 minutes' WHERE delivery_id = 'old'")
	events := map[string]int64{}
	for _, name := range []string{"old", "recent", "pending"} {
		id, err := store.QueueEvent(ctx, pool, store.NewEvent{Kind: "schedule", PipelineID: p.ID})
		if err != nil {
			t.Fatal(err)
		}
		events[name] = id
	}
	pool.Exec(ctx, "UPDATE trigger_events SET created_at = now() - interval '40 days'")
	pool.Exec(ctx, "UPDATE trigger_events SET processed_at = now() - interval '31 days' WHERE id = $1", events["old"])
	pool.Exec(ctx, "UPDATE trigger_events SET processed_at = now() - interval '29 days' WHERE id = $1", events["recent"])
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Schedule", SourceBranch: "refs/heads/main",
		TriggerEventID: events["old"]})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.DeleteExpired(ctx, pool, time.Hour); err != nil {
		t.Fatal(err)
	}
	var deliveries []string
	rows, _ := pool.Query(ctx, "SELECT delivery_id FROM webhook_deliveries")
	for rows.Next() {
		var id string
		rows.Scan(&id)
		deliveries = append(deliveries, id)
	}
	var left []int64
	rows, _ = pool.Query(ctx, "SELECT id FROM trigger_events ORDER BY id")
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		left = append(left, id)
	}
	got, _ := store.RunByID(ctx, pool, run.ID)
	if len(deliveries) != 1 || deliveries[0] != "new" || len(left) != 2 || left[0] != events["recent"] || left[1] != events["pending"] ||
		got.TriggerEventID != nil {
		t.Fatalf("deliveries %v, events %v of %v, run's event %v", deliveries, left, events, got.TriggerEventID)
	}
}
