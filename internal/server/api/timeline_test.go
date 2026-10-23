// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
	"github.com/batikair/pipelines/internal/server/store"
)

// TestTimeline covers R41 and KTD4: the stages in Plan order with their job instances and
// dispatches, each dispatch with its hook, batch, target and agent, and canceling for a running
// dispatch asked to cancel, and the step records of each dispatch (R29), where a running record of
// a finished dispatch shows completed with no result. A job instance shows its issues, such as a
// stage gate's check that stopped it (R40). Stages carry their times and dependencies, and job
// instances their times (plan R71); the run's artifacts carry the stage that published them.
func TestTimeline(t *testing.T) {
	e, _, _ := queueEnv(t)
	r := runOf(e, nil, true)
	tok := e.regToken(store.RegToken{Name: "t", AllowedPools: []string{"linux"}})
	agents := map[string]int64{}
	for _, n := range []string{"build-01", "web-01", "web-02", "web-03"} {
		agents[n], _ = e.agent(tok, n, "linux")
	}
	pool := e.poolID("linux")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.CreateStages(ctx, e.pool, r.ID, []string{"Build", "Deploy", "Approve"}); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE runs SET plan = '{"stages": [{"name": "Build", "dependsOn": []}, {"name": "Deploy", "dependsOn": ["Build"]},
		{"name": "Approve", "dependsOn": ["Build", "Deploy"]}]}' WHERE id = $1`, r.ID)
	exec(`UPDATE run_stages SET status = 'completed', result = 'Succeeded', started_at = '2026-10-20T08:40:00Z',
		finished_at = '2026-10-20T08:40:30Z' WHERE run_id = $1 AND name = 'Build'`, r.ID)
	exec(`UPDATE run_stages SET status = 'running', started_at = '2026-10-20T08:40:31Z' WHERE run_id = $1 AND name = 'Deploy'`, r.ID)
	exec(`UPDATE run_stages SET status = 'waiting', waiting_reason = 'manual' WHERE run_id = $1 AND name = 'Approve'`, r.ID)
	st, err := store.StagesOfRun(ctx, e.pool, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateJobs(ctx, e.pool, r.ID, []store.NewJob{
		{StageID: st[0].ID, Name: "Compile", Instance: "linux", Position: 1, Total: 1, Kind: "job"},
		{StageID: st[1].ID, Name: "DeployWeb", Position: 1, Total: 1, Kind: "deployment"},
	}); err != nil {
		t.Fatal(err)
	}
	jobs, err := store.JobsOfRun(ctx, e.pool, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE run_jobs SET status = 'completed', result = 'Succeeded', started_at = '2026-10-20T08:40:01Z',
		finished_at = '2026-10-20T08:40:29Z',
		issues = '[{"type": "warning", "message": "environment ''production'': approval 3 expired"}]' WHERE id = $1`, jobs[0].ID)
	exec(`UPDATE run_jobs SET status = 'running', started_at = '2026-10-20T08:40:32Z' WHERE id = $1`, jobs[1].ID)

	dispatch := func(d store.NewDispatch) int64 {
		t.Helper()
		d.PoolID, d.RunID = pool, &r.ID
		id, err := store.CreateDispatch(ctx, e.pool, d)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	lifecycle := func(batch int, target string) store.NewDispatch {
		pin := agents[target]
		return store.NewDispatch{JobID: &jobs[1].ID, Hook: "lifecycle", BatchNo: batch, TargetName: target, PinnedAgentID: &pin}
	}
	compile := dispatch(store.NewDispatch{JobID: &jobs[0].ID})
	exec(`UPDATE dispatches SET status = 'finished', result = 'Succeeded', agent_id = $2 WHERE id = $1`, compile, agents["build-01"])
	canceling := dispatch(lifecycle(1, "web-01"))
	exec(`UPDATE dispatches SET status = 'running', agent_id = pinned_agent_id, cancel_requested_at = now() WHERE id = $1`, canceling)
	running := dispatch(lifecycle(2, "web-02"))
	exec(`UPDATE dispatches SET status = 'running', agent_id = pinned_agent_id WHERE id = $1`, running)
	queued := dispatch(lifecycle(3, "web-03"))
	skipped, err := store.InsertFinished(ctx, e.pool, store.NewDispatch{PoolID: pool, RunID: &r.ID, JobID: &jobs[1].ID,
		Hook: "lifecycle", BatchNo: 4, TargetName: "web-04"}, "Skipped", protocol.Issue{Type: "warning", Message: "an earlier batch failed"})
	if err != nil {
		t.Fatal(err)
	}

	exec(`INSERT INTO timeline (dispatch_id, seq, name, status) VALUES ($1, 1, 'Build', 'running')`, compile)
	exec(`INSERT INTO timeline (dispatch_id, seq, name, status, result, started_at, finished_at, issues) VALUES
		($1, 2, 'Deploy', 'completed', 'Failed', '2026-10-20T08:41:02Z', '2026-10-20T08:41:40Z',
		 '[{"type": "error", "message": "not found", "sourcePath": "deploy.ps1", "lineNumber": 11}]'),
		($1, 1, 'Checkout', 'running', NULL, '2026-10-20T08:41:00Z', NULL, '[]')`, running)

	got := e.call("GET", "/api/runs/"+itoa(r.ID)+"/timeline", nil).want(http.StatusOK)
	want := fmt.Sprintf(`{"runId": %d, "stages": [
		{"id": %d, "name": "Build", "status": "completed", "result": "Succeeded", "startedAt": "2026-10-20T08:40:00Z",
		 "finishedAt": "2026-10-20T08:40:30Z", "dependsOn": [], "jobs": [
			{"id": %d, "name": "Compile", "instance": "linux", "kind": "job", "status": "completed", "result": "Succeeded",
			 "startedAt": "2026-10-20T08:40:01Z", "finishedAt": "2026-10-20T08:40:29Z",
			 "issues": [{"type": "warning", "message": "environment 'production': approval 3 expired"}],
			 "dispatches": [{"id": %d, "hook": "job", "agent": "build-01", "status": "completed", "result": "Succeeded",
			   "steps": [{"seq": 1, "name": "Build", "status": "completed"}]}]}]},
		{"id": %d, "name": "Deploy", "status": "running", "result": null, "startedAt": "2026-10-20T08:40:31Z", "finishedAt": null,
		 "dependsOn": ["Build"], "jobs": [
			{"id": %d, "name": "DeployWeb", "kind": "deployment", "status": "running", "result": null,
			 "startedAt": "2026-10-20T08:40:32Z", "finishedAt": null, "dispatches": [
				{"id": %d, "hook": "lifecycle", "batchNo": 1, "resource": "web-01", "agent": "web-01", "status": "canceling", "result": null, "steps": []},
				{"id": %d, "hook": "lifecycle", "batchNo": 2, "resource": "web-02", "agent": "web-02", "status": "running", "result": null, "steps": [
					{"seq": 1, "name": "Checkout", "status": "running", "startedAt": "2026-10-20T08:41:00Z"},
					{"seq": 2, "name": "Deploy", "status": "completed", "result": "Failed", "startedAt": "2026-10-20T08:41:02Z",
					 "finishedAt": "2026-10-20T08:41:40Z", "issues": [{"type": "error", "message": "not found", "sourcePath": "deploy.ps1", "lineNumber": 11}]}]},
				{"id": %d, "hook": "lifecycle", "batchNo": 3, "resource": "web-03", "agent": "web-03", "status": "queued", "result": null, "steps": []},
				{"id": %d, "hook": "lifecycle", "batchNo": 4, "resource": "web-04", "agent": null, "status": "completed", "result": "Skipped", "steps": []}]}]},
		{"id": %d, "name": "Approve", "status": "waiting", "result": null, "waitingReason": "manual", "startedAt": null,
		 "finishedAt": null, "dependsOn": ["Build", "Deploy"], "jobs": []}]}`,
		r.ID, st[0].ID, jobs[0].ID, compile, st[1].ID, jobs[1].ID, canceling, running, queued, skipped, st[2].ID)
	var gotJSON, wantJSON any
	if err := json.Unmarshal(got.Body.Bytes(), &gotJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("timeline %s\nwant %s", got.Body.String(), want)
	}

	exec(`INSERT INTO artifacts (run_id, dispatch_id, name, object_key, sha256, size) VALUES ($1, $2, 'drop', 'k/drop', $3, 3)`,
		r.ID, compile, strings.Repeat("a", 64))
	if arts := e.call("GET", "/api/runs/"+itoa(r.ID), nil).want(http.StatusOK).json()["artifacts"].([]any); len(arts) != 1 ||
		arts[0].(map[string]any)["stage"] != "Build" {
		t.Fatalf("artifacts %v", arts)
	}

	other := e.token(e.user("other", store.Assignment{Role: "admin", Project: "other"}))
	e.do(req{method: "GET", path: "/api/runs/" + itoa(r.ID) + "/timeline", bearer: other}).want(http.StatusNotFound)
}
