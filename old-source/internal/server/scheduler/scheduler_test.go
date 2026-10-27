// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// wantRun fails the test unless run id has status and result ("" for none).
func (f *fixture) wantRun(id int64, status, result string) store.Run {
	f.t.Helper()
	r := f.run(id)
	if r.Status != status || (r.Result == nil) != (result == "") || r.Result != nil && *r.Result != result {
		f.t.Fatalf("run %d is %s %v, want %s %q", id, r.Status, r.Result, status, result)
	}
	return r
}

// wantStage fails the test unless stage name of run has status and result ("" for none).
func (f *fixture) wantStage(run int64, name, status, result string) {
	f.t.Helper()
	st := f.stages(run)[name]
	if st.Status != status || (st.Result == nil) != (result == "") || st.Result != nil && *st.Result != result {
		f.t.Fatalf("stage %s is %s %v, want %s %q", name, st.Status, st.Result, status, result)
	}
}

func TestTwoStageRunSucceeds(t *testing.T) {
	f := newFixture(t)
	recomputes := 0
	f.s.o.Recompute = func(context.Context, pgx.Tx, int64, string) error { recomputes++; return nil }
	run := f.newRun(newPlan(stage("Build", nil, job("Compile")), stage("Deploy", []string{"Build"}, job("Ship"))))

	f.reconcile(run.ID)
	f.wantRun(run.ID, "running", "")
	f.wantStage(run.ID, "Build", "running", "")
	f.wantStage(run.ID, "Deploy", "pending", "")
	ds := f.dispatches(run.ID)
	if len(ds) != 1 || ds[0].PoolID != f.pool || ds[0].TimeoutMinutes != 60 || ds[0].CancelTimeoutMinutes != 5 ||
		ds[0].Status != "queued" || ds[0].Hook != "job" {
		t.Fatalf("dispatches after the start: %+v", ds)
	}
	j := f.jobs(run.ID)[0]
	if j.Name != "Compile" || j.Status != "running" || j.StartedAt == nil || j.DeadlineAt == nil ||
		j.DeadlineAt.Sub(*j.StartedAt) != time.Hour || ds[0].JobID == nil || *ds[0].JobID != j.ID {
		t.Fatalf("Compile after the start: %+v", j)
	}
	if recomputes != 1 { // the run and its first instance started
		t.Fatalf("%d recomputes after the start, want 1", recomputes)
	}

	f.reconcile(run.ID) // nothing changed
	if n := len(f.dispatches(run.ID)); n != 1 {
		t.Fatalf("%d dispatches after a second reconcile", n)
	}
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "completed", protocol.Succeeded)
	f.wantStage(run.ID, "Deploy", "running", "")
	if f.finishAll(run.ID, protocol.Succeeded) != 1 {
		t.Fatal("Deploy has no dispatch")
	}
	if recomputes != 1 {
		t.Fatalf("%d recomputes before the finish, want 1", recomputes)
	}
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Deploy", "completed", protocol.Succeeded)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if n := f.events(run.ID, "run_finished"); n != 1 {
		t.Fatalf("%d run_finished events", n)
	}
	if recomputes != 2 {
		t.Fatalf("%d recomputes after the finish, want 2", recomputes)
	}
}

func TestStageWithoutDependenciesStartsBesideFirst(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Build", nil, job("Compile")), stage("Lint", []string{}, job("Vet")),
		stage("Deploy", []string{"Build"}, job("Ship"))))
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "running", "")
	f.wantStage(run.ID, "Lint", "running", "")
	f.wantStage(run.ID, "Deploy", "pending", "")
	if n := len(f.dispatches(run.ID)); n != 2 {
		t.Fatalf("%d dispatches, want 2", n)
	}
}

func TestFailedJobSkipsDependentStage(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Build", nil, job("Compile")), stage("Deploy", []string{"Build"}, job("Ship"))))
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Failed)
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "completed", protocol.Failed)
	f.wantStage(run.ID, "Deploy", "completed", protocol.Skipped)
	f.wantRun(run.ID, "completed", protocol.Failed)
	for _, j := range f.jobs(run.ID) {
		if j.Name == "Ship" && (j.Result == nil || *j.Result != protocol.Skipped || j.StartedAt != nil) {
			t.Fatalf("Ship: %+v", j)
		}
	}
	if n := len(f.dispatches(run.ID)); n != 1 {
		t.Fatalf("%d dispatches, want 1", n)
	}
}

func TestContinueOnError(t *testing.T) {
	f := newFixture(t)
	j := job("Compile")
	j.ContinueOnError = true
	run := f.newRun(newPlan(stage("Build", nil, j)))
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Failed)
	f.reconcile(run.ID)
	if r := f.jobs(run.ID)[0].Result; r == nil || *r != protocol.SucceededWithIssues {
		t.Fatalf("Compile result %v", r)
	}
	f.wantRun(run.ID, "completed", protocol.SucceededWithIssues)
}

// Covers AE17.
func TestManualStage(t *testing.T) {
	f := newFixture(t)
	user, err := store.CreateUser(ctx, f.db, "rel.mgr", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	release := stage("Release", []string{"Build"}, job("Ship"))
	release.Trigger = "manual"
	p := newPlan(stage("Build", nil, job("Compile")), release)
	waiting := func(t *testing.T) store.Run {
		t.Helper()
		f.t = t
		run := f.newRun(p)
		f.reconcile(run.ID)
		f.finishAll(run.ID, protocol.Succeeded)
		f.reconcile(run.ID)
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Release", "waiting", "")
		if r := f.wantRun(run.ID, "running", ""); r.WaitingReason != "manual" {
			t.Fatalf("waiting reason %q", r.WaitingReason)
		}
		if n := f.events(run.ID, "run_waiting"); n != 1 {
			t.Fatalf("%d run_waiting events", n)
		}
		return run
	}

	t.Run("start", func(t *testing.T) {
		run := waiting(t)
		if _, err := store.StartManualStage(ctx, f.db, run.ID, "Release", user.ID); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Release", "running", "")
		if r := f.run(run.ID); r.WaitingReason != "" {
			t.Fatalf("waiting reason %q after the start", r.WaitingReason)
		}
		if f.finishAll(run.ID, protocol.Succeeded) != 1 {
			t.Fatal("Release has no dispatch")
		}
		f.reconcile(run.ID)
		f.wantRun(run.ID, "completed", protocol.Succeeded)
	})
	t.Run("cancel", func(t *testing.T) {
		run := waiting(t)
		if _, err := store.RequestRunCancel(ctx, f.db, run.ID, &user.ID); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		f.wantStage(run.ID, "Release", "completed", protocol.Skipped)
		f.wantRun(run.ID, "completed", protocol.Canceled)
	})
}

// Covers AE8.
func TestCancelRunsAlwaysStage(t *testing.T) {
	f := newFixture(t)
	clean := job("Clean")
	clean.Condition = "always()"
	cleanup := stage("Cleanup", []string{"Build"}, clean)
	cleanup.Condition = "always()"
	run := f.newRun(newPlan(stage("Build", nil, job("Compile")), cleanup, stage("Deploy", []string{"Build"}, job("Ship"))))
	f.reconcile(run.ID)
	build := f.dispatches(run.ID)[0]
	f.claim(build.ID)
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}

	f.reconcile(run.ID)
	if d := f.dispatches(run.ID); len(d) != 1 || d[0].Status != "running" || d[0].CancelRequestedAt == nil {
		t.Fatalf("the running dispatch was not flagged: %+v", d)
	}
	f.wantStage(run.ID, "Cleanup", "pending", "")

	f.finish(build.ID, protocol.Canceled)
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Build", "completed", protocol.Canceled)
	f.wantStage(run.ID, "Deploy", "completed", protocol.Skipped)
	f.wantStage(run.ID, "Cleanup", "running", "")
	ds := f.dispatches(run.ID)
	if len(ds) != 2 || ds[1].Status != "queued" {
		t.Fatalf("Cleanup has no queued dispatch: %+v", ds)
	}

	f.reconcile(run.ID) // the always() job's queued dispatch is not canceled
	if d := f.dispatches(run.ID)[1]; d.Status != "queued" {
		t.Fatalf("Clean's dispatch is %s", d.Status)
	}
	f.finish(ds[1].ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantStage(run.ID, "Cleanup", "completed", protocol.Succeeded)
	f.wantRun(run.ID, "completed", protocol.Canceled)
	if n := f.events(run.ID, "run_finished"); n != 1 {
		t.Fatalf("%d run_finished events", n)
	}
}

func TestCancelQueuedJob(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	f.reconcile(run.ID)
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	if d := f.dispatches(run.ID)[0]; d.Status != "finished" || d.Result == nil || *d.Result != protocol.Canceled {
		t.Fatalf("dispatch %+v", d)
	}
	f.wantStage(run.ID, "Build", "completed", protocol.Canceled)
	f.wantRun(run.ID, "completed", protocol.Canceled)
}

func TestForkRun(t *testing.T) {
	f := newFixture(t)
	user, err := store.CreateUser(ctx, f.db, "maintainer", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	p := newPlan(stage("Build", nil, job("Compile")), stage("Test", []string{"Build"}, job("Unit")))
	f.agent(f.pool, "b-01") // a fork run's job needs an agent the fork rule allows (R36)
	forkRun := func(t *testing.T) store.Run {
		t.Helper()
		f.t = t
		run := f.newRun(p, func(r *store.NewRun) {
			r.Reason = "PullRequest"
			r.PullRequest = map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": true}
		})
		f.reconcile(run.ID)
		f.reconcile(run.ID)
		if r := f.wantRun(run.ID, "queued", ""); r.WaitingReason != "fork" {
			t.Fatalf("waiting reason %q", r.WaitingReason)
		}
		if len(f.stages(run.ID)) != 0 || len(f.dispatches(run.ID)) != 0 {
			t.Fatal("a fork run waiting for authorization has rows")
		}
		return run
	}

	t.Run("authorized", func(t *testing.T) {
		run := forkRun(t)
		if err := store.AuthorizeRun(ctx, f.db, run.ID, user.ID); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		if r := f.wantRun(run.ID, "running", ""); r.WaitingReason != "" {
			t.Fatalf("waiting reason %q", r.WaitingReason)
		}
		if n := len(f.dispatches(run.ID)); n != 1 {
			t.Fatalf("%d dispatches", n)
		}
	})
	t.Run("canceled while waiting", func(t *testing.T) {
		run := forkRun(t)
		if _, err := store.RequestRunCancel(ctx, f.db, run.ID, &user.ID); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		f.wantRun(run.ID, "completed", protocol.Canceled)
		f.wantStage(run.ID, "Build", "completed", protocol.Skipped)
		f.wantStage(run.ID, "Test", "completed", protocol.Skipped)
		if len(f.dispatches(run.ID)) != 0 {
			t.Fatal("a canceled fork run got a dispatch")
		}
		if n := f.events(run.ID, "run_finished"); n != 1 {
			t.Fatalf("%d run_finished events", n)
		}
	})
}

func TestRunWithoutPlanFails(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(nil, func(r *store.NewRun) { r.Plan = nil })
	f.reconcile(run.ID)
	if r := f.wantRun(run.ID, "completed", protocol.Failed); !strings.Contains(string(r.Diagnostics), `"severity": "error"`) &&
		!strings.Contains(string(r.Diagnostics), `"severity":"error"`) {
		t.Fatalf("diagnostics %s carry no error", r.Diagnostics)
	}
	if n := f.events(run.ID, "run_finished"); n != 1 {
		t.Fatalf("%d run_finished events", n)
	}
}

func TestStartRunCreatesInstances(t *testing.T) {
	f := newFixture(t)
	matrix := job("Test")
	matrix.Strategy = &plan.Strategy{Matrix: []plan.Leg{{Name: "linux"}, {Name: "windows"}, {Name: "mac"}}, MaxParallel: 3}
	slots := job("Shard")
	slots.Strategy = &plan.Strategy{Parallel: 2}
	wait := job("Wait")
	wait.Pool = &plan.Pool{Server: true}
	deploy := job("Web")
	deploy.Kind, deploy.Environment = plan.KindDeployment, &plan.Environment{Name: "staging"}
	deploy.Deployment = &plan.Deployment{Strategy: "runOnce", Hooks: map[string]*plan.Hook{}}
	lost := job("Lost")
	lost.Pool = &plan.Pool{Name: "nosuch"}
	long := job("Long")
	long.TimeoutInMinutes, long.CancelTimeoutInMinutes = 0, 0
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"), matrix, slots, wait, deploy, lost, long)))
	f.reconcile(run.ID)

	type row struct {
		name, instance  string
		position, total int
		kind, status    string
		result, issue   string
	}
	var got []row
	for _, j := range f.jobs(run.ID) {
		r := row{j.Name, j.Instance, j.Position, j.Total, j.Kind, j.Status, "", ""}
		if j.Result != nil {
			r.result = *j.Result
		}
		if len(j.Issues) > 0 {
			r.issue = j.Issues[0].Message
		}
		got = append(got, r)
	}
	want := []row{
		{"Compile", "", 1, 1, "job", "running", "", ""},
		{"Test", "linux", 1, 3, "job", "running", "", ""},
		{"Test", "windows", 2, 3, "job", "running", "", ""},
		{"Test", "mac", 3, 3, "job", "running", "", ""},
		{"Shard", "1", 1, 2, "job", "running", "", ""},
		{"Shard", "2", 2, 2, "job", "running", "", ""},
		{"Wait", "", 1, 1, "server", "completed", protocol.Succeeded, ""},
		{"Web", "", 1, 1, "deployment", "running", "", ""},
		{"Lost", "", 1, 1, "job", "completed", protocol.Failed, "pool 'nosuch' does not exist"},
		{"Long", "", 1, 1, "job", "running", "", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("instances %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("instance %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	ds := f.dispatches(run.ID)
	if len(ds) != 8 {
		t.Fatalf("%d dispatches, want 8", len(ds))
	}
	if d := ds[7]; d.TimeoutMinutes != 360 || d.CancelTimeoutMinutes != 60 {
		t.Fatalf("Long's dispatch: %d and %d minutes, want 360 and 60", d.TimeoutMinutes, d.CancelTimeoutMinutes)
	}
}

func TestReconcileFailures(t *testing.T) {
	f := newFixture(t)
	started := func(t *testing.T) store.Run {
		t.Helper()
		f.t = t
		run := f.newRun(newPlan(stage("Build", nil, job("Compile"), job("Test"))))
		f.reconcile(run.ID)
		return run
	}
	fail := func(t *testing.T, id int64, err error, times int) {
		t.Helper()
		f.s.fault = func(int64) error { return err }
		defer func() { f.s.fault = nil }()
		for range times {
			if got := f.s.Reconcile(ctx, id); !errors.Is(got, err) {
				t.Fatalf("Reconcile = %v, want %v", got, err)
			}
		}
	}
	boom := errors.New("boom")

	t.Run("ten in a row fail the run", func(t *testing.T) {
		run := started(t)
		ds := f.dispatches(run.ID)
		f.claim(ds[0].ID)
		fail(t, run.ID, boom, 9)
		f.wantRun(run.ID, "running", "")
		fail(t, run.ID, boom, 1)
		if r := f.wantRun(run.ID, "completed", protocol.Failed); !strings.Contains(string(r.Diagnostics), "internal scheduler error: boom") {
			t.Fatalf("diagnostics %s do not name the error", r.Diagnostics)
		}
		ds = f.dispatches(run.ID)
		if ds[0].Status != "running" || ds[0].CancelRequestedAt == nil {
			t.Fatalf("the running dispatch was not flagged: %+v", ds[0])
		}
		if ds[1].Status != "finished" || *ds[1].Result != protocol.Canceled ||
			!strings.Contains(ds[1].Issues[0].Message, "internal scheduler error: boom") {
			t.Fatalf("the queued dispatch was not canceled: %+v", ds[1])
		}
		if n := f.events(run.ID, "run_finished"); n != 1 {
			t.Fatalf("%d run_finished events", n)
		}
		for _, st := range f.stages(run.ID) {
			if st.Status != "completed" || st.Result == nil {
				t.Fatalf("stage %s left %s", st.Name, st.Status)
			}
		}
		for _, j := range f.jobs(run.ID) {
			if j.Status != "completed" || j.Result == nil {
				t.Fatalf("job %s left %s", j.Name, j.Status)
			}
		}
	})
	t.Run("a success resets the count", func(t *testing.T) {
		run := started(t)
		fail(t, run.ID, boom, 9)
		f.reconcile(run.ID)
		fail(t, run.ID, boom, 9)
		if r := f.wantRun(run.ID, "running", ""); r.ReconcileFailures != 9 {
			t.Fatalf("%d failures counted", r.ReconcileFailures)
		}
	})
	t.Run("deadlocks and conflicts do not count", func(t *testing.T) {
		run := started(t)
		fail(t, run.ID, &pgconn.PgError{Code: "40P01"}, 10)
		fail(t, run.ID, &pgconn.PgError{Code: "40001"}, 10)
		fail(t, run.ID, store.ErrConflict, 10)
		if r := f.wantRun(run.ID, "running", ""); r.ReconcileFailures != 0 {
			t.Fatalf("%d failures counted", r.ReconcileFailures)
		}
	})
}

func TestRecomputeFailureMarksStale(t *testing.T) {
	f := newFixture(t)
	failures := 1
	f.s.o.Recompute = func(ctx context.Context, tx pgx.Tx, pipeline int64, sha string) error {
		if _, err := tx.Exec(ctx, "UPDATE runs SET name = 'recomputed' WHERE pipeline_id = $1", pipeline); err != nil {
			return err
		}
		if failures > 0 {
			failures--
			return errors.New("status lock timeout")
		}
		return nil
	}
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	f.reconcile(run.ID)
	r := f.wantRun(run.ID, "running", "")
	if !r.StatusStale || r.Name == "recomputed" || len(f.dispatches(run.ID)) != 1 {
		t.Fatalf("after a failed recompute: stale %v, name %q", r.StatusStale, r.Name)
	}
	f.reconcile(run.ID)
	if r := f.run(run.ID); r.StatusStale || r.Name != "recomputed" {
		t.Fatalf("after a recompute: stale %v, name %q", r.StatusStale, r.Name)
	}
}

// Covers AE15.
func TestConcurrentSchedulers(t *testing.T) {
	f := newFixture(t)
	other := New(f.db, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"), job("Test")), stage("Deploy", []string{"Build"}, job("Ship"))))
	both := func() {
		t.Helper()
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i, s := range []*Scheduler{f.s, other, f.s, other} {
			wg.Go(func() { errs[i] = s.Reconcile(ctx, run.ID) })
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	both()
	if s, j, d := len(f.stages(run.ID)), len(f.jobs(run.ID)), len(f.dispatches(run.ID)); s != 2 || j != 3 || d != 2 {
		t.Fatalf("%d stages, %d instances, %d dispatches; want 2, 3, 2", s, j, d)
	}
	f.finishAll(run.ID, protocol.Succeeded)
	both()
	if d := len(f.dispatches(run.ID)); d != 3 {
		t.Fatalf("%d dispatches, want 3", d)
	}
	f.finishAll(run.ID, protocol.Succeeded)
	both()
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if n := f.events(run.ID, "run_finished"); n != 1 {
		t.Fatalf("%d run_finished events", n)
	}
}

func TestRunWakesOnNotifications(t *testing.T) {
	f := newFixture(t)
	f.s = New(f.db, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Tick: time.Hour})
	before := f.newRun(newPlan(stage("Build", nil, job("Compile")))) // the sweep at the start
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { f.s.Run(runCtx); close(done) }()
	defer func() { stop(); <-done }()

	eventually := func(id int64, status string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); f.run(id).Status != status; {
			if time.Now().After(deadline) {
				t.Fatalf("run %d is %s, want %s", id, f.run(id).Status, status)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	eventually(before.ID, "running")
	after := f.newRun(newPlan(stage("Build", nil, job("Compile")))) // its insert notifies
	eventually(after.ID, "running")
	f.finishAll(after.ID, protocol.Succeeded) // the finish notifies
	eventually(after.ID, "completed")
}

// Covers AE16 and R44: a redeploy run whose only deploy stage is skipped by its condition ends
// Failed with the issue, whether the condition reads the removed stage through dependencies or a
// status function; a normal run of the same Plan ends as today.
func TestRedeployThatDeployedNothingFails(t *testing.T) {
	for _, c := range []struct {
		name, condition string
		redeploy        bool
		want            string
	}{
		{"AE16 removed stage's result", "eq(dependencies.Build.result, 'Succeeded')", true, protocol.Failed},
		{"status function names the removed stage", "succeeded('Build')", true, protocol.Failed},
		{"a normal run of the same shape", "eq(dependencies.Build.result, 'Succeeded')", false, protocol.Succeeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			src := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
			// the redeploy rewrite's shape: the Build stage is gone and dependsOn is pruned to []
			d := stage("Deploy", []string{}, deployment("Web", plan.Environment{Name: "staging"}, "runOnce", ""))
			d.Condition = c.condition
			run := f.newRun(newPlan(d), func(r *store.NewRun) {
				if c.redeploy {
					r.Reason, r.RedeployOfRunID = "Redeploy", src.ID
				}
			})
			f.reconcile(run.ID)
			f.wantStage(run.ID, "Deploy", "completed", protocol.Skipped)
			r := f.wantRun(run.ID, "completed", c.want)
			if got := strings.Contains(string(r.Diagnostics), nothingDeployed); got != c.redeploy {
				t.Fatalf("diagnostics %s, want the issue: %v", r.Diagnostics, c.redeploy)
			}
		})
	}
}
