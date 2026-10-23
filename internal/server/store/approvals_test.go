// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

func TestApprovals(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	prod := mustEnvironment(t, pool, "platform", "production")
	run, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run.ID, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	st, _ := store.StagesOfRun(ctx, pool, run.ID)
	a := store.NewApproval{RunID: run.ID, StageID: st[0].ID, Kind: "environment", EnvironmentID: prod.ID,
		Config: map[string]any{"approverRoles": []string{"release_manager"}}, ExpiresAt: time.Now().Add(time.Hour)}
	id, err := store.CreateApproval(ctx, pool, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateApproval(ctx, pool, a); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second live approval of the stage: err = %v", err)
	}
	var job int64
	pool.QueryRow(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind) VALUES ($1, $2, 'Confirm', 1, 1, 'server')
		RETURNING id`, run.ID, st[0].ID).Scan(&job)
	m := store.NewApproval{RunID: run.ID, StageID: st[0].ID, Kind: "manual", JobID: job, Step: 0, Config: map[string]any{}, ExpiresAt: a.ExpiresAt}
	if _, err := store.CreateApproval(ctx, pool, m); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateApproval(ctx, pool, m); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second approval of the step: err = %v", err)
	}

	lee, ong := mustUser(t, pool, "rm.lee"), mustUser(t, pool, "rm.ong")
	decide := func(user int64, decision string) error {
		return store.InTx(ctx, pool, func(tx pgx.Tx) error {
			return store.DecideApproval(ctx, tx, id, user, decision, "c", 2)
		})
	}
	if err := decide(lee.ID, "approve"); err != nil {
		t.Fatal(err)
	}
	if err := decide(lee.ID, "reject"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second decision: err = %v", err)
	}
	if got, _ := store.ApprovalByID(ctx, pool, id); got.Status != "pending" || got.Approvals != 1 || got.Environment != "production" || got.Due {
		t.Fatalf("one of two approves: %+v", got)
	}
	if err := decide(ong.ID, "approve"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.ApprovalByID(ctx, pool, id); got.Status != "approved" {
		t.Fatalf("two of two approves: %+v", got)
	}
	if ds, err := store.ApprovalDecisions(ctx, pool, id); err != nil || len(ds) != 2 || ds[0].User != "rm.lee" || ds[1].Decision != "approve" {
		t.Fatalf("decisions %+v, %v", ds, err)
	}

	if list, err := store.ListApprovals(ctx, pool, store.ApprovalFilter{Status: "pending"}, 0, 10); err != nil || len(list) != 1 || list[0].Kind != "manual" || list[0].Job != "Confirm" {
		t.Fatalf("pending %+v, %v", list, err)
	}
	payments := store.Visibility{Global: "none", Projects: map[string]string{"payments": "all", "platform": "none"}}
	if list, _ := store.ListApprovals(ctx, pool, store.ApprovalFilter{Visible: payments}, 0, 10); len(list) != 0 {
		t.Fatalf("other project %+v", list)
	}
	platform := store.Visibility{Global: "none", Projects: map[string]string{"platform": "own"}}
	if list, _ := store.ListApprovals(ctx, pool, store.ApprovalFilter{Visible: platform}, 0, 1); len(list) != 1 || list[0].ID == id {
		t.Fatalf("newest first %+v", list)
	}
	if list, _ := store.ListApprovals(ctx, pool, store.ApprovalFilter{RunID: run.ID, Oldest: true}, id, 10); len(list) != 1 || list[0].ID == id {
		t.Fatalf("oldest first after the cursor %+v", list)
	}
	if list, _ := store.ListApprovals(ctx, pool, store.ApprovalFilter{RunID: run.ID + 1}, 0, 10); len(list) != 0 {
		t.Fatalf("another run %+v", list)
	}
}

func TestDecidedBy(t *testing.T) {
	pool := storetest.New(t)
	pl := runPipeline(t, pool)
	prod := mustEnvironment(t, pool, "platform", "production")
	run, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	store.CreateStages(ctx, pool, run.ID, []string{"Deploy", "Again"})
	st, _ := store.StagesOfRun(ctx, pool, run.ID)
	var ids []int64
	for _, s := range st {
		id, err := store.CreateApproval(ctx, pool, store.NewApproval{RunID: run.ID, StageID: s.ID, Kind: "environment",
			EnvironmentID: prod.ID, Config: map[string]any{}, ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	lee, ong := mustUser(t, pool, "rm.lee"), mustUser(t, pool, "rm.ong")
	store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.DecideApproval(ctx, tx, ids[0], lee.ID, "approve", "", 2) })
	store.InTx(ctx, pool, func(tx pgx.Tx) error { return store.DecideApproval(ctx, tx, ids[1], ong.ID, "approve", "", 2) })
	if got, err := store.DecidedBy(ctx, pool, lee.ID, ids); err != nil || len(got) != 1 || !got[ids[0]] {
		t.Fatalf("decided by rm.lee %v, %v", got, err)
	}
	if got, _ := store.ApprovalByID(ctx, pool, ids[0]); got.RequesterID != nil || got.Canceling {
		t.Fatalf("requester and cancel %+v", got)
	}
	store.RequestRunCancel(ctx, pool, run.ID, &lee.ID)
	if got, _ := store.ApprovalByID(ctx, pool, ids[0]); !got.Canceling {
		t.Fatalf("cancel not seen %+v", got)
	}
}
