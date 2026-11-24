// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/expr"
	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/protocol"
	"minzo.dev/minzo/internal/server/store"
)

// odrow is dispatch id of job instance job with hook, target and outputs.
func odrow(id, job int64, hook, target string, outputs map[string]string) store.Dispatch {
	d := drow(id, job, "finished")
	d.Hook, d.TargetName, d.Outputs = hook, target, outputs
	return d
}

// contextSnapshot is a run with three stages: Build (a plain job, a matrix job, a resourceless and
// a VM deployment, and Release after all four), Deploy after Build, and Later after Deploy.
func contextSnapshot() *snapshot {
	val := func(name, value string) plan.Variable { return plan.Variable{Name: name, Value: &value} }
	runtime := plan.Variable{Name: "later", Value: ptr("$[ variables.root ]"), Runtime: true}

	test := job("Test")
	test.Strategy = &plan.Strategy{Matrix: []plan.Leg{{Name: "linux"}, {Name: "windows"}}}
	web := job("Web")
	web.Kind, web.Environment = plan.KindDeployment, &plan.Environment{Name: "staging"}
	web.Deployment = &plan.Deployment{Strategy: "runOnce", Hooks: map[string]*plan.Hook{
		"deploy": {Steps: []*plan.Step{{Kind: plan.StepTask, Name: "meta"}}}}}
	farm := job("Farm")
	farm.Kind, farm.Environment = plan.KindDeployment, &plan.Environment{Name: "production", Tags: "web"}
	farm.Deployment = &plan.Deployment{Strategy: "rolling", Hooks: map[string]*plan.Hook{
		"deploy":    {Steps: []*plan.Step{{Kind: plan.StepTask, Name: "meta"}}},
		"onFailure": {Steps: []*plan.Step{{Kind: plan.StepTask, Name: "notify"}}}}}
	release := job("Release", "Compile", "Test", "Web", "Farm")
	release.Variables = []plan.Variable{val("release", "yes"), val("shared", "job"), runtime}

	build := stage("Build", nil, job("Compile"), test, web, farm, release)
	build.Variables = []plan.Variable{val("shared", "stage")}
	deploy := stage("Deploy", []string{"Build"}, job("Show"))
	p := newPlan(build, deploy, stage("Later", []string{"Deploy"}, job("End")))
	p.Variables = []plan.Variable{val("root", "r"), val("shared", "root")}

	s := &snapshot{
		run: store.Run{ID: 1, PipelineID: 7, Pipeline: "app", Project: "platform", Status: "running",
			BuildNumber: "20261022.1", Reason: "Manual", SourceBranch: "refs/heads/main", SourceSHA: strings.Repeat("a", 40),
			Variables: json.RawMessage(`{"queued": "q", "shared": "queued"}`)},
		plan: p,
		stages: []store.RunStage{srow(1, "Build", "completed", protocol.Failed), srow(2, "Deploy", "running"),
			srow(3, "Later", "pending")},
		jobs: []store.RunJob{
			jrow(10, 1, "Compile", "completed", protocol.Succeeded),
			jrow(11, 1, "Test", "completed", protocol.Succeeded),
			jrow(12, 1, "Test", "completed", protocol.Failed),
			jrow(13, 1, "Web", "completed", protocol.Succeeded),
			jrow(14, 1, "Farm", "completed", protocol.Failed),
			jrow(15, 1, "Release", "completed", protocol.Succeeded),
			jrow(20, 2, "Show", "pending"),
			jrow(30, 3, "End", "pending"),
		},
		dispatches: []store.Dispatch{
			odrow(100, 10, "job", "", map[string]string{"meta.version": "1.4"}),
			odrow(101, 11, "job", "", map[string]string{"meta.os": "linux"}),
			odrow(102, 12, "job", "", map[string]string{"meta.os": "windows"}),
			odrow(103, 13, "lifecycle", "", map[string]string{"meta.version": "2.0"}),
			odrow(104, 14, "lifecycle", "web-01", map[string]string{"meta.version": "3.0"}),
			odrow(105, 14, "on_failure", "web-01", map[string]string{"notify.sent": "yes"}),
			odrow(106, 15, "job", "", map[string]string{"calc.semver": "1.4.2"}),
		},
	}
	pl := store.Pipeline{ID: 7, Name: "app", Project: "platform", Repo: "platform/app"}
	// "queued" is a pipeline settings variable, so a queue-time value for it is a declared override
	// a condition may read; a name the pipeline declares nowhere is dropped before it reaches here.
	s.vars = runVars{pre: predefinedOf(s.run, pl, store.Connection{}, ""), settings: map[string]string{"queued": "base"}}
	return s
}

func TestConditionContexts(t *testing.T) {
	s := contextSnapshot()
	s.jobs[1].Instance, s.jobs[2].Instance = "linux", "windows"
	jobIn := func(stage, name string) *condition {
		return s.jobCondition(s.stageByName(stage), planJob(s.planStage(stage), name))
	}
	for _, c := range []struct {
		name, text string
		cond       *condition
		want       string // the value as text
		err        string // a substring of the error
	}{
		{name: "a job output", cond: jobIn("Build", "Release"), text: "dependencies.Compile.outputs['meta.version']", want: "1.4"},
		{name: "a result, in any letter case", cond: jobIn("Build", "Release"), text: "dependencies.compile.result", want: protocol.Succeeded},
		{name: "a matrix job's result rolls its legs up", cond: jobIn("Build", "Release"), text: "dependencies.Test.result", want: protocol.Failed},
		{name: "a matrix leg's output", cond: jobIn("Build", "Release"), text: "dependencies.Test.outputs['windows.meta.os']", want: "windows"},
		{name: "a resourceless deployment's output", cond: jobIn("Build", "Release"), text: "dependencies.Web.outputs['Web.meta.version']", want: "2.0"},
		{name: "a VM deployment's output names its hook and resource", cond: jobIn("Build", "Release"),
			text: "dependencies.Farm.outputs['deploy_web-01.meta.version']", want: "3.0"},
		{name: "an outcome hook's output", cond: jobIn("Build", "Release"),
			text: "dependencies.Farm.outputs['onFailure_web-01.notify.sent']", want: "yes"},
		{name: "a job that is not a dependency is not there", cond: jobIn("Build", "Release"), text: "dependencies.Show.result", want: ""},
		{name: "a status function refuses a job that is not a direct dependency", cond: jobIn("Build", "Release"),
			text: "succeeded('Show')", err: "'Show' is not a direct dependency"},
		{name: "a stage condition reads a job's output under its name", cond: s.stageCondition(s.planStage("Deploy")),
			text: "dependencies.Build.outputs['Compile.meta.version']", want: "1.4"},
		{name: "a stage condition reads a leg's output", cond: s.stageCondition(s.planStage("Deploy")),
			text: "dependencies.Build.outputs['Test.linux.meta.os']", want: "linux"},
		{name: "a stage condition reads a deployment's own key", cond: s.stageCondition(s.planStage("Deploy")),
			text: "dependencies.Build.outputs['Web.Web.meta.version']", want: "2.0"},
		{name: "a stage condition reads a stage result", cond: s.stageCondition(s.planStage("Deploy")),
			text: "dependencies.Build.result", want: protocol.Failed},
		{name: "a stage condition has no stageDependencies", cond: s.stageCondition(s.planStage("Later")),
			text: "stageDependencies.Build", err: "unrecognized value 'stageDependencies'"},
		{name: "stageDependencies reads a job of a stage the job's stage depends on", cond: jobIn("Deploy", "Show"),
			text: "stageDependencies.Build.Release.outputs['calc.semver']", want: "1.4.2"},
		{name: "stageDependencies reads a job result", cond: jobIn("Deploy", "Show"),
			text: "stageDependencies.Build.Test.result", want: protocol.Failed},
		{name: "stageDependencies holds direct dependencies only", cond: jobIn("Later", "End"),
			text: "stageDependencies.Build.Compile.result", want: ""},
		{name: "a condition reads a predefined variable", cond: jobIn("Build", "Release"),
			text: "variables['Build.SourceBranch']", want: "refs/heads/main"},
		{name: "a condition reads the run id", cond: s.stageCondition(s.planStage("Deploy")), text: "variables['Build.BuildId']", want: "1"},
		{name: "a condition reads a queue-time variable", cond: jobIn("Build", "Release"), text: "variables.queued", want: "q"},
		{name: "a job condition reads its job's variable", cond: jobIn("Build", "Release"), text: "variables.release", want: "yes"},
		{name: "the job scope wins", cond: jobIn("Build", "Release"), text: "variables.shared", want: "job"},
		{name: "a stage condition reads its stage's scope", cond: s.stageCondition(s.planStage("Build")), text: "variables.shared", want: "stage"},
		{name: "another stage's scope is not there", cond: jobIn("Deploy", "Show"), text: "variables.shared", want: "root"},
		{name: "a $[ ] value is not known before its job starts", cond: jobIn("Build", "Release"), text: "variables.later", want: ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, err := c.cond.value(c.text)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want %q", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := expr.ToString(v); !ok || got != c.want {
				t.Fatalf("%s = %q (%v), want %q", c.text, got, ok, c.want)
			}
		})
	}
}

// In a redeploy run a status function or dependencies.<name> that names a stage or job the
// rewrite removed sees a dependency with an empty result instead of an evaluation error (R27).
func TestRedeployRemovedDependency(t *testing.T) {
	s := contextSnapshot()
	s.run.Reason = "Redeploy"
	release := s.jobCondition(s.stageByName("Build"), planJob(s.planStage("Build"), "Release"))
	deploy := s.stageCondition(s.planStage("Deploy"))
	for _, c := range []struct {
		name, text string
		cond       *condition
		want       string
	}{
		{"succeeded names a removed stage", "succeeded('Package')", deploy, "False"},
		{"failed names a removed stage", "failed('Package')", deploy, "False"},
		{"a removed name beside a direct dependency", "failed('Build', 'Package')", deploy, "True"},
		{"succeeded names a removed job", "succeeded('Show')", release, "False"},
		{"a removed stage's result", "dependencies.Package.result", deploy, ""},
		{"a removed stage's output", "dependencies.Package.outputs['Compile.meta.version']", deploy, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, err := c.cond.value(c.text)
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := expr.ToString(v); !ok || got != c.want {
				t.Fatalf("%s = %q (%v), want %q", c.text, got, ok, c.want)
			}
		})
	}
}
