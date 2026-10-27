// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
)

// events counts the trigger events of kind of run id.
func (f *fixture) events(id int64, kind string) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM trigger_events WHERE run_id = $1 AND kind = $2", id, kind).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// TestReopenedRunFinishesOnce covers TD-129 and the trigger guard of ADR 0026: a run that a rerun
// reopened (attempt above 1) queues no second run_finished event when it completes again, so a
// pipeline trigger on it does not start a second downstream run; it still releases the batch it
// held back, through run_waiting.
func TestReopenedRunFinishesOnce(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	head := f.host.Repo(t, "team/app").Commit("main", "app", map[string]string{"pipeline.yml": minimal,
		"plain.yml": "resources:\n  pipelines:\n    - pipeline: build\n      source: app\n      trigger: true\n" + minimal})
	app := f.pipelineAt("app", "team/app.git", "pipeline.yml")
	plain := f.pipelineAt("plain", "team/app.git", "plain.yml")
	f.refresh(w, plain)

	var run store.Run
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
		if run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: app.ID, Reason: "IndividualCI", SourceBranch: "refs/heads/main",
			SourceSHA: head}); err != nil {
			return err
		}
		if err = store.StartRun(ctx, tx, run.ID); err != nil {
			return err
		}
		if err = store.FinishRun(ctx, tx, run.ID, "Succeeded"); err != nil {
			return err
		}
		return Finished(ctx, tx, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	if n := len(f.runsOf(plain.ID)); n != 1 || f.events(run.ID, "run_finished") != 1 {
		t.Fatalf("first completion: %d downstream runs, %d run_finished events", n, f.events(run.ID, "run_finished"))
	}

	// A rerun reopens the run (what store.RerunStage writes), then it completes again.
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET status = 'running', result = NULL, finished_at = NULL, attempt = 2,
		first_finished_at = finished_at WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		if err := store.FinishRun(ctx, tx, run.ID, "Succeeded"); err != nil {
			return err
		}
		return Finished(ctx, tx, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	if n := len(f.runsOf(plain.ID)); n != 1 {
		t.Fatalf("%d downstream runs after the rerun, want 1", n)
	}
	if a, b := f.events(run.ID, "run_finished"), f.events(run.ID, "run_waiting"); a != 1 || b != 1 {
		t.Fatalf("%d run_finished and %d run_waiting events after the rerun, want 1 and 1", a, b)
	}
}

// TestAutoCancelAndReopenedRuns covers the auto-cancel guard of ADR 0026: a completed pull request
// run is never canceled by a newer run, a reopened one, which is running again, is canceled like any
// running run.
func TestAutoCancelAndReopenedRuns(t *testing.T) {
	f := newFixture(t)
	app := f.pipelineAt("app", "team/app.git", "pipeline.yml")
	mk := func(result string, reopen bool) int64 {
		t.Helper()
		var id int64
		if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
			r, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: app.ID, Reason: "PullRequest", SourceBranch: "refs/pull/7/head",
				PullRequest: map[string]any{"number": 7}, AutoCancel: true})
			if err != nil || result == "" {
				id = r.ID
				return err
			}
			if err = store.StartRun(ctx, tx, r.ID); err == nil {
				err = store.FinishRun(ctx, tx, r.ID, result)
			}
			if err == nil && reopen {
				_, err = tx.Exec(ctx, `UPDATE runs SET status = 'running', result = NULL, finished_at = NULL, attempt = 2,
					first_finished_at = finished_at WHERE id = $1`, r.ID)
			}
			id = r.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	done, reopened, running := mk("Succeeded", false), mk("Failed", true), mk("", false)
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error { return cancelPullRuns(ctx, tx, app.ID, 7, 0) }); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]bool{done: false, reopened: true, running: true} {
		r, err := store.RunByID(ctx, f.pool, id)
		if err != nil || (r.CancelRequestedAt != nil) != want {
			t.Errorf("run %d: cancel requested %v, want %v (%v)", id, r.CancelRequestedAt, want, err)
		}
	}
}
