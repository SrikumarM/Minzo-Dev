// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestPipelineStatsOwnScope covers plan R18 inside the health row: the pipeline's newest runs are
// numbered under the visibility the runs are read with, so a caller who sees only their own runs is
// answered their own newest runs, their rate and their median, not a shorter strip with gaps where
// another user's runs were.
func TestPipelineStatsOwnScope(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool) // created by nobody, so a run is only its requester's
	mine := mustUser(t, pool, "own.user").ID
	other := mustUser(t, pool, "other.user").ID
	// Oldest first, so the ids rise with the runs; the other user's runs are the long ones and the
	// only failure, so a leak moves the rate, the median and the strip at once.
	for _, r := range []struct {
		user   int64
		result string
		secs   int
	}{
		{mine, "Succeeded", 10}, {other, "Failed", 900}, {mine, "Succeeded", 20},
		{other, "Succeeded", 1000}, {mine, "Succeeded", 30}, {other, "Succeeded", 1100},
	} {
		run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
			RequestedByUserID: r.user})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE runs SET status = 'completed', result = $2, started_at = now(),
			finished_at = now() + make_interval(secs => $3) WHERE id = $1`, run.ID, r.result, r.secs); err != nil {
			t.Fatal(err)
		}
	}
	all, own := store.Visibility{Global: "all"}, store.Visibility{Global: "own", User: mine}
	rows, err := store.PipelineStats(ctx, pool, "platform", all, own)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	got := rows[0]
	if len(got.Runs) != 3 || got.Passed != 3 || got.Judged != 3 {
		t.Errorf("an Own caller's row is %+v, want their three runs only", got)
	}
	if got.MedianSeconds == nil || *got.MedianSeconds != 20 {
		t.Errorf("median %v, want 20: the other user's runs took 900 s and more", got.MedianSeconds)
	}
	if got.LastRunAt.IsZero() {
		t.Error("lastRunAt is not set")
	}
	// The same fixture at All scope proves the other user's runs really are there.
	rows, err = store.PipelineStats(ctx, pool, "platform", all, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows[0].Runs) != 6 || rows[0].Judged != 6 || rows[0].Passed != 5 {
		t.Errorf("at All scope the row is %+v, want all six runs", rows[0])
	}
}

// failStage gives pipeline n new runs, each with one stage named stage holding jobs jobs that all
// failed, recording reason as their error issue ("": the jobs record none). A superseded attempt is
// one a rerun replaced, which no count may include.
func failStage(t *testing.T, pool *pgxpool.Pool, pipeline int64, stage string, n, jobs int, reason string, superseded bool) {
	t.Helper()
	for range n {
		run, err := createRun(t, pool, store.NewRun{PipelineID: pipeline, Reason: "Manual", SourceBranch: "refs/heads/main"})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CreateStages(ctx, pool, run.ID, []string{stage}); err != nil {
			t.Fatal(err)
		}
		st, err := store.StagesOfRun(ctx, pool, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		for i := range jobs {
			if _, err := pool.Exec(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind, status,
					result, issues, superseded_at)
				VALUES ($1, $2, $3, $4, $5, 'job', 'completed', 'Failed',
					CASE WHEN $6 = '' THEN '[]'::jsonb
						ELSE jsonb_build_array(jsonb_build_object('type', 'error', 'message', $6::text)) END,
					CASE WHEN $7 THEN now() END)`,
				run.ID, st[0].ID, fmt.Sprintf("Job%d", i), i, jobs, reason, superseded); err != nil {
				t.Fatal(err)
			}
		}
		if superseded {
			if _, err := pool.Exec(ctx, "UPDATE run_stages SET superseded_at = now() WHERE id = $1", st[0].ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestStageFailures covers the dashboard's "Where runs fail" rows in the store: the stages that
// failed most over the window, worst first and capped, counted once per failing run however many of
// a stage's jobs failed, with the commonest reason recorded for them. The visibility case is what
// matters most: a failure count must never carry a project the caller cannot read, because a count
// leaks run data without ever naming a run.
func TestStageFailures(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool) // platform/app
	// A project the one-project caller holds no role in, failing more often than any stage of
	// theirs, so a leak would take the top row rather than hide at the bottom.
	c := mustConnection(t, pool, "payments", "repos", "github", "https://git.example", "webhook")
	api := mustPipeline(t, pool, store.NewPipeline{Project: "payments", Name: "api",
		RepositoryID: mustRepository(t, pool, c.ID, "payments/api").ID})
	failStage(t, pool, api.ID, "Test", 9, 1, "the sandbox timed out", false)
	// Six stages of app, with distinct counts, so the order is the counts and never a tie-break and
	// the sixth falls outside the cap of five.
	failStage(t, pool, app.ID, "S1", 4, 1, "the payment step timed out", false)
	failStage(t, pool, app.ID, "S1", 2, 1, "a flake", false) // the minority reason
	failStage(t, pool, app.ID, "S1", 1, 3, "", false)        // one run, three failed jobs, one failure
	failStage(t, pool, app.ID, "S2", 5, 1, "", false)        // nothing records a reason
	for i, n := range []int{4, 3, 2, 1} {
		failStage(t, pool, app.ID, fmt.Sprintf("S%d", i+3), n, 1, "boom", false)
	}
	// A superseded attempt, failing more often than anything current, so counting it would both add
	// a row and take the top of the list.
	failStage(t, pool, app.ID, "Zombie", 9, 1, "a rerun replaced this", true)

	w := store.StatsWindow{Days: 7, TimeZone: "UTC"}
	st, err := store.RunStats(ctx, pool, w, store.Visibility{Global: "all"}, store.Visibility{Global: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Failures) != 5 || st.Failures[0].Pipeline != "api" || st.Failures[0].Failures != 9 {
		t.Fatalf("the fixture does not hold both projects' failures: %+v", st.Failures)
	}
	// The caller holds a role in platform alone, so payments contributes nothing.
	st, err = store.RunStats(ctx, pool, w, store.Visibility{Global: "none", Projects: map[string]string{"platform": "all"}}, store.Visibility{Global: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Failures) != 5 {
		t.Fatalf("%d failure rows, want 5: six stages failed and the cap is %d", len(st.Failures), store.StatsMaxFailures)
	}
	for i, want := range []struct {
		stage string
		n     int
	}{{"S1", 7}, {"S2", 5}, {"S3", 4}, {"S4", 3}, {"S5", 2}} {
		got := st.Failures[i]
		if got.Pipeline != "app" || got.PipelineID != app.ID || got.Stage != want.stage || got.Failures != want.n {
			t.Errorf("row %d is %+v, want %s failing %d times in app", i, got, want.stage, want.n)
		}
	}
	// The reason is the commonest of the stage's failures, and nil when none of them recorded one:
	// no reason recorded is not a reason that is empty.
	if r := st.Failures[0].Reason; r == nil || *r != "the payment step timed out" {
		t.Errorf("S1 reason %v, want the reason four of its seven failures gave", r)
	}
	if r := st.Failures[1].Reason; r != nil {
		t.Errorf("S2 reason %q, want nil: none of its failures recorded one", *r)
	}
	for _, f := range st.Failures {
		if f.Stage == "Zombie" || f.Pipeline == "api" {
			t.Errorf("a superseded attempt or an unreadable project is counted: %+v", f)
		}
	}
	// A row names a pipeline and its id, so pipelines.view narrows it on its own: a caller who may
	// read every run but only platform's pipelines must not learn that payments has an api
	// pipeline, nor its id, from the runs of it they are allowed to count.
	st, err = store.RunStats(ctx, pool, w, store.Visibility{Global: "all"},
		store.Visibility{Global: "none", Projects: map[string]string{"platform": "all"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range st.Failures {
		if f.Pipeline == "api" || f.PipelineID == api.ID {
			t.Errorf("a pipeline the caller may not view is named: %+v", f)
		}
	}
	if st.Current.Runs == 0 {
		t.Error("pipelines.view emptied the day sums, which name no pipeline and must not narrow")
	}
}

// TestStageFailureReasonFromDispatch covers where a real failure's text lives: what an agent
// reported reaches the job's dispatch and is never copied onto the job, so a reason read from the
// job's own issues alone would be null for the commonest failure there is.
func TestStageFailureReasonFromDispatch(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool)
	failStage(t, pool, app.ID, "Test", 1, 1, "", false) // the job records nothing, as one that ran does not
	var run, job int64
	if err := pool.QueryRow(ctx, "SELECT run_id, id FROM run_jobs ORDER BY id DESC LIMIT 1").Scan(&run, &job); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO dispatches (run_id, job_id, status, result, issues, hook)
		VALUES ($1, $2, 'finished', 'Failed', jsonb_build_array(jsonb_build_object('type', 'error',
			'code', 'AgentLost', 'message', 'the agent went offline before the job finished')), 'job')`,
		run, job); err != nil {
		t.Fatal(err)
	}
	st, err := store.RunStats(ctx, pool, store.StatsWindow{Days: 7, TimeZone: "UTC"}, store.Visibility{Global: "all"}, store.Visibility{Global: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Failures) != 1 {
		t.Fatalf("%d failure rows, want 1: %+v", len(st.Failures), st.Failures)
	}
	if r := st.Failures[0].Reason; r == nil || *r != "the agent went offline before the job finished" {
		t.Errorf("reason %v, want the error the agent reported on the job's dispatch", r)
	}
}

// TestRunStatsUnknownTimeZone covers the day boundary's one refusal: a zone PostgreSQL cannot cut a
// day on is named back to the caller instead of failing deep inside the aggregate.
func TestRunStatsUnknownTimeZone(t *testing.T) {
	pool := storetest.New(t)
	w := store.StatsWindow{Days: 7, TimeZone: "Mars/Olympus"}
	if _, err := store.RunStats(ctx, pool, w, store.Visibility{Global: "all"}, store.Visibility{Global: "all"}); err != store.ErrUnknownTimeZone {
		t.Errorf("RunStats in Mars/Olympus: %v, want ErrUnknownTimeZone", err)
	}
	w.TimeZone = "Asia/Kuala_Lumpur"
	st, err := store.RunStats(ctx, pool, w, store.Visibility{Global: "all"}, store.Visibility{Global: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Days) != 14 {
		t.Errorf("%d buckets, want 14", len(st.Days))
	}
	if st.Failures == nil || len(st.Failures) != 0 {
		t.Errorf("failures %v, want an empty slice: nothing failed, and nil would serialise as null", st.Failures)
	}
	// The series ends on today in that zone, not on the server's today.
	want := time.Now().In(time.FixedZone("MYT", 8*3600)).Format(time.DateOnly)
	if last := st.Days[13].Day; last == nil || last.Format(time.DateOnly) != want {
		t.Errorf("the last bucket is %v, want %s", last, want)
	}
}
