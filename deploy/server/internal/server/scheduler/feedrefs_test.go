// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// TestPackageFeedRefs: a dispatch records each package-feed connection of a comma-separated
// input, a name from a variable expanded, and the start of the job re-checks each name.
func TestPackageFeedRefs(t *testing.T) {
	f := newFixture(t)
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.s.o.Tasks = cat
	for name, kind := range map[string]string{"npm-a": "package-feed", "npm-b": "package-feed", "acr": "registry"} {
		if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: "https://" + name + ".example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
			t.Fatal(err)
		}
	}
	step := func(inputs map[string]string) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, DisplayName: "Auth", Condition: "succeeded()", Enabled: true, Task: "NpmFeedAuth",
			Major: 1, Version: "1.0.0", Inputs: inputs}
	}
	npm := job("Npm")
	npm.Variables = planVars("second", "npm-b")
	npm.Steps = []*plan.Step{step(map[string]string{"workingFile": ".npmrc", "customEndpoint": "npm-a, $(second)"})}
	missing := job("Missing")
	missing.Steps = []*plan.Step{step(map[string]string{"workingFile": ".npmrc", "customEndpoint": "npm-a,nosuch"})}
	kind := job("Kind")
	kind.Steps = []*plan.Step{step(map[string]string{"workingFile": ".npmrc", "customEndpoint": "npm-b,acr"})}

	run := f.newRun(newPlan(stage("Build", nil, npm, missing, kind)))
	f.reconcile(run.ID)
	ds := f.dispatchOf(run.ID, f.instance(run.ID, "Npm", "").ID)
	if len(ds) != 1 {
		t.Fatalf("%d dispatches", len(ds))
	}
	var got string
	if err := f.db.QueryRow(ctx, "SELECT connection_refs::text FROM dispatches WHERE id = $1", ds[0].ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := `{"npm-a": "package-feed", "npm-b": "package-feed"}`; got != want {
		t.Errorf("connection_refs %s, want %s", got, want)
	}
	f.wantFailed(f.instance(run.ID, "Missing", ""), "connection 'nosuch' does not exist in project 'platform'")
	f.wantFailed(f.instance(run.ID, "Kind", ""), "connection 'acr' is a registry connection, not package-feed")
}
