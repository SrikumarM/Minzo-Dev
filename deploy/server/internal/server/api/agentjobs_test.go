// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"

	"github.com/batikair/pipelines/internal/server/store"
)

// withJob is a running dispatch of run that belongs to a job instance called name, which the Jobs
// tabs list.
func (f *artFixture) withJob(run store.Run, name string) job {
	f.t.Helper()
	j := f.job(run)
	var stage, jobID int64
	if err := f.pool.QueryRow(ctx, `INSERT INTO run_stages (run_id, name, position, status) VALUES ($1, $2, 0, 'running') RETURNING id`, run.ID, name).Scan(&stage); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `INSERT INTO run_jobs (run_id, stage_id, name, position, total, kind) VALUES ($1, $2, $3, 0, 1, 'job') RETURNING id`,
		run.ID, stage, name).Scan(&jobID); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE dispatches SET job_id = $2 WHERE id = $1", j.id, jobID); err != nil {
		f.t.Fatal(err)
	}
	return j
}

func (f *artFixture) agentOf(j job) int64 {
	f.t.Helper()
	var id int64
	if err := f.pool.QueryRow(ctx, "SELECT agent_id FROM dispatches WHERE id = $1", j.id).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func names(body map[string]any) []string {
	var out []string
	for _, it := range body["items"].([]any) {
		out = append(out, it.(map[string]any)["job"].(string))
	}
	return out
}

// The Jobs routes list an agent's and a pool's jobs newest first, leave out the jobs of projects the
// caller may not see, page with a cursor, and need agents.view.
func TestAgentAndPoolJobs(t *testing.T) {
	f := newArtFixture(t)
	alpha := f.run(f.pipeline("alpha", "app"), "", store.NewRun{})
	beta := f.run(f.pipeline("beta", "lib"), "", store.NewRun{})
	a1 := f.withJob(alpha, "Compile")
	b1 := f.withJob(beta, "Package")
	a2 := f.withJob(alpha, "Test")

	admin := f.token(f.user("admin", global("admin")))
	// agents.view at All and runs.view only in alpha (a role of agents.view alone, plus Viewer in alpha): the beta job is not listed
	f.role("agentwatcher", map[string]string{"agents.view": "all"})
	scoped := f.token(f.user("scoped", global("agentwatcher"), store.Assignment{Role: "viewer", Project: "alpha"}))
	nobody := f.token(f.user("nobody"))

	agent := f.agentOf(b1)
	body := f.do(req{method: "GET", path: "/api/agents/" + itoa(agent) + "/jobs", bearer: admin}).want(http.StatusOK).json()
	if got := names(body); len(got) != 1 || got[0] != "Package" {
		t.Errorf("agent jobs %v, want [Package]", got)
	}
	it := body["items"].([]any)[0].(map[string]any)
	if it["project"] != "beta" || it["pipeline"] != "lib" || it["status"] != "running" || it["buildNumber"] == "" || it["queuedAt"] == nil || it["claimedAt"] == nil {
		t.Errorf("item %v", it)
	}
	// a job of a project the viewer cannot see is hidden, and so is the fact that it exists
	body = f.do(req{method: "GET", path: "/api/agents/" + itoa(agent) + "/jobs", bearer: scoped}).want(http.StatusOK).json()
	if got := names(body); len(got) != 0 {
		t.Errorf("scoped viewer sees %v on an agent that ran only a beta job", got)
	}

	poolID := itoa(f.poolID)
	body = f.do(req{method: "GET", path: "/api/pools/" + poolID + "/jobs", bearer: admin}).want(http.StatusOK).json()
	if got := names(body); len(got) != 3 || got[0] != "Test" || got[2] != "Compile" {
		t.Errorf("pool jobs %v, want newest first [Test Package Compile]", got)
	}
	if body["items"].([]any)[0].(map[string]any)["agentId"] != float64(f.agentOf(a2)) {
		t.Errorf("pool item names agent %v", body["items"].([]any)[0])
	}
	body = f.do(req{method: "GET", path: "/api/pools/" + poolID + "/jobs", bearer: scoped}).want(http.StatusOK).json()
	if got := names(body); len(got) != 2 || got[0] != "Test" || got[1] != "Compile" {
		t.Errorf("scoped pool jobs %v, want [Test Compile]", got)
	}

	// paging: one per page, the cursor continues, the last page has none
	page := f.do(req{method: "GET", path: "/api/pools/" + poolID + "/jobs?limit=2", bearer: admin}).want(http.StatusOK).json()
	cursor, _ := page["nextCursor"].(string)
	if len(names(page)) != 2 || cursor == "" {
		t.Fatalf("first page %v, cursor %q", names(page), cursor)
	}
	page = f.do(req{method: "GET", path: "/api/pools/" + poolID + "/jobs?limit=2&cursor=" + cursor, bearer: admin}).want(http.StatusOK).json()
	if got := names(page); len(got) != 1 || got[0] != "Compile" || page["nextCursor"] != nil {
		t.Errorf("second page %v, cursor %v", got, page["nextCursor"])
	}
	_ = a1

	f.do(req{method: "GET", path: "/api/agents/" + itoa(agent) + "/jobs", bearer: nobody}).want(http.StatusForbidden)
	f.do(req{method: "GET", path: "/api/pools/" + poolID + "/jobs", bearer: nobody}).want(http.StatusForbidden)
	f.do(req{method: "GET", path: "/api/agents/999999/jobs", bearer: admin}).want(http.StatusNotFound)
	f.do(req{method: "GET", path: "/api/pools/999999/jobs", bearer: admin}).want(http.StatusNotFound)
	f.do(req{method: "GET", path: "/api/pools/" + poolID + "/jobs"}).want(http.StatusUnauthorized)
}
