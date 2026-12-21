// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
)

// agent inserts an enabled agent called name in pool and returns its id.
func (f *fixture) agent(pool int64, name string) int64 {
	f.t.Helper()
	var id int64
	if err := f.db.QueryRow(ctx, "INSERT INTO agents (pool_id, name, secret_hash, enabled) VALUES ($1, $2, $3, true) RETURNING id",
		pool, name, []byte("secret-"+name)).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// report claims dispatch id for agent and completes it with result and outputs through
// store.Complete, as the agent's claim and complete calls do.
func (f *fixture) report(id, agent int64, result string, outputs map[string]string) {
	f.t.Helper()
	hash := []byte(fmt.Sprintf("token-%d", id))
	if _, err := f.db.Exec(ctx, `UPDATE dispatches SET status = 'running', agent_id = $2, job_token_hash = $3, claimed_at = now(),
		timeout_at = now() + make_interval(mins => timeout_minutes) WHERE id = $1 AND status = 'queued'`, id, agent, hash); err != nil {
		f.t.Fatal(err)
	}
	if err := store.Complete(ctx, f.db, id, agent, hash, result, nil, outputs); err != nil {
		f.t.Fatal(err)
	}
}

// message returns the stored job message of dispatch id.
func (f *fixture) message(id int64) map[string]any {
	f.t.Helper()
	var raw []byte
	if err := f.db.QueryRow(ctx, "SELECT message FROM dispatches WHERE id = $1", id).Scan(&raw); err != nil {
		f.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		f.t.Fatal(err)
	}
	return m
}

// variables returns the variables of the job message of dispatch id.
func (f *fixture) variables(id int64) map[string]string {
	f.t.Helper()
	out := map[string]string{}
	for k, v := range f.message(id)["variables"].(map[string]any) {
		out[k] = v.(string)
	}
	return out
}

// instance returns the instance of job name with instance key of run.
func (f *fixture) instance(run int64, name, instance string) store.RunJob {
	f.t.Helper()
	for _, j := range f.jobs(run) {
		if j.Name == name && j.Instance == instance {
			return j
		}
	}
	f.t.Fatalf("run %d has no instance %s %q", run, name, instance)
	return store.RunJob{}
}

// dispatchOf returns the dispatches of instance job of run.
func (f *fixture) dispatchOf(run, job int64) []store.Dispatch {
	f.t.Helper()
	var out []store.Dispatch
	for _, d := range f.dispatches(run) {
		if d.JobID != nil && *d.JobID == job {
			out = append(out, d)
		}
	}
	return out
}

// wantFailed fails the test unless j failed with an issue that contains msg and has no dispatch.
func (f *fixture) wantFailed(j store.RunJob, msg string) {
	f.t.Helper()
	if j.Result == nil || *j.Result != protocol.Failed || len(j.Issues) != 1 || !strings.Contains(j.Issues[0].Message, msg) {
		f.t.Fatalf("instance %s %q: %v %+v, want Failed with %q", j.Name, j.Instance, j.Result, j.Issues, msg)
	}
	if ds := f.dispatchOf(j.RunID, j.ID); len(ds) != 0 {
		f.t.Fatalf("instance %s %q has dispatches %+v", j.Name, j.Instance, ds)
	}
}

// Covers AE7.
func TestMatrixMaxParallel(t *testing.T) {
	f := newFixture(t)
	m := job("Test")
	m.Strategy = &plan.Strategy{Matrix: []plan.Leg{{Name: "l1"}, {Name: "l2"}, {Name: "l3"}, {Name: "l4"}}, MaxParallel: 2}
	run := f.newRun(newPlan(stage("Build", nil, m)))
	// unfinished checks that at most two dispatches are unfinished and returns them by leg.
	unfinished := func() map[string]store.Dispatch {
		t.Helper()
		legs := map[int64]string{}
		for _, j := range f.jobs(run.ID) {
			legs[j.ID] = j.Instance
		}
		out := map[string]store.Dispatch{}
		for _, d := range f.dispatches(run.ID) {
			if d.Status != "finished" {
				out[legs[*d.JobID]] = d
			}
		}
		if len(out) > 2 {
			t.Fatalf("%d unfinished dispatches, want at most 2", len(out))
		}
		return out
	}

	f.reconcile(run.ID)
	ds := unfinished()
	if _, ok := ds["l1"]; !ok || len(ds) != 2 || f.instance(run.ID, "Test", "l3").Status != "pending" {
		t.Fatalf("after the start: %v", ds)
	}
	f.claim(ds["l1"].ID)
	f.claim(ds["l2"].ID)
	f.finish(ds["l2"].ID, protocol.Failed)
	f.reconcile(run.ID)
	if ds = unfinished(); len(ds) != 2 || ds["l3"].ID == 0 || f.instance(run.ID, "Test", "l4").Status != "pending" {
		t.Fatalf("after l2 failed: %v", ds)
	}
	f.finish(ds["l1"].ID, protocol.Succeeded)
	f.reconcile(run.ID)
	if ds = unfinished(); len(ds) != 2 || ds["l4"].ID == 0 {
		t.Fatalf("after l1 succeeded: %v", ds)
	}
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	for leg, want := range map[string]string{"l1": protocol.Succeeded, "l2": protocol.Failed, "l3": protocol.Succeeded, "l4": protocol.Succeeded} {
		if j := f.instance(run.ID, "Test", leg); j.Result == nil || *j.Result != want {
			t.Errorf("leg %s: %v, want %s", leg, j.Result, want)
		}
	}
	f.wantStage(run.ID, "Build", "completed", protocol.Failed)
	f.wantRun(run.ID, "completed", protocol.Failed)
}

func TestPoolFromVariable(t *testing.T) {
	f := newFixture(t)
	m := job("Build")
	m.Pool = &plan.Pool{Name: "$(poolName)"}
	m.Variables = planVars("poolName", "nosuch", "flavor", "job")
	m.Strategy = &plan.Strategy{Matrix: []plan.Leg{
		{Name: "a", Variables: planVars("poolName", "linux", "flavor", "leg")},
		{Name: "b", Variables: planVars("other", "x")},
	}}
	run := f.newRun(newPlan(stage("Build", nil, m)))
	f.reconcile(run.ID)

	a := f.instance(run.ID, "Build", "a")
	ds := f.dispatchOf(run.ID, a.ID)
	if a.Status != "running" || len(ds) != 1 || ds[0].PoolID != f.pool {
		t.Fatalf("leg a: %+v with dispatches %+v", a, ds)
	}
	v := f.variables(ds[0].ID)
	if v["flavor"] != "leg" || v["System.JobPositionInPhase"] != "1" || v["System.TotalJobsInPhase"] != "2" {
		t.Fatalf("leg a variables %v", v)
	}
	f.wantFailed(f.instance(run.ID, "Build", "b"), "pool 'nosuch' does not exist")
}

func TestConditionNamesIndirectDependency(t *testing.T) {
	f := newFixture(t)
	last := job("C", "B")
	last.Condition = "succeeded('A')"
	run := f.newRun(newPlan(stage("Build", nil, job("A"), job("B", "A"), last)))
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantFailed(f.instance(run.ID, "C", ""), "'A' is not a direct dependency")
}

func TestStepConnectionRecheck(t *testing.T) {
	f := newFixture(t)
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.s.o.Tasks = cat
	j := job("Image")
	j.Variables = planVars("registry", "repos")
	j.Steps = []*plan.Step{{Kind: plan.StepTask, DisplayName: "Push", Condition: "succeeded()", Enabled: true,
		Task: "Docker", Major: 1, Version: "1.0.0", Inputs: map[string]string{"containerRegistry": "$(registry)", "command": "push"}}}
	run := f.newRun(newPlan(stage("Build", nil, j)))
	// The connection starts to poll after the run compiled.
	if _, err := f.db.Exec(ctx, "UPDATE connections SET trigger_mode = 'poll' WHERE name = 'repos'"); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantFailed(f.instance(run.ID, "Image", ""), "connection 'repos' polls its host or reports status, so a step cannot use it")
}

// TestPlainJobOnEnvironmentAgents covers ADR 0074: a job whose pool holds only agents of an
// environment that its stage does not deploy to fails at its start, and one of a stage that does, or
// in a pool that allows plain jobs, is queued with the environments of its stage.
func TestPlainJobOnEnvironmentAgents(t *testing.T) {
	f := newFixture(t)
	production := f.environment("platform", "production")
	f.vm(production, f.pool, "web-01")
	p := newPlan(stage("Build", nil, job("Compile")),
		stage("Deploy", nil, job("Pack"), deployment("Site", plan.Environment{Name: "production"}, "runOnce", "")))
	p.Stages[1].DependsOn = nil
	stageEnvironments := func(run int64, name string) []int64 {
		t.Helper()
		in := f.instance(run, name, "")
		ds := f.dispatchOf(run, in.ID)
		if in.Status != "running" || len(ds) != 1 {
			t.Fatalf("%s: %+v with dispatches %+v", name, in, ds)
		}
		var ids []int64
		if err := f.db.QueryRow(ctx, "SELECT stage_environments FROM dispatches WHERE id = $1", ds[0].ID).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	run := f.newRun(p)
	f.reconcile(run.ID)
	f.wantFailed(f.instance(run.ID, "Compile", ""), "pool 'linux' has no agent for this job")
	for _, name := range []string{"Pack", "Site"} {
		if got := stageEnvironments(run.ID, name); !slices.Equal(got, []int64{production}) {
			t.Fatalf("%s holds the environments %v, want [%d]", name, got, production)
		}
	}

	if err := store.SetPoolPlainJobs(ctx, f.db, f.pool, true); err != nil {
		t.Fatal(err)
	}
	run = f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	f.reconcile(run.ID)
	if got := stageEnvironments(run.ID, "Compile"); got == nil || len(got) != 0 {
		t.Fatalf("Compile holds the environments %v, want none and not NULL", got)
	}
}

// TestPoolOfOtherProjects covers ADR 0075: a job, and a deployment to targets, fail at their start
// when the pool does not serve the run's project, also when a $(macro) names the pool.
func TestPoolOfOtherProjects(t *testing.T) {
	f := newFixture(t)
	vms := f.fleet("web-01")
	if _, err := store.CreateProject(ctx, f.db, "other"); err != nil {
		t.Fatal(err)
	}
	serve := func(projects ...string) {
		t.Helper()
		for _, id := range []int64{f.pool, vms["web-01"].pool} {
			if err := store.SetPoolProjects(ctx, f.db, id, false, projects); err != nil {
				t.Fatal(err)
			}
		}
	}
	macro := job("Macro")
	macro.Pool = &plan.Pool{Name: "$(where)"}
	macro.Variables = []plan.Variable{{Name: "where", Value: ptr("linux")}}
	p := newPlan(stage("All", nil, job("Compile"), macro, deployment("Web", vmEnv("iis"), "runOnce", "")))
	serve("other")
	run := f.newRun(p)
	f.reconcile(run.ID)
	for name, pool := range map[string]string{"Compile": "linux", "Macro": "linux", "Web": "web"} {
		f.wantFailed(f.instance(run.ID, name, ""), fmt.Sprintf("project 'platform' may not use pool '%s'", pool))
	}
	serve("other", "platform")
	run = f.newRun(p)
	f.reconcile(run.ID)
	for _, name := range []string{"Compile", "Macro", "Web"} {
		if in := f.instance(run.ID, name, ""); in.Status != "running" || len(f.dispatchOf(run.ID, in.ID)) != 1 {
			t.Fatalf("%s: %+v", name, in)
		}
	}
}

// forkEnvironments returns the names of the environments dispatch id holds for the fork rule, in
// name order, or nil when it holds none (not a fork run's).
func (f *fixture) forkEnvironments(id int64) []string {
	f.t.Helper()
	var names []string
	if err := f.db.QueryRow(ctx, `SELECT CASE WHEN fork_environments IS NOT NULL THEN array(SELECT e.name FROM environments e
		WHERE e.id = ANY(fork_environments) ORDER BY e.name) END FROM dispatches WHERE id = $1`, id).Scan(&names); err != nil {
		f.t.Fatal(err)
	}
	return names
}

// Covers R36 for plain jobs, KTD10 and R27.
func TestForkRunEnvironmentAgents(t *testing.T) {
	f := newFixture(t)
	user, err := store.CreateUser(ctx, f.db, "maintainer", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	clean, err := store.CreatePool(ctx, f.db, "clean", "", false)
	if err != nil {
		t.Fatal(err)
	}
	env, err := store.CreateEnvironment(ctx, f.db, "platform", "production")
	if err != nil {
		t.Fatal(err)
	}
	f.agent(clean.ID, "builder")
	web := f.agent(f.pool, "web-01")
	if _, err := f.db.Exec(ctx, "INSERT INTO environment_resources (environment_id, agent_id, name) VALUES ($1, $2, 'web-01')",
		env.ID, web); err != nil {
		t.Fatal(err)
	}
	onClean := job("Unit")
	onClean.Pool = &plan.Pool{Name: "clean"}
	if _, err := store.CreatePool(ctx, f.db, "empty", "", false); err != nil {
		t.Fatal(err)
	}
	onEmpty := job("Lint")
	onEmpty.Pool = &plan.Pool{Name: "empty"}
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"), onClean, onEmpty)), func(r *store.NewRun) {
		r.Reason = "PullRequest"
		r.PullRequest = map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": true}
	})
	f.reconcile(run.ID)
	if err := store.AuthorizeRun(ctx, f.db, run.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)

	f.wantFailed(f.instance(run.ID, "Compile", ""), "pool 'linux' has no agent a run from a fork may use")
	unit := f.instance(run.ID, "Unit", "")
	ds := f.dispatchOf(run.ID, unit.ID)
	if unit.Status != "running" || len(ds) != 1 || ds[0].PoolID != clean.ID {
		t.Fatalf("Unit: %+v with dispatches %+v", unit, ds)
	}
	if got := f.forkEnvironments(ds[0].ID); got == nil || len(got) != 0 {
		t.Fatalf("Unit's dispatch holds fork environments %v, want none and not NULL", got)
	}
	// An empty pool bars no agent: the job waits for one, as any job does.
	if lint := f.instance(run.ID, "Lint", ""); lint.Status != "running" || len(f.dispatchOf(run.ID, lint.ID)) != 1 {
		t.Fatalf("Lint in an empty pool: %+v", lint)
	}
	m := f.message(ds[0].ID)
	if s, c := m["secrets"].(map[string]any), m["connections"].(map[string]any); s == nil || len(s) != 0 || c == nil || len(c) != 0 {
		t.Fatalf("a fork run's job got secrets %v and connections %v", m["secrets"], m["connections"])
	}
}
