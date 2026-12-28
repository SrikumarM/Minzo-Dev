// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// attemptPlan is stage Build with job Compile, then stage Deploy after it with job Ship.
func attemptPlan() *plan.Plan {
	j := func(name string) *plan.Job {
		return &plan.Job{Name: name, Kind: plan.KindJob, Pool: &plan.Pool{Name: "linux"}}
	}
	return &plan.Plan{PlanVersion: plan.Version, Stages: []*plan.Stage{
		{Name: "Build", Jobs: []*plan.Job{j("Compile")}},
		{Name: "Deploy", DependsOn: []string{"Build"}, Jobs: []*plan.Job{j("Ship")}},
	}}
}

// completedRun creates a run of attemptPlan with Build ending build, Deploy ending deploy, and the
// run completed with result, the way the scheduler leaves one.
func completedRun(t *testing.T, pool *pgxpool.Pool, mod func(*store.NewRun), build, deploy, result string) store.Run {
	t.Helper()
	pl, err := store.PipelineByName(ctx, pool, "platform", "app")
	if errors.Is(err, store.ErrNotFound) {
		pl = runPipeline(t, pool)
	}
	nr := store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main", Plan: attemptPlan()}
	if mod != nil {
		mod(&nr)
	}
	run, err := createRun(t, pool, nr)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error {
		if err := store.StartRun(ctx, tx, run.ID); err != nil {
			return err
		}
		if err := store.CreateStages(ctx, tx, run.ID, []string{"Build", "Deploy"}); err != nil {
			return err
		}
		stages, err := store.StagesOfRun(ctx, tx, run.ID)
		if err != nil {
			return err
		}
		ids := map[string]int64{}
		for _, s := range stages {
			ids[s.Name] = s.ID
		}
		if err := store.CreateJobs(ctx, tx, run.ID, store.PlanJobs(attemptPlan(), ids)); err != nil {
			return err
		}
		for i, res := range []string{build, deploy} {
			stages[i].Status, stages[i].Result = "completed", &res
			if err := store.SetStage(ctx, tx, stages[i]); err != nil {
				return err
			}
		}
		jobs, err := store.JobsOfRun(ctx, tx, run.ID)
		if err != nil {
			return err
		}
		for i, res := range []string{build, deploy} {
			jobs[i].Status, jobs[i].Result = "completed", &res
			if err := store.SetJob(ctx, tx, jobs[i]); err != nil {
				return err
			}
		}
		return store.FinishRun(ctx, tx, run.ID, result)
	}); err != nil {
		t.Fatal(err)
	}
	return run
}

func rerun(pool *pgxpool.Pool, run int64, stage, mode string) (res store.RerunResult, err error) {
	err = store.InTx(ctx, pool, func(tx pgx.Tx) (err error) { res, err = store.RerunStage(ctx, tx, run, stage, mode); return err })
	return res, err
}

// TestRerunStagePreconditions covers 6.2: every refusal carries its code and writes nothing.
func TestRerunStagePreconditions(t *testing.T) {
	pool := storetest.New(t)
	failed := completedRun(t, pool, nil, "Failed", "Skipped", "Failed")
	passed := completedRun(t, pool, nil, "Succeeded", "Succeeded", "Succeeded")
	running := completedRun(t, pool, nil, "Failed", "Skipped", "Failed")
	if _, err := pool.Exec(ctx, "UPDATE runs SET status = 'running', result = NULL WHERE id = $1", running.ID); err != nil {
		t.Fatal(err)
	}
	noPlan := completedRun(t, pool, func(r *store.NewRun) { r.Plan = nil }, "Failed", "Skipped", "Failed")
	fork := completedRun(t, pool, func(r *store.NewRun) { r.PullRequest = map[string]any{"number": 7, "isFork": true} }, "Failed", "Skipped", "Failed")

	for _, c := range []struct {
		name  string
		run   int64
		stage string
		mode  string
		code  string // "": it works
	}{
		{"a running run", running.ID, "Build", "stage", "run_not_finished"},
		{"a skipped stage", failed.ID, "Deploy", "stage", "stage_not_rerunnable"},
		{"failed mode without a failed job", passed.ID, "Build", "failed", "no_failed_jobs"},
		{"an unauthorized fork run", fork.ID, "Build", "stage", "fork_not_authorized"},
		{"an unreadable plan", noPlan.ID, "Build", "stage", "plan_unavailable"},
		{"a stage the run lacks", failed.ID, "Nope", "stage", "not_found"},
		{"a failed stage", failed.ID, "Build", "failed", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := rerun(pool, c.run, c.stage, c.mode)
			var re *store.RerunError
			switch {
			case c.code == "" && err != nil:
				t.Fatal(err)
			case c.code == "not_found" && !errors.Is(err, store.ErrNotFound):
				t.Fatalf("err %v, want ErrNotFound", err)
			case c.code != "" && c.code != "not_found" && (!errors.As(err, &re) || re.Code != c.code):
				t.Fatalf("err %v, want code %s", err, c.code)
			}
			if c.code != "" {
				if n, _ := store.RunAttempt(ctx, pool, c.run); n != 1 {
					t.Fatalf("a refused rerun moved the run to attempt %d", n)
				}
				if all, _ := store.StagesOfRunAll(ctx, pool, c.run); len(all) != 2 {
					t.Fatalf("a refused rerun wrote %d stage rows", len(all))
				}
			}
		})
	}

	// A second rerun of a reopened run is refused as in progress.
	_, err := rerun(pool, failed.ID, "Build", "stage")
	var re *store.RerunError
	if !errors.As(err, &re) || re.Code != "rerun_in_progress" {
		t.Fatalf("second rerun: %v", err)
	}
}

// TestRerunStageRows covers 6.2 steps 1 to 4: the rows of attempt 2, what stays, what is carried.
func TestRerunStageRows(t *testing.T) {
	pool := storetest.New(t)
	run := completedRun(t, pool, nil, "Failed", "Skipped", "Failed")
	if _, err := pool.Exec(ctx, "UPDATE runs SET reconcile_failures = 5 WHERE id = $1", run.ID); err != nil {
		t.Fatal(err)
	}
	res, err := rerun(pool, run.ID, "Build", "all")
	if err != nil || res.StageAttempt != 2 || res.RunAttempt != 2 || !slices.Equal(res.Cascaded, []string{"Deploy"}) {
		t.Fatalf("%+v, %v", res, err)
	}
	stages, _ := store.StagesOfRun(ctx, pool, run.ID)
	jobs, _ := store.JobsOfRun(ctx, pool, run.ID)
	if len(stages) != 2 || len(jobs) != 2 {
		t.Fatalf("current rows %+v %+v", stages, jobs)
	}
	for _, s := range stages {
		if s.Attempt != 2 || s.Status != "pending" || s.Result != nil || s.SupersededAt != nil {
			t.Errorf("stage %+v", s)
		}
	}
	for _, j := range jobs {
		if j.Attempt != 2 || j.Status != "pending" || j.CarriedFromJobID != nil {
			t.Errorf("job %+v", j)
		}
	}
	allStages, _ := store.StagesOfRunAll(ctx, pool, run.ID)
	allJobs, _ := store.JobsOfRunAll(ctx, pool, run.ID)
	if len(allStages) != 4 || len(allJobs) != 4 || allStages[0].SupersededAt == nil || allJobs[0].SupersededAt == nil {
		t.Fatalf("history %+v %+v", allStages, allJobs)
	}
	var audit int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM runs WHERE id = $1 AND status = 'running' AND attempt = 2 AND first_finished_at IS NOT NULL AND status_stale AND reconcile_failures = 0", run.ID).Scan(&audit); err != nil || audit != 1 {
		t.Fatalf("run not reopened: %d, %v", audit, err)
	}
}

// TestArtifactsPerAttempt covers 6.3: a rerun Build publishes the same name again; resolve and
// download pick the newest attempt; a second publish inside one attempt is still refused.
func TestArtifactsPerAttempt(t *testing.T) {
	pool := storetest.New(t)
	run := completedRun(t, pool, nil, "Failed", "Skipped", "Failed")
	at := func(attempt int, hook string) store.JobKey {
		t.Helper()
		k := reporting(t, pool, &run.ID, 1)
		if _, err := pool.Exec(ctx, `UPDATE dispatches SET hook = $4, job_id = (SELECT j.id FROM run_jobs j JOIN run_stages s ON s.id = j.stage_id
			WHERE j.run_id = $2 AND j.name = 'Compile' AND s.attempt = $3) WHERE id = $1`, k.Dispatch, run.ID, attempt, hook); err != nil {
			t.Fatal(err)
		}
		return k
	}
	first := at(1, "job")
	publish(t, pool, first, "drop", sha1, 10)
	if _, err := rerun(pool, run.ID, "Build", "stage"); err != nil {
		t.Fatal(err)
	}
	second, third := at(2, "job"), at(2, "on_failure")
	publish(t, pool, second, "Drop", sha2, 20) // a new attempt may publish the name again, in any case

	arts, err := store.RunArtifacts(ctx, pool, run.ID)
	if err != nil || len(arts) != 1 || arts[0].Attempt != 2 || arts[0].SHA256 != sha2 || arts[0].Stage != "Build" {
		t.Fatalf("artifacts %+v, %v", arts, err)
	}
	if a, err := store.RunArtifact(ctx, pool, run.ID, "DROP"); err != nil || a.Attempt != 2 || a.SHA256 != sha2 {
		t.Fatalf("artifact %+v, %v", a, err)
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM artifacts WHERE run_id = $1", run.ID).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("%d rows, %v: both attempts stay", rows, err)
	}

	// Inside attempt 2 the name is taken, for the mark and for the commit.
	var p *store.Published
	if err := store.MarkUpload(ctx, pool, third, "drop", artifactKey(third, "drop"), 1); !errors.As(err, &p) || p.CommittedBy != second.Dispatch {
		t.Fatalf("mark inside the attempt: %v", err)
	}
	if _, err := store.CommitArtifact(ctx, pool, third, store.NewArtifact{Name: "drop", ObjectKey: artifactKey(third, "drop"), SHA256: sha1, Size: 1}); !errors.As(err, &p) {
		t.Fatalf("commit inside the attempt: %v", err)
	}
}

// TestRerunRefusedWhenInputsAreGone covers TD-118: a stage that reads from a stage whose logs and
// variables were purged, or whose artifact was pruned, is refused with inputs_gone and writes
// nothing; the stage that holds the lost inputs can still be rerun, and RerunBlocks names the same.
func TestRerunRefusedWhenInputsAreGone(t *testing.T) {
	pool := storetest.New(t)
	build := func(run store.Run) store.JobKey { // a dispatch of Build's job
		k := reporting(t, pool, &run.ID, 1)
		if _, err := pool.Exec(ctx, `UPDATE dispatches SET job_id = (SELECT j.id FROM run_jobs j WHERE j.run_id = $2 AND j.name = 'Compile') WHERE id = $1`,
			k.Dispatch, run.ID); err != nil {
			t.Fatal(err)
		}
		return k
	}
	blocks := func(run store.Run) map[string]string {
		t.Helper()
		stages, _ := store.StagesOfRun(ctx, pool, run.ID)
		got, err := store.RerunBlocks(ctx, pool, run.ID, attemptPlan(), stages)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	refused := func(run store.Run, stage string) {
		t.Helper()
		_, err := rerun(pool, run.ID, stage, "stage")
		var re *store.RerunError
		if !errors.As(err, &re) || re.Code != "inputs_gone" || !strings.Contains(re.Msg, "Build") {
			t.Fatalf("rerun of %s: %v", stage, err)
		}
		if n, _ := store.RunAttempt(ctx, pool, run.ID); n != 1 {
			t.Fatalf("a refused rerun moved the run to attempt %d", n)
		}
	}

	// Logs and variables purged.
	purged := completedRun(t, pool, nil, "Succeeded", "Failed", "Failed")
	k := build(purged)
	if got := blocks(purged); len(got) != 0 {
		t.Fatalf("nothing is gone yet: %v", got)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatches SET logs_purged_at = now() WHERE id = $1", k.Dispatch); err != nil {
		t.Fatal(err)
	}
	if got := blocks(purged); len(got) != 1 || got["Deploy"] == "" || got["Build"] != "" {
		t.Fatalf("blocks %v", got)
	}
	refused(purged, "Deploy")
	if _, err := rerun(pool, purged.ID, "Build", "stage"); err != nil {
		t.Fatalf("Build holds the lost inputs, not reads them: %v", err)
	}

	// An artifact of Build pruned.
	pruned := completedRun(t, pool, nil, "Succeeded", "Failed", "Failed")
	publish(t, pool, build(pruned), "drop", sha1, 10)
	if _, err := rerun(pool, pruned.ID, "Deploy", "stage"); err != nil { // not pruned yet: it works
		t.Fatalf("before pruning: %v", err)
	}
	again := completedRun(t, pool, nil, "Succeeded", "Failed", "Failed")
	publish(t, pool, build(again), "drop", sha1, 10)
	if err := store.InTx(ctx, pool, func(tx pgx.Tx) error { _, err := store.PruneRun(ctx, tx, again.ID); return err }); err != nil {
		t.Fatal(err)
	}
	if got := blocks(again); got["Deploy"] == "" {
		t.Fatalf("a pruned artifact is not seen: %v", got)
	}
	refused(again, "Deploy")
}

// TestRerunRefusedWhenTaskDeleted: a completed run's plugin task version may be deleted, and a
// rerun of a stage that runs it is then refused with task_deleted, while a stage that does not still
// reruns; a reopened run holds its versions against a delete.
func TestRerunRefusedWhenTaskDeleted(t *testing.T) {
	pool := storetest.New(t)
	putPluginTask(t, pool, "WebhookNotify", 1, 0, 0)
	putPluginTask(t, pool, "WebhookNotify", 1, 2, 0)
	pinning := func(version string) func(*store.NewRun) {
		return func(r *store.NewRun) {
			p := attemptPlan()
			p.Stages[1].Jobs[0].Steps = []*plan.Step{{Task: "WebhookNotify", Major: 1, Version: version, TaskID: taskID}}
			r.Plan = p
		}
	}
	held := completedRun(t, pool, pinning("1.2.0"), "Succeeded", "Failed", "Failed")
	if _, err := rerun(pool, held.ID, "Deploy", "stage"); err != nil {
		t.Fatalf("rerun with the version imported: %v", err)
	}
	if _, _, err := deletePluginTasks(pool, "1.2.0"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("delete of a version a reopened run pins: %v", err)
	}

	lost := completedRun(t, pool, pinning("1.0.0"), "Succeeded", "Failed", "Failed")
	if _, _, err := deletePluginTasks(pool, "1.0.0"); err != nil {
		t.Fatalf("delete of a version only a completed run pins: %v", err)
	}
	_, err := rerun(pool, lost.ID, "Deploy", "stage")
	var re *store.RerunError
	if !errors.As(err, &re) || re.Code != "task_deleted" || !strings.Contains(re.Msg, "version 1.0.0 of task WebhookNotify") {
		t.Fatalf("rerun of Deploy: %v", err)
	}
	if n, _ := store.RunAttempt(ctx, pool, lost.ID); n != 1 {
		t.Fatalf("a refused rerun moved the run to attempt %d", n)
	}
	if _, err := rerun(pool, lost.ID, "Build", "stage"); err != nil {
		t.Fatalf("Build runs no deleted task: %v", err)
	}
}
