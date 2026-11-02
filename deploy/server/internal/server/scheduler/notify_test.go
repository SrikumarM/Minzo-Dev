// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// subscribed gives project platform a channel that gets every event but agent.offline, and returns
// its id.
func (f *fixture) subscribed() int64 {
	f.t.Helper()
	c, err := store.CreateChannel(ctx, f.db, store.NotificationChannel{Project: "platform", Name: "chat", Kind: "webhook", Format: "json",
		URLEnc: []byte("sealed"), Enabled: true})
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := store.CreateSubscription(ctx, f.db, store.Subscription{ChannelID: c.ID,
		Events: []string{store.EventRunFailed, store.EventRunSucceeded, store.EventApprovalWaiting, store.EventDeploymentFinished}}); err != nil {
		f.t.Fatal(err)
	}
	return c.ID
}

// delivery is a queued notification as these tests compare it: event, run, ref and data.
type delivery struct {
	event    string
	run, ref int64
	data     string
}

func (f *fixture) deliveries() []delivery {
	f.t.Helper()
	rows, err := f.db.Query(ctx, "SELECT event, coalesce(run_id, 0), coalesce(ref_id, 0), data::text FROM notification_deliveries ORDER BY id")
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []delivery
	for rows.Next() {
		var d delivery
		if err := rows.Scan(&d.event, &d.run, &d.ref, &d.data); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

func TestNotifyRunResult(t *testing.T) {
	f := newFixture(t)
	f.subscribed()
	for _, c := range []struct{ result, event string }{{protocol.Failed, store.EventRunFailed}, {protocol.Succeeded, store.EventRunSucceeded}} {
		run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
		f.reconcile(run.ID)
		f.reconcile(run.ID)
		if got := f.deliveries(); len(got) != 0 && got[len(got)-1].run == run.ID {
			t.Fatalf("a notification before the run finished: %+v", got)
		}
		f.finishAll(run.ID, c.result)
		f.reconcile(run.ID)
		f.reconcile(run.ID) // a second look queues nothing
		got := f.deliveries()
		if last := got[len(got)-1]; last.event != c.event || last.run != run.ID {
			t.Errorf("%s run queued %+v", c.result, got)
		}
	}
	if n := len(f.deliveries()); n != 2 {
		t.Errorf("%d deliveries for two runs", n)
	}

	// A cancel is neither a failure nor a success.
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	f.reconcile(run.ID)
	if _, err := f.db.Exec(ctx, "UPDATE runs SET cancel_requested_at = now() WHERE id = $1", run.ID); err != nil {
		t.Fatal(err)
	}
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Canceled)
	f.reconcile(run.ID)
	if n := len(f.deliveries()); n != 2 {
		t.Errorf("a canceled run queued %+v", f.deliveries())
	}
}

func TestNotifyApprovalAndDeployment(t *testing.T) {
	f := newFixture(t)
	f.subscribed()
	env := f.environment("platform", "production")
	f.setChecks(env, "approval", approvalCheck)
	run := f.newRun(newPlan(stage("Deploy", nil, deployTo("Web", "production"))))
	f.reconcile(run.ID)
	f.reconcile(run.ID)
	as := f.approvalsOf(run.ID)
	got := f.deliveries()
	if len(as) != 1 || len(got) != 1 || got[0].event != store.EventApprovalWaiting || got[0].run != run.ID || got[0].ref != as[0].ID {
		t.Fatalf("approval %+v, deliveries %+v", as, got)
	}

	f.decideAs(as[0].ID, "rm", "approve", "")
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Succeeded)
	f.reconcile(run.ID)
	got = f.deliveries()
	if len(got) != 3 || got[1].event != store.EventDeploymentFinished || got[2].event != store.EventRunSucceeded {
		t.Fatalf("deliveries %+v", got)
	}
	for _, want := range []string{`"job": "Web"`, `"environment": "production"`, `"result": "Succeeded"`} {
		if !strings.Contains(got[1].data, want) {
			t.Errorf("deployment data %s lacks %s", got[1].data, want)
		}
	}
}

// TestNotifyNeverFailsTheRun: a queue that cannot be written costs a log line, not the run.
func TestNotifyNeverFailsTheRun(t *testing.T) {
	f := newFixture(t)
	f.subscribed()
	if _, err := f.db.Exec(ctx, "ALTER TABLE notification_deliveries RENAME TO notification_deliveries_broken"); err != nil {
		t.Fatal(err)
	}
	run := f.newRun(newPlan(stage("Build", nil, job("Compile"))))
	f.reconcile(run.ID)
	f.finishAll(run.ID, protocol.Failed)
	f.reconcile(run.ID) // reconcile fails the test on an error
	f.wantRun(run.ID, "completed", protocol.Failed)
	if n := f.events(run.ID, "run_finished"); n != 1 {
		t.Errorf("%d run_finished events: the run's own work was lost with the notification", n)
	}
}
