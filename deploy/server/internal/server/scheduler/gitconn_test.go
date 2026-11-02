// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/plan"
	"github.com/batikair/pipelines/internal/server/gitprovider"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/tasks"
)

// TestGitConnectionRefs: a connection:git input records its quiet git connection as a ref of kind
// git; the start of the job refuses one that polls or reports status, a git input naming a
// generic-git or registry connection and a registry input naming a git connection (ADR 0028,
// T3-4).
func TestGitConnectionRefs(t *testing.T) {
	f := newFixture(t)
	cat, err := tasks.Load()
	if err != nil {
		t.Fatal(err)
	}
	// A test-only stand-in for the git-host tasks, so the test does not depend on their manifests.
	cmd, err := cat.Resolve("CommandLine@1")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Inputs = append(cmd.Inputs, tasks.Input{Name: "gitConnection", Type: "connection:git"},
		tasks.Input{Name: "registry", Type: "connection:registry"})
	f.s.o.Tasks = cat
	for _, c := range []store.Connection{
		{Name: "gh", Kind: gitprovider.GitHub},
		{Name: "lab", Kind: gitprovider.GitLab},
		{Name: "status", Kind: gitprovider.GitHub, ReportStatus: true},
		{Name: "poller", Kind: gitprovider.GitHub, TriggerMode: "poll"},
		{Name: "acr", Kind: "registry"},
		{Name: "plain", Kind: gitprovider.GenericGit},
	} {
		c.Project, c.URL, c.Auth, c.PollIntervalSeconds = "platform", "https://"+c.Name+".example", []byte("sealed-auth"), 60
		if c.TriggerMode == "" {
			c.TriggerMode = "webhook"
		}
		if _, err := store.CreateConnection(ctx, f.db, c); err != nil {
			t.Fatal(err)
		}
	}
	step := func(inputs map[string]string) *plan.Step {
		return &plan.Step{Kind: plan.StepTask, DisplayName: "Comment", Condition: "succeeded()", Enabled: true, Task: "CommandLine",
			Major: 1, Version: "1.0.0", Inputs: inputs}
	}
	ok := job("Comment")
	ok.Steps = []*plan.Step{step(map[string]string{"script": "x", "gitConnection": "gh"}), step(map[string]string{"script": "x", "gitConnection": "lab"})}
	jobs := []*plan.Job{ok}
	for name, inputs := range map[string]map[string]string{
		"Status": {"gitConnection": "status"}, "Poll": {"gitConnection": "poller"},
		"Registry": {"gitConnection": "acr"}, "Git": {"registry": "gh"}, "Plain": {"gitConnection": "plain"},
	} {
		j := job(name)
		inputs["script"] = "x"
		j.Steps = []*plan.Step{step(inputs)}
		jobs = append(jobs, j)
	}

	run := f.newRun(newPlan(stage("Build", nil, jobs...)))
	f.reconcile(run.ID)
	ds := f.dispatchOf(run.ID, f.instance(run.ID, "Comment", "").ID)
	if len(ds) != 1 {
		t.Fatalf("%d dispatches", len(ds))
	}
	var got string
	if err := f.db.QueryRow(ctx, "SELECT connection_refs::text FROM dispatches WHERE id = $1", ds[0].ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := `{"gh": "git", "lab": "git"}`; got != want {
		t.Errorf("connection_refs %s, want %s", got, want)
	}
	f.wantFailed(f.instance(run.ID, "Status", ""), "connection 'status' polls its host or reports status, so a step cannot use it")
	f.wantFailed(f.instance(run.ID, "Poll", ""), "connection 'poller' polls its host or reports status, so a step cannot use it")
	f.wantFailed(f.instance(run.ID, "Registry", ""), "connection 'acr' is a registry connection, not git")
	f.wantFailed(f.instance(run.ID, "Git", ""), "connection 'gh' is a github connection, not registry")
	f.wantFailed(f.instance(run.ID, "Plain", ""), "connection 'plain' is a generic-git connection, not git")
}
