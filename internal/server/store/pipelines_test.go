// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
	"github.com/jackc/pgx/v5"
)

// mustPipeline registers p, on branch main with pipeline.yml and its name as status name unless
// p says otherwise.
func mustPipeline(t *testing.T, db store.DB, p store.NewPipeline) store.Pipeline {
	t.Helper()
	if p.DefaultBranch == "" {
		p.DefaultBranch = "main"
	}
	if p.YAMLPath == "" {
		p.YAMLPath = "pipeline.yml"
	}
	if p.StatusName == "" {
		p.StatusName = p.Name
	}
	got, err := store.CreatePipeline(ctx, db, p)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func newPipeline(project, name string, repo int64, status string) store.NewPipeline {
	return store.NewPipeline{Project: project, Name: name, RepositoryID: repo, DefaultBranch: "main",
		YAMLPath: "pipeline.yml", StatusName: status}
}

func TestCreatePipeline(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://Git.Example", "webhook")
	r := mustRepository(t, pool, c.ID, "platform/app")
	p := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "App", RepositoryID: r.ID,
		Variables: map[string]string{"appTier": "web"}})
	if p.Connection != "repos" || p.Repo != "platform/app" || p.DefaultBranch != "main" || p.StatusName != "App" ||
		p.Variables["appTier"] != "web" || p.Project != "platform" {
		t.Fatalf("created %+v", p)
	}
	if _, err := store.CreatePipeline(ctx, pool, newPipeline("platform", "app", r.ID, "other")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("name in another case: err = %v", err)
	}
	mustConnection(t, pool, "payments", "repos", "github", "https://git.example", "webhook")
	if _, err := store.CreatePipeline(ctx, pool, newPipeline("payments", "x", r.ID, "x")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("repository of another project: err = %v", err)
	}

	// The same host repository through another project's connection: the status name collides on a
	// reporting kind, in any case of host, path or name.
	other := mustConnection(t, pool, "payments", "gh", "github", "https://git.example/", "webhook")
	otherRepo := mustRepository(t, pool, other.ID, "Platform/App")
	if _, err := store.CreatePipeline(ctx, pool, newPipeline("payments", "app", otherRepo.ID, "APP")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("status name on the same host repository: err = %v", err)
	}
	mustPipeline(t, pool, newPipeline("payments", "app", otherRepo.ID, "app-payments"))

	// generic-git reports no status, so it never collides.
	gg := mustConnection(t, pool, "payments", "gg", "generic-git", "https://git.example", "webhook")
	ggRepo := mustRepository(t, pool, gg.ID, "platform/app")
	mustPipeline(t, pool, newPipeline("payments", "gg-1", ggRepo.ID, "App"))
	mustPipeline(t, pool, newPipeline("payments", "gg-2", ggRepo.ID, "App"))

	if ps, err := store.ListPipelines(ctx, pool, "payments", store.Visibility{Global: "all"}, 0, 10); err != nil || len(ps) != 3 {
		t.Fatalf("payments pipelines %+v, %v", ps, err)
	}
}

func TestPipelineByName(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	p := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "Orders-API", RepositoryID: mustRepository(t, pool, c.ID, "platform/app").ID})
	mustProject(t, pool, "payments")
	if got, err := store.PipelineByName(ctx, pool, "platform", "orders-api"); err != nil || got.ID != p.ID {
		t.Fatalf("by name in another case: %+v, %v", got, err)
	}
	if _, err := store.PipelineByName(ctx, pool, "payments", "Orders-API"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another project: err = %v", err)
	}
}

// TestLockPipelineLetsReferencesIn covers KTD15: while run creation holds the pipeline lock, an
// insert that only references the pipeline, such as a counter row, does not wait for it.
func TestLockPipelineLetsReferencesIn(t *testing.T) {
	pool := storetest.New(t)
	p := runPipeline(t, pool)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := store.LockPipeline(ctx, tx, p.ID); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := pool.Exec(wait, "INSERT INTO pipeline_counters (pipeline_id, prefix, value) VALUES ($1, 'v', 1)", p.ID); err != nil {
		t.Fatalf("insert referencing the locked pipeline: %v", err)
	}
	// Another run creation still waits for the lock.
	second, cancel2 := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel2()
	if err := store.InTx(second, pool, func(tx pgx.Tx) error {
		_, err := store.LockPipeline(second, tx, p.ID)
		return err
	}); err == nil {
		t.Fatal("a second LockPipeline did not wait")
	}
}

func TestRules(t *testing.T) {
	pool := storetest.New(t)
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	app := mustRepository(t, pool, c.ID, "platform/app")
	lib := mustRepository(t, pool, c.ID, "platform/lib")
	p := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: app.ID})
	q := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "lib", RepositoryID: lib.ID})

	if r, err := store.RulesOf(ctx, pool, p.ID); err != nil || r.SHA != "" || r.Rules != nil {
		t.Fatalf("never read: %+v, %v", r, err)
	}
	if err := store.SetRules(ctx, pool, p.ID, "a", map[string]any{"schedules": []string{"0 2 * * *"}}, []int64{lib.ID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRulesError(ctx, pool, p.ID, "b", "pipeline.yml:3:1: bad"); err != nil {
		t.Fatal(err)
	}
	r, err := store.RulesOf(ctx, pool, p.ID)
	var rules map[string][]string
	if err != nil || json.Unmarshal(r.Rules, &rules) != nil || rules["schedules"][0] != "0 2 * * *" || r.SHA != "b" ||
		r.Error != "pipeline.yml:3:1: bad" || len(r.RepositoryIDs) != 1 {
		t.Fatalf("after a failed read: %+v, %v", r, err)
	}
	if got, _ := store.PipelineByID(ctx, pool, p.ID); got.RulesError != r.Error {
		t.Fatalf("pipeline shows rules error %q", got.RulesError)
	}
	all, err := store.ListRules(ctx, pool)
	if err != nil || len(all) != 1 || all[0].PipelineID != p.ID {
		t.Fatalf("all rules %+v, %v", all, err)
	}

	// A change of lib concerns lib's own pipeline and the one whose repository trigger names it.
	ps, err := store.PipelinesForRepository(ctx, pool, lib.ID)
	if err != nil || len(ps) != 2 || ps[0].ID != p.ID || ps[1].ID != q.ID {
		t.Fatalf("pipelines for lib %+v, %v", ps, err)
	}
	if ps, _ := store.PipelinesForRepository(ctx, pool, app.ID); len(ps) != 1 || ps[0].ID != p.ID {
		t.Fatalf("pipelines for app %+v", ps)
	}
}

// TestFailingPipelines covers R36, AE3 and KTD11: a pipeline fails when its newest counted run on
// its default branch failed. Redeploys, Canceled runs, runs on other branches and runs a check
// stopped do not count; a compile failure does, and SucceededWithIssues passes. The failure
// streak runs back to the newest counted non-failure. LastRuns gives each pipeline's newest run. A
// caller who sees only their own pipelines and runs gets only those (plan R18).
func TestFailingPipelines(t *testing.T) {
	pool := storetest.New(t)
	all := store.Visibility{Global: "all"}
	c := mustConnection(t, pool, "platform", "repos", "github", "https://git.example", "webhook")
	repo := mustRepository(t, pool, c.ID, "platform/app").ID
	pipeline := func(name, branch string) store.Pipeline {
		return mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: name, RepositoryID: repo, DefaultBranch: branch})
	}
	// run completes a run of p on branch with result. A planned run gets stage Build with job
	// Compile ending jobResult; a run with no plan is a compile failure.
	run := func(p store.Pipeline, branch, result string, planned bool, jobResult string, redeployOf int64) store.Run {
		t.Helper()
		nr := store.NewRun{PipelineID: p.ID, Reason: "Manual", SourceBranch: branch, Result: result, RedeployOfRunID: redeployOf}
		if planned {
			nr.Plan = map[string]any{"stages": []any{}}
		}
		if redeployOf != 0 {
			nr.Reason = "Redeploy"
		}
		r, err := createRun(t, pool, nr)
		if err != nil {
			t.Fatal(err)
		}
		if planned {
			if err := store.CreateStages(ctx, pool, r.ID, []string{"Build"}); err != nil {
				t.Fatal(err)
			}
			st, err := store.StagesOfRun(ctx, pool, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.CreateJobs(ctx, pool, r.ID, []store.NewJob{{StageID: st[0].ID, Name: "Compile", Position: 1, Total: 1,
				Kind: "job"}}); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE run_stages SET status = 'completed', result = $2 WHERE run_id = $1`, r.ID, result); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE run_jobs SET status = 'completed', result = $2 WHERE run_id = $1`, r.ID, jobResult); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	const main = "refs/heads/main"

	// AE3: a succeeded redeploy after a failed run leaves the pipeline failing.
	ae3 := pipeline("ae3", "main")
	ae3Failed := run(ae3, main, "Failed", true, "Failed", 0)
	ae3Redeploy := run(ae3, main, "Succeeded", true, "Succeeded", ae3Failed.ID)

	feature := pipeline("feature", "main")
	run(feature, main, "Succeeded", false, "", 0)
	run(feature, "refs/heads/feature", "Failed", false, "", 0)

	canceled := pipeline("canceled", "main")
	canceledFailed := run(canceled, main, "Failed", false, "", 0)
	run(canceled, main, "Canceled", true, "Canceled", 0)

	// Stopped by a check: stage Failed, its job Skipped.
	check := pipeline("check", "main")
	run(check, main, "Succeeded", true, "Succeeded", 0)
	run(check, main, "Failed", true, "Skipped", 0)

	// A compile failure, on a pipeline whose default branch is stored in its full form.
	compile := pipeline("compile", main)
	run(compile, main, "Succeeded", true, "Succeeded", 0)
	compileFailed := run(compile, main, "Failed", false, "", 0)

	issues := pipeline("issues", "main")
	run(issues, main, "Failed", false, "", 0)
	run(issues, main, "SucceededWithIssues", true, "SucceededWithIssues", 0)

	streak := pipeline("streak", "main")
	run(streak, main, "Failed", false, "", 0)
	run(streak, main, "Succeeded", false, "", 0)
	first := run(streak, main, "Failed", false, "", 0)
	run(streak, main, "Failed", true, "Failed", 0)
	last := run(streak, main, "Failed", false, "", 0)

	empty := pipeline("empty", "main")
	mustPipeline(t, pool, store.NewPipeline{Project: "other", Name: "elsewhere",
		RepositoryID: mustRepository(t, pool, mustConnection(t, pool, "other", "repos", "github", "https://git.example", "webhook").ID, "other/app").ID})

	got, err := store.FailingPipelines(ctx, pool, "platform", all, all)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		name   string
		run    int64
		streak int
		since  time.Time
	}
	var rows []row
	for _, f := range got {
		rows = append(rows, row{f.Pipeline.Name, f.RunID, f.Streak, f.Since})
	}
	want := []row{
		{"streak", last.ID, 3, *first.FinishedAt},
		{"compile", compileFailed.ID, 1, *compileFailed.FinishedAt},
		{"canceled", canceledFailed.ID, 1, *canceledFailed.FinishedAt},
		{"ae3", ae3Failed.ID, 1, *ae3Failed.FinishedAt},
	}
	if len(rows) != len(want) {
		t.Fatalf("failing %+v\nwant %+v", rows, want)
	}
	for i := range want {
		if rows[i].name != want[i].name || rows[i].run != want[i].run || rows[i].streak != want[i].streak ||
			!rows[i].since.Equal(want[i].since) {
			t.Fatalf("failing %+v\nwant %+v", rows, want)
		}
	}

	newest, err := store.LastRuns(ctx, pool, []int64{ae3.ID, streak.ID, empty.ID}, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(newest) != 2 || newest[ae3.ID].ID != ae3Redeploy.ID || newest[streak.ID].ID != last.ID || newest[ae3.ID].Pipeline != "ae3" {
		t.Fatalf("last runs %+v", newest)
	}

	owner := mustUser(t, pool, "owner")
	if _, err := pool.Exec(ctx, "UPDATE pipelines SET created_by_user_id = $2 WHERE id = $1", streak.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	own := store.Visibility{Global: "own", User: owner.ID}
	if got, err := store.FailingPipelines(ctx, pool, "platform", own, own); err != nil || len(got) != 1 || got[0].Pipeline.Name != "streak" || got[0].Streak != 3 {
		t.Fatalf("owner's failing %+v, %v", got, err)
	}
	if newest, err := store.LastRuns(ctx, pool, []int64{ae3.ID, streak.ID}, own); err != nil || len(newest) != 1 || newest[streak.ID].ID != last.ID {
		t.Fatalf("owner's last runs %+v, %v", newest, err)
	}
}
