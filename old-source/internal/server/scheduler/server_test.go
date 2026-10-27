// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/secrets"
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
	Pending    bool       `json:"pending"`
	Attempt    int        `json:"attempt"`
	NextAt     *time.Time `json:"nextAt"`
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
		{name: "a manual approval's onTimeout macro that expands to no option", step: approvalStep(map[string]string{"onTimeout": "$(mode)"}),
			msg: "onTimeout 'later' must be reject or resume"},
		{name: "a wait that is not a number", step: waitStep("abc"),
			msg: "delayForMinutes 'abc' must be a whole number of minutes from 0 to 86400"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			pj := serverJob("Settle", 0, c.step)
			pj.Variables = []plan.Variable{{Name: "mode", Value: ptr("later")}}
			run := f.newRun(newPlan(stage("Pause", nil, pj)))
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

// approvalStep returns an enabled ManualApproval@1 step with notifyUsers "" and inputs.
func approvalStep(inputs map[string]string) *plan.Step {
	in := map[string]string{"notifyUsers": ""}
	maps.Copy(in, inputs)
	return &plan.Step{Kind: plan.StepTask, DisplayName: "Approve", Condition: "succeeded()", Enabled: true,
		Task: "ManualApproval", Major: 1, Inputs: in}
}

// approvalRun creates and reconciles a run whose server job Gate, of timeout minutes, holds step
// and then a Wait@1 of 0, and returns the run and the step's approval.
func (f *fixture) approvalRun(job *plan.Job) (store.Run, store.Approval) {
	f.t.Helper()
	run := f.newRun(newPlan(stage("Pause", nil, job)))
	f.reconcile(run.ID)
	as := f.approvalsOf(run.ID)
	if len(as) != 1 || as[0].Kind != "manual" || as[0].Status != "pending" || as[0].Job != job.Name {
		f.t.Fatalf("approvals %+v", as)
	}
	return run, as[0]
}

// Covers AE12, R27, R28, R30, KTD9: a listed user's approve lets the job go on to its next step; a
// reject fails the step and the job with the decider and comment; a second look writes nothing.
func TestManualApproval(t *testing.T) {
	for _, c := range []struct{ name, decision, result, msg string }{
		{"AE12 approved", "approve", protocol.Succeeded, ""},
		{"rejected", "reject", protocol.Failed, "rejected by DBA.Lim: wrong window"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := store.CreateUser(ctx, f.db, "DBA.Lim", "", "", "hash", false); err != nil {
				t.Fatal(err)
			}
			run, a := f.approvalRun(serverJob("Gate", 0, approvalStep(map[string]string{"approvers": "nobody, dba.lim",
				"onTimeout": "Resume", "instructions": "check the backup"}), waitStep("0")))
			if string(a.Config) != `{"approvers": ["DBA.Lim"], "onTimeout": "resume", "notifyUsers": "", "instructions": "check the backup", "allowApproversToApproveTheirOwnRuns": true}` {
				t.Fatalf("snapshot %s", a.Config)
			}
			j, steps := f.serverJobOf(run.ID)
			if len(j.Issues) != 1 || j.Issues[0].Type != protocol.IssueWarning || !strings.Contains(j.Issues[0].Message, "'nobody'") {
				t.Fatalf("issues %+v", j.Issues)
			}
			if !a.ExpiresAt.Equal(*j.DeadlineAt) {
				t.Fatalf("expires %v, want the job deadline %v", a.ExpiresAt, j.DeadlineAt)
			}
			f.reconcile(run.ID)
			if again, _ := f.serverJobOf(run.ID); string(again.ServerState) != string(j.ServerState) || len(f.approvalsOf(run.ID)) != 1 {
				t.Fatal("a second look changed the step")
			}
			f.wantJob(j, "running", "")
			if len(steps) != 1 || steps[0].Result != "" {
				t.Fatalf("steps %+v", steps)
			}

			f.decideAs(a.ID, "dba.lim", c.decision, "wrong window")
			f.reconcile(run.ID)
			f.wantRun(run.ID, "completed", c.result)
			j, steps = f.serverJobOf(run.ID)
			f.wantJob(j, "completed", c.result)
			if c.msg == "" && (len(steps) != 2 || steps[0].Result != protocol.Succeeded || steps[1].Result != protocol.Succeeded) ||
				c.msg != "" && (len(steps) != 2 || steps[0].Result != protocol.Failed || !strings.Contains(steps[0].Message, c.msg)) {
				t.Fatalf("steps %+v", steps)
			}
		})
	}
}

// Covers AE13, R31: at its deadline the approval expires with an audit row, and onTimeout decides
// the step; at the job's deadline the job also times out.
func TestManualApprovalTimeout(t *testing.T) {
	for _, c := range []struct {
		name, onTimeout  string
		stepMinutes, job int
		step, result     string
	}{
		{"AE13 resume", "resume", 1, 0, protocol.Succeeded, protocol.Succeeded},
		{"reject", "", 1, 0, protocol.Failed, protocol.Failed},
		{"the job deadline", "resume", 0, 5, protocol.Succeeded, protocol.Failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			step := approvalStep(map[string]string{"onTimeout": c.onTimeout})
			step.TimeoutInMinutes = c.stepMinutes
			run, a := f.approvalRun(serverJob("Gate", c.job, step))
			j, steps := f.serverJobOf(run.ID)
			want := *j.DeadlineAt
			if c.stepMinutes > 0 {
				want = steps[0].StartedAt.Add(time.Minute)
			}
			if !a.ExpiresAt.Equal(want) {
				t.Fatalf("expires %v, want %v", a.ExpiresAt, want)
			}
			f.exec("UPDATE approvals SET expires_at = now() WHERE id = $1", a.ID)
			if c.job > 0 {
				f.exec("UPDATE run_jobs SET deadline_at = now() WHERE run_id = $1", run.ID)
			}
			f.reconcile(run.ID)
			if as := f.approvalsOf(run.ID); as[0].Status != "expired" {
				t.Fatalf("approval %+v", as[0])
			}
			var n int
			f.db.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action = 'approval.expire'").Scan(&n)
			j, steps = f.serverJobOf(run.ID)
			if n != 1 || steps[0].Result != c.step {
				t.Fatalf("%d expiry audit rows, steps %+v", n, steps)
			}
			f.wantJob(j, "completed", c.result)
			if c.job > 0 && (len(j.Issues) != 1 || j.Issues[0].Code != protocol.IssueTimedOut) {
				t.Fatalf("issues %+v", j.Issues)
			}
		})
	}
}

// Covers R32: a run cancel cancels the approval and ends the step Canceled, also in an always()
// job; a cancel before the step's first look creates no approval.
func TestManualApprovalCanceled(t *testing.T) {
	f := newFixture(t)
	j := serverJob("Gate", 0, approvalStep(nil))
	j.Condition = "always()"
	run, _ := f.approvalRun(j)
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Canceled)
	got, steps := f.serverJobOf(run.ID)
	f.wantJob(got, "completed", protocol.Canceled)
	if len(steps) != 1 || steps[0].Result != protocol.Canceled {
		t.Fatalf("steps %+v", steps)
	}
	if as := f.approvalsOf(run.ID); as[0].Status != "canceled" {
		t.Fatalf("approval %+v", as[0])
	}

	first, second := waitStep("5"), approvalStep(nil)
	first.Condition, second.Condition = "always()", "always()"
	j = serverJob("Gate", 0, first, second)
	j.Condition = "always()"
	late := f.newRun(newPlan(stage("Pause", nil, j)))
	f.reconcile(late.ID)
	if _, err := store.RequestRunCancel(ctx, f.db, late.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,until}', to_jsonb(now())) WHERE run_id = $1`, late.ID)
	f.reconcile(late.ID)
	if _, steps := f.serverJobOf(late.ID); len(steps) != 2 || steps[1].Result != protocol.Canceled || len(f.approvalsOf(late.ID)) != 0 {
		t.Fatalf("steps %+v: a canceled run's step must end Canceled with no approval", steps)
	}
}

// httpStep returns an enabled HttpRequest@1 step that sends GET to generic connection api, with
// inputs on top.
func httpStep(inputs map[string]string) *plan.Step {
	in := map[string]string{"serviceConnection": "api", "method": "GET"}
	maps.Copy(in, inputs)
	return &plan.Step{Kind: plan.StepTask, DisplayName: "Call", Condition: "succeeded()", Enabled: true,
		Task: "HttpRequest", Major: 1, Inputs: in}
}

// httpServer starts a test server that answers each request with the status status returns for
// the request's number and a body that echoes the Authorization header, and gives the scheduler a
// sealer and generic connection api to it with token conn-token. It returns the request count.
func (f *fixture) httpServer(status func(n int32) int) *atomic.Int32 {
	f.t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status(hits.Add(1)))
		fmt.Fprint(w, "auth="+r.Header.Get("Authorization"))
	}))
	f.t.Cleanup(srv.Close)
	sealer, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		f.t.Fatal(err)
	}
	f.s.o.Sealer = sealer
	if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: "api", Kind: "generic",
		URL: srv.URL, Auth: gitprovider.SealAuth(sealer, gitprovider.Auth{Token: "conn-token"}), TriggerMode: "webhook",
		PollIntervalSeconds: 60}); err != nil {
		f.t.Fatal(err)
	}
	return &hits
}

// sendHTTP runs each request queued for the worker pool to its stored result, as a worker does,
// and returns how many there were.
func (f *fixture) sendHTTP() int {
	f.t.Helper()
	for n := 0; ; n++ {
		select {
		case c := <-f.s.httpq:
			f.s.doHTTP(ctx, c)
		default:
			return n
		}
	}
}

// Covers R19, R20, R21: the request leaves after the reconcile commits, with the connection's
// token; the next reconcile succeeds the step with the status in its message, and the token the
// server echoed is masked there.
func TestServerHTTPRequestPasses(t *testing.T) {
	f := newFixture(t)
	hits := f.httpServer(func(int32) int { return http.StatusOK })
	run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", 0, httpStep(nil)))))
	f.reconcile(run.ID)
	if _, steps := f.serverJobOf(run.ID); hits.Load() != 0 || len(steps) != 1 || !steps[0].Pending || steps[0].Attempt != 1 {
		t.Fatalf("%d requests before the hand-off, steps %+v", hits.Load(), steps)
	}
	if n := f.sendHTTP(); n != 1 || hits.Load() != 1 {
		t.Fatalf("%d queued, %d sent", n, hits.Load())
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	_, steps := f.serverJobOf(run.ID)
	if len(steps) != 1 || steps[0].Result != protocol.Succeeded || steps[0].Message != "HTTP 200\nauth=Bearer ***" {
		t.Fatalf("steps %+v", steps)
	}
}

// Covers R20, R21: a failing status sends again at NextAt, retryIntervalSeconds later, and the
// last failure fails the step with the status.
func TestServerHTTPRequestRetries(t *testing.T) {
	f := newFixture(t)
	hits := f.httpServer(func(int32) int { return http.StatusInternalServerError })
	run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", 0, httpStep(map[string]string{"retries": "1",
		"retryIntervalSeconds": "60"})))))
	f.reconcile(run.ID)
	f.sendHTTP()
	f.reconcile(run.ID)
	_, steps := f.serverJobOf(run.ID)
	if len(steps) != 1 || steps[0].Result != "" || steps[0].Pending || steps[0].NextAt == nil ||
		!strings.HasPrefix(steps[0].Message, "HTTP 500, expected 2xx") {
		t.Fatalf("steps %+v", steps)
	}
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 0 {
		t.Fatalf("%d requests sent before NextAt", n)
	}
	f.exec(`UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,nextAt}', to_jsonb(now())) WHERE run_id = $1`, run.ID)
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 1 || hits.Load() != 2 {
		t.Fatalf("%d queued at NextAt, %d sent in all", n, hits.Load())
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Failed)
	j, steps := f.serverJobOf(run.ID)
	if len(steps) != 1 || steps[0].Result != protocol.Failed || steps[0].Attempt != 2 ||
		len(j.Issues) != 1 || !strings.HasPrefix(j.Issues[0].Message, "HTTP 500, expected 2xx") {
		t.Fatalf("steps %+v, issues %+v", steps, j.Issues)
	}
}

// Covers R20: a cancel while the request is in flight ends the step Canceled, and the result that
// arrives later is ignored.
func TestServerHTTPRequestCanceledInFlight(t *testing.T) {
	f := newFixture(t)
	f.httpServer(func(int32) int { return http.StatusOK })
	run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", 0, httpStep(nil)))))
	f.reconcile(run.ID)
	c := <-f.s.httpq
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Canceled)
	f.s.doHTTP(ctx, c)
	f.reconcile(run.ID)
	j, steps := f.serverJobOf(run.ID)
	f.wantJob(j, "completed", protocol.Canceled)
	if len(steps) != 1 || steps[0].Result != protocol.Canceled || steps[0].Message != "the run was canceled" {
		t.Fatalf("steps %+v", steps)
	}
}

// Covers KTD10: a Pending attempt with no result is sent again once timeoutSeconds + 30 s have
// passed since SentAt and this term's pool does not hold it, as after a failover or a full queue.
func TestServerHTTPRequestStale(t *testing.T) {
	f := newFixture(t)
	hits := f.httpServer(func(int32) int { return http.StatusOK })
	run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", 0, httpStep(map[string]string{"timeoutSeconds": "5"})))))
	f.reconcile(run.ID)
	c := <-f.s.httpq // in flight, never sent
	stale := func() {
		f.exec(`UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,sentAt}', to_jsonb(now() - interval '36 seconds'))
			WHERE run_id = $1`, run.ID)
	}
	stale()
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 0 {
		t.Fatalf("an attempt still in flight was sent again %d times", n)
	}
	f.s.mu.Lock()
	delete(f.s.inflight, c.httpKey) // the term that held it ended
	f.s.mu.Unlock()
	f.exec(`UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,sentAt}', to_jsonb(now() - interval '34 seconds'))
		WHERE run_id = $1`, run.ID)
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 0 {
		t.Fatalf("an attempt sent again before it was stale: %d", n)
	}
	stale()
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 1 || hits.Load() != 1 {
		t.Fatalf("%d queued, %d sent", n, hits.Load())
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if _, steps := f.serverJobOf(run.ID); steps[0].Attempt != 1 {
		t.Fatalf("steps %+v", steps)
	}
}

// Covers AE1, R23: a pool: server attempt waits at most 300 s whatever timeoutSeconds says, and no
// longer than its job has left.
func TestServerHTTPRequestTimeoutCap(t *testing.T) {
	for _, c := range []struct {
		name    string
		minutes int // the job's timeout, 0 for the default
		want    time.Duration
	}{
		{name: "timeoutSeconds 3600", want: 300 * time.Second},
		{name: "a job deadline 60 s away", minutes: 1, want: 60 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.httpServer(func(int32) int { return http.StatusOK })
			run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", c.minutes,
				httpStep(map[string]string{"timeoutSeconds": "3600"})))))
			f.reconcile(run.ID)
			select {
			case call := <-f.s.httpq:
				if call.timeout != c.want {
					t.Fatalf("the queued call's timeout is %s, want %s", call.timeout, c.want)
				}
			default:
				t.Fatal("nothing was queued")
			}
		})
	}
}

// fillHTTP fills the worker pool's queue with calls of no run; the tests start no workers, so it
// stays full.
func (f *fixture) fillHTTP() {
	for range httpWorkers {
		f.s.httpq <- httpCall{}
	}
}

// droppedRun returns the run attempt k is flagged for after the full queue dropped it, 0 for none.
func (f *fixture) droppedRun(k httpKey) int64 {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.dropped[k]
}

// Covers AE1, R23: a request the full queue drops is flagged, a worker's completion wakes its run,
// and that run's next reconcile sends the same attempt again, long before it is stale.
func TestServerHTTPRequestDropped(t *testing.T) {
	f := newFixture(t)
	hits := f.httpServer(func(int32) int { return http.StatusOK })
	run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", 0, httpStep(nil)))))
	f.fillHTTP()
	f.reconcile(run.ID)
	key := httpKey{runJob: f.jobs(run.ID)[0].ID, attempt: 1}
	if got := f.droppedRun(key); got != run.ID {
		t.Fatalf("the dropped attempt is flagged for run %d, want %d", got, run.ID)
	}
	f.s.doHTTP(ctx, <-f.s.httpq) // a worker frees up
	f.s.mu.Lock()
	woken := f.s.woken[run.ID]
	f.s.mu.Unlock()
	if !woken {
		t.Fatal("a worker's completion did not wake the run of the dropped attempt")
	}
	f.reconcile(run.ID)
	if got := f.droppedRun(key); got != 0 {
		t.Fatalf("the attempt is still flagged for run %d once it was queued", got)
	}
	if n := f.sendHTTP(); n != httpWorkers || hits.Load() != 1 {
		t.Fatalf("%d queued, %d sent", n, hits.Load())
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if _, steps := f.serverJobOf(run.ID); steps[0].Attempt != 1 {
		t.Fatalf("steps %+v: the dropped attempt must be sent again as the same attempt", steps)
	}
}

// Covers KTD10: an attempt that this term's pool holds is not sent again by the flag left from
// when the full queue dropped it.
func TestServerHTTPRequestDroppedInFlight(t *testing.T) {
	f := newFixture(t)
	f.httpServer(func(int32) int { return http.StatusOK })
	run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", 0, httpStep(nil)))))
	f.fillHTTP()
	f.reconcile(run.ID)
	key := httpKey{runJob: f.jobs(run.ID)[0].ID, attempt: 1}
	f.s.mu.Lock()
	f.s.inflight[key] = true // the stale rule sent it again, and a worker holds it
	f.s.mu.Unlock()
	for range httpWorkers {
		<-f.s.httpq
	}
	f.reconcile(run.ID)
	if n := len(f.s.httpq); n != 0 {
		t.Fatalf("an attempt in flight was sent again %d times by an old flag", n)
	}
}

// Covers AE1, R23: with timeoutSeconds 3600, a Pending attempt with no result is sent again once
// 300 s + 30 s have passed since SentAt, and a failed attempt retries after retryIntervalSeconds.
func TestServerHTTPRequestStaleCapped(t *testing.T) {
	f := newFixture(t)
	hits := f.httpServer(func(n int32) int {
		if n == 1 {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	})
	run := f.newRun(newPlan(stage("Call", nil, serverJob("Notify", 0, httpStep(map[string]string{"timeoutSeconds": "3600",
		"retries": "1", "retryIntervalSeconds": "60"})))))
	f.reconcile(run.ID)
	c := <-f.s.httpq // never sent
	f.s.mu.Lock()
	delete(f.s.inflight, c.httpKey) // the term that held it ended
	f.s.mu.Unlock()
	sentAgo := func(d string) {
		f.exec(`UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,sentAt}', to_jsonb(now() - $2::interval))
			WHERE run_id = $1`, run.ID, d)
	}
	sentAgo("329 seconds")
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 0 {
		t.Fatalf("an attempt sent again before 330 s: %d", n)
	}
	sentAgo("331 seconds")
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 1 || hits.Load() != 1 {
		t.Fatalf("%d queued after 330 s, %d sent", n, hits.Load())
	}
	f.reconcile(run.ID)
	_, steps := f.serverJobOf(run.ID)
	if len(steps) != 1 || steps[0].Pending || steps[0].Attempt != 1 || steps[0].NextAt == nil {
		t.Fatalf("steps %+v", steps)
	}
	if d := steps[0].NextAt.Sub(*steps[0].StartedAt); d < 60*time.Second || d > 70*time.Second {
		t.Fatalf("the retry waits %s after the step started, want retryIntervalSeconds 60", d)
	}
	f.exec(`UPDATE run_jobs SET server_state = jsonb_set(server_state, '{steps,0,nextAt}', to_jsonb(now())) WHERE run_id = $1`, run.ID)
	f.reconcile(run.ID)
	if n := f.sendHTTP(); n != 1 || hits.Load() != 2 {
		t.Fatalf("%d queued at NextAt, %d sent in all", n, hits.Load())
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Succeeded)
	if _, steps := f.serverJobOf(run.ID); steps[0].Attempt != 2 {
		t.Fatalf("steps %+v", steps)
	}
}

// Covers R19a, R27 and a Plan stored before the compiler refused url: each fails the step with
// its reason, and no request leaves.
func TestServerHTTPRequestRefused(t *testing.T) {
	for _, c := range []struct {
		name   string
		inputs map[string]string
		fork   bool
		msg    string
	}{
		{name: "a secret variable in a header", inputs: map[string]string{"headers": `{"X-Key": "$(apiKey)"}`},
			msg: "input 'headers' uses secret variable 'apiKey': a pool: server request takes its credentials only from its generic connection"},
		{name: "a stored Plan with url", inputs: map[string]string{"serviceConnection": "", "url": "http://169.254.169.254/"},
			msg: "input 'url' cannot be used in a pool: server job; name a generic connection in 'serviceConnection'"},
		{name: "an authorized fork run", fork: true,
			msg: "input 'serviceConnection': a run from a fork receives no connections, so generic connection 'api' is not used"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			hits := f.httpServer(func(int32) int { return http.StatusOK })
			f.group("keys", map[string]string{"apiKey": "secret"})
			pj := serverJob("Notify", 0, httpStep(c.inputs))
			pj.Variables = []plan.Variable{{Group: "keys"}}
			run := f.newRun(newPlan(stage("Call", nil, pj)), func(r *store.NewRun) {
				if c.fork {
					r.Reason = "PullRequest"
					r.PullRequest = map[string]any{"number": 7, "source": "refs/heads/feature", "target": "refs/heads/main", "isFork": true}
				}
			})
			f.reconcile(run.ID)
			if c.fork {
				user, err := store.CreateUser(ctx, f.db, "maintainer", "", "", "hash", false)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.AuthorizeRun(ctx, f.db, run.ID, user.ID); err != nil {
					t.Fatal(err)
				}
				f.reconcile(run.ID)
			}
			f.wantRun(run.ID, "completed", protocol.Failed)
			_, steps := f.serverJobOf(run.ID)
			if n := f.sendHTTP(); n != 0 || hits.Load() != 0 || len(steps) != 1 || steps[0].Message != c.msg {
				t.Fatalf("%d queued, %d sent, steps %+v", n, hits.Load(), steps)
			}
		})
	}
}
