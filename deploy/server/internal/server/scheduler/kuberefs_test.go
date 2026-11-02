// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// TestKubernetesRefs: a dispatch records the kubernetes and registry connections of a
// K8sManifest step, and the start of the job refuses a connection of another kind.
func TestKubernetesRefs(t *testing.T) {
	f := newFixture(t)
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.s.o.Tasks = cat
	for name, kind := range map[string]string{"prod": "kubernetes", "acr": "registry"} {
		if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: name, Kind: kind,
			URL: "https://" + name + ".example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
			t.Fatal(err)
		}
	}
	step := func(inputs map[string]string) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, DisplayName: "Secret", Condition: "succeeded()", Enabled: true, Task: "K8sManifest",
			Major: 1, Version: "1.0.0", Inputs: inputs}
	}
	deploy := job("Deploy")
	deploy.Steps = []*plan.Step{step(map[string]string{"action": "createSecret", "kubernetesServiceConnection": "prod",
		"secretName": "pull", "dockerRegistryEndpoint": "acr"})}
	kind := job("Kind")
	kind.Steps = []*plan.Step{step(map[string]string{"action": "delete", "kubernetesServiceConnection": "acr", "arguments": "pod x"})}

	run := f.newRun(newPlan(stage("Deploy", nil, deploy, kind)))
	f.reconcile(run.ID)
	ds := f.dispatchOf(run.ID, f.instance(run.ID, "Deploy", "").ID)
	if len(ds) != 1 {
		t.Fatalf("%d dispatches", len(ds))
	}
	var got string
	if err := f.db.QueryRow(ctx, "SELECT connection_refs::text FROM dispatches WHERE id = $1", ds[0].ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := `{"acr": "registry", "prod": "kubernetes"}`; got != want {
		t.Errorf("connection_refs %s, want %s", got, want)
	}
	f.wantFailed(f.instance(run.ID, "Kind", ""), "connection 'acr' is a registry connection, not kubernetes")
}
