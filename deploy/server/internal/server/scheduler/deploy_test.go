// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// vm is an online, enabled agent; a deployment target when resource is set.
type vm struct {
	name                  string
	agent, pool, resource int64
}

// online inserts an online, enabled agent called name in pool.
func (f *fixture) online(pool int64, name string) vm {
	f.t.Helper()
	v := vm{name: name, pool: pool}
	if err := f.db.QueryRow(ctx, `INSERT INTO agents (pool_id, name, secret_hash, enabled, online, offline_at)
		VALUES ($1, $2, $3, true, true, NULL) RETURNING id`, pool, name, []byte("secret-"+name)).Scan(&v.agent); err != nil {
		f.t.Fatal(err)
	}
	return v
}

// vm inserts an online, enabled agent called name in pool as a resource of environment env with tags.
func (f *fixture) vm(env, pool int64, name string, tags ...string) vm {
	f.t.Helper()
	v := f.online(pool, name)
	if err := f.db.QueryRow(ctx, "INSERT INTO environment_resources (environment_id, agent_id, name, tags) VALUES ($1, $2, $3, $4) RETURNING id",
		env, v.agent, name, append([]string{}, tags...)).Scan(&v.resource); err != nil {
		f.t.Fatal(err)
	}
	return v
}

// environment creates environment name in project and returns its id.
func (f *fixture) environment(project, name string) int64 {
	f.t.Helper()
	e, err := store.CreateEnvironment(ctx, f.db, project, name)
	if err != nil {
		f.t.Fatal(err)
	}
	return e.ID
}

// fleet creates environment production and pool web, with a target per name in that order, each an
// agent of pool web tagged iis and Web. It returns the targets by name.
func (f *fixture) fleet(names ...string) map[string]vm {
	f.t.Helper()
	env := f.environment("platform", "production")
	p, err := store.CreatePool(ctx, f.db, "web", "", false)
	if err != nil {
		f.t.Fatal(err)
	}
	vms := map[string]vm{}
	for _, n := range names {
		vms[n] = f.vm(env, p.ID, n, "iis", "Web")
	}
	return vms
}

// vmEnv is environment production with VM resources tagged tags.
func vmEnv(tags string) plan.Environment {
	return plan.Environment{Name: "production", ResourceType: "virtualMachine", Tags: tags}
}

// deployment returns deployment name in env whose deploy, onFailure and onSuccess hooks each run one
// step. A VM deployment's targets run on their own agents, so it has no pool.
func deployment(name string, env plan.Environment, strategy, maxParallel string) *plan.Job {
	j := job(name)
	j.Kind, j.Environment = plan.KindDeployment, &env
	if env.ResourceType != "" {
		j.Pool = nil
	}
	hooks := map[string]*plan.Hook{}
	for _, h := range []string{"deploy", "onFailure", "onSuccess"} {
		hooks[h] = &plan.Hook{Steps: []*plan.Step{{Kind: plan.StepTask, Name: h, DisplayName: h, Condition: "succeeded()",
			Enabled: true, Task: "Bash", Major: 1, Version: "1.0.0", Inputs: map[string]string{"script": "echo " + h}}}}
	}
	j.Deployment = &plan.Deployment{Strategy: strategy, MaxParallel: maxParallel, Hooks: hooks}
	return j
}

// hook returns the dispatches of run with hook, in id order.
func (f *fixture) hook(run int64, hook string) []store.Dispatch {
	f.t.Helper()
	var out []store.Dispatch
	for _, d := range f.dispatches(run) {
		if d.Hook == hook {
			out = append(out, d)
		}
	}
	return out
}

// queued returns the queued dispatches of run with hook, in id order.
func (f *fixture) queued(run int64, hook string) []store.Dispatch {
	f.t.Helper()
	var out []store.Dispatch
	for _, d := range f.hook(run, hook) {
		if d.Status == "queued" {
			out = append(out, d)
		}
	}
	return out
}

func targetNames(ds []store.Dispatch) []string {
	out := []string{}
	for _, d := range ds {
		out = append(out, d.TargetName)
	}
	return out
}

// claimAs claims dispatch id for agent v as its poll does: the dispatch must be among the
// candidates offered to v in its pool, and store.Claim must give it. It returns the job token hash.
func (f *fixture) claimAs(v vm, id int64) []byte {
	f.t.Helper()
	cs, err := store.QueuedCandidates(ctx, f.db, v.pool, v.agent, 1000)
	if err != nil {
		f.t.Fatal(err)
	}
	if !slices.ContainsFunc(cs, func(c store.Candidate) bool { return c.ID == id }) {
		f.t.Fatalf("dispatch %d is not offered to %s", id, v.name)
	}
	hash := []byte(fmt.Sprintf("token-%d", id))
	err = store.InTx(ctx, f.db, func(tx pgx.Tx) error {
		_, err := store.Claim(ctx, tx, v.agent, []byte("secret-"+v.name), []int64{id}, hash, "token")
		return err
	})
	if err != nil {
		f.t.Fatalf("%s cannot claim dispatch %d: %v", v.name, id, err)
	}
	return hash
}

// runAs claims dispatch id for agent v and completes it with result.
func (f *fixture) runAs(v vm, id int64, result string) {
	f.t.Helper()
	if err := store.Complete(ctx, f.db, id, v.agent, f.claimAs(v, id), result, nil, nil); err != nil {
		f.t.Fatal(err)
	}
}

// exec runs sql with args against the test database.
func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

// wantTarget fails the test unless d is a hook dispatch of batch for target v: in v's pool, pinned to
// its agent, with its resource and name, and a job message for that target that runs hook's Plan
// hook. An outcome hook waits one job timeout (60 minutes) from its creation.
func (f *fixture) wantTarget(d store.Dispatch, v vm, hook string, batch int) {
	f.t.Helper()
	if d.Hook != hook || d.BatchNo != batch || d.PoolID != v.pool || d.PinnedAgentID == nil || *d.PinnedAgentID != v.agent ||
		d.EnvironmentResourceID == nil || *d.EnvironmentResourceID != v.resource || d.TargetName != v.name {
		f.t.Fatalf("dispatch %+v, want %s of batch %d for %+v", d, hook, batch, v)
	}
	f.wantMessage(d, v.name, hook)
	if vars := f.variables(d.ID); vars["Environment.ResourceId"] != strconv.FormatInt(v.resource, 10) {
		f.t.Fatalf("dispatch %d variables %v", d.ID, vars)
	}
}

// wantMessage fails the test unless the job message of d names target ("" for none) and runs the
// Plan hook of dispatch hook, and an outcome hook d waits 60 minutes from its creation (the
// reconcile's clock reading, a moment after the transaction began).
func (f *fixture) wantMessage(d store.Dispatch, target, hook string) {
	f.t.Helper()
	plans := map[string]string{"lifecycle": "deploy", "on_failure": "onFailure", "on_success": "onSuccess"}
	m := f.message(d.ID)
	job := m["job"].(map[string]any)
	env := job["environment"].(map[string]any)
	steps := m["steps"].([]any)
	if fmt.Sprint(job["hooks"]) != "["+plans[hook]+"]" || len(steps) != 1 || steps[0].(map[string]any)["hook"] != plans[hook] ||
		env["resourceName"] != nil && env["resourceName"] != target || env["resourceName"] == nil && target != "" {
		f.t.Fatalf("dispatch %d message job %v, steps %v; want hook %s and target %q", d.ID, job, steps, plans[hook], target)
	}
	vars := f.variables(d.ID)
	if vars["Environment.Name"] != env["name"] || vars["Environment.ResourceName"] != target {
		f.t.Fatalf("dispatch %d variables %v, want target %q", d.ID, vars, target)
	}
	if wait := hook != "lifecycle"; wait != (d.WaitUntil != nil) ||
		wait && (d.WaitUntil.Sub(d.CreatedAt) < time.Hour || d.WaitUntil.Sub(d.CreatedAt) > time.Hour+time.Second) {
		f.t.Fatalf("dispatch %d of hook %s waits until %v, created %v", d.ID, hook, d.WaitUntil, d.CreatedAt)
	}
}

// wantDeploy fails the test unless deployment instance Web of run has status, result ("" none) and
// halted batch.
func (f *fixture) wantDeploy(run int64, status, result string, halted int) store.RunJob {
	f.t.Helper()
	j := f.instance(run, "Web", "")
	if j.Status != status || (j.Result == nil) != (result == "") || j.Result != nil && *j.Result != result || j.HaltedBatch != halted {
		f.t.Fatalf("Web is %s %v halted at %d (issues %+v), want %s %q halted at %d", j.Status, j.Result, j.HaltedBatch,
			j.Issues, status, result, halted)
	}
	return j
}

// Covers AE1 and R16.
func TestBatches(t *testing.T) {
	inserted := []string{"web-10", "web-04", "Web-2", "web-07", "web-00", "web-01", "web-09", "web-03", "web-06", "web-08", "web-05"}
	want := []string{"Web-2", "web-01", "web-03", "web-04", "web-05", "web-06", "web-07", "web-08", "web-09", "web-10"}
	for _, c := range []struct {
		name, strategy, maxParallel string
		sizes                       []int
	}{
		{"AE1 25% of 10", "rolling", "25%", []int{3, 3, 3, 1}},
		{"4 of 10", "rolling", "4", []int{4, 4, 2}},
		{"runOnce", "runOnce", "", []int{10}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			vms := f.fleet(inserted...)
			// Not targets: a resource without the tag web, one of another environment, and one of an
			// environment of the same name in another project.
			f.exec("UPDATE environment_resources SET tags = '{iis}' WHERE name = 'web-00'")
			f.vm(f.environment("platform", "staging"), f.pool, "stage-01", "iis", "web")
			if _, err := store.CreateProject(ctx, f.db, "other"); err != nil {
				t.Fatal(err)
			}
			f.vm(f.environment("other", "production"), f.pool, "other-01", "iis", "web")

			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv(" IIS ,web"), c.strategy, c.maxParallel))))
			batchOf := map[string]int{}
			next := 0
			for k, size := range c.sizes {
				f.reconcile(run.ID)
				ds := f.queued(run.ID, "lifecycle")
				if got := targetNames(ds); !slices.Equal(got, want[next:next+size]) {
					t.Fatalf("batch %d is %v, want %v", k+1, got, want[next:next+size])
				}
				for _, d := range ds {
					f.wantTarget(d, vms[d.TargetName], "lifecycle", k+1)
					batchOf[d.TargetName] = k + 1
					f.runAs(vms[d.TargetName], d.ID, protocol.Succeeded)
				}
				next += size
			}
			f.reconcile(run.ID)
			ds := f.queued(run.ID, "on_success")
			if got := targetNames(ds); !slices.Equal(got, want) {
				t.Fatalf("on_success for %v, want %v", got, want)
			}
			if v := f.variables(ds[0].ID); v["Strategy.Name"] != c.strategy || v["Environment.Name"] != "production" {
				t.Fatalf("variables %v", v)
			}
			for _, d := range ds {
				f.wantTarget(d, vms[d.TargetName], "on_success", batchOf[d.TargetName])
				f.runAs(vms[d.TargetName], d.ID, protocol.Succeeded)
			}
			f.reconcile(run.ID)
			j := f.wantDeploy(run.ID, "completed", protocol.Succeeded, 0)
			var snap []struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(j.Targets, &snap); err != nil || len(snap) != len(want) || snap[0].Name != want[0] ||
				j.BatchSize != c.sizes[0] {
				t.Fatalf("targets %s, batch size %d: %v", j.Targets, j.BatchSize, err)
			}
			f.wantRun(run.ID, "completed", protocol.Succeeded)
		})
	}
}

func TestBatchSize(t *testing.T) {
	for _, c := range []struct {
		strategy, maxParallel string
		targets, want         int
	}{
		{"rolling", "25%", 10, 3},
		{"rolling", "50%", 10, 5},
		{"rolling", "100%", 10, 10},
		{"rolling", "1", 10, 1},
		{"rolling", "4", 10, 4},
		{"rolling", "10%", 3, 1},
		{"rolling", "5", 3, 3},
		{"runOnce", "", 7, 7},
	} {
		if got := batchSize(&plan.Deployment{Strategy: c.strategy, MaxParallel: c.maxParallel}, c.targets); got != c.want {
			t.Errorf("%s %q of %d targets: %d, want %d", c.strategy, c.maxParallel, c.targets, got, c.want)
		}
	}
}

// Covers AE2, R16 and R19.
func TestHalt(t *testing.T) {
	f := newFixture(t)
	names := []string{"web-01", "web-02", "web-03", "web-04", "web-05", "web-06", "web-07", "web-08", "web-09", "web-10"}
	vms := f.fleet(names...)
	run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis,web"), "rolling", "25%"))))
	for range 2 {
		f.reconcile(run.ID)
		for _, d := range f.queued(run.ID, "lifecycle") {
			result := protocol.Succeeded
			if d.TargetName == "web-05" {
				result = protocol.Failed
			}
			f.runAs(vms[d.TargetName], d.ID, result)
		}
	}
	f.reconcile(run.ID)

	f.wantDeploy(run.ID, "running", "", 2)
	hooks := f.hook(run.ID, "on_failure")
	if len(hooks) != 1 || hooks[0].Status != "queued" || len(f.hook(run.ID, "on_success")) != 0 {
		t.Fatalf("outcome hooks %+v and %+v, want one on_failure", hooks, f.hook(run.ID, "on_success"))
	}
	f.wantTarget(hooks[0], vms["web-05"], "on_failure", 2)
	var skippedRows []string
	for _, d := range f.hook(run.ID, "lifecycle") {
		if d.Result == nil || *d.Result != protocol.Skipped {
			continue
		}
		if d.Status != "finished" || d.PinnedAgentID != nil || d.EnvironmentResourceID != nil || d.PoolID != vms[d.TargetName].pool {
			t.Fatalf("skipped row %+v", d)
		}
		skippedRows = append(skippedRows, fmt.Sprintf("%s/%d", d.TargetName, d.BatchNo))
	}
	if want := []string{"web-07/3", "web-08/3", "web-09/3", "web-10/4"}; !slices.Equal(skippedRows, want) {
		t.Fatalf("skipped rows %v, want %v", skippedRows, want)
	}

	f.runAs(vms["web-05"], hooks[0].ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.wantDeploy(run.ID, "completed", protocol.Failed, 2)
	f.wantRun(run.ID, "completed", protocol.Failed)
}

// Covers AE3 and R17.
func TestLostTarget(t *testing.T) {
	for _, back := range []bool{true, false} {
		t.Run(fmt.Sprintf("agent back %v", back), func(t *testing.T) {
			f := newFixture(t)
			vms := f.fleet("web-01", "web-02")
			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "runOnce", ""))))
			f.reconcile(run.ID)
			ds := f.queued(run.ID, "lifecycle")
			f.claimAs(vms["web-01"], ds[0].ID)
			f.runAs(vms["web-02"], ds[1].ID, protocol.Succeeded)
			// web-01 stops sending heartbeats: the watchdog marks it offline and fails its dispatch.
			f.exec("UPDATE agents SET online = false, offline_at = now() WHERE id = $1", vms["web-01"].agent)
			if _, err := store.FailOrphaned(ctx, f.db); err != nil {
				t.Fatal(err)
			}
			f.reconcile(run.ID)
			if _, err := store.FailPinnedToOffline(ctx, f.db, 0); err != nil {
				t.Fatal(err)
			}
			hooks := f.hook(run.ID, "on_failure")
			if len(hooks) != 1 || hooks[0].Status != "queued" {
				t.Fatalf("on_failure %+v", hooks)
			}
			f.wantTarget(hooks[0], vms["web-01"], "on_failure", 1)
			want := protocol.Succeeded
			if back {
				f.exec("UPDATE agents SET online = true, offline_at = NULL WHERE id = $1", vms["web-01"].agent)
				f.runAs(vms["web-01"], hooks[0].ID, protocol.Succeeded)
			} else {
				f.exec("UPDATE dispatches SET wait_until = now() - interval '1 second' WHERE id = $1", hooks[0].ID)
				want = protocol.Skipped
			}
			f.reconcile(run.ID)
			d := f.hook(run.ID, "on_failure")[0]
			if d.Result == nil || *d.Result != want || !back && (len(d.Issues) != 1 || d.Issues[0].Type != "warning" ||
				d.Issues[0].Code != protocol.IssueAgentLost) {
				t.Fatalf("on_failure %+v, want %s", d, want)
			}
			f.wantDeploy(run.ID, "completed", protocol.Failed, 1)
		})
	}
}

// Covers AE4, R14 and R15.
func TestTargetSelection(t *testing.T) {
	const disabled = "targets left out because their agent is disabled: "
	for _, c := range []struct {
		name    string
		env     func(e *plan.Environment, vms map[string]vm)
		sql     string   // run before the job starts
		targets []string // nil: the instance fails before any dispatch
		issues  []string // the instance's issues: warnings, then its error
	}{
		{name: "tags", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "web, IIS" },
			targets: []string{"web-01", "web-02"}},
		{name: "not a tag", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "!web" }, targets: []string{"web-03"}},
		{name: "not a tag reaches an untagged target", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "!web" },
			sql: "UPDATE environment_resources SET tags = '{}' WHERE name = 'web-02'", targets: []string{"web-02", "web-03"}},
		{name: "a tag and not another", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "iis,!WEB" }, targets: []string{"web-03"}},
		{name: "none", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "none" },
			sql: "UPDATE environment_resources SET tags = '{}' WHERE name = 'web-02'", targets: []string{"web-02"}},
		{name: "not none", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "!none" },
			sql: "UPDATE environment_resources SET tags = '{}' WHERE name = 'web-02'", targets: []string{"web-01", "web-03"}},
		{name: "none without an untagged target", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "none" },
			issues: []string{"environment 'production' has no target with tags 'none'"}},
		{name: "not a tag nobody has", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "!iss" },
			targets: []string{"web-01", "web-02", "web-03"},
			issues:  []string{"tags '!iss' left nothing out: no target of environment 'production' has the tag 'iss'"}},
		{name: "a stored plan with no tag in its tags", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "," },
			issues: []string{"tags names no tag; leave tags out to target every resource"}},
		{name: "resourceName ignores case", env: func(e *plan.Environment, _ map[string]vm) { e.ResourceName = "WEB-03" },
			targets: []string{"web-03"}},
		{name: "resourceId", env: func(e *plan.Environment, vms map[string]vm) { e.ResourceID = int(vms["web-02"].resource) },
			targets: []string{"web-02"}},
		{name: "AE4 no match", env: func(e *plan.Environment, _ map[string]vm) { e.Tags = "iis,web" },
			sql: "UPDATE environment_resources SET tags = '{iis}'", issues: []string{"environment 'production' has no target with tags 'iis,web'"}},
		{name: "disabled target", sql: "UPDATE agents SET enabled = false, online = false WHERE name IN ('web-02', 'web-03')",
			targets: []string{"web-01"}, issues: []string{disabled + "web-02, web-03"}},
		{name: "offline enabled target", sql: "UPDATE agents SET online = false, offline_at = now() WHERE name = 'web-03'",
			issues: []string{"target offline: web-03"}},
		{name: "every target disabled", env: func(e *plan.Environment, _ map[string]vm) { e.ResourceName = "web-01" },
			sql:    "UPDATE agents SET enabled = false WHERE name = 'web-01'",
			issues: []string{disabled + "web-01", "environment 'production' has no target with resource name 'web-01'"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			vms := f.fleet("web-02", "web-01", "web-03")
			f.exec("UPDATE environment_resources SET tags = '{iis}' WHERE name = 'web-03'")
			if c.sql != "" {
				f.exec(c.sql)
			}
			e := plan.Environment{Name: "production", ResourceType: "virtualMachine"}
			if c.env != nil {
				c.env(&e, vms)
			}
			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", e, "runOnce", ""))))
			f.reconcile(run.ID)
			j := f.instance(run.ID, "Web", "")
			var issues []string
			for i, is := range j.Issues {
				want := "warning"
				if c.targets == nil && i == len(j.Issues)-1 {
					want = "error"
				}
				if is.Type != want {
					t.Fatalf("issue %+v, want a %s", is, want)
				}
				issues = append(issues, is.Message)
			}
			if !slices.Equal(issues, c.issues) {
				t.Fatalf("issues %q, want %q", issues, c.issues)
			}
			if c.targets == nil {
				f.wantDeploy(run.ID, "completed", protocol.Failed, 0)
				if n := len(f.dispatches(run.ID)); n != 0 {
					t.Fatalf("%d dispatches", n)
				}
				return
			}
			if got := targetNames(f.queued(run.ID, "lifecycle")); !slices.Equal(got, c.targets) || j.Status != "running" {
				t.Fatalf("targets %v (instance %s), want %v", got, j.Status, c.targets)
			}
		})
	}
}

// Covers AE5, R12, R13 and R19.
func TestResourcelessDeployment(t *testing.T) {
	for _, c := range []struct {
		name       string
		lifecycle  string // the lifecycle dispatch's result
		hook       string // the outcome hook it gets; "" none
		hookResult string
		deleted    bool // the lifecycle's agent is deleted before the hook
		want       string
	}{
		{"AE5 on.success fails", protocol.Succeeded, "on_success", protocol.Failed, false, protocol.Failed},
		{"on.success succeeds", protocol.Succeeded, "on_success", protocol.Succeeded, false, protocol.Succeeded},
		{"on.failure after a failure", protocol.Failed, "on_failure", protocol.Succeeded, false, protocol.Failed},
		{"no agent to pin a hook to", protocol.Failed, "", "", true, protocol.Failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			ran, other := f.online(f.pool, "builder-1"), f.online(f.pool, "builder-2")
			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", plan.Environment{Name: "staging"}, "runOnce", ""))))
			f.reconcile(run.ID)
			ds := f.queued(run.ID, "lifecycle")
			if len(ds) != 1 || ds[0].PoolID != f.pool || ds[0].PinnedAgentID != nil || ds[0].EnvironmentResourceID != nil ||
				ds[0].BatchNo != 0 {
				t.Fatalf("lifecycle dispatches %+v", ds)
			}
			f.wantMessage(ds[0], "", "lifecycle")
			if v := f.variables(ds[0].ID); v["Environment.Name"] != "staging" || v["Strategy.Name"] != "runOnce" {
				t.Fatalf("variables %v", v)
			}
			f.runAs(ran, ds[0].ID, c.lifecycle)
			if c.deleted {
				f.exec("DELETE FROM agents WHERE id = $1", ran.agent)
			}
			f.reconcile(run.ID)
			if c.hook != "" {
				hooks := f.queued(run.ID, c.hook)
				if len(hooks) != 1 || hooks[0].PinnedAgentID == nil || *hooks[0].PinnedAgentID != ran.agent ||
					hooks[0].PoolID != f.pool || hooks[0].EnvironmentResourceID != nil {
					t.Fatalf("%s dispatches %+v", c.hook, hooks)
				}
				f.wantMessage(hooks[0], "", c.hook)
				if cs, err := store.QueuedCandidates(ctx, f.db, f.pool, other.agent, 10); err != nil || len(cs) != 0 {
					t.Fatalf("offered to another agent: %v %v", cs, err)
				}
				f.runAs(ran, hooks[0].ID, c.hookResult)
				f.reconcile(run.ID)
			}
			if n := len(f.dispatches(run.ID)); c.hook == "" && n != 1 || c.hook != "" && n != 2 {
				t.Fatalf("%d dispatches", n)
			}
			f.wantDeploy(run.ID, "completed", c.want, 0)
			f.wantRun(run.ID, "completed", c.want)
		})
	}
}

// A target removed after the snapshot fails its batch with TargetRemoved and halts the job, with no
// on_failure dispatch, since it has no agent (R18, KTD11).
func TestRemovedTarget(t *testing.T) {
	for _, c := range []struct{ name, sql string }{
		{"resource deleted", "DELETE FROM environment_resources WHERE name = 'web-02'"},
		{"agent deleted", "DELETE FROM agents WHERE name = 'web-02'"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			vms := f.fleet("web-01", "web-02", "web-03")
			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "rolling", "1"))))
			f.reconcile(run.ID)
			f.runAs(vms["web-01"], f.queued(run.ID, "lifecycle")[0].ID, protocol.Succeeded)
			f.exec(c.sql)
			f.reconcile(run.ID)

			ds := f.hook(run.ID, "lifecycle")
			if len(ds) != 3 || len(f.dispatches(run.ID)) != 3 {
				t.Fatalf("dispatches %+v", f.dispatches(run.ID))
			}
			if d := ds[1]; d.TargetName != "web-02" || d.BatchNo != 2 || d.Status != "finished" || *d.Result != protocol.Failed ||
				len(d.Issues) != 1 || d.Issues[0].Code != protocol.IssueTargetRemoved || d.AgentID != nil || d.PinnedAgentID != nil ||
				d.EnvironmentResourceID != nil || d.PoolID != vms["web-02"].pool {
				t.Fatalf("removed target %+v", d)
			}
			if d := ds[2]; d.TargetName != "web-03" || d.BatchNo != 3 || *d.Result != protocol.Skipped {
				t.Fatalf("later target %+v", d)
			}
			f.wantDeploy(run.ID, "completed", protocol.Failed, 2)
			f.wantRun(run.ID, "completed", protocol.Failed)
		})
	}
}

// Covers R34 and KTD10: an authorized fork run's deployments dispatch like any run's, each
// dispatch holding the environments its stage deploys to, for the claim's fork rule. A run not from
// a fork holds none.
func TestForkRunDeployment(t *testing.T) {
	f := newFixture(t)
	vms := f.fleet("web-01")
	f.environment("platform", "staging")
	f.online(f.pool, "b-01")
	user, err := store.CreateUser(ctx, f.db, "maintainer", "", "", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	p := newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "runOnce", ""),
		deployment("Site", plan.Environment{Name: "staging"}, "runOnce", "")))
	run := f.newRun(p, func(r *store.NewRun) {
		r.Reason = "PullRequest"
		r.PullRequest = map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": true}
	})
	f.reconcile(run.ID)
	if err := store.AuthorizeRun(ctx, f.db, run.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	ds := f.hook(run.ID, "lifecycle")
	if len(ds) != 2 {
		t.Fatalf("dispatches %+v, want one per deployment", f.dispatches(run.ID))
	}
	for _, d := range ds {
		if d.TargetName != "" {
			f.wantTarget(d, vms["web-01"], "lifecycle", 1)
		}
		if got := f.forkEnvironments(d.ID); !slices.Equal(got, []string{"production", "staging"}) {
			t.Fatalf("dispatch %d holds fork environments %v, want [production staging]", d.ID, got)
		}
	}

	other := f.newRun(p)
	f.reconcile(other.ID)
	for _, d := range f.hook(other.ID, "lifecycle") {
		if got := f.forkEnvironments(d.ID); got != nil {
			t.Fatalf("a run not from a fork: dispatch %d holds fork environments %v", d.ID, got)
		}
	}
}

// Covers R49, AS4 and KTD14: after a cancel no outcome hook is created. A deployment whose work
// stops cancels its queued targets and skips its later batches; one whose condition still holds
// under canceled() keeps going.
// A target that failed because its agent is disabled gets no on_failure: its agent could not claim
// it, so the job would wait a whole timeout for nothing.
func TestDisabledTargetGetsNoHook(t *testing.T) {
	f := newFixture(t)
	vms := f.fleet("web-01", "web-02")
	run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "rolling", "2"))))
	f.reconcile(run.ID)
	if _, err := f.db.Exec(ctx, "UPDATE agents SET enabled = false WHERE id = $1", vms["web-01"].agent); err != nil {
		t.Fatal(err)
	}
	if n, err := store.FailPinnedToDisabled(ctx, f.db); err != nil || n != 1 {
		t.Fatalf("FailPinnedToDisabled = %d, %v", n, err)
	}
	f.runAs(vms["web-02"], f.queued(run.ID, "lifecycle")[0].ID, protocol.Succeeded)
	f.reconcile(run.ID)
	if n := len(f.hook(run.ID, "on_failure")); n != 0 {
		t.Fatalf("%d on_failure dispatches", n)
	}
	f.wantDeploy(run.ID, "completed", protocol.Failed, 1)
}

func TestCanceledDeployment(t *testing.T) {
	t.Run("stopped in batch 2", func(t *testing.T) {
		f := newFixture(t)
		vms := f.fleet("web-01", "web-02", "web-03", "web-04", "web-05", "web-06")
		run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "rolling", "2"))))
		f.reconcile(run.ID)
		for _, d := range f.queued(run.ID, "lifecycle") {
			f.runAs(vms[d.TargetName], d.ID, protocol.Succeeded)
		}
		f.reconcile(run.ID)
		batch2 := f.queued(run.ID, "lifecycle")
		hash := f.claimAs(vms["web-03"], batch2[0].ID)
		if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		got := map[string]string{}
		for _, d := range f.hook(run.ID, "lifecycle")[2:] {
			r := "-"
			if d.Result != nil {
				r = *d.Result
			}
			got[d.TargetName] = fmt.Sprintf("%s %s %d %v", d.Status, r, d.BatchNo, d.CancelRequestedAt != nil)
		}
		want := map[string]string{"web-03": "running - 2 true", "web-04": "finished Canceled 2 false",
			"web-05": "finished Skipped 3 false", "web-06": "finished Skipped 3 false"}
		if !maps.Equal(got, want) {
			t.Fatalf("batches 2 and 3 %v, want %v", got, want)
		}
		// web-03 failed before it saw the cancel: still no on_failure.
		if err := store.Complete(ctx, f.db, batch2[0].ID, vms["web-03"].agent, hash, protocol.Failed, nil, nil); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		if n := len(f.hook(run.ID, "on_failure")); n != 0 {
			t.Fatalf("%d on_failure dispatches", n)
		}
		f.wantDeploy(run.ID, "completed", protocol.Canceled, 0)
		f.wantRun(run.ID, "completed", protocol.Canceled)
	})
	t.Run("stopped with its batch running", func(t *testing.T) {
		f := newFixture(t)
		vms := f.fleet("web-01", "web-02", "web-03", "web-04")
		run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "rolling", "2"))))
		f.reconcile(run.ID)
		var hashes [][]byte
		batch1 := f.queued(run.ID, "lifecycle")
		for _, d := range batch1 {
			hashes = append(hashes, f.claimAs(vms[d.TargetName], d.ID))
		}
		if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		// Both targets finish their batch despite the cancel; batch 2 was skipped, so the job did
		// not deploy every target.
		for i, d := range batch1 {
			if err := store.Complete(ctx, f.db, d.ID, vms[d.TargetName].agent, hashes[i], protocol.Succeeded, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		f.reconcile(run.ID)
		f.wantDeploy(run.ID, "completed", protocol.Canceled, 0)
		f.wantRun(run.ID, "completed", protocol.Canceled)
	})
	t.Run("stopped in batch 1", func(t *testing.T) {
		f := newFixture(t)
		f.fleet("web-01", "web-02", "web-03", "web-04")
		run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "rolling", "2"))))
		f.reconcile(run.ID)
		if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		got := map[string]string{}
		for _, d := range f.hook(run.ID, "lifecycle") {
			r := "-"
			if d.Result != nil {
				r = *d.Result
			}
			got[d.TargetName] = fmt.Sprintf("%s %s %d", d.Status, r, d.BatchNo)
		}
		want := map[string]string{"web-01": "finished Canceled 1", "web-02": "finished Canceled 1",
			"web-03": "finished Skipped 2", "web-04": "finished Skipped 2"}
		if !maps.Equal(got, want) {
			t.Fatalf("batches %v, want %v", got, want)
		}
		f.wantDeploy(run.ID, "completed", protocol.Canceled, 0)
		f.wantRun(run.ID, "completed", protocol.Canceled)
	})
	t.Run("always", func(t *testing.T) {
		f := newFixture(t)
		vms := f.fleet("web-01", "web-02")
		web := deployment("Web", vmEnv("iis"), "rolling", "1")
		web.Condition = "always()"
		run := f.newRun(newPlan(stage("Deploy", nil, web)))
		f.reconcile(run.ID)
		hash := f.claimAs(vms["web-01"], f.queued(run.ID, "lifecycle")[0].ID)
		if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		if err := store.Complete(ctx, f.db, f.hook(run.ID, "lifecycle")[0].ID, vms["web-01"].agent, hash, protocol.Failed, nil, nil); err != nil {
			t.Fatal(err)
		}
		f.reconcile(run.ID)
		if n := len(f.hook(run.ID, "on_failure")); n != 0 {
			t.Fatalf("%d on_failure dispatches", n)
		}
		f.wantDeploy(run.ID, "completed", protocol.Failed, 1)
		f.wantRun(run.ID, "completed", protocol.Canceled)
	})
}

// The outcome hooks of a last batch that finishes after the instance's start plus the job timeout
// still wait one job timeout from their creation, and run (KTD8).
func TestLateOutcomeHooks(t *testing.T) {
	f := newFixture(t)
	vms := f.fleet("web-01", "web-02")
	run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "rolling", "1"))))
	f.reconcile(run.ID)
	f.runAs(vms["web-01"], f.queued(run.ID, "lifecycle")[0].ID, protocol.Succeeded)
	f.reconcile(run.ID)
	f.exec(`UPDATE run_jobs SET started_at = started_at - interval '3 hours', deadline_at = deadline_at - interval '3 hours'
		WHERE run_id = $1`, run.ID)
	f.runAs(vms["web-02"], f.queued(run.ID, "lifecycle")[0].ID, protocol.Succeeded)
	f.reconcile(run.ID)
	hooks := f.queued(run.ID, "on_success")
	if len(hooks) != 2 {
		t.Fatalf("on_success %+v", hooks)
	}
	for i, d := range hooks {
		f.wantTarget(d, vms[d.TargetName], "on_success", i+1)
		f.runAs(vms[d.TargetName], d.ID, protocol.Succeeded)
	}
	f.reconcile(run.ID)
	f.wantDeploy(run.ID, "completed", protocol.Succeeded, 0)
}

// Covers AE15 for a rolling deployment: schedulers that reconcile the run at the same time create
// each batch once.
func TestConcurrentDeployment(t *testing.T) {
	f := newFixture(t)
	other := New(f.db, f.s.log, Options{})
	vms := f.fleet("web-01", "web-02", "web-03")
	run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", vmEnv("iis"), "rolling", "1"))))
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
	for want := 1; want <= 3; want++ {
		both()
		ds := f.hook(run.ID, "lifecycle")
		if len(ds) != want || len(f.dispatches(run.ID)) != want {
			t.Fatalf("%d dispatches after batch %d", len(f.dispatches(run.ID)), want)
		}
		f.runAs(vms[ds[want-1].TargetName], ds[want-1].ID, protocol.Succeeded)
	}
	both()
	for _, d := range f.queued(run.ID, "on_success") {
		f.runAs(vms[d.TargetName], d.ID, protocol.Succeeded)
	}
	both()
	if n := len(f.dispatches(run.ID)); n != 6 {
		t.Fatalf("%d dispatches, want 6", n)
	}
	f.wantDeploy(run.ID, "completed", protocol.Succeeded, 0)
}
