// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/store"
)

func containerPlanJob() (*plan.Job, []plan.Container) {
	ro := plan.MountReadOnly{Externals: true, Tools: true, Tasks: true}
	res := []plan.Container{
		{Alias: "sdk", Image: "registry.internal/sdk:8", Endpoint: "$(reg)", Env: map[string]string{"A": "$(x)"}, MountReadOnly: ro},
		{Alias: "db", Image: "postgres:16", Endpoint: "acr", Ports: []string{"5432:5432"}, Options: "--health-cmd pg_isready", MountReadOnly: ro},
		{Alias: "tools", Image: "alpine:3.20", MountReadOnly: ro},
		{Alias: "unused", Image: "busybox", Endpoint: "nosuch", MountReadOnly: ro},
	}
	step := func(name, target string, enabled bool) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, DisplayName: name, Condition: "succeeded()", Enabled: enabled, Task: "BashScript",
			Major: 1, Version: "1.0.0", Target: target}
	}
	j := job("Build")
	sdk := res[0]
	j.Container = &sdk
	j.Services = map[string]string{"pg": "db"}
	j.Steps = []*plan.Step{
		{Kind: plan.StepCheckout, Repository: "self", DisplayName: "Checkout self", Condition: "succeeded()", Enabled: true},
		step("test", "", true), step("lint", "tools", true), step("host", "host", true), step("again", "sdk", true),
		step("off", "unused", false),
	}
	return j, res
}

// TestContainerMessage: a container job's message carries its job container, its services and
// the other containers its enabled steps target, each endpoint's macros expanded, the step
// targets, and the Initialize containers step first (ADR 0030).
func TestContainerMessage(t *testing.T) {
	j, res := containerPlanJob()
	ps := stage("Build", nil, j)
	p := newPlan(ps)
	p.Resources.Containers = res
	rc := &runCtx{snapshot: &snapshot{run: store.Run{ID: 4, BuildNumber: "7", Reason: "Manual"}, plan: p},
		o: Options{PublicURL: "https://ci.example"}}
	in := &instance{RunJob: store.RunJob{ID: 3, Name: "Build"}, job: j, stage: ps}
	m := asJSON(t, rc.jobMessage(in, 42, map[string]string{"reg": "acr"}, nil, "")).(map[string]any)

	mounts := map[string]any{"work": false, "externals": true, "tools": true, "tasks": true}
	want := map[string]any{
		"container": map[string]any{"alias": "sdk", "image": "registry.internal/sdk:8", "endpoint": "acr", "env": map[string]any{"A": "$(x)"},
			"mapDockerSocket": false, "mountReadOnly": mounts},
		"services": map[string]any{"pg": map[string]any{"alias": "db", "image": "postgres:16", "endpoint": "acr", "ports": []any{"5432:5432"},
			"options": "--health-cmd pg_isready", "mapDockerSocket": false, "mountReadOnly": mounts}},
		"targets": map[string]any{"tools": map[string]any{"alias": "tools", "image": "alpine:3.20", "mapDockerSocket": false, "mountReadOnly": mounts}},
	}
	for k, w := range want {
		if !reflect.DeepEqual(m[k], w) {
			got, _ := json.Marshal(m[k])
			t.Errorf("%s: %s", k, got)
		}
	}
	var got []string
	for _, s := range m["steps"].([]any) {
		s := s.(map[string]any)
		got = append(got, fmt.Sprintf("%v %v %v %v", s["seq"], s["displayName"], s["target"], s["initContainers"]))
	}
	if w := []string{"1 Initialize containers <nil> true", "2 Checkout self <nil> <nil>", "3 test <nil> <nil>", "4 lint tools <nil>",
		"5 host host <nil>", "6 again sdk <nil>"}; !reflect.DeepEqual(got, w) {
		t.Fatalf("steps %q, want %q", got, w)
	}
	init := m["steps"].([]any)[0].(map[string]any)
	if init["kind"] != "task" || init["condition"] != "succeeded()" || !reflect.DeepEqual(init["task"],
		map[string]any{"name": "InitializeContainers", "version": "1.0.0", "handler": "native"}) {
		t.Fatalf("init step %v", init)
	}

	// A job without containers keeps its message as before: no targets, no init step.
	plain := job("Plain")
	plain.Steps = []*plan.Step{{Kind: plan.StepTask, DisplayName: "a", Condition: "succeeded()", Enabled: true, Task: "BashScript", Major: 1, Version: "1.0.0", Target: "host"}}
	m = asJSON(t, rc.jobMessage(&instance{RunJob: store.RunJob{ID: 5, Name: "Plain"}, job: plain, stage: ps}, 43, nil, nil, "")).(map[string]any)
	if _, ok := m["targets"]; ok || m["container"] != nil || len(m["steps"].([]any)) != 1 {
		t.Fatalf("plain message %v", m)
	}
}

// TestContainerConnectionRefs: the registry connections that the endpoints of the containers a
// dispatch starts name, after macros, reach the dispatch's connection refs like a step's
// connection inputs, so the claim delivers them; a disabled step's target adds none.
func TestContainerConnectionRefs(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"acr", "hub"} {
		if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: "registry",
			URL: "https://" + name + ".example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
			t.Fatal(err)
		}
	}
	j, res := containerPlanJob()
	j.Variables = planVars("reg", "hub")
	p := newPlan(stage("Build", nil, j))
	p.Resources.Containers = res
	run := f.newRun(p)
	f.reconcile(run.ID)
	ds := f.dispatchOf(run.ID, f.instance(run.ID, "Build", "").ID)
	if len(ds) != 1 {
		t.Fatalf("%d dispatches", len(ds))
	}
	var got string
	if err := f.db.QueryRow(ctx, "SELECT connection_refs::text FROM dispatches WHERE id = $1", ds[0].ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := `{"acr": "registry", "hub": "registry"}`; got != want {
		t.Errorf("connection_refs %s, want %s", got, want)
	}
}
