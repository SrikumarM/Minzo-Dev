// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/auth"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func runPipeline(t *testing.T, pool *pgxpool.Pool) store.Pipeline {
	t.Helper()
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	return mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "app",
		RepositoryID: mustRepository(t, pool, c.ID, "platform/app").ID})
}

// createRun creates r the way run creation does: pipeline lock, then the run.
func createRun(t *testing.T, pool *pgxpool.Pool, r store.NewRun) (store.Run, error) {
	t.Helper()
	var run store.Run
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(ctx, tx, r.PipelineID); err != nil {
			return err
		}
		var err error
		run, err = store.CreateRun(ctx, tx, r)
		return err
	})
	return run, err
}

func TestRunNumbersConcurrent(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	numbers := make([]int64, 20)
	revs := make([]int64, 20)
	errs := make([]error, 20)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			errs[i] = store.InTx(ctx, pool, func(tx pgx.Tx) error {
				if _, err := store.LockPipeline(ctx, tx, p.ID); err != nil {
					return err
				}
				rev, err := store.NextRev(ctx, tx, p.ID, "20261022")
				if err != nil {
					return err
				}
				run, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
				numbers[i], revs[i] = run.Number, rev
				return err
			})
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(numbers)
	slices.Sort(revs)
	for i := range 20 {
		if numbers[i] != int64(i+1) || revs[i] != int64(i+1) {
			t.Fatalf("numbers %v, revs %v; want 1 to 20 each", numbers, revs)
		}
	}
	// Another name restarts the Rev count.
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		rev, err := store.NextRev(ctx, tx, p.ID, "20261023")
		if err == nil && rev != 1 {
			t.Errorf("rev of a new name = %d", rev)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCreateRun(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	u := mustUser(t, pool, "dev.tan")
	event, err := store.QueueEvent(ctx, pool, store.NewEvent{Kind: "schedule", PipelineID: p.ID})
	if err != nil {
		t.Fatal(err)
	}

	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, BuildNumber: "20261022.1", Name: "20261022.1 Fix build",
		Reason: "Schedule", SourceBranch: "refs/heads/main", SourceSHA: "a", TriggerEventID: event,
		Resources: map[string]any{"self": map[string]string{"sha": "a"}}, Plan: map[string]any{"stages": []any{}},
		RequestedFor: "Dev Tan"})
	if err != nil {
		t.Fatal(err)
	}
	if run.Number != 1 || run.Status != "queued" || run.Result != nil || run.FinishedAt != nil || run.Project != "platform" ||
		run.Pipeline != "app" || string(run.Resources) != `{"self": {"sha": "a"}}` || string(run.Parameters) != "{}" ||
		string(run.Diagnostics) != "[]" || run.PullRequest != nil || string(run.Plan) != `{"stages": []}` ||
		run.TriggerEventID == nil || *run.TriggerEventID != event || run.RequestedByUserID != nil {
		t.Fatalf("created %+v", run)
	}

	// The same event, pipeline and branch again is a conflict; another branch is not.
	again := store.NewRun{PipelineID: p.ID, Reason: "Schedule", SourceBranch: "refs/heads/main", TriggerEventID: event}
	if _, err := createRun(t, pool, again); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second run of one event: err = %v", err)
	}
	again.SourceBranch = "refs/heads/release/a"
	if _, err := createRun(t, pool, again); err != nil {
		t.Fatal(err)
	}

	// A run that could not compile is created finished, without a plan.
	failed, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Result: "Failed", Reason: "Manual",
		SourceBranch: "refs/heads/main", Diagnostics: []map[string]string{{"message": "bad"}}, RequestedByUserID: u.ID})
	if err != nil || failed.Number != 3 || failed.Status != "completed" || failed.Result == nil || *failed.Result != "Failed" ||
		failed.FinishedAt == nil || failed.Plan != nil || failed.RequestedByUserID == nil || *failed.RequestedByUserID != u.ID {
		t.Fatalf("failed run %+v, %v", failed, err)
	}
	if _, err := createRun(t, pool, store.NewRun{PipelineID: 999}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing pipeline: err = %v", err)
	}
}

func TestRunQueries(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	main := "refs/heads/main"
	ci, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "IndividualCI", SourceBranch: main, SourceSHA: "a"})
	if err != nil {
		t.Fatal(err)
	}
	createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/dev", SourceSHA: "b"})

	unfinished := func(branch string) bool {
		t.Helper()
		ok, err := store.HasUnfinishedCIRun(ctx, pool, p.ID, branch)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !unfinished(main) || unfinished("refs/heads/dev") {
		t.Fatal("unfinished CI run: want main only; a Manual run does not count")
	}
	pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded' WHERE id = $1", ci.ID)
	if unfinished(main) {
		t.Fatal("a completed run still counts")
	}
	if ok, _ := store.HasRunAt(ctx, pool, p.ID, main, "a"); !ok {
		t.Fatal("HasRunAt misses the run of a")
	}
	if ok, _ := store.HasRunAt(ctx, pool, p.ID, main, "b"); ok {
		t.Fatal("HasRunAt finds b on main")
	}

	newer, _ := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "IndividualCI", SourceBranch: main, SourceSHA: "c"})
	pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Failed' WHERE id = $1", newer.ID)
	for _, branch := range []string{main, ""} {
		if r, err := store.NewestSucceededRun(ctx, pool, "platform", "APP", branch); err != nil || r.ID != ci.ID {
			t.Fatalf("newest succeeded on %q: %+v, %v", branch, r, err)
		}
	}
	if _, err := store.NewestSucceededRun(ctx, pool, "platform", "app", "refs/heads/dev"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no succeeded run on dev: err = %v", err)
	}

	// Schedule state reports whether the schedule's last run there finished.
	if s, err := store.ScheduleStateOf(ctx, pool, p.ID, "k", main); err != nil || s != (store.ScheduleState{}) {
		t.Fatalf("never ran: %+v, %v", s, err)
	}
	if err := store.SetScheduleState(ctx, pool, p.ID, "k", main, "c", newer.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ := store.ScheduleStateOf(ctx, pool, p.ID, "k", main); s.LastSHA != "c" || s.LastRunID != newer.ID || !s.LastRunFinished {
		t.Fatalf("state %+v", s)
	}
}

// TestListRuns covers KTD10: a project's runs newest first, narrowed to a pipeline, paged by id.
func TestListRuns(t *testing.T) {
	pool := storetest.New(t)
	app := runPipeline(t, pool)
	lib := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "lib",
		RepositoryID: mustRepository(t, pool, app.ConnectionID, "platform/lib").ID})
	c := mustConnection(t, pool, "payments", "repos", "github", "https://git.example", "webhook")
	pay := mustPipeline(t, pool, store.NewPipeline{Project: "payments", Name: "app",
		RepositoryID: mustRepository(t, pool, c.ID, "payments/app").ID})
	var ids []int64
	for _, p := range []int64{app.ID, lib.ID, pay.ID, app.ID} {
		r, err := createRun(t, pool, store.NewRun{PipelineID: p, Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: "a"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	list := func(project string, pipeline, before int64, limit int) []int64 {
		t.Helper()
		rs, err := store.ListRuns(ctx, pool, project, store.Visibility{Global: "all"}, pipeline, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, r := range rs {
			if r.Project != project {
				t.Fatalf("run %d of project %s in a list of %s", r.ID, r.Project, project)
			}
			got = append(got, r.ID)
		}
		return got
	}
	for _, c := range []struct {
		project          string
		pipeline, before int64
		limit            int
		want             []int64
	}{
		{"platform", 0, 0, 10, []int64{ids[3], ids[1], ids[0]}},
		{"platform", 0, 0, 2, []int64{ids[3], ids[1]}},
		{"platform", 0, ids[1], 2, []int64{ids[0]}},
		{"platform", app.ID, 0, 10, []int64{ids[3], ids[0]}},
		{"platform", pay.ID, 0, 10, nil},
		{"payments", 0, 0, 10, []int64{ids[2]}},
	} {
		if got := list(c.project, c.pipeline, c.before, c.limit); !slices.Equal(got, c.want) {
			t.Errorf("ListRuns(%s, %d, %d, %d) = %v, want %v", c.project, c.pipeline, c.before, c.limit, got, c.want)
		}
	}
}

// TestManualWaitCountsAsFinished covers KTD14 and AS1: a CI run held open only by a manual stage
// neither holds back a batched push nor the next batched schedule run.
func TestManualWaitCountsAsFinished(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	main := "refs/heads/main"
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "IndividualCI", SourceBranch: main, SourceSHA: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetScheduleState(ctx, pool, p.ID, "k", main, "a", run.ID); err != nil {
		t.Fatal(err)
	}
	pool.Exec(ctx, "UPDATE runs SET status = 'running', started_at = now() WHERE id = $1", run.ID)
	for _, c := range []struct {
		reason   any
		finished bool
	}{{nil, false}, {"fork", false}, {"manual", true}, {"approval", true}} {
		pool.Exec(ctx, "UPDATE runs SET waiting_reason = $2 WHERE id = $1", run.ID, c.reason)
		unfinished, err := store.HasUnfinishedCIRun(ctx, pool, p.ID, main)
		if err != nil {
			t.Fatal(err)
		}
		s, err := store.ScheduleStateOf(ctx, pool, p.ID, "k", main)
		if err != nil {
			t.Fatal(err)
		}
		if unfinished == c.finished || s.LastRunFinished != c.finished {
			t.Errorf("waiting %v: unfinished CI run %v, schedule's last run finished %v; want finished %v",
				c.reason, unfinished, s.LastRunFinished, c.finished)
		}
	}
}

// listenRuns listens for ci_run on a connection of pool of its own.
func listenRuns(t *testing.T, pool *pgxpool.Pool) *pgxpool.Conn {
	t.Helper()
	c, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Release)
	if _, err := c.Exec(ctx, "LISTEN ci_run"); err != nil {
		t.Fatal(err)
	}
	return c
}

// expectWake fails unless the next ci_run notification on l carries payload.
func expectWake(t *testing.T, l *pgxpool.Conn, what, payload string) {
	t.Helper()
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	n, err := l.Conn().WaitForNotification(wait)
	if err != nil {
		t.Fatalf("%s: no wake-up: %v", what, err)
	}
	if n.Payload != payload {
		t.Fatalf("%s: woke %q, want %q", what, n.Payload, payload)
	}
}

// expectNoWake fails when anything woke the scheduler since the last notification on l.
func expectNoWake(t *testing.T, pool *pgxpool.Pool, l *pgxpool.Conn, what string) {
	t.Helper()
	if _, err := pool.Exec(ctx, "SELECT pg_notify('ci_run', 'mark')"); err != nil {
		t.Fatal(err)
	}
	expectWake(t, l, what, "mark")
}

// TestRunWakeups covers the ci_run triggers of KTD2.
func TestRunWakeups(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	u := mustUser(t, pool, "dev.tan")
	pl := mustPool(t, pool, "p")
	l := listenRuns(t, pool)

	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(run.ID, 10)
	expectWake(t, l, "run inserted", id)

	d, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: pl.ID, RunID: &run.ID})
	if err != nil {
		t.Fatal(err)
	}
	pool.Exec(ctx, "UPDATE dispatches SET status = 'running' WHERE id = $1", d)
	expectNoWake(t, pool, l, "dispatch queued and claimed")
	pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Succeeded' WHERE id = $1", d)
	expectWake(t, l, "dispatch finished", id)
	if _, err := store.InsertFinished(ctx, pool, store.NewDispatch{PoolID: pl.ID, RunID: &run.ID, TargetName: "web-02"},
		"Skipped", protocol.Issue{Type: "warning", Message: "batch 1 failed"}); err != nil {
		t.Fatal(err)
	}
	other, _ := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: pl.ID})
	pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Succeeded' WHERE id = $1", other)
	expectNoWake(t, pool, l, "finished row inserted, dispatch without a run finished")

	// A cancel request is written once and wakes the scheduler once.
	if ok, err := store.RequestRunCancel(ctx, pool, run.ID, &u.ID); err != nil || !ok {
		t.Fatalf("cancel: %v, %v", ok, err)
	}
	expectWake(t, l, "cancel requested", id)
	first, _ := store.RunByID(ctx, pool, run.ID)
	if ok, err := store.RequestRunCancel(ctx, pool, run.ID, nil); err != nil || ok {
		t.Fatalf("second cancel: %v, %v", ok, err)
	}
	expectNoWake(t, pool, l, "second cancel")
	if got, _ := store.RunByID(ctx, pool, run.ID); got.CancelRequestedAt == nil || !got.CancelRequestedAt.Equal(*first.CancelRequestedAt) ||
		got.CanceledByUserID == nil || *got.CanceledByUserID != u.ID {
		t.Fatalf("after two cancels %+v", got)
	}

	if err := store.AuthorizeRun(ctx, pool, run.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	expectWake(t, l, "authorized", id)
	if err := store.AuthorizeRun(ctx, pool, run.ID, u.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second authorize: err = %v", err)
	}
	if got, _ := store.RunByID(ctx, pool, run.ID); got.AuthorizedAt == nil || *got.AuthorizedByUserID != u.ID {
		t.Fatalf("authorized %+v", got)
	}

	// A completed run takes no cancel request.
	pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Canceled', cancel_requested_at = NULL WHERE id = $1", run.ID)
	if ok, err := store.RequestRunCancel(ctx, pool, run.ID, &u.ID); err != nil || ok {
		t.Fatalf("cancel of a completed run: %v, %v", ok, err)
	}
}

func TestRunLifecycle(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "PullRequest", SourceBranch: "refs/pull/7/head",
		PullRequest: map[string]any{"number": 7}, AutoCancel: true})
	if err != nil {
		t.Fatal(err)
	}
	if !run.AutoCancel || run.ReconcileFailures != 0 || run.WaitingReason != "" || run.StatusStale {
		t.Fatalf("created %+v", run)
	}
	if err := store.SetRunWaiting(ctx, pool, run.ID, "fork"); err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		r, err := store.LockRun(ctx, tx, run.ID)
		if err != nil {
			return err
		}
		if r.Status != "queued" || r.WaitingReason != "fork" {
			t.Errorf("locked %+v", r)
		}
		return store.StartRun(ctx, tx, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := store.RunByID(ctx, pool, run.ID)
	if got.Status != "running" || got.StartedAt == nil || got.WaitingReason != "" {
		t.Fatalf("started %+v", got)
	}
	if err := store.StartRun(ctx, pool, run.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second start: err = %v", err)
	}

	for i, want := range []int{1, 2} {
		if n, err := store.CountReconcileFailure(ctx, pool, run.ID); err != nil || n != want {
			t.Fatalf("failure %d: %d, %v", i, n, err)
		}
	}
	store.ResetReconcileFailures(ctx, pool, run.ID)
	if n, _ := store.CountReconcileFailure(ctx, pool, run.ID); n != 1 {
		t.Fatalf("after a reset: %d failures, want 1", n)
	}
	store.SetStatusStale(ctx, pool, run.ID, true)
	store.SetRunWaiting(ctx, pool, run.ID, "manual")
	if got, _ := store.RunByID(ctx, pool, run.ID); !got.StatusStale || got.WaitingReason != "manual" {
		t.Fatalf("stale and waiting %+v", got)
	}

	if err := store.FinishRun(ctx, pool, run.ID, "Canceled"); err != nil {
		t.Fatal(err)
	}
	got, _ = store.RunByID(ctx, pool, run.ID)
	if got.Status != "completed" || *got.Result != "Canceled" || got.FinishedAt == nil || got.WaitingReason != "" {
		t.Fatalf("finished %+v", got)
	}
	if err := store.FinishRun(ctx, pool, run.ID, "Failed"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second finish: err = %v", err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { _, err := store.LockRun(ctx, tx, 999); return err }); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing run: err = %v", err)
	}
}

// TestTickRunIDs covers KTD3 step 2: the tick leaves out runs waiting for a person and takes stale
// ones, finished or not; the full sweep takes every active run.
func TestTickRunIDs(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	ids := map[string]int64{}
	for _, name := range []string{"queued", "manual", "fork", "staleDone", "done", "running", "approval"} {
		r, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = r.ID
	}
	pool.Exec(ctx, "UPDATE runs SET status = 'running' WHERE id = ANY($1)", []int64{ids["manual"], ids["running"], ids["approval"]})
	pool.Exec(ctx, "UPDATE runs SET waiting_reason = 'approval' WHERE id = $1", ids["approval"])
	pool.Exec(ctx, "UPDATE runs SET waiting_reason = 'manual' WHERE id = $1", ids["manual"])
	pool.Exec(ctx, "UPDATE runs SET waiting_reason = 'fork' WHERE id = $1", ids["fork"])
	pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Succeeded' WHERE id = ANY($1)", []int64{ids["staleDone"], ids["done"]})
	pool.Exec(ctx, "UPDATE runs SET status_stale = true WHERE id = $1", ids["staleDone"])

	tick, err := store.TickRunIDs(ctx, pool)
	if want := []int64{ids["queued"], ids["staleDone"], ids["running"], ids["approval"]}; err != nil || !slices.Equal(tick, want) {
		t.Fatalf("tick %v, %v; want %v", tick, err, want)
	}
	all, err := store.ActiveRunIDs(ctx, pool)
	if want := []int64{ids["queued"], ids["manual"], ids["fork"], ids["staleDone"], ids["running"], ids["approval"]}; err != nil ||
		!slices.Equal(all, want) {
		t.Fatalf("active %v, %v; want %v", all, err, want)
	}
}

// TestUnfinishedPullRuns covers the auto-cancel read of KTD17: the unfinished runs of one pipeline
// and pull request, older than the new run, locked in id order.
func TestUnfinishedPullRuns(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	pull := func(n int, autoCancel bool) store.Run {
		t.Helper()
		r, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "PullRequest", SourceBranch: "refs/pull/" + strconv.Itoa(n) + "/head",
			PullRequest: map[string]any{"number": n, "source": "refs/heads/f", "target": "refs/heads/main", "isFork": false},
			AutoCancel:  autoCancel})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	on, off, other, done := pull(7, true), pull(7, false), pull(8, true), pull(7, true)
	pool.Exec(ctx, "UPDATE runs SET status = 'completed', result = 'Failed' WHERE id = $1", done.ID)
	newest := pull(7, true)
	if _, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "IndividualCI", SourceBranch: "refs/heads/main"}); err != nil {
		t.Fatal(err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	older, err := store.UnfinishedPullRuns(ctx, tx, p.ID, 7, newest.ID)
	if err != nil || len(older) != 2 || older[0].ID != on.ID || !older[0].AutoCancel || older[1].ID != off.ID || older[1].AutoCancel {
		t.Fatalf("older runs of 7: %+v, %v", older, err)
	}
	wait, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if err := store.InTx(wait, pool, func(tx pgx.Tx) error { _, err := store.LockRun(wait, tx, on.ID); return err }); err == nil {
		t.Fatal("the run read for auto-cancel is not locked")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		all, err := store.UnfinishedPullRuns(ctx, tx, p.ID, 7, 0)
		if len(all) != 3 || all[2].ID != newest.ID {
			t.Errorf("every unfinished run of 7: %+v", all)
		}
		if mine, _ := store.UnfinishedPullRuns(ctx, tx, p.ID, 8, 0); len(mine) != 1 || mine[0].ID != other.ID {
			t.Errorf("runs of 8: %+v", mine)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDispatchOfRun(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	run, err := createRun(t, pool, store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	pl := mustPool(t, pool, "p")
	id, err := store.CreateDispatch(ctx, pool, store.NewDispatch{PoolID: pl.ID, RunID: &run.ID})
	if err != nil {
		t.Fatal(err)
	}
	hash := auth.Hash("jt_x")
	if _, err := store.RunningDispatchByToken(ctx, pool, hash); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("queued dispatch: err = %v", err)
	}
	pool.Exec(ctx, "UPDATE dispatches SET status = 'running', job_token_hash = $2 WHERE id = $1", id, hash)
	d, err := store.RunningDispatchByToken(ctx, pool, hash)
	if err != nil || d.ID != id || d.RunID == nil || *d.RunID != run.ID {
		t.Fatalf("by token: %+v, %v", d, err)
	}
	pool.Exec(ctx, "UPDATE dispatches SET status = 'finished', result = 'Succeeded' WHERE id = $1", id)
	if _, err := store.RunningDispatchByToken(ctx, pool, hash); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("finished dispatch: err = %v", err)
	}
}
