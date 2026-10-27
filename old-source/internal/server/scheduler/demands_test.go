// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"reflect"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// TestTaskDemands: the manifest demands of a job's task steps join each dispatch an agent pool
// routes, once in any letter case; a dispatch pinned to a target agent gets none (R29).
func TestTaskDemands(t *testing.T) {
	f := newFixture(t)
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.s.o.Tasks = cat
	step := func(task string, enabled bool) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, DisplayName: task, Condition: "succeeded()", Enabled: enabled, Task: task,
			Major: 1, Version: "1.0.0", Inputs: map[string]string{}}
	}
	bash := job("Bash")
	bash.Steps = []*plan.Step{step("BashScript", true), step("BashScript", true)}
	iis := job("IIS")
	iis.Steps = []*plan.Step{step("IISSiteManage", true)}
	image := job("Image")
	image.Pool = &plan.Pool{Name: "linux", Demands: []string{"DOCKER"}}
	image.Steps = []*plan.Step{step("ContainerImage", true), step("ComposeServices", true)}
	off := job("Off")
	off.Steps = []*plan.Step{step("IISSiteDeploy", false)}
	web := deployment("Web", plan.Environment{Name: "staging"}, "runOnce", "")
	web.Deployment.Hooks["deploy"].Steps = []*plan.Step{step("IISSiteDeploy", true)}
	f.fleet("web-01")
	vms := deployment("Fleet", vmEnv("iis"), "runOnce", "")
	vms.Deployment.Hooks["deploy"].Steps = []*plan.Step{step("IISSiteDeploy", true)}

	run := f.newRun(newPlan(stage("Build", nil, bash, iis, image, off), stage("Deploy", nil, web), stage("Targets", nil, vms)))
	f.reconcile(run.ID)
	windows := []string{"Agent.OS -equals Windows"}
	for name, want := range map[string][]string{"Bash": {"bash"}, "IIS": windows, "Image": {"DOCKER"}, "Off": {}, "Web": windows, "Fleet": {}} {
		ds := f.dispatchOf(run.ID, f.instance(run.ID, name, "").ID)
		if len(ds) != 1 {
			t.Fatalf("%s: %d dispatches", name, len(ds))
		}
		var got []string
		if err := f.db.QueryRow(ctx, "SELECT demands FROM dispatches WHERE id = $1", ds[0].ID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: demands %q, want %q", name, got, want)
		}
	}
	// The stored Plan keeps the job's own demands.
	if d := image.Pool.Demands; !reflect.DeepEqual(d, []string{"DOCKER"}) {
		t.Errorf("job demands changed to %q", d)
	}
}
