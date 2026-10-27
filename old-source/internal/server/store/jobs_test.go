// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// runWithJob creates a run of a new pipeline with one stage that holds one job instance of kind.
func runWithJob(t *testing.T, pool *pgxpool.Pool, kind string) (store.Run, store.RunJob) {
	t.Helper()
	run, err := createRun(t, pool, store.NewRun{PipelineID: runPipeline(t, pool).ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run.ID, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	stages, err := store.StagesOfRun(ctx, pool, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateJobs(ctx, pool, run.ID, []store.NewJob{{StageID: stages[0].ID, Name: "web", Position: 1, Total: 1,
		Kind: kind}}); err != nil {
		t.Fatal(err)
	}
	jobs, err := store.JobsOfRun(ctx, pool, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return run, jobs[0]
}

func ptr[T any](v T) *T { return &v }

func TestJobs(t *testing.T) {
	pool := storetest.New(t)
	run, err := createRun(t, pool, store.NewRun{PipelineID: runPipeline(t, pool).ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run.ID, []string{"Build", "Deploy"}); err != nil {
		t.Fatal(err)
	}
	stages, _ := store.StagesOfRun(ctx, pool, run.ID)
	build, deploy := stages[0].ID, stages[1].ID
	if err := store.CreateJobs(ctx, pool, run.ID, []store.NewJob{
		{StageID: build, Name: "Test", Instance: "linux", Position: 1, Total: 2, Kind: "job"},
		{StageID: build, Name: "Test", Instance: "windows", Position: 2, Total: 2, Kind: "job"},
		{StageID: deploy, Name: "Web", Position: 1, Total: 1, Kind: "deployment", Environment: "production"},
	}); err != nil {
		t.Fatal(err)
	}
	// A deployment instance records its environment; a plain job's stays NULL.
	var envs []*string
	rows, _ := pool.Query(ctx, "SELECT environment FROM run_jobs WHERE run_id = $1 ORDER BY id", run.ID)
	if envs, err = pgx.CollectRows(rows, pgx.RowTo[*string]); err != nil || len(envs) != 3 || envs[0] != nil ||
		envs[1] != nil || envs[2] == nil || *envs[2] != "production" {
		t.Fatalf("environments %v, %v", envs, err)
	}
	// A repeated create of one instance is a conflict.
	again := []store.NewJob{{StageID: build, Name: "Test", Instance: "linux", Position: 1, Total: 2, Kind: "job"}}
	if err := store.CreateJobs(ctx, pool, run.ID, again); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second create of one instance: err = %v", err)
	}

	jobs, err := store.JobsOfRun(ctx, pool, run.ID)
	if err != nil || len(jobs) != 3 {
		t.Fatalf("jobs %+v, %v", jobs, err)
	}
	if j := jobs[1]; j.StageID != build || j.Name != "Test" || j.Instance != "windows" || j.Position != 2 || j.Total != 2 ||
		j.Kind != "job" || j.Status != "pending" || j.Result != nil || len(j.Issues) != 0 || j.Targets != nil ||
		string(j.ServerState) != "{}" || j.HaltedBatch != 0 || j.StartedAt != nil {
		t.Fatalf("created %+v", j)
	}

	now, _ := store.Now(ctx, pool)
	j := jobs[2]
	j.Status, j.Result, j.DeadlineAt, j.StartedAt, j.FinishedAt = "completed", ptr(protocol.Failed), &now, &now, &now
	j.Issues = []protocol.Issue{{Type: "error", Message: "batch 2 failed"}}
	j.Targets, j.BatchSize, j.HaltedBatch = []byte(`[{"name": "web-01"}]`), 3, 2
	j.ServerState = []byte(`{"until": "x"}`)
	if err := store.SetJob(ctx, pool, j); err != nil {
		t.Fatal(err)
	}
	jobs, _ = store.JobsOfRun(ctx, pool, run.ID)
	if got := jobs[2]; got.Status != "completed" || *got.Result != protocol.Failed || !got.DeadlineAt.Equal(now) ||
		got.Issues[0].Message != "batch 2 failed" || string(got.Targets) != `[{"name": "web-01"}]` || got.BatchSize != 3 ||
		got.HaltedBatch != 2 || string(got.ServerState) != `{"until": "x"}` || !got.FinishedAt.Equal(now) {
		t.Fatalf("after SetJob %+v", got)
	}
	if err := store.SetJob(ctx, pool, store.RunJob{ID: 999, Status: "pending"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing instance: err = %v", err)
	}
}
