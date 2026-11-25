// SPDX-License-Identifier: Apache-2.0

package runs

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/server/gitprovider"
	"minzo.dev/minzo/internal/server/store"
)

const batched = "trigger:\n  batch: true\n" + minimal

// TestBatch covers R24: with batch: true a push to a branch that has an unfinished CI run starts no
// run, and when that run finishes one BatchedCI run of the branch's newest commit starts. Finishing
// that run with no newer push starts none.
func TestBatch(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")
	push := func(msg string) string {
		sha := repo.Commit("main", msg, map[string]string{"pipeline.yml": batched})
		f.push(pl.RepositoryID, "refs/heads/main", sha)
		drain(t, w)
		return sha
	}
	a := push("a")
	push("b")
	c := push("c")
	first := f.runsOf(pl.ID)
	if s := summary(first); s != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued", a) {
		t.Fatalf("before the run finished: %s", s)
	}
	f.finish(first[0].ID, "Succeeded")
	drain(t, w)
	got := f.runsOf(pl.ID)
	if s := summary(got); s != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s Succeeded, BatchedCI@refs/heads/main@%.7s queued", a, c) {
		t.Fatalf("after the run finished: %s", s)
	}
	f.finish(got[1].ID, "Failed")
	drain(t, w)
	if n := len(f.runsOf(pl.ID)); n != 2 {
		t.Fatalf("finishing the batch with no newer push: %s", summary(f.runsOf(pl.ID)))
	}
}

// TestBatchRace covers KTD12: the worker of a batched push holds the pipeline lock, having seen the
// branch's CI run finished, while that run's run_finished event is handled. Exactly one run of the
// newest commit results.
func TestBatchRace(t *testing.T) {
	f := newFixture(t)
	w, w2 := f.worker(), f.worker()
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")
	f.push(pl.RepositoryID, "refs/heads/main", repo.Commit("main", "a", map[string]string{"pipeline.yml": batched}))
	drain(t, w)
	b := repo.Commit("main", "b", map[string]string{"pipeline.yml": batched})
	f.push(pl.RepositoryID, "refs/heads/main", b) // its ref event waits in the queue
	f.finish(f.runsOf(pl.ID)[0].ID, "Succeeded")  // queued after it

	released := make(chan struct{})
	w.created = func(store.Run) {
		w.created = nil
		go func() {
			defer close(released)
			if _, err := w2.once(ctx); err != nil {
				t.Error(err)
			}
		}()
		// Keep the run's transaction open until the release waits for the pipeline lock, or is done.
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			select {
			case <-released:
				return
			default:
			}
			var waiting bool
			if err := f.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database()
				AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil || waiting {
				return
			}
		}
		t.Error("the release neither waited for the pipeline lock nor finished")
	}
	drain(t, w)
	<-released
	drain(t, w)
	n := 0
	for _, r := range f.runsOf(pl.ID) {
		if r.SourceSHA == b {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d runs of the newest commit: %s", n, summary(f.runsOf(pl.ID)))
	}
}

// TestPipelineTriggers covers R25, AS9 and AS15: a Succeeded run starts a ResourceTrigger run of each
// pipeline whose pipeline resource triggers on it, pinned to that run. One on another repository
// builds its default-branch head, one on the source's repository the run's commit. A trigger with
// tags, and a Failed run, start none.
func TestPipelineTriggers(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	appHead := f.host.Repo(t, "team/app").Commit("main", "app", map[string]string{"pipeline.yml": minimal,
		"smoke.yml": "resources:\n  pipelines:\n    - pipeline: build\n      source: APP\n      trigger: true\n" + minimal})
	deployHead := f.host.Repo(t, "team/deploy").Commit("main", "deploy", map[string]string{
		"pipeline.yml": "resources:\n  pipelines:\n    - pipeline: build\n      source: app\n      trigger:\n        branches: [main]\n" + minimal,
		"mixed.yml":    "resources:\n  pipelines:\n    - pipeline: build\n      source: app\n      project: PLATFORM\n      trigger: true\n" + minimal,
		"tagged.yml":   "resources:\n  pipelines:\n    - pipeline: build\n      source: app\n      trigger:\n        tags: [prod]\n" + minimal})
	app := f.pipelineAt("app", "team/app.git", "pipeline.yml")
	smoke := f.pipelineAt("smoke", "team/app.git", "smoke.yml")
	deploy := f.pipelineAt("deploy", "team/deploy.git", "pipeline.yml")
	tagged := f.pipelineAt("tagged", "team/deploy.git", "tagged.yml")
	mixed := f.pipelineAt("mixed", "team/deploy.git", "mixed.yml") // names the project in capitals
	f.refresh(w, smoke, deploy, tagged, mixed)

	finished := func(result string) int64 {
		var run store.Run
		if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
			if run, err = store.CreateRun(ctx, tx, store.NewRun{PipelineID: app.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
				SourceSHA: appHead, Result: result}); err != nil {
				return err
			}
			return Finished(ctx, tx, run.ID)
		}); err != nil {
			t.Fatal(err)
		}
		drain(t, w)
		return run.ID
	}
	src := finished("Succeeded")
	finished("Failed")
	// A redeploy run of src, Succeeded, starts nothing (R29).
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		run, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: app.ID, Reason: "Redeploy", SourceBranch: "refs/heads/main",
			SourceSHA: appHead, Result: "Succeeded", RedeployOfRunID: src})
		if err != nil {
			return err
		}
		return Finished(ctx, tx, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	drain(t, w)

	for _, tc := range []struct {
		pl   store.Pipeline
		want string
		self entry
	}{
		{deploy, fmt.Sprintf("ResourceTrigger@refs/heads/main@%.7s queued", deployHead), entry{Repository: deploy.RepositoryID, SHA: deployHead, Ref: "refs/heads/main"}},
		{smoke, fmt.Sprintf("ResourceTrigger@refs/heads/main@%.7s queued", appHead), entry{Repository: app.RepositoryID, SHA: appHead, Ref: "refs/heads/main"}},
		{tagged, "", entry{}},
		{mixed, fmt.Sprintf("ResourceTrigger@refs/heads/main@%.7s queued", deployHead), entry{Repository: mixed.RepositoryID, SHA: deployHead, Ref: "refs/heads/main"}},
	} {
		got := f.runsOf(tc.pl.ID)
		if s := summary(got); s != tc.want {
			t.Fatalf("%s: runs %s", tc.pl.Name, s)
		}
		if len(got) == 0 {
			continue
		}
		if res := resourcesOf(t, got[0]); res["build"] != (entry{Pipeline: app.ID, Run: src}) || res["self"] != tc.self {
			t.Fatalf("%s: resources %+v", tc.pl.Name, res)
		}
	}
}

// TestPipelineTriggerCrossProjectRefused covers F26: a pipeline trigger that names another project
// starts no run, so finishing that project's run cannot disclose its existence, id, result or stages
// to whoever controls the triggered pipeline's file.
func TestPipelineTriggerCrossProjectRefused(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	// A pipeline in platform triggers on 'finance/secret', a project the file's author cannot see.
	f.host.Repo(t, "team/watcher").Commit("main", "w", map[string]string{
		"pipeline.yml": "resources:\n  pipelines:\n    - pipeline: build\n      source: secret\n      project: finance\n      trigger: true\n" + minimal})
	watcher := f.pipelineAt("watcher", "team/watcher.git", "pipeline.yml")
	f.refresh(w, watcher)

	// The source pipeline 'secret' lives in another project, finance.
	if _, err := store.CreateProject(ctx, f.pool, "finance"); err != nil {
		t.Fatal(err)
	}
	fc, err := store.CreateConnection(ctx, f.pool, store.Connection{Project: "finance", Name: "repos", Kind: gitprovider.GenericGit,
		URL: f.host.URL, Auth: gitprovider.SealAuth(f.c.Sealer, gitprovider.Auth{}), TriggerMode: "webhook", PollIntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	fr, err := store.UpsertRepository(ctx, f.pool, fc.ID, "team/secret.git")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := store.CreatePipeline(ctx, f.pool, store.NewPipeline{Project: "finance", Name: "secret", RepositoryID: fr.ID,
		DefaultBranch: "main", YAMLPath: "pipeline.yml"})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		run, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: secret.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
			SourceSHA: "0000000000000000000000000000000000000000", Result: "Succeeded"})
		if err != nil {
			return err
		}
		return Finished(ctx, tx, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	if got := f.runsOf(watcher.ID); len(got) != 0 {
		t.Fatalf("a cross-project trigger started %d run(s): %s", len(got), summary(got))
	}
}

// TestPipelineTriggerMissingFile covers R27 for pipeline triggers: a Succeeded run starts no run of a
// pipeline whose file is missing at the commit it would build, the run's commit on the same
// repository or the default-branch head of another.
func TestPipelineTriggerMissingFile(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	const file = "resources:\n  pipelines:\n    - pipeline: build\n      source: app\n      trigger: true\n" + minimal
	appRepo := f.host.Repo(t, "team/app")
	old := appRepo.Commit("main", "app", map[string]string{"pipeline.yml": minimal})
	appRepo.Commit("main", "smoke", map[string]string{"smoke.yml": file})
	deployRepo := f.host.Repo(t, "team/deploy")
	deployRepo.Commit("main", "deploy", map[string]string{"pipeline.yml": file})
	app := f.pipelineAt("app", "team/app.git", "pipeline.yml")
	smoke := f.pipelineAt("smoke", "team/app.git", "smoke.yml")
	deploy := f.pipelineAt("deploy", "team/deploy.git", "pipeline.yml")
	f.refresh(w, smoke, deploy)
	for _, pl := range []store.Pipeline{smoke, deploy} {
		if _, r := f.rulesOf(pl.ID); len(r.Pipelines) != 1 {
			t.Fatalf("%s: rules %+v", pl.Name, r)
		}
	}
	deployRepo.SetRef("refs/heads/main", deployRepo.Commit("empty", "no file", map[string]string{"README.md": "gone"}))

	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		run, err := store.CreateRun(ctx, tx, store.NewRun{PipelineID: app.ID, Reason: "Manual", SourceBranch: "refs/heads/main",
			SourceSHA: old, Result: "Succeeded"})
		if err != nil {
			return err
		}
		return Finished(ctx, tx, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	for _, pl := range []store.Pipeline{smoke, deploy} {
		if got := summary(f.runsOf(pl.ID)); got != "" {
			t.Fatalf("%s: runs %s", pl.Name, got)
		}
	}
}

// TestBatchManualWait covers AS1 and KTD14: a batched push behind a CI run whose last stage waits
// for a person starts its BatchedCI run once that run waits, with nobody starting the stage.
func TestBatchManualWait(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	repo := f.host.Repo(t, "team/app")
	pl := f.pipeline(f.conn, "app", "team/app.git")
	push := func(msg string) string {
		sha := repo.Commit("main", msg, map[string]string{"pipeline.yml": batched})
		f.push(pl.RepositoryID, "refs/heads/main", sha)
		drain(t, w)
		return sha
	}
	a := push("a")
	b := push("b")
	first := f.runsOf(pl.ID)
	if s := summary(first); s != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued", a) {
		t.Fatalf("before the run waited: %s", s)
	}
	// What the scheduler does when the run's only unfinished work is its manual stage.
	if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) error {
		if err := store.StartRun(ctx, tx, first[0].ID); err != nil {
			return err
		}
		if err := store.SetRunWaiting(ctx, tx, first[0].ID, "manual"); err != nil {
			return err
		}
		_, err := store.QueueEvent(ctx, tx, store.NewEvent{Kind: "run_waiting", RunID: first[0].ID})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	drain(t, w)
	got := f.runsOf(pl.ID)
	if s := summary(got); s != fmt.Sprintf("IndividualCI@refs/heads/main@%.7s queued, BatchedCI@refs/heads/main@%.7s queued", a, b) ||
		got[0].Status != "running" {
		t.Fatalf("after the run waited: %s, first %s", s, got[0].Status)
	}
}

// TestStagesTrigger covers AE14, R39, R52 and KTD18. A pipeline trigger with stages: [build]
// starts its run when an upstream run ends Failed with its Build stage Succeeded, and not when
// Build failed; stage names compare without case. A trigger without stages needs a Succeeded run.
// A Succeeded pull request run starts no run of either.
func TestStagesTrigger(t *testing.T) {
	f := newFixture(t)
	w := f.worker()
	const resource = "resources:\n  pipelines:\n    - pipeline: build\n      source: app\n      trigger:"
	head := f.host.Repo(t, "team/app").Commit("main", "app", map[string]string{"pipeline.yml": minimal,
		"staged.yml": resource + "\n        stages: [build]\n" + minimal, "plain.yml": resource + " true\n" + minimal})
	app := f.pipelineAt("app", "team/app.git", "pipeline.yml")
	staged := f.pipelineAt("staged", "team/app.git", "staged.yml")
	plain := f.pipelineAt("plain", "team/app.git", "plain.yml")
	f.refresh(w, staged, plain)
	// finished ends a run of app with result, its stages Build and Deploy ending build and deploy.
	finished := func(pull bool, result, build, deploy string) int64 {
		t.Helper()
		var run store.Run
		if err := store.InTx(ctx, f.pool, func(tx pgx.Tx) (err error) {
			r := store.NewRun{PipelineID: app.ID, Reason: "IndividualCI", SourceBranch: "refs/heads/main", SourceSHA: head,
				Plan: map[string]any{}}
			if pull {
				r.Reason, r.SourceBranch, r.PullRequest = "PullRequest", "refs/pull/7/head", map[string]any{"number": 7}
			}
			if run, err = store.CreateRun(ctx, tx, r); err != nil {
				return err
			}
			if err = store.CreateStages(ctx, tx, run.ID, []string{"Build", "Deploy"}); err != nil {
				return err
			}
			stages, err := store.StagesOfRun(ctx, tx, run.ID)
			if err != nil {
				return err
			}
			for i, res := range []string{build, deploy} {
				stages[i].Status, stages[i].Result = "completed", &res
				if err = store.SetStage(ctx, tx, stages[i]); err != nil {
					return err
				}
			}
			if err = store.FinishRun(ctx, tx, run.ID, result); err != nil {
				return err
			}
			return Finished(ctx, tx, run.ID)
		}); err != nil {
			t.Fatal(err)
		}
		drain(t, w)
		return run.ID
	}
	src := finished(false, "Failed", "Succeeded", "Failed")
	finished(false, "Failed", "Failed", "Skipped")
	finished(true, "Succeeded", "Succeeded", "Succeeded")

	got := f.runsOf(staged.ID)
	if s := summary(got); s != fmt.Sprintf("ResourceTrigger@refs/heads/main@%.7s queued", head) {
		t.Fatalf("staged: runs %s", s)
	}
	if res := resourcesOf(t, got[0]); res["build"] != (entry{Pipeline: app.ID, Run: src}) {
		t.Fatalf("staged: resources %+v", res)
	}
	if s := summary(f.runsOf(plain.ID)); s != "" {
		t.Fatalf("plain: runs %s", s)
	}
}
