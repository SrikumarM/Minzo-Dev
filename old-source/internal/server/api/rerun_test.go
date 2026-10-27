// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// rerunMatrixRows are the matrix rows of this unit's routes; matrixRows appends them (plan KTD3).
func rerunMatrixRows() []matrixRow {
	return []matrixRow{
		{"POST", "/api/runs/{id}/stages/{name}/rerun", "yyynnhyh", func(f *fixtures, _ store.User) (string, any) {
			id := finishedRun(f.e.t, f.e.pool, f.app().ID, 0, "Failed", "Skipped", "Failed", nil)
			return "/api/runs/" + itoa(id) + "/stages/Build/rerun", map[string]string{"mode": "stage"}
		}},
	}
}

// finishedRun creates a completed run of pipeline, requested by user (0: nobody), whose plan has
// stage Build with job Compile, then Deploy after it with job Ship; the stages end build and
// deploy and the run ends result. mod changes the run before it is created.
func finishedRun(t *testing.T, pool *pgxpool.Pool, pipeline, user int64, build, deploy, result string, mod func(*store.NewRun)) int64 {
	t.Helper()
	job := func(name string) *plan.Job {
		return &plan.Job{Name: name, Kind: plan.KindJob, Pool: &plan.Pool{Name: "linux"}}
	}
	p := &plan.Plan{PlanVersion: plan.Version, Stages: []*plan.Stage{
		{Name: "Build", Jobs: []*plan.Job{job("Compile")}},
		{Name: "Deploy", DependsOn: []string{"Build"}, Jobs: []*plan.Job{job("Ship")}},
	}}
	nr := store.NewRun{PipelineID: pipeline, BuildNumber: "1", Name: "run", Reason: "Manual", SourceBranch: "refs/heads/main",
		SourceSHA: strings.Repeat("a", 40), Plan: p, RequestedByUserID: user}
	if mod != nil {
		mod(&nr)
	}
	var id int64
	err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		r, err := store.CreateRun(ctx, tx, nr)
		if err != nil {
			return err
		}
		id = r.ID
		if err = store.StartRun(ctx, tx, id); err != nil {
			return err
		}
		if err = store.CreateStages(ctx, tx, id, []string{"Build", "Deploy"}); err != nil {
			return err
		}
		stages, err := store.StagesOfRun(ctx, tx, id)
		if err != nil {
			return err
		}
		ids := map[string]int64{}
		for _, s := range stages {
			ids[s.Name] = s.ID
		}
		if err = store.CreateJobs(ctx, tx, id, store.PlanJobs(p, ids)); err != nil {
			return err
		}
		jobs, err := store.JobsOfRun(ctx, tx, id)
		if err != nil {
			return err
		}
		for i, res := range []string{build, deploy} {
			stages[i].Status, stages[i].Result = "completed", &res
			jobs[i].Status, jobs[i].Result = "completed", &res
			if err = store.SetStage(ctx, tx, stages[i]); err == nil {
				err = store.SetJob(ctx, tx, jobs[i])
			}
			if err != nil {
				return err
			}
		}
		return store.FinishRun(ctx, tx, id, result)
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func rerunPath(run int64, stage string) string {
	return "/api/runs/" + itoa(run) + "/stages/" + stage + "/rerun"
}

// TestRerunRoute covers 6.2: 202 with the reopened run and the new stage attempt, the audit row,
// the default and invalid modes, and each refusal as 409 with its code.
func TestRerunRoute(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	failed := func() int64 { return finishedRun(t, e.pool, app.ID, 0, "Failed", "Skipped", "Failed", nil) }

	run := failed()
	got := e.call("POST", rerunPath(run, "Build"), nil).want(http.StatusAccepted).json() // no body: mode stage
	stage, _ := got["stage"].(map[string]any)
	if got["id"] != float64(run) || got["status"] != "running" || got["result"] != nil || got["finishedAt"] != nil ||
		stage["name"] != "Build" || stage["attempt"] != float64(2) || len(got["cascaded"].([]any)) != 1 || got["cascaded"].([]any)[0] != "Deploy" {
		t.Fatalf("answer %v", got)
	}
	a := e.audits("run.rerun")
	if len(a) != 1 || a[0].TargetType != "run" || a[0].TargetID != itoa(run) || a[0].Data["stage"] != "Build" ||
		a[0].Data["mode"] != "stage" || a[0].Data["attempt"] != float64(2) {
		t.Fatalf("audit %+v", a)
	}
	// The reopened run is running: a second rerun is refused as in progress.
	if c := e.call("POST", rerunPath(run, "Build"), nil).want(http.StatusConflict).code(); c != "rerun_in_progress" {
		t.Fatalf("code %q", c)
	}

	// The modes.
	e.call("POST", rerunPath(failed(), "Build"), map[string]string{"mode": "failed"}).want(http.StatusAccepted)
	e.call("POST", rerunPath(failed(), "Build"), map[string]string{"mode": "all"}).want(http.StatusAccepted)
	e.call("POST", rerunPath(failed(), "Build"), map[string]string{"mode": "everything"}).want(http.StatusBadRequest)
	e.call("POST", rerunPath(failed(), "Build"), map[string]any{"mode": "all", "extra": 1}).want(http.StatusBadRequest)
	if n := len(e.audits("run.rerun")); n != 3 {
		t.Fatalf("%d audit rows, a refused request must write none", n)
	}

	// The refusals, each 409 with its code, and nothing written.
	running := failed()
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET status = 'running', result = NULL WHERE id = $1", running); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		run   int64
		stage string
		mode  string
		code  string
	}{
		{"a running run", running, "Build", "stage", "run_not_finished"},
		{"a skipped stage", failed(), "Deploy", "stage", "stage_not_rerunnable"},
		{"failed mode on a stage that passed", finishedRun(t, e.pool, app.ID, 0, "Succeeded", "Succeeded", "Succeeded", nil), "Build", "failed", "no_failed_jobs"},
		{"an unauthorized fork run", finishedRun(t, e.pool, app.ID, 0, "Failed", "Skipped", "Failed",
			func(r *store.NewRun) { r.PullRequest = forkPR }), "Build", "stage", "fork_not_authorized"},
		{"an unreadable plan", finishedRun(t, e.pool, app.ID, 0, "Failed", "Skipped", "Failed", func(r *store.NewRun) { r.Plan = nil }), "Build", "stage", "plan_unavailable"},
	} {
		got := e.call("POST", rerunPath(c.run, c.stage), map[string]string{"mode": c.mode}).want(http.StatusConflict)
		if got.code() != c.code {
			t.Errorf("%s: code %q, want %s", c.name, got.code(), c.code)
		}
		if n, _ := store.RunAttempt(ctx, e.pool, c.run); n != 1 {
			t.Errorf("%s: the run moved to attempt %d", c.name, n)
		}
	}
	e.call("POST", rerunPath(failed(), "Nope"), nil).want(http.StatusNotFound)
	e.call("POST", rerunPath(failed()+1000, "Build"), nil).want(http.StatusNotFound)
	if n := len(e.audits("run.rerun")); n != 3 {
		t.Fatalf("%d audit rows after the refusals", n)
	}
}

// TestRerunOwnScope covers the Own rule: at Own a user reruns only the runs they requested, and a
// run they cannot see is not found.
func TestRerunOwnScope(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO roles (id, name) VALUES ('ops', 'Ops');
		INSERT INTO role_grants VALUES ('ops', 'pipelines.view', 'all'), ('ops', 'runs.view', 'all'), ('ops', 'runs.rerun', 'own');
		UPDATE rbac_state SET version = version + 1`); err != nil {
		t.Fatal(err)
	}
	ops := e.user("ops.wong", global("ops"))
	devTan := e.user("dev.tan", store.Assignment{Role: "own", Project: "platform"})
	as := func(u store.User, run int64) resp {
		return e.do(req{method: "POST", path: rerunPath(run, "Build"), bearer: e.token(u)})
	}
	mine := finishedRun(t, e.pool, app.ID, ops.ID, "Failed", "Skipped", "Failed", nil)
	theirs := finishedRun(t, e.pool, app.ID, devTan.ID, "Failed", "Skipped", "Failed", nil)
	if c := as(ops, theirs).want(http.StatusForbidden).code(); c != "own_scope" {
		t.Fatalf("code %q", c)
	}
	as(ops, mine).want(http.StatusAccepted)
	as(devTan, mine).want(http.StatusNotFound) // runs.view at Own: a run of someone else is not visible
	if n := len(e.audits("run.rerun")); n != 1 {
		t.Fatalf("%d audit rows", n)
	}
}

// TestRunDetailAttemptTimes: a rerun clears finishedAt, so the run detail names when the run first
// finished and when the current attempt began; the SPA times the current attempt from them.
func TestRunDetailAttemptTimes(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	run := finishedRun(t, e.pool, app.ID, 0, "Failed", "Skipped", "Failed", nil)
	before := e.call("GET", "/api/runs/"+itoa(run), nil).want(http.StatusOK).json()
	if before["finishedAt"] == nil || before["firstFinishedAt"] == nil || before["attemptStartedAt"] != nil {
		t.Fatalf("first attempt %v", before)
	}
	e.call("POST", rerunPath(run, "Build"), nil).want(http.StatusAccepted)
	after := e.call("GET", "/api/runs/"+itoa(run), nil).want(http.StatusOK).json()
	if after["finishedAt"] != nil || after["firstFinishedAt"] != before["firstFinishedAt"] || after["attemptStartedAt"] == nil {
		t.Fatalf("after a rerun %v", after)
	}
}

// TestRerunInputsGone covers TD-118: once retention purged the logs of a stage another stage reads
// from, the timeline says so on the stage that cannot be rerun and the rerun is 409 inputs_gone.
func TestRerunInputsGone(t *testing.T) {
	e, _, _ := queueEnv(t)
	app, err := store.PipelineByName(ctx, e.pool, "platform", "app")
	if err != nil {
		t.Fatal(err)
	}
	run := finishedRun(t, e.pool, app.ID, 0, "Succeeded", "Failed", "Failed", nil)
	var job int64
	if err := e.pool.QueryRow(ctx, "SELECT id FROM run_jobs WHERE run_id = $1 AND name = 'Compile'", run).Scan(&job); err != nil {
		t.Fatal(err)
	}
	d, err := store.CreateDispatch(ctx, e.pool, store.NewDispatch{PoolID: e.poolID("linux"), RunID: &run, JobID: &job})
	if err != nil {
		t.Fatal(err)
	}
	blocked := func() map[string]any {
		t.Helper()
		out := map[string]any{}
		for _, s := range e.call("GET", "/api/runs/"+itoa(run)+"/timeline", nil).want(http.StatusOK).json()["stages"].([]any) {
			st := s.(map[string]any)
			out[st["name"].(string)] = st["rerunBlocked"]
		}
		return out
	}
	if got := blocked(); got["Build"] != nil || got["Deploy"] != nil {
		t.Fatalf("nothing is purged yet: %v", got)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE dispatches SET logs_purged_at = now() WHERE id = $1", d); err != nil {
		t.Fatal(err)
	}
	got := blocked()
	if msg, _ := got["Deploy"].(string); got["Build"] != nil || !strings.Contains(msg, "Build") {
		t.Fatalf("timeline %v", got)
	}
	if r := e.call("POST", rerunPath(run, "Deploy"), nil).want(http.StatusConflict); r.code() != "inputs_gone" || !strings.Contains(r.Body.String(), "Build") {
		t.Fatalf("answer %s", r.Body)
	}
	if n, _ := store.RunAttempt(ctx, e.pool, run); n != 1 {
		t.Fatalf("run attempt %d", n)
	}
	e.call("POST", rerunPath(run, "Build"), nil).want(http.StatusAccepted)
}
