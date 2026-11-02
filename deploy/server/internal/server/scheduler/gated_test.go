// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// gatedCatalog loads a catalogue in which CommandLine@1 stands in for a Gated task that takes an
// ssh connection, so the tests need no Gated manifest.
func gatedCatalog(t *testing.T) *tasks.Catalog {
	t.Helper()
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	task, err := cat.Resolve("CommandLine@1")
	if err != nil {
		t.Fatal(err)
	}
	task.Tier = "Gated"
	task.Inputs = append(task.Inputs, tasks.Input{Name: "sshEndpoint", Type: "connection:ssh"})
	return cat
}

func gatedJob(name string) *plan.Job {
	j := job(name)
	j.Steps = []*plan.Step{{Kind: plan.StepTask, DisplayName: "Remote", Condition: "succeeded()", Enabled: true, Task: "CommandLine",
		Major: 1, Version: "1.0.0", Inputs: map[string]string{"script": "uptime", "sshEndpoint": "web1"}}}
	return j
}

// TestGatedJobStart: with CI_ALLOW_REMOTE_LOGIN_TASKS off, the start of a job that holds a Gated
// task fails it, even though its run compiled; with it on, the dispatch records the step's ssh
// connection for the claim.
func TestGatedJobStart(t *testing.T) {
	f := newFixture(t)
	f.s.o.Tasks = gatedCatalog(t)
	if _, err := store.CreateConnection(ctx, f.db, store.Connection{Project: "platform", Name: "web1", Kind: "ssh",
		URL: "ssh://web1.example", Auth: []byte("sealed-auth"), TriggerMode: "webhook", PollIntervalSeconds: 60}); err != nil {
		t.Fatal(err)
	}

	off := f.newRun(newPlan(stage("Deploy", nil, gatedJob("Remote"))))
	f.reconcile(off.ID)
	f.wantFailed(f.instance(off.ID, "Remote", ""),
		"step 'Remote': task 'CommandLine@1' logs in to another machine; an admin must set CI_ALLOW_REMOTE_LOGIN_TASKS=true")

	f.s.o.Tasks.AllowRemoteLogin = true
	on := f.newRun(newPlan(stage("Deploy", nil, gatedJob("Remote"))))
	f.reconcile(on.ID)
	ds := f.dispatchOf(on.ID, f.instance(on.ID, "Remote", "").ID)
	if len(ds) != 1 {
		t.Fatalf("%d dispatches", len(ds))
	}
	var got string
	if err := f.db.QueryRow(ctx, "SELECT connection_refs::text FROM dispatches WHERE id = $1", ds[0].ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := `{"web1": "ssh"}`; got != want {
		t.Errorf("connection_refs %s, want %s", got, want)
	}
}
