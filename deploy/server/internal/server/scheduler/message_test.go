// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/pipeline/plan"
	"minzo.dev/minzo/internal/server/store"
)

// asJSON is v through a JSON round trip, as the agent reads it.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStoredMessage(t *testing.T) {
	f := newFixture(t)
	f.s.o.PublicURL = "https://ci.example/"
	self, tmpl := strings.Repeat("a", 40), strings.Repeat("b", 40)
	j := job("Compile")
	j.DisplayName = "Compile the app"
	j.Steps = []*plan.Step{
		{Kind: plan.StepCheckout, DisplayName: "Checkout self", Condition: "succeeded()", Enabled: true, Repository: "self",
			Checkout: map[string]string{"path": "s", "clean": "true"}},
		{Kind: plan.StepTask, DisplayName: "Off", Condition: "succeeded()", Task: "Bash", Major: 1, Version: "1.0.0"},
		{Kind: plan.StepTask, Name: "meta", DisplayName: "Build", Condition: "always()", ContinueOnError: true, Enabled: true,
			TimeoutInMinutes: 5, RetryCountOnTaskFailure: 2, Task: "Bash", Major: 1, Version: "1.0.0",
			Inputs: map[string]string{"script": "make"}, Env: map[string]string{"GOFLAGS": "-mod=mod"}},
	}
	p := newPlan(stage("Build", nil, j))
	p.Resources.Repositories = []plan.Repository{{Alias: "templates", Name: "platform/templates", Type: "git", Ref: "refs/tags/v1", SHA: tmpl}}
	p.Resources.Pipelines = []plan.Pipeline{{Alias: "web", Source: "web"}, {Alias: "api", Source: "api"}}
	run := f.newRun(p, func(r *store.NewRun) {
		r.Resources = map[string]any{
			"self":      map[string]any{"repository": f.pipeline.RepositoryID, "sha": self, "ref": "refs/heads/main"},
			"templates": map[string]any{"repository": f.pipeline.RepositoryID + 1, "sha": tmpl, "ref": "refs/tags/v1"},
			"api":       map[string]any{"pipeline": 5, "run": 9},
		}
	})
	f.reconcile(run.ID)

	d := f.dispatches(run.ID)[0]
	m := f.message(d.ID)
	git := fmt.Sprintf("https://ci.example/api/agent/v1/git/%d/", d.ID)
	want := asJSON(t, map[string]any{
		"run": map[string]any{"id": run.ID, "buildNumber": "20261022.1", "isRedeploy": false, "reason": "Manual", "attempt": 1},
		"job": map[string]any{"name": "Compile", "kind": "job", "displayName": "Compile the app", "pool": "linux"},
		"repositories": []any{
			map[string]any{"alias": "self", "url": git + "self.git", "sha": self, "ref": "refs/heads/main", "name": "platform/app"},
			map[string]any{"alias": "templates", "url": git + "templates.git", "sha": tmpl, "ref": "refs/tags/v1", "name": "platform/templates"},
		},
		"secrets": map[string]any{}, "container": nil, "services": map[string]any{}, "connections": map[string]any{},
		"pipelineResources": []any{"api", "web"},
		"steps": []any{
			map[string]any{"seq": 1, "kind": "checkout", "alias": "self", "path": "s", "clean": "true", "displayName": "Checkout self",
				"condition": "succeeded()", "continueOnError": false, "timeoutInMinutes": 0},
			map[string]any{"seq": 2, "kind": "task", "name": "meta", "displayName": "Build", "condition": "always()", "continueOnError": true,
				"timeoutInMinutes": 5, "retryCountOnTaskFailure": 2, "task": map[string]any{"name": "Bash", "version": "1.0.0", "handler": "native"},
				"inputs": map[string]any{"script": "make"}, "env": map[string]any{"GOFLAGS": "-mod=mod"}},
		},
	}).(map[string]any)
	if _, ok := m["variables"].(map[string]any); !ok {
		t.Fatalf("message variables %v", m["variables"])
	}
	delete(m, "variables")
	if !reflect.DeepEqual(m, want) {
		got, _ := json.MarshalIndent(m, "", "  ")
		exp, _ := json.MarshalIndent(want, "", "  ")
		t.Fatalf("message\n%s\nwant\n%s", got, exp)
	}
}

// The message builder U7 calls for a deployment dispatch: steps of the hooks it runs, each named
// by its hook, and no cycle.
func TestDeploymentMessage(t *testing.T) {
	d := job("Farm")
	d.Kind, d.Environment = plan.KindDeployment, &plan.Environment{Name: "production", ResourceType: "virtualMachine"}
	step := func(name string, enabled bool) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, Name: name, DisplayName: name, Condition: "succeeded()", Enabled: enabled, Task: "Bash",
			Major: 1, Version: "1.0.0"}
	}
	d.Deployment = &plan.Deployment{Strategy: "rolling", Hooks: map[string]*plan.Hook{
		"preDeploy": {Steps: []*plan.Step{step("stop", true), step("skip", false)}},
		"deploy":    {Steps: []*plan.Step{step("copy", true)}},
		"onFailure": {Steps: []*plan.Step{step("notify", true)}},
	}}
	ps := stage("Release", nil, d)
	rc := &runCtx{snapshot: &snapshot{run: store.Run{ID: 4, BuildNumber: "7", Reason: "Manual"}, plan: newPlan(ps)},
		o: Options{PublicURL: "https://ci.example"}}
	in := &instance{RunJob: store.RunJob{ID: 3, Name: "Farm"}, job: d, stage: ps}

	m := asJSON(t, rc.jobMessage(in, 42, map[string]string{"Environment.Name": "production"},
		[]string{"preDeploy", "deploy", "routeTraffic", "postRouteTraffic"}, "web-01")).(map[string]any)
	wantJob := asJSON(t, map[string]any{"name": "Farm", "kind": "deployment", "displayName": "Farm", "hooks": []string{"preDeploy", "deploy"}, "pool": "",
		"strategy": "rolling", "environment": map[string]any{"name": "production", "resourceName": "web-01"}})
	if !reflect.DeepEqual(m["job"], wantJob) {
		t.Fatalf("job %v, want %v", m["job"], wantJob)
	}
	steps := func(m map[string]any) []string {
		var got []string
		for _, s := range m["steps"].([]any) {
			s := s.(map[string]any)
			got = append(got, fmt.Sprintf("%v %v %v", s["seq"], s["hook"], s["displayName"]))
		}
		return got
	}
	if got, want := steps(m), []string{"1 preDeploy stop", "2 deploy copy"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	if got := m["pipelineResources"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatalf("pipelineResources %v, want []", got)
	}

	// A deploy hook with AutoDownload downloads the run's artifacts first, as a step of its own (R14).
	d.Deployment.Hooks["deploy"].AutoDownload = true
	m = asJSON(t, rc.jobMessage(in, 44, nil, []string{"preDeploy", "deploy"}, "web-01")).(map[string]any)
	if got, want := steps(m), []string{"1 preDeploy stop", "2 deploy Download artifacts", "3 deploy copy"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("auto download steps %v, want %v", got, want)
	}
	want := asJSON(t, map[string]any{"seq": 2, "kind": "task", "hook": "deploy", "displayName": "Download artifacts",
		"condition": "succeeded()", "continueOnError": false, "timeoutInMinutes": 0, "retryCountOnTaskFailure": 0,
		"autoDownload": true, "task": map[string]any{"name": "ArtifactDownload", "version": "1.0.0", "handler": "native"},
		"inputs": map[string]any{"buildType": "current"}, "env": map[string]any{}})
	if got := m["steps"].([]any)[1]; !reflect.DeepEqual(got, want) {
		t.Fatalf("download step %v, want %v", got, want)
	}

	m = asJSON(t, rc.jobMessage(in, 43, nil, []string{"onFailure"}, "web-01")).(map[string]any)
	if s := m["steps"].([]any); len(s) != 1 || s[0].(map[string]any)["hook"] != "onFailure" {
		t.Fatalf("on failure steps %v", s)
	}
}

// The job's workspace and the readonly names of every scope reach the agent (KTD10); TestStoredMessage
// covers a job with neither, which sends no such keys.
func TestMessageWorkspaceAndReadOnly(t *testing.T) {
	val := func(s string) *string { return &s }
	j := job("Compile")
	j.Workspace = &plan.Workspace{Clean: "all"}
	j.Variables = []plan.Variable{{Name: "Tier", Value: val("web"), Readonly: true}, {Name: "Free", Value: val("x")}}
	ps := stage("Build", nil, j)
	ps.Variables = []plan.Variable{{Name: "TIER", Value: val("db"), Readonly: true}}
	p := newPlan(ps)
	p.Variables = []plan.Variable{{Name: "Region", Value: val("kul"), Readonly: true}}
	rc := &runCtx{snapshot: &snapshot{run: store.Run{ID: 4, BuildNumber: "7", Reason: "Manual"}, plan: p},
		o: Options{PublicURL: "https://ci.example"}}
	in := &instance{RunJob: store.RunJob{ID: 3, Name: "Compile"}, job: j, stage: ps}

	m := asJSON(t, rc.jobMessage(in, 42, nil, nil, "")).(map[string]any)
	if got := m["job"].(map[string]any)["workspace"]; !reflect.DeepEqual(got, map[string]any{"clean": "all"}) {
		t.Fatalf("job.workspace %v", got)
	}
	if got, want := m["readOnlyVariables"], []any{"Region", "TIER"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("readOnlyVariables %v, want %v", got, want)
	}
}

// Each PipelineCache step gets a post-job step that saves its cache after the job's last step,
// newest first, run only while the job succeeds (R13, KTD7).
func TestMessageCacheSteps(t *testing.T) {
	step := func(task, name string, enabled bool) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, DisplayName: name, Condition: "succeeded()", Enabled: enabled, Task: task,
			Major: 1, Version: "1.0.2", Inputs: map[string]string{"key": name, "path": "p"}}
	}
	j := job("Compile")
	j.Steps = []*plan.Step{step("PipelineCache", "Cache npm", true), step("Bash", "Build", true),
		step("PipelineCache", "Cache nuget", true), step("PipelineCache", "Off", false)}
	ps := stage("Build", nil, j)
	rc := &runCtx{snapshot: &snapshot{run: store.Run{ID: 4, BuildNumber: "7", Reason: "Manual"}, plan: newPlan(ps)},
		o: Options{PublicURL: "https://ci.example"}}
	in := &instance{RunJob: store.RunJob{ID: 3, Name: "Compile"}, job: j, stage: ps}

	m := asJSON(t, rc.jobMessage(in, 42, nil, nil, "")).(map[string]any)
	var got []string
	for _, s := range m["steps"].([]any) {
		s := s.(map[string]any)
		got = append(got, fmt.Sprintf("%v %v %v", s["seq"], s["displayName"], s["postCache"]))
	}
	want := []string{"1 Cache npm <nil>", "2 Build <nil>", "3 Cache nuget <nil>", "4 Post-job: Cache nuget 3", "5 Post-job: Cache npm 1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	post := asJSON(t, map[string]any{"seq": 5, "kind": "task", "displayName": "Post-job: Cache npm", "condition": "succeeded()",
		"continueOnError": false, "timeoutInMinutes": 0, "retryCountOnTaskFailure": 0, "postCache": 1,
		"task":   map[string]any{"name": "PipelineCache", "version": "1.0.2", "handler": "native"},
		"inputs": map[string]any{}, "env": map[string]any{}})
	if got := m["steps"].([]any)[4]; !reflect.DeepEqual(got, post) {
		t.Fatalf("post step %v, want %v", got, post)
	}
}

// jobMessage is message with the containers worked out from the job.
func (rc *runCtx) jobMessage(in *instance, id int64, vars map[string]string, hooks []string, target string) jobMessage {
	return rc.message(in, id, vars, hooks, target, rc.containers(in.job, jobSteps(in.job, hooks), vars))
}
