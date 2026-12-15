// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"slices"
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// poolResource creates pool name with an online, enabled agent per agent name, and adds it to
// environment env as a resource named after it (ADR 0067). It returns the agents by name
// as targets of that resource.
func (f *fixture) poolResource(env int64, name string, agents ...string) map[string]vm {
	f.t.Helper()
	p, err := store.CreatePool(ctx, f.db, name, "", false)
	if err != nil {
		f.t.Fatal(err)
	}
	var resource int64
	if err := f.db.QueryRow(ctx, "INSERT INTO environment_resources (environment_id, pool_id, name) VALUES ($1, $2, $3) RETURNING id",
		env, p.ID, name).Scan(&resource); err != nil {
		f.t.Fatal(err)
	}
	vms := map[string]vm{}
	for _, a := range agents {
		v := f.online(p.ID, a)
		v.resource = resource
		vms[a] = v
	}
	return vms
}

// poolEnv is environment production with pool resources, its agents tagged tags.
func poolEnv(tags string) plan.Environment {
	return plan.Environment{Name: "production", ResourceType: "pool", Tags: tags}
}

// A pool deployment rolls out over every agent of the pool resource in name order, each dispatch
// pinned to its agent with the pool resource's id and the agent's name, and claimed through the pool
// resource; the outcome hooks run per agent. The VM resource and the agent of no pool resource in the
// same environment are not targets.
func TestPoolBatches(t *testing.T) {
	want := []string{"farm-01", "farm-02", "farm-03", "farm-04", "farm-05"}
	for _, c := range []struct {
		name, strategy, maxParallel string
		sizes                       []int
	}{
		{"maxParallel 2", "rolling", "2", []int{2, 2, 1}},
		{"25% of 5", "rolling", "25%", []int{2, 2, 1}},
		{"runOnce", "runOnce", "", []int{5}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			env := f.environment("platform", "production")
			f.vm(env, f.pool, "vm-01")
			f.online(f.pool, "loose-01")
			vms := f.poolResource(env, "farm", "farm-04", "farm-02", "farm-05", "farm-01", "farm-03")

			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", poolEnv(""), c.strategy, c.maxParallel))))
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
			for _, d := range ds {
				f.wantTarget(d, vms[d.TargetName], "on_success", batchOf[d.TargetName])
				f.runAs(vms[d.TargetName], d.ID, protocol.Succeeded)
			}
			f.reconcile(run.ID)
			if j := f.wantDeploy(run.ID, "completed", protocol.Succeeded, 0); j.BatchSize != c.sizes[0] {
				t.Fatalf("batch size %d, want %d", j.BatchSize, c.sizes[0])
			}
		})
	}
}

// Covers ADR 0067's targeting: a pool deployment's tags match the tags each agent registered with,
// resourceName and resourceId pick a pool resource, and neither resource type
// reaches the other's resources.
func TestPoolTargetSelection(t *testing.T) {
	const disabled = "targets left out because their agent is disabled: "
	for _, c := range []struct {
		name    string
		env     plan.Environment
		pick    string   // a resource whose id becomes the env's resourceId
		sql     string   // run before the job starts
		targets []string // nil: the instance fails before any dispatch
		issues  []string // the instance's issues: warnings, then its error
	}{
		{name: "no tags", env: poolEnv(""), targets: []string{"farm-01", "farm-02", "farm-03", "spare-01"}},
		{name: "every tag, ignoring case", env: poolEnv("web, IIS"), targets: []string{"farm-01", "farm-02"}},
		{name: "one tag, in both pools", env: poolEnv("web"), targets: []string{"farm-01", "farm-02", "spare-01"}},
		{name: "not a tag", env: poolEnv("!web"), targets: []string{"farm-03"}},
		{name: "none", env: poolEnv("none"), sql: "UPDATE agents SET tags = '{}' WHERE name = 'spare-01'", targets: []string{"spare-01"}},
		{name: "not a tag only another resource type has", env: poolEnv("!vmonly"), targets: []string{"farm-01", "farm-02", "farm-03", "spare-01"},
			sql:    "UPDATE environment_resources SET tags = '{vmonly}' WHERE name = 'vm-01'",
			issues: []string{"tags '!vmonly' left nothing out: no target of environment 'production' has the tag 'vmonly'"}},
		{name: "resourceName ignores case", env: plan.Environment{Name: "production", ResourceType: "pool", ResourceName: "FARM"},
			targets: []string{"farm-01", "farm-02", "farm-03"}},
		{name: "resourceId", env: poolEnv(""), pick: "spare", targets: []string{"spare-01"}},
		{name: "an agent's name is no resource name", env: plan.Environment{Name: "production", ResourceType: "pool", ResourceName: "farm-01"},
			issues: []string{"environment 'production' has no pool resource target with resource name 'farm-01'"}},
		{name: "pool does not reach a VM resource", env: plan.Environment{Name: "production", ResourceType: "pool", ResourceName: "vm-01"},
			issues: []string{"environment 'production' has no pool resource target with resource name 'vm-01'"}},
		{name: "virtualMachine does not reach a pool", env: vmEnv(""), targets: []string{"vm-01"}},
		{name: "virtualMachine by a pool's name", env: plan.Environment{Name: "production", ResourceType: "virtualMachine", ResourceName: "farm"},
			issues: []string{"environment 'production' has no target with resource name 'farm'"}},
		{name: "disabled agent", env: poolEnv(""), sql: "UPDATE agents SET enabled = false, online = false WHERE name = 'farm-02'",
			targets: []string{"farm-01", "farm-03", "spare-01"}, issues: []string{disabled + "farm-02"}},
		{name: "offline agent fails by default", env: poolEnv(""), sql: "UPDATE agents SET online = false, offline_at = now() WHERE name = 'farm-03'",
			issues: []string{"target offline: farm-03"}},
		{name: "skip with every agent offline", env: plan.Environment{Name: "production", ResourceType: "pool", ResourceName: "farm", OfflineTargets: "skip"},
			sql:    "UPDATE agents SET online = false, offline_at = now() WHERE name LIKE 'farm-%'",
			issues: []string{"target offline: farm-01, farm-02, farm-03"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			env := f.environment("platform", "production")
			f.vm(env, f.pool, "vm-01", "web", "iis")
			f.poolResource(env, "farm", "farm-02", "farm-01", "farm-03")
			spare := f.poolResource(env, "spare", "spare-01")
			f.exec(`UPDATE agents a SET tags = v.tags FROM (VALUES ('farm-01', '{iis,web}'::text[]), ('farm-02', '{iis,Web,linux}'),
				('farm-03', '{iis}'), ('spare-01', '{web}')) AS v(name, tags) WHERE a.name = v.name`)
			if c.sql != "" {
				f.exec(c.sql)
			}
			e := c.env
			if c.pick == "spare" {
				e.ResourceID = int(spare["spare-01"].resource)
			}
			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", e, "runOnce", ""))))
			f.reconcile(run.ID)
			j := f.instance(run.ID, "Web", "")
			var issues []string
			for _, is := range j.Issues {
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

// With offlineTargets skip, an offline target gets a Skipped row in batch 1 instead of failing the
// job, counts in no batch size, gets no outcome hook and does not halt the rollout, and the job ends
// SucceededWithIssues, for both resource types.
func TestOfflineTargetsSkip(t *testing.T) {
	for _, c := range []struct {
		name        string
		pool        bool
		maxParallel string
		batches     [][]string
	}{
		// 25% of the 4 online agents is 1; counting the offline one would make it 2.
		{"pool rolling 25%", true, "25%", [][]string{{"t-01"}, {"t-03"}, {"t-04"}, {"t-05"}}},
		// A single batch: the skipped row in batch 1 must not read as a failed batch.
		{"virtualMachine runOnce", false, "", [][]string{{"t-01", "t-03", "t-04", "t-05"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			names := []string{"t-01", "t-02", "t-03", "t-04", "t-05"}
			env := plan.Environment{Name: "production", ResourceType: "virtualMachine", OfflineTargets: "skip"}
			strategy := "runOnce"
			var vms map[string]vm
			if c.pool {
				vms = f.poolResource(f.environment("platform", "production"), "farm", names...)
				env.ResourceType, strategy = "pool", "rolling"
			} else {
				vms = f.fleet(names...)
			}
			f.exec("UPDATE agents SET online = false, offline_at = now() WHERE name = 't-02'")
			run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", env, strategy, c.maxParallel))))
			for k, want := range c.batches {
				f.reconcile(run.ID)
				ds := f.queued(run.ID, "lifecycle")
				if got := targetNames(ds); !slices.Equal(got, want) {
					t.Fatalf("batch %d is %v, want %v", k+1, got, want)
				}
				for _, d := range ds {
					f.wantTarget(d, vms[d.TargetName], "lifecycle", k+1)
					f.runAs(vms[d.TargetName], d.ID, protocol.Succeeded)
				}
			}
			d := f.hook(run.ID, "lifecycle")[0]
			if d.TargetName != "t-02" || d.BatchNo != 1 || d.Status != "finished" || d.Result == nil || *d.Result != protocol.Skipped ||
				d.PinnedAgentID != nil || d.EnvironmentResourceID != nil || d.PoolID != vms["t-02"].pool ||
				len(d.Issues) != 1 || d.Issues[0].Type != "warning" || d.Issues[0].Message != "target offline: t-02" {
				t.Fatalf("offline target row %+v", d)
			}
			f.reconcile(run.ID)
			hooks := f.queued(run.ID, "on_success")
			if got := targetNames(hooks); !slices.Equal(got, []string{"t-01", "t-03", "t-04", "t-05"}) || len(f.hook(run.ID, "on_failure")) != 0 {
				t.Fatalf("on_success for %v, on_failure %+v", got, f.hook(run.ID, "on_failure"))
			}
			for _, h := range hooks {
				f.runAs(vms[h.TargetName], h.ID, protocol.Succeeded)
			}
			f.reconcile(run.ID)
			// A target left out means the deployment did not reach every target.
			if j := f.wantDeploy(run.ID, "completed", protocol.SucceededWithIssues, 0); j.BatchSize != len(c.batches[0]) {
				t.Fatalf("batch size %d", j.BatchSize)
			}
			f.wantRun(run.ID, "completed", protocol.SucceededWithIssues)
		})
	}
}

// An agent that leaves the pool after the snapshot fails its batch with TargetRemoved and halts the
// job, with no on_failure dispatch (R18, KTD11).
func TestPoolRemovedTarget(t *testing.T) {
	f := newFixture(t)
	vms := f.poolResource(f.environment("platform", "production"), "farm", "farm-01", "farm-02", "farm-03")
	run := f.newRun(newPlan(stage("Deploy", nil, deployment("Web", poolEnv(""), "rolling", "1"))))
	f.reconcile(run.ID)
	f.runAs(vms["farm-01"], f.queued(run.ID, "lifecycle")[0].ID, protocol.Succeeded)
	f.exec("UPDATE agents SET pool_id = $1 WHERE name = 'farm-02'", f.pool)
	f.reconcile(run.ID)

	ds := f.hook(run.ID, "lifecycle")
	if len(ds) != 3 || len(f.dispatches(run.ID)) != 3 {
		t.Fatalf("dispatches %+v", f.dispatches(run.ID))
	}
	if d := ds[1]; d.TargetName != "farm-02" || d.BatchNo != 2 || d.Status != "finished" || *d.Result != protocol.Failed ||
		len(d.Issues) != 1 || d.Issues[0].Code != protocol.IssueTargetRemoved || d.PinnedAgentID != nil || d.EnvironmentResourceID != nil {
		t.Fatalf("removed target %+v", d)
	}
	if d := ds[2]; d.TargetName != "farm-03" || d.BatchNo != 3 || *d.Result != protocol.Skipped {
		t.Fatalf("later target %+v", d)
	}
	f.wantDeploy(run.ID, "completed", protocol.Failed, 2)
}
