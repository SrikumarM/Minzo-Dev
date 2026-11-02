// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/servertasks"
	"github.com/batikair/pipelines/internal/server/store"
)

// pauseStep returns an enabled ManualPause@1 step with inputs.
func pauseStep(inputs map[string]string) *plan.Step {
	return &plan.Step{Kind: plan.StepTask, DisplayName: "Pause", Condition: "succeeded()", Enabled: true,
		Task: "ManualPause", Major: 1, Inputs: inputs}
}

// ManualPause@1 runs as a ManualApproval@1 with no approvers: its snapshot names the task and
// carries emailRecipients as notifyUsers; any user's resume lets the job go on, a reject fails it.
func TestManualPause(t *testing.T) {
	for _, c := range []struct{ name, decision, result, msg string }{
		{"resumed", "approve", protocol.Succeeded, ""},
		{"rejected", "reject", protocol.Failed, "rejected by ops.ng: DNS not ready"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			run, a := f.approvalRun(serverJob("SwapDns", 0, pauseStep(map[string]string{"instructions": "swap the record",
				"emailRecipients": "network-team", "onTimeout": "Resume"}), waitStep("0")))
			var m servertasks.ManualApproval
			if err := json.Unmarshal(a.Config, &m); err != nil {
				t.Fatal(err)
			}
			want := servertasks.ManualApproval{Approvers: []string{}, AllowApproversToApproveTheirOwnRuns: true, OnTimeout: "resume",
				Instructions: "swap the record", NotifyUsers: "network-team", Task: "ManualPause"}
			if !reflect.DeepEqual(m, want) {
				t.Fatalf("snapshot %s", a.Config)
			}
			j, _ := f.serverJobOf(run.ID)
			f.wantJob(j, "running", "")

			f.decideAs(a.ID, "ops.ng", c.decision, "DNS not ready")
			f.reconcile(run.ID)
			f.wantRun(run.ID, "completed", c.result)
			_, steps := f.serverJobOf(run.ID)
			if c.msg == "" && (len(steps) != 2 || steps[0].Result != protocol.Succeeded || steps[1].Result != protocol.Succeeded) ||
				c.msg != "" && (len(steps) != 2 || steps[0].Result != protocol.Failed || !strings.Contains(steps[0].Message, c.msg)) {
				t.Fatalf("steps %+v", steps)
			}
		})
	}
}

// onTimeout decides an expired pause; reject is the default, and another value fails the step
// without an approval.
func TestManualPauseTimeout(t *testing.T) {
	for _, c := range []struct{ onTimeout, step string }{
		{"resume", protocol.Succeeded},
		{"", protocol.Failed},
	} {
		t.Run("onTimeout "+c.onTimeout, func(t *testing.T) {
			f := newFixture(t)
			step := pauseStep(map[string]string{"onTimeout": c.onTimeout})
			step.TimeoutInMinutes = 1
			run, a := f.approvalRun(serverJob("SwapDns", 0, step))
			f.exec("UPDATE approvals SET expires_at = now() WHERE id = $1", a.ID)
			f.reconcile(run.ID)
			if as := f.approvalsOf(run.ID); as[0].Status != "expired" {
				t.Fatalf("approval %+v", as[0])
			}
			j, steps := f.serverJobOf(run.ID)
			if steps[0].Result != c.step {
				t.Fatalf("steps %+v", steps)
			}
			f.wantJob(j, "completed", c.step)
		})
	}

	f := newFixture(t)
	run := f.newRun(newPlan(stage("Pause", nil, serverJob("SwapDns", 0, pauseStep(map[string]string{"onTimeout": "later"})))))
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Failed)
	if _, steps := f.serverJobOf(run.ID); len(steps) != 1 || !strings.Contains(steps[0].Message, "onTimeout 'later'") || len(f.approvalsOf(run.ID)) != 0 {
		t.Fatalf("steps %+v", steps)
	}
}

// A run cancel cancels the pause's approval and ends the step Canceled.
func TestManualPauseCanceled(t *testing.T) {
	f := newFixture(t)
	run, _ := f.approvalRun(serverJob("SwapDns", 0, pauseStep(nil)))
	if _, err := store.RequestRunCancel(ctx, f.db, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.wantRun(run.ID, "completed", protocol.Canceled)
	if as := f.approvalsOf(run.ID); as[0].Status != "canceled" {
		t.Fatalf("approval %+v", as[0])
	}
}
