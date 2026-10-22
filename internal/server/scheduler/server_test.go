// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"maps"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// serverJob returns a pool: server job with timeout minutes (0: the default) and steps.
func serverJob(name string, timeout int, steps ...*plan.Step) *plan.Job {
	j := job(name)
	j.Pool, j.TimeoutInMinutes, j.CancelTimeoutInMinutes, j.Steps = &plan.Pool{Server: true}, timeout, 0, steps
	return j
}

// waitStep returns an enabled Wait@1 step of delayForMinutes minutes with the default condition.
func waitStep(minutes string) *plan.Step {
	return &plan.Step{Kind: plan.StepTask, DisplayName: "Wait", Condition: "succeeded()", Enabled: true, Task: "Wait",
		Major: 1, Inputs: map[string]string{"delayForMinutes": minutes}}
}

// stepState is one step record of server_state as the timeline reads it.
type stepState struct {
	Name       string     `json:"name"`
	Result     string     `json:"result"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Message    string     `json:"message"`
	Until      *time.Time `json:"until"`
}

// serverJobOf returns the only job instance of run and its step records.
func (f *fixture) serverJobOf(run int64) (store.RunJob, []stepState) {
	f.t.Helper()
	js := f.jobs(run)
	if len(js) != 1 || js[0].Kind != "server" {
		f.t.Fatalf("jobs %+v", js)
	}
	var st struct {
		Steps []stepState `json:"steps"`
	}
	if err := json.Unmarshal(js[0].ServerState, &st); err != nil {
		f.t.Fatal(err)
	}
	if ds := f.dispatches(run); len(ds) != 0 {
		f.t.Fatalf("a server job made dispatches %+v", ds)
	}
	return js[0], st.Steps
}

// wantJob fails the test unless j has status and result ("" for none).
func (f *fixture) wantJob(j store.RunJob, status, result string) {
	f.t.Helper()
	if j.Status != status || (j.Result == nil) != (result == "") || j.Result != nil && *j.Result != result {
		f.t.Fatalf("job %s is %s %v, want %s %q", j.Name, j.Status, j.Result, status, result)
	}
}

func TestServerWaitZeroSucceedsInOneReconcile(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Pause", nil, serverJob("Settle", 0, waitStep("0")))))
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	j, steps := f.serverJobOf(run.ID)
	f.wantJob(j, "completed", protocol.Succeeded)
	if j.StartedAt == nil || j.DeadlineAt == nil || !j.DeadlineAt.Equal(j.StartedAt.Add(43200*time.Minute)) {
		t.Fatalf("timeout 0 is not 43200 minutes: started %v, deadline %v", j.StartedAt, j.DeadlineAt)
	}
	if len(steps) != 1 || steps[0].Result != protocol.Succeeded || steps[0].StartedAt == nil || steps[0].FinishedAt == nil {
		t.Fatalf("steps %+v", steps)
	}
}

func TestServerWaitEnds(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Pause", nil, serverJob("Settle", 0, waitStep("5")))))
	f.reconcile(run.ID)
	f.reconcile(run.ID)
	f.wantRun(run.ID, "running", "")
	j, steps := f.serverJobOf(run.ID)
	f.wantJob(j, "running", "")
	if len(steps) != 1 || steps[0].Result != "" || steps[0].StartedAt == nil || steps[0].Until == nil ||
		!steps[0].Until.Equal(steps[0].StartedAt.Add(5*time.Minute)) {
		t.Fatalf("steps %+v", steps)
	}

	if _, err := f.db.Exec(ctx, `UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,until}', to_jsonb(now()))
		WHERE run_id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	j, steps = f.serverJobOf(run.ID)
	f.wantJob(j, "completed", protocol.Succeeded)
	if len(steps) != 1 || steps[0].Result != protocol.Succeeded || steps[0].FinishedAt == nil {
		t.Fatalf("steps %+v", steps)
	}
}

func TestServerJobTimesOut(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Pause", nil, serverJob("Settle", 1, waitStep("5")))))
	f.reconcile(run.ID)
	j, _ := f.serverJobOf(run.ID)
	f.wantJob(j, "running", "")
	if !j.DeadlineAt.Equal(j.StartedAt.Add(time.Minute)) {
		t.Fatalf("started %v, deadline %v", j.StartedAt, j.DeadlineAt)
	}

	// One minute later the wait still has four to go, but the job's timeout has passed.
	if _, err := f.db.Exec(ctx, "UPDATE run_jobs SET deadline_at = now() WHERE run_id = $1", run.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Failed)
	j, steps := f.serverJobOf(run.ID)
	f.wantJob(j, "completed", protocol.Failed)
	if len(j.Issues) != 1 || j.Issues[0].Type != "error" || j.Issues[0].Code != protocol.IssueTimedOut {
		t.Fatalf("issues %+v", j.Issues)
	}
	if len(steps) != 1 || steps[0].Result != protocol.Failed || steps[0].FinishedAt == nil {
		t.Fatalf("steps %+v", steps)
	}
}

func TestServerJobCanceled(t *testing.T) {
	f := newFixture(t)
	run := f.newRun(newPlan(stage("Pause", nil, serverJob("Settle", 0, waitStep("5"), waitStep("0")))))
	f.reconcile(run.ID)
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Canceled)
	j, steps := f.serverJobOf(run.ID)
	f.wantJob(j, "completed", protocol.Canceled)
	if len(steps) != 1 || steps[0].Result != protocol.Canceled || steps[0].FinishedAt == nil {
		t.Fatalf("steps %+v", steps)
	}
}

// A server step's condition reads the job's variables, and its task inputs expand $(…) macros.
func TestServerStepsSeeVariables(t *testing.T) {
	f := newFixture(t)
	gated := waitStep("$(delay)")
	gated.Condition = "eq(variables['go'], 'yes')"
	off := waitStep("5")
	off.Condition = "eq(variables['go'], 'no')"
	j := serverJob("Settle", 0, gated, off)
	j.Variables = []plan.Variable{{Name: "go", Value: ptr("yes")}, {Name: "delay", Value: ptr("0")}}
	run := f.newRun(newPlan(stage("Pause", nil, j)))
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if _, steps := f.serverJobOf(run.ID); len(steps) != 2 || steps[0].Result != protocol.Succeeded || steps[1].Result != protocol.Skipped {
		t.Fatalf("steps %+v", steps)
	}
}

// An always() server job keeps running after a cancel (R23): its always() step finishes its wait,
// and a later step with the default condition is skipped because succeeded() is false.
func TestServerAlwaysJobOutlivesCancel(t *testing.T) {
	f := newFixture(t)
	settle := waitStep("5")
	settle.Condition = "always()"
	j := serverJob("Settle", 0, settle, waitStep("0"))
	j.Condition = "always()"
	run := f.newRun(newPlan(stage("Pause", nil, j)))
	f.reconcile(run.ID)
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "running", "")
	if _, err := f.db.Exec(ctx, `UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,until}', to_jsonb(now()))
		WHERE run_id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Canceled)
	got, steps := f.serverJobOf(run.ID)
	f.wantJob(got, "completed", protocol.Succeeded)
	if len(steps) != 2 || steps[0].Result != protocol.Succeeded || steps[1].Result != protocol.Skipped {
		t.Fatalf("steps %+v", steps)
	}
}

func TestServerStepFails(t *testing.T) {
	for _, c := range []struct {
		name string
		step *plan.Step
		msg  string
	}{
		{name: "manual approval comes in M10", step: &plan.Step{Kind: plan.StepTask, Condition: "succeeded()", Enabled: true,
			Task: "ManualApproval", Major: 1, Inputs: map[string]string{"notifyUsers": ""}},
			msg: "ManualApproval@1 runs in pool: server from milestone M10"},
		{name: "a wait that is not a number", step: waitStep("abc"),
			msg: "delayForMinutes 'abc' must be a whole number of minutes from 0 to 86400"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			run := f.newRun(newPlan(stage("Pause", nil, serverJob("Settle", 0, c.step))))
			f.reconcile(run.ID)
			f.wantRun(run.ID, "completed", protocol.Failed)
			j, steps := f.serverJobOf(run.ID)
			f.wantJob(j, "completed", protocol.Failed)
			if len(j.Issues) != 1 || j.Issues[0].Type != "error" || j.Issues[0].Message != c.msg {
				t.Fatalf("issues %+v", j.Issues)
			}
			if len(steps) != 1 || steps[0].Result != protocol.Failed || steps[0].Message != c.msg {
				t.Fatalf("steps %+v", steps)
			}
		})
	}
}

func TestServerStepConditions(t *testing.T) {
	when := func(s *plan.Step, condition string) *plan.Step { s.Condition = condition; return s }
	for _, c := range []struct {
		name  string
		steps []*plan.Step
		want  []string // step results
		job   string
	}{
		{
			name:  "a failed step skips the default steps after it, and failed() runs",
			steps: []*plan.Step{waitStep("abc"), waitStep("0"), when(waitStep("0"), "failed()")},
			want:  []string{protocol.Failed, protocol.Skipped, protocol.Succeeded}, job: protocol.Failed,
		},
		{
			name: "continueOnError gives SucceededWithIssues, and a disabled step is skipped",
			steps: []*plan.Step{func() *plan.Step { s := waitStep("abc"); s.ContinueOnError = true; return s }(),
				func() *plan.Step { s := waitStep("0"); s.Enabled = false; return s }(),
				when(waitStep("0"), "failed()"), waitStep("0")},
			want: []string{protocol.SucceededWithIssues, protocol.Skipped, protocol.Skipped, protocol.Succeeded}, job: protocol.SucceededWithIssues,
		},
		{
			name:  "a condition that cannot be evaluated fails the step",
			steps: []*plan.Step{when(waitStep("0"), "succeeded('Build')")},
			want:  []string{protocol.Failed}, job: protocol.Failed,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			run := f.newRun(newPlan(stage("Pause", nil, serverJob("Settle", 0, c.steps...))))
			f.reconcile(run.ID)
			j, steps := f.serverJobOf(run.ID)
			f.wantJob(j, "completed", c.job)
			if len(steps) != len(c.want) {
				t.Fatalf("steps %+v", steps)
			}
			for i, s := range steps {
				if s.Result != c.want[i] || s.Result == protocol.Skipped && s.StartedAt != nil {
					t.Fatalf("step %d is %+v, want %s", i, s, c.want[i])
				}
			}
		})
	}
}

// A pool: server matrix runs at most maxParallel legs at once, like an agent job (KTD9).
func TestServerMatrixMaxParallel(t *testing.T) {
	f := newFixture(t)
	m := serverJob("Gate", 0, waitStep("60"))
	m.Strategy = &plan.Strategy{Matrix: []plan.Leg{{Name: "a"}, {Name: "b"}, {Name: "c"}}, MaxParallel: 2}
	run := f.newRun(newPlan(stage("Build", nil, m)))
	f.reconcile(run.ID)
	got := map[string]string{}
	for _, j := range f.jobs(run.ID) {
		got[j.Instance] = j.Status
	}
	if want := map[string]string{"a": "running", "b": "running", "c": "pending"}; !maps.Equal(got, want) {
		t.Fatalf("legs %v, want %v", got, want)
	}
}
