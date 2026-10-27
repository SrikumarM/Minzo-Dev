// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

func ptr[T any](v T) *T { return &v }

// newPlan returns a Plan of stages.
func newPlan(stages ...*plan.Stage) *plan.Plan {
	return &plan.Plan{PlanVersion: plan.Version, Stages: stages}
}

// stage returns an automatic stage with the default condition, after deps.
func stage(name string, deps []string, jobs ...*plan.Job) *plan.Stage {
	return &plan.Stage{Name: name, DisplayName: name, DependsOn: deps, Condition: "succeeded()", Trigger: "automatic",
		Variables: []plan.Variable{}, Jobs: jobs}
}

// job returns a plain job in pool linux with the default condition and timeouts, after deps.
func job(name string, deps ...string) *plan.Job {
	return &plan.Job{Name: name, Kind: plan.KindJob, DisplayName: name, DependsOn: deps, Condition: "succeeded()",
		TimeoutInMinutes: 60, CancelTimeoutInMinutes: 5, Pool: &plan.Pool{Name: "linux"}, Variables: []plan.Variable{}}
}

// fixture is project platform with a generic-git connection, pipeline app on it, pool linux and a
// scheduler with no status reporting.
type fixture struct {
	t        *testing.T
	db       *pgxpool.Pool
	s        *Scheduler
	pipeline store.Pipeline
	pool     int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := storetest.New(t)
	f := &fixture{t: t, db: db, s: New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})}
	if _, err := store.CreateProject(ctx, db, "platform"); err != nil {
		t.Fatal(err)
	}
	c, err := store.CreateConnection(ctx, db, store.Connection{Project: "platform", Name: "repos", Kind: "generic-git",
		URL: "https://git.example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.UpsertRepository(ctx, db, c.ID, "platform/app")
	if err != nil {
		t.Fatal(err)
	}
	if f.pipeline, err = store.CreatePipeline(ctx, db, store.NewPipeline{Project: "platform", Name: "app",
		RepositoryID: r.ID, DefaultBranch: "main", YAMLPath: "pipeline.yml", StatusName: "app"}); err != nil {
		t.Fatal(err)
	}
	p, err := store.CreatePool(ctx, db, "linux", "", false)
	if err != nil {
		t.Fatal(err)
	}
	f.pool = p.ID
	return f
}

// newRun creates a queued run of p, changed by mods, the way run creation does: pipeline lock,
// then the run.
func (f *fixture) newRun(p *plan.Plan, mods ...func(*store.NewRun)) store.Run {
	f.t.Helper()
	r := store.NewRun{PipelineID: f.pipeline.ID, BuildNumber: "20261022.1", Name: "20261022.1", Reason: "Manual",
		SourceBranch: "refs/heads/main", SourceSHA: strings.Repeat("a", 40), Plan: p}
	for _, m := range mods {
		m(&r)
	}
	var run store.Run
	err := store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		if _, err := store.LockPipeline(ctx, tx, r.PipelineID); err != nil {
			return err
		}
		var err error
		run, err = store.CreateRun(ctx, tx, r)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return run
}

// reconcile reconciles run id with the fixture's scheduler.
func (f *fixture) reconcile(id int64) {
	f.t.Helper()
	if err := f.s.Reconcile(ctx, id); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) run(id int64) store.Run {
	f.t.Helper()
	r, err := store.RunByID(ctx, f.db, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// stages returns the stage rows of run by name.
func (f *fixture) stages(run int64) map[string]store.RunStage {
	f.t.Helper()
	rows, err := store.StagesOfRun(ctx, f.db, run)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]store.RunStage{}
	for _, st := range rows {
		out[st.Name] = st
	}
	return out
}

func (f *fixture) jobs(run int64) []store.RunJob {
	f.t.Helper()
	rows, err := store.JobsOfRun(ctx, f.db, run)
	if err != nil {
		f.t.Fatal(err)
	}
	return rows
}

func (f *fixture) dispatches(run int64) []store.Dispatch {
	f.t.Helper()
	rows, err := store.DispatchesOfRun(ctx, f.db, run)
	if err != nil {
		f.t.Fatal(err)
	}
	return rows
}

// claim marks queued dispatch id running, as an agent's claim would.
func (f *fixture) claim(id int64) {
	f.t.Helper()
	if _, err := f.db.Exec(ctx, `UPDATE dispatches SET status = 'running', claimed_at = now(),
		timeout_at = now() + make_interval(mins => timeout_minutes) WHERE id = $1 AND status = 'queued'`, id); err != nil {
		f.t.Fatal(err)
	}
}

// finish finishes dispatch id with result, as an agent's complete would.
func (f *fixture) finish(id int64, result string) {
	f.t.Helper()
	if _, err := f.db.Exec(ctx, `UPDATE dispatches SET status = 'finished', result = $2, finished_at = now(),
		started_at = coalesce(started_at, now()) WHERE id = $1 AND status <> 'finished'`, id, result); err != nil {
		f.t.Fatal(err)
	}
}

// finishAll finishes every unfinished dispatch of run with result and returns how many.
func (f *fixture) finishAll(run int64, result string) int {
	f.t.Helper()
	n := 0
	for _, d := range f.dispatches(run) {
		if d.Status != "finished" {
			f.finish(d.ID, result)
			n++
		}
	}
	return n
}

// events counts the trigger events of kind for run.
func (f *fixture) events(run int64, kind string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(ctx, "SELECT count(*) FROM trigger_events WHERE run_id = $1 AND kind = $2", run, kind).
		Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}
