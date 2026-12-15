// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/tasks"
)

// TestConnectionRefs covers R25 and KTD5: a dispatch records the connections, a cloud one among them,
// its enabled steps name, a name from a pipeline variable expanded, as kind by name; a deployment
// records those of the hooks it runs, and a job that names none stores NULL.
func TestConnectionRefs(t *testing.T) {
	f := newFixture(t)
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.s.o.Tasks = cat
	for name, kind := range map[string]string{"acr": "registry", "api": "generic", "unused": "registry"} {
		if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: "https://" + name + ".example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
			t.Fatal(err)
		}
	}
	aws := "aws"
	if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: "prod-aws", Kind: "cloud", Provider: &aws,
		Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	step := func(task string, enabled bool, inputs map[string]string) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, DisplayName: task, Condition: "succeeded()", Enabled: enabled, Task: task,
			Major: 1, Version: "1.0.0", Inputs: inputs}
	}
	image := job("Image")
	image.Variables = planVars("registry", "acr")
	image.Steps = []*plan.Step{
		{Kind: plan.StepCheckout, Repository: "self", Condition: "succeeded()", Enabled: true},
		step("Docker", true, map[string]string{"containerRegistry": "$(registry)", "command": "push"}),
		step("HttpRequest", true, map[string]string{"serviceConnection": "api"}),
		step("Docker", false, map[string]string{"containerRegistry": "unused", "command": "push"}),
	}
	cloud := job("Cloud")
	cloud.Steps = []*plan.Step{step("CloudCommand", true, map[string]string{"cloudConnection": "prod-aws", "command": "s3"})}
	plain := job("Plain")
	plain.Steps = []*plan.Step{step("BashScript", true, map[string]string{"script": "true"})}
	web := deployment("Web", plan.Environment{Name: "staging"}, "runOnce", "")
	web.Deployment.Hooks["deploy"].Steps = []*plan.Step{step("HttpRequest", true, map[string]string{"serviceConnection": "API"})}

	run := f.newRun(newPlan(stage("Build", nil, image, cloud, plain), stage("Deploy", nil, web)))
	f.reconcile(run.ID)
	for name, want := range map[string]string{"Image": `{"acr": "registry", "api": "generic"}`, "Cloud": `{"prod-aws": "cloud"}`, "Plain": "", "Web": `{"API": "generic"}`} {
		in := f.instance(run.ID, name, "")
		ds := f.dispatchOf(run.ID, in.ID)
		if len(ds) != 1 {
			t.Fatalf("%s: %+v with %d dispatches", name, in, len(ds))
		}
		var got *string
		if err := f.db.QueryRow(ctx, "SELECT connection_refs::text FROM dispatches WHERE id = $1", ds[0].ID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (want == "") || got != nil && *got != want {
			t.Errorf("%s: connection_refs %v, want %q", name, got, want)
		}
	}
}
