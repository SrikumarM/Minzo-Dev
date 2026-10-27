// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lockStage creates a running run of pipeline with one stage Deploy, which waits for the lock of
// env when env is not 0, and returns the run and stage ids.
func lockStage(t *testing.T, pool *pgxpool.Pool, pipeline, env int64) (run, stage int64) {
	t.Helper()
	r, err := createRun(t, pool, store.NewRun{PipelineID: pipeline, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, r.ID, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	st, err := store.StagesOfRun(ctx, pool, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if env != 0 {
		st[0].Status, st[0].WaitingReason, st[0].WaitingEnvironmentID = "waiting", "lock", &env
		if err := store.SetStage(ctx, pool, st[0]); err != nil {
			t.Fatal(err)
		}
	}
	pool.Exec(ctx, "UPDATE runs SET status = 'running' WHERE id = $1", r.ID)
	return r.ID, st[0].ID
}

// TestLocks covers KTD5 and KTD6: one holder per environment, waiters served oldest first, the
// runLatest cancel, and the release of what a stage or a run holds.
func TestLocks(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool)
	api := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "api", RepositoryID: app.RepositoryID})
	prod := mustEnvironment(t, pool, "platform", "production").ID
	available := func(run, stage int64) bool {
		t.Helper()
		ok, err := store.LockAvailable(ctx, pool, prod, run, stage)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	holder, holderStage := lockStage(t, pool, app.ID, 0)
	if !available(holder, holderStage) {
		t.Fatal("a free lock is not available")
	}
	if err := store.TakeLocks(ctx, pool, []int64{prod}, holder, holderStage); err != nil {
		t.Fatal(err)
	}
	var pe *pgconn.PgError
	if err := store.TakeLocks(ctx, pool, []int64{prod}, holder, holderStage); !errors.As(err, &pe) || pe.Code != "23505" {
		t.Fatalf("second holder: err = %v, want a unique violation", err)
	}

	// Runs 41 and 42 of app and one of api wait; the older waiter goes first.
	older, olderStage := lockStage(t, pool, app.ID, prod)
	newer, newerStage := lockStage(t, pool, app.ID, prod)
	other, otherStage := lockStage(t, pool, api.ID, prod)
	if available(older, olderStage) {
		t.Fatal("a held lock is available")
	}
	if err := store.Release(ctx, pool, holder, holderStage); err != nil {
		t.Fatal(err)
	}
	if !available(older, olderStage) || available(newer, newerStage) {
		t.Fatal("the freed lock does not go to the older waiter first")
	}

	// runLatest: a new waiter of app cancels the older app waiters only, with no actor and no audit.
	latest, latestStage := lockStage(t, pool, app.ID, prod)
	if err := store.TakeLocks(ctx, pool, []int64{prod}, older, olderStage); err != nil {
		t.Fatal(err)
	}
	if err := store.CancelLockWaiters(ctx, pool, app.ID, prod, latest); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]bool{holder: false, older: false, newer: true, other: false, latest: false} {
		r, _ := store.RunByID(ctx, pool, id)
		if (r.CancelRequestedAt != nil) != want || r.CanceledByUserID != nil {
			t.Errorf("run %d: cancel requested %v by %v, want %v", id, r.CancelRequestedAt, r.CanceledByUserID, want)
		}
	}
	var audits int
	pool.QueryRow(ctx, "SELECT count(*) FROM audit_log").Scan(&audits)
	if audits != 0 {
		t.Fatalf("%d audit rows after a runLatest cancel", audits)
	}

	// Finishing the holder's run frees its lock for the oldest waiter whose run was not canceled.
	if err := store.FinishRun(ctx, pool, older, "Succeeded"); err != nil {
		t.Fatal(err)
	}
	if !available(other, otherStage) || available(latest, latestStage) {
		t.Fatal("the freed lock does not go to the oldest waiter that was not canceled")
	}
}

// TestApprovalExpiry covers KTD4 and KTD6: the gate's read of a stage's approval, one expiry
// statement with its audit row, and a finished run's pending approvals canceled.
func TestApprovalExpiry(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	prod := mustEnvironment(t, pool, "platform", "production")
	run, stage := lockStage(t, pool, pl.ID, 0)
	if _, err := store.StageApproval(ctx, pool, stage, prod.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no approval yet: err = %v", err)
	}
	newApproval := func(run, stage int64) int64 {
		t.Helper()
		id, err := store.CreateApproval(ctx, pool, store.NewApproval{RunID: run, StageID: stage, Kind: "environment",
			EnvironmentID: prod.ID, Config: map[string]any{}, ExpiresAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := newApproval(run, stage)
	if a, err := store.StageApproval(ctx, pool, stage, prod.ID); err != nil || a.ID != id || a.Status != "pending" {
		t.Fatalf("approval %+v, %v", a, err)
	}
	for range 2 { // a second expiry writes nothing
		if err := store.ExpireApproval(ctx, pool, id); err != nil {
			t.Fatal(err)
		}
	}
	if a, _ := store.ApprovalByID(ctx, pool, id); a.Status != "expired" {
		t.Fatalf("expired approval %+v", a)
	}
	var n int
	var data map[string]any
	pool.QueryRow(ctx, `SELECT count(*), min(data::text)::jsonb FROM audit_log WHERE action = 'approval.expire'
		AND actor_user_id IS NULL AND target_type = 'approval' AND target_id = $1`, strconv.FormatInt(id, 10)).Scan(&n, &data)
	if n != 1 || data["environment"] != "production" || data["stage"] != "Deploy" || data["runId"] != float64(run) {
		t.Fatalf("%d expiry audit rows, data %v", n, data)
	}

	// A run's end cancels its pending approval, which the gate then no longer reads.
	other, otherStage := lockStage(t, pool, pl.ID, 0)
	pending := newApproval(other, otherStage)
	if err := store.FinishRun(ctx, pool, other, "Canceled"); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.ApprovalByID(ctx, pool, pending); a.Status != "canceled" {
		t.Fatalf("approval of a finished run %+v", a)
	}
	if _, err := store.StageApproval(ctx, pool, otherStage, prod.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a canceled approval is read: err = %v", err)
	}
}
