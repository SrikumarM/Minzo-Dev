// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// srow is stage row id; a result completes it.
func srow(id int64, name, status string, result ...string) store.RunStage {
	st := store.RunStage{ID: id, Name: name, Status: status}
	if len(result) > 0 {
		st.Result = &result[0]
	}
	return st
}

// jrow is job instance row id of stage row stage; a result completes it.
func jrow(id, stage int64, name, status string, result ...string) store.RunJob {
	j := store.RunJob{ID: id, StageID: stage, Name: name, Status: status, Position: 1, Total: 1, Kind: "job"}
	if len(result) > 0 {
		j.Result = &result[0]
	}
	return j
}

// drow is dispatch id of job instance job.
func drow(id, job int64, status string) store.Dispatch {
	return store.Dispatch{ID: id, JobID: &job, Status: status, Hook: "job"}
}

// twoStages is Build (Compile) and Deploy (Ship) after it, changed by mod.
func twoStages(mod func(build, deploy *plan.Stage)) *plan.Plan {
	b, d := stage("Build", nil, job("Compile")), stage("Deploy", []string{"Build"}, job("Ship"))
	if mod != nil {
		mod(b, d)
	}
	return newPlan(b, d)
}

func TestDecide(t *testing.T) {
	at := time.Date(2026, 10, 22, 8, 30, 0, 0, time.UTC)
	running := store.Run{ID: 1, Status: "running"}
	canceled := store.Run{ID: 1, Status: "running", CancelRequestedAt: &at}
	fork := json.RawMessage(`{"number": 7, "isFork": true}`)
	redeploy := store.Run{ID: 1, Status: "running", Reason: "Redeploy", RedeployOfRunID: ptr[int64](9)}
	deploy := func(j store.RunJob) store.RunJob { j.Kind = "deployment"; return j }
	for _, c := range []struct {
		name       string
		run        store.Run
		plan       *plan.Plan
		planErr    error
		stages     []store.RunStage
		jobs       []store.RunJob
		dispatches []store.Dispatch
		want       []action
	}{
		{
			name: "a queued run without a plan fails", run: store.Run{ID: 1, Status: "queued"},
			planErr: errors.New("the run has no plan"),
			want:    []action{{op: opFailRun, msg: "the run has no plan"}},
		},
		{
			name: "a queued run with a cancel request is skipped", run: store.Run{ID: 1, Status: "queued", CancelRequestedAt: &at},
			plan: twoStages(nil), want: []action{{op: opSkipRun}},
		},
		{
			name: "an unauthorized fork run waits", run: store.Run{ID: 1, Status: "queued", PullRequest: fork},
			plan: twoStages(nil), want: []action{{op: opWait, reason: "fork"}},
		},
		{
			name: "a waiting fork run stays", run: store.Run{ID: 1, Status: "queued", PullRequest: fork, WaitingReason: "fork"},
			plan: twoStages(nil),
		},
		{
			name: "an authorized fork run starts",
			run:  store.Run{ID: 1, Status: "queued", PullRequest: fork, WaitingReason: "fork", AuthorizedAt: &at},
			plan: twoStages(nil), want: []action{{op: opStartRun}},
		},
		{
			name: "a queued run starts", run: store.Run{ID: 1, Status: "queued", PullRequest: json.RawMessage(`{"isFork": false}`)},
			plan: twoStages(nil), want: []action{{op: opStartRun}},
		},
		{
			name: "the first stage starts and the second waits for it", run: running, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "pending"), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "pending"), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opStartStage, stage: "Build"}},
		},
		{
			name: "a stage with dependsOn [] starts beside the first", run: running,
			plan:   twoStages(func(_, d *plan.Stage) { d.DependsOn = []string{} }),
			stages: []store.RunStage{srow(1, "Build", "pending"), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "pending"), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opStartStage, stage: "Build"}, {op: opStartStage, stage: "Deploy"}},
		},
		{
			name: "a ready job starts and a running one advances", run: running,
			plan:   newPlan(stage("Build", nil, job("Compile"), job("Test"), job("Pack", "Compile"))),
			stages: []store.RunStage{srow(1, "Build", "running")},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "running"), jrow(11, 1, "Test", "pending"),
				jrow(12, 1, "Pack", "pending")},
			dispatches: []store.Dispatch{drow(100, 10, "running")},
			want:       []action{{op: opAdvance, job: 10}, {op: opStartJob, job: 11}},
		},
		{
			name: "a job waits for every instance of a matrix job it depends on", run: running,
			plan:   newPlan(stage("Build", nil, job("Compile"), job("Pack", "Compile"))),
			stages: []store.RunStage{srow(1, "Build", "running")},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(11, 1, "Compile", "running"),
				jrow(12, 1, "Pack", "pending")},
			want: []action{{op: opAdvance, job: 11}},
		},
		{
			name: "a failed job skips its dependent under succeeded()", run: running,
			plan:   newPlan(stage("Build", nil, job("Compile"), job("Pack", "Compile"))),
			stages: []store.RunStage{srow(1, "Build", "running")},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Failed), jrow(11, 1, "Compile", "completed", protocol.Succeeded),
				jrow(12, 1, "Pack", "pending")},
			want: []action{{op: opSkipJob, job: 12}},
		},
		{
			name: "every instance final completes the stage with the worst result", run: running,
			plan:   newPlan(stage("Build", nil, job("Compile"), job("Test"))),
			stages: []store.RunStage{srow(1, "Build", "running")},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.SucceededWithIssues),
				jrow(11, 1, "Test", "completed", protocol.Skipped)},
			want: []action{{op: opCompleteStage, stage: "Build", result: protocol.SucceededWithIssues}},
		},
		{
			name: "a failed stage skips the stage after it", run: running, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Failed), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Failed), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opSkipStage, stage: "Deploy"}},
		},
		{
			name: "failed() starts a stage after a failure", run: running,
			plan:   twoStages(func(_, d *plan.Stage) { d.Condition = "failed()" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Failed), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Failed), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opStartStage, stage: "Deploy"}},
		},
		{
			name: "dependencies.<name>.result reads a direct dependency", run: running,
			plan:   twoStages(func(_, d *plan.Stage) { d.Condition = "eq(dependencies.build.result, 'Failed')" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Failed), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Failed), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opStartStage, stage: "Deploy"}},
		},
		{
			name: "a condition naming a job that is not a direct dependency fails the job", run: running,
			plan: newPlan(stage("Build", nil, job("Compile"), func() *plan.Job {
				j := job("Pack")
				j.Condition = "succeeded('Compile')"
				return j
			}())),
			stages: []store.RunStage{srow(1, "Build", "running")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "running"), jrow(11, 1, "Pack", "pending")},
			want: []action{{op: opAdvance, job: 10}, {op: opFailJob, job: 11,
				msg: `condition "succeeded('Compile')" cannot be evaluated: column 1: succeeded(): 'Compile' is not a direct dependency`}},
		},
		{
			name: "a stage condition that does not parse fails the stage", run: running,
			plan:   twoStages(func(_, d *plan.Stage) { d.Condition = "eq(" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opFailStage, stage: "Deploy", msg: `condition "eq(" cannot be evaluated: column 4: unexpected end of expression`}},
		},
		{
			name: "every stage final finishes the run with the worst result", run: running, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.SucceededWithIssues), srow(2, "Deploy", "completed", protocol.Skipped)},
			want:   []action{{op: opFinishRun, result: protocol.SucceededWithIssues}},
		},
		{
			name: "a run whose stages were all skipped succeeds", run: running, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Skipped), srow(2, "Deploy", "completed", protocol.Skipped)},
			want:   []action{{op: opFinishRun, result: protocol.Succeeded}},
		},
		{
			name: "a redeploy whose deployments were all skipped fails (R44)", run: redeploy, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "completed", protocol.Skipped)},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded),
				deploy(jrow(20, 2, "Ship", "completed", protocol.Skipped)), deploy(jrow(21, 2, "Ship", "completed", protocol.Skipped))},
			want: []action{{op: opFinishRun, result: protocol.Failed, msg: nothingDeployed}},
		},
		{
			name: "a redeploy without deployment instances fails", run: redeploy, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "completed", protocol.Succeeded)},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded),
				jrow(20, 2, "Ship", "completed", protocol.Succeeded)},
			want: []action{{op: opFinishRun, result: protocol.Failed, msg: nothingDeployed}},
		},
		{
			name: "a redeploy with one deployment that ran ends as usual", run: redeploy, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "completed", protocol.Succeeded)},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded),
				deploy(jrow(20, 2, "Ship", "completed", protocol.Skipped)), deploy(jrow(21, 2, "Ship", "completed", protocol.Succeeded))},
			want: []action{{op: opFinishRun, result: protocol.Succeeded}},
		},
		{
			name: "a normal run whose deployments were all skipped ends as usual", run: running, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "completed", protocol.Skipped)},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded),
				deploy(jrow(20, 2, "Ship", "completed", protocol.Skipped))},
			want: []action{{op: opFinishRun, result: protocol.Succeeded}},
		},
		{
			name: "a redeploy dependsOn pruned to nothing starts its stage", run: redeploy,
			plan:   newPlan(stage("Deploy", []string{}, job("Ship"))),
			stages: []store.RunStage{srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{deploy(jrow(20, 2, "Ship", "pending"))},
			want:   []action{{op: opStartStage, stage: "Deploy"}},
		},
		{
			name: "a completed run is left alone", run: store.Run{ID: 1, Status: "completed", Result: ptr(protocol.Succeeded)},
			plan:   twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "completed", protocol.Succeeded)},
		},
		{
			name: "a run with a cancel request finishes Canceled", run: canceled, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "completed", protocol.Succeeded)},
			want:   []action{{op: opFinishRun, result: protocol.Canceled}},
		},
		{
			name: "a ready manual stage waits", run: running,
			plan:   twoStages(func(_, d *plan.Stage) { d.Trigger = "manual" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opWaitStage, stage: "Deploy"}},
		},
		{
			name: "a manual stage whose condition is false is skipped without waiting", run: running,
			plan:   twoStages(func(_, d *plan.Stage) { d.Trigger, d.Condition = "manual", "false" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opSkipStage, stage: "Deploy"}},
		},
		{
			name: "a waiting manual stage and the stages after it hold the run", run: running,
			plan: newPlan(stage("Build", nil, job("Compile")), func() *plan.Stage {
				s := stage("Release", []string{"Build"}, job("Ship"))
				s.Trigger = "manual"
				return s
			}(), stage("Verify", []string{"Release"}, job("Check"))),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Release", "waiting"),
				srow(3, "Verify", "pending")},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(20, 2, "Ship", "pending"),
				jrow(30, 3, "Check", "pending")},
			want: []action{{op: opWait, reason: "manual"}},
		},
		{
			name:   "a run already waiting for a manual stage stays",
			run:    store.Run{ID: 1, Status: "running", WaitingReason: "manual"},
			plan:   twoStages(func(_, d *plan.Stage) { d.Trigger = "manual" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "waiting")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(20, 2, "Ship", "pending")},
		},
		{
			name: "a waiting stage beside running work does not hold the run", run: running,
			plan:       twoStages(func(_, d *plan.Stage) { d.Trigger, d.DependsOn = "manual", []string{} }),
			stages:     []store.RunStage{srow(1, "Build", "running"), srow(2, "Deploy", "waiting")},
			jobs:       []store.RunJob{jrow(10, 1, "Compile", "running"), jrow(20, 2, "Ship", "pending")},
			dispatches: []store.Dispatch{drow(100, 10, "queued")},
			want:       []action{{op: opAdvance, job: 10}},
		},
		{
			name: "a started manual stage runs and the run no longer waits",
			run:  store.Run{ID: 1, Status: "running", WaitingReason: "manual"},
			plan: twoStages(func(_, d *plan.Stage) { d.Trigger = "manual" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded),
				{ID: 2, Name: "Deploy", Status: "waiting", WaitingReason: "manual", StartedByUserID: ptr[int64](5)}},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(20, 2, "Ship", "pending")},
			want: []action{{op: opStartStage, stage: "Deploy"}, {op: opWait}},
		},
		{
			name:   "a cancel skips a waiting manual stage",
			run:    store.Run{ID: 1, Status: "running", WaitingReason: "manual", CancelRequestedAt: &at},
			plan:   twoStages(func(_, d *plan.Stage) { d.Trigger, d.Condition = "manual", "always()" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Succeeded), srow(2, "Deploy", "waiting")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Succeeded), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opSkipStage, stage: "Deploy"}, {op: opWait}},
		},
		{
			name: "a cancel skips a pending manual stage even with always()", run: canceled,
			plan:   twoStages(func(_, d *plan.Stage) { d.Trigger, d.Condition = "manual", "always()" }),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Canceled), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Canceled), jrow(20, 2, "Ship", "pending")},
			want:   []action{{op: opSkipStage, stage: "Deploy"}},
		},
		{
			name: "a cancel cancels a job whose dispatch is still queued", run: canceled, plan: twoStages(nil),
			stages:     []store.RunStage{srow(1, "Build", "running"), srow(2, "Deploy", "pending")},
			jobs:       []store.RunJob{jrow(10, 1, "Compile", "running"), jrow(20, 2, "Ship", "pending")},
			dispatches: []store.Dispatch{drow(100, 10, "queued")},
			want:       []action{{op: opCancelJob, job: 10, ids: []int64{100}}},
		},
		{
			name: "a cancel flags a running dispatch and the job advances to its end", run: canceled, plan: twoStages(nil),
			stages:     []store.RunStage{srow(1, "Build", "running"), srow(2, "Deploy", "pending")},
			jobs:       []store.RunJob{jrow(10, 1, "Compile", "running"), jrow(20, 2, "Ship", "pending")},
			dispatches: []store.Dispatch{drow(100, 10, "running")},
			want:       []action{{op: opFlag, job: 10, ids: []int64{100}}, {op: opAdvance, job: 10, stop: true}},
		},
		{
			name: "a flagged dispatch is not flagged again", run: canceled, plan: twoStages(nil),
			stages: []store.RunStage{srow(1, "Build", "running"), srow(2, "Deploy", "pending")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "running"), jrow(20, 2, "Ship", "pending")},
			dispatches: []store.Dispatch{func() store.Dispatch {
				d := drow(100, 10, "running")
				d.CancelRequestedAt = &at
				return d
			}()},
			want: []action{{op: opAdvance, job: 10, stop: true}},
		},
		{
			name: "an always() job keeps running after a cancel", run: canceled,
			plan:       twoStages(func(b, _ *plan.Stage) { b.Jobs[0].Condition = "always()" }),
			stages:     []store.RunStage{srow(1, "Build", "running"), srow(2, "Deploy", "pending")},
			jobs:       []store.RunJob{jrow(10, 1, "Compile", "running"), jrow(20, 2, "Ship", "pending")},
			dispatches: []store.Dispatch{drow(100, 10, "queued")},
			want:       []action{{op: opAdvance, job: 10}},
		},
		{
			name: "a pending job is skipped after a cancel", run: canceled,
			plan:   newPlan(stage("Build", nil, job("Compile"), job("Pack", "Compile"))),
			stages: []store.RunStage{srow(1, "Build", "running")},
			jobs:   []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Canceled), jrow(11, 1, "Pack", "pending")},
			want:   []action{{op: opSkipJob, job: 11}},
		},
		{
			name: "an always() stage starts after a cancel and a default one is skipped", run: canceled,
			plan: newPlan(stage("Build", nil, job("Compile")), func() *plan.Stage {
				s := stage("Cleanup", []string{"Build"}, job("Clean"))
				s.Condition = "always()"
				return s
			}(), stage("Deploy", []string{"Build"}, job("Ship"))),
			stages: []store.RunStage{srow(1, "Build", "completed", protocol.Canceled), srow(2, "Cleanup", "pending"),
				srow(3, "Deploy", "pending")},
			jobs: []store.RunJob{jrow(10, 1, "Compile", "completed", protocol.Canceled), jrow(20, 2, "Clean", "pending"),
				jrow(30, 3, "Ship", "pending")},
			want: []action{{op: opStartStage, stage: "Cleanup"}, {op: opSkipStage, stage: "Deploy"}},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := decide(&snapshot{now: at, run: c.run, plan: c.plan, planErr: c.planErr, stages: c.stages, jobs: c.jobs,
				dispatches: c.dispatches})
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("decide =\n%s\nwant\n%s", fmt.Sprintf("%+v", got), fmt.Sprintf("%+v", c.want))
			}
		})
	}
}

func TestNewJobs(t *testing.T) {
	web := job("Web")
	web.Kind, web.Environment = plan.KindDeployment, &plan.Environment{Name: "production", ResourceName: "vm"}
	web.Strategy = &plan.Strategy{Matrix: []plan.Leg{{Name: "eu"}, {Name: "us"}}}
	got := store.PlanJobs(newPlan(stage("Build", nil, job("Compile")), stage("Deploy", []string{"Build"}, web)),
		map[string]int64{"Build": 1, "Deploy": 2})
	want := []store.NewJob{
		{StageID: 1, Name: "Compile", Position: 1, Total: 1, Kind: "job"},
		{StageID: 2, Name: "Web", Instance: "eu", Position: 1, Total: 2, Kind: "deployment", Environment: "production"},
		{StageID: 2, Name: "Web", Instance: "us", Position: 2, Total: 2, Kind: "deployment", Environment: "production"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PlanJobs =\n%+v\nwant\n%+v", got, want)
	}
}
