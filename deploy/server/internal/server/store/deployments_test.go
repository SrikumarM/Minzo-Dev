// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// target is one target of a VM deployment leg and the result of its lifecycle dispatch.
type target struct {
	resource int64
	result   string
	name     string // the agent's, for a pool resource; "": t<resource>
}

// leg is one started instance of a deployment job.
type leg struct {
	result  string   // the instance's result; "": still running
	targets []target // a VM deployment's snapshot; nil: a pool deployment
}

// deployResources creates environment name of project with n resources on agents of pool deploy,
// and returns their ids in id order.
func deployResources(t *testing.T, pool *pgxpool.Pool, project, name string, n int) []int64 {
	t.Helper()
	mustEnvironment(t, pool, project, name)
	tok := mustRegToken(t, pool, store.RegToken{Name: project + "-" + name, AllowedPools: []string{"deploy"},
		AllowedEnvironments: []string{project + "/" + name}})
	ids := make([]int64, n)
	for i := range ids {
		r, _ := mustRegister(t, pool, tok, fmt.Sprintf("%s-%s-%d", project, name, i+1), "deploy", env(project+"/"+name))
		if err := pool.QueryRow(ctx, "SELECT id FROM environment_resources WHERE agent_id = $1", r.AgentID).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// deployRun creates a run of pl whose stage Deploy holds job web with one instance per leg, each
// started now and deploying to environment name, with a lifecycle dispatch per target.
func deployRun(t *testing.T, pool *pgxpool.Pool, pl store.Pipeline, name string, legs ...leg) store.Run {
	t.Helper()
	run, err := createRun(t, pool, store.NewRun{PipelineID: pl.ID, Reason: "Manual", SourceBranch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateStages(ctx, pool, run.ID, []string{"Deploy"}); err != nil {
		t.Fatal(err)
	}
	stages, _ := store.StagesOfRun(ctx, pool, run.ID)
	var nj []store.NewJob
	for i := range legs {
		nj = append(nj, store.NewJob{StageID: stages[0].ID, Name: "web", Instance: fmt.Sprint(i + 1), Position: i + 1,
			Total: len(legs), Kind: "deployment", Environment: name})
	}
	if err := store.CreateJobs(ctx, pool, run.ID, nj); err != nil {
		t.Fatal(err)
	}
	jobs, _ := store.JobsOfRun(ctx, pool, run.ID)
	var agentPool int64
	pool.QueryRow(ctx, "SELECT id FROM pools WHERE name = 'deploy'").Scan(&agentPool)
	for i, l := range legs {
		j, now := jobs[i], time.Now()
		j.Status, j.StartedAt = "running", &now
		if l.result != "" {
			j.Status, j.Result, j.FinishedAt = "completed", &l.result, &now
		}
		if l.targets != nil {
			var snap []map[string]any
			for k, tg := range l.targets {
				name := cmp.Or(tg.name, fmt.Sprint("t", tg.resource))
				snap = append(snap, map[string]any{"name": name, "resourceId": tg.resource})
				if _, err := store.InsertFinished(ctx, pool, store.NewDispatch{PoolID: agentPool, RunID: &run.ID, JobID: &j.ID,
					Hook: "lifecycle", BatchNo: k + 1, EnvironmentResourceID: &tg.resource, TargetName: name},
					tg.result, protocol.Issue{Type: "warning", Message: "test"}); err != nil {
					t.Fatal(err)
				}
			}
			j.Targets, _ = json.Marshal(snap)
		}
		if err := store.SetJob(ctx, pool, j); err != nil {
			t.Fatal(err)
		}
	}
	return run
}

func cellsOf(t *testing.T, pool *pgxpool.Pool, project string) ([]store.Environment, []store.DeploymentCell, map[int64]store.Run) {
	t.Helper()
	envs, cells, runs, err := store.CurrentDeployments(ctx, pool, project)
	if err != nil {
		t.Fatal(err)
	}
	return envs, cells, runs
}

// TestCurrentDeployments covers R39 and KTD14: the newest started deployment job decides the cell
// kind, a pool cell keeps its newest run that passed, and each VM target runs the build of its
// newest passed lifecycle dispatch.
func TestCurrentDeployments(t *testing.T) {
	pool := storetest.New(t)
	mustPool(t, pool, "deploy")
	deployResources(t, pool, "platform", "staging", 1)
	prod := deployResources(t, pool, "platform", "production", 3)
	mustEnvironment(t, pool, "platform", "qa")
	repo := mustRepository(t, pool, mustConnection(t, pool, "platform", "repos", "generic-git", "https://git.example", "webhook").ID,
		"platform/app").ID
	pipeline := func(name string) store.Pipeline {
		return mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: name, RepositoryID: repo})
	}
	all := func(result string, rs ...int64) []target {
		var ts []target
		for _, r := range rs {
			ts = append(ts, target{resource: r, result: result})
		}
		return ts
	}

	// app: build 1 on every production target, then a rolling build 2 that passed on the first,
	// failed on the second and skipped the third (AE2). Staging is a pool deployment although it
	// has a resource; build 2, with one of its two staging jobs failed, keeps build 1 live there.
	// Build 2 also deploys to an environment name the project has no row for, and pipeline app never
	// deploys to qa.
	app := pipeline("app")
	r1 := deployRun(t, pool, app, "production", leg{protocol.Succeeded, all(protocol.Succeeded, prod...)})
	s1 := deployRun(t, pool, app, "staging", leg{result: protocol.Succeeded})
	r2 := deployRun(t, pool, app, "production", leg{protocol.Failed, []target{{prod[0], protocol.Succeeded, ""},
		{prod[1], protocol.Failed, ""}, {prod[2], protocol.Skipped, ""}}})
	deployRun(t, pool, app, "staging", leg{result: protocol.Succeeded}, leg{result: protocol.Failed})
	deployRun(t, pool, app, "ghost", leg{result: protocol.Succeeded})
	// A matrix deployment whose legs target different resources.
	api := pipeline("api")
	r3 := deployRun(t, pool, api, "production", leg{protocol.Succeeded, all(protocol.Succeeded, prod[0])},
		leg{protocol.Succeeded, all(protocol.Succeeded, prod[1])})
	// A rolling deployment whose middle target ends SucceededWithIssues.
	web := pipeline("web")
	r4 := deployRun(t, pool, web, "production", leg{protocol.SucceededWithIssues, []target{{prod[0], protocol.Succeeded, ""},
		{prod[1], protocol.SucceededWithIssues, ""}, {prod[2], protocol.Succeeded, ""}}})
	// A job whose tags picked two of the three resources.
	tags := pipeline("tags")
	r5 := deployRun(t, pool, tags, "production", leg{protocol.Succeeded, all(protocol.Succeeded, prod[0], prod[2])})
	// A VM job and a later-created pool job started at the same time: the higher id decides.
	tie := pipeline("tie")
	vm := deployRun(t, pool, tie, "production", leg{protocol.Succeeded, all(protocol.Succeeded, prod[0])})
	pl := deployRun(t, pool, tie, "production", leg{result: protocol.Succeeded})
	if _, err := pool.Exec(ctx, "UPDATE run_jobs SET started_at = '2026-10-23T08:00:00Z' WHERE run_id = ANY($1)",
		[]int64{vm.ID, pl.ID}); err != nil {
		t.Fatal(err)
	}
	// Another project with an environment of the same name.
	mustEnvironment(t, pool, "payments", "production")
	pay := mustPipeline(t, pool, store.NewPipeline{Project: "payments", Name: "app", RepositoryID: mustRepository(t, pool,
		mustConnection(t, pool, "payments", "repos", "generic-git", "https://git.example", "webhook").ID, "payments/app").ID})
	p1 := deployRun(t, pool, pay, "production", leg{result: protocol.Succeeded})

	envs, cells, runs := cellsOf(t, pool, "platform")
	var names []string
	for _, e := range envs {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"staging", "production", "qa"}) {
		t.Fatalf("environments %v", names)
	}
	want := []store.DeploymentCell{
		{PipelineID: app.ID, Pipeline: "app", Environment: "staging", LiveRunID: s1.ID},
		{PipelineID: app.ID, Pipeline: "app", Environment: "production", TargetRuns: []int64{r2.ID, r1.ID, r1.ID}},
		{PipelineID: api.ID, Pipeline: "api", Environment: "production", TargetRuns: []int64{r3.ID, r3.ID}},
		{PipelineID: web.ID, Pipeline: "web", Environment: "production", TargetRuns: []int64{r4.ID, r4.ID, r4.ID}},
		{PipelineID: tags.ID, Pipeline: "tags", Environment: "production", TargetRuns: []int64{r5.ID, r5.ID}},
		{PipelineID: tie.ID, Pipeline: "tie", Environment: "production", LiveRunID: pl.ID},
	}
	if !reflect.DeepEqual(cells, want) {
		t.Fatalf("cells\n got %+v\nwant %+v", cells, want)
	}
	if ids := slices.Sorted(maps.Keys(runs)); !slices.Equal(ids, []int64{r1.ID, s1.ID, r2.ID, r3.ID, r4.ID, r5.ID, pl.ID}) {
		t.Fatalf("runs %v", ids)
	}

	// payments sees only its own environment and cell.
	envs, cells, _ = cellsOf(t, pool, "payments")
	if len(envs) != 1 || envs[0].Project != "payments" ||
		!reflect.DeepEqual(cells, []store.DeploymentCell{{PipelineID: pay.ID, Pipeline: "app", Environment: "production", LiveRunID: p1.ID}}) {
		t.Fatalf("payments %+v %+v", envs, cells)
	}

	// A target whose resource was deleted keeps its place with no build.
	var prodEnv int64
	pool.QueryRow(ctx, "SELECT environment_id FROM environment_resources WHERE id = $1", prod[2]).Scan(&prodEnv)
	if _, err := store.DeleteResource(ctx, pool, prodEnv, prod[2]); err != nil {
		t.Fatal(err)
	}
	_, cells, _ = cellsOf(t, pool, "platform")
	if got := cells[1].TargetRuns; !slices.Equal(got, []int64{r2.ID, r1.ID, 0}) {
		t.Fatalf("after the delete %v", got)
	}
}

// TestCurrentDeploymentsPoolResource covers ADR 0067: each agent of a pool resource is a target of
// its own, so an agent skipped while offline has no build although another agent of the pool has.
func TestCurrentDeploymentsPoolResource(t *testing.T) {
	pool := storetest.New(t)
	deploy := mustPool(t, pool, "deploy")
	prod := mustEnvironment(t, pool, "platform", "production")
	tok := mustRegToken(t, pool, store.RegToken{Name: "t", AllowedPools: []string{"deploy"}})
	mustRegister(t, pool, tok, "a-1", "deploy")
	mustRegister(t, pool, tok, "a-2", "deploy")
	res, err := addPoolResource(pool, prod.ID, deploy.ID)
	if err != nil {
		t.Fatal(err)
	}
	app := mustPipeline(t, pool, store.NewPipeline{Project: "platform", Name: "app", RepositoryID: mustRepository(t, pool,
		mustConnection(t, pool, "platform", "repos", "generic-git", "https://git.example", "webhook").ID, "platform/app").ID})
	r1 := deployRun(t, pool, app, "production", leg{protocol.Succeeded, []target{{res.ID, protocol.Succeeded, "a-1"},
		{res.ID, protocol.Skipped, "a-2"}}})

	_, cells, _ := cellsOf(t, pool, "platform")
	if len(cells) != 1 || !slices.Equal(cells[0].TargetRuns, []int64{r1.ID, 0}) {
		t.Fatalf("cells %+v", cells)
	}
}
